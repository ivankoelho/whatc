package handlers

import (
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/audit"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// CRM etapa 4: the stage API (spec 2026-12-07-crm-pipeline-etapas §4.1, §4.4). Reading needs
// sales_opportunities:read (whoever sees the board needs its columns); changing needs crm.stages.
//
// Lock order, everywhere a stage and a deal are both locked: stage rows first, then deal rows.
// Deleting locks the stage and its destination FOR UPDATE; moving and creating a deal lock the
// target stage FOR SHARE before the deal. A deal entering a stage being deleted waits, then sees it
// deleted and is refused; it never lands in a deleted stage.

const (
	crmStageAuditType    = "crm_stage"
	crmPipelineAuditType = "crm_pipeline"
)

var stageColorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

type crmStageRequest struct {
	Name                   string `json:"name"`
	Color                  string `json:"color"`
	Position               *int   `json:"position"` // create only; nil = last
	RequiresDirecionamento bool   `json:"requires_direcionamento"`
	SLADays                *int   `json:"sla_days"` // null = no SLA
}

func (q *crmStageRequest) validate() string {
	q.Name = strings.TrimSpace(q.Name)
	switch {
	case q.Name == "":
		return "name is required"
	case utf8.RuneCountInString(q.Name) > 100:
		return "name must have at most 100 characters"
	case !stageColorRe.MatchString(q.Color):
		return "color must be #RRGGBB"
	case q.SLADays != nil && (*q.SLADays < 1 || *q.SLADays > 365):
		return "sla_days must be between 1 and 365"
	}
	return ""
}

// ListCRMPipelines returns the organization's pipelines with their live stages in board order.
// Always a list, even with one pipeline (ajuste C).
func (a *App) ListCRMPipelines(r *fastglue.Request) error {
	orgID, _, err := a.requireAuth(r, models.ResourceSalesOpportunities, models.ActionRead)
	if err != nil {
		return nil
	}
	var pipelines []models.CRMPipeline
	if err := a.DB.Where("organization_id = ?", orgID).
		Preload("Stages", func(db *gorm.DB) *gorm.DB { return db.Order("position, created_at") }).
		Order("is_default DESC, created_at").Find(&pipelines).Error; err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to load pipelines", nil, "")
	}
	return r.SendEnvelope(map[string]any{"pipelines": pipelines})
}

// lockPipeline locks the pipeline row: every change to a pipeline's stages serializes on it,
// so positions, the last-stage check and the order list are never computed from a stale read.
func lockPipeline(tx *gorm.DB, orgID, pipelineID uuid.UUID) error {
	var p models.CRMPipeline
	return tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").
		Where("id = ? AND organization_id = ?", pipelineID, orgID).First(&p).Error
}

// renumber writes positions 0..n-1 in the given order.
func renumber(tx *gorm.DB, stages []models.CRMStage) error {
	for i := range stages {
		if stages[i].Position == i {
			continue
		}
		if err := tx.Model(&models.CRMStage{}).Where("id = ?", stages[i].ID).Update("position", i).Error; err != nil {
			return err
		}
		stages[i].Position = i
	}
	return nil
}

// CreateCRMStage inserts a stage at position (default: last) and shifts the ones after it.
func (a *App) CreateCRMStage(r *fastglue.Request) error {
	orgID, userID, err := a.requireAuth(r, models.ResourceCRMStages, models.ActionWrite)
	if err != nil {
		return nil
	}
	pipelineID, err := parsePathUUID(r, "id", "pipeline")
	if err != nil {
		return nil
	}
	if _, err := findByIDAndOrg[models.CRMPipeline](a.DB, r, pipelineID, orgID, "Pipeline"); err != nil {
		return nil
	}
	var req crmStageRequest
	if err := a.decodeRequest(r, &req); err != nil {
		return nil
	}
	if msg := req.validate(); msg != "" {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, msg, nil, "")
	}

	stage := models.CRMStage{
		BaseModel:      models.BaseModel{ID: uuid.New()},
		OrganizationID: orgID, PipelineID: pipelineID, Name: req.Name, Color: req.Color,
		RequiresDirecionamento: req.RequiresDirecionamento, SLADays: req.SLADays,
	}
	err = a.DB.Transaction(func(tx *gorm.DB) error {
		if err := lockPipeline(tx, orgID, pipelineID); err != nil {
			return err
		}
		stages, err := pipelineStages(tx, orgID, pipelineID)
		if err != nil {
			return err
		}
		pos := len(stages)
		if req.Position != nil && *req.Position >= 0 && *req.Position < pos {
			pos = *req.Position
		}
		stage.Position = pos
		if err := tx.Create(&stage).Error; err != nil {
			return err
		}
		after := append(append(append([]models.CRMStage{}, stages[:pos]...), stage), stages[pos:]...)
		if err := renumber(tx, after); err != nil {
			return err
		}
		return audit.LogAuditTx(tx, orgID, userID, audit.GetUserName(tx, userID), crmStageAuditType, stage.ID,
			models.AuditActionCreated, audit.ComputeChanges(nil, stage)...)
	})
	if err != nil {
		return a.stageWriteError(r, err, "Failed to create stage")
	}
	return r.SendEnvelope(stage)
}

