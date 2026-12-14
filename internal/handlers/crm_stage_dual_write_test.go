package handlers_test

import (
	"encoding/json"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/handlers"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
	"gorm.io/gorm"
)

// CRM etapa 3: the sales handlers write stage_id and the legacy enum together.

type crmFixture struct {
	app     *handlers.App
	org     *models.Organization
	agent   *models.User
	stages  []models.CRMStage // the three seeded ones, by position
	contact *models.Contact
}

func newCRMFixture(t *testing.T) *crmFixture {
	t.Helper()
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	role := testutil.CreateTestRoleWithKeys(t, app.DB, org.ID, "agent", []string{"sales_opportunities:read", "sales_opportunities:write"})
	agent := testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&role.ID))
	contact := testutil.CreateTestContact(t, app.DB, org.ID)
	require.NoError(t, app.DB.Model(contact).Update("assigned_user_id", agent.ID).Error)
	var stages []models.CRMStage
	require.NoError(t, app.DB.Where("organization_id = ?", org.ID).Order("position").Find(&stages).Error)
	require.Len(t, stages, 3)
	return &crmFixture{app: app, org: org, agent: agent, stages: stages, contact: contact}
}

// addStage creates a user-made stage (no legacy key) in the default pipeline.
func (f *crmFixture) addStage(t *testing.T, name string, position int, requiresDirecionamento bool, slaDays *int) models.CRMStage {
	t.Helper()
	s := models.CRMStage{
		BaseModel:      models.BaseModel{ID: uuid.New()},
		OrganizationID: f.org.ID, PipelineID: f.stages[0].PipelineID, Name: name, Color: "#10b981",
		Position: position, RequiresDirecionamento: requiresDirecionamento, SLADays: slaDays,
	}
	require.NoError(t, f.app.DB.Create(&s).Error)
	return s
}

func (f *crmFixture) create(t *testing.T) models.SalesOpportunity {
	t.Helper()
	req := testutil.NewJSONRequest(t, map[string]any{"contact_id": f.contact.ID.String(), "interest": "Porcelanato"})
	testutil.SetAuthContext(req, f.org.ID, f.agent.ID)
	require.NoError(t, f.app.CreateSalesOpportunity(req))
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))
	var opp models.SalesOpportunity
	require.NoError(t, f.app.DB.Where("contact_id = ?", f.contact.ID).First(&opp).Error)
	return opp
}

func (f *crmFixture) move(t *testing.T, oppID uuid.UUID, body map[string]any) *fasthttp.RequestCtx {
	t.Helper()
	req := testutil.NewJSONRequest(t, body)
	testutil.SetAuthContext(req, f.org.ID, f.agent.ID)
	req.RequestCtx.SetUserValue("id", oppID.String())
	require.NoError(t, f.app.ChangeSalesOpportunityStage(req))
	return req.RequestCtx
}

func reload(t *testing.T, db *gorm.DB, id uuid.UUID) models.SalesOpportunity {
	t.Helper()
	var o models.SalesOpportunity
	require.NoError(t, db.First(&o, "id = ?", id).Error)
	return o
}

func TestCRMDualWrite_MoveByStageIDToCustomStage(t *testing.T) {
	f := newCRMFixture(t)
	medicao := f.addStage(t, "Medição", 3, false, nil) // after Direcionada
	opp := f.create(t)

	ctx := f.move(t, opp.ID, map[string]any{"stage_id": medicao.ID.String()})
	require.Equal(t, fasthttp.StatusOK, ctx.Response.StatusCode(), string(ctx.Response.Body()))

	got := reload(t, f.app.DB, opp.ID)
	require.NotNil(t, got.StageID)
	assert.Equal(t, medicao.ID, *got.StageID)
	assert.Equal(t, models.SalesOpportunityStageDirecionada, got.Stage, "custom stage keeps the nearest legacy enum to its left")

	var ev models.SalesOpportunityEvent
	require.NoError(t, f.app.DB.Where("sales_opportunity_id = ? AND type = ?", opp.ID, models.SalesOpportunityEventStageChanged).First(&ev).Error)
	require.NotNil(t, ev.ToStageID)
	assert.Equal(t, medicao.ID, *ev.ToStageID)
	assert.Equal(t, "Medição", *ev.ToStageName)
	assert.Equal(t, f.stages[0].ID, *ev.FromStageID)

	// the API now exposes stage_id
	var env struct {
		Data map[string]any `json:"data"`
	}
	require.NoError(t, json.Unmarshal(ctx.Response.Body(), &env))
	assert.Equal(t, medicao.ID.String(), env.Data["stage_id"])
}

