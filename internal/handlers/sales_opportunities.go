package handlers

import (
	"errors"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/shridarpatil/whatomate/internal/contactutil"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// createOrRetriggerSalesOpportunity is the single entry point for opening a
// funnel entry from the chatbot (spec §5, §5.2, §5.3). It is idempotent: if
// the contact already has an open opportunity, it is returned unchanged
// (only a "retriggered" event is appended) instead of creating a second one.
//
// Concurrency: two simultaneous calls for the same contact race on the
// partial unique index idx_sales_opp_org_contact_open. The loser's insert
// fails with a unique_violation, which this function treats identically to
// "found an existing open one" — reload and append retriggered — so the
// caller never sees a race error, only the idempotent result (spec §5.3).
// source/interest/estimatedValue let a manual creation (CreateSalesOpportunity,
// source=manual, agent-supplied interest/value) and the chatbot's automatic
// one (source=system, both blank) share this exact idempotency/counter/event
// logic instead of duplicating it (spec's "mesmo modelo" requirement).
//
// assignedUserIDOverride, when non-nil, wins over contact.AssignedUserID for
// a genuinely NEW opportunity only — spec item E's approved answer was
// "responsável = usuário que criou" for manual creation, deliberately
// different from the chatbot's own "inherits the contact's current agent"
// rule. It is never applied on the retrigger path: retriggering an
// already-open opportunity must not reassign it away from whoever already
// owns it (same "reassigning the contact never moves this opportunity"
// invariant the chatbot path already relies on).
//
// stageID, when non-nil, is the stage a NEW opportunity starts in (the board's "+ Negócio rápido", CRM etapa 5)
// instead of the default pipeline's first one. It must be a live stage of the contact's organization
// (errChosenStageGone otherwise, also when it is deleted before the insert locks it); a retriggered opportunity
// keeps its own stage.
func (a *App) createOrRetriggerSalesOpportunity(contact *models.Contact, sourceTransferID *uuid.UUID, source models.SalesOpportunityEventSource, interest string, estimatedValue *float64, assignedUserIDOverride *uuid.UUID, stageID *uuid.UUID, apply ...func(*models.SalesOpportunity)) (*models.SalesOpportunity, bool, error) {
	var chosen *models.CRMStage
	if stageID != nil {
		var s models.CRMStage
		if err := a.DB.Where("id = ? AND organization_id = ?", *stageID, contact.OrganizationID).First(&s).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, false, errChosenStageGone
			}
			return nil, false, err
		}
		chosen = &s
	}

	var existing models.SalesOpportunity
	err := a.DB.Where("organization_id = ? AND contact_id = ? AND status = ?",
		contact.OrganizationID, contact.ID, models.SalesOpportunityStatusAberta).
		First(&existing).Error
	if err == nil {
		if err := a.DB.Create(&models.SalesOpportunityEvent{
			OrganizationID:     contact.OrganizationID,
			SalesOpportunityID: existing.ID,
			Type:               models.SalesOpportunityEventRetriggered,
			Source:             source,
		}).Error; err != nil {
			return nil, false, err
		}
		return &existing, true, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, err
	}
	if chosen != nil && chosen.RequiresDirecionamento && a.salesDirecionamentoEnabled(contact.OrganizationID) {
		return nil, false, errChosenStageNeedsDirecionamento // moving there needs one too (ChangeSalesOpportunityStage)
	}

	assignedUserID := contact.AssignedUserID
	if assignedUserIDOverride != nil {
		assignedUserID = assignedUserIDOverride
	}
	opp := models.SalesOpportunity{
		OrganizationID:   contact.OrganizationID,
		ContactID:        contact.ID,
		SourceTransferID: sourceTransferID,
		AssignedUserID:   assignedUserID,
		Stage:            models.SalesOpportunityStagePotencial,
		Status:           models.SalesOpportunityStatusAberta,
		Interest:         interest,
		EstimatedValue:   estimatedValue,
		StageChangedAt:   time.Now(),
	}
	// A new opportunity starts in the first stage of the default pipeline (CRM etapa 3). With no pipeline (never
	// the case after the boot migration) stage_id stays nil and the DB trigger maps the enum as before.
	if stages, err := defaultPipelineStages(a.DB, contact.OrganizationID); err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, err
	} else if len(stages) > 0 {
		opp.StageID = &stages[0].ID
		opp.Stage = legacyStageFor(stages, stages[0].ID)
	}
	if chosen != nil {
		stages, err := pipelineStages(a.DB, contact.OrganizationID, chosen.PipelineID)
		if err != nil {
			return nil, false, err
		}
		opp.StageID, opp.Stage = &chosen.ID, legacyStageFor(stages, chosen.ID)
	}
	// apply fills extra fields of a genuinely NEW opportunity (quantity, unit); like
	// interest and value, they are ignored when an open one is merely retriggered.
	for _, fn := range apply {
		fn(&opp)
	}

	txErr := a.DB.Transaction(func(tx *gorm.DB) error {
		if opp.StageID != nil {
			err := lockLiveStage(tx, *opp.StageID)
			if errors.Is(err, gorm.ErrRecordNotFound) && chosen != nil { // the chosen column is gone: never another one
				return errChosenStageGone
			}
			if errors.Is(err, gorm.ErrRecordNotFound) { // the first stage was deleted meanwhile: take the new first one
				stages, serr := defaultPipelineStages(tx, contact.OrganizationID)
				if serr != nil || len(stages) == 0 {
					return errors.Join(err, serr)
				}
				opp.StageID, opp.Stage = &stages[0].ID, legacyStageFor(stages, stages[0].ID)
				err = lockLiveStage(tx, stages[0].ID)
			}
			if err != nil {
				return err
			}
		}
		number, err := a.nextOpportunityNumber(tx, contact.OrganizationID, time.Now())
		if err != nil {
			return err
		}
		opp.OpportunityNumber = number
		if err := tx.Create(&opp).Error; err != nil {
			return err
		}
		return tx.Create(&models.SalesOpportunityEvent{
			OrganizationID:     contact.OrganizationID,
			SalesOpportunityID: opp.ID,
			Type:               models.SalesOpportunityEventOpened,
			Source:             source,
		}).Error
	})

	if txErr != nil {
		// Lost the race to a concurrent insert: the partial unique index
		// rejected us. Fall back to the retrigger path against the winner.
		if isUniqueViolation(txErr) {
			var winner models.SalesOpportunity
			if err := a.DB.Where("organization_id = ? AND contact_id = ? AND status = ?",
				contact.OrganizationID, contact.ID, models.SalesOpportunityStatusAberta).
				First(&winner).Error; err != nil {
				return nil, false, err
			}
			if err := a.DB.Create(&models.SalesOpportunityEvent{
				OrganizationID:     contact.OrganizationID,
				SalesOpportunityID: winner.ID,
				Type:               models.SalesOpportunityEventRetriggered,
				Source:             source,
			}).Error; err != nil {
				return nil, false, err
			}
			return &winner, true, nil
		}
		return nil, false, txErr
	}

	return &opp, false, nil
}

