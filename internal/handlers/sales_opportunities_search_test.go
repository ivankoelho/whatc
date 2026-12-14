package handlers_test

import (
	"encoding/json"
	"sort"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/handlers"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"
)

type searchFixture struct {
	app     *handlers.App
	org     *models.Organization
	manager *models.User
	opps    []models.SalesOpportunity // 0: Maria/NF, 1: phone/order, 2: CPF/XProcess
}

func newSearchFixture(t *testing.T) searchFixture {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	role := testutil.CreateTestRoleWithKeys(t, app.DB, org.ID, "manager", []string{"sales_opportunities:read", "sales_opportunities:view_all"})
	manager := testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&role.ID))

	c0 := testutil.CreateTestContactWith(t, app.DB, org.ID, testutil.WithPhoneNumber("5521900000001"))
	require.NoError(t, app.DB.Model(c0).Update("profile_name", "Maria Souza").Error)
	c1 := testutil.CreateTestContactWith(t, app.DB, org.ID, testutil.WithPhoneNumber("5511987650021"))
	c2 := testutil.CreateTestContactWith(t, app.DB, org.ID, testutil.WithPhoneNumber("5521900000003"))
	require.NoError(t, app.DB.Model(c2).Update("cpfcnpj", "52998224725").Error)

	xp := "XP9001"
	opened := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	mk := func(n string, c *models.Contact, nf, order string, x *string) models.SalesOpportunity {
		o := models.SalesOpportunity{
			OrganizationID: org.ID, ContactID: c.ID, OpportunityNumber: n, AssignedUserID: &manager.ID,
			Stage: models.SalesOpportunityStagePotencial, Status: models.SalesOpportunityStatusAberta,
			OpenedAt: opened, StageChangedAt: opened, InvoiceNumber: nf, OrderNumber: order, XProcessNumPedido: x,
		}
		require.NoError(t, app.DB.Create(&o).Error)
		return o
	}
	return searchFixture{app: app, org: org, manager: manager, opps: []models.SalesOpportunity{
		mk("OPP-20261209-000021", c0, "NF-7781", "", nil),
		mk("OPP-20261209-000022", c1, "", "PED-4410", nil),
		mk("OPP-20261209-000023", c2, "", "", &xp),
	}}
}

// list returns the ids the list endpoint gives userID for ?q=term, sorted.
func (f searchFixture) list(t *testing.T, userID uuid.UUID, term string) []string {
	req := testutil.NewGETRequest(t)
	testutil.SetAuthContext(req, f.org.ID, userID)
	testutil.SetQueryParam(req, "q", term)
	require.NoError(t, f.app.ListSalesOpportunities(req))
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))
	var resp struct {
		Data struct {
			Opportunities []struct {
				ID uuid.UUID `json:"id"`
			} `json:"opportunities"`
			Total int64 `json:"total"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(testutil.GetResponseBody(req), &resp))
	out := []string{}
	for _, o := range resp.Data.Opportunities {
		out = append(out, o.ID.String())
	}
	require.EqualValues(t, len(out), resp.Data.Total)
	sort.Strings(out)
	return out
}

func (f searchFixture) ids(idx ...int) []string {
	out := []string{}
	for _, i := range idx {
		out = append(out, f.opps[i].ID.String())
	}
	sort.Strings(out)
	return out
}

func TestListSalesOpportunities_Search(t *testing.T) {
	f := newSearchFixture(t)
	cases := []struct {
		term string
		want []int
	}{
		{"000021", []int{0}},
		{"opp-20261209-000022", []int{1}},
		{"maria", []int{0}},
		{"(11) 98765", []int{1}},
		{"529.982.247-25", []int{2}},
		{"nf-7781", []int{0}},
		{"ped-4410", []int{1}},
		{"xp9001", []int{2}},
		{"%", nil},
		{"_", nil},
		{"()-.", nil},
		{"   ", []int{0, 1, 2}},
	}
	for _, c := range cases {
		t.Run(c.term, func(t *testing.T) {
			assert.Equal(t, f.ids(c.want...), f.list(t, f.manager.ID, c.term))
		})
	}
}

// A term with letters is a code (NF, order, deal number), not a phone: its digits must not match phones or CPFs.
func TestListSalesOpportunities_SearchCodeIsNotAPhone(t *testing.T) {
	f := newSearchFixture(t)
	c := testutil.CreateTestContactWith(t, f.app.DB, f.org.ID, testutil.WithPhoneNumber("5511977810000"))
	require.NoError(t, f.app.DB.Model(c).Update("cpfcnpj", "44104410000").Error)
	o := models.SalesOpportunity{
		OrganizationID: f.org.ID, ContactID: c.ID, OpportunityNumber: "OPP-20261209-000099", AssignedUserID: &f.manager.ID,
		Stage: models.SalesOpportunityStagePotencial, Status: models.SalesOpportunityStatusAberta,
		OpenedAt: f.opps[0].OpenedAt, StageChangedAt: f.opps[0].OpenedAt,
	}
	require.NoError(t, f.app.DB.Create(&o).Error)
	assert.Equal(t, f.ids(0), f.list(t, f.manager.ID, "NF-7781"))
	assert.Equal(t, f.ids(1), f.list(t, f.manager.ID, "ped-4410"))
	// Digits only (with a mask) still search phones and CPFs.
	assert.Equal(t, []string{o.ID.String()}, f.list(t, f.manager.ID, "(11) 97781"))
}

// A deal whose contact was deleted is still found by its number.
func TestListSalesOpportunities_SearchDeletedContact(t *testing.T) {
	f := newSearchFixture(t)
	require.NoError(t, f.app.DB.Delete(&models.Contact{}, "id = ?", f.opps[0].ContactID).Error)
	assert.Equal(t, f.ids(0), f.list(t, f.manager.ID, "000021"))
}

// Searching never widens the caller's scope: a seller does not find another seller's deal by its number.
func TestListSalesOpportunities_SearchRespectsScope(t *testing.T) {
	f := newSearchFixture(t)
	role := testutil.CreateTestRoleWithKeys(t, f.app.DB, f.org.ID, "seller", []string{"sales_opportunities:read"})
	seller := testutil.CreateTestUser(t, f.app.DB, f.org.ID, testutil.WithRoleID(&role.ID))
	for _, term := range []string{"000021", "maria", "nf-7781", "529.982"} {
		assert.Empty(t, f.list(t, seller.ID, term), term)
	}
}

func TestSalesOpportunitiesSummary_Search(t *testing.T) {
	f := newSearchFixture(t)
	req := testutil.NewGETRequest(t)
	testutil.SetAuthContext(req, f.org.ID, f.manager.ID)
	testutil.SetQueryParam(req, "q", "000021")
	require.NoError(t, f.app.GetSalesOpportunitiesSummary(req))
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))
	var resp struct {
		Data struct {
			Abertas int64 `json:"abertas"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(testutil.GetResponseBody(req), &resp))
	assert.EqualValues(t, 1, resp.Data.Abertas)
}
