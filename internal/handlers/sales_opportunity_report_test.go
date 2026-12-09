package handlers_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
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

// The Lista's PDF report: every deal the Lista would show for the same selection and screen filters (not only
// the loaded page), built by the server from the caller's own scope, with who issued it, the filters, a summary
// and one row per deal. Each export is audited; past 2.000 deals the server asks to narrow the filters.

type reportFixture struct {
	app                                *handlers.App
	org                                models.Organization
	manager, seller, teammate, outside models.User
	unit                               models.Unit
	sP, sO, sN                         models.CRMStage
}

func newReportFixture(t *testing.T) reportFixture {
	t.Helper()
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	sellerRole := testutil.CreateTestRoleWithKeys(t, app.DB, org.ID, "seller", []string{"sales_opportunities:read", "sales_opportunities:write"})
	mgrRole := testutil.CreateTestRoleWithKeys(t, app.DB, org.ID, "manager", []string{"sales_opportunities:read", "sales_opportunities:view_all"})
	f := reportFixture{app: app, org: *org}
	f.manager = *testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&mgrRole.ID), testutil.WithFullName("Gerente Relatório"))
	f.seller = *testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&sellerRole.ID), testutil.WithFullName("Vendedora Ana"))
	f.teammate = *testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&sellerRole.ID), testutil.WithFullName("Vendedor Bruno"))
	f.outside = *testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&sellerRole.ID), testutil.WithFullName("Vendedor Caio"))

	f.unit = models.Unit{OrganizationID: org.ID, Name: "SERRINHA"}
	require.NoError(t, app.DB.Create(&f.unit).Error)
	team := models.Team{BaseModel: models.BaseModel{ID: uuid.New()}, OrganizationID: org.ID, Name: "Serrinha " + uuid.NewString()[:6],
		IsActive: true, AssignmentStrategy: models.AssignmentStrategyRoundRobin, UnitID: &f.unit.ID}
	require.NoError(t, app.DB.Create(&team).Error)
	for _, u := range []models.User{f.seller, f.teammate} {
		require.NoError(t, app.DB.Create(&models.TeamMember{BaseModel: models.BaseModel{ID: uuid.New()}, TeamID: team.ID, UserID: u.ID, Role: models.TeamRoleAgent}).Error)
	}

	pipe := models.CRMPipeline{BaseModel: models.BaseModel{ID: uuid.New()}, OrganizationID: org.ID, Name: "Vendas"}
	require.NoError(t, app.DB.Create(&pipe).Error)
	stage := func(name string, pos int, legacy *models.SalesOpportunityStage) models.CRMStage {
		s := models.CRMStage{BaseModel: models.BaseModel{ID: uuid.New()}, OrganizationID: org.ID, PipelineID: pipe.ID, Name: name, Color: "#0ea5e9", Position: pos, LegacyKey: legacy}
		require.NoError(t, app.DB.Create(&s).Error)
		return s
	}
	pot, orc := models.SalesOpportunityStagePotencial, models.SalesOpportunityStageAbrirOrcamento
	f.sP = stage("Potencial", 0, &pot)
	f.sO = stage("Orçamento", 1, &orc) // a renamed default stage
	f.sN = stage("Negociação", 2, nil) // a stage created in the CRM
	return f
}

func day(d int) time.Time { return time.Date(2026, 11, d, 13, 0, 0, 0, time.UTC) }

type dealSpec struct {
	num     string
	owner   *models.User
	stage   models.CRMStage
	status  models.SalesOpportunityStatus
	opened  int
	value   float64
	edit    func(*models.SalesOpportunity)
	noOwner bool
	contact *models.Contact
}

func (f reportFixture) deal(t *testing.T, s dealSpec) models.SalesOpportunity {
	t.Helper()
	c := s.contact
	if c == nil {
		c = testutil.CreateTestContact(t, f.app.DB, f.org.ID)
	}
	stageID := s.stage.ID
	o := models.SalesOpportunity{
		OrganizationID: f.org.ID, ContactID: c.ID, OpportunityNumber: s.num,
		Stage: models.SalesOpportunityStagePotencial, StageID: &stageID, Status: s.status,
		OpenedAt: day(s.opened), StageChangedAt: day(s.opened), EstimatedValue: &s.value,
	}
	if s.owner != nil {
		o.AssignedUserID = &s.owner.ID
	}
	if s.edit != nil {
		s.edit(&o)
	}
	require.NoError(t, f.app.DB.Create(&o).Error)
	return o
}

