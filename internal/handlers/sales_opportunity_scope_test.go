package handlers_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/handlers"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

// Consolidation T6 (M6): no deal outside the caller's scope is ever read, changed or revealed — not through its id,
// not through filters, not through creation. "Outside" is another organization, or, inside the organization, a deal
// the caller's profile does not see (vendas: own; supervisor_loja: own team; gerente/consulta: all; super admin:
// all). An out-of-scope id answers exactly like an id that does not exist.

type m6Fx struct {
	app     *handlers.App
	orgID   uuid.UUID
	users   map[string]models.User
	stages  []models.CRMStage
	deals   map[string]models.SalesOpportunity // "vendedor" (own of vendedor), "outro" (outside the team), "foreign" (org 2)
	foreign struct {
		orgID uuid.UUID
		stage models.CRMStage
		unit  models.Unit
	}
}

func newM6Fx(t *testing.T) m6Fx {
	t.Helper()
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	f := m6Fx{app: app, orgID: org.ID, users: map[string]models.User{}, deals: map[string]models.SalesOpportunity{}}
	presets := map[string][]string{}
	for _, p := range models.TeamProfiles() {
		presets[p.Key] = p.Permissions
	}
	user := func(orgID uuid.UUID, preset string, opts ...testutil.UserOption) models.User {
		role := testutil.CreateTestRoleWithKeys(t, app.DB, orgID, preset+"-"+uuid.NewString()[:6], presets[preset])
		return *testutil.CreateTestUser(t, app.DB, orgID, append([]testutil.UserOption{testutil.WithRoleID(&role.ID)}, opts...)...)
	}
	f.users["vendedor"] = user(org.ID, "vendas")
	f.users["colega"] = user(org.ID, "vendas")
	f.users["outro"] = user(org.ID, "vendas")
	f.users["supervisor"] = user(org.ID, "supervisor_loja")
	f.users["gerente"] = user(org.ID, "gerente_comercial")
	f.users["consulta"] = user(org.ID, "consulta_comercial")
	adminRole := testutil.CreateAdminRole(t, app.DB, org.ID)
	f.users["superadmin"] = *testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&adminRole.ID), testutil.WithSuperAdmin())

	unit := models.Unit{OrganizationID: org.ID, Name: "Loja M6"}
	require.NoError(t, app.DB.Create(&unit).Error)
	team := models.Team{BaseModel: models.BaseModel{ID: uuid.New()}, OrganizationID: org.ID, Name: "Equipe M6 " + uuid.NewString()[:6],
		IsActive: true, AssignmentStrategy: models.AssignmentStrategyRoundRobin, UnitID: &unit.ID}
	require.NoError(t, app.DB.Create(&team).Error)
	for _, k := range []string{"vendedor", "colega", "supervisor"} {
		require.NoError(t, app.DB.Create(&models.TeamMember{BaseModel: models.BaseModel{ID: uuid.New()}, TeamID: team.ID, UserID: f.users[k].ID, Role: models.TeamRoleAgent}).Error)
	}
	var p models.CRMPipeline
	require.NoError(t, app.DB.Where("organization_id = ? AND is_default", org.ID).First(&p).Error)
	require.NoError(t, app.DB.Where("pipeline_id = ?", p.ID).Order("position").Find(&f.stages).Error)

	other := testutil.CreateTestOrganization(t, app.DB)
	f.foreign.orgID = other.ID
	f.users["estrangeiro"] = user(other.ID, "gerente_comercial")
	require.NoError(t, app.DB.Where("organization_id = ?", other.ID).Order("position").First(&f.foreign.stage).Error)
	f.foreign.unit = models.Unit{OrganizationID: other.ID, Name: "Loja de fora"}
	require.NoError(t, app.DB.Create(&f.foreign.unit).Error)

	f.deals["vendedor"] = f.deal(t, org.ID, f.users["vendedor"], f.stages[0], 777)
	f.deals["outro"] = f.deal(t, org.ID, f.users["outro"], f.stages[0], 888)
	f.deals["foreign"] = f.deal(t, other.ID, f.users["estrangeiro"], f.foreign.stage, 999)
	return f
}