func TestCRMDualWrite_LegacyStageStillWorks(t *testing.T) {
	f := newCRMFixture(t)
	opp := f.create(t)
	ctx := f.move(t, opp.ID, map[string]any{"stage": "abrir_orcamento"})
	require.Equal(t, fasthttp.StatusOK, ctx.Response.StatusCode())
	got := reload(t, f.app.DB, opp.ID)
	assert.Equal(t, f.stages[1].ID, *got.StageID)
	assert.Equal(t, models.SalesOpportunityStageAbrirOrcamento, got.Stage)

	assert.Equal(t, fasthttp.StatusBadRequest, f.move(t, opp.ID, map[string]any{"stage": "ganho"}).Response.StatusCode())
	assert.Equal(t, fasthttp.StatusBadRequest, f.move(t, opp.ID, map[string]any{}).Response.StatusCode())
}

func TestCRMDualWrite_SameStageIsNoOp(t *testing.T) {
	f := newCRMFixture(t)
	opp := f.create(t)
	require.Equal(t, fasthttp.StatusOK, f.move(t, opp.ID, map[string]any{"stage_id": f.stages[0].ID.String()}).Response.StatusCode())
	var n int64
	f.app.DB.Model(&models.SalesOpportunityEvent{}).Where("sales_opportunity_id = ? AND type = ?", opp.ID, models.SalesOpportunityEventStageChanged).Count(&n)
	assert.Zero(t, n)
	assert.Equal(t, opp.StageChangedAt.Unix(), reload(t, f.app.DB, opp.ID).StageChangedAt.Unix())
}

func TestCRMDualWrite_RejectsStageOfAnotherOrganization(t *testing.T) {
	f := newCRMFixture(t)
	opp := f.create(t)
	other := testutil.CreateTestOrganization(t, f.app.DB)
	var foreign models.CRMStage
	require.NoError(t, f.app.DB.Where("organization_id = ?", other.ID).Order("position").First(&foreign).Error)

	assert.Equal(t, fasthttp.StatusBadRequest, f.move(t, opp.ID, map[string]any{"stage_id": foreign.ID.String()}).Response.StatusCode())
	assert.Equal(t, f.stages[0].ID, *reload(t, f.app.DB, opp.ID).StageID)
}

// Direcionamento is required by the stage's property (and still gated by the org switch), not by the name.
func TestCRMDualWrite_DirecionamentoFollowsTheStage(t *testing.T) {
	f := newCRMFixture(t)
	visita := f.addStage(t, "Visita técnica", 3, true, nil)
	opp := f.create(t)

	assert.Equal(t, fasthttp.StatusBadRequest, f.move(t, opp.ID, map[string]any{"stage_id": visita.ID.String()}).Response.StatusCode(),
		"custom stage that requires direcionamento")

	// Direcionada without the requirement: enters without direcionamento
	require.NoError(t, f.app.DB.Model(&models.CRMStage{}).Where("id = ?", f.stages[2].ID).Update("requires_direcionamento", false).Error)
	assert.Equal(t, fasthttp.StatusOK, f.move(t, opp.ID, map[string]any{"stage": "direcionada"}).Response.StatusCode())

	// org switch off: no stage requires it
	require.NoError(t, f.app.DB.Model(f.org).Update("settings", models.JSONB{"sales_direcionamento_enabled": false}).Error)
	assert.Equal(t, fasthttp.StatusOK, f.move(t, opp.ID, map[string]any{"stage_id": visita.ID.String()}).Response.StatusCode())
}

// Leaving any stage clears the SLA flag: the clock is per stage.
func TestCRMDualWrite_MoveClearsSLAFlag(t *testing.T) {
	f := newCRMFixture(t)
	opp := f.create(t)
	require.NoError(t, f.app.DB.Model(&opp).Update("sla_breached", true).Error)
	require.Equal(t, fasthttp.StatusOK, f.move(t, opp.ID, map[string]any{"stage": "abrir_orcamento"}).Response.StatusCode())
	assert.False(t, reload(t, f.app.DB, opp.ID).SLABreached)
}

