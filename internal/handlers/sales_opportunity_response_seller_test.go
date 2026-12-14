package handlers_test

import (
	"encoding/json"
	"testing"

	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

// The board replaces a card with the opportunity an action answers. Every write action must answer it with the seller
// (and the contact), or the card shows "Sem vendedor" until a reload, while the database still has the seller.
func TestSalesOpportunityActions_AnswerWithSellerAndContact(t *testing.T) {
	f := newCRMFixture(t)
	require.NoError(t, f.app.DB.Model(f.agent).Update("full_name", "Vendedora Teste").Error)

	call := func(t *testing.T, handler func(*fastglue.Request) error, oppID string, body map[string]any) map[string]any {
		t.Helper()
		req := testutil.NewJSONRequest(t, body)
		testutil.SetAuthContext(req, f.org.ID, f.agent.ID)
		req.RequestCtx.SetUserValue("id", oppID)
		require.NoError(t, handler(req))
		require.Equal(t, fasthttp.StatusOK, req.RequestCtx.Response.StatusCode(), string(req.RequestCtx.Response.Body()))
		var env struct {
			Data map[string]any `json:"data"`
		}
		require.NoError(t, json.Unmarshal(req.RequestCtx.Response.Body(), &env))
		return env.Data
	}
	assertCard := func(t *testing.T, data map[string]any) {
		t.Helper()
		seller, _ := data["assigned_user"].(map[string]any)
		require.NotNil(t, seller, "assigned_user missing from the response")
		assert.Equal(t, "Vendedora Teste", seller["full_name"])
		assert.Equal(t, f.agent.ID.String(), seller["id"])
		assert.Empty(t, seller["email"], "only id and full_name are read, like the list: no e-mail leaves")
		contact, _ := data["contact"].(map[string]any)
		require.NotNil(t, contact, "contact missing from the response")
		assert.Equal(t, f.contact.ID.String(), contact["id"])
	}

	opp := f.create(t)
	id := opp.ID.String()
	cases := []struct {
		name    string
		handler func(*fastglue.Request) error
		body    map[string]any
	}{
		{"stage", f.app.ChangeSalesOpportunityStage, map[string]any{"stage": "abrir_orcamento"}},
		{"stage no-op", f.app.ChangeSalesOpportunityStage, map[string]any{"stage": "abrir_orcamento"}},
		{"direcionamento", f.app.ChangeSalesOpportunityDirecionamento, map[string]any{"direcionamento": "visita"}},
		{"direcionamento no-op", f.app.ChangeSalesOpportunityDirecionamento, map[string]any{"direcionamento": "visita"}},
		{"details", f.app.UpdateSalesOpportunityDetails, map[string]any{"interest": "Porcelanato 90x90"}},
		{"convert", f.app.ConvertSalesOpportunity, map[string]any{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { assertCard(t, call(t, c.handler, id, c.body)) })
	}

	// lose, on a second opportunity
	f.contact = testutil.CreateTestContact(t, f.app.DB, f.org.ID)
	require.NoError(t, f.app.DB.Model(f.contact).Update("assigned_user_id", f.agent.ID).Error)
	opp2 := f.create(t)
	t.Run("lose", func(t *testing.T) {
		assertCard(t, call(t, f.app.LoseSalesOpportunity, opp2.ID.String(), map[string]any{"loss_reason": string(models.SalesLossReasonPreco)}))
	})

	// the seller link in the database is untouched
	var got models.SalesOpportunity
	require.NoError(t, f.app.DB.First(&got, "id = ?", opp.ID).Error)
	assert.Equal(t, f.agent.ID, *got.AssignedUserID)
}

// The opportunity detail (GET) answers with the seller too, in the same shape as the list and the write actions.
func TestGetSalesOpportunity_AnswersWithSeller(t *testing.T) {
	f := newCRMFixture(t)
	require.NoError(t, f.app.DB.Model(f.agent).Update("full_name", "Vendedora Teste").Error)
	opp := f.create(t)

	req := testutil.NewGETRequest(t)
	testutil.SetAuthContext(req, f.org.ID, f.agent.ID)
	req.RequestCtx.SetUserValue("id", opp.ID.String())
	require.NoError(t, f.app.GetSalesOpportunity(req))
	require.Equal(t, fasthttp.StatusOK, req.RequestCtx.Response.StatusCode())
	var env struct {
		Data map[string]any `json:"data"`
	}
	require.NoError(t, json.Unmarshal(req.RequestCtx.Response.Body(), &env))
	seller, _ := env.Data["assigned_user"].(map[string]any)
	require.NotNil(t, seller, "assigned_user missing from the detail")
	assert.Equal(t, "Vendedora Teste", seller["full_name"])
	assert.Empty(t, seller["email"], "only id and full_name are read: no e-mail leaves")
	contact, _ := env.Data["contact"].(map[string]any)
	require.NotNil(t, contact)
	assert.Equal(t, f.contact.ID.String(), contact["id"])
}