func (f m6Fx) deal(t *testing.T, orgID uuid.UUID, owner models.User, stage models.CRMStage, value float64) models.SalesOpportunity {
	t.Helper()
	c := testutil.CreateTestContact(t, f.app.DB, orgID)
	o := models.SalesOpportunity{OrganizationID: orgID, ContactID: c.ID, OpportunityNumber: "OPP-M6-" + uuid.NewString()[:8],
		Stage: models.SalesOpportunityStagePotencial, StageID: &stage.ID, Status: models.SalesOpportunityStatusAberta,
		AssignedUserID: &owner.ID, StageChangedAt: time.Now(), EstimatedValue: &value, Interest: "segredo-" + uuid.NewString()[:6]}
	require.NoError(t, f.app.DB.Create(&o).Error)
	return o
}

// call runs one handler as user (in user's own organization) against {id}, with a JSON body when given.
func (f m6Fx) call(t *testing.T, user models.User, fn func(*fastglue.Request) error, id string, body map[string]any) (int, string) {
	t.Helper()
	var req *fastglue.Request
	if body != nil {
		req = testutil.NewJSONRequest(t, body)
	} else {
		req = testutil.NewGETRequest(t)
	}
	testutil.SetAuthContext(req, user.OrganizationID, user.ID)
	if id != "" {
		req.RequestCtx.SetUserValue("id", id)
	}
	require.NoError(t, fn(req))
	return testutil.GetResponseStatusCode(req), string(testutil.GetResponseBody(req))
}

// snapshot is everything a denied call must leave as it was: the row and its event count.
func (f m6Fx) snapshot(t *testing.T, id uuid.UUID) string {
	t.Helper()
	var o models.SalesOpportunity
	require.NoError(t, f.app.DB.Unscoped().First(&o, "id = ?", id).Error)
	var events int64
	require.NoError(t, f.app.DB.Model(&models.SalesOpportunityEvent{}).Where("sales_opportunity_id = ?", id).Count(&events).Error)
	var links int64
	require.NoError(t, f.app.DB.Model(&models.SalesOpportunityXProcessLink{}).Where("sales_opportunity_id = ?", id).Count(&links).Error)
	return fmt.Sprintf("%s|%s|%v|%v|%s|%v|%v|%v|%d|%d", o.Status, o.Stage, o.StageID, *o.EstimatedValue, o.Interest, o.Direcionamento,
		o.UpdatedAt.UnixMicro(), o.DeletedAt.Valid, events, links)
}

type m6Endpoint struct {
	name string
	fn   func(a *handlers.App) func(*fastglue.Request) error
	body func(f m6Fx) map[string]any
}

func m6Endpoints() []m6Endpoint {
	none := func(m6Fx) map[string]any { return nil }
	return []m6Endpoint{
		{"GET /:id", func(a *handlers.App) func(*fastglue.Request) error { return a.GetSalesOpportunity }, none},
		{"GET /:id/events", func(a *handlers.App) func(*fastglue.Request) error { return a.ListSalesOpportunityEvents }, none},
		{"PUT /:id/details", func(a *handlers.App) func(*fastglue.Request) error { return a.UpdateSalesOpportunityDetails },
			func(m6Fx) map[string]any { return map[string]any{"interest": "alterado", "estimated_value": 1} }},
		{"PUT /:id/stage", func(a *handlers.App) func(*fastglue.Request) error { return a.ChangeSalesOpportunityStage },
			func(f m6Fx) map[string]any { return map[string]any{"stage_id": f.stages[1].ID} }},
		{"PUT /:id/direcionamento", func(a *handlers.App) func(*fastglue.Request) error { return a.ChangeSalesOpportunityDirecionamento },
			func(m6Fx) map[string]any { return map[string]any{"direcionamento": "whatsapp"} }},
		{"POST /:id/convert", func(a *handlers.App) func(*fastglue.Request) error { return a.ConvertSalesOpportunity },
			func(m6Fx) map[string]any { return map[string]any{} }},
		{"POST /:id/lose", func(a *handlers.App) func(*fastglue.Request) error { return a.LoseSalesOpportunity },
			func(m6Fx) map[string]any { return map[string]any{"loss_reason": "preco"} }},
		{"GET /:id/xprocess-link", func(a *handlers.App) func(*fastglue.Request) error { return a.GetSalesOpportunityXProcessLink }, none},
		{"PUT /:id/xprocess-link", func(a *handlers.App) func(*fastglue.Request) error { return a.UpsertSalesOpportunityXProcessLink },
			func(m6Fx) map[string]any { return map[string]any{"documento": "12345678909", "pedido": "1"} }},
		{"GET /:id/xprocess-candidates", func(a *handlers.App) func(*fastglue.Request) error { return a.ListSalesOpportunityXProcessCandidates }, none},
		{"DELETE /:id", func(a *handlers.App) func(*fastglue.Request) error { return a.DeleteSalesOpportunity }, none},
	}
}