// seed: seven deals across stages, situations, sellers, the store and the quick filters.
func (f reportFixture) seed(t *testing.T) {
	t.Helper()
	ptr := func(t time.Time) *time.Time { return &t }
	f.deal(t, dealSpec{num: "REP-01", owner: &f.seller, stage: f.sP, status: models.SalesOpportunityStatusAberta, opened: 1, value: 1000})
	f.deal(t, dealSpec{num: "REP-02", owner: &f.teammate, stage: f.sO, status: models.SalesOpportunityStatusAberta, opened: 2, value: 2500.5,
		edit: func(o *models.SalesOpportunity) { o.NextTaskAt = ptr(time.Now().Add(-48 * time.Hour)) }})
	f.deal(t, dealSpec{num: "REP-03", owner: &f.outside, stage: f.sN, status: models.SalesOpportunityStatusAberta, opened: 3, value: 700})
	f.deal(t, dealSpec{num: "REP-04", owner: &f.seller, stage: f.sO, status: models.SalesOpportunityStatusConvertida, opened: 4, value: 3200,
		edit: func(o *models.SalesOpportunity) { v := 3000.0; o.RealizedValue = &v; o.ConvertedAt = ptr(day(20)) }})
	f.deal(t, dealSpec{num: "REP-05", owner: &f.teammate, stage: f.sP, status: models.SalesOpportunityStatusPerdida, opened: 5, value: 900,
		edit: func(o *models.SalesOpportunity) {
			r := models.SalesLossReasonPreco
			o.LossReason, o.LossNotes, o.LostAt = &r, "achou caro", ptr(day(21))
		}})
	// Cancelled after a conversion: the closing date is the cancellation, not the conversion.
	f.deal(t, dealSpec{num: "REP-06", owner: &f.outside, stage: f.sO, status: models.SalesOpportunityStatusCancelada, opened: 6, value: 400,
		edit: func(o *models.SalesOpportunity) { o.ConvertedAt, o.CancelledAt = ptr(day(10)), ptr(day(25)) }})
	f.deal(t, dealSpec{num: "REP-07", stage: f.sP, status: models.SalesOpportunityStatusAberta, opened: 7, value: 50,
		edit: func(o *models.SalesOpportunity) { o.CreatedByAI = true }})
}

func (f reportFixture) report(t *testing.T, user models.User, params map[string]string) (int, []byte, *fasthttp.ResponseHeader) {
	t.Helper()
	req := testutil.NewGETRequest(t)
	testutil.SetAuthContext(req, f.org.ID, user.ID)
	for k, v := range params {
		testutil.SetQueryParam(req, k, v)
	}
	require.NoError(t, f.app.GetSalesOpportunitiesReport(req))
	return testutil.GetResponseStatusCode(req), testutil.GetResponseBody(req), &req.RequestCtx.Response.Header
}