// UpdateCRMStage renames, recolors and sets the stage rules (requires_direcionamento, sla_days).
// Position changes go through the order endpoint. Past events keep their name snapshot.
func (a *App) UpdateCRMStage(r *fastglue.Request) error {
	orgID, userID, err := a.requireAuth(r, models.ResourceCRMStages, models.ActionWrite)
	if err != nil {
		return nil
	}
	stageID, err := parsePathUUID(r, "id", "stage")
	if err != nil {
		return nil
	}
	if _, err := findByIDAndOrg[models.CRMStage](a.DB, r, stageID, orgID, "Stage"); err != nil {
		return nil
	}
	var req crmStageRequest
	if err := a.decodeRequest(r, &req); err != nil {
		return nil
	}
	if msg := req.validate(); msg != "" {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, msg, nil, "")
	}

	var after models.CRMStage
	err = a.DB.Transaction(func(tx *gorm.DB) error {
		var before models.CRMStage
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND organization_id = ?", stageID, orgID).First(&before).Error; err != nil {
			return err
		}
		after = before
		after.Name, after.Color, after.RequiresDirecionamento, after.SLADays = req.Name, req.Color, req.RequiresDirecionamento, req.SLADays
		// Field by field: audit.ComputeChanges walks only the new JSON, so clearing sla_days (omitempty) would vanish.
		var changes []map[string]any
		field := func(name string, old, new any, differ bool) {
			if differ {
				changes = append(changes, map[string]any{"field": name, "old_value": old, "new_value": new})
			}
		}
		field("name", before.Name, after.Name, before.Name != after.Name)
		field("color", before.Color, after.Color, before.Color != after.Color)
		field("requires_direcionamento", before.RequiresDirecionamento, after.RequiresDirecionamento,
			before.RequiresDirecionamento != after.RequiresDirecionamento)
		field("sla_days", before.SLADays, after.SLADays, (before.SLADays == nil) != (after.SLADays == nil) ||
			(before.SLADays != nil && *before.SLADays != *after.SLADays))
		if len(changes) == 0 {
			return nil
		}
		if err := tx.Model(&models.CRMStage{}).Where("id = ?", stageID).Updates(map[string]any{
			"name": req.Name, "color": req.Color, "requires_direcionamento": req.RequiresDirecionamento, "sla_days": req.SLADays,
		}).Error; err != nil {
			return err
		}
		return audit.LogAuditTx(tx, orgID, userID, audit.GetUserName(tx, userID), crmStageAuditType, stageID,
			models.AuditActionUpdated, changes...)
	})
	if err != nil {
		return a.stageWriteError(r, err, "Failed to update stage")
	}
	return r.SendEnvelope(after)
}

type reorderCRMStagesRequest struct {
	IDs []uuid.UUID `json:"ids"`
}

var errBadStageOrder = errors.New("bad stage order")