func assertNoTrace(t *testing.T, body string, o models.SalesOpportunity, msg string) {
	t.Helper()
	for _, s := range []string{o.ID.String(), o.OpportunityNumber, o.AssignedUserID.String(), o.ContactID.String(), o.Interest, fmt.Sprint(*o.EstimatedValue)} {
		assert.NotContains(t, body, s, msg)
	}
}

// Every endpoint by id, every profile: a deal outside the scope answers byte for byte like an id that does not
// exist, leaves no trace in the body, and nothing changes in the database.
func TestM6_OutOfScopeDealIsIndistinguishableFromMissingAndUntouched(t *testing.T) {
	f := newM6Fx(t)
	denied := map[string][]string{
		"vendedor":   {"outro", "foreign"},
		"colega":     {"vendedor", "outro", "foreign"},
		"supervisor": {"outro", "foreign"},
		"gerente":    {"foreign"},
		"consulta":   {"foreign"},
		"superadmin": {"foreign"},
	}
	for profile, targets := range denied {
		for _, target := range targets {
			o := f.deals[target]
			before := f.snapshot(t, o.ID)
			for _, ep := range m6Endpoints() {
				t.Run(profile+"→"+target+" "+ep.name, func(t *testing.T) {
					fn := ep.fn(f.app)
					missingCode, missingBody := f.call(t, f.users[profile], fn, uuid.NewString(), ep.body(f))
					code, body := f.call(t, f.users[profile], fn, o.ID.String(), ep.body(f))
					assert.Equal(t, missingCode, code, "same status as a missing id")
					assert.Equal(t, missingBody, body, "same body as a missing id")
					assert.Contains(t, []int{fasthttp.StatusNotFound, fasthttp.StatusForbidden}, code)
					assertNoTrace(t, body, o, "no trace of the deal")
				})
			}
			assert.Equal(t, before, f.snapshot(t, o.ID), "%s on %s: nothing changed", profile, target)
		}
	}
}

// The four commercial profiles and the super admin keep their legitimate access.
func TestM6_ProfilesKeepTheirLegitimateAccess(t *testing.T) {
	f := newM6Fx(t)
	cases := []struct {
		profile, target string
		write           bool
	}{
		{"vendedor", "vendedor", true},
		{"colega", "colega", true},
		{"supervisor", "vendedor", true},
		{"gerente", "outro", true},
		{"consulta", "outro", false},
		{"superadmin", "outro", true},
	}
	f.deals["colega"] = f.deal(t, f.orgID, f.users["colega"], f.stages[0], 10)
	for _, c := range cases {
		t.Run(c.profile, func(t *testing.T) {
			o := f.deals[c.target]
			code, body := f.call(t, f.users[c.profile], f.app.GetSalesOpportunity, o.ID.String(), nil)
			assert.Equal(t, fasthttp.StatusOK, code)
			assert.Contains(t, body, o.ID.String())
			code, _ = f.call(t, f.users[c.profile], f.app.ListSalesOpportunityEvents, o.ID.String(), nil)
			assert.Equal(t, fasthttp.StatusOK, code)
			assert.Contains(t, listIDs(t, scopeFixture{app: f.app, orgID: f.orgID}, f.users[c.profile], nil), o.ID)

			code, _ = f.call(t, f.users[c.profile], f.app.UpdateSalesOpportunityDetails, o.ID.String(), map[string]any{"interest": "ok " + c.profile})
			if c.write {
				assert.Equal(t, fasthttp.StatusOK, code)
			} else {
				assert.Equal(t, fasthttp.StatusForbidden, code, "consulta reads all but writes nothing")
			}
		})
	}
	// Delete stays super admin only (F6).
	victim := f.deal(t, f.orgID, f.users["outro"], f.stages[0], 1)
	code, _ := f.call(t, f.users["gerente"], f.app.DeleteSalesOpportunity, victim.ID.String(), nil)
	assert.Equal(t, fasthttp.StatusForbidden, code)
	code, _ = f.call(t, f.users["superadmin"], f.app.DeleteSalesOpportunity, victim.ID.String(), nil)
	assert.Equal(t, fasthttp.StatusOK, code)
}