type createSalesOpportunityRequest struct {
	ContactID         uuid.UUID `json:"contact_id"`
	Interest          string    `json:"interest"`
	EstimatedValue    *float64  `json:"estimated_value"`
	EstimatedQuantity *float64  `json:"estimated_quantity"`
	UnitOfMeasure     *string   `json:"unit_of_measure"`
	// StageID opens the opportunity in that stage instead of the first one (CRM etapa 5, "+ Negócio rápido").
	StageID string `json:"stage_id"`
	// No realized_* here on purpose: nothing has been realized when an
	// opportunity opens. They are set on conversion (or by X2 reconciliation).
}

// errChosenStageGone: the stage a new opportunity was asked to start in is not a live stage of its organization.
var errChosenStageGone = errors.New("chosen stage is not a live stage of the organization")

// errChosenStageNeedsDirecionamento: the chosen stage requires a direcionamento, which a new deal does not have yet.
var errChosenStageNeedsDirecionamento = errors.New("chosen stage requires a direcionamento")

// CreateSalesOpportunity lets an agent open a funnel entry by hand from the
// contact's panel, instead of waiting for the chatbot's create_opportunity
// button (spec item E). Reuses createOrRetriggerSalesOpportunity so a manual
// creation is governed by the exact same one-open-opportunity-per-contact
// rule and event log as the automatic path — if the contact already has an
// open opportunity, this returns that one (with a "retriggered" event)
// instead of erroring, same as the chatbot would.
func (a *App) CreateSalesOpportunity(r *fastglue.Request) error {
	orgID, userID, err := a.requireAuth(r, models.ResourceSalesOpportunities, models.ActionWrite)
	if err != nil {
		return nil
	}

	var req createSalesOpportunityRequest
	if err := a.decodeRequest(r, &req); err != nil {
		return nil
	}
	if req.ContactID == uuid.Nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "contact_id is required", nil, "")
	}

	contact, err := findByIDAndOrg[models.Contact](a.DB, r, req.ContactID, orgID, "Contact")
	if err != nil {
		return nil
	}

	if msg := validateSalesQuantities(req.EstimatedValue, req.EstimatedQuantity, nil, nil); msg != "" {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, msg, nil, "")
	}
	_, unit, unitOK := parseSalesUnit(req.UnitOfMeasure)
	if !unitOK {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "unit_of_measure must be one of: UN, M, M2, KG, PCT, CX", nil, "")
	}

	var stageID *uuid.UUID
	if req.StageID != "" {
		id, perr := uuid.Parse(req.StageID)
		if perr != nil {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Invalid stage_id", nil, "")
		}
		stageID = &id
	}

	opp, existing, err := a.createOrRetriggerSalesOpportunity(contact, nil, models.SalesOpportunityEventSourceManual, req.Interest, req.EstimatedValue, &userID, stageID, func(o *models.SalesOpportunity) {
		o.EstimatedQuantity = req.EstimatedQuantity
		o.UnitOfMeasure = unit
	})
	if errors.Is(err, errChosenStageGone) {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "stage_id must be a live stage of this organization", nil, "")
	}
	if errors.Is(err, errChosenStageNeedsDirecionamento) {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "This stage requires a direcionamento; create the deal in an earlier stage", nil, "")
	}
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to create opportunity", nil, "")
	}

	// The contact's open deal belongs to someone the caller cannot see: a fixed 409 with no data (M6). Checked once,
	// here, so the pre-check and the unique-index fallback (the race loser) answer the same. The retriggered event stays
	// on the deal for its owner; it names no one and carries nothing of this request.
	if existing && !a.canSeeSalesOpportunity(opp, userID, orgID) {
		return r.SendErrorEnvelope(fasthttp.StatusConflict, "This contact already has an open deal", nil, "")
	}

	a.DB.Preload("Contact").First(opp, "id = ?", opp.ID)
	// existing (additive): the contact already had an open deal, returned unchanged. The CRM board uses it to say so
	// and open that deal instead of showing a "new" card.
	return r.SendEnvelope(struct {
		*models.SalesOpportunity
		Existing bool `json:"existing"`
	}{opp, existing})
}

// assignOpenSalesOpportunityToAgent mirrors, for a contact's open funnel
// entry, the same AssignToSameAgent pickup mechanism that sets
// contact.AssignedUserID: called right after that update at every real
// pickup/assignment site (CreateAgentTransfer, AssignTransfer,
// PickNextTransfer, saveAndFinalizeTransfer), so the agent who just
// inherited the conversation also inherits any opportunity born from it —
// otherwise an opportunity created with a nil AssignedUserID (queue-routed
// chatbot buttons never set one) stays invisible forever (spec's own-scope
// filter, finding A).
//
// db lets callers run this inside their own transaction (PickNextTransfer)
// or against a.DB directly. Best-effort: errors are logged, never returned,
// matching the create_opportunity side-effect posture in
// chatbot_graph_runner.go. No SalesOpportunityEvent is written — assignment
// isn't a funnel transition in the spec's closed event list, consistent
// with contact.AssignedUserID changes also not producing one.
func (a *App) assignOpenSalesOpportunityToAgent(db *gorm.DB, contact *models.Contact, agentID uuid.UUID) {
	var opp models.SalesOpportunity
	err := db.Where("organization_id = ? AND contact_id = ? AND status = ?",
		contact.OrganizationID, contact.ID, models.SalesOpportunityStatusAberta).
		First(&opp).Error
	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			a.Log.Error("failed to look up open sales opportunity for agent assignment",
				"contact_id", contact.ID, "error", err)
		}
		return
	}
	if opp.AssignedUserID != nil {
		return
	}
	if err := db.Model(&models.SalesOpportunity{}).Where("id = ? AND assigned_user_id IS NULL", opp.ID).
		Update("assigned_user_id", agentID).Error; err != nil {
		a.Log.Error("failed to assign open sales opportunity to agent",
			"opportunity_id", opp.ID, "agent_id", agentID, "error", err)
	}
}

