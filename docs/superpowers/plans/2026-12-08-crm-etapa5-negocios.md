# Etapa 5 — Tela CRM › Negócios: plano de implementação

> **Para agentes:** sub-skill obrigatória: superpowers:subagent-driven-development (recomendada) ou superpowers:executing-plans. Passos em checkbox (`- [ ]`).

**Objetivo:** tela `/crm/deals` com o kanban do pipeline: etapas dinâmicas, editáveis no quadro, e negócios arrastáveis entre elas.

**Arquitetura:**
- **Backend:** só dois acréscimos aditivos.
  - `stage_id` opcional na criação de negócio.
  - Filtro `pipeline_id` e agregação por etapa no resumo que já existe.
- **Frontend:**
  - Lê `GET /api/crm/pipelines` (Etapa 4) e lista negócios por `stage_id` (Etapa 3).
  - Move negócios com `PUT /api/sales-opportunities/{id}/stage` passando `stage_id`.
  - Gerencia etapas com as rotas `/api/crm/...` da Etapa 4.
- **Reaproveitamento:** o cartão e os diálogos são os mesmos da Central de Vendas (`SalesOpportunityCard`, `SalesOpportunityDialog`, diálogos de ganho/perda), e o padrão de arrasto otimista vem do `SalesOpportunityBoard.vue`.

**Stack:** Go (fastglue, GORM), Vue 3 + TS, vuedraggable, reka-ui (popover/dialog), vitest, vue-tsc.

**Spec:** `docs/superpowers/specs/2026-12-07-crm-pipeline-etapas.md` §5. Este plano detalha a "Etapa 5" de `docs/superpowers/plans/2026-12-07-crm-pipeline-etapas.md`.

**Branch:** `feature/crm-etapa5-negocios`, sobre `development` `d3dcf3b4`, worktree `../whatc-crm-etapa5`. Uma PR para `development` no fim.

## Restrições globais

- Compatibilidade §1.1: nenhuma rota ou campo existente é removido. A Central de Vendas (`/sales/operation`) continua no menu e funcionando.
- O enum legado `stage` não é removido.
- Permissões:
  - ver o quadro: `sales_opportunities:read`;
  - mover e criar negócio: `sales_opportunities:write`;
  - criar, renomear, recolorir, reordenar e configurar etapa: `crm.stages:write`;
  - excluir etapa: `crm.stages:delete`.

  Sem a permissão, o controle não aparece.