// Filters sent by the client never widen the scope: list and summary with another seller, store, contact, stage or
// pipeline id give nothing (or 404 for a foreign pipeline), and the aggregate counts reveal nothing either.
func TestM6_ManipulatedFiltersNeverWidenTheScope(t *testing.T) {
	f := newM6Fx(t)
	fx := scopeFixture{app: f.app, orgID: f.orgID}
	outro := f.deals["outro"]
	summary := func(user models.User, params map[string]string) map[string]any {
		code, body := f.call(t, user, func(r *fastglue.Request) error {
			for k, v := range params {
				testutil.SetQueryParam(r, k, v)
			}
			return f.app.GetSalesOpportunitiesSummary(r)
		}, "", nil)
		require.Equal(t, fasthttp.StatusOK, code)
		var raw struct {
			Data map[string]any `json:"data"`
		}
		require.NoError(t, json.Unmarshal([]byte(body), &raw))
		return raw.Data
	}
	for _, profile := range []string{"vendedor", "supervisor"} {
		own := summary(f.users[profile], nil)
		require.EqualValues(t, 777, own["valor_prospecto"], "%s sees exactly the vendedor's deal", profile)
		for _, params := range []map[string]string{
			{"assigned_user_id": f.users["outro"].ID.String()},
			{"contact_id": outro.ContactID.String()},
			{"assigned_user_id": f.users["estrangeiro"].ID.String()},
			{"contact_id": f.deals["foreign"].ContactID.String()},
			{"unit_id": f.foreign.unit.ID.String()},
			{"stage_id": f.foreign.stage.ID.String()},
		} {
			assert.Empty(t, listIDs(t, fx, f.users[profile], params), "%s %v", profile, params)
			// The summary may ignore a filter it does not know, but never counts past the caller's own scope.
			got := summary(f.users[profile], params)
			for _, k := range []string{"total", "abertas", "valor_prospecto"} {
				assert.LessOrEqual(t, got[k].(float64), own[k].(float64), "%s %v %s", profile, params, k)
			}
		}
	}
	code, _ := f.call(t, f.users["gerente"], func(r *fastglue.Request) error {
		testutil.SetQueryParam(r, "pipeline_id", f.foreign.stage.PipelineID.String())
		return f.app.GetSalesOpportunitiesSummary(r)
	}, "", nil)
	assert.Equal(t, fasthttp.StatusNotFound, code, "a foreign pipeline")

	// Moving an own deal to, or creating one in, another organization's stage is refused and changes nothing.
	own := f.deals["vendedor"]
	before := f.snapshot(t, own.ID)
	code, _ = f.call(t, f.users["vendedor"], f.app.ChangeSalesOpportunityStage, own.ID.String(), map[string]any{"stage_id": f.foreign.stage.ID})
	assert.Equal(t, fasthttp.StatusBadRequest, code)
	assert.Equal(t, before, f.snapshot(t, own.ID))
	c := testutil.CreateTestContact(t, f.app.DB, f.orgID)
	code, _ = f.call(t, f.users["vendedor"], f.app.CreateSalesOpportunity, "", map[string]any{"contact_id": c.ID, "stage_id": f.foreign.stage.ID})
	assert.Equal(t, fasthttp.StatusBadRequest, code)
	code, _ = f.call(t, f.users["vendedor"], f.app.CreateSalesOpportunity, "", map[string]any{"contact_id": f.deals["foreign"].ContactID})
	assert.Equal(t, fasthttp.StatusNotFound, code, "a foreign contact")
}