// isUniqueViolation reports whether err is a Postgres unique-constraint
// violation (SQLSTATE 23505) — same detection as isUniqueNameViolation in
// occurrence_stages.go, kept separate here since it isn't specific to one
// named index (this function has to recognize the loss against
// idx_sales_opp_org_contact_open, not a single fixed constraint).
func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// Sales visibility levels for the unified sales screen.
const (
	salesScopeAll  = "all"  // view_all: admin, SAC supervisor
	salesScopeTeam = "team" // view_team: store supervisor
	salesScopeOwn  = "own"  // seller
)

func (a *App) salesScope(userID, orgID uuid.UUID) string {
	switch {
	case a.HasPermission(userID, models.ResourceSalesOpportunities, models.ActionViewAll, orgID):
		return salesScopeAll
	case a.HasPermission(userID, models.ResourceSalesOpportunities, models.ActionViewTeam, orgID):
		return salesScopeTeam
	default:
		return salesScopeOwn
	}
}

// salesTeamMates is the users sharing a team with userID (themselves
// included) — the SQL twin of canViewTeamMember, same as conversations'
// viewTeamScope.
func (a *App) salesTeamMates(userID uuid.UUID) *gorm.DB {
	return a.DB.Model(&models.TeamMember{}).Select("user_id").
		Where("team_id IN (?)", a.DB.Model(&models.TeamMember{}).Select("team_id").Where("user_id = ?", userID))
}

// visibleSalesOpportunities scopes a query to what userID may see: everything
// with view_all, the sellers of their teams with view_team, otherwise only
// opportunities assigned to them (spec §7).
func (a *App) visibleSalesOpportunities(query *gorm.DB, userID, orgID uuid.UUID) *gorm.DB {
	switch a.salesScope(userID, orgID) {
	case salesScopeAll:
		return query
	case salesScopeTeam:
		return query.Where("sales_opportunities.assigned_user_id = ? OR sales_opportunities.assigned_user_id IN (?)",
			userID, a.salesTeamMates(userID))
	default:
		return query.Where("sales_opportunities.assigned_user_id = ?", userID)
	}
}

// filterSalesOpportunities applies the manual filters shared by the list and
// the summary: a seller and/or a store. The store is the unit of the seller's
// team (opportunities carry no unit of their own).
func filterSalesOpportunities(query *gorm.DB, db *gorm.DB, r *fastglue.Request) *gorm.DB {
	args := r.RequestCtx.QueryArgs()
	if assignedUserID := string(args.Peek("assigned_user_id")); assignedUserID != "" {
		query = query.Where("sales_opportunities.assigned_user_id = ?", assignedUserID)
	}
	if unitID := string(args.Peek("unit_id")); unitID != "" {
		storeSellers := db.Model(&models.TeamMember{}).Select("team_members.user_id").
			Joins("JOIN teams ON teams.id = team_members.team_id").
			Where("teams.unit_id = ?", unitID)
		query = query.Where("sales_opportunities.assigned_user_id IN (?)", storeSellers)
	}
	// The board's quick filters. Each is a yes/no: only a literal "true" turns it on.
	if string(args.Peek("unassigned")) == "true" {
		query = query.Where("sales_opportunities.assigned_user_id IS NULL")
	}
	if string(args.Peek("ai")) == "true" {
		query = query.Where("sales_opportunities.created_by_ai = ?", true)
	}
	if string(args.Peek("from_ad")) == "true" {
		query = query.Where("EXISTS (SELECT 1 FROM contact_ad_referrals r WHERE r.contact_id = sales_opportunities.contact_id AND r.organization_id = sales_opportunities.organization_id AND r.deleted_at IS NULL)")
	}
	if string(args.Peek("task_overdue")) == "true" {
		query = query.Where("sales_opportunities.status = ? AND sales_opportunities.next_task_at IS NOT NULL AND sales_opportunities.next_task_at < now()", models.SalesOpportunityStatusAberta)
	}
	if string(args.Peek("has_meeting")) == "true" {
		query = query.Where("EXISTS (SELECT 1 FROM ai_appointment_offers m WHERE m.contact_id = sales_opportunities.contact_id AND m.organization_id = sales_opportunities.organization_id AND m.status = ? AND m.booked_start > now() AND m.deleted_at IS NULL)", models.AIAppointmentBooked)
	}
	return searchSalesOpportunities(query, string(args.Peek("q")))
}

// searchSalesOpportunities is the Negócios search box: the term anywhere in the deal number, NF, order or XProcess
// order, or in the contact's name; a term of 3+ digits and no letters also in the contact's phone or CPF/CNPJ (stored digits-only, so
// a masked "(11) 98765" or "529.982" still matches). % and _ are literal. The contact may be soft-deleted: the deal
// is still found by its own fields. Applied after the scope, so it never widens what the caller sees.
func searchSalesOpportunities(query *gorm.DB, raw string) *gorm.DB {
	term := strings.TrimSpace(raw)
	if term == "" {
		return query
	}
	if r := []rune(term); len(r) > 100 { // by rune: a byte cut could split a character and break the query
		term = string(r[:100])
	}
	like := "%" + escapeLike(term) + "%"
	contact := "c.profile_name ILIKE ?"
	args := []any{like, like, like, like, like}
	// Only a term without letters is a phone or CPF/CNPJ: "NF-7781" is a code, and its digits alone would match
	// unrelated customers' phones.
	if digits := contactutil.NormalizePhone(term); len(digits) >= 3 && !strings.ContainsFunc(term, unicode.IsLetter) {
		contact += " OR c.phone_number LIKE ? OR c.cpfcnpj LIKE ?"
		args = append(args, "%"+digits+"%", "%"+digits+"%")
	}
	return query.Where(`sales_opportunities.opportunity_number ILIKE ? OR sales_opportunities.invoice_number ILIKE ?
		OR sales_opportunities.order_number ILIKE ? OR sales_opportunities.xprocess_num_pedido ILIKE ?
		OR EXISTS (SELECT 1 FROM contacts c WHERE c.id = sales_opportunities.contact_id AND (`+contact+`))`, args...)
}

