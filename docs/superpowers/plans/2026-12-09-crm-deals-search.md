# Busca na tela Negócios — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** uma caixa de busca na tela CRM › Negócios que acha negócios por número, contato (nome, telefone, CPF/CNPJ), NF e pedidos.

**Architecture:** o servidor ganha o parâmetro `q` em `filterSalesOpportunities` (já compartilhado por listagem, resumo e PDF da Lista), dentro do escopo do perfil. A tela guarda `q` na URL via `useCrmDealFilters` (entra em `filterParams`, que já chega a Quadro, Lista e resumo) e mostra a caixa em `DealsView`.

**Tech Stack:** Go + GORM (Postgres ILIKE/LIKE), Vue 3 + vue-router + @vueuse/core, vitest, testes Go com `testutil`.

**Spec:** `docs/superpowers/specs/2026-12-09-crm-deals-search-design.md`

## Global Constraints
- Branch `feature/crm-deals-search` a partir de `origin/development` 7a712a72, worktree `../whatc-crm-busca`. Commits locais; sem push/PR/merge sem autorização.
- Testes Go: `TEST_DATABASE_URL` e `TEST_REDIS_URL` (containers `whatomate_test_pg`/`whatomate_test_redis`, banco `whatomate_test`), sempre `-p 1`. Nunca o banco `whatomate_crm`.
- A busca nunca amplia o escopo (`visibleSalesOpportunities` continua antes).
- `%` e `_` digitados são literais (`escapeLike` de `contact_lookup.go`).
- Textos em pt-BR e en.

## Review Focus
1. Termo só com máscara/pontuação ("(11)", "529.982") — os dígitos devem achar telefone/CPF; pontuação sozinha não pode virar "tudo".
2. Termo com `%`/`_` — não pode listar tudo.
3. Vendedor com escopo próprio buscando o número de negócio de outro vendedor — zero resultados.
4. Negócio cujo contato foi excluído (soft delete) — continua achável pelo número, não quebra a consulta.
5. Voltar/avançar do navegador com `?q=` — a caixa reflete a URL.

---

### Task 1: parâmetro `q` no servidor

**Files:**
- Modify: `internal/handlers/sales_opportunities.go` (`filterSalesOpportunities`, ~l. 359)
- Test: `internal/handlers/sales_opportunities_search_test.go` (novo)

**Interfaces:**
- Produces: `GET /api/sales-opportunities?q=<termo>` e `GET /api/sales-opportunities/summary?q=<termo>` (e o PDF da Lista) filtram pelo termo.

- [ ] **Step 1: testes que falham** — `TestListSalesOpportunities_Search` com um gestor `view_all` e 3 negócios de contatos distintos (nome "Maria Souza", telefone "5511987650021", CPF "52998224725"; NF "NF-7781", pedido "PED-4410", XProcess "XP9001"), números `OPP-20261209-000021`, `-000022`, `-000023`. Casos (subtestes, cada um afirma os IDs exatos retornados):
  - `q=000021` → só o 1º; `q=opp-20261209-000022` → só o 2º (maiúsculas não importam)
  - `q=maria` → o do contato Maria; `q=(11) 98765` → o do telefone; `q=529.982.247-25` → o do CPF
  - `q=nf-7781`, `q=ped-4410`, `q=xp9001` → cada um o seu
  - `q=%` e `q=_` → zero; `q=   ` → os 3 (termo vazio é ignorado)
  - `q=()-.` (só pontuação) → zero
  - `TestListSalesOpportunities_SearchRespectsScope`: vendedor só com `sales_opportunities:read` (escopo próprio), `q` com o número de um negócio de outro vendedor → `total` 0.
  - `TestSalesOpportunitiesSummary_Search`: `q=000021` → `abertas` 1.
  - Contato com `deleted_at` preenchido: `q=<número>` ainda acha o negócio.
- [ ] **Step 2: rodar e ver falhar**
  Run: `go test -p 1 ./internal/handlers/ -run 'TestListSalesOpportunities_Search|TestSalesOpportunitiesSummary_Search' -count=1`
  Expected: FAIL (o filtro ainda ignora `q`: devolve os 3).
