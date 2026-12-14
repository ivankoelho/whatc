package handlers

import (
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
	"gorm.io/gorm"
)

// GetSalesOpportunitiesSummary returns the unified sales screen's indicators,
// scoped like the list (own / team / all) and narrowed by the same seller and
// store filters. Open-pipeline numbers are "right now"; with ?from&to
// (YYYY-MM-DD, inclusive local dates) the converted/lost numbers count closings
// in [from 00:00, to+1 00:00) in the organization's zone, otherwise all time.
// ?interval=day|week|month adds the period's series; pipeline_id adds the
// per-stage totals and C4 (realized/reconciled); the live SLA count comes with
// the sales SLA switch on.
func (a *App) GetSalesOpportunitiesSummary(r *fastglue.Request) error {
	orgID, userID, err := a.requireAuth(r, models.ResourceSalesOpportunities, models.ActionRead)
	if err != nil {
		return nil
	}

	// pipeline_id (CRM board, etapa 5) narrows every number to that pipeline's stages and adds the per-stage
	// totals of its columns. Without it the response is exactly the old one.
	var inPipeline *gorm.DB
	if raw := string(r.RequestCtx.QueryArgs().Peek("pipeline_id")); raw != "" {
		pipelineID, perr := uuid.Parse(raw)
		if perr != nil {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Invalid pipeline_id", nil, "")
		}
		var p models.CRMPipeline
		if err := a.DB.Where("id = ? AND organization_id = ?", pipelineID, orgID).First(&p).Error; err != nil {
			return r.SendErrorEnvelope(fasthttp.StatusNotFound, "Pipeline not found", nil, "")
		}
		inPipeline = a.DB.Model(&models.CRMStage{}).Select("id").Where("pipeline_id = ?", p.ID)
	}

	// The same scope and filters as the list (visibleSalesOpportunities + filterSalesOpportunities): a column's
	// count and sum always match the cards the list gives that column.
	base := func() *gorm.DB {
		q := a.DB.Model(&models.SalesOpportunity{}).Where("sales_opportunities.organization_id = ?", orgID)
		if inPipeline != nil {
			q = q.Where("sales_opportunities.stage_id IN (?)", inPipeline)
		}
		return filterSalesOpportunities(a.visibleSalesOpportunities(q, userID, orgID), a.DB, r)
	}

	fromStr := string(r.RequestCtx.QueryArgs().Peek("from"))
	toStr := string(r.RequestCtx.QueryArgs().Peek("to"))
	interval := string(r.RequestCtx.QueryArgs().Peek("interval"))
	loc := a.orgLocation(orgID)
	closedIn := func(q *gorm.DB, col string) *gorm.DB { return q }
	var start, end time.Time
	if fromStr != "" || toStr != "" {
		var errMsg string
		if start, end, errMsg = parsePeriod(fromStr, toStr, loc); errMsg != "" {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, errMsg, nil, "")
		}
		closedIn = func(q *gorm.DB, col string) *gorm.DB {
			return q.Where("sales_opportunities."+col+" >= ? AND sales_opportunities."+col+" < ?", start, end)
		}
	}
	var points []seriesPoint
	if interval != "" {
		if start.IsZero() {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "interval needs from and to", nil, "")
		}
		var errMsg string
		if points, errMsg = seriesPoints(start, end, interval); errMsg != "" {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, errMsg, nil, "")
		}
	}

	type agg struct {
		Count int64
		Value float64
	}
	sum := func(q *gorm.DB) (agg, error) {
		var out agg
		err := q.Select("COUNT(*) AS count, COALESCE(SUM(sales_opportunities.estimated_value), 0) AS value").Scan(&out).Error
		return out, err
	}
	count := func(q *gorm.DB) (int64, error) {
		var n int64
		return n, q.Count(&n).Error
	}

	open, err1 := sum(base().Where("sales_opportunities.status = ?", models.SalesOpportunityStatusAberta))
	converted, err2 := sum(closedIn(base().Where("sales_opportunities.status = ?", models.SalesOpportunityStatusConvertida), "converted_at"))
	lost, err3 := sum(closedIn(base().Where("sales_opportunities.status = ?", models.SalesOpportunityStatusPerdida), "lost_at"))
	total, err4 := count(base())
	potencial, err5 := count(base().Where("sales_opportunities.status = ? AND sales_opportunities.stage = ?",
		models.SalesOpportunityStatusAberta, models.SalesOpportunityStagePotencial))
	semDirecionamento, err6 := count(base().Where("sales_opportunities.status = ? AND sales_opportunities.direcionamento IS NULL",
		models.SalesOpportunityStatusAberta))
	slaBreached, err7 := count(base().Where("sales_opportunities.status = ? AND sales_opportunities.sla_breached = ?",
		models.SalesOpportunityStatusAberta, true))
	for _, e := range []error{err1, err2, err3, err4, err5, err6, err7} {
		if e != nil {
			a.Log.Error("Failed to summarize sales opportunities", "error", e)
			return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to summarize sales opportunities", nil, "")
		}
	}

	// Same definition everywhere (spec §8): convertidas / (convertidas + perdidas).
	conversionRate := 0.0
	if closed := converted.Count + lost.Count; closed > 0 {
		conversionRate = float64(converted.Count) / float64(closed) * 100
	}

	out := map[string]any{
		"total":              total,
		"abertas":            open.Count,
		"potencial":          potencial,
		"sem_direcionamento": semDirecionamento,
		"sla_breached":       slaBreached,
		"convertida":         converted.Count,
		"perdida":            lost.Count,
		"conversion_rate":    conversionRate,
		"valor_prospecto":    open.Value,
		"valor_convertido":   converted.Value,
		"valor_perdido":      lost.Value,
	}
	fail := func(what string, err error) error {
		a.Log.Error("Failed to summarize sales opportunities: "+what, "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to summarize sales opportunities", nil, "")
	}

	// Live SLA (salesSLAOverdueCondition), only while the organization's sales SLA is on.
	slaOn := false
	if s, err := a.getChatbotSettingsCached(orgID, ""); err == nil {
		slaOn = s.SLA.SalesOpportunityEnabled
	}
	var now time.Time
	if slaOn {
		var err error
		if now, err = a.dbNow(); err != nil {
			return fail("clock", err)
		}
		n, err := count(base().Where(salesSLAOverdueCondition, now))
		if err != nil {
			return fail("sla", err)
		}
		out["sla_overdue"] = n
	}

	if points != nil {
		if err := fillSeries(points, end, base, closedIn); err != nil {
			return fail("series", err)
		}
		out["series"] = points
	}

	if inPipeline != nil {
		// C4: the converted value stays the estimate; realized and reconciliation are shown apart (NULL is not zero).
		var c4 struct {
			Realized   float64
			Reconciled int64
		}
		if err := closedIn(base().Where("sales_opportunities.status = ?", models.SalesOpportunityStatusConvertida), "converted_at").
			Select("COALESCE(SUM(sales_opportunities.realized_value), 0) AS realized, COUNT(sales_opportunities.realized_value) AS reconciled").
			Scan(&c4).Error; err != nil {
			return fail("c4", err)
		}
		out["valor_realizado"] = c4.Realized
		out["conciliados"] = c4.Reconciled
		out["conciliacao_pendente"] = converted.Count - c4.Reconciled

		type stageTotal struct {
			StageID    uuid.UUID `json:"stage_id"`
			Count      int64     `json:"count"`
			Value      float64   `json:"value"`
			SLAOverdue *int64    `json:"sla_overdue,omitempty"`
		}
		stages := []stageTotal{}
		if err := base().Where("sales_opportunities.status = ?", models.SalesOpportunityStatusAberta).
			Select("sales_opportunities.stage_id AS stage_id, COUNT(*) AS count, COALESCE(SUM(sales_opportunities.estimated_value), 0) AS value").
			Group("sales_opportunities.stage_id").Scan(&stages).Error; err != nil {
			a.Log.Error("Failed to summarize sales opportunities by stage", "error", err)
			return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to summarize sales opportunities", nil, "")
		}
		if slaOn {
			var overdue []struct {
				StageID uuid.UUID
				N       int64
			}
			if err := base().Where(salesSLAOverdueCondition, now).
				Select("sales_opportunities.stage_id AS stage_id, COUNT(*) AS n").
				Group("sales_opportunities.stage_id").Scan(&overdue).Error; err != nil {
				return fail("sla by stage", err)
			}
			byStage := map[uuid.UUID]int64{}
			for _, o := range overdue {
				byStage[o.StageID] = o.N
			}
			for i := range stages {
				n := byStage[stages[i].StageID]
				stages[i].SLAOverdue = &n
			}
		}
		out["stages"] = stages
	}
	return r.SendEnvelope(out)
}