// New opportunities start in the first stage of the default pipeline, whatever it is.
func TestCRMDualWrite_CreateUsesFirstStage(t *testing.T) {
	f := newCRMFixture(t)
	triagem := f.addStage(t, "Triagem", -1, false, nil)
	opp := f.create(t)
	require.NotNil(t, opp.StageID)
	assert.Equal(t, triagem.ID, *opp.StageID)
	assert.Equal(t, models.SalesOpportunityStagePotencial, opp.Stage, "no legacy stage to its left: potencial")
}

func TestCRMDualWrite_ListFiltersByStageID(t *testing.T) {
	f := newCRMFixture(t)
	opp := f.create(t)
	list := func(q string) (int, map[string]any) {
		req := testutil.NewGETRequest(t)
		req.RequestCtx.QueryArgs().Parse(q)
		testutil.SetAuthContext(req, f.org.ID, f.agent.ID)
		require.NoError(t, f.app.ListSalesOpportunities(req))
		var env struct {
			Data map[string]any `json:"data"`
		}
		_ = json.Unmarshal(req.RequestCtx.Response.Body(), &env)
		return req.RequestCtx.Response.StatusCode(), env.Data
	}
	code, data := list("stage_id=" + f.stages[0].ID.String())
	require.Equal(t, fasthttp.StatusOK, code)
	assert.EqualValues(t, 1, data["total"])
	_, data = list("stage_id=" + f.stages[1].ID.String())
	assert.EqualValues(t, 0, data["total"])
	_, data = list("stage=potencial")
	assert.EqualValues(t, 1, data["total"], "legacy filter intact")
	code, _ = list("stage_id=nope")
	assert.Equal(t, fasthttp.StatusBadRequest, code)
	_ = opp
}

// Validation (etapa 3 review): each move writes exactly one event, and its ids and name snapshots agree with the
// stages and with the previous event.
func TestCRMDualWrite_OneEventPerMoveWithConsistentSnapshots(t *testing.T) {
	f := newCRMFixture(t)
	medicao := f.addStage(t, "Medição", 3, false, nil)
	opp := f.create(t)
	path := []uuid.UUID{f.stages[1].ID, medicao.ID, f.stages[0].ID}
	for _, id := range path {
		require.Equal(t, fasthttp.StatusOK, f.move(t, opp.ID, map[string]any{"stage_id": id.String()}).Response.StatusCode())
	}
	assertEventChain(t, f, opp.ID, f.stages[0].ID, path)
}

// Two moves racing on the same opportunity: the row lock serializes them, so stage and stage_id always agree and
// every event's "from" is the previous event's "to".
func TestCRMDualWrite_ConcurrentMovesStayConsistent(t *testing.T) {
	f := newCRMFixture(t)
	medicao := f.addStage(t, "Medição", 3, false, nil)
	opp := f.create(t)
	targets := []uuid.UUID{f.stages[1].ID, medicao.ID}

	for round := 0; round < 10; round++ {
		reqs := make([]*fasthttp.RequestCtx, 2)
		calls := make([]func(), 2)
		for i, id := range targets {
			req := testutil.NewJSONRequest(t, map[string]any{"stage_id": id.String()})
			testutil.SetAuthContext(req, f.org.ID, f.agent.ID)
			req.RequestCtx.SetUserValue("id", opp.ID.String())
			reqs[i] = req.RequestCtx
			calls[i] = func() { _ = f.app.ChangeSalesOpportunityStage(req) }
		}
		var wg sync.WaitGroup
		for _, c := range calls {
			wg.Add(1)
			go func(c func()) { defer wg.Done(); c() }(c)
		}
		wg.Wait()
		for _, rc := range reqs {
			require.Equal(t, fasthttp.StatusOK, rc.Response.StatusCode(), string(rc.Response.Body()))
		}
		got := reload(t, f.app.DB, opp.ID)
		require.NotNil(t, got.StageID)
		want := map[uuid.UUID]models.SalesOpportunityStage{
			f.stages[1].ID: models.SalesOpportunityStageAbrirOrcamento,
			medicao.ID:     models.SalesOpportunityStageDirecionada,
		}[*got.StageID]
		require.Equal(t, want, got.Stage, "round %d: stage and stage_id diverged", round)
	}
	assertEventChain(t, f, opp.ID, f.stages[0].ID, nil)
}

