package handlers

import (
	"testing"
	"time"

	"github.com/valyala/fasthttp"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// CRM etapa 3: the sales SLA is read from the stage (sla_days), not from the "direcionada" enum.
func TestProcessSalesOpportunitySLA_FollowsStageSLADays(t *testing.T) {
	app := newSLATestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	var stages []models.CRMStage
	require.NoError(t, app.DB.Where("organization_id = ?", org.ID).Order("position").Find(&stages).Error)
	two := 2
	newStage := func(name string, pos int, sla *int) models.CRMStage {
		s := models.CRMStage{BaseModel: models.BaseModel{ID: uuid.New()}, OrganizationID: org.ID, PipelineID: stages[0].PipelineID,
			Name: name, Color: "#10b981", Position: pos, SLADays: sla}
		require.NoError(t, app.DB.Create(&s).Error)
		return s
	}
	medicao := newStage("Medição", 3, nil)  // after Direcionada: enum "direcionada", but no SLA
	retorno := newStage("Retorno", 4, &two) // its own 2-day SLA

	n := 0
	opp := func(stage models.CRMStage, enum models.SalesOpportunityStage, daysAgo int) uuid.UUID {
		n++
		contact := testutil.CreateTestContact(t, app.DB, org.ID)
		o := models.SalesOpportunity{OrganizationID: org.ID, ContactID: contact.ID,
			OpportunityNumber: "OPP-20261208-00000" + string(rune('0'+n)),
			Stage:             enum, StageID: &stage.ID, Status: models.SalesOpportunityStatusAberta,
			OpenedAt: time.Now().Add(-30 * 24 * time.Hour), StageChangedAt: time.Now().Add(-time.Duration(daysAgo) * 24 * time.Hour)}
		require.NoError(t, app.DB.Create(&o).Error)
		return o.ID
	}
	direcionada8 := opp(stages[2], models.SalesOpportunityStageDirecionada, 8)
	direcionada6 := opp(stages[2], models.SalesOpportunityStageDirecionada, 6)
	medicao30 := opp(medicao, models.SalesOpportunityStageDirecionada, 30)
	retorno3 := opp(retorno, models.SalesOpportunityStageDirecionada, 3)
	retorno1 := opp(retorno, models.SalesOpportunityStageDirecionada, 1)
	potencial30 := opp(stages[0], models.SalesOpportunityStagePotencial, 30)

	NewSLAProcessor(app, time.Minute).processSalesOpportunitySLA(org.ID, time.Now())

	breached := func(id uuid.UUID) bool {
		var o models.SalesOpportunity
		require.NoError(t, app.DB.First(&o, "id = ?", id).Error)
		return o.SLABreached
	}
	assert.True(t, breached(direcionada8), "Direcionada keeps its 7 days")
	assert.False(t, breached(direcionada6))
	assert.False(t, breached(medicao30), "a stage without sla_days never breaches, whatever enum it carries")
	assert.True(t, breached(retorno3), "a custom stage's own sla_days")
	assert.False(t, breached(retorno1))
	assert.False(t, breached(potencial30))
}

// The organization's switch still decides whether the sales SLA exists at all; the stage only says where and how
// many days.
func TestProcessOrganizationSLA_SalesSwitchGatesStageSLA(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		app := newSLATestApp(t)
		org := testutil.CreateTestOrganization(t, app.DB)
		contact := testutil.CreateTestContact(t, app.DB, org.ID)
		o := models.SalesOpportunity{OrganizationID: org.ID, ContactID: contact.ID, OpportunityNumber: "OPP-20261208-000001",
			Stage: models.SalesOpportunityStageDirecionada, Status: models.SalesOpportunityStatusAberta,
			OpenedAt: time.Now().Add(-30 * 24 * time.Hour), StageChangedAt: time.Now().Add(-30 * 24 * time.Hour)}
		require.NoError(t, app.DB.Create(&o).Error)

		settings := models.ChatbotSettings{OrganizationID: org.ID, SLA: models.SLAConfig{SalesOpportunityEnabled: enabled}}
		NewSLAProcessor(app, time.Minute).processOrganizationSLA(settings, time.Now())

		var got models.SalesOpportunity
		require.NoError(t, app.DB.First(&got, "id = ?", o.ID).Error)
		assert.Equal(t, enabled, got.SLABreached, "switch enabled=%v", enabled)
	}
}

