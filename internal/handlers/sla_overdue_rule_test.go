package handlers

import (
	"regexp"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"
	"gorm.io/gorm"
)

// Consolidation T3: one SLA rule (salesSLAOverdueCondition), the same answer from the summary (computed live) and
// from the processor (the sla_breached mark). Each case runs through both with the same fixed clock.

type slaRuleFx struct {
	app      *App
	orgID    uuid.UUID
	admin    *models.User
	pipeline uuid.UUID
}

func newSLARuleFx(t *testing.T, now time.Time) slaRuleFx {
	t.Helper()
	app := newSLATestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	role := testutil.CreateTestRoleWithKeys(t, app.DB, org.ID, "sales-manager", []string{"sales_opportunities:read", "sales_opportunities:view_all"})
	admin := testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&role.ID))
	require.NoError(t, app.DB.Create(&models.ChatbotSettings{OrganizationID: org.ID, SLA: models.SLAConfig{SalesOpportunityEnabled: true}}).Error)
	app.dbClockForTest = func() (time.Time, error) { return now, nil }
	var p models.CRMPipeline
	require.NoError(t, app.DB.Where("organization_id = ? AND is_default", org.ID).First(&p).Error)
	return slaRuleFx{app: app, orgID: org.ID, admin: admin, pipeline: p.ID}
}

func (f slaRuleFx) stage(t *testing.T, sla *int, deleted bool) models.CRMStage {
	t.Helper()
	s := models.CRMStage{BaseModel: models.BaseModel{ID: uuid.New()}, OrganizationID: f.orgID, PipelineID: f.pipeline,
		Name: "Etapa " + uuid.NewString()[:6], Color: "#10b981", Position: 10, SLADays: sla}
	require.NoError(t, f.app.DB.Create(&s).Error)
	if deleted {
		require.NoError(t, f.app.DB.Delete(&s).Error)
	}
	return s
}

func (f slaRuleFx) deal(t *testing.T, stage models.CRMStage, opened, changed time.Time) models.SalesOpportunity {
	t.Helper()
	c := testutil.CreateTestContact(t, f.app.DB, f.orgID)
	o := models.SalesOpportunity{OrganizationID: f.orgID, ContactID: c.ID, OpportunityNumber: "OPP-SLA-" + uuid.NewString()[:8],
		Stage: models.SalesOpportunityStagePotencial, StageID: &stage.ID, Status: models.SalesOpportunityStatusAberta,
		OpenedAt: opened, StageChangedAt: changed}
	require.NoError(t, f.app.DB.Create(&o).Error)
	if changed.IsZero() { // GORM would not write the zero time a legacy path left behind
		require.NoError(t, f.app.DB.Exec("UPDATE sales_opportunities SET stage_changed_at = '0001-01-01 00:00:00+00' WHERE id = ?", o.ID).Error)
	}
	return o
}

func (f slaRuleFx) summaryOverdue(t *testing.T) (total int64, byStage map[uuid.UUID]int64) {
	t.Helper()
	req := testutil.NewGETRequest(t)
	testutil.SetAuthContext(req, f.orgID, f.admin.ID)
	testutil.SetQueryParam(req, "pipeline_id", f.pipeline.String())
	require.NoError(t, f.app.GetSalesOpportunitiesSummary(req))
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req), string(testutil.GetResponseBody(req)))
	var out struct {
		SLAOverdue *int64 `json:"sla_overdue"`
		Stages     []struct {
			StageID    uuid.UUID `json:"stage_id"`
			SLAOverdue *int64    `json:"sla_overdue"`
		} `json:"stages"`
	}
	testutil.ParseEnvelopeResponse(t, req, &out)
	require.NotNil(t, out.SLAOverdue, "sla_overdue present while the sales SLA is on")
	byStage = map[uuid.UUID]int64{}
	for _, s := range out.Stages {
		require.NotNil(t, s.SLAOverdue)
		byStage[s.StageID] = *s.SLAOverdue
	}
	return *out.SLAOverdue, byStage
}

func breachedMark(t *testing.T, db *gorm.DB, id uuid.UUID) bool {
	t.Helper()
	var o models.SalesOpportunity
	require.NoError(t, db.First(&o, "id = ?", id).Error)
	return o.SLABreached
}