// ReorderCRMStages takes the pipeline's complete list of stage ids in the new order. Anything but a
// permutation of the live stages (missing, foreign, repeated) is refused with 400 and nothing changes.
func (a *App) ReorderCRMStages(r *fastglue.Request) error {
	orgID, userID, err := a.requireAuth(r, models.ResourceCRMStages, models.ActionWrite)
	if err != nil {
		return nil
	}
	pipelineID, err := parsePathUUID(r, "id", "pipeline")
	if err != nil {
		return nil
	}
	if _, err := findByIDAndOrg[models.CRMPipeline](a.DB, r, pipelineID, orgID, "Pipeline"); err != nil {
		return nil
	}
	var req reorderCRMStagesRequest
	if err := a.decodeRequest(r, &req); err != nil {
		return nil
	}

	err = a.DB.Transaction(func(tx *gorm.DB) error {
		if err := lockPipeline(tx, orgID, pipelineID); err != nil {
			return err
		}
		stages, err := pipelineStages(tx, orgID, pipelineID)
		if err != nil {
			return err
		}
		byID := make(map[uuid.UUID]models.CRMStage, len(stages))
		oldOrder := make([]string, len(stages))
		for i, s := range stages {
			byID[s.ID] = s
			oldOrder[i] = s.ID.String()
		}
		if len(req.IDs) != len(stages) {
			return errBadStageOrder
		}
		ordered := make([]models.CRMStage, 0, len(stages))
		newOrder := make([]string, 0, len(stages))
		for _, id := range req.IDs {
			s, ok := byID[id]
			if !ok {
				return errBadStageOrder
			}
			delete(byID, id) // a repeat is then "not found"
			ordered = append(ordered, s)
			newOrder = append(newOrder, id.String())
		}
		if strings.Join(oldOrder, ",") == strings.Join(newOrder, ",") {
			return nil
		}
		if err := renumber(tx, ordered); err != nil {
			return err
		}
		return audit.LogAuditTx(tx, orgID, userID, audit.GetUserName(tx, userID), crmPipelineAuditType, pipelineID,
			models.AuditActionUpdated, map[string]any{"field": "stage_order", "old_value": oldOrder, "new_value": newOrder})
	})
	if errors.Is(err, errBadStageOrder) {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "ids must list every stage of the pipeline exactly once", nil, "")
	}
	if err != nil {
		return a.stageWriteError(r, err, "Failed to reorder stages")
	}
	return r.SendEnvelope(map[string]any{"ids": req.IDs})
}

type stageConflict struct {
	msg   string
	deals int64
}

func (e *stageConflict) Error() string { return e.msg }