func createAs(t *testing.T, f m6Fx, user models.User, contactID uuid.UUID, full bool) (int, string) {
	t.Helper()
	req := testutil.NewJSONRequest(t, map[string]any{"contact_id": contactID, "interest": "pedido-de-" + user.ID.String(), "estimated_value": 4321})
	if full { // what the API-key middleware puts in the context: the key's user, role and super admin flag
		testutil.SetFullAuthContext(req, user.OrganizationID, user.ID, user.RoleID, user.IsSuperAdmin)
	} else {
		testutil.SetAuthContext(req, user.OrganizationID, user.ID)
	}
	require.NoError(t, f.app.CreateSalesOpportunity(req))
	return testutil.GetResponseStatusCode(req), string(testutil.GetResponseBody(req))
}

// Creating for a contact whose open deal the caller cannot see: a fixed 409, no data at all. The owner still sees
// the attempt as a "retriggered" event that names no one and carries nothing of the request.
func TestM6_CreateNeverRevealsAnOutOfScopeDeal(t *testing.T) {
	f := newM6Fx(t)
	outro := f.deals["outro"]
	before := f.snapshot(t, outro.ID)
	var alertsBefore int64
	require.NoError(t, f.app.DB.Model(&models.SalesTaskAlert{}).Where("user_id = ?", f.users["vendedor"].ID).Count(&alertsBefore).Error)

	for _, viaKey := range []bool{false, true} {
		code, body := createAs(t, f, f.users["vendedor"], outro.ContactID, viaKey)
		assert.Equal(t, fasthttp.StatusConflict, code, "api key: %v", viaKey)
		var resp map[string]any
		require.NoError(t, json.Unmarshal([]byte(body), &resp))
		assert.Equal(t, "This contact already has an open deal", resp["message"])
		assert.Nil(t, resp["data"])
		assertNoTrace(t, body, outro, "409 body")
		assert.NotContains(t, body, f.users["outro"].FullName)
	}
	var o models.SalesOpportunity
	require.NoError(t, f.app.DB.First(&o, "id = ?", outro.ID).Error)
	assert.Equal(t, outro.Interest, o.Interest, "the request changed nothing on the deal")
	assert.EqualValues(t, 888, *o.EstimatedValue)

	_, events := f.call(t, f.users["outro"], f.app.ListSalesOpportunityEvents, outro.ID.String(), nil)
	assert.Contains(t, events, string(models.SalesOpportunityEventRetriggered))
	assert.NotContains(t, events, f.users["vendedor"].ID.String(), "the event does not name who tried")
	assert.NotContains(t, events, "pedido-de-")
	assert.NotContains(t, events, "4321")

	var alertsAfter int64
	require.NoError(t, f.app.DB.Model(&models.SalesTaskAlert{}).Where("user_id = ?", f.users["vendedor"].ID).Count(&alertsAfter).Error)
	assert.Equal(t, alertsBefore, alertsAfter, "no alert for the one who tried")
	assert.NotEqual(t, before, f.snapshot(t, outro.ID), "the retriggered event is recorded for the owner")

	// Who can see the deal still gets it back (existing: true), as before.
	for _, profile := range []string{"gerente", "superadmin"} {
		code, body := createAs(t, f, f.users[profile], outro.ContactID, false)
		assert.Equal(t, fasthttp.StatusOK, code, profile)
		assert.Contains(t, body, `"existing":true`, profile)
		assert.Contains(t, body, outro.ID.String(), profile)
	}
	code, body := createAs(t, f, f.users["vendedor"], f.deals["vendedor"].ContactID, false)
	assert.Equal(t, fasthttp.StatusOK, code, "own existing deal")
	assert.Contains(t, body, `"existing":true`)
}

