package handlers_test

import (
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

type taskAlertEnv struct {
	app    *handlers.App
	org    *models.Organization
	seller *models.User
	other  *models.User
	proc   *handlers.SLAProcessor
}

func newTaskAlertEnv(t *testing.T) *taskAlertEnv {
	t.Helper()
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	role := testutil.CreateTestRoleWithKeys(t, app.DB, org.ID, "seller", []string{"sales_opportunities:read", "sales_opportunities:write"})
	return &taskAlertEnv{
		app: app, org: org, proc: handlers.NewSLAProcessor(app, time.Minute),
		seller: testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&role.ID)),
		other:  testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&role.ID)),
	}
}

// opp creates an open opportunity of seller with its next task due at `at` (nil = no task).
func (e *taskAlertEnv) opp(t *testing.T, seller *models.User, at *time.Time) *models.SalesOpportunity {
	t.Helper()
	contact := testutil.CreateTestContact(t, e.app.DB, e.org.ID)
	o := newOpenOpportunity(t, e.app, e.org.ID, seller.ID, contact.ID)
	require.NoError(t, e.app.DB.Model(o).Updates(map[string]any{"next_task_at": at, "next_task_note": "Ligar com o orçamento"}).Error)
	return o
}

func (e *taskAlertEnv) call(t *testing.T, user *models.User, fn func(*fastglue.Request) error, id string) *fastglue.Request {
	t.Helper()
	req := testutil.NewJSONRequest(t, map[string]any{})
	testutil.SetAuthContext(req, e.org.ID, user.ID)
	if id != "" {
		req.RequestCtx.SetUserValue("id", id)
	}
	require.NoError(t, fn(req))
	return req
}

type taskAlertList struct {
	Alerts []handlers.SalesTaskAlertItem `json:"alerts"`
	Unseen int                           `json:"unseen"`
}

func (e *taskAlertEnv) list(t *testing.T, user *models.User) taskAlertList {
	t.Helper()
	req := e.call(t, user, e.app.ListSalesTaskAlerts, "")
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req), string(req.RequestCtx.Response.Body()))
	var out taskAlertList
	testutil.ParseEnvelopeResponse(t, req, &out)
	return out
}

// tick runs the processor's overdue-task pass and returns how many alerts it created in this organization and
// how many it pushed in all (the pass is global and the test database is shared: other tests' leftovers count
// in the pushes, never in this organization's alerts).
func (e *taskAlertEnv) tick(t *testing.T) (created, pushed int) {
	t.Helper()
	count := func() int64 {
		var n int64
		require.NoError(t, e.app.DB.Model(&models.SalesTaskAlert{}).Where("organization_id = ?", e.org.ID).Count(&n).Error)
		return n
	}
	before := count()
	_, pushed = e.proc.TaskAlertTickForTest(time.Now())
	return int(count() - before), pushed
}

// raise is tick for the tests that only count alerts.
func (e *taskAlertEnv) raise(t *testing.T) int {
	t.Helper()
	created, _ := e.tick(t)
	return created
}

func ago(d time.Duration) *time.Time { at := time.Now().Add(-d).Truncate(time.Second); return &at }

func TestSalesTaskAlerts_RaisedOnceWhenTheTaskIsOverdue(t *testing.T) {
	e := newTaskAlertEnv(t)
	overdue := e.opp(t, e.seller, ago(time.Minute))
	e.opp(t, e.seller, nil) // no task
	future := time.Now().Add(time.Hour)
	e.opp(t, e.seller, &future) // not due yet
	closed := e.opp(t, e.seller, ago(time.Minute))
	require.NoError(t, e.app.DB.Model(closed).Update("status", models.SalesOpportunityStatusPerdida).Error)
	unassigned := e.opp(t, e.seller, ago(time.Minute))
	require.NoError(t, e.app.DB.Model(unassigned).Update("assigned_user_id", nil).Error)

	assert.Equal(t, 1, e.raise(t))
	assert.Equal(t, 0, e.raise(t), "the next tick does not repeat it")

	got := e.list(t, e.seller)
	require.Len(t, got.Alerts, 1)
	assert.Equal(t, 1, got.Unseen)
	a := got.Alerts[0]
	assert.Equal(t, overdue.ID, a.SalesOpportunityID)
	assert.Equal(t, overdue.OpportunityNumber, a.OpportunityNumber)
	assert.Equal(t, "Ligar com o orçamento", a.TaskNote)
	assert.NotEmpty(t, a.ContactName)
	assert.Empty(t, e.list(t, e.other).Alerts, "alerts are personal")
}

