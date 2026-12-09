package handlers_test

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"
)

// The board's "load more" pages with a cursor: before=<opened_at>,<id> of the last deal it received. The API
// returns the deals that come after it in the list order (opened_at DESC, id DESC), after every filter and the
// caller's scope; total stays the size of the whole result. Without before nothing changes (page/limit).

type cursorDeal struct {
	ID       uuid.UUID `json:"id"`
	OpenedAt string    `json:"opened_at"`
}

type cursorPage struct {
	Deals   []cursorDeal
	Total   int64
	HasMore bool
}

func cursorList(t *testing.T, call func(map[string]string) (int, []byte), params map[string]string) (int, cursorPage) {
	t.Helper()
	status, body := call(params)
	var resp struct {
		Data struct {
			Opportunities []cursorDeal `json:"opportunities"`
			Total         int64        `json:"total"`
			HasMore       bool         `json:"has_more"`
		} `json:"data"`
	}
	if status == fasthttp.StatusOK {
		require.NoError(t, json.Unmarshal(body, &resp))
	}
	return status, cursorPage{Deals: resp.Data.Opportunities, Total: resp.Data.Total, HasMore: resp.Data.HasMore}
}

// readAll follows the cursor from the first page to the end and returns every id in the order received.
func readAll(t *testing.T, call func(map[string]string) (int, []byte), base map[string]string, limit int) ([]uuid.UUID, int64) {
	t.Helper()
	var ids []uuid.UUID
	var total int64
	before := ""
	for round := 0; round < 50; round++ {
		p := map[string]string{"limit": fmt.Sprint(limit)}
		for k, v := range base {
			p[k] = v
		}
		if before != "" {
			p["before"] = before
		}
		status, page := cursorList(t, call, p)
		require.Equal(t, fasthttp.StatusOK, status)
		total = page.Total
		for _, d := range page.Deals {
			ids = append(ids, d.ID)
		}
		if !page.HasMore {
			return ids, total
		}
		require.NotEmpty(t, page.Deals, "has_more with an empty page would loop forever")
		last := page.Deals[len(page.Deals)-1]
		before = last.OpenedAt + "," + last.ID.String()
	}
	t.Fatal("cursor never reached the end")
	return nil, 0
}

func TestListSalesOpportunities_CursorPagesEveryDealOnceInOrder(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	role := testutil.CreateTestRoleWithKeys(t, app.DB, org.ID, "manager", []string{"sales_opportunities:read", "sales_opportunities:view_all"})
	user := testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&role.ID))

	// 45 deals; groups of three share the same opened_at (microsecond precision, like the database), so the id
	// tie-break decides inside each group.
	base := time.Date(2026, 12, 8, 10, 0, 0, 123456000, time.UTC)
	var want []models.SalesOpportunity
	for i := 0; i < 45; i++ {
		c := testutil.CreateTestContact(t, app.DB, org.ID)
		opened := base.Add(-time.Duration(i/3) * time.Hour)
		o := models.SalesOpportunity{
			OrganizationID: org.ID, ContactID: c.ID, OpportunityNumber: fmt.Sprintf("OPP-CUR-%04d", i),
			Stage: models.SalesOpportunityStagePotencial, Status: models.SalesOpportunityStatusAberta,
			OpenedAt: opened, StageChangedAt: opened,
		}
		require.NoError(t, app.DB.Create(&o).Error)
		want = append(want, o)
	}
	var wantIDs []uuid.UUID
	require.NoError(t, app.DB.Model(&models.SalesOpportunity{}).Where("organization_id = ?", org.ID).
		Order("opened_at DESC, id DESC").Pluck("id", &wantIDs).Error)

	call := func(p map[string]string) (int, []byte) {
		req := testutil.NewGETRequest(t)
		testutil.SetAuthContext(req, org.ID, user.ID)
		for k, v := range p {
			testutil.SetQueryParam(req, k, v)
		}
		require.NoError(t, app.ListSalesOpportunities(req))
		return testutil.GetResponseStatusCode(req), testutil.GetResponseBody(req)
	}

	got, total := readAll(t, call, map[string]string{"status": "aberta"}, 20)
	assert.EqualValues(t, 45, total, "total is the whole result, not what is left after the cursor")
	assert.Equal(t, wantIDs, got, "every deal exactly once, in opened_at DESC, id DESC order")

	// Pages of 20: 20 + 20 + 5, has_more true, true, false.
	_, p1 := cursorList(t, call, map[string]string{"limit": "20"})
	require.Len(t, p1.Deals, 20)
	assert.True(t, p1.HasMore)
	last := p1.Deals[19]
	_, p2 := cursorList(t, call, map[string]string{"limit": "20", "before": last.OpenedAt + "," + last.ID.String()})
	require.Len(t, p2.Deals, 20)
	assert.True(t, p2.HasMore)
	last = p2.Deals[19]
	_, p3 := cursorList(t, call, map[string]string{"limit": "20", "before": last.OpenedAt + "," + last.ID.String()})
	assert.Len(t, p3.Deals, 5)
	assert.False(t, p3.HasMore)

	// A deal that left the result after the first page does not shift the rest: nothing is skipped or repeated.
	var gone models.SalesOpportunity
	require.NoError(t, app.DB.Where("id = ?", p1.Deals[3].ID).First(&gone).Error)
	require.NoError(t, app.DB.Model(&gone).Update("status", models.SalesOpportunityStatusPerdida).Error)
	_, p2b := cursorList(t, call, map[string]string{"limit": "20", "status": "aberta", "before": p1.Deals[19].OpenedAt + "," + p1.Deals[19].ID.String()})
	var idsB []uuid.UUID
	for _, d := range p2b.Deals {
		idsB = append(idsB, d.ID)
	}
	assert.Equal(t, wantIDs[20:40], idsB, "the page after the cursor is the same 20 deals, with or without changes above it")
}