func TestSalesSLARule_SameAnswerInSummaryAndProcessor(t *testing.T) {
	now := time.Date(2026, 12, 8, 15, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	two := 2
	cases := []struct {
		name            string
		sla             *int
		deleted         bool
		opened, changed time.Time
		want            bool
	}{
		{"reference 3 days ago", &two, false, now.Add(-10 * day), now.Add(-3 * day), true},
		{"exactly 2 days: not yet", &two, false, now.Add(-10 * day), now.Add(-2 * day), false},
		{"moved today", &two, false, now.Add(-10 * day), now.Add(-time.Hour), false},
		{"stage without sla_days", nil, false, now.Add(-30 * day), now.Add(-30 * day), false},
		{"soft-deleted stage", &two, true, now.Add(-10 * day), now.Add(-3 * day), false},
		{"zero stage_changed_at falls back to opened_at", &two, false, now.Add(-1 * day), time.Time{}, false},
		{"moved by a stage deletion keeps its old clock", &two, false, now.Add(-10 * day), now.Add(-3 * day), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newSLARuleFx(t, now)
			st := f.stage(t, tc.sla, tc.deleted)
			o := f.deal(t, st, tc.opened, tc.changed)

			total, byStage := f.summaryOverdue(t)
			NewSLAProcessor(f.app, time.Minute).processSalesOpportunitySLA(f.orgID, now)

			want := int64(0)
			if tc.want {
				want = 1
			}
			assert.Equal(t, want, total, "summary total")
			if !tc.deleted {
				assert.Equal(t, want, byStage[st.ID], "summary by stage")
			}
			assert.Equal(t, tc.want, breachedMark(t, f.app.DB, o.ID), "processor mark")
		})
	}
}

// The rule never reads the legacy enum column `stage` (stage_id, stage_changed_at and crm_stages are fine).
func TestSalesSLARule_DoesNotReadTheLegacyEnum(t *testing.T) {
	assert.False(t, regexp.MustCompile(`(^|[^a-z_.])(sales_opportunities\.)?stage([^a-z_]|$)`).MatchString(salesSLAOverdueCondition), salesSLAOverdueCondition)
}

// Raising a stage's sla_days clears the mark on the next round; a deal still overdue keeps it.
func TestProcessSalesOpportunitySLA_UnmarksWhenNoLongerOverdue(t *testing.T) {
	now := time.Now()
	day := 24 * time.Hour
	f := newSLARuleFx(t, now)
	two := 2
	st := f.stage(t, &two, false)
	other := f.stage(t, &two, false)
	relaxed := f.deal(t, st, now.Add(-10*day), now.Add(-3*day))
	still := f.deal(t, other, now.Add(-10*day), now.Add(-3*day))

	p := NewSLAProcessor(f.app, time.Minute)
	p.processSalesOpportunitySLA(f.orgID, now)
	require.True(t, breachedMark(t, f.app.DB, relaxed.ID))
	require.True(t, breachedMark(t, f.app.DB, still.ID))

	require.NoError(t, f.app.DB.Model(&models.CRMStage{}).Where("id = ?", st.ID).Update("sla_days", 10).Error)
	p.processSalesOpportunitySLA(f.orgID, now)

	var got models.SalesOpportunity
	require.NoError(t, f.app.DB.First(&got, "id = ?", relaxed.ID).Error)
	assert.False(t, got.SLABreached)
	assert.Nil(t, got.SLABreachedAt)
	assert.Equal(t, st.ID, *got.StageID, "unmarking touches nothing but the mark")
	assert.True(t, breachedMark(t, f.app.DB, still.ID))
}

// A stage move committed while the round waits on the row is never undone: the move itself writes
// sla_breached=false and the new stage_changed_at, and both UPDATEs re-check their WHERE on the locked row.
func TestProcessSalesOpportunitySLA_ConcurrentMoveIsNotReverted(t *testing.T) {
	now := time.Now()
	day := 24 * time.Hour
	f := newSLARuleFx(t, now)
	two := 2
	from := f.stage(t, &two, false)
	to := f.stage(t, &two, false)
	o := f.deal(t, from, now.Add(-10*day), now.Add(-3*day))
	// Unmarked and overdue in its old stage: the round's mark UPDATE matches the committed row and must wait.

	tx := f.app.DB.Begin()
	require.NoError(t, tx.Error)
	require.NoError(t, tx.Model(&models.SalesOpportunity{}).Where("id = ?", o.ID).
		Updates(map[string]any{"stage_id": to.ID, "stage_changed_at": now, "sla_breached": false, "sla_breached_at": nil}).Error)

	done := make(chan struct{})
	go func() {
		NewSLAProcessor(f.app, time.Minute).processSalesOpportunitySLA(f.orgID, now)
		close(done)
	}()
	// Wait until the round is blocked on the row lock the move holds.
	deadline := time.Now().Add(5 * time.Second)
	var waiting int64
	for waiting == 0 && time.Now().Before(deadline) {
		require.NoError(t, f.app.DB.Raw("SELECT COUNT(*) FROM pg_stat_activity WHERE wait_event_type = 'Lock' AND query ILIKE '%UPDATE sales_opportunities%'").Scan(&waiting).Error)
		time.Sleep(20 * time.Millisecond)
	}
	require.Positive(t, waiting, "the round must be blocked on the move's row lock, or this proves nothing")
	require.NoError(t, tx.Commit().Error)
	<-done

	var got models.SalesOpportunity
	require.NoError(t, f.app.DB.First(&got, "id = ?", o.ID).Error)
	assert.False(t, got.SLABreached)
	assert.Equal(t, to.ID, *got.StageID)
}