func TestSalesTaskAlerts_FollowTheTask(t *testing.T) {
	e := newTaskAlertEnv(t)
	o := e.opp(t, e.seller, ago(time.Hour))
	require.Equal(t, 1, e.raise(t))

	// rescheduled into the future: the old alert no longer holds
	future := time.Now().Add(time.Hour)
	require.NoError(t, e.app.DB.Model(o).Update("next_task_at", future).Error)
	assert.Empty(t, e.list(t, e.seller).Alerts)
	assert.Equal(t, 0, e.raise(t))

	// ...and when the new time passes, a new alert
	require.NoError(t, e.app.DB.Model(o).Update("next_task_at", ago(time.Minute)).Error)
	assert.Equal(t, 1, e.raise(t))
	assert.Len(t, e.list(t, e.seller).Alerts, 1)

	// reassigned: the new seller gets their own, the old one's drops out
	require.NoError(t, e.app.DB.Model(o).Update("assigned_user_id", e.other.ID).Error)
	assert.Empty(t, e.list(t, e.seller).Alerts)
	assert.Equal(t, 1, e.raise(t))
	assert.Len(t, e.list(t, e.other).Alerts, 1)

	// task done (cleared): gone
	require.NoError(t, e.app.DB.Model(o).Update("next_task_at", nil).Error)
	assert.Empty(t, e.list(t, e.other).Alerts)

	// deal closed with a task still overdue: gone, and no new alert
	require.NoError(t, e.app.DB.Model(o).Update("next_task_at", ago(30*time.Second)).Error)
	require.Equal(t, 1, e.raise(t))
	require.Len(t, e.list(t, e.other).Alerts, 1)
	require.NoError(t, e.app.DB.Model(o).Update("status", models.SalesOpportunityStatusConvertida).Error)
	assert.Empty(t, e.list(t, e.other).Alerts)
	assert.Equal(t, 0, e.raise(t))
}

func TestSalesTaskAlerts_SeenAndDismiss(t *testing.T) {
	e := newTaskAlertEnv(t)
	e.opp(t, e.seller, ago(time.Minute))
	e.opp(t, e.seller, ago(2*time.Minute))
	mine := e.opp(t, e.other, ago(time.Minute))
	require.Equal(t, 3, e.raise(t))

	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(e.call(t, e.seller, e.app.MarkSalesTaskAlertsSeen, "")))
	got := e.list(t, e.seller)
	require.Len(t, got.Alerts, 2)
	assert.Zero(t, got.Unseen)
	assert.Equal(t, 1, e.list(t, e.other).Unseen, "seen is personal")

	var othersAlert models.SalesTaskAlert
	require.NoError(t, e.app.DB.Where("sales_opportunity_id = ?", mine.ID).First(&othersAlert).Error)
	assert.Equal(t, fasthttp.StatusNotFound, testutil.GetResponseStatusCode(e.call(t, e.seller, e.app.DismissSalesTaskAlert, othersAlert.ID.String())),
		"nobody dismisses someone else's alert")
	assert.Equal(t, fasthttp.StatusNotFound, testutil.GetResponseStatusCode(e.call(t, e.seller, e.app.DismissSalesTaskAlert, uuid.NewString())))

	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(e.call(t, e.seller, e.app.DismissSalesTaskAlert, got.Alerts[0].ID.String())))
	assert.Len(t, e.list(t, e.seller).Alerts, 1)
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(e.call(t, e.seller, e.app.DismissAllSalesTaskAlerts, "")))
	assert.Empty(t, e.list(t, e.seller).Alerts)
	assert.Len(t, e.list(t, e.other).Alerts, 1)
	assert.Equal(t, 0, e.raise(t), "a dismissed alert is not raised again")
}