func TestListSalesOpportunities_CursorAfterFiltersAndScope(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	sellerRole := testutil.CreateTestRoleWithKeys(t, app.DB, org.ID, "seller", []string{"sales_opportunities:read", "sales_opportunities:write"})
	seller := testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&sellerRole.ID))
	other := testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&sellerRole.ID))
	mgrRole := testutil.CreateTestRoleWithKeys(t, app.DB, org.ID, "manager", []string{"sales_opportunities:read", "sales_opportunities:view_all"})
	manager := testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&mgrRole.ID))

	overdue := time.Now().Add(-48 * time.Hour)
	base := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	for i := 0; i < 30; i++ {
		c := testutil.CreateTestContact(t, app.DB, org.ID)
		owner := seller.ID
		if i%2 == 1 {
			owner = other.ID
		}
		opened := base.Add(-time.Duration(i) * time.Minute)
		o := models.SalesOpportunity{
			OrganizationID: org.ID, ContactID: c.ID, OpportunityNumber: fmt.Sprintf("OPP-SCO-%04d", i),
			Stage: models.SalesOpportunityStagePotencial, Status: models.SalesOpportunityStatusAberta,
			OpenedAt: opened, StageChangedAt: opened, AssignedUserID: &owner,
		}
		if i%3 == 0 {
			o.NextTaskAt = &overdue
		}
		require.NoError(t, app.DB.Create(&o).Error)
	}
	callAs := func(userID uuid.UUID) func(map[string]string) (int, []byte) {
		return func(p map[string]string) (int, []byte) {
			req := testutil.NewGETRequest(t)
			testutil.SetAuthContext(req, org.ID, userID)
			for k, v := range p {
				testutil.SetQueryParam(req, k, v)
			}
			require.NoError(t, app.ListSalesOpportunities(req))
			return testutil.GetResponseStatusCode(req), testutil.GetResponseBody(req)
		}
	}
	expect := func(where string, args ...any) []uuid.UUID {
		var ids []uuid.UUID
		require.NoError(t, app.DB.Model(&models.SalesOpportunity{}).Where("organization_id = ?", org.ID).
			Where(where, args...).Order("opened_at DESC, id DESC").Pluck("id", &ids).Error)
		return ids
	}

	// Own scope: the seller pages only their own deals, all of them.
	got, total := readAll(t, callAs(seller.ID), map[string]string{"status": "aberta"}, 4)
	assert.EqualValues(t, 15, total)
	assert.Equal(t, expect("assigned_user_id = ?", seller.ID), got)

	// Manager with a seller filter and a quick filter: the cursor runs inside the filtered result.
	got, total = readAll(t, callAs(manager.ID), map[string]string{"status": "aberta", "assigned_user_id": other.ID.String(), "task_overdue": "true"}, 2)
	want := expect("assigned_user_id = ? AND next_task_at < now()", other.ID)
	assert.EqualValues(t, len(want), total)
	assert.Equal(t, want, got)
}

func TestListSalesOpportunities_CursorRejectsMalformed(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	role := testutil.CreateTestRoleWithKeys(t, app.DB, org.ID, "manager", []string{"sales_opportunities:read", "sales_opportunities:view_all"})
	user := testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&role.ID))
	for _, bad := range []string{"x", "2026-12-08T10:00:00Z", "2026-12-08T10:00:00Z,not-a-uuid", "yesterday," + uuid.NewString(), "," + uuid.NewString()} {
		req := testutil.NewGETRequest(t)
		testutil.SetAuthContext(req, org.ID, user.ID)
		testutil.SetQueryParam(req, "before", bad)
		require.NoError(t, app.ListSalesOpportunities(req))
		assert.Equal(t, fasthttp.StatusBadRequest, testutil.GetResponseStatusCode(req), bad)
	}
}

// Without before the list answers as it always did: page/limit offsets and has_more = offset+len < total.
func TestListSalesOpportunities_WithoutCursorUnchanged(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	role := testutil.CreateTestRoleWithKeys(t, app.DB, org.ID, "manager", []string{"sales_opportunities:read", "sales_opportunities:view_all"})
	user := testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&role.ID))
	base := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	for i := 0; i < 5; i++ {
		c := testutil.CreateTestContact(t, app.DB, org.ID)
		o := models.SalesOpportunity{
			OrganizationID: org.ID, ContactID: c.ID, OpportunityNumber: fmt.Sprintf("OPP-PAG-%04d", i),
			Stage: models.SalesOpportunityStagePotencial, Status: models.SalesOpportunityStatusAberta,
			OpenedAt: base.Add(-time.Duration(i) * time.Minute), StageChangedAt: base,
		}
		require.NoError(t, app.DB.Create(&o).Error)
	}
	call := func(p map[string]string) (int, []byte) {
		req := testutil.NewGETRequest(t)
		testutil.SetAuthContext(req, org.ID, user.ID)
		for k, v := range p {
			testutil.SetQueryParam(req, k, v)
		}
		require.NoError(t, app.ListSalesOpportunities(req))
		return testutil.GetResponseStatusCode(req), testutil.GetResponseBody(req)
	}
	_, p2 := cursorList(t, call, map[string]string{"limit": "2", "page": "2"})
	assert.Len(t, p2.Deals, 2)
	assert.True(t, p2.HasMore)
	assert.EqualValues(t, 5, p2.Total)
	_, p3 := cursorList(t, call, map[string]string{"limit": "2", "page": "3"})
	assert.Len(t, p3.Deals, 1)
	assert.False(t, p3.HasMore)
}
