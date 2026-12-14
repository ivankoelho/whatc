package handlers_test

import (
	"testing"

	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"
)

// CRM etapa 2: with the real permission resolution, managing stages and moving deals are independent.
// Stage endpoints arrive in etapa 4; here the stage side is checked through HasPermission, the deal side
// through the real ChangeSalesOpportunityStage handler.
func TestCRMPermissions_ProfilesThroughHandlers(t *testing.T) {
	presets := map[string][]string{}
	for _, p := range models.TeamProfiles() {
		presets[p.Key] = p.Permissions
	}
	sys := models.SystemRolePermissions()

	cases := []struct {
		name                       string
		keys                       []string
		manageStages, deleteStages bool
		moveStatus                 int
	}{
		{"admin", sys["admin"], true, true, fasthttp.StatusOK},
		{"gerente comercial", presets["gerente_comercial"], true, true, fasthttp.StatusOK},
		{"vendedor", presets["vendas"], false, false, fasthttp.StatusOK},
		{"consulta", presets["consulta_comercial"], false, false, fasthttp.StatusForbidden},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			app := newTestApp(t)
			org := testutil.CreateTestOrganization(t, app.DB)
			role := testutil.CreateTestRoleWithKeys(t, app.DB, org.ID, "p", c.keys)
			user := testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&role.ID))
			contact := testutil.CreateTestContact(t, app.DB, org.ID)
			opp := newOpenOpportunity(t, app, org.ID, user.ID, contact.ID)

			assert.True(t, app.HasPermission(user.ID, models.ResourceCRMStages, models.ActionRead, org.ID), "everyone in the CRM reads stages")
			assert.Equal(t, c.manageStages, app.HasPermission(user.ID, models.ResourceCRMStages, models.ActionWrite, org.ID))
			assert.Equal(t, c.deleteStages, app.HasPermission(user.ID, models.ResourceCRMStages, models.ActionDelete, org.ID))

			req := testutil.NewJSONRequest(t, map[string]any{"stage": "abrir_orcamento"})
			testutil.SetAuthContext(req, org.ID, user.ID)
			req.RequestCtx.SetUserValue("id", opp.ID.String())
			require.NoError(t, app.ChangeSalesOpportunityStage(req))
			assert.Equal(t, c.moveStatus, testutil.GetResponseStatusCode(req), "moving a deal depends on sales_opportunities:write only")
		})
	}
}
