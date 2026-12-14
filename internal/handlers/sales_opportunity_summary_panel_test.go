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

// Consolidation T3: the CRM Painel's numbers come from the summary — period as a half-open interval in the
// organization's time zone, a series per day/week/month, C4 (converted vs realized) and the live SLA count.

type panelFx struct {
	app      *handlers.App
	orgID    uuid.UUID
	admin    *models.User
	pipeline models.CRMPipeline
	stages   []models.CRMStage
	loc      *time.Location
}

func newPanelFx(t *testing.T) panelFx { return newPanelFxIn(t, "America/Sao_Paulo") }

// newPanelFxIn sets the organization's zone to tz (any name Go's time.LoadLocation accepts).
func newPanelFxIn(t *testing.T, tz string) panelFx {
	t.Helper()
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	require.NoError(t, app.DB.Exec(`UPDATE organizations SET settings = jsonb_build_object('timezone', ?::text) WHERE id = ?`, tz, org.ID).Error)
	role := testutil.CreateTestRoleWithKeys(t, app.DB, org.ID, "sales-manager",
		[]string{"sales_opportunities:read", "sales_opportunities:write", "sales_opportunities:view_all"})
	f := panelFx{app: app, orgID: org.ID, admin: testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&role.ID))}
	require.NoError(t, app.DB.Where("organization_id = ? AND is_default", org.ID).First(&f.pipeline).Error)
	require.NoError(t, app.DB.Where("pipeline_id = ?", f.pipeline.ID).Order("position").Find(&f.stages).Error)
	var err error
	f.loc, err = time.LoadLocation(tz)
	require.NoError(t, err)
	return f
}

// at is a wall-clock time in the organization's zone: "2006-01-02 15:04:05.999999".
func (f panelFx) at(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.ParseInLocation("2006-01-02 15:04:05.999999", s, f.loc)
	require.NoError(t, err)
	return v
}

func (f panelFx) deal(t *testing.T, mut func(o *models.SalesOpportunity)) models.SalesOpportunity {
	t.Helper()
	c := testutil.CreateTestContact(t, f.app.DB, f.orgID)
	o := models.SalesOpportunity{OrganizationID: f.orgID, ContactID: c.ID, OpportunityNumber: "OPP-PNL-" + uuid.NewString()[:8],
		Stage: models.SalesOpportunityStagePotencial, StageID: &f.stages[0].ID, Status: models.SalesOpportunityStatusAberta,
		AssignedUserID: &f.admin.ID, OpenedAt: time.Now(), StageChangedAt: time.Now()}
	mut(&o)
	require.NoError(t, f.app.DB.Create(&o).Error)
	return o
}

func converted(at time.Time, value float64, realized *float64) func(o *models.SalesOpportunity) {
	return func(o *models.SalesOpportunity) {
		o.Status, o.ConvertedAt, o.EstimatedValue, o.RealizedValue = models.SalesOpportunityStatusConvertida, &at, &value, realized
		o.OpenedAt = at.Add(-time.Hour)
	}
}

func (f panelFx) summary(t *testing.T, params map[string]string) (int, map[string]any) {
	t.Helper()
	req := testutil.NewGETRequest(t)
	testutil.SetAuthContext(req, f.orgID, f.admin.ID)
	for k, v := range params {
		testutil.SetQueryParam(req, k, v)
	}
	require.NoError(t, f.app.GetSalesOpportunitiesSummary(req))
	var resp struct {
		Data map[string]any `json:"data"`
	}
	code := testutil.GetResponseStatusCode(req)
	if code == fasthttp.StatusOK {
		require.NoError(t, json.Unmarshal(testutil.GetResponseBody(req), &resp))
	}
	return code, resp.Data
}

type seriesPoint struct {
	Start          string  `json:"start"`
	End            string  `json:"end"`
	Partial        bool    `json:"partial"`
	Opened         int64   `json:"opened"`
	Converted      int64   `json:"converted"`
	ConvertedValue float64 `json:"converted_value"`
	Lost           int64   `json:"lost"`
}