// loadAuthorizedSalesOpportunity resolves {id} from the route and applies the
// same own-vs-view_all gate as visibleSalesOpportunities, mirroring
// loadAuthorizedOccurrence's status codes: 400 for a malformed id, 404 when
// it doesn't exist in this org, 403 when it exists but isn't the caller's
// and the caller lacks view_all (spec §7). Task 7/8 reuse this too.
func (a *App) loadAuthorizedSalesOpportunity(r *fastglue.Request, orgID, userID uuid.UUID) (*models.SalesOpportunity, error) {
	id, err := parsePathUUID(r, "id", "sales opportunity")
	if err != nil {
		return nil, errEnvelopeSent
	}
	opp, err := findByIDAndOrg[models.SalesOpportunity](a.DB.Preload("Contact"), r, id, orgID, "Sales opportunity")
	if err != nil {
		return nil, errEnvelopeSent
	}
	// Out of scope answers exactly like a missing id (findByIDAndOrg's 404): a 403 would confirm the deal exists (M6).
	if !a.canSeeSalesOpportunity(opp, userID, orgID) {
		_ = r.SendErrorEnvelope(fasthttp.StatusNotFound, "Sales opportunity not found", nil, "")
		return nil, errEnvelopeSent
	}
	return opp, nil
}

// canSeeSalesOpportunity is the single-record form of visibleSalesOpportunities.
func (a *App) canSeeSalesOpportunity(opp *models.SalesOpportunity, userID, orgID uuid.UUID) bool {
	switch a.salesScope(userID, orgID) {
	case salesScopeAll:
		return true
	case salesScopeTeam:
		return opp.AssignedUserID != nil && (*opp.AssignedUserID == userID || a.canViewTeamMember(userID, *opp.AssignedUserID))
	default:
		return opp.AssignedUserID != nil && *opp.AssignedUserID == userID
	}
}

// salesListQuery is the Lista's criteria, shared by the list and its PDF report so both always hold the same
// deals: this organization, the caller's scope (from the server, never from the request), the screen filters
// (seller, store, quick filters) and the selection (stage, situation, contact). Contact and seller name are
// preloaded, the seller trimmed to what the screens show. A non-empty second value is a 400 message.
func (a *App) salesListQuery(r *fastglue.Request, orgID, userID uuid.UUID) (*gorm.DB, string) {
	query := a.DB.Model(&models.SalesOpportunity{}).Preload("Contact").
		Preload("AssignedUser", func(db *gorm.DB) *gorm.DB { return db.Select("id", "full_name") }).
		Where("sales_opportunities.organization_id = ?", orgID)
	query = a.visibleSalesOpportunities(query, userID, orgID)
	query = filterSalesOpportunities(query, a.DB, r)

	args := r.RequestCtx.QueryArgs()
	if stage := string(args.Peek("stage")); stage != "" {
		query = query.Where("sales_opportunities.stage = ?", stage)
	}
	if raw := string(args.Peek("stage_id")); raw != "" {
		stageID, err := uuid.Parse(raw)
		if err != nil {
			return nil, "Invalid stage_id"
		}
		query = query.Where("sales_opportunities.stage_id = ?", stageID)
	}
	if status := string(args.Peek("status")); status != "" {
		query = query.Where("sales_opportunities.status = ?", status)
	}
	if contactID := string(args.Peek("contact_id")); contactID != "" {
		query = query.Where("sales_opportunities.contact_id = ?", contactID)
	}
	return query, ""
}

// ListSalesOpportunities lists opportunities visible to the caller, optionally
// filtered by stage, status, contact, seller or store.
func (a *App) ListSalesOpportunities(r *fastglue.Request) error {
	orgID, userID, err := a.requireAuth(r, models.ResourceSalesOpportunities, models.ActionRead)
	if err != nil {
		return nil
	}

	pg := parsePaginationWithDefaults(r, 30, 100)
	// The boards' "load more" sends before=<opened_at>,<id> of the last deal they received: the next page is the
	// deals after it in the list order, whatever moved in or out above it meanwhile. Without it, page/limit as always.
	var cursor *salesListCursor
	if raw := string(r.RequestCtx.QueryArgs().Peek("before")); raw != "" {
		c, ok := parseSalesListCursor(raw)
		if !ok {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Invalid before", nil, "")
		}
		cursor = &c
	}
	query, bad := a.salesListQuery(r, orgID, userID)
	if bad != "" {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, bad, nil, "")
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to count sales opportunities", nil, "")
	}

	var opportunities []models.SalesOpportunity
	ordered := query.Order("sales_opportunities.opened_at DESC, sales_opportunities.id DESC")
	var hasMore bool
	if cursor != nil {
		// After every filter and the scope above; one extra row tells whether anything follows.
		if err := ordered.Where("(sales_opportunities.opened_at, sales_opportunities.id) < (?, ?)", cursor.openedAt, cursor.id).
			Limit(pg.Limit + 1).Find(&opportunities).Error; err != nil {
			return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to list sales opportunities", nil, "")
		}
		if hasMore = len(opportunities) > pg.Limit; hasMore {
			opportunities = opportunities[:pg.Limit]
		}
	} else {
		if err := ordered.Offset(pg.Offset).Limit(pg.Limit).Find(&opportunities).Error; err != nil {
			return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to list sales opportunities", nil, "")
		}
		hasMore = int64(pg.Offset+len(opportunities)) < total
	}

	a.enrichOpportunities(orgID, opportunities)

	return r.SendEnvelope(map[string]any{
		"opportunities": opportunities,
		"total":         total,
		"has_more":      hasMore,
	})
}

// salesListCursor is the position after which the next board page starts: the last deal's opened_at and id.
type salesListCursor struct {
	openedAt time.Time
	id       uuid.UUID
}

