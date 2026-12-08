# Plano — CRM pipeline de negócios (spec rev 2)

Spec: `docs/superpowers/specs/2026-12-07-crm-pipeline-etapas.md`
Branch base: `feature/crm-pipeline` (de `origin/development` 2e680fdf). Cada etapa = 1 PR pequeno para
`development`, com testes próprios, e a suíte de vendas existente verde em todas.

Pré-requisito: `feature/crm-permissao` (9eedda30, hoje só no `development` local) chega ao
`origin/development`; rebasear esta branch sobre ela antes da etapa 2.

## Etapa 1 — Modelo e migração (sem mudança de comportamento)
- `internal/models/crm_pipeline.go`: `CRMPipeline`, `CRMStage` (§3).
- `sales_opportunities.stage_id` (nullable) + `sales_opportunity_events.from/to_stage_id` e `*_stage_name`.
- Migração idempotente em `database/postgres.go` (§3.1) + seed do pipeline na criação de org.
- Testes: backfill das 3 etapas; rodar 2x; org sem oportunidades; flag de direcionamento/SLA copiada.
- Pronto quando: nenhuma oportunidade com `stage_id` nulo nos dados de teste e handlers intocados.

## Etapa 2 — Permissões
- `crm.stages` (read/manage) e `crm.pipelines` (manage) no `permission_catalog.go`, grupo "sales".
- Backfill: perfis com acesso a gestão de vendas ganham `crm.stages` manage; os demais, read.
- Perfis semeados Gerente comercial / Vendedor / Consulta conforme §4.0.
- Testes: matriz dos 4 perfis × (ler etapas, gerir etapas, mover negócio).

## Etapa 3 — Escrita dual em vendas (compatibilidade)
- `ChangeSalesOpportunityStage` aceita `stage_id` ou `stage`; grava **os dois** campos (enum via
  `legacy_key`; etapas sem `legacy_key` gravam o enum do vizinho legado mais próximo à esquerda,
  só para manter telas antigas legíveis).
- Criação manual e chatbot usam a primeira etapa do pipeline padrão.
- Eventos gravam ids + snapshot de nome.
- Listagem: filtro `stage_id`; `stage` legado intacto. Resposta ganha `stage_id` (aditivo).
- Regras §4.3 lidas da etapa (`requires_direcionamento`, `sla_days`) em `sales_opportunities.go`,
  `sla_processor.go`, `widgets.go`.
- Testes: regressão §1.1 completa (chatbot, X-Process, NF/pedido, perda, SLA, filtro legado).

## Etapa 4 — API de etapas
- `internal/handlers/crm_stages.go`: GET pipelines, POST/PUT/DELETE etapa, PUT ordem (§4.1, §4.4).
- Auditoria com `audit.LogAuditTx` na mesma transação.
- Testes: isolamento por org, 403 por perfil, 409 na exclusão sem destino e da última etapa,
  ordem inválida → 400, transferência não reinicia `stage_changed_at`, uma linha de auditoria por ação.

## Etapa 5 — Tela Negócios
- `api.ts`: tipos `CRMPipeline`, `CRMStage`; cliente dos endpoints.
- `CrmPipelineBoard.vue` + `views/crm/DealsView.vue`, rota `/crm/deals`, menu CRM › Negócios.
- Barra com seletor de pipeline (via URL), faixa de indicadores, colunas em seta, "+ Negócio rápido",
  "+" entre colunas, edição inline, popover de etapa, reordenar, arrastar cartões, zonas Ganho/Perdido
  que abrem os diálogos atuais. Controles de etapa ocultos sem `crm.stages` manage.
- Endpoint de indicadores (abertos, valor, conversão) por pipeline.
- i18n pt-BR/en. Spec do board (criar inline, renomear, mover com rollback, sem permissão).
- Central de Vendas continua no menu.

## Etapa 6 — Homologação
- Ambiente de treino (Contabo) com cópia de dados reais anonimizada: roteiro cobrindo §1.1 e §6.
- Só após aprovação: PR que tira a Central de Vendas do menu (rota fica redirecionando para `/crm/deals`).
- Remoção do enum `stage` fica para entrega posterior, depois de um ciclo em produção.

## Fora deste plano
Vários pipelines, túneis, origem do lead, visões Lista/Atividades/Calendário, relatórios do §7 do spec.
