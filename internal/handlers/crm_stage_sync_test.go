package handlers_test

import (
	"testing"

	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"
)

// CRM: stage_id and the events' stage ids/names stay in step with the legacy enum through the real handler
// paths (etapa 1 by DB triggers; since etapa 3 the handlers write both and the triggers cover any other path).
func TestCRMStageSync_ThroughSalesHandlers(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB) // seeds the CRM default pipeline
	role := testutil.CreateTestRoleWithKeys(t, app.DB, org.ID, "agent", []string{"sales_opportunities:read", "sales_opportunities:write"})
	agent := testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&role.ID))
	contact := testutil.CreateTestContact(t, app.DB, org.ID)
	require.NoError(t, app.DB.Model(contact).Update("assigned_user_id", agent.ID).Error)

	var stages []models.CRMStage
	require.NoError(t, app.DB.Where("organization_id = ?", org.ID).Order("position").Find(&stages).Error)
	require.Len(t, stages, 3)

	// create through the handler
	req := testutil.NewJSONRequest(t, map[string]any{"contact_id": contact.ID.String(), "interest": "Porcelanato"})
	testutil.SetAuthContext(req, org.ID, agent.ID)
	require.NoError(t, app.CreateSalesOpportunity(req))
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))

	var opp models.SalesOpportunity
	require.NoError(t, app.DB.Where("contact_id = ?", contact.ID).First(&opp).Error)
	require.NotNil(t, opp.StageID, "create handler: first stage of the pipeline")
	assert.Equal(t, stages[0].ID, *opp.StageID)

	// move through the handler
	req = testutil.NewJSONRequest(t, map[string]any{"stage": "abrir_orcamento"})
	testutil.SetAuthContext(req, org.ID, agent.ID)
	req.RequestCtx.SetUserValue("id", opp.ID.String())
	require.NoError(t, app.ChangeSalesOpportunityStage(req))
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))

	require.NoError(t, app.DB.First(&opp, "id = ?", opp.ID).Error)
	assert.Equal(t, models.SalesOpportunityStageAbrirOrcamento, opp.Stage, "enum still written")
	require.NotNil(t, opp.StageID)
	assert.Equal(t, stages[1].ID, *opp.StageID, "stage handler moves stage_id")

	var ev models.SalesOpportunityEvent
	require.NoError(t, app.DB.Where("sales_opportunity_id = ? AND type = ?", opp.ID, models.SalesOpportunityEventStageChanged).First(&ev).Error)
	require.NotNil(t, ev.FromStageID)
	require.NotNil(t, ev.ToStageID)
	assert.Equal(t, stages[0].ID, *ev.FromStageID)
	assert.Equal(t, stages[1].ID, *ev.ToStageID)
	assert.Equal(t, "Potencial", *ev.FromStageName)
	assert.Equal(t, "Abrir orçamento", *ev.ToStageName)
}