// listNumbers is what the Lista shows for the same parameters, every page, in its order.
func (f reportFixture) listNumbers(t *testing.T, user models.User, params map[string]string) []string {
	t.Helper()
	req := testutil.NewGETRequest(t)
	testutil.SetAuthContext(req, f.org.ID, user.ID)
	testutil.SetQueryParam(req, "limit", "100")
	for k, v := range params {
		testutil.SetQueryParam(req, k, v)
	}
	require.NoError(t, f.app.ListSalesOpportunities(req))
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))
	var resp struct {
		Data struct {
			Opportunities []models.SalesOpportunity `json:"opportunities"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(testutil.GetResponseBody(req), &resp))
	out := []string{}
	for _, o := range resp.Data.Opportunities {
		out = append(out, o.OpportunityNumber)
	}
	return out
}

// reportText is the PDF's text in drawing order (row by row, cell by cell) with whitespace collapsed, so a
// cell that wraps inside its column reads as one phrase.
func reportText(t *testing.T, pdf []byte) string {
	t.Helper()
	return strings.Join(strings.Fields(reportRaw(t, pdf)), " ")
}

// reportRaw is the PDF's text in drawing order, line breaks kept: a cell that wraps shows as more than one line.
func reportRaw(t *testing.T, pdf []byte) string {
	t.Helper()
	bin, err := exec.LookPath("pdftotext")
	if err != nil {
		t.Skip("pdftotext not installed")
	}
	f, err := os.CreateTemp(t.TempDir(), "r-*.pdf")
	require.NoError(t, err)
	_, _ = f.Write(pdf)
	_ = f.Close()
	out, err := exec.Command(bin, "-q", "-enc", "UTF-8", "-raw", f.Name(), "-").Output()
	require.NoError(t, err, "the report must open in a PDF reader")
	return string(out)
}

var repNumber = regexp.MustCompile(`REP-\d{2,4}`)

func numbersIn(text string) []string {
	out := repNumber.FindAllString(text, -1)
	if out == nil {
		return []string{}
	}
	return out
}

func TestSalesReport_SameDealsAsTheListForEverySelectionAndFilter(t *testing.T) {
	f := newReportFixture(t)
	f.seed(t)
	cases := []map[string]string{
		{},
		{"stage_id": f.sP.ID.String(), "status": "aberta"},
		{"stage_id": f.sO.ID.String(), "status": "aberta"},
		{"stage_id": f.sN.ID.String(), "status": "aberta"},
		{"status": "convertida"},
		{"status": "perdida"},
		{"status": "cancelada"},
		{"unit_id": f.unit.ID.String()},
		{"assigned_user_id": f.seller.ID.String()},
		{"task_overdue": "true"},
		{"unassigned": "true"},
		{"ai": "true"},
		{"unit_id": f.unit.ID.String(), "status": "perdida"},
		{"unit_id": f.unit.ID.String(), "assigned_user_id": f.teammate.ID.String(), "stage_id": f.sO.ID.String(), "status": "aberta"},
		{"unit_id": f.unit.ID.String(), "status": "convertida", "task_overdue": "true"},
	}
	for _, p := range cases {
		t.Run(fmt.Sprint(p), func(t *testing.T) {
			status, body, _ := f.report(t, f.manager, p)
			require.Equal(t, fasthttp.StatusOK, status, string(body))
			assert.Equal(t, f.listNumbers(t, f.manager, p), numbersIn(reportText(t, body)), "the same deals as the Lista, in its order")
		})
	}
}

func TestSalesReport_ScopeComesFromTheServer(t *testing.T) {
	f := newReportFixture(t)
	f.seed(t)
	// A seller sees only their own deals, whatever they ask for.
	for _, p := range []map[string]string{{}, {"assigned_user_id": f.outside.ID.String()}, {"unit_id": f.unit.ID.String()}, {"status": "cancelada"}} {
		status, body, _ := f.report(t, f.seller, p)
		require.Equal(t, fasthttp.StatusOK, status)
		got := numbersIn(reportText(t, body))
		assert.Equal(t, f.listNumbers(t, f.seller, p), got, fmt.Sprint(p))
		for _, n := range got {
			assert.Contains(t, []string{"REP-01", "REP-04"}, n, "a seller's report holds only their deals")
		}
	}
}

func TestSalesReport_NeedsReadPermission(t *testing.T) {
	f := newReportFixture(t)
	f.seed(t)
	role := testutil.CreateTestRoleWithKeys(t, f.app.DB, f.org.ID, "no-sales", []string{"contacts:read"})
	u := *testutil.CreateTestUser(t, f.app.DB, f.org.ID, testutil.WithRoleID(&role.ID))
	status, _, _ := f.report(t, u, nil)
	assert.Equal(t, fasthttp.StatusForbidden, status)
}

func TestSalesReport_InvalidStageIsRejectedLikeTheList(t *testing.T) {
	f := newReportFixture(t)
	status, _, _ := f.report(t, f.manager, map[string]string{"stage_id": "nope"})
	assert.Equal(t, fasthttp.StatusBadRequest, status)
}

func TestSalesReport_DocumentHeaderFiltersSummaryAndRows(t *testing.T) {
	f := newReportFixture(t)
	f.seed(t)
	status, body, h := f.report(t, f.manager, nil)
	require.Equal(t, fasthttp.StatusOK, status)
	assert.Equal(t, "application/pdf", string(h.Peek("Content-Type")))
	assert.Regexp(t, `^attachment; filename="negocios-todos-\d{8}-\d{4}\.pdf"$`, string(h.Peek("Content-Disposition")))
	assert.True(t, strings.HasPrefix(string(body), "%PDF-"))
	text := reportText(t, body)
	for _, want := range []string{
		"Relatório de negócios", f.org.Name, "Gerado em", "Gerente Relatório", // who issued it
		"Todos", "VISIBILIDADE", "Todos os negócios", // the selection and the caller's scope
		"QUANTIDADE", "7", "R$ 8.750,50", // 7 deals; estimated 1000+2500,5+700+3200+900+400+50
		"VALOR REALIZADO", "R$ 3.000,00", // the converted one
		"Potencial", "Orçamento", "Negociação", // CRM stages by name, renamed and new ones too
		"Convertida", "Cancelada", "Perdida", "Preço", "achou caro", // lost: the reason and its note
		"Vendedora Ana", "Sem responsável",
		"25/11/2026", // the cancelled deal closed when it was cancelled
	} {
		assert.Contains(t, text, want)
	}
	assert.NotContains(t, text, "10/11/2026", "the cancelled deal's earlier conversion is not its closing date")
}

func TestSalesReport_LostSelectionShowsTheReasonColumn(t *testing.T) {
	f := newReportFixture(t)
	f.seed(t)
	_, body, h := f.report(t, f.manager, map[string]string{"status": "perdida"})
	text := reportText(t, body)
	assert.Contains(t, text, "Perdidos")
	assert.Contains(t, text, "MOTIVO DA PERDA")
	assert.Contains(t, text, "Preço")
	assert.Contains(t, text, "achou caro")
	assert.Contains(t, string(h.Peek("Content-Disposition")), "negocios-perdidos-")
}

func TestSalesReport_FiltersAreNamedFromTheServer(t *testing.T) {
	f := newReportFixture(t)
	f.seed(t)
	_, body, _ := f.report(t, f.manager, map[string]string{
		"unit_id": f.unit.ID.String(), "assigned_user_id": f.seller.ID.String(), "stage_id": f.sO.ID.String(), "status": "aberta",
		"task_overdue": "true", "ai": "true",
	})
	text := reportText(t, body)
	for _, want := range []string{"Orçamento", "SERRINHA", "Vendedora Ana", "Tarefa atrasada", "Criadas pela IA"} {
		assert.Contains(t, text, want)
	}
}

func TestSalesReport_ManyRowsSpanPagesWithTheHeaderRepeated(t *testing.T) {
	f := newReportFixture(t)
	c := testutil.CreateTestContact(t, f.app.DB, f.org.ID)
	for i := 0; i < 150; i++ {
		f.deal(t, dealSpec{num: fmt.Sprintf("REP-%04d", i), owner: &f.seller, stage: f.sP, status: models.SalesOpportunityStatusPerdida,
			opened: 1 + i%28, value: 10, contact: c})
	}
	_, body, _ := f.report(t, f.manager, nil)
	text := reportText(t, body)
	assert.Len(t, numbersIn(text), 150, "every deal, not a page of them")
	assert.Contains(t, text, "Página 1 de")
	assert.Contains(t, text, "Página 2 de")
	assert.GreaterOrEqual(t, strings.Count(text, "CONTATO"), 2, "the table header repeats on every page")
	assert.Contains(t, text, "Relatório de negócios")
}

func TestSalesReport_PastTheLimitAsksToNarrowTheFilters(t *testing.T) {
	f := newReportFixture(t)
	c := testutil.CreateTestContact(t, f.app.DB, f.org.ID)
	rows := make([]models.SalesOpportunity, 0, 2001)
	stageID := f.sP.ID
	for i := 0; i < 2001; i++ {
		v := 1.0
		rows = append(rows, models.SalesOpportunity{OrganizationID: f.org.ID, ContactID: c.ID, OpportunityNumber: fmt.Sprintf("BIG-%05d", i),
			Stage: models.SalesOpportunityStagePotencial, StageID: &stageID, Status: models.SalesOpportunityStatusPerdida,
			OpenedAt: day(1), StageChangedAt: day(1), EstimatedValue: &v, AssignedUserID: &f.seller.ID})
	}
	require.NoError(t, f.app.DB.CreateInBatches(&rows, 500).Error)
	status, body, _ := f.report(t, f.manager, nil)
	assert.Equal(t, fasthttp.StatusRequestEntityTooLarge, status)
	assert.Contains(t, string(body), "2000")
	var n int64
	f.app.DB.Model(&models.AuditLog{}).Where("organization_id = ? AND resource_type = ?", f.org.ID, "sales_opportunities_report").Count(&n)
	assert.Zero(t, n, "nothing was exported")

	// Narrowed below the limit, it goes through.
	f.deal(t, dealSpec{num: "REP-01", owner: &f.seller, stage: f.sO, status: models.SalesOpportunityStatusAberta, opened: 2, value: 5})
	status, _, _ = f.report(t, f.manager, map[string]string{"stage_id": f.sO.ID.String(), "status": "aberta"})
	assert.Equal(t, fasthttp.StatusOK, status)
}

func TestSalesReport_EachExportIsAudited(t *testing.T) {
	f := newReportFixture(t)
	f.seed(t)
	status, _, _ := f.report(t, f.manager, map[string]string{"status": "perdida", "unit_id": f.unit.ID.String()})
	require.Equal(t, fasthttp.StatusOK, status)
	var logs []models.AuditLog
	require.Eventually(t, func() bool { // the audit entry is written in the background
		f.app.DB.Where("organization_id = ? AND resource_type = ? AND action = ?", f.org.ID, "sales_opportunities_report", models.AuditActionAccessed).Find(&logs)
		return len(logs) == 1
	}, 5*time.Second, 50*time.Millisecond)
	assert.Equal(t, f.manager.ID, logs[0].UserID)
	raw, _ := json.Marshal(logs[0].Changes)
	for _, want := range []string{`"count"`, `"reference"`, `"perdida"`, f.unit.ID.String()} {
		assert.Contains(t, string(raw), want)
	}
}

func TestSalesReport_TheLongestDealNumberStaysOnOneLine(t *testing.T) {
	f := newReportFixture(t)
	// The system's own numbering (OPP-<date>-<6 digits>) is the longest a deal gets.
	f.deal(t, dealSpec{num: "OPP-20261208-000005", owner: &f.seller, stage: f.sP, status: models.SalesOpportunityStatusPerdida, opened: 1, value: 1})
	_, body, _ := f.report(t, f.manager, nil)
	assert.Contains(t, strings.Fields(reportText(t, body)), "OPP-20261208-000005")
}

func TestSalesReport_IsLandscapeWithEachDealOnOneLine(t *testing.T) {
	f := newReportFixture(t)
	c := testutil.CreateTestContact(t, f.app.DB, f.org.ID)
	require.NoError(t, f.app.DB.Model(c).Update("profile_name", "Maria Aparecida Santos").Error)
	ptr := func(t time.Time) *time.Time { return &t }
	for i := 0; i < 3; i++ {
		f.deal(t, dealSpec{num: fmt.Sprintf("OPP-20261208-00000%d", i), owner: &f.seller, stage: f.sP, status: models.SalesOpportunityStatusPerdida,
			opened: 5, value: 12877456.05, contact: c, edit: func(o *models.SalesOpportunity) {
				r := models.SalesLossReasonComprouConcorrente
				o.LossReason, o.LostAt = &r, ptr(day(21))
			}})
	}
	_, body, _ := f.report(t, f.manager, map[string]string{"status": "perdida"})
	assert.Contains(t, string(body), "/MediaBox [0 0 842 595]", "A4 landscape")
	assert.NotContains(t, string(body), "/MediaBox [0 0 595 842]")
	// Number, contact, reason, seller, value and both dates on one text line: no cell wraps.
	row := regexp.MustCompile(`OPP-20261208-00000\d Maria Aparecida Santos Comprou do concorrente Vendedora Ana R\$ 12\.877\.456,05 05/11/2026 \S 21/11/2026`)
	text := reportRaw(t, body)
	assert.Len(t, row.FindAllString(text, -1), 3, "every deal fits on one line")
	assert.Contains(t, text, "Página 1 de 1", "the compact header leaves room for the table on the first sheet")
}

// A PDF exported with a search says so, and its audit entry records the term: otherwise a filtered export reads as
// the whole list.
func TestSalesReport_SearchIsShownAndAudited(t *testing.T) {
	f := newReportFixture(t)
	f.seed(t)
	status, body, _ := f.report(t, f.manager, map[string]string{"q": "zz-termo"})
	require.Equal(t, fasthttp.StatusOK, status)
	text := reportText(t, body)
	assert.Contains(t, text, "BUSCA zz-termo") // labels are printed in capitals
	var logs []models.AuditLog
	require.Eventually(t, func() bool {
		f.app.DB.Where("organization_id = ? AND resource_type = ?", f.org.ID, "sales_opportunities_report").Find(&logs)
		return len(logs) == 1
	}, 5*time.Second, 50*time.Millisecond)
	raw, _ := json.Marshal(logs[0].Changes)
	assert.Contains(t, string(raw), `"q":"zz-termo"`)
}