// Moving through the real handler between stages with SLA, without SLA and requiring direcionamento: leaving a
// stage clears the flag, stage_changed_at restarts the clock, and only the current stage's sla_days counts.
func TestSalesSLA_MovesBetweenStagesWithAndWithoutSLA(t *testing.T) {
	app := newSLATestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	role := testutil.CreateTestRoleWithKeys(t, app.DB, org.ID, "seller", []string{"sales_opportunities:read", "sales_opportunities:write"})
	seller := testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&role.ID))
	contact := testutil.CreateTestContact(t, app.DB, org.ID)
	var stages []models.CRMStage
	require.NoError(t, app.DB.Where("organization_id = ?", org.ID).Order("position").Find(&stages).Error)
	one, two := 1, 2
	mk := func(name string, pos int, req bool, sla *int) models.CRMStage {
		s := models.CRMStage{BaseModel: models.BaseModel{ID: uuid.New()}, OrganizationID: org.ID, PipelineID: stages[0].PipelineID,
			Name: name, Color: "#10b981", Position: pos, RequiresDirecionamento: req, SLADays: sla}
		require.NoError(t, app.DB.Create(&s).Error)
		return s
	}
	retorno := mk("Retorno", 3, false, &two)
	medicao := mk("Medição", 4, false, nil)
	visita := mk("Visita", 5, true, &one)

	o := models.SalesOpportunity{OrganizationID: org.ID, ContactID: contact.ID, AssignedUserID: &seller.ID,
		OpportunityNumber: "OPP-20261208-000002", Stage: models.SalesOpportunityStageDirecionada, StageID: &retorno.ID,
		Status: models.SalesOpportunityStatusAberta, OpenedAt: time.Now().Add(-3 * 24 * time.Hour), StageChangedAt: time.Now().Add(-3 * 24 * time.Hour)}
	require.NoError(t, app.DB.Create(&o).Error)

	p := NewSLAProcessor(app, time.Minute)
	get := func() models.SalesOpportunity {
		var g models.SalesOpportunity
		require.NoError(t, app.DB.First(&g, "id = ?", o.ID).Error)
		return g
	}
	move := func(stageID uuid.UUID) int {
		req := testutil.NewJSONRequest(t, map[string]any{"stage_id": stageID.String()})
		testutil.SetAuthContext(req, org.ID, seller.ID)
		req.RequestCtx.SetUserValue("id", o.ID.String())
		require.NoError(t, app.ChangeSalesOpportunityStage(req))
		return req.RequestCtx.Response.StatusCode()
	}

	p.processSalesOpportunitySLA(org.ID, time.Now())
	require.True(t, get().SLABreached, "3 days in a 2-day stage")

	require.Equal(t, fasthttp.StatusOK, move(medicao.ID))
	assert.False(t, get().SLABreached, "leaving the stage clears the flag")
	require.NoError(t, app.DB.Model(&models.SalesOpportunity{}).Where("id = ?", o.ID).
		Update("stage_changed_at", time.Now().Add(-90*24*time.Hour)).Error)
	p.processSalesOpportunitySLA(org.ID, time.Now())
	assert.False(t, get().SLABreached, "a stage without sla_days never breaches")

	assert.Equal(t, fasthttp.StatusBadRequest, move(visita.ID), "Visita requires direcionamento")
	require.NoError(t, app.DB.Model(&models.SalesOpportunity{}).Where("id = ?", o.ID).
		Update("direcionamento", models.SalesDirecionamentoVisita).Error)
	before := time.Now()
	require.Equal(t, fasthttp.StatusOK, move(visita.ID))
	assert.False(t, get().StageChangedAt.Before(before.Add(-time.Second)), "entering a stage restarts the SLA clock")
	p.processSalesOpportunitySLA(org.ID, time.Now())
	assert.False(t, get().SLABreached, "just entered a 1-day stage")
	p.processSalesOpportunitySLA(org.ID, time.Now().Add(25*time.Hour))
	assert.True(t, get().SLABreached, "past the 1 day of the current stage")
}