// DeleteCRMStage soft-deletes a stage. A stage holding any deal (open or closed) needs
// move_to_stage_id, a live stage of the same pipeline; the deals move there in the same
// transaction without restarting their SLA clock (stage_changed_at). Open deals get a
// stage_changed event with source stage_deleted. The last stage of a pipeline cannot be deleted.
// A legacy_key moves to the destination, so every enum value keeps a live stage for the
// compatibility trigger; a destination that already stands for another enum value is refused.
func (a *App) DeleteCRMStage(r *fastglue.Request) error {
	orgID, userID, err := a.requireAuth(r, models.ResourceCRMStages, models.ActionDelete)
	if err != nil {
		return nil
	}
	stageID, err := parsePathUUID(r, "id", "stage")
	if err != nil {
		return nil
	}
	stage, err := findByIDAndOrg[models.CRMStage](a.DB, r, stageID, orgID, "Stage")
	if err != nil {
		return nil
	}
	var destID *uuid.UUID
	if s := string(r.RequestCtx.QueryArgs().Peek("move_to_stage_id")); s != "" {
		id, perr := uuid.Parse(s)
		if perr != nil {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Invalid move_to_stage_id", nil, "")
		}
		destID = &id
	}

	var moved int64
	err = a.DB.Transaction(func(tx *gorm.DB) error {
		if err := lockPipeline(tx, orgID, stage.PipelineID); err != nil {
			return err
		}
		stages, err := pipelineStages(tx, orgID, stage.PipelineID)
		if err != nil {
			return err
		}
		if len(stages) <= 1 {
			return &stageConflict{msg: "The last stage of a pipeline cannot be deleted"}
		}
		// Stages before deals (see the lock order above).
		ids := []uuid.UUID{stageID}
		if destID != nil {
			ids = append(ids, *destID)
		}
		var locked []models.CRMStage
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id IN ? AND organization_id = ? AND pipeline_id = ?", ids, orgID, stage.PipelineID).
			Order("id").Find(&locked).Error; err != nil {
			return err
		}
		var self, dest *models.CRMStage
		for i := range locked {
			switch locked[i].ID {
			case stageID:
				self = &locked[i]
			case derefUUID(destID):
				dest = &locked[i]
			}
		}
		if self == nil {
			return gorm.ErrRecordNotFound // deleted meanwhile
		}
		if destID != nil && (dest == nil || dest.ID == stageID) {
			return errBadDestination
		}

		var deals []models.SalesOpportunity
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("id", "status", "stage", "stage_id").
			Where("organization_id = ? AND stage_id = ?", orgID, stageID).Order("id").Find(&deals).Error; err != nil {
			return err
		}
		if len(deals) > 0 && dest == nil {
			return &stageConflict{msg: "The stage has deals; choose a stage to move them to (move_to_stage_id)", deals: int64(len(deals))}
		}
		if self.LegacyKey != nil && dest != nil && dest.LegacyKey != nil {
			return &stageConflict{msg: "The destination already stands for another legacy stage; choose another destination"}
		}
		if self.LegacyKey != nil && dest == nil {
			return &stageConflict{msg: "This stage stands for a legacy stage; choose a stage to inherit it (move_to_stage_id)"}
		}

		// Remove first: the legacy key and the name index only look at live stages.
		if err := tx.Delete(&models.CRMStage{}, "id = ?", stageID).Error; err != nil {
			return err
		}
		if self.LegacyKey != nil {
			if err := tx.Model(&models.CRMStage{}).Where("id = ?", dest.ID).Update("legacy_key", *self.LegacyKey).Error; err != nil {
				return err
			}
			dest.LegacyKey = self.LegacyKey
		}
		remaining := make([]models.CRMStage, 0, len(stages)-1)
		for _, s := range stages {
			if s.ID == stageID {
				continue
			}
			if dest != nil && s.ID == dest.ID {
				s.LegacyKey = dest.LegacyKey
			}
			remaining = append(remaining, s)
		}
		if err := renumber(tx, remaining); err != nil {
			return err
		}

		if dest != nil && len(deals) > 0 {
			enum := legacyStageFor(remaining, dest.ID)
			// stage_changed_at is left alone: an administrative move does not restart the SLA clock.
			if err := tx.Model(&models.SalesOpportunity{}).
				Where("organization_id = ? AND stage_id = ?", orgID, stageID).
				Updates(map[string]any{"stage_id": dest.ID, "stage": enum}).Error; err != nil {
				return err
			}
			for _, d := range deals {
				if d.Status != models.SalesOpportunityStatusAberta {
					continue
				}
				if err := tx.Create(&models.SalesOpportunityEvent{
					OrganizationID: orgID, SalesOpportunityID: d.ID, Type: models.SalesOpportunityEventStageChanged,
					FromStage: &d.Stage, ToStage: &enum, FromStageID: &stageID, ToStageID: &dest.ID,
					Source: models.SalesOpportunityEventSourceStageDeleted, CreatedByID: &userID,
				}).Error; err != nil {
					return err
				}
			}
		}
		moved = int64(len(deals))

		changes := audit.ComputeChanges(*self, nil)
		changes = append(changes,
			map[string]any{"field": "move_to_stage_id", "old_value": nil, "new_value": destID},
			map[string]any{"field": "moved_deals", "old_value": nil, "new_value": moved})
		return audit.LogAuditTx(tx, orgID, userID, audit.GetUserName(tx, userID), crmStageAuditType, stageID,
			models.AuditActionDeleted, changes...)
	})
	var conflict *stageConflict
	switch {
	case errors.As(err, &conflict):
		return r.SendJSON(fasthttp.StatusConflict, map[string]any{
			"status": "error", "message": conflict.msg, "data": map[string]any{"deals": conflict.deals},
		})
	case errors.Is(err, errBadDestination):
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "move_to_stage_id must be another live stage of the same pipeline", nil, "")
	case err != nil:
		return a.stageWriteError(r, err, "Failed to delete stage")
	}
	return r.SendEnvelope(map[string]any{"deleted": true, "moved_deals": moved})
}

var errBadDestination = errors.New("bad destination stage")

func derefUUID(id *uuid.UUID) uuid.UUID {
	if id == nil {
		return uuid.Nil
	}
	return *id
}

func (a *App) stageWriteError(r *fastglue.Request, err error, msg string) error {
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		return r.SendErrorEnvelope(fasthttp.StatusNotFound, "Stage not found", nil, "")
	case isUniqueNameViolation(err):
		return r.SendErrorEnvelope(fasthttp.StatusConflict, "A stage with this name already exists in the pipeline", nil, "")
	}
	a.Log.Error(msg, "error", err)
	return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, msg, nil, "")
}