func TestSalesTaskAlerts_NeedSalesRead(t *testing.T) {
	e := newTaskAlertEnv(t)
	role := testutil.CreateTestRoleWithKeys(t, e.app.DB, e.org.ID, "nosales", []string{"contacts:read"})
	u := testutil.CreateTestUser(t, e.app.DB, e.org.ID, testutil.WithRoleID(&role.ID))
	for name, fn := range map[string]func(*fastglue.Request) error{
		"list": e.app.ListSalesTaskAlerts, "seen": e.app.MarkSalesTaskAlertsSeen, "dismiss all": e.app.DismissAllSalesTaskAlerts,
	} {
		assert.Equal(t, fasthttp.StatusForbidden, testutil.GetResponseStatusCode(e.call(t, u, fn, "")), name)
	}
}

// The first pass after a start (a deploy) records the backlog without pushing; later passes push.
func TestSalesTaskAlerts_FirstPassAfterStartIsSilent(t *testing.T) {
	e := newTaskAlertEnv(t)
	e.opp(t, e.seller, ago(48*time.Hour))
	e.opp(t, e.other, ago(time.Hour))
	created, pushed := e.tick(t)
	assert.Equal(t, 2, created, "the backlog is recorded")
	assert.Zero(t, pushed, "but nobody hears it")
	assert.Equal(t, 1, e.list(t, e.seller).Unseen, "it waits in the bell")

	e.opp(t, e.seller, ago(time.Second))
	created, pushed = e.tick(t)
	assert.Equal(t, 1, created)
	assert.GreaterOrEqual(t, pushed, 1, "a task that falls due afterwards is pushed")

	// a fresh start (another deploy) is silent again
	e.opp(t, e.other, ago(time.Second))
	e.proc = handlers.NewSLAProcessor(e.app, time.Minute)
	created, pushed = e.tick(t)
	assert.Equal(t, 1, created)
	assert.Zero(t, pushed)
}

func TestSalesTaskAlerts_OpeningOneMarksOnlyThatOneSeen(t *testing.T) {
	e := newTaskAlertEnv(t)
	e.opp(t, e.seller, ago(time.Minute))
	e.opp(t, e.seller, ago(2*time.Minute))
	require.Equal(t, 2, e.raise(t))
	got := e.list(t, e.seller)
	require.Equal(t, 2, got.Unseen)

	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(e.call(t, e.seller, e.app.MarkSalesTaskAlertSeen, got.Alerts[0].ID.String())))
	after := e.list(t, e.seller)
	assert.Equal(t, 1, after.Unseen)
	for _, a := range after.Alerts {
		assert.Equal(t, a.ID == got.Alerts[0].ID, a.SeenAt != nil)
	}
	assert.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(e.call(t, e.seller, e.app.MarkSalesTaskAlertSeen, got.Alerts[0].ID.String())), "again: still fine")
	assert.Equal(t, fasthttp.StatusNotFound, testutil.GetResponseStatusCode(e.call(t, e.other, e.app.MarkSalesTaskAlertSeen, got.Alerts[1].ID.String())),
		"nobody marks someone else's alert")
}

func TestSalesTaskAlerts_StayInTheirOrganization(t *testing.T) {
	e := newTaskAlertEnv(t)
	f := newTaskAlertEnv(t) // another organization
	f.opp(t, f.seller, ago(time.Minute))
	e.opp(t, e.seller, ago(time.Minute))
	require.Equal(t, 1, e.raise(t))
	var foreign models.SalesTaskAlert
	require.NoError(t, e.app.DB.Where("organization_id = ?", f.org.ID).First(&foreign).Error)

	got := e.list(t, e.seller)
	require.Len(t, got.Alerts, 1)
	assert.NotEqual(t, foreign.ID, got.Alerts[0].ID)
	// the seller of org e, authenticated in org e, cannot touch org f's alert by id
	for name, fn := range map[string]func(*fastglue.Request) error{"seen": e.app.MarkSalesTaskAlertSeen, "dismiss": e.app.DismissSalesTaskAlert} {
		assert.Equal(t, fasthttp.StatusNotFound, testutil.GetResponseStatusCode(e.call(t, e.seller, fn, foreign.ID.String())), name)
	}
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(e.call(t, e.seller, e.app.DismissAllSalesTaskAlerts, "")))
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(e.call(t, e.seller, e.app.MarkSalesTaskAlertsSeen, "")))
	require.NoError(t, e.app.DB.First(&foreign, "id = ?", foreign.ID).Error)
	assert.Nil(t, foreign.DismissedAt, "dismiss-all stays in the caller's organization")
	assert.Nil(t, foreign.SeenAt)
	assert.Len(t, f.list(t, f.seller).Alerts, 1)
}
