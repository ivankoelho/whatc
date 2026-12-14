package handlers_test

import (
	"encoding/json"
	"fmt"
	"sort"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"
)

// Deals opened in the same instant must page deterministically: ordered by opened_at DESC, then id DESC, so
// page 1 and page 2 together hold every deal exactly once.
func TestListSalesOpportunities_StableOrderAcrossPages(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	role := testutil.CreateTestRoleWithKeys(t, app.DB, org.ID, "manager", []string{"sales_opportunities:read", "sales_opportunities:view_all"})
	user := testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&role.ID))

	opened := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	var ids []string
	for i := 0; i < 3; i++ {
		c := testutil.CreateTestContact(t, app.DB, org.ID)
		o := models.SalesOpportunity{
			OrganizationID: org.ID, ContactID: c.ID, OpportunityNumber: fmt.Sprintf("OPP-20261208-%06d", 900+i),
			Stage: models.SalesOpportunityStagePotencial, Status: models.SalesOpportunityStatusAberta,
			OpenedAt: opened, StageChangedAt: opened,
		}
		require.NoError(t, app.DB.Create(&o).Error)
		ids = append(ids, o.ID.String())
	}
	sort.Sort(sort.Reverse(sort.StringSlice(ids)))

	page := func(n string) []string {
		req := testutil.NewGETRequest(t)
		testutil.SetAuthContext(req, org.ID, user.ID)
		testutil.SetQueryParam(req, "limit", "2")
		testutil.SetQueryParam(req, "page", n)
		require.NoError(t, app.ListSalesOpportunities(req))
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
		require.EqualValues(t, 3, resp.Data.Total)
		var out []string
		for _, o := range resp.Data.Opportunities {
			out = append(out, o.ID.String())
		}
		return out
	}

	got := append(page("1"), page("2")...)
	assert.Equal(t, ids, got, "pages 1+2 must be all deals once, ordered by id DESC among equal opened_at")
}