func seriesOf(t *testing.T, data map[string]any) []seriesPoint {
	t.Helper()
	raw, err := json.Marshal(data["series"])
	require.NoError(t, err)
	var out []seriesPoint
	require.NoError(t, json.Unmarshal(raw, &out))
	return out
}

func TestSummaryPanel_OldResponseUnchanged(t *testing.T) {
	f := newPanelFx(t)
	f.deal(t, converted(f.at(t, "2026-12-10 10:00:00"), 100, nil))
	code, data := f.summary(t, map[string]string{"from": "2026-12-01", "to": "2026-12-31"})
	require.Equal(t, fasthttp.StatusOK, code)
	keys := make([]string, 0, len(data))
	for k := range data {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	assert.Equal(t, []string{"abertas", "conversion_rate", "convertida", "perdida", "potencial", "sem_direcionamento",
		"sla_breached", "total", "valor_convertido", "valor_perdido", "valor_prospecto"}, keys)
	assert.EqualValues(t, 1, data["convertida"])
	assert.EqualValues(t, 100, data["valor_convertido"])
}

func TestSummaryPanel_PeriodIsHalfOpenAndValidated(t *testing.T) {
	f := newPanelFx(t)
	for _, p := range []map[string]string{
		{"from": "2026-12-11", "to": "2026-12-10"},
		{"from": "2026-12-10"},
		{"to": "2026-12-10"},
		{"from": "2026-12-xx", "to": "2026-12-10"},
	} {
		code, _ := f.summary(t, p)
		assert.Equal(t, fasthttp.StatusBadRequest, code, "%v", p)
	}
	f.deal(t, converted(f.at(t, "2026-12-10 00:00:00"), 1, nil))
	f.deal(t, converted(f.at(t, "2026-12-10 23:59:59.999999"), 1, nil))
	f.deal(t, converted(f.at(t, "2026-12-11 00:00:00"), 1, nil))
	f.deal(t, converted(f.at(t, "2026-12-09 23:59:59.999999"), 1, nil))
	code, data := f.summary(t, map[string]string{"from": "2026-12-10", "to": "2026-12-10"})
	require.Equal(t, fasthttp.StatusOK, code)
	assert.EqualValues(t, 2, data["convertida"], "from = to is the whole local day, last microsecond included")
}

// Each event counts on its own date: opened in November, converted in December.
func TestSummaryPanel_EventsCountOnTheirOwnDates(t *testing.T) {
	f := newPanelFx(t)
	conv := f.at(t, "2026-12-05 10:00:00")
	f.deal(t, func(o *models.SalesOpportunity) {
		converted(conv, 10, nil)(o)
		o.OpenedAt = f.at(t, "2026-11-20 10:00:00")
	})
	_, dec := f.summary(t, map[string]string{"from": "2026-12-01", "to": "2026-12-31", "interval": "month"})
	assert.EqualValues(t, 1, dec["convertida"])
	s := seriesOf(t, dec)
	require.Len(t, s, 1)
	assert.Equal(t, seriesPoint{Start: "2026-12-01", End: "2026-12-31", Converted: 1, ConvertedValue: 10}, s[0])

	_, nov := f.summary(t, map[string]string{"from": "2026-11-01", "to": "2026-11-30", "interval": "month"})
	assert.EqualValues(t, 0, nov["convertida"])
	s = seriesOf(t, nov)
	require.Len(t, s, 1)
	assert.Equal(t, seriesPoint{Start: "2026-11-01", End: "2026-11-30", Opened: 1}, s[0])
}

func TestSummaryPanel_ConversionRate(t *testing.T) {
	f := newPanelFx(t)
	day := f.at(t, "2026-12-10 10:00:00")
	for i := 0; i < 3; i++ {
		f.deal(t, converted(day, 1, nil))
	}
	f.deal(t, func(o *models.SalesOpportunity) { o.Status, o.LostAt = models.SalesOpportunityStatusPerdida, &day })
	f.deal(t, func(o *models.SalesOpportunity) { o.Status = models.SalesOpportunityStatusCancelada })
	_, data := f.summary(t, map[string]string{"from": "2026-12-01", "to": "2026-12-31"})
	assert.EqualValues(t, 75, data["conversion_rate"])
	_, empty := f.summary(t, map[string]string{"from": "2025-01-01", "to": "2025-01-31"})
	assert.EqualValues(t, 0, empty["conversion_rate"])
}

// C4, the approved example: 10 converted (R$ 100.000 estimated), 7 reconciled summing R$ 72.000 (one of them 0).
func TestSummaryPanel_C4ConvertedVersusRealized(t *testing.T) {
	f := newPanelFx(t)
	day := f.at(t, "2026-12-10 10:00:00")
	realized := []float64{12000, 12000, 12000, 12000, 12000, 12000, 0}
	for i := 0; i < 10; i++ {
		var r *float64
		if i < len(realized) {
			r = &realized[i]
		}
		f.deal(t, converted(day, 10000, r))
	}
	code, data := f.summary(t, map[string]string{"from": "2026-12-01", "to": "2026-12-31", "pipeline_id": f.pipeline.ID.String()})
	require.Equal(t, fasthttp.StatusOK, code)
	assert.EqualValues(t, 100000, data["valor_convertido"])
	assert.EqualValues(t, 72000, data["valor_realizado"])
	assert.EqualValues(t, 7, data["conciliados"])
	assert.EqualValues(t, 3, data["conciliacao_pendente"])
}

// The converted value of a period is stable: estimated_value is frozen once converted; realized_value may grow.
func TestSummaryPanel_ConvertedValueIsStableAfterConversion(t *testing.T) {
	f := newPanelFx(t)
	o := f.deal(t, converted(f.at(t, "2026-12-10 10:00:00"), 1000, nil))
	params := map[string]string{"from": "2026-12-01", "to": "2026-12-31", "pipeline_id": f.pipeline.ID.String()}
	details := func(body map[string]any) int {
		req := testutil.NewJSONRequest(t, body)
		testutil.SetAuthContext(req, f.orgID, f.admin.ID)
		req.RequestCtx.SetUserValue("id", o.ID.String())
		require.NoError(t, f.app.UpdateSalesOpportunityDetails(req))
		return testutil.GetResponseStatusCode(req)
	}
	assert.Equal(t, fasthttp.StatusBadRequest, details(map[string]any{"estimated_value": 5000}))
	_, data := f.summary(t, params)
	assert.EqualValues(t, 1000, data["valor_convertido"])
	assert.EqualValues(t, 0, data["conciliados"])

	assert.Equal(t, fasthttp.StatusOK, details(map[string]any{"realized_value": 900}))
	_, data = f.summary(t, params)
	assert.EqualValues(t, 1000, data["valor_convertido"])
	assert.EqualValues(t, 900, data["valor_realizado"])
	assert.EqualValues(t, 1, data["conciliados"])
	assert.EqualValues(t, 0, data["conciliacao_pendente"])
}

// Foco 5: converted at 23:30 in the organization's zone (02:30 UTC the next day) lands on the local day.
func TestSummaryPanel_SeriesGroupsInTheOrganizationsZone(t *testing.T) {
	f := newPanelFx(t)
	f.deal(t, converted(f.at(t, "2026-12-10 23:30:00"), 50, nil))
	code, data := f.summary(t, map[string]string{"from": "2026-12-10", "to": "2026-12-11", "interval": "day"})
	require.Equal(t, fasthttp.StatusOK, code)
	s := seriesOf(t, data)
	require.Len(t, s, 2)
	assert.Equal(t, "2026-12-10", s[0].Start)
	assert.EqualValues(t, 1, s[0].Converted)
	assert.EqualValues(t, 0, s[1].Converted)
	assert.False(t, s[0].Partial)
}

func TestSummaryPanel_WeekAndMonthPointsAreClippedToThePeriod(t *testing.T) {
	f := newPanelFx(t)
	_, data := f.summary(t, map[string]string{"from": "2026-12-03", "to": "2026-12-16", "interval": "week"})
	s := seriesOf(t, data)
	require.Len(t, s, 3)
	assert.Equal(t, seriesPoint{Start: "2026-12-03", End: "2026-12-06", Partial: true}, s[0])
	assert.Equal(t, seriesPoint{Start: "2026-12-07", End: "2026-12-13"}, s[1])
	assert.Equal(t, seriesPoint{Start: "2026-12-14", End: "2026-12-16", Partial: true}, s[2])

	_, data = f.summary(t, map[string]string{"from": "2026-11-15", "to": "2027-01-10", "interval": "month"})
	s = seriesOf(t, data)
	require.Len(t, s, 3)
	assert.Equal(t, seriesPoint{Start: "2026-11-15", End: "2026-11-30", Partial: true}, s[0])
	assert.Equal(t, seriesPoint{Start: "2026-12-01", End: "2026-12-31"}, s[1])
	assert.Equal(t, seriesPoint{Start: "2027-01-01", End: "2027-01-10", Partial: true}, s[2])
}

func TestSummaryPanel_EmptyPointsAndLimits(t *testing.T) {
	f := newPanelFx(t)
	f.deal(t, converted(f.at(t, "2026-12-02 10:00:00"), 5, nil))
	_, data := f.summary(t, map[string]string{"from": "2026-12-01", "to": "2026-12-03", "interval": "day"})
	s := seriesOf(t, data)
	require.Len(t, s, 3)
	assert.Equal(t, seriesPoint{Start: "2026-12-01", End: "2026-12-01"}, s[0])
	assert.Equal(t, seriesPoint{Start: "2026-12-03", End: "2026-12-03"}, s[2])

	ok, _ := f.summary(t, map[string]string{"from": "2026-01-01", "to": "2026-04-02", "interval": "day"}) // 92 days
	assert.Equal(t, fasthttp.StatusOK, ok)
	for _, p := range []map[string]string{
		{"from": "2026-01-01", "to": "2026-04-03", "interval": "day"},   // 93
		{"from": "2024-01-01", "to": "2026-01-01", "interval": "week"},  // > 104
		{"from": "2024-01-01", "to": "2027-01-01", "interval": "month"}, // 37
		{"from": "2026-01-01", "to": "2026-01-31", "interval": "year"},  // invalid
		{"interval": "day"}, // no period
	} {
		code, _ := f.summary(t, p)
		assert.Equal(t, fasthttp.StatusBadRequest, code, "%v", p)
	}
}

// Live SLA: scoped and filtered like the list; absent while the sales SLA is off.
func TestSummaryPanel_SLAOverdueFollowsScopeAndFilters(t *testing.T) {
	f, p, _ := stagedFixture(t)
	two := 2
	st := models.CRMStage{BaseModel: models.BaseModel{ID: uuid.New()}, OrganizationID: f.orgID, PipelineID: p.ID,
		Name: "Retorno", Color: "#10b981", Position: 9, SLADays: &two}
	require.NoError(t, f.app.DB.Create(&st).Error)
	old := time.Now().Add(-3 * 24 * time.Hour)
	for _, owner := range []models.User{f.seller, f.teammate, f.outsider} {
		c := testutil.CreateTestContact(t, f.app.DB, f.orgID)
		require.NoError(t, f.app.DB.Create(&models.SalesOpportunity{OrganizationID: f.orgID, ContactID: c.ID,
			OpportunityNumber: "OPP-SLA-" + uuid.NewString()[:8], Stage: models.SalesOpportunityStageDirecionada, StageID: &st.ID,
			Status: models.SalesOpportunityStatusAberta, AssignedUserID: &owner.ID, OpenedAt: old, StageChangedAt: old}).Error)
	}
	overdue := func(user models.User, filters map[string]string) (bool, float64) {
		req := testutil.NewGETRequest(t)
		testutil.SetAuthContext(req, f.orgID, user.ID)
		testutil.SetQueryParam(req, "pipeline_id", p.ID.String())
		for k, v := range filters {
			testutil.SetQueryParam(req, k, v)
		}
		require.NoError(t, f.app.GetSalesOpportunitiesSummary(req))
		var out struct {
			Data map[string]any `json:"data"`
		}
		require.NoError(t, json.Unmarshal(testutil.GetResponseBody(req), &out))
		v, has := out.Data["sla_overdue"]
		n, _ := v.(float64)
		return has, n
	}

	has, _ := overdue(f.supervisor, nil)
	assert.False(t, has, "SLA off: no sla_overdue")

	require.NoError(t, f.app.DB.Create(&models.ChatbotSettings{OrganizationID: f.orgID, SLA: models.SLAConfig{SalesOpportunityEnabled: true}}).Error)
	for _, user := range []models.User{f.seller, f.supervisor} {
		for _, filters := range []map[string]string{{}, {"unit_id": f.unit.ID.String()}} {
			has, n := overdue(user, filters)
			require.True(t, has)
			count, _ := columnFromList(t, f, user, st.ID, filters)
			assert.EqualValues(t, count, n, "user %s filters %v", user.Email, filters)
		}
	}
	_, n := overdue(f.seller, nil)
	assert.EqualValues(t, 1, n, "a seller counts only their own")
}

// An event exactly on a point's local midnight opens that point; the microsecond before stays in the previous one;
// the period's own ends are kept (from 00:00 in, to+1 00:00 out). Day, week (Monday) and month alike.
func TestSummaryPanel_SeriesPointBoundaries(t *testing.T) {
	cases := []struct {
		interval, from, to string
		events             []string
		want               []int64 // converted per point
	}{
		{"day", "2026-12-09", "2026-12-10",
			[]string{"2026-12-09 00:00:00", "2026-12-09 23:59:59.999999", "2026-12-10 00:00:00", "2026-12-11 00:00:00", "2026-12-08 23:59:59.999999"},
			[]int64{2, 1}},
		{"week", "2026-12-03", "2026-12-16", // Thu..Wed: partial, full (Mon 7..Sun 13), partial
			[]string{"2026-12-03 00:00:00", "2026-12-06 23:59:59.999999", "2026-12-07 00:00:00", "2026-12-13 23:59:59.999999", "2026-12-14 00:00:00", "2026-12-16 23:59:59.999999", "2026-12-17 00:00:00"},
			[]int64{2, 2, 2}},
		{"month", "2026-11-15", "2027-01-10",
			[]string{"2026-11-15 00:00:00", "2026-11-30 23:59:59.999999", "2026-12-01 00:00:00", "2027-01-01 00:00:00", "2027-01-10 23:59:59.999999", "2027-01-11 00:00:00"},
			[]int64{2, 1, 2}},
	}
	for _, tc := range cases {
		t.Run(tc.interval, func(t *testing.T) {
			f := newPanelFx(t)
			for _, e := range tc.events {
				f.deal(t, converted(f.at(t, e), 1, nil))
			}
			code, data := f.summary(t, map[string]string{"from": tc.from, "to": tc.to, "interval": tc.interval})
			require.Equal(t, fasthttp.StatusOK, code)
			var got []int64
			for _, p := range seriesOf(t, data) {
				got = append(got, p.Converted)
			}
			assert.Equal(t, tc.want, got)
		})
	}
}

// Go accepts the zone name "Local" (the server's zone) and Postgres does not: the series must not depend on
// Postgres knowing the organization's zone name.
func TestSummaryPanel_SeriesWorksWithTheLocalZoneName(t *testing.T) {
	f := newPanelFxIn(t, "Local")
	f.deal(t, converted(f.at(t, "2026-12-10 23:30:00"), 7, nil))
	f.deal(t, converted(f.at(t, "2026-12-11 00:00:00"), 3, nil))
	code, data := f.summary(t, map[string]string{"from": "2026-12-10", "to": "2026-12-11", "interval": "day"})
	require.Equal(t, fasthttp.StatusOK, code)
	s := seriesOf(t, data)
	require.Len(t, s, 2)
	// converted() opens each deal an hour before: both openings (22:30 and 23:00) are on the 10th.
	assert.Equal(t, seriesPoint{Start: "2026-12-10", End: "2026-12-10", Opened: 2, Converted: 1, ConvertedValue: 7}, s[0])
	assert.Equal(t, seriesPoint{Start: "2026-12-11", End: "2026-12-11", Converted: 1, ConvertedValue: 3}, s[1])
}
