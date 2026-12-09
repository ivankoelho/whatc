package handlers

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

// The Lista's PDF report (CRM › Negócios › Lista): every deal the Lista shows for the same selection and screen
// filters, not only the loaded page. The deals come from salesListQuery, the Lista's own criteria, so the
// caller's scope and permission are the server's (nothing the request says widens them). Each export is
// audited with its reference, which is printed on every page.

// salesReportMaxRows bounds one export; past it the caller narrows the filters (an asynchronous export is future work).
const salesReportMaxRows = 2000

var (
	salesLossReasonLabels = map[models.SalesLossReason]string{
		models.SalesLossReasonClienteDesistiu:    "Cliente desistiu",
		models.SalesLossReasonPreco:              "Preço",
		models.SalesLossReasonPrazo:              "Prazo",
		models.SalesLossReasonIndisponibilidade:  "Indisponibilidade",
		models.SalesLossReasonComprouConcorrente: "Comprou do concorrente",
		models.SalesLossReasonSemRetorno:         "Sem retorno do cliente",
		models.SalesLossReasonProblemaComercial:  "Problema comercial",
		models.SalesLossReasonOutro:              "Outro",
	}
	salesLegacyStageLabels = map[models.SalesOpportunityStage]string{
		models.SalesOpportunityStagePotencial:      "Potencial",
		models.SalesOpportunityStageAbrirOrcamento: "Abrir orçamento",
		models.SalesOpportunityStageDirecionada:    "Direcionada",
	}
	// The Lista's selector, by status (a stage is named from the pipeline).
	salesSelectionLabels = map[string]string{"aberta": "Abertos", "convertida": "Convertidos", "perdida": "Perdidos", "cancelada": "Cancelados"}
	salesStatusLabels    = map[models.SalesOpportunityStatus]string{
		models.SalesOpportunityStatusConvertida: "Convertida",
		models.SalesOpportunityStatusPerdida:    "Perdida",
		models.SalesOpportunityStatusCancelada:  "Cancelada",
	}
	salesQuickFilterLabels = []struct{ key, label string }{
		{"task_overdue", "Tarefa atrasada"}, {"has_meeting", "Com reunião marcada"}, {"from_ad", "Veio de anúncio"},
		{"ai", "Criadas pela IA"}, {"unassigned", "Sem responsável"},
	}
	salesScopeLabels = map[string]string{salesScopeAll: "Todos os negócios", salesScopeTeam: "Negócios da equipe", salesScopeOwn: "Somente os próprios negócios"}
	nonSlug          = regexp.MustCompile(`[^a-z0-9]+`)
	slugAccents      = strings.NewReplacer("á", "a", "à", "a", "â", "a", "ã", "a", "é", "e", "ê", "e", "í", "i", "ó", "o", "ô", "o", "õ", "o", "ú", "u", "ü", "u", "ç", "c")
)