// assertEventChain checks the stage_changed events of an opportunity in order: the first leaves start, each one
// leaves where the previous arrived, ids and enum agree, and the name snapshots are the stages' names. A non-nil
// path is the exact sequence of arrivals.
func assertEventChain(t *testing.T, f *crmFixture, oppID, start uuid.UUID, path []uuid.UUID) {
	t.Helper()
	var all []models.CRMStage
	require.NoError(t, f.app.DB.Where("organization_id = ?", f.org.ID).Find(&all).Error)
	byID := map[uuid.UUID]models.CRMStage{}
	for _, s := range all {
		byID[s.ID] = s
	}
	var events []models.SalesOpportunityEvent
	require.NoError(t, f.app.DB.Where("sales_opportunity_id = ? AND type = ?", oppID, models.SalesOpportunityEventStageChanged).
		Order("created_at, id").Find(&events).Error)
	if path != nil {
		require.Len(t, events, len(path), "one event per move, no duplicates")
	}
	prev := start
	for i, ev := range events {
		require.NotNil(t, ev.FromStageID)
		require.NotNil(t, ev.ToStageID)
		assert.Equal(t, prev, *ev.FromStageID, "event %d leaves where the previous arrived", i)
		if path != nil {
			assert.Equal(t, path[i], *ev.ToStageID)
		}
		assert.Equal(t, byID[*ev.FromStageID].Name, *ev.FromStageName)
		assert.Equal(t, byID[*ev.ToStageID].Name, *ev.ToStageName)
		prev = *ev.ToStageID
	}
	assert.Equal(t, prev, *reload(t, f.app.DB, oppID).StageID, "the last event arrives where the opportunity is")
}