// parsePeriod turns the inclusive local dates from/to into [from 00:00, to+1 00:00) in loc.
func parsePeriod(fromStr, toStr string, loc *time.Location) (time.Time, time.Time, string) {
	if fromStr == "" || toStr == "" {
		return time.Time{}, time.Time{}, "from and to go together"
	}
	from, err := time.ParseInLocation("2006-01-02", fromStr, loc)
	if err != nil {
		return time.Time{}, time.Time{}, "Invalid start date format. Use YYYY-MM-DD"
	}
	to, err := time.ParseInLocation("2006-01-02", toStr, loc)
	if err != nil {
		return time.Time{}, time.Time{}, "Invalid end date format. Use YYYY-MM-DD"
	}
	if from.After(to) {
		return time.Time{}, time.Time{}, "from must not be after to"
	}
	return from, to.AddDate(0, 0, 1), ""
}

type seriesPoint struct {
	Start          string    `json:"start"`
	End            string    `json:"end"`
	Partial        bool      `json:"partial"`
	Opened         int64     `json:"opened"`
	Converted      int64     `json:"converted"`
	ConvertedValue float64   `json:"converted_value"`
	Lost           int64     `json:"lost"`
	from           time.Time // the point's first instant (clipped), its lower bound for width_bucket
}

var seriesMaxPoints = map[string]int{"day": 92, "week": 104, "month": 36}