// parseSalesListCursor reads "<RFC 3339 opened_at>,<uuid>", the two fields of a deal as the API sends them.
func parseSalesListCursor(raw string) (salesListCursor, bool) {
	at, id, ok := strings.Cut(raw, ",")
	if !ok {
		return salesListCursor{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return salesListCursor{}, false
	}
	u, err := uuid.Parse(id)
	if err != nil {
		return salesListCursor{}, false
	}
	return salesListCursor{openedAt: t, id: u}, true
}

// GetSalesOpportunity returns one opportunity's detail.
func (a *App) GetSalesOpportunity(r *fastglue.Request) error {
	orgID, userID, err := a.requireAuth(r, models.ResourceSalesOpportunities, models.ActionRead)
	if err != nil {
		return nil
	}
	opp, err := a.loadAuthorizedSalesOpportunity(r, orgID, userID)
	if err != nil {
		return nil
	}
	return a.sendOpportunity(r, orgID, opp)
}

type changeSalesOpportunityStageRequest struct {
	// StageID is the CRM stage (etapa 3). Stage is the legacy enum, still accepted and translated through the
	// pipeline's legacy_key; when both come, StageID wins.
	StageID *uuid.UUID `json:"stage_id"`
	Stage   string     `json:"stage"`
}

// ChangeSalesOpportunityStage moves an open opportunity to another stage of its pipeline, writing stage_id and the
// legacy enum together. The rules once tied to "direcionada" come from the target stage: requires_direcionamento
// (still gated by the organization's switch) and, in the SLA processor, sla_days. Every move stamps
// stage_changed_at, the SLA clock's base, and clears sla_breached: the clock is per stage.
func (a *App) ChangeSalesOpportunityStage(r *fastglue.Request) error {
	orgID, userID, err := a.requireAuth(r, models.ResourceSalesOpportunities, models.ActionWrite)
	if err != nil {
		return nil
	}
	opp, err := a.loadAuthorizedSalesOpportunity(r, orgID, userID)
	if err != nil {
		return nil
	}
	if opp.Status != models.SalesOpportunityStatusAberta {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Only open opportunities can change stage", nil, "")
	}

	var req changeSalesOpportunityStageRequest
	if err := a.decodeRequest(r, &req); err != nil {
		return nil
	}

	// The opportunity's pipeline: the one its current stage belongs to, else the default.
	var stages []models.CRMStage
	var current models.CRMStage
	if opp.StageID != nil && a.DB.Where("id = ? AND organization_id = ?", *opp.StageID, orgID).First(&current).Error == nil {
		stages, err = pipelineStages(a.DB, orgID, current.PipelineID)
	} else {
		stages, err = defaultPipelineStages(a.DB, orgID)
	}
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to load stages", nil, "")
	}

	var target *models.CRMStage
	for i := range stages {
		s := &stages[i]
		if (req.StageID != nil && s.ID == *req.StageID) ||
			(req.StageID == nil && req.Stage != "" && s.LegacyKey != nil && string(*s.LegacyKey) == req.Stage) {
			target = s
			break
		}
	}
	if target == nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Invalid stage", nil, "")
	}
	requireDirecionamento := target.RequiresDirecionamento && a.salesDirecionamentoEnabled(orgID)

	// One transaction with the row locked: two concurrent moves are serialized, so each one reads the stage the
	// other left (the event's "from" is never stale), a convert/lose landing meanwhile is seen, and the move and its
	// event are written together or not at all. stage and stage_id go in the same UPDATE, so they never diverge.
	errNotOpen := errors.New("not open")
	errNeedsDirecionamento := errors.New("direcionamento required")
	errStageGone := errors.New("stage deleted")
	noop := false
	txErr := a.DB.Transaction(func(tx *gorm.DB) error {
		// The target stage before the deal (lock order of DeleteCRMStage): a stage deleted meanwhile is refused.
		if err := lockLiveStage(tx, target.ID); errors.Is(err, gorm.ErrRecordNotFound) {
			return errStageGone
		} else if err != nil {
			return err
		}
		// Re-read under the lock: a delete that just committed may have moved a legacy key.
		stages, err := pipelineStages(tx, orgID, target.PipelineID)
		if err != nil {
			return err
		}
		var cur models.SalesOpportunity
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("id", "status", "stage", "stage_id", "direcionamento").
			First(&cur, "id = ?", opp.ID).Error; err != nil {
			return err
		}
		if cur.Status != models.SalesOpportunityStatusAberta {
			return errNotOpen
		}
		if requireDirecionamento && cur.Direcionamento == nil {
			return errNeedsDirecionamento
		}
		// Resending the stage the opportunity is already in is a no-op, not a transition: it must not restamp
		// stage_changed_at (the SLA clock's base) nor log a spurious "X → X" event. Mirrors ChangeOccurrenceStage.
		if cur.StageID != nil && *cur.StageID == target.ID {
			noop = true
			return nil
		}
		newStage := legacyStageFor(stages, target.ID)
		if err := tx.Model(&models.SalesOpportunity{}).Where("id = ?", cur.ID).Updates(map[string]any{
			"stage": newStage, "stage_id": target.ID, "stage_changed_at": time.Now(), "sla_breached": false,
		}).Error; err != nil {
			return err
		}
		// Stage names are snapshotted by the event trigger from the ids.
		return tx.Create(&models.SalesOpportunityEvent{
			OrganizationID: orgID, SalesOpportunityID: cur.ID, Type: models.SalesOpportunityEventStageChanged,
			FromStage: &cur.Stage, ToStage: &newStage, FromStageID: cur.StageID, ToStageID: &target.ID,
			Source: models.SalesOpportunityEventSourceManual, CreatedByID: &userID,
		}).Error
	})
	switch {
	case errors.Is(txErr, errNotOpen):
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Only open opportunities can change stage", nil, "")
	case errors.Is(txErr, errStageGone):
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Invalid stage", nil, "")
	case errors.Is(txErr, errNeedsDirecionamento):
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "direcionamento is required before entering this stage", nil, "")
	case txErr != nil:
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to change stage", nil, "")
	case noop:
		return a.sendOpportunity(r, orgID, opp)
	}

	a.DB.First(opp, "id = ?", opp.ID)
	return a.sendOpportunity(r, orgID, opp)
}

type changeSalesOpportunityDirecionamentoRequest struct {
	Direcionamento string `json:"direcionamento"`
}

