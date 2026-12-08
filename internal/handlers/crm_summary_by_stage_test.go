package handlers_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"
)

// CRM etapa 5 (D2): the board's column totals come from the summary, scoped and filtered exactly like the list
// the column's cards come from. Count and sum must never disagree with the cards.

type stageTotal struct {
	StageID uuid.UUID `json:"stage_id"`
	Count   int64     `json:"count"`
	Value   float64   `json:"value"`
}

type pipelineSummary struct {
	Abertas        float64      `json:"abertas"`
	ValorProspecto float64      `json:"valor_prospecto"`
	Stages         []stageTotal `json:"stages"`
}

func summaryFor(t *testing.T, f scopeFixture, user models.User, params map[string]string) (int, pipelineSummary) {
	t.Helper()
	req := testutil.NewGETRequest(t)
	testutil.SetAuthContext(req, f.orgID, user.ID)
	for k, v := range params {
		testutil.SetQueryParam(req, k, v)
	}
	require.NoError(t, f.app.GetSalesOpportunitiesSummary(req))
	var out pipelineSummary
	if code := testutil.GetResponseStatusCode(req); code != fasthttp.StatusOK {
		return code, out
	}
	testutil.ParseEnvelopeResponse(t, req, &out)
	return fasthttp.StatusOK, out
}