// Compatibility: an opportunity in a user-made stage still works with the legacy filter, the legacy move, and
// convert / lose.
func TestCRMDualWrite_LegacyPathsWithCustomStage(t *testing.T) {
	f := newCRMFixture(t)
	medicao := f.addStage(t, "Medição", 3, false, nil)
	opp := f.create(t)
	require.Equal(t, fasthttp.StatusOK, f.move(t, opp.ID, map[string]any{"stage_id": medicao.ID.String()}).Response.StatusCode())

	// the Central de Vendas board filters by the enum
	req := testutil.NewGETRequest(t)
	req.RequestCtx.QueryArgs().Parse("stage=direcionada")
	testutil.SetAuthContext(req, f.org.ID, f.agent.ID)
	require.NoError(t, f.app.ListSalesOpportunities(req))
	var env struct {
		Data struct {
			Total int64 `json:"total"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(req.RequestCtx.Response.Body(), &env))
	assert.EqualValues(t, 1, env.Data.Total)

	// a legacy move out of a custom stage
	require.Equal(t, fasthttp.StatusOK, f.move(t, opp.ID, map[string]any{"stage": "potencial"}).Response.StatusCode())
	assert.Equal(t, f.stages[0].ID, *reload(t, f.app.DB, opp.ID).StageID)

	// convert from a custom stage keeps the stage
	require.Equal(t, fasthttp.StatusOK, f.move(t, opp.ID, map[string]any{"stage_id": medicao.ID.String()}).Response.StatusCode())
	conv := testutil.NewJSONRequest(t, map[string]any{})
	testutil.SetAuthContext(conv, f.org.ID, f.agent.ID)
	conv.RequestCtx.SetUserValue("id", opp.ID.String())
	require.NoError(t, f.app.ConvertSalesOpportunity(conv))
	require.Equal(t, fasthttp.StatusOK, conv.RequestCtx.Response.StatusCode(), string(conv.RequestCtx.Response.Body()))
	got := reload(t, f.app.DB, opp.ID)
	assert.Equal(t, models.SalesOpportunityStatusConvertida, got.Status)
	assert.Equal(t, medicao.ID, *got.StageID)
	assert.Equal(t, fasthttp.StatusBadRequest, f.move(t, opp.ID, map[string]any{"stage": "potencial"}).Response.StatusCode(), "closed stays closed")

	// lose from a custom stage
	f.contact = testutil.CreateTestContact(t, f.app.DB, f.org.ID)
	require.NoError(t, f.app.DB.Model(f.contact).Update("assigned_user_id", f.agent.ID).Error)
	opp2 := f.create(t)
	require.Equal(t, fasthttp.StatusOK, f.move(t, opp2.ID, map[string]any{"stage_id": medicao.ID.String()}).Response.StatusCode())
	lose := testutil.NewJSONRequest(t, map[string]any{"loss_reason": string(models.SalesLossReasonPreco)})
	testutil.SetAuthContext(lose, f.org.ID, f.agent.ID)
	lose.RequestCtx.SetUserValue("id", opp2.ID.String())
	require.NoError(t, f.app.LoseSalesOpportunity(lose))
	require.Equal(t, fasthttp.StatusOK, lose.RequestCtx.Response.StatusCode(), string(lose.RequestCtx.Response.Body()))
	assert.Equal(t, models.SalesOpportunityStatusPerdida, reload(t, f.app.DB, opp2.ID).Status)
}

// CRM etapa 5 (D1): "+ Negócio rápido" creates the deal straight in the column's stage.

func (f *crmFixture) createIn(t *testing.T, userID uuid.UUID, stageID string) (*fastglue.Request, uuid.UUID) {
	t.Helper()
	req := testutil.NewJSONRequest(t, map[string]any{"contact_id": f.contact.ID.String(), "interest": "Porcelanato", "stage_id": stageID})
	testutil.SetAuthContext(req, f.org.ID, userID)
	require.NoError(t, f.app.CreateSalesOpportunity(req))
	var out struct {
		ID uuid.UUID `json:"id"`
	}
	if testutil.GetResponseStatusCode(req) == fasthttp.StatusOK {
		testutil.ParseEnvelopeResponse(t, req, &out)
	}
	return req, out.ID
}

func (f *crmFixture) events(t *testing.T, oppID uuid.UUID, typ models.SalesOpportunityEventType) int64 {
	t.Helper()
	var n int64
	require.NoError(t, f.app.DB.Model(&models.SalesOpportunityEvent{}).
		Where("sales_opportunity_id = ? AND type = ?", oppID, typ).Count(&n).Error)
	return n
}

func TestCRMCreateInStage_LandsInTheChosenStage(t *testing.T) {
	f := newCRMFixture(t)
	visita := f.addStage(t, "Visita", 5, false, nil)
	req, id := f.createIn(t, f.agent.ID, visita.ID.String())
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))
	opp := reload(t, f.app.DB, id)
	require.NotNil(t, opp.StageID)
	assert.Equal(t, visita.ID, *opp.StageID)
	assert.Equal(t, models.SalesOpportunityStageDirecionada, opp.Stage, "legacy enum: nearest legacy stage to its left")
	assert.EqualValues(t, 1, f.events(t, id, models.SalesOpportunityEventOpened), "one opened event, no extra move")
	assert.EqualValues(t, 0, f.events(t, id, models.SalesOpportunityEventStageChanged))
	assert.False(t, existingFlag(t, req))
}

// existingFlag reads the create response's "existing" (the contact's open deal came back instead of a new one).
func existingFlag(t *testing.T, req *fastglue.Request) bool {
	t.Helper()
	var out struct {
		ID       uuid.UUID `json:"id"`
		Existing bool      `json:"existing"`
	}
	testutil.ParseEnvelopeResponse(t, req, &out)
	require.NotEqual(t, uuid.Nil, out.ID, "the deal itself is still the response body")
	return out.Existing
}

func TestCRMCreateInStage_RejectsForeignDeletedAndMalformedStages(t *testing.T) {
	f := newCRMFixture(t)
	other := testutil.CreateTestOrganization(t, f.app.DB)
	var foreign models.CRMStage
	require.NoError(t, f.app.DB.Where("organization_id = ?", other.ID).Order("position").First(&foreign).Error)
	gone := f.addStage(t, "Antiga", 5, false, nil)
	require.NoError(t, f.app.DB.Delete(&gone).Error)

	for name, stageID := range map[string]string{"foreign": foreign.ID.String(), "deleted": gone.ID.String(), "malformed": "nope"} {
		req, _ := f.createIn(t, f.agent.ID, stageID)
		assert.Equal(t, fasthttp.StatusBadRequest, testutil.GetResponseStatusCode(req), name)
	}
	var n int64
	require.NoError(t, f.app.DB.Model(&models.SalesOpportunity{}).Where("contact_id = ?", f.contact.ID).Count(&n).Error)
	assert.Zero(t, n, "nothing is created on a rejected stage")
}

// The one-open-deal-per-contact rule wins: the existing deal comes back untouched, in its own stage.
func TestCRMCreateInStage_ExistingOpenDealKeepsItsStage(t *testing.T) {
	f := newCRMFixture(t)
	existing := f.create(t)
	req, id := f.createIn(t, f.agent.ID, f.stages[2].ID.String())
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))
	assert.Equal(t, existing.ID, id)
	assert.Equal(t, f.stages[0].ID, *reload(t, f.app.DB, id).StageID, "stage of the existing deal is not changed")
	assert.EqualValues(t, 1, f.events(t, id, models.SalesOpportunityEventRetriggered))
	assert.True(t, existingFlag(t, req))
}

func TestCRMCreateInStage_ConcurrentCreatesMakeOneDeal(t *testing.T) {
	f := newCRMFixture(t)
	const n = 10
	ids := make([]uuid.UUID, n)
	codes := make([]int, n)
	existing := make([]bool, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			req, id := f.createIn(t, f.agent.ID, f.stages[i%2].ID.String()) // stages[2] (Direcionada) refuses new deals
			ids[i], codes[i] = id, testutil.GetResponseStatusCode(req)
			if codes[i] == fasthttp.StatusOK {
				existing[i] = existingFlag(t, req)
			}
		}(i)
	}
	wg.Wait()
	var open []models.SalesOpportunity
	require.NoError(t, f.app.DB.Where("contact_id = ? AND status = ?", f.contact.ID, models.SalesOpportunityStatusAberta).Find(&open).Error)
	require.Len(t, open, 1)
	for i := range ids {
		assert.Equal(t, fasthttp.StatusOK, codes[i])
		assert.Equal(t, open[0].ID, ids[i], "every caller gets the single open deal")
	}
	assert.EqualValues(t, 1, f.events(t, open[0].ID, models.SalesOpportunityEventOpened))
	assert.EqualValues(t, n-1, f.events(t, open[0].ID, models.SalesOpportunityEventRetriggered))
	assert.EqualValues(t, 0, f.events(t, open[0].ID, models.SalesOpportunityEventStageChanged))
	created := 0
	for _, e := range existing {
		if !e {
			created++
		}
	}
	assert.Equal(t, 1, created, "exactly one caller is told it created the deal; the others get existing=true")
}

// A new deal has no direcionamento, so it can't start in a stage that requires one (moving there would be refused
// too). The contact's existing deal still comes back, unchanged; with the organization's switch off it is allowed.
func TestCRMCreateInStage_StageThatNeedsDirecionamento(t *testing.T) {
	f := newCRMFixture(t)
	direcionada := f.stages[2]
	require.True(t, direcionada.RequiresDirecionamento)

	req, _ := f.createIn(t, f.agent.ID, direcionada.ID.String())
	testutil.AssertErrorResponse(t, req, fasthttp.StatusBadRequest, "requires a direcionamento")
	var n int64
	require.NoError(t, f.app.DB.Model(&models.SalesOpportunity{}).Where("contact_id = ?", f.contact.ID).Count(&n).Error)
	assert.Zero(t, n, "nothing created")

	existing := f.create(t)
	req, id := f.createIn(t, f.agent.ID, direcionada.ID.String())
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))
	assert.Equal(t, existing.ID, id)
	assert.True(t, existingFlag(t, req))
	assert.Equal(t, f.stages[0].ID, *reload(t, f.app.DB, id).StageID)
}

func TestCRMCreateInStage_StageThatNeedsDirecionamento_SwitchOff(t *testing.T) {
	f := newCRMFixture(t)
	require.NoError(t, f.app.DB.Model(f.org).Update("settings", models.JSONB{"sales_direcionamento_enabled": false}).Error)
	req, id := f.createIn(t, f.agent.ID, f.stages[2].ID.String())
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))
	assert.Equal(t, f.stages[2].ID, *reload(t, f.app.DB, id).StageID)
	assert.False(t, existingFlag(t, req))
}

func TestCRMCreateInStage_NeedsSalesWrite(t *testing.T) {
	f := newCRMFixture(t)
	role := testutil.CreateTestRoleWithKeys(t, f.app.DB, f.org.ID, "consulta", []string{"sales_opportunities:read"})
	reader := testutil.CreateTestUser(t, f.app.DB, f.org.ID, testutil.WithRoleID(&role.ID))
	req, _ := f.createIn(t, reader.ID, f.stages[1].ID.String())
	assert.Equal(t, fasthttp.StatusForbidden, testutil.GetResponseStatusCode(req))
}