// ChangeSalesOpportunityDirecionamento edits direcionamento as a plain form
// field, not a stage transition — allowed in any stage while status=aberta
// (spec §5).
func (a *App) ChangeSalesOpportunityDirecionamento(r *fastglue.Request) error {
	orgID, userID, err := a.requireAuth(r, models.ResourceSalesOpportunities, models.ActionWrite)
	if err != nil {
		return nil
	}
	opp, err := a.loadAuthorizedSalesOpportunity(r, orgID, userID)
	if err != nil {
		return nil
	}
	if opp.Status != models.SalesOpportunityStatusAberta {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Only open opportunities can change direcionamento", nil, "")
	}

	var req changeSalesOpportunityDirecionamentoRequest
	if err := a.decodeRequest(r, &req); err != nil {
		return nil
	}
	direcionamento := models.SalesDirecionamento(req.Direcionamento)
	if direcionamento != models.SalesDirecionamentoVisita && direcionamento != models.SalesDirecionamentoWhatsApp {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Invalid direcionamento", nil, "")
	}

	// Resending the direcionamento it already has is a no-op: without this
	// guard it would write another direcionamento_changed event every time,
	// same class of issue as ChangeSalesOpportunityStage's stage guard above.
	if opp.Direcionamento != nil && *opp.Direcionamento == direcionamento {
		return a.sendOpportunity(r, orgID, opp)
	}

	// Finding 8 (TOCTOU): re-check status=aberta atomically, same reasoning
	// as ChangeSalesOpportunityStage above.
	result := a.DB.Model(&models.SalesOpportunity{}).
		Where("id = ? AND status = ?", opp.ID, models.SalesOpportunityStatusAberta).
		Update("direcionamento", direcionamento)
	if result.Error != nil {
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to change direcionamento", nil, "")
	}
	if result.RowsAffected == 0 {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Only open opportunities can change direcionamento", nil, "")
	}
	if err := a.DB.Create(&models.SalesOpportunityEvent{
		OrganizationID: orgID, SalesOpportunityID: opp.ID, Type: models.SalesOpportunityEventDirecionamentoChanged,
		Source: models.SalesOpportunityEventSourceManual, CreatedByID: &userID,
	}).Error; err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to record event", nil, "")
	}

	a.DB.First(opp, "id = ?", opp.ID)
	return a.sendOpportunity(r, orgID, opp)
}

type updateSalesOpportunityDetailsRequest struct {
	Interest          *string  `json:"interest"`
	EstimatedValue    *float64 `json:"estimated_value"`
	EstimatedQuantity *float64 `json:"estimated_quantity"`
	UnitOfMeasure     *string  `json:"unit_of_measure"` // "" clears it
	// Realized values: what actually happened. Editable only once the
	// opportunity is converted (see UpdateSalesOpportunityDetails).
	RealizedValue    *float64 `json:"realized_value"`
	RealizedQuantity *float64 `json:"realized_quantity"`
	InvoiceNumber    *string  `json:"invoice_number"` // NF; "" clears it
	OrderNumber      *string  `json:"order_number"`   // "" clears it
	// NextTaskAt is an RFC 3339 instant; "" clears the task (and its note).
	NextTaskAt   *string `json:"next_task_at"`
	NextTaskNote *string `json:"next_task_note"`
}

// salesFeatures are the parts of the sales screens that depend on the customer profile: the X2 order (an integration)
// and direcionamento (a retail funnel rule). The sales screens hide what the organization does not use.
type salesFeatures struct {
	XProcess       bool `json:"xprocess"`
	Direcionamento bool `json:"direcionamento"`
	// SLA: the organization's sales SLA switch (the stage editor warns that sla_days do nothing while it is off).
	SLA bool `json:"sla"`
}

// salesDirecionamentoEnabled: on unless the organization turned it off (the default keeps the retail flow as it was).
func (a *App) salesDirecionamentoEnabled(orgID uuid.UUID) bool {
	var org models.Organization
	if err := a.DB.Select("id", "settings").Where("id = ?", orgID).First(&org).Error; err != nil {
		return true
	}
	if v, ok := org.Settings["sales_direcionamento_enabled"].(bool); ok {
		return v
	}
	return true
}

// GetSalesFeatures needs only sales read access (the integration settings are admin-only) and reveals nothing but
// yes/no flags.
func (a *App) GetSalesFeatures(r *fastglue.Request) error {
	orgID, _, err := a.requireAuth(r, models.ResourceSalesOpportunities, models.ActionRead)
	if err != nil {
		return nil
	}
	var n int64
	a.DB.Model(&models.XProcessIntegration{}).Where("organization_id = ? AND is_active = ?", orgID, true).Count(&n)
	sla := false
	if s, err := a.getChatbotSettingsCached(orgID, ""); err == nil {
		sla = s.SLA.SalesOpportunityEnabled
	}
	return r.SendEnvelope(salesFeatures{XProcess: n > 0, Direcionamento: a.salesDirecionamentoEnabled(orgID), SLA: sla})
}

// validateSalesQuantities checks the numeric fields of a request and returns the
// message for a 400, or "" when they are fine.
func validateSalesQuantities(estimatedValue, estimatedQty, realizedValue, realizedQty *float64) string {
	for _, v := range []*float64{estimatedValue, realizedValue} {
		if v != nil && !validSalesMoney(*v) {
			return "values must be non-negative numbers"
		}
	}
	for _, q := range []*float64{estimatedQty, realizedQty} {
		if q != nil && !validSalesQuantity(*q) {
			return "quantities must be non-negative with at most 3 decimal places"
		}
	}
	return ""
}