// seriesPoints lays out one empty point per day/week (Monday)/month of [start, end), each clipped to the period.
func seriesPoints(start, end time.Time, interval string) ([]seriesPoint, string) {
	limit, ok := seriesMaxPoints[interval]
	if !ok {
		return nil, "interval must be day, week or month"
	}
	floor := func(t time.Time) time.Time {
		switch interval {
		case "week":
			return t.AddDate(0, 0, -((int(t.Weekday()) + 6) % 7))
		case "month":
			return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, t.Location())
		}
		return t
	}
	next := func(t time.Time) time.Time {
		switch interval {
		case "week":
			return t.AddDate(0, 0, 7)
		case "month":
			return t.AddDate(0, 1, 0)
		}
		return t.AddDate(0, 0, 1)
	}
	var points []seriesPoint
	for b := floor(start); b.Before(end); b = next(b) {
		if len(points) == limit {
			return nil, "too many points for this interval"
		}
		ps, pe := b, next(b)
		partial := false
		if ps.Before(start) {
			ps, partial = start, true
		}
		if pe.After(end) {
			pe, partial = end, true
		}
		points = append(points, seriesPoint{Start: ps.Format("2006-01-02"), End: pe.AddDate(0, 0, -1).Format("2006-01-02"),
			Partial: partial, from: ps})
	}
	return points, ""
}