// Two sellers creating for the same contact at once: always one new deal and one generic 409 — never a 500, never
// the other's deal (covers both the pre-check and the unique-index fallback).
func TestM6_CreateRaceGivesOneDealAndOneGeneric409(t *testing.T) {
	f := newM6Fx(t)
	for i := 0; i < 20; i++ {
		c := testutil.CreateTestContact(t, f.app.DB, f.orgID)
		start := make(chan struct{})
		var wg sync.WaitGroup
		codes := make([]int, 2)
		bodies := make([]string, 2)
		for j, u := range []models.User{f.users["vendedor"], f.users["outro"]} {
			wg.Add(1)
			go func(j int, u models.User) {
				defer wg.Done()
				req := testutil.NewJSONRequest(t, map[string]any{"contact_id": c.ID})
				testutil.SetAuthContext(req, u.OrganizationID, u.ID)
				<-start
				_ = f.app.CreateSalesOpportunity(req)
				codes[j], bodies[j] = testutil.GetResponseStatusCode(req), string(testutil.GetResponseBody(req))
			}(j, u)
		}
		close(start)
		wg.Wait()
		ok, conflict := -1, -1
		for j := range codes {
			switch codes[j] {
			case fasthttp.StatusOK:
				ok = j
			case fasthttp.StatusConflict:
				conflict = j
			}
		}
		require.True(t, ok >= 0 && conflict >= 0, "round %d: got %v %v", i, codes, bodies)
		assert.Contains(t, bodies[ok], `"existing":false`)
		var winner models.SalesOpportunity
		require.NoError(t, f.app.DB.Where("contact_id = ? AND status = ?", c.ID, models.SalesOpportunityStatusAberta).First(&winner).Error)
		assert.False(t, strings.Contains(bodies[conflict], winner.ID.String()) || strings.Contains(bodies[conflict], winner.OpportunityNumber),
			"round %d: the 409 carries nothing of the winner's deal", i)
	}
}

// Sales widgets count the whole organization; the widget list hides them from callers without view_all, and so must
// fetching one by id (a shared default widget's id is not a secret): it answers like a missing widget.
func TestM6_SalesWidgetByIDNeedsViewAll(t *testing.T) {
	f := newM6Fx(t)
	var widgets []models.Widget
	_, _ = f.call(t, f.users["gerente"], f.app.ListWidgets, "", nil) // seeds the organization's default sales widgets
	require.NoError(t, f.app.DB.Where("organization_id = ? AND data_source = ?", f.orgID, "sales_opportunities").Find(&widgets).Error)
	require.NotEmpty(t, widgets)
	for _, w := range widgets {
		for _, fn := range []func(*fastglue.Request) error{f.app.GetWidgetData, f.app.GetWidget} {
			missingCode, missingBody := f.call(t, f.users["vendedor"], fn, uuid.NewString(), nil)
			code, body := f.call(t, f.users["vendedor"], fn, w.ID.String(), nil)
			assert.Equal(t, missingCode, code, "%s", w.Name)
			assert.Equal(t, missingBody, body, "%s", w.Name)
			code, _ = f.call(t, f.users["gerente"], fn, w.ID.String(), nil)
			assert.Equal(t, fasthttp.StatusOK, code, "gerente keeps %s", w.Name)
		}
	}
	// The gerente still gets the organization's numbers: the open-value widget sums both open deals (777 + 888).
	var openValue models.Widget
	require.NoError(t, f.app.DB.Where("organization_id = ? AND data_source = ? AND metric = ? AND field = ?",
		f.orgID, "sales_opportunities", "sum", "open").First(&openValue).Error)
	code, body := f.call(t, f.users["gerente"], f.app.GetWidgetData, openValue.ID.String(), nil)
	require.Equal(t, fasthttp.StatusOK, code)
	assert.Contains(t, body, `"value":1665`)
	// The all-widgets endpoint, like the list, carries no sales widget for the vendedor.
	_, body = f.call(t, f.users["vendedor"], f.app.GetAllWidgetsData, "", nil)
	for _, w := range widgets {
		assert.NotContains(t, body, w.ID.String())
	}
	assert.NotContains(t, body, "1665")
}