// UpdateSalesOpportunityDetails edits plain fields filled in by the agent (spec
// §4), not a funnel transition. It writes no SalesOpportunityEvent.
//
//   - Open opportunity: interest, estimated_value, estimated_quantity and
//     unit_of_measure (the commercial expectation).
//   - Converted opportunity: only realized_value and realized_quantity (what
//     actually happened, filled by hand; when X2 has the order it overwrites
//     realized_value on reconciliation, see reconcileXProcessLink).
//   - Any other status, or fields that do not belong to the current status: 400.
func (a *App) UpdateSalesOpportunityDetails(r *fastglue.Request) error {
	orgID, userID, err := a.requireAuth(r, models.ResourceSalesOpportunities, models.ActionWrite)
	if err != nil {
		return nil
	}
	opp, err := a.loadAuthorizedSalesOpportunity(r, orgID, userID)
	if err != nil {
		return nil
	}

	var req updateSalesOpportunityDetailsRequest
	if err := a.decodeRequest(r, &req); err != nil {
		return nil
	}

	touchesRealized := req.RealizedValue != nil || req.RealizedQuantity != nil || req.InvoiceNumber != nil || req.OrderNumber != nil
	required := models.SalesOpportunityStatusAberta
	switch {
	case opp.Status == models.SalesOpportunityStatusAberta:
		if touchesRealized {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Realized values can only be set on converted opportunities", nil, "")
		}
	case opp.Status == models.SalesOpportunityStatusConvertida && touchesRealized:
		required = models.SalesOpportunityStatusConvertida
		if req.Interest != nil || req.EstimatedValue != nil || req.EstimatedQuantity != nil || req.UnitOfMeasure != nil || req.NextTaskAt != nil || req.NextTaskNote != nil {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Only open opportunities can be edited", nil, "")
		}
	default:
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Only open opportunities can be edited", nil, "")
	}

	if msg := validateSalesQuantities(req.EstimatedValue, req.EstimatedQuantity, req.RealizedValue, req.RealizedQuantity); msg != "" {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, msg, nil, "")
	}
	unitSet, unit, unitOK := parseSalesUnit(req.UnitOfMeasure)
	if !unitOK {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "unit_of_measure must be one of: UN, M, M2, KG, PCT, CX", nil, "")
	}

	updates := map[string]any{}
	if req.Interest != nil {
		updates["interest"] = *req.Interest
	}
	if req.EstimatedValue != nil {
		updates["estimated_value"] = *req.EstimatedValue
	}
	if req.EstimatedQuantity != nil {
		updates["estimated_quantity"] = *req.EstimatedQuantity
	}
	if unitSet {
		updates["unit_of_measure"] = unit // nil clears it
	}
	if req.NextTaskAt != nil {
		if *req.NextTaskAt == "" {
			updates["next_task_at"] = nil
			updates["next_task_note"] = ""
		} else {
			at, perr := time.Parse(time.RFC3339, *req.NextTaskAt)
			if perr != nil {
				return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "next_task_at must be an RFC 3339 date and time", nil, "")
			}
			updates["next_task_at"] = at
		}
	}
	// a note belongs to a task: without a date (in the request or already stored) there is nothing to attach it to
	hasTask := (req.NextTaskAt != nil && *req.NextTaskAt != "") || (req.NextTaskAt == nil && opp.NextTaskAt != nil)
	if req.NextTaskNote != nil && hasTask {
		note := strings.TrimSpace(*req.NextTaskNote)
		if len([]rune(note)) > 200 {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "next_task_note is limited to 200 characters", nil, "")
		}
		updates["next_task_note"] = note
	}
	if req.RealizedValue != nil {
		updates["realized_value"] = *req.RealizedValue
	}
	if req.RealizedQuantity != nil {
		updates["realized_quantity"] = *req.RealizedQuantity
	}
	if msg := addSaleDocumentUpdates(updates, req.InvoiceNumber, req.OrderNumber); msg != "" {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, msg, nil, "")
	}
	if len(updates) == 0 {
		return a.sendOpportunity(r, orgID, opp)
	}

	// Same TOCTOU guard as the other mutating handlers (finding 8): re-check
	// the status atomically in the WHERE clause instead of trusting the Go
	// read above, so a concurrent convert/lose landing between that read and
	// this write can't silently let a closed opportunity's fields change.
	result := a.DB.Model(&models.SalesOpportunity{}).
		Where("id = ? AND status = ?", opp.ID, required).
		Updates(updates)
	if result.Error != nil {
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to update opportunity", nil, "")
	}
	if result.RowsAffected == 0 {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Only open opportunities can be edited", nil, "")
	}

	a.DB.First(opp, "id = ?", opp.ID)
	return a.sendOpportunity(r, orgID, opp)
}

type convertSalesOpportunityRequest struct {
	RealizedValue    *float64 `json:"realized_value"`
	RealizedQuantity *float64 `json:"realized_quantity"`
	InvoiceNumber    *string  `json:"invoice_number"`
	OrderNumber      *string  `json:"order_number"`
}

// addSaleDocumentUpdates puts the trimmed NF and order numbers into updates;
// returns a 400 message when one is too long.
func addSaleDocumentUpdates(updates map[string]any, invoice, order *string) string {
	for col, v := range map[string]*string{"invoice_number": invoice, "order_number": order} {
		if v == nil {
			continue
		}
		t := strings.TrimSpace(*v)
		if len([]rune(t)) > 60 {
			return col + " is limited to 60 characters"
		}
		updates[col] = t
	}
	return ""
}

// ConvertSalesOpportunity marks the opportunity converted. Manual only in
// this delivery — conversion_source is always "manual" (spec §2, §9).
// Validates the state machine (spec §5.1): only aberta -> convertida; stage
// is left untouched, it freezes at whatever value it had on conversion.
//
// The body is optional. realized_value and realized_quantity may be given, but
// are never required, and never touch estimated_value / estimated_quantity.
func (a *App) ConvertSalesOpportunity(r *fastglue.Request) error {
	orgID, userID, err := a.requireAuth(r, models.ResourceSalesOpportunities, models.ActionWrite)
	if err != nil {
		return nil
	}
	opp, err := a.loadAuthorizedSalesOpportunity(r, orgID, userID)
	if err != nil {
		return nil
	}
	if opp.Status != models.SalesOpportunityStatusAberta {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Only open opportunities can be converted", nil, "")
	}

	var req convertSalesOpportunityRequest
	if len(r.RequestCtx.PostBody()) > 0 {
		if err := a.decodeRequest(r, &req); err != nil {
			return nil
		}
		if msg := validateSalesQuantities(nil, nil, req.RealizedValue, req.RealizedQuantity); msg != "" {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, msg, nil, "")
		}
	}

	now := time.Now()
	source := models.SalesConversionSourceManual
	// Finding 8 (TOCTOU): re-check status=aberta atomically — this is the
	// pair to LoseSalesOpportunity's own guard below; without it, two
	// concurrent convert+lose (or convert+convert) requests on the same
	// opportunity could both pass the Go-level check and both write.
	updates := map[string]any{
		"status":            models.SalesOpportunityStatusConvertida,
		"conversion_source": source, "converted_at": now,
		"sla_breached": false,
	}
	if req.RealizedValue != nil {
		updates["realized_value"] = *req.RealizedValue
	}
	if req.RealizedQuantity != nil {
		updates["realized_quantity"] = *req.RealizedQuantity
	}
	if msg := addSaleDocumentUpdates(updates, req.InvoiceNumber, req.OrderNumber); msg != "" {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, msg, nil, "")
	}
	result := a.DB.Model(&models.SalesOpportunity{}).
		Where("id = ? AND status = ?", opp.ID, models.SalesOpportunityStatusAberta).
		Updates(updates)
	if result.Error != nil {
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to convert opportunity", nil, "")
	}
	if result.RowsAffected == 0 {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Only open opportunities can be converted", nil, "")
	}
	if err := a.DB.Create(&models.SalesOpportunityEvent{
		OrganizationID: orgID, SalesOpportunityID: opp.ID, Type: models.SalesOpportunityEventConverted,
		Source: models.SalesOpportunityEventSourceManual, CreatedByID: &userID,
	}).Error; err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to record event", nil, "")
	}

	a.DB.First(opp, "id = ?", opp.ID)
	return a.sendOpportunity(r, orgID, opp)
}