// fillSeries counts each event on its own date: opened by opened_at, converted (and its estimated value) by
// converted_at, lost by lost_at — all inside the period. The points' local midnights are computed in Go
// (seriesPoints), so the database groups by those exact instants and never needs to know the zone's name:
// width_bucket(t, [p1.from, p2.from, ..., end]) is i for p_i.from <= t < p_(i+1).from (or end).
func fillSeries(points []seriesPoint, end time.Time, base func() *gorm.DB, closedIn func(*gorm.DB, string) *gorm.DB) error {
	// One placeholder per bound: GORM would turn a single slice argument into a "(a, b, c)" record.
	bounds := make([]any, 0, len(points)+2)
	for _, p := range points {
		bounds = append(bounds, p.from)
	}
	bounds = append(bounds, end)
	array := "ARRAY[" + strings.TrimSuffix(strings.Repeat("?::timestamptz,", len(bounds)), ",") + "]"
	type row struct {
		Bucket int
		N      int64
		V      float64
	}
	group := func(q *gorm.DB, col string, apply func(p *seriesPoint, r row)) error {
		var rows []row
		if err := closedIn(q, col).
			Select("width_bucket(sales_opportunities."+col+", "+array+") AS bucket, COUNT(*) AS n, "+
				"COALESCE(SUM(sales_opportunities.estimated_value), 0) AS v", bounds...).
			Group("bucket").Scan(&rows).Error; err != nil {
			return err
		}
		for _, r := range rows {
			if r.Bucket >= 1 && r.Bucket <= len(points) { // closedIn keeps events in [start, end): always true
				apply(&points[r.Bucket-1], r)
			}
		}
		return nil
	}
	if err := group(base(), "opened_at", func(p *seriesPoint, r row) { p.Opened = r.N }); err != nil {
		return err
	}
	if err := group(base().Where("sales_opportunities.status = ?", models.SalesOpportunityStatusConvertida), "converted_at",
		func(p *seriesPoint, r row) { p.Converted, p.ConvertedValue = r.N, r.V }); err != nil {
		return err
	}
	return group(base().Where("sales_opportunities.status = ?", models.SalesOpportunityStatusPerdida), "lost_at",
		func(p *seriesPoint, r row) { p.Lost = r.N })
}

// GetSalesOpportunitiesScope tells the sales screen what the caller may see
// and which sellers/stores its manual filters can offer: everyone with
// view_all, the caller's team-mates with view_team, nobody (own only) for a
// seller.
func (a *App) GetSalesOpportunitiesScope(r *fastglue.Request) error {
	orgID, userID, err := a.requireAuth(r, models.ResourceSalesOpportunities, models.ActionRead)
	if err != nil {
		return nil
	}

	scope := a.salesScope(userID, orgID)
	type option struct {
		ID   uuid.UUID `json:"id"`
		Name string    `json:"name"`
	}
	sellers := []option{}
	units := []option{}

	if scope != salesScopeOwn {
		members := a.DB.Model(&models.UserOrganization{}).Select("user_id").Where("organization_id = ?", orgID)
		sq := a.DB.Model(&models.User{}).Select("users.id, users.full_name AS name").
			Where("users.organization_id = ? OR users.id IN (?)", orgID, members).
			Where("users.is_active = ?", true)
		uq := a.DB.Model(&models.Unit{}).Select("units.id, units.name").Where("units.organization_id = ?", orgID)
		if scope == salesScopeTeam {
			sq = sq.Where("users.id IN (?)", a.salesTeamMates(userID))
			uq = uq.Where("units.id IN (?)", a.DB.Model(&models.Team{}).Select("teams.unit_id").
				Where("teams.unit_id IS NOT NULL AND teams.id IN (?)",
					a.DB.Model(&models.TeamMember{}).Select("team_id").Where("user_id = ?", userID)))
		}
		if err := sq.Order("users.full_name").Scan(&sellers).Error; err != nil {
			return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to load sellers", nil, "")
		}
		if err := uq.Order("units.name").Scan(&units).Error; err != nil {
			return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to load stores", nil, "")
		}
	}

	return r.SendEnvelope(map[string]any{"scope": scope, "sellers": sellers, "units": units})
}