- [ ] **Step 3: implementar em `filterSalesOpportunities`**: `term := strings.TrimSpace(string(args.Peek("q")))`, cortado em 100 caracteres; vazio → nada. `like := "%" + escapeLike(term) + "%"`. Condição única: `sales_opportunities.opportunity_number ILIKE ? OR invoice_number ILIKE ? OR order_number ILIKE ? OR xprocess_num_pedido ILIKE ? OR EXISTS (SELECT 1 FROM contacts c WHERE c.id = sales_opportunities.contact_id AND (c.profile_name ILIKE ? <dígitos>))`, onde `<dígitos>` é `OR c.phone_number LIKE ? OR c.cpfcnpj LIKE ?` com `%dígitos%` só quando `contactutil.NormalizePhone(term)` tem 3+ dígitos. Sem filtro por `c.deleted_at` (o negócio continua achável pelo número).
- [ ] **Step 4: rodar e ver passar** — mesmo comando. Expected: PASS. Depois `go test -p 1 ./internal/handlers/ -count=1` (falhas só as 3 preexistentes conhecidas).
- [ ] **Step 5: commit** `feat(crm): busca q na listagem e no resumo de negócios`

### Task 2: `q` nos filtros da tela

**Files:**
- Modify: `frontend/src/composables/useCrmDealFilters.ts`
- Test: `frontend/src/composables/useCrmDealFilters.spec.ts`

**Interfaces:**
- Consumes: Task 1 (`q`).
- Produces: `useCrmDealFilters()` devolve também `search: WritableComputedRef<string>` (lê `?q=`, grava via `setParams({ q })`, que já derruba `page`); `filterParams` inclui `q` quando não vazio (texto aparado).

- [ ] **Step 1: testes que falham**: `?q=0021` → `filterParams.value` contém `q: '0021'` e `search.value === '0021'`; `search.value = 'maria'` → `router.replace` com `q: 'maria'` e sem `page`; `search.value = '  '` → `q` removido da URL.
- [ ] **Step 2:** `npx vitest run src/composables/useCrmDealFilters.spec.ts` → FAIL (`search` não existe).
- [ ] **Step 3:** implementar `search` e a entrada `q` em `filterParams`.
- [ ] **Step 4:** mesmo comando → PASS.
- [ ] **Step 5: commit** `feat(crm): q nos filtros de negócios, guardado na URL`

### Task 3: a caixa de busca e o "nada encontrado"

**Files:**
- Modify: `frontend/src/views/crm/DealsView.vue`, `frontend/src/components/crm/CrmDealsList.vue`, `frontend/src/components/crm/CrmPipelineBoard.vue`, `frontend/src/i18n/locales/pt-BR.json`, `frontend/src/i18n/locales/en.json`
- Test: `frontend/src/views/crm/DealsView.spec.ts`, `frontend/src/components/crm/CrmDealsList.spec.ts`, `frontend/src/components/crm/CrmPipelineBoard.spec.ts`

**Interfaces:**
- Consumes: Task 2 (`search`, `filterParams` com `q`).
- Produces: `data-testid="deals-search"` (input) e `"deals-search-clear"` (✕); chaves `crmDeals.searchPlaceholder`, `crmDeals.searchClear`, `crmDeals.searchEmpty` (`"Nenhum negócio encontrado para '{term}'"`).

- [ ] **Step 1: testes que falham**:
  - DealsView: com timers falsos, digitar "0021" e avançar 300 ms → `router.replace` com `q: '0021'`; antes dos 300 ms, nada. ✕ → `q` removido e a caixa vazia. `?q=maria` na URL → a caixa mostra "maria" e o resumo é chamado com `q: 'maria'`. Mudar a URL de fora (voltar do navegador) → a caixa acompanha.
  - CrmDealsList: com `filters.q = 'xyz'` e lista vazia → título vazio "Nenhum negócio encontrado para 'xyz'"; sem `q` → o texto atual (`crmDeals.listEmpty`).
  - CrmPipelineBoard: com `filters.q` e todas as colunas carregadas vazias → mensagem `crmDeals.searchEmpty` acima das colunas; com algum cartão → sem mensagem.
- [ ] **Step 2:** `npx vitest run src/views/crm/DealsView.spec.ts src/components/crm/CrmDealsList.spec.ts src/components/crm/CrmPipelineBoard.spec.ts` → FAIL.
- [ ] **Step 3:** caixa (`Input` com ícone de lupa e ✕, `aria-label`) na barra de Quadro/Lista; valor local sincronizado com `search` (watch da URL) e gravado com `useDebounceFn(…, 300)`; mensagens nos dois componentes; chaves nos dois idiomas.
- [ ] **Step 4:** mesmo comando → PASS; depois `npx vitest run` (suíte toda) e `npx vue-tsc --noEmit`.
- [ ] **Step 5: commit** `feat(crm): caixa de busca na tela Negócios`
