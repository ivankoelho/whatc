package handlers_test

import (
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

// CRM etapa 4: the stage API.

type stageAPI struct {
	*crmFixture
	manager *models.User
}

func newStageAPI(t *testing.T) *stageAPI {
	t.Helper()
	f := newCRMFixture(t)
	role := testutil.CreateTestRoleWithKeys(t, f.app.DB, f.org.ID, "manager", []string{
		"sales_opportunities:read", "sales_opportunities:write", "crm.stages:read", "crm.stages:write", "crm.stages:delete",
	})
	return &stageAPI{crmFixture: f, manager: testutil.CreateTestUser(t, f.app.DB, f.org.ID, testutil.WithRoleID(&role.ID))}
}

type call struct {
	user  *models.User
	id    string
	body  any
	query map[string]string
}

func (s *stageAPI) do(t *testing.T, fn func(*fastglue.Request) error, c call) *fastglue.Request {
	t.Helper()
	body := c.body
	if body == nil {
		body = map[string]any{}
	}
	req := testutil.NewJSONRequest(t, body)
	user := c.user
	if user == nil {
		user = s.manager
	}
	testutil.SetAuthContext(req, s.org.ID, user.ID)
	if c.id != "" {
		req.RequestCtx.SetUserValue("id", c.id)
	}
	for k, v := range c.query {
		req.RequestCtx.QueryArgs().Set(k, v)
	}
	require.NoError(t, fn(req))
	return req
}

func status(req *fastglue.Request) int { return testutil.GetResponseStatusCode(req) }

func (s *stageAPI) live(t *testing.T) []models.CRMStage {
	t.Helper()
	var st []models.CRMStage
	require.NoError(t, s.app.DB.Where("pipeline_id = ?", s.stages[0].PipelineID).Order("position").Find(&st).Error)
	return st
}

func names(st []models.CRMStage) []string {
	out := make([]string, len(st))
	for i, s := range st {
		out[i] = s.Name
	}
	return out
}

func (s *stageAPI) audits(t *testing.T, resourceID uuid.UUID) []models.AuditLog {
	t.Helper()
	var logs []models.AuditLog
	require.NoError(t, s.app.DB.Where("organization_id = ? AND resource_id = ?", s.org.ID, resourceID).Find(&logs).Error)
	return logs
}

func (s *stageAPI) createStage(t *testing.T, body map[string]any) models.CRMStage {
	t.Helper()
	req := s.do(t, s.app.CreateCRMStage, call{id: s.stages[0].PipelineID.String(), body: body})
	require.Equal(t, fasthttp.StatusOK, status(req), string(req.RequestCtx.Response.Body()))
	var st models.CRMStage
	testutil.ParseEnvelopeResponse(t, req, &st)
	return st
}

func TestCRMStagesAPI_ListIsOrgScopedAndOrdered(t *testing.T) {
	s := newStageAPI(t)
	testutil.CreateTestOrganization(t, s.app.DB) // another org with its own pipeline

	req := s.do(t, s.app.ListCRMPipelines, call{user: s.agent}) // sales_opportunities:read is enough
	require.Equal(t, fasthttp.StatusOK, status(req))
	var out struct {
		Pipelines []models.CRMPipeline `json:"pipelines"`
	}
	testutil.ParseEnvelopeResponse(t, req, &out)
	require.Len(t, out.Pipelines, 1)
	assert.Equal(t, s.org.ID, out.Pipelines[0].OrganizationID)
	assert.Equal(t, []string{"Potencial", "Abrir orçamento", "Direcionada"}, names(out.Pipelines[0].Stages))

	role := testutil.CreateTestRoleWithKeys(t, s.app.DB, s.org.ID, "nosales", []string{"contacts:read"})
	outsider := testutil.CreateTestUser(t, s.app.DB, s.org.ID, testutil.WithRoleID(&role.ID))
	assert.Equal(t, fasthttp.StatusForbidden, status(s.do(t, s.app.ListCRMPipelines, call{user: outsider})))
}

func TestCRMStagesAPI_CreateInsertsAndShifts(t *testing.T) {
	s := newStageAPI(t)
	medicao := s.createStage(t, map[string]any{"name": "  Medição ", "color": "#10b981", "position": 1, "sla_days": 3})
	assert.Equal(t, "Medição", medicao.Name, "trimmed")
	assert.Equal(t, []string{"Potencial", "Medição", "Abrir orçamento", "Direcionada"}, names(s.live(t)))
	for i, st := range s.live(t) {
		assert.Equal(t, i, st.Position)
	}
	s.createStage(t, map[string]any{"name": "Pós-venda", "color": "#000000"})
	assert.Equal(t, "Pós-venda", names(s.live(t))[4], "no position = last")

	logs := s.audits(t, medicao.ID)
	require.Len(t, logs, 1)
	assert.Equal(t, models.AuditActionCreated, logs[0].Action)

	pid := s.stages[0].PipelineID.String()
	for name, body := range map[string]map[string]any{
		"empty name":    {"name": " ", "color": "#10b981"},
		"bad color":     {"name": "X", "color": "green"},
		"sla zero":      {"name": "X", "color": "#10b981", "sla_days": 0},
		"name too long": {"name": string(make([]rune, 101)), "color": "#10b981"},
	} {
		assert.Equal(t, fasthttp.StatusBadRequest, status(s.do(t, s.app.CreateCRMStage, call{id: pid, body: body})), name)
	}
	assert.Equal(t, fasthttp.StatusConflict, status(s.do(t, s.app.CreateCRMStage, call{id: pid, body: map[string]any{"name": "MEDIÇÃO", "color": "#10b981"}})),
		"names are unique ignoring case")

	other := testutil.CreateTestOrganization(t, s.app.DB)
	var foreign models.CRMPipeline
	require.NoError(t, s.app.DB.Where("organization_id = ?", other.ID).First(&foreign).Error)
	assert.Equal(t, fasthttp.StatusNotFound, status(s.do(t, s.app.CreateCRMStage, call{id: foreign.ID.String(), body: map[string]any{"name": "X", "color": "#10b981"}})))
	assert.Len(t, s.live(t), 5)
}

func TestCRMStagesAPI_UpdateKeepsHistoryNames(t *testing.T) {
	s := newStageAPI(t)
	opp := s.create(t)
	require.Equal(t, fasthttp.StatusOK, s.move(t, opp.ID, map[string]any{"stage_id": s.stages[1].ID.String()}).Response.StatusCode())

	id := s.stages[1].ID.String()
	body := map[string]any{"name": "Orçamento", "color": "#ff0000", "requires_direcionamento": true, "sla_days": 5}
	req := s.do(t, s.app.UpdateCRMStage, call{id: id, body: body})
	require.Equal(t, fasthttp.StatusOK, status(req), string(req.RequestCtx.Response.Body()))

	var st models.CRMStage
	require.NoError(t, s.app.DB.First(&st, "id = ?", id).Error)
	assert.Equal(t, "Orçamento", st.Name)
	assert.True(t, st.RequiresDirecionamento)
	require.NotNil(t, st.SLADays)
	assert.Equal(t, 5, *st.SLADays)
	assert.Equal(t, 1, st.Position, "position only changes through the order endpoint")

	var ev models.SalesOpportunityEvent
	require.NoError(t, s.app.DB.Where("sales_opportunity_id = ? AND type = ?", opp.ID, models.SalesOpportunityEventStageChanged).First(&ev).Error)
	assert.Equal(t, "Abrir orçamento", *ev.ToStageName, "renaming never rewrites past events")

	logs := s.audits(t, s.stages[1].ID)
	require.Len(t, logs, 1)
	raw, _ := json.Marshal(logs[0].Changes)
	assert.Contains(t, string(raw), `"old_value":"Abrir orçamento"`)
	assert.Contains(t, string(raw), `"new_value":"Orçamento"`)

	assert.Equal(t, fasthttp.StatusOK, status(s.do(t, s.app.UpdateCRMStage, call{id: id, body: body})))
	assert.Len(t, s.audits(t, s.stages[1].ID), 1, "an update that changes nothing is not audited")

	body["sla_days"] = nil
	require.Equal(t, fasthttp.StatusOK, status(s.do(t, s.app.UpdateCRMStage, call{id: id, body: body})))
	require.NoError(t, s.app.DB.First(&st, "id = ?", id).Error)
	assert.Nil(t, st.SLADays, "null clears the SLA")

	assert.Equal(t, fasthttp.StatusConflict, status(s.do(t, s.app.UpdateCRMStage, call{id: id, body: map[string]any{"name": "potencial", "color": "#ff0000"}})))
	other := testutil.CreateTestOrganization(t, s.app.DB)
	var foreign models.CRMStage
	require.NoError(t, s.app.DB.Where("organization_id = ?", other.ID).First(&foreign).Error)
	assert.Equal(t, fasthttp.StatusNotFound, status(s.do(t, s.app.UpdateCRMStage, call{id: foreign.ID.String(), body: body})))
}

func TestCRMStagesAPI_ReorderNeedsTheWholePipeline(t *testing.T) {
	s := newStageAPI(t)
	pid := s.stages[0].PipelineID
	a, b, c := s.stages[0].ID, s.stages[1].ID, s.stages[2].ID
	other := testutil.CreateTestOrganization(t, s.app.DB)
	var foreign models.CRMStage
	require.NoError(t, s.app.DB.Where("organization_id = ?", other.ID).First(&foreign).Error)

	for name, ids := range map[string][]uuid.UUID{
		"missing":  {c, b},
		"foreign":  {c, b, foreign.ID},
		"repeated": {c, b, b},
		"extra":    {c, b, a, foreign.ID},
	} {
		assert.Equal(t, fasthttp.StatusBadRequest, status(s.do(t, s.app.ReorderCRMStages, call{id: pid.String(), body: map[string]any{"ids": ids}})), name)
	}
	assert.Equal(t, []string{"Potencial", "Abrir orçamento", "Direcionada"}, names(s.live(t)))

	req := s.do(t, s.app.ReorderCRMStages, call{id: pid.String(), body: map[string]any{"ids": []uuid.UUID{c, a, b}}})
	require.Equal(t, fasthttp.StatusOK, status(req), string(req.RequestCtx.Response.Body()))
	assert.Equal(t, []string{"Direcionada", "Potencial", "Abrir orçamento"}, names(s.live(t)))
	assert.Len(t, s.audits(t, pid), 1)

	require.Equal(t, fasthttp.StatusOK, status(s.do(t, s.app.ReorderCRMStages, call{id: pid.String(), body: map[string]any{"ids": []uuid.UUID{c, a, b}}})))
	assert.Len(t, s.audits(t, pid), 1, "the same order is not audited again")
}

func TestCRMStagesAPI_DeleteMovesDealsWithoutRestartingTheClock(t *testing.T) {
	s := newStageAPI(t)
	x := s.createStage(t, map[string]any{"name": "Medição", "color": "#10b981"})
	open := s.create(t)
	require.Equal(t, fasthttp.StatusOK, s.move(t, open.ID, map[string]any{"stage_id": x.ID.String()}).Response.StatusCode())
	enteredAt := reload(t, s.app.DB, open.ID).StageChangedAt

	closedContact := testutil.CreateTestContact(t, s.app.DB, s.org.ID)
	closed := newOpenOpportunity(t, s.app, s.org.ID, s.agent.ID, closedContact.ID)
	require.NoError(t, s.app.DB.Model(closed).Updates(map[string]any{"stage_id": x.ID, "status": models.SalesOpportunityStatusConvertida}).Error)

	req := s.do(t, s.app.DeleteCRMStage, call{id: x.ID.String()})
	require.Equal(t, fasthttp.StatusConflict, status(req), "deals, open or closed, need a destination")
	assert.Contains(t, string(req.RequestCtx.Response.Body()), `"deals":2`)

	assert.Equal(t, fasthttp.StatusBadRequest, status(s.do(t, s.app.DeleteCRMStage, call{id: x.ID.String(), query: map[string]string{"move_to_stage_id": x.ID.String()}})))
	other := testutil.CreateTestOrganization(t, s.app.DB)
	var foreign models.CRMStage
	require.NoError(t, s.app.DB.Where("organization_id = ?", other.ID).First(&foreign).Error)
	assert.Equal(t, fasthttp.StatusBadRequest, status(s.do(t, s.app.DeleteCRMStage, call{id: x.ID.String(), query: map[string]string{"move_to_stage_id": foreign.ID.String()}})))
	assert.Len(t, s.audits(t, x.ID), 1, "refused deletes leave only the creation")

	time.Sleep(10 * time.Millisecond)
	dest := s.stages[1]
	req = s.do(t, s.app.DeleteCRMStage, call{id: x.ID.String(), query: map[string]string{"move_to_stage_id": dest.ID.String()}})
	require.Equal(t, fasthttp.StatusOK, status(req), string(req.RequestCtx.Response.Body()))

	got := reload(t, s.app.DB, open.ID)
	assert.Equal(t, dest.ID, *got.StageID)
	assert.Equal(t, models.SalesOpportunityStageAbrirOrcamento, got.Stage)
	assert.True(t, enteredAt.Equal(got.StageChangedAt), "an administrative move keeps the SLA clock")
	assert.Equal(t, dest.ID, *reload(t, s.app.DB, closed.ID).StageID)

	var evs []models.SalesOpportunityEvent
	require.NoError(t, s.app.DB.Where("source = ?", models.SalesOpportunityEventSourceStageDeleted).
		Where("sales_opportunity_id IN ?", []uuid.UUID{open.ID, closed.ID}).Find(&evs).Error)
	require.Len(t, evs, 1, "only the open deal gets an event")
	assert.Equal(t, open.ID, evs[0].SalesOpportunityID)
	assert.Equal(t, x.ID, *evs[0].FromStageID)
	assert.Equal(t, "Medição", *evs[0].FromStageName)
	assert.Equal(t, "Abrir orçamento", *evs[0].ToStageName)

	var gone models.CRMStage
	require.NoError(t, s.app.DB.Unscoped().First(&gone, "id = ?", x.ID).Error, "still resolvable by id")
	assert.True(t, gone.DeletedAt.Valid)
	assert.Equal(t, []string{"Potencial", "Abrir orçamento", "Direcionada"}, names(s.live(t)))
	for i, st := range s.live(t) {
		assert.Equal(t, i, st.Position)
	}
	logs := s.audits(t, x.ID)
	require.Len(t, logs, 2, "created + deleted")
	assert.Equal(t, fasthttp.StatusNotFound, status(s.do(t, s.app.DeleteCRMStage, call{id: x.ID.String()})))
	assert.Equal(t, fasthttp.StatusBadRequest, s.move(t, open.ID, map[string]any{"stage_id": x.ID.String()}).Response.StatusCode(),
		"a deleted stage cannot be entered")
}

func TestCRMStagesAPI_LastStageAndLegacyKeys(t *testing.T) {
	s := newStageAPI(t)
	// a second pipeline with a single stage
	p := models.CRMPipeline{BaseModel: models.BaseModel{ID: uuid.New()}, OrganizationID: s.org.ID, Name: "Pós-venda"}
	require.NoError(t, s.app.DB.Create(&p).Error)
	only := models.CRMStage{BaseModel: models.BaseModel{ID: uuid.New()}, OrganizationID: s.org.ID, PipelineID: p.ID, Name: "Única", Color: "#000000"}
	require.NoError(t, s.app.DB.Create(&only).Error)
	assert.Equal(t, fasthttp.StatusConflict, status(s.do(t, s.app.DeleteCRMStage, call{id: only.ID.String()})), "the last stage stays")

	potencial, orcamento, direcionada := s.stages[0], s.stages[1], s.stages[2]
	assert.Equal(t, fasthttp.StatusConflict, status(s.do(t, s.app.DeleteCRMStage, call{id: potencial.ID.String()})),
		"a legacy stage needs an heir even when empty")
	assert.Equal(t, fasthttp.StatusConflict, status(s.do(t, s.app.DeleteCRMStage, call{id: orcamento.ID.String(), query: map[string]string{"move_to_stage_id": direcionada.ID.String()}})),
		"an heir cannot stand for two legacy stages")

	entrada := s.createStage(t, map[string]any{"name": "Entrada", "color": "#10b981", "position": 1})
	req := s.do(t, s.app.DeleteCRMStage, call{id: potencial.ID.String(), query: map[string]string{"move_to_stage_id": entrada.ID.String()}})
	require.Equal(t, fasthttp.StatusOK, status(req), string(req.RequestCtx.Response.Body()))
	var heir models.CRMStage
	require.NoError(t, s.app.DB.First(&heir, "id = ?", entrada.ID).Error)
	require.NotNil(t, heir.LegacyKey)
	assert.Equal(t, models.SalesOpportunityStagePotencial, *heir.LegacyKey)

	// a writer that still sets only the enum lands in the heir, through the compatibility trigger
	contact := testutil.CreateTestContact(t, s.app.DB, s.org.ID)
	legacy := newOpenOpportunity(t, s.app, s.org.ID, s.agent.ID, contact.ID)
	assert.Equal(t, entrada.ID, *reload(t, s.app.DB, legacy.ID).StageID)

	// new deals start in the new first stage
	assert.Equal(t, entrada.ID, *s.create(t).StageID)
}

func TestCRMStagesAPI_PermissionsByProfile(t *testing.T) {
	presets := map[string][]string{}
	for _, p := range models.TeamProfiles() {
		presets[p.Key] = p.Permissions
	}
	cases := []struct {
		profile      string
		keys         []string
		write, purge int
	}{
		{"gerente comercial", presets["gerente_comercial"], fasthttp.StatusOK, fasthttp.StatusOK},
		{"vendedor", presets["vendas"], fasthttp.StatusForbidden, fasthttp.StatusForbidden},
		{"consulta", presets["consulta_comercial"], fasthttp.StatusForbidden, fasthttp.StatusForbidden},
		{"write without delete", []string{"sales_opportunities:read", "crm.stages:read", "crm.stages:write"}, fasthttp.StatusOK, fasthttp.StatusForbidden},
	}
	for _, c := range cases {
		t.Run(c.profile, func(t *testing.T) {
			s := newStageAPI(t)
			role := testutil.CreateTestRoleWithKeys(t, s.app.DB, s.org.ID, "p", c.keys)
			u := testutil.CreateTestUser(t, s.app.DB, s.org.ID, testutil.WithRoleID(&role.ID))
			pid := s.stages[0].PipelineID.String()

			assert.Equal(t, fasthttp.StatusOK, status(s.do(t, s.app.ListCRMPipelines, call{user: u})), "everyone in the CRM reads the columns")
			assert.Equal(t, c.write, status(s.do(t, s.app.CreateCRMStage, call{user: u, id: pid, body: map[string]any{"name": "Nova", "color": "#10b981"}})))
			assert.Equal(t, c.write, status(s.do(t, s.app.UpdateCRMStage, call{user: u, id: s.stages[2].ID.String(), body: map[string]any{"name": "Direcionada", "color": "#000000"}})))
			ids := []uuid.UUID{}
			for _, st := range s.live(t) {
				ids = append([]uuid.UUID{st.ID}, ids...)
			}
			assert.Equal(t, c.write, status(s.do(t, s.app.ReorderCRMStages, call{user: u, id: pid, body: map[string]any{"ids": ids}})))

			x := s.createStage(t, map[string]any{"name": "Descartável", "color": "#10b981"})
			assert.Equal(t, c.purge, status(s.do(t, s.app.DeleteCRMStage, call{user: u, id: x.ID.String()})))
		})
	}
}

// A deal entering a stage while it is deleted waits for the delete and is then refused, or gets in first and is
// moved on: it never ends in a deleted stage. Same for new deals created while their first stage is deleted.
func TestCRMStagesAPI_DeleteWhileDealsEnter(t *testing.T) {
	const rounds, deals = 5, 6
	for round := 0; round < rounds; round++ {
		s := newStageAPI(t)
		x := s.createStage(t, map[string]any{"name": "Medição", "color": "#10b981"})
		first := s.createStage(t, map[string]any{"name": "Entrada", "color": "#10b981", "position": 0})
		var opps []uuid.UUID
		var contacts []*models.Contact
		for i := 0; i < deals; i++ {
			c := testutil.CreateTestContact(t, s.app.DB, s.org.ID)
			opps = append(opps, newOpenOpportunity(t, s.app, s.org.ID, s.agent.ID, c.ID).ID)
			nc := testutil.CreateTestContact(t, s.app.DB, s.org.ID)
			require.NoError(t, s.app.DB.Model(nc).Update("assigned_user_id", s.agent.ID).Error)
			contacts = append(contacts, nc)
		}

		var wg sync.WaitGroup
		start := make(chan struct{})
		codes := make(chan int, 4*deals)
		for i := range opps {
			wg.Add(2)
			go func(id uuid.UUID) {
				defer wg.Done()
				<-start
				codes <- s.move(t, id, map[string]any{"stage_id": x.ID.String()}).Response.StatusCode()
			}(opps[i])
			go func(c *models.Contact) {
				defer wg.Done()
				<-start
				req := testutil.NewJSONRequest(t, map[string]any{"contact_id": c.ID.String(), "interest": "Piso"})
				testutil.SetAuthContext(req, s.org.ID, s.agent.ID)
				_ = s.app.CreateSalesOpportunity(req)
				codes <- status(req)
			}(contacts[i])
		}
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			codes <- status(s.do(t, s.app.DeleteCRMStage, call{id: x.ID.String(), query: map[string]string{"move_to_stage_id": s.stages[2].ID.String()}}))
		}()
		go func() {
			defer wg.Done()
			<-start
			codes <- status(s.do(t, s.app.DeleteCRMStage, call{id: first.ID.String(), query: map[string]string{"move_to_stage_id": s.stages[0].ID.String()}}))
		}()
		close(start)
		wg.Wait()
		close(codes)
		for c := range codes {
			assert.Contains(t, []int{fasthttp.StatusOK, fasthttp.StatusBadRequest}, c, "round %d", round)
		}

		var stranded int64
		require.NoError(t, s.app.DB.Model(&models.SalesOpportunity{}).Where("stage_id IN ?", []uuid.UUID{x.ID, first.ID}).Count(&stranded).Error)
		assert.Zero(t, stranded, "round %d: no deal left in a deleted stage", round)
		var created int64
		require.NoError(t, s.app.DB.Model(&models.SalesOpportunity{}).Where("organization_id = ?", s.org.ID).Count(&created).Error)
		assert.EqualValues(t, 2*deals, created, "round %d: every creation succeeded", round)
	}
}