// columnFromList is what the board shows in one column: the list for that stage, open deals only.
func columnFromList(t *testing.T, f scopeFixture, user models.User, stageID uuid.UUID, params map[string]string) (int64, float64) {
	t.Helper()
	req := testutil.NewGETRequest(t)
	testutil.SetAuthContext(req, f.orgID, user.ID)
	for k, v := range params {
		testutil.SetQueryParam(req, k, v)
	}
	testutil.SetQueryParam(req, "stage_id", stageID.String())
	testutil.SetQueryParam(req, "status", string(models.SalesOpportunityStatusAberta))
	testutil.SetQueryParam(req, "limit", "100")
	require.NoError(t, f.app.ListSalesOpportunities(req))
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))
	var resp struct {
		Data struct {
			Opportunities []models.SalesOpportunity `json:"opportunities"`
			Total         int64                     `json:"total"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(testutil.GetResponseBody(req), &resp))
	sum := 0.0
	for _, o := range resp.Data.Opportunities {
		if o.EstimatedValue != nil {
			sum += *o.EstimatedValue
		}
	}
	return resp.Data.Total, sum
}

// stagedFixture adds open deals in every stage (seller, teammate, outsider; one overdue task) and a closed one.
func stagedFixture(t *testing.T) (scopeFixture, models.CRMPipeline, []models.CRMStage) {
	t.Helper()
	f := newScopeFixture(t)
	var p models.CRMPipeline
	require.NoError(t, f.app.DB.Where("organization_id = ? AND is_default", f.orgID).First(&p).Error)
	var stages []models.CRMStage
	require.NoError(t, f.app.DB.Where("pipeline_id = ?", p.ID).Order("position").Find(&stages).Error)
	require.Len(t, stages, 3)

	past := time.Now().Add(-time.Hour)
	mk := func(owner models.User, stage models.CRMStage, status models.SalesOpportunityStatus, value float64, task *time.Time) {
		c := testutil.CreateTestContact(t, f.app.DB, f.orgID)
		o := models.SalesOpportunity{
			OrganizationID: f.orgID, ContactID: c.ID, OpportunityNumber: "OPP-STG-" + uuid.NewString()[:8],
			Stage: *stage.LegacyKey, StageID: &stage.ID, Status: status, AssignedUserID: &owner.ID,
			StageChangedAt: time.Now(), EstimatedValue: &value, NextTaskAt: task,
		}
		require.NoError(t, f.app.DB.Create(&o).Error)
	}
	mk(f.seller, stages[1], models.SalesOpportunityStatusAberta, 30, nil)
	mk(f.seller, stages[1], models.SalesOpportunityStatusAberta, 20, &past)
	mk(f.seller, stages[2], models.SalesOpportunityStatusPerdida, 999, nil)
	mk(f.teammate, stages[2], models.SalesOpportunityStatusAberta, 70, nil)
	mk(f.outsider, stages[1], models.SalesOpportunityStatusAberta, 500, nil)
	return f, p, stages
}

func TestCRMSummaryByStage_MatchesTheColumnsForEveryScopeAndFilter(t *testing.T) {
	f, p, stages := stagedFixture(t)
	allRole := testutil.CreateTestRoleWithKeys(t, f.app.DB, f.orgID, "sales-manager", []string{"sales_opportunities:read", "sales_opportunities:view_all"})
	admin := testutil.CreateTestUser(t, f.app.DB, f.orgID, testutil.WithRoleID(&allRole.ID))
	for _, user := range []models.User{f.seller, f.supervisor, *admin} {
		for _, filters := range []map[string]string{
			{},
			{"unit_id": f.unit.ID.String()},
			{"assigned_user_id": f.seller.ID.String()},
			{"task_overdue": "true"},
		} {
			params := map[string]string{"pipeline_id": p.ID.String()}
			for k, v := range filters {
				params[k] = v
			}
			code, s := summaryFor(t, f, user, params)
			require.Equal(t, fasthttp.StatusOK, code)
			byStage := map[uuid.UUID]stageTotal{}
			var open int64
			for _, st := range s.Stages {
				byStage[st.StageID] = st
				open += st.Count
			}
			for _, st := range stages {
				count, sum := columnFromList(t, f, user, st.ID, filters)
				assert.Equal(t, count, byStage[st.ID].Count, "count: user %s filters %v stage %s", user.Email, filters, st.Name)
				assert.InDelta(t, sum, byStage[st.ID].Value, 0.001, "value: user %s filters %v stage %s", user.Email, filters, st.Name)
			}
			assert.EqualValues(t, open, s.Abertas, "the open total is the sum of the columns")
		}
	}
}

func TestCRMSummaryByStage_SellerSeesOnlyTheirOwnAndClosedAreLeftOut(t *testing.T) {
	f, p, stages := stagedFixture(t)
	_, s := summaryFor(t, f, f.seller, map[string]string{"pipeline_id": p.ID.String()})
	got := map[uuid.UUID]stageTotal{}
	for _, st := range s.Stages {
		got[st.StageID] = st
	}
	assert.Equal(t, stageTotal{StageID: stages[0].ID, Count: 1, Value: 100}, got[stages[0].ID], "fixture's own open deal")
	assert.Equal(t, stageTotal{StageID: stages[1].ID, Count: 2, Value: 50}, got[stages[1].ID])
	assert.Zero(t, got[stages[2].ID].Count, "the lost deal is not in a column")
}

func TestCRMSummaryByStage_PipelineIsValidatedAndScoped(t *testing.T) {
	f, p, _ := stagedFixture(t)
	code, _ := summaryFor(t, f, f.supervisor, map[string]string{"pipeline_id": "nope"})
	assert.Equal(t, fasthttp.StatusBadRequest, code)

	other := testutil.CreateTestOrganization(t, f.app.DB)
	var foreign models.CRMPipeline
	require.NoError(t, f.app.DB.Where("organization_id = ?", other.ID).First(&foreign).Error)
	code, _ = summaryFor(t, f, f.supervisor, map[string]string{"pipeline_id": foreign.ID.String()})
	assert.Equal(t, fasthttp.StatusNotFound, code)

	// A deal in a second pipeline of the same org is left out of this pipeline's numbers.
	second := models.CRMPipeline{BaseModel: models.BaseModel{ID: uuid.New()}, OrganizationID: f.orgID, Name: "Projetos"}
	require.NoError(t, f.app.DB.Create(&second).Error)
	stage := models.CRMStage{BaseModel: models.BaseModel{ID: uuid.New()}, OrganizationID: f.orgID, PipelineID: second.ID, Name: "Briefing", Color: "#000000"}
	require.NoError(t, f.app.DB.Create(&stage).Error)
	_, s0 := summaryFor(t, f, f.supervisor, map[string]string{"pipeline_id": p.ID.String()})
	c := testutil.CreateTestContact(t, f.app.DB, f.orgID)
	v := 1000.0
	require.NoError(t, f.app.DB.Create(&models.SalesOpportunity{
		OrganizationID: f.orgID, ContactID: c.ID, OpportunityNumber: "OPP-STG-2ND", Stage: models.SalesOpportunityStagePotencial,
		StageID: &stage.ID, Status: models.SalesOpportunityStatusAberta, AssignedUserID: &f.seller.ID, StageChangedAt: time.Now(), EstimatedValue: &v,
	}).Error)
	_, s1 := summaryFor(t, f, f.supervisor, map[string]string{"pipeline_id": p.ID.String()})
	assert.Equal(t, s0.Abertas, s1.Abertas)
	assert.Equal(t, s0.ValorProspecto, s1.ValorProspecto)
}

// Without pipeline_id the response is exactly what it was: no "stages" field (old clients decode it as numbers).
func TestCRMSummaryByStage_OldResponseUnchangedWithoutPipeline(t *testing.T) {
	f, _, _ := stagedFixture(t)
	req := testutil.NewGETRequest(t)
	testutil.SetAuthContext(req, f.orgID, f.supervisor.ID)
	require.NoError(t, f.app.GetSalesOpportunitiesSummary(req))
	var resp struct {
		Data map[string]any `json:"data"`
	}
	require.NoError(t, json.Unmarshal(testutil.GetResponseBody(req), &resp))
	_, has := resp.Data["stages"]
	assert.False(t, has)
}