// GetSalesOpportunitiesReport answers GET /api/sales-opportunities/report with the Lista's parameters.
func (a *App) GetSalesOpportunitiesReport(r *fastglue.Request) error {
	orgID, userID, err := a.requireAuth(r, models.ResourceSalesOpportunities, models.ActionRead)
	if err != nil {
		return nil
	}
	query, bad := a.salesListQuery(r, orgID, userID)
	if bad != "" {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, bad, nil, "")
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to count sales opportunities", nil, "")
	}
	if total > salesReportMaxRows {
		return r.SendErrorEnvelope(fasthttp.StatusRequestEntityTooLarge,
			fmt.Sprintf("%d deals match these filters, more than the %d a report holds: narrow the filters (store, seller, stage) and export again", total, salesReportMaxRows), nil, "")
	}
	var deals []models.SalesOpportunity
	if err := query.Order("sales_opportunities.opened_at DESC, sales_opportunities.id DESC").Find(&deals).Error; err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to list sales opportunities", nil, "")
	}

	args := r.RequestCtx.QueryArgs()
	param := func(k string) string { return string(args.Peek(k)) }
	stageNames := map[uuid.UUID]string{}
	var stages []models.CRMStage
	a.DB.Unscoped().Select("id", "name").Where("organization_id = ?", orgID).Find(&stages)
	for _, s := range stages {
		stageNames[s.ID] = s.Name
	}

	// What the report is of, named by the server from the ids it was given.
	selection, slug := "Todos", "todos"
	if raw := param("stage_id"); raw != "" {
		id, _ := uuid.Parse(raw) // salesListQuery already refused a malformed one
		selection = stageNames[id]
		if selection == "" {
			selection = "Etapa"
		}
		slug = "etapa-" + fileSlug(selection)
	} else if l, ok := salesSelectionLabels[param("status")]; ok {
		selection, slug = l, fileSlug(l)
	}
	unit, seller, quick := "Todas", "Todos", []string{}
	if raw := param("unit_id"); raw != "" {
		var u models.Unit
		unit = "—"
		if a.DB.Select("name").Where("id = ? AND organization_id = ?", raw, orgID).First(&u).Error == nil {
			unit = u.Name
		}
	}
	if raw := param("assigned_user_id"); raw != "" {
		seller = "—"
		if id, err := uuid.Parse(raw); err == nil {
			if n := a.chatUserNames([]uuid.UUID{id})[id]; n != "" {
				seller = n
			}
		}
	}
	filters := map[string]string{}
	for _, k := range []string{"stage_id", "status", "unit_id", "assigned_user_id"} {
		if v := param(k); v != "" {
			filters[k] = v
		}
	}
	for _, q := range salesQuickFilterLabels {
		if param(q.key) == "true" {
			quick = append(quick, q.label)
			filters[q.key] = "true"
		}
	}
	// The Negócios search box narrows the rows too (salesListQuery): name it, or a searched export reads as the whole list.
	search := strings.TrimSpace(param("q"))
	if search != "" {
		filters["q"] = search
	}
	quickText := strings.Join(quick, ", ")
	if quickText == "" {
		quickText = "Nenhum"
	}

	loc := a.orgLocation(orgID)
	at := time.Now()
	ref := reportReference(orgID, uuid.Nil, userID, "NEG", at)
	orgName := "WhatC"
	var org models.Organization
	if a.DB.Select("name").Where("id = ?", orgID).First(&org).Error == nil && org.Name != "" {
		orgName = org.Name
	}
	issuedBy := a.chatUserNames([]uuid.UUID{userID})[userID]
	stamp := at.In(loc).Format("02/01/2006 15:04")

	lostOnly := param("status") == string(models.SalesOpportunityStatusPerdida) && param("stage_id") == ""
	var estimated, realized float64
	byStatus := map[models.SalesOpportunityStatus]int{}
	rows := make([][]string, 0, len(deals))
	date := func(t *time.Time) string {
		if t == nil {
			return ""
		}
		return t.In(loc).Format("02/01/2006")
	}
	for _, o := range deals {
		byStatus[o.Status]++
		value := ""
		if o.EstimatedValue != nil {
			estimated += *o.EstimatedValue
			value = brl(*o.EstimatedValue)
		}
		if o.Status == models.SalesOpportunityStatusConvertida && o.RealizedValue != nil {
			realized += *o.RealizedValue
		}
		contact := ""
		if o.Contact != nil {
			contact = o.Contact.ProfileName
			if contact == "" {
				contact = o.Contact.PhoneNumber
			}
		}
		owner := "Sem responsável"
		if o.AssignedUser != nil {
			owner = o.AssignedUser.FullName
		}
		situation := salesStatusLabels[o.Status]
		switch o.Status {
		case models.SalesOpportunityStatusAberta:
			if o.StageID != nil {
				situation = stageNames[*o.StageID]
			}
			if situation == "" {
				situation = salesLegacyStageLabels[o.Stage]
			}
		case models.SalesOpportunityStatusPerdida:
			if lostOnly {
				situation = lossText(o)
			} else {
				situation += " — " + lossText(o)
			}
		}
		// The closing date follows the status: a deal cancelled after a conversion closed when it was cancelled.
		var closed *time.Time
		switch o.Status {
		case models.SalesOpportunityStatusConvertida:
			closed = o.ConvertedAt
		case models.SalesOpportunityStatusPerdida:
			closed = o.LostAt
		case models.SalesOpportunityStatusCancelada:
			closed = o.CancelledAt
		}
		dates := date(&o.OpenedAt)
		if closed != nil {
			dates += " – " + date(closed)
		}
		rows = append(rows, []string{o.OpportunityNumber, contact, situation, owner, value, dates})
	}

	d := newPDF("Relatório de negócios - "+selection, "Gerado em "+stamp+" por "+issuedBy)
	d.org, d.ref, d.kind = orgName, ref, "Relatório de negócios"
	d.setLandscape() // one row per line and fewer sheets: the table has the whole width
	d.y -= 6
	d.textAt(repLeft, d.y-14, orgName, 15, true, colInk)
	d.textRight(repLeft+d.contentW(), d.y-12, "RELATÓRIO DE NEGÓCIOS", 9, true, colAccent)
	d.y -= 26
	d.hline(repLeft, d.y, d.contentW(), colLine)
	d.y -= 12
	d.textAt(repLeft, d.y-8, "SELEÇÃO DA LISTA", 7, true, colMuted)
	d.textAt(repLeft, d.y-24, selection, 17, true, colInk)
	d.y -= 34

	d.section("01", "Filtros", "Os critérios da Lista no momento da exportação")
	filterCells := []reportCell{
		{"Seleção", selection}, {"Visibilidade", salesScopeLabels[a.salesScope(userID, orgID)]},
		{"Loja", unit}, {"Vendedor", seller},
		{"Filtros rápidos", quickText}, {"Referência", ref},
		{"Gerado por", issuedBy}, {"Gerado em", stamp},
	}
	if search != "" {
		filterCells = append(filterCells, reportCell{"Busca", search})
	}
	d.grid(filterCells)
	d.section("02", "Resumo", "")
	parts := []string{}
	for _, s := range []models.SalesOpportunityStatus{models.SalesOpportunityStatusAberta, models.SalesOpportunityStatusConvertida, models.SalesOpportunityStatusPerdida, models.SalesOpportunityStatusCancelada} {
		if n := byStatus[s]; n > 0 {
			parts = append(parts, fmt.Sprintf("%s: %d", salesSelectionLabels[string(s)], n))
		}
	}
	cells := []reportCell{{"Quantidade", fmt.Sprint(total)}, {"Valor estimado", brl(estimated)}, {"Por situação", strings.Join(parts, " · ")}}
	if byStatus[models.SalesOpportunityStatusConvertida] > 0 {
		cells = append(cells, reportCell{"Valor realizado (convertidos)", brl(realized)})
	}
	d.grid(cells)
	d.section("03", "Negócios", fmt.Sprintf("%d negócio(s), do mais recente ao mais antigo", total))
	third := "Etapa / situação"
	if lostOnly {
		third = "Motivo da perda"
	}
	d.table([]reportCol{{"Nº", 116}, {"Contato", 140}, {third, 180}, {"Responsável", 100}, {"Valor estimado", 90}, {"Aberto – fechado", 120}}, rows)

	h := &r.RequestCtx.Response.Header
	h.Set("Content-Type", "application/pdf")
	h.Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"negocios-%s-%s.pdf\"", slug, at.In(loc).Format("20060102-1504")))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, no-store")
	r.RequestCtx.SetBody(d.bytes())
	a.logAudit(orgID, userID, "sales_opportunities_report", uuid.Nil, models.AuditActionAccessed, nil,
		map[string]any{"reference": ref, "count": total, "selection": selection, "filters": filters})
	return nil
}

// lossText is the loss reason and, when there is one, its note.
func lossText(o models.SalesOpportunity) string {
	s := ""
	if o.LossReason != nil {
		s = salesLossReasonLabels[*o.LossReason]
	}
	if n := strings.TrimSpace(o.LossNotes); n != "" {
		if s != "" {
			s += ": "
		}
		s += n
	}
	return s
}

// brl formats a value as Brazilian reais: R$ 1.234,56.
func brl(v float64) string {
	sign := ""
	if v < 0 {
		sign, v = "-", -v
	}
	s := fmt.Sprintf("%.2f", v)
	whole, cents := s[:len(s)-3], s[len(s)-2:]
	var b strings.Builder
	for i, c := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(c)
	}
	return sign + "R$ " + b.String() + "," + cents
}

// fileSlug turns a label into a file-name piece: lower case ASCII and dashes.
func fileSlug(s string) string {
	return strings.Trim(nonSlug.ReplaceAllString(slugAccents.Replace(strings.ToLower(s)), "-"), "-")
}