- Ordem de lock (Etapa 4): pipeline → etapas → negócios. O `stage_id` na criação trava a etapa com `lockLiveStage` (`FOR SHARE`).
- Erros da API que a tela trata: 400 (etapa sumiu ou é de outro pipeline), 403, 404, e 409 na exclusão sem destino ou com `legacy_key`, que já traz a contagem.
- i18n pt-BR e en. Visual com os tokens do redesign (#112) e o padrão Kommo: cabeçalho em seta com a cor da etapa, contador e soma em R$.
- Testes Go com `-p 1`. Os pacotes `internal/handlers` e `internal/database` precisam de `-timeout 60m` ou mais.

## Critérios obrigatórios (aprovação 2026-12-08)

1. **Indicadores íntegros:** os totais por etapa usam exatamente os filtros, as permissões, o escopo do vendedor e o
   isolamento por organização da listagem (mesma função `visibleSalesOpportunities` + `filterSalesOpportunities`).
   Contador, soma e cartões carregados não podem divergir.
2. **Concorrência na criação:** `stage_id` validado e travado dentro da transação existente; a regra de um negócio
   aberto por contato continua protegida contra criação concorrente e nunca muda a etapa do negócio já existente.
3. **Arrastar:** rollback restaura posição, etapa e totais quando a API falha; Ganho/Perdido não mudam a etapa antes
   da confirmação da operação.
4. **Permissões:** testar a visibilidade dos controles **e** a autorização efetiva no backend (403).
5. **Compatibilidade:** Central de Vendas, diálogos, chatbot, criação de oportunidades e alertas continuam
   funcionando; nada é removido nem redirecionado nesta etapa.

Gates: Tarefas 1–4 autorizadas; parada obrigatória após a 4 para aprovação visual; 5–8 só depois dela, com revisão
independente da branch inteira no fim; push/PR/merge/deploy exigem autorização própria.

## Decisões aprovadas (D1–D4, 2026-12-08)

- **D1. Negócio rápido na coluna:** campo `stage_id` opcional em `POST /api/sales-opportunities`, aditivo. **Recomendado.**
  - A alternativa, criar e depois mover, gera dois eventos e um SLA errado.
  - A regra de um negócio aberto por contato continua valendo: se o contato já tem um, a API devolve esse negócio sem mudar a etapa, e a tela avisa.
- **D2. Indicadores e totais por coluna:** estender o `GET /api/sales-opportunities/summary` com `pipeline_id` e um campo `stages: [{stage_id, count, value}]` só com os abertos. **Recomendado.**
  - O resumo já calcula abertos, valor e conversão com o mesmo escopo e os mesmos filtros da lista.
  - A alternativa é um endpoint novo; o plano antigo previa um, mas seria duplicação.
- **D3. Checkpoint visual:** depois da Tarefa 4 (quadro só leitura), paro e mostro a prévia para aprovar o layout antes das tarefas de edição. O protótipo antigo nunca foi aprovado.
- **D4. Link do sino:** o alerta de tarefa atrasada continua abrindo `/sales/operation`. Trocar para `/crm/deals` fica para a Etapa 6, junto com a aposentadoria da Central. A tela nova também aceita `?opportunity=<id>`.

## Pontos de revisão (casos que a spec não cobre)

1. A etapa some enquanto o cartão é arrastado (outra pessoa a excluiu): a API responde 400. A tela reverte o cartão, avisa e recarrega o pipeline.
2. Negócio rápido para um contato que já tem negócio aberto: a API devolve o existente. A tela avisa "Este contato já tem o negócio OPP-…" e abre o cartão dele, sem criar duplicado.
3. `?pipeline=` inválido ou de outra organização: a tela cai no primeiro pipeline e corrige a URL.
4. Coluna com mais negócios do que a página carregada: o contador e a soma vêm do resumo (D2), não da página. O "carregar mais" continua por `stage_id`.
5. Excluir a última etapa, ou etapa com `legacy_key` sem destino: o 409 da API vira uma mensagem no diálogo, que continua aberto.

---

### Tarefa 1: criar negócio direto numa etapa (D1)

**Arquivos:**
- Modificar: `internal/handlers/sales_opportunities.go`, em `createSalesOpportunityRequest` e `CreateSalesOpportunity`.
- Teste: `internal/handlers/crm_stage_dual_write_test.go`.

**Interfaces:** produz `POST /api/sales-opportunities` com `stage_id?: uuid`. A resposta é a mesma de hoje.

- [ ] Testes `TestCreateSalesOpportunity_InStage_*`:
  - `stage_id` vivo do pipeline da organização → 201, com `stage_id` igual ao enviado e `stage` igual à `legacy_key` dessa etapa, ou `""` se ela não tiver;
  - um único evento `created`;
  - `stage_id` de outra organização → 400;
  - `stage_id` excluído → 400;
  - contato com negócio aberto → devolve o existente, etapa inalterada, evento `retriggered`;
  - sem `stage_id` → primeira etapa, como hoje.
- [ ] Rodar com `go test -p 1 -run TestCreateSalesOpportunity_InStage ./internal/handlers/` e ver falhar.
- [ ] Implementar: validar a etapa com `pipelineStages` e `lockLiveStage`, dentro da transação que já existe em `createOrRetriggerSalesOpportunity`, e passar a etapa escolhida no lugar da primeira.
- [ ] Rodar o mesmo teste e ver passar; rodar também `-run 'TestCRM|TestSales|TestCreateSales'`, que deve continuar verde.
- [ ] Commit `feat(crm): criar negocio direto numa etapa`.

### Tarefa 2: resumo por pipeline e por etapa (D2)

**Arquivos:**
- Modificar: `internal/handlers/sales_opportunity_summary.go`.
- Teste: `internal/handlers/sales_opportunity_summary_test.go` (criar, se não existir).

**Interfaces:** produz `GET /api/sales-opportunities/summary?pipeline_id=<uuid>`. Os campos atuais ficam, e entra `stages: [{stage_id: string, count: number, value: number}]`, só com os abertos.

- [ ] Testes `TestSalesSummary_ByStage_*`:
  - 2 negócios abertos na etapa A, com valores 100 e 50, e 1 na etapa B → `stages` traz A = {2, 150} e B = {1, valor};
  - os fechados não entram em `stages`;
  - `pipeline_id` inválido → 400;
  - o escopo do vendedor vale igual à lista: ele só soma os próprios.
- [ ] Ver os testes falharem.
- [ ] Implementar: `base()` ganha o filtro `stage_id IN (etapas do pipeline)` quando há `pipeline_id`, e uma consulta `GROUP BY stage_id` produz `stages`.
- [ ] Ver os testes passarem; commit `feat(crm): resumo por pipeline e por etapa`.

### Tarefa 3: tipos e cliente da API no front

**Arquivos:** modificar `frontend/src/services/api.ts`.

**Interfaces (produz):**
- `CRMStage { id, pipeline_id, name, color, position, legacy_key?, requires_direcionamento, sla_days? }`
- `CRMPipeline { id, name, stages: CRMStage[] }`
- `SalesOpportunity` ganha `stage_id: string`.
- `crmService`:
  - `pipelines()`
  - `createStage(pipelineId, {name, color, position})`
  - `updateStage(id, patch)`
  - `reorderStages(pipelineId, ids)`
  - `deleteStage(id, moveToStageId?)`
- `salesOpportunitiesService.changeStage` aceita `{stage_id}`; `create` aceita `stage_id`; `summary` aceita `pipeline_id` e passa a tipar `stages`.

- [ ] Escrever os tipos e o cliente, com os nomes de campo iguais aos JSON de `crm_stages.go`.
- [ ] `npx vue-tsc --noEmit` passa. Sem commit isolado: entra junto com a Tarefa 4.

### Tarefa 4: tela e quadro só leitura (checkpoint visual D3)

**Arquivos:**
- Criar: `frontend/src/views/crm/DealsView.vue` (barra, seletor de pipeline, indicadores, filtros).
- Criar: `frontend/src/components/crm/CrmPipelineBoard.vue` (colunas e cartões).
- Modificar: `frontend/src/router/index.ts` (rota `crm/deals`, `meta.permission: 'sales_opportunities'`, também na lista de rotas por permissão).
- Modificar: `frontend/src/components/layout/navigation.ts` (item CRM › Negócios).
- Modificar: os dois arquivos de i18n, chaves `crm.deals.*`.
- Teste: `frontend/src/components/crm/CrmPipelineBoard.spec.ts`.

**Interfaces:**
- Consome a Tarefa 3.
- Props do quadro: `pipeline: CRMPipeline`, `filters`, `stageTotals: Record<stageId, {count, value}>`.
- Eventos do quadro: `open(o)`, `changed()`.

- [ ] Specs:
  - renderiza uma coluna por etapa, na ordem de `position`;
  - o cabeçalho mostra nome, contador e soma vindos de `stageTotals`, formatados em R$;
  - carrega a lista por `stage_id`;
  - `?pipeline=` desconhecido cai no primeiro pipeline;
  - `?opportunity=<id>` abre o diálogo e limpa a URL.
- [ ] Implementar:
  - Faixa de indicadores com abertos, `valor_prospecto` e `conversion_rate` do resumo.
  - Colunas de largura fixa com scroll horizontal; cabeçalho em seta na cor da etapa; zonas Ganho e Perdido no fim.
  - Paginação por coluna igual à do `SalesOpportunityBoard`.
- [ ] Rodar `npx vitest run src/components/crm` e `npx vue-tsc --noEmit`: os dois passam.
- [ ] Commit `feat(crm): tela Negocios (somente leitura)`.
- [ ] **Parar:** prévia no `whatomate_crm` e aprovação do layout pelo usuário.

### Tarefa 5: mover negócios, Ganho e Perdido, regra de direcionamento

**Arquivos:**
- Modificar: `CrmPipelineBoard.vue` e o spec dele.
- Modificar: `frontend/src/components/sales/SalesOpportunityDialog.vue:202`. O `canResolve` passa a usar o `requires_direcionamento` da etapa atual, no lugar de `stage === 'direcionada'`. Item pendente do plano da Etapa 3.

- [ ] Specs:
  - arrastar o cartão chama `changeStage(id, {stage_id})` e o move na hora;
  - erro 400 reverte o cartão, mostra toast e recarrega;
  - soltar em Ganho abre o diálogo de conversão, e em Perdido o de perda, sem mudar de etapa antes;
  - a etapa de destino com `requires_direcionamento` e o negócio sem direcionamento abre o diálogo de direcionamento, igual ao quadro atual;
  - sem `sales_opportunities:write`, os cartões não arrastam.
- [ ] Implementar com o mesmo padrão `pending`/rollback do `SalesOpportunityBoard.vue`. Depois de mover, os totais das duas colunas são ajustados localmente e o resumo é recarregado em segundo plano.
- [ ] O vitest de `src/components/crm` e `src/components/sales` passa e o `vue-tsc` passa. Commit `feat(crm): mover negocios entre etapas`.

### Tarefa 6: gerenciar etapas no quadro

**Arquivos:**
- Criar: `frontend/src/components/crm/CrmStagePopover.vue` (cor, exige direcionamento, SLA em dias, excluir).
- Criar: `frontend/src/components/crm/DeleteCrmStageDialog.vue` (destino obrigatório quando a etapa tem negócios ou `legacy_key`).
- Modificar: `CrmPipelineBoard.vue`.

- [ ] Specs:
  - "+" entre colunas cria a etapa naquela `position`, com o nome em edição inline e a cor sugerida;
  - clicar no nome renomeia com `updateStage`; Esc cancela;
  - arrastar o cabeçalho chama `reorderStages` com a lista completa e reverte se der erro;
  - o popover mostra o aviso "SLA desativado nas configurações da organização" quando o interruptor da organização está desligado, e o mesmo vale para direcionamento;
  - excluir com negócios exige o destino; o 409 mostra a mensagem da API e o diálogo continua aberto;
  - sem `crm.stages:write`, nenhum "+", nada inline e nenhum lápis;
  - sem `crm.stages:delete`, o popover não mostra "excluir".
- [ ] Implementar. Os interruptores da organização vêm de `GET /api/sales-features`, que já existe e o diálogo atual já usa.
- [ ] Vitest e `vue-tsc` passam. Commit `feat(crm): criar, editar, reordenar e excluir etapas no quadro`.

### Tarefa 7: negócio rápido na coluna

**Arquivos:**
- Modificar: `CrmPipelineBoard.vue`.
- Reusar: `frontend/src/components/sales/PickContactForOpportunityDialog.vue` para escolher o contato.

- [ ] Specs:
  - "+ Negócio rápido" no topo da coluna pede contato e interesse e chama `create({contact_id, interest, stage_id})`;
  - o negócio novo aparece no topo daquela coluna;
  - se a resposta trouxer um negócio que já existia (o `id` já está no quadro ou o evento é `retriggered`), a tela mostra o aviso do ponto de revisão 2 e abre o cartão;
  - sem `sales_opportunities:write`, o botão não aparece.
- [ ] Implementar. Vitest e `vue-tsc` passam. Commit `feat(crm): negocio rapido por coluna`.

### Tarefa 8: fechamento

- [ ] i18n completo em en e pt-BR, sem chave faltando: conferir com o spec do i18n, se existir, ou com grep.
- [ ] Suíte completa: `go vet ./...`; `go test -p 1 -timeout 60m ./...`, que deve mostrar só as falhas conhecidas (2 de symlink, `TestUpdateContactChatbotMessage`, colisão de telefone no fixture); `npx vitest run`; `npx vue-tsc --noEmit`.
- [ ] Prévia no `whatomate_crm` com roteiro:
  - admin;
  - gerente comercial;
  - vendedor sem `crm.stages`;
  - consulta comercial;
  - a Central de Vendas continua funcionando sobre os mesmos dados.
- [ ] Atualizar o plano geral (seção Etapa 5: o que foi feito e as decisões D1–D4). PR para `development` só com autorização.