type loseSalesOpportunityRequest struct {
	LossReason string `json:"loss_reason"`
	LossNotes  string `json:"loss_notes"`
}

// LoseSalesOpportunity marks the opportunity lost. loss_reason is required
// and must be one of the closed list (spec §4, §5.1). Validates the state
// machine (spec §5.1): only aberta -> perdida; stage is left untouched.
func (a *App) LoseSalesOpportunity(r *fastglue.Request) error {
	orgID, userID, err := a.requireAuth(r, models.ResourceSalesOpportunities, models.ActionWrite)
	if err != nil {
		return nil
	}
	opp, err := a.loadAuthorizedSalesOpportunity(r, orgID, userID)
	if err != nil {
		return nil
	}
	if opp.Status != models.SalesOpportunityStatusAberta {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Only open opportunities can be marked lost", nil, "")
	}

	var req loseSalesOpportunityRequest
	if err := a.decodeRequest(r, &req); err != nil {
		return nil
	}
	reason := models.SalesLossReason(req.LossReason)
	if !models.ValidSalesLossReasons[reason] {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "loss_reason is required and must be a valid reason", nil, "")
	}

	now := time.Now()
	// Finding 8 (TOCTOU): re-check status=aberta atomically, same reasoning
	// as ConvertSalesOpportunity above.
	result := a.DB.Model(&models.SalesOpportunity{}).
		Where("id = ? AND status = ?", opp.ID, models.SalesOpportunityStatusAberta).
		Updates(map[string]any{
			"status":      models.SalesOpportunityStatusPerdida,
			"loss_reason": reason, "loss_notes": req.LossNotes, "lost_at": now,
			"sla_breached": false,
		})
	if result.Error != nil {
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to mark opportunity lost", nil, "")
	}
	if result.RowsAffected == 0 {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Only open opportunities can be marked lost", nil, "")
	}
	if err := a.DB.Create(&models.SalesOpportunityEvent{
		OrganizationID: orgID, SalesOpportunityID: opp.ID, Type: models.SalesOpportunityEventLost,
		Source: models.SalesOpportunityEventSourceManual, CreatedByID: &userID,
	}).Error; err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to record event", nil, "")
	}

	a.DB.First(opp, "id = ?", opp.ID)
	return a.sendOpportunity(r, orgID, opp)
}

// ListSalesOpportunityEvents returns an opportunity's event timeline, oldest first.
func (a *App) ListSalesOpportunityEvents(r *fastglue.Request) error {
	orgID, userID, err := a.requireAuth(r, models.ResourceSalesOpportunities, models.ActionRead)
	if err != nil {
		return nil
	}
	opp, err := a.loadAuthorizedSalesOpportunity(r, orgID, userID)
	if err != nil {
		return nil
	}
	var events []models.SalesOpportunityEvent
	if err := a.DB.Where("sales_opportunity_id = ?", opp.ID).Order("created_at ASC").Find(&events).Error; err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to list events", nil, "")
	}
	return r.SendEnvelope(map[string]any{"events": events})
}

// DeleteSalesOpportunity permanently removes an opportunity regardless of its
// stage/status — mirrors DeleteOccurrence's own super-admin-only pattern
// exactly (sales_opportunities:delete is deliberately absent from every
// system role's default permission list except "admin", which gets it only
// because it's granted every permission — the real gate is IsSuperAdmin,
// which HasPermission already treats as "every permission" anyway, so
// loadAuthorizedSalesOpportunity's own ownership/view_all check is a no-op
// for a super admin and this never 403s on a colleague's opportunity).
func (a *App) DeleteSalesOpportunity(r *fastglue.Request) error {
	orgID, userID, err := a.requireAuth(r, models.ResourceSalesOpportunities, models.ActionDelete)
	if err != nil {
		return nil
	}
	if !a.IsSuperAdmin(userID) {
		return r.SendErrorEnvelope(fasthttp.StatusForbidden, "Only super admins can permanently delete sales opportunities", nil, "")
	}

	opp, err := a.loadAuthorizedSalesOpportunity(r, orgID, userID)
	if err != nil {
		return nil
	}

	snapshot := map[string]any{
		"opportunity_number": opp.OpportunityNumber,
		"contact_id":         opp.ContactID,
		"status":             opp.Status,
		"stage":              opp.Stage,
	}

	txErr := a.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Unscoped().Where("sales_opportunity_id = ?", opp.ID).Delete(&models.SalesOpportunityEvent{}).Error; err != nil {
			return err
		}
		if err := tx.Unscoped().Where("sales_opportunity_id = ?", opp.ID).Delete(&models.SalesOpportunityXProcessLink{}).Error; err != nil {
			return err
		}
		return tx.Unscoped().Delete(&models.SalesOpportunity{}, "id = ?", opp.ID).Error
	})
	if txErr != nil {
		a.Log.Error("Failed to delete sales opportunity", "error", txErr)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to delete sales opportunity", nil, "")
	}

	a.logAudit(orgID, userID, "sales_opportunity", opp.ID, models.AuditActionDeleted, snapshot, nil)
	return r.SendEnvelope(map[string]bool{"deleted": true})
}
