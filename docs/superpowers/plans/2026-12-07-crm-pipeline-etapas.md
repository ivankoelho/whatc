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

Implementação (feita): `models/crm_pipeline.go`, `database/crm_pipeline.go` (`EnsureCRMPipelines`
no boot, `SeedCRMPipelineForOrg` na criação de org). Desvio do spec §3.1: "Direcionada" recebe sempre
`requires_direcionamento = true` e `sla_days = 7`; os interruptores da org continuam decidindo se as
regras rodam (copiar o valor do interruptor criaria um retrato que envelhece). Como os handlers ainda
gravam só o enum, dois triggers mantêm `stage_id` e o snapshot dos eventos em dia; ficam inertes
quando a etapa 3 gravar `stage_id` direto, e saem junto com o enum.

Rollback da etapa 1 (dados de negócio intactos; só remove o que a etapa criou):

```sql
BEGIN;
DROP TRIGGER IF EXISTS trg_crm_sync_opportunity_stage ON sales_opportunities;
DROP TRIGGER IF EXISTS trg_crm_sync_event_stage ON sales_opportunity_events;
DROP FUNCTION IF EXISTS crm_sync_opportunity_stage();
DROP FUNCTION IF EXISTS crm_sync_event_stage();
DROP FUNCTION IF EXISTS crm_legacy_stage_id(uuid, text);
ALTER TABLE sales_opportunities DROP CONSTRAINT IF EXISTS fk_sales_opp_crm_stage_org;
ALTER TABLE sales_opportunities DROP CONSTRAINT IF EXISTS fk_sales_opp_crm_stage;
ALTER TABLE sales_opportunities DROP COLUMN IF EXISTS stage_id;
ALTER TABLE sales_opportunity_events
  DROP COLUMN IF EXISTS from_stage_id, DROP COLUMN IF EXISTS to_stage_id,
  DROP COLUMN IF EXISTS from_stage_name, DROP COLUMN IF EXISTS to_stage_name;
DROP TABLE IF EXISTS crm_stages;
DROP TABLE IF EXISTS crm_pipelines;
COMMIT;
```
Rodar o rollback só junto com o binário anterior: o binário desta etapa recria tudo no próximo boot.

Revisão da etapa 1 (2026-12-07): removida a FK `fk_crm_stages_pipeline`, que duplicava a
`fk_crm_pipelines_stages` do GORM (o boot a apaga onde já existia). `testutil.CreateTestOrganization`
semeia o pipeline, então todo teste de handler roda com os triggers ativos;
`internal/handlers/crm_stage_sync_test.go` e o teste do gatilho do chatbot verificam `stage_id` pelos
handlers reais.

Revisão 2 da etapa 1 (2026-12-08, aprovada): R1 FK composta `fk_sales_opp_crm_stage_org`
(organization_id, stage_id) -> crm_stages (organization_id, id), com verificação prévia que aborta a
migração se algum dado já cruzar organizações; R3 pipeline semeado "Vendas"; R4 nome de etapa único
por pipeline sem diferenciar maiúsculas (`lower(name)`); R2 ações read/write/delete no spec; grupo de
permissões das ocorrências rotulado "Protocolos" (só o rótulo; chave `crm` e permissões intactas).

## Etapa 2 — Permissões
- `crm.stages` (read/write/delete) e `crm.pipelines` (write, reservado) no `permission_catalog.go`, grupo "sales".
- Backfill: perfis com acesso a gestão de vendas ganham `crm.stages` read/write/delete; os demais, read.
- Perfis semeados Gerente comercial / Vendedor / Consulta conforme §4.0.
- Testes: matriz dos 4 perfis × (ler etapas, gerir etapas, mover negócio).

Implementação (2026-12-08, branch `feature/crm-etapa2-permissoes` sobre `feature/crm-pipeline`):
- Recursos `crm.stages` (read/write/delete) e `crm.pipelines` (write, reservado), grupo "sales".
- Papéis de sistema: admin tudo; manager `crm.stages` r/w/d; agent `crm.stages:read`.
- Presets: Vendas (vendedor) e os dois supervisores ganham `crm.stages:read`; novos presets
  **Gerente comercial** (`gerente_comercial`: negócios completos + `crm.stages` r/w/d, sem Protocolos) e
  **Consulta comercial** (`consulta_comercial`: `sales_opportunities` read + view_all, `crm.stages:read`).
  SAC, Logística e Jurídico não recebem `crm.*`; a base de agente dos presets remove `crm.*`.
- Backfill `BackfillCRMStagePermissions` (boot, aditivo, uma vez por organização):
  read ← `sales_opportunities:read`; write/delete ← `sales_opportunities:read` E `settings.general:write`
  (gestor e admin; supervisores não); `crm.pipelines:write` ← só o admin de sistema. A guarda "organização
  já migrada" olha **só as funções de sistema** (admin, manager, agent): o boot recria antes do backfill os
  presets que faltam, já com `crm.*`, e contá-los pularia a organização inteira (revisão R5, 2026-12-08).
- Ler etapas pela API (etapa 4) exigirá `sales_opportunities:read`; `crm.stages:read` governa a tela de
  configuração, como em `occurrences.stages`.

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
- **Obrigatório no mesmo PR (revisão da etapa 1):** a gravação dupla e a troca das regras de SLA e
  direcionamento para as propriedades da etapa entram juntas. Separadas, uma etapa personalizada
  depois de "Direcionada" receberia o enum `direcionada` e o processador de SLA antigo aplicaria a ela
  a regra de 7 dias.
- **Regra de vigência:** SLA vale quando o interruptor da org (`SLA.SalesOpportunityEnabled`) está
  ligado **e** a etapa tem `sla_days`; direcionamento é exigido quando
  `sales_direcionamento_enabled` está ligado **e** a etapa tem `requires_direcionamento`. O interruptor
  diz se a regra existe; a etapa diz onde e com quantos dias. Textos dos widgets ficam genéricos.

Implementação (2026-12-08, branch `feature/crm-etapa3-escrita-dual` sobre `feature/crm-etapa2-permissoes`):
- `ChangeSalesOpportunityStage` aceita `stage_id` (vence) ou `stage` (via `legacy_key` do pipeline da
  oportunidade); grava `stage_id` + enum (`legacyStageFor`: chave própria, senão a legada mais próxima à
  esquerda, senão `potencial`); etapa de outra org/pipeline → 400; mesma etapa → no-op.
- Direcionamento exigido por `requires_direcionamento` da etapa de destino, ainda sujeito ao interruptor da org.
- Toda mudança zera `sla_breached` (relógio por etapa).
- Criação (manual e chatbot) na primeira etapa do pipeline padrão.
- Listagem: filtro `stage_id` (uuid inválido → 400); resposta ganha `stage_id`; eventos expõem
  `from/to_stage_id` e `from/to_stage_name` (aditivo).
- SLA: `processSalesOpportunitySLA` lê `sla_days` da etapa atual (join em `crm_stages`), sob o interruptor da
  org; etapa sem `sla_days` nunca vence. Widgets já contavam por status/`sla_breached`, sem nomear etapas.
- Fica para a etapa 5 (frontend): "concluir só a partir de Direcionada" em `SalesOpportunityDialog.vue`.
- Validação da revisão: mudança de etapa em transação com `SELECT ... FOR UPDATE` (estado relido, mudança e
  evento juntos); testes de evento único com snapshots coerentes, concorrência (10 rodadas), SLA nas transições
  e com o interruptor da org desligado, chatbot com etapa inicial personalizada e caminhos legados
  (filtro `stage`, movimento por enum, converter, perder).
- **Ressalvas registradas:** `go test -race` não executado (ambiente sem CGO). O teste concorrente passou 5 vezes
  com a trava e falhou sem ela ("event 1 leaves where the previous arrived"); é evidência, não substitui o
  detector de corrida.

## Etapa 4 — API de etapas
- `internal/handlers/crm_stages.go`: GET pipelines, POST/PUT/DELETE etapa, PUT ordem (§4.1, §4.4).
- Auditoria com `audit.LogAuditTx` na mesma transação.
- **Exclusão de etapa com `legacy_key` (revisão da etapa 1):** a chave passa para a etapa de destino na
  mesma transação, para que todo valor do enum continue tendo etapa. Sem isso, o trigger deixaria
  `stage_id` desatualizado quando algum código gravasse só o enum.
- **Concorrência na exclusão:** `SELECT ... FOR UPDATE` na etapa excluída e na de destino antes de
  transferir os negócios e marcar `deleted_at`, tudo na mesma transação; um negócio que entre na etapa
  durante a exclusão espera a trava e é transferido ou recusado, nunca fica numa etapa excluída.
- Testes: isolamento por org, 403 por perfil, 409 na exclusão sem destino e da última etapa,
  ordem inválida → 400, transferência não reinicia `stage_changed_at`, uma linha de auditoria por ação.

### Etapa 4 — nota de implementação (2026-12-08)
- Rotas: `GET /api/crm/pipelines` (`sales_opportunities` read), `POST /api/crm/pipelines/{id}/stages`,
  `PUT /api/crm/pipelines/{id}/stages/order`, `PUT /api/crm/stages/{id}` (`crm.stages` write),
  `DELETE /api/crm/stages/{id}?move_to_stage_id=` (`crm.stages` delete). Etapa ou pipeline de outra org → 404.
- Criar: nome sem espaços nas pontas, até 100 caracteres, único no pipeline sem diferenciar maiúsculas (409);
  cor `#RRGGBB`; `sla_days` nulo ou 1–365; `position` ausente = última. Posições ficam sempre 0..n-1.
- Alterar: substitui nome, cor, `requires_direcionamento` e `sla_days` (nulo limpa o SLA); posição só pela
  rota de ordem. Alteração sem diferença responde 200 e não gera auditoria. Eventos antigos mantêm o nome.
- Ordem: precisa ser uma permutação exata das etapas vivas (faltando, estranha, repetida ou a mais → 400).
- Excluir: com qualquer negócio e sem destino → 409 com `deals`; última etapa → 409; destino igual, excluído
  ou de outro pipeline/org → 400. Negócios fechados são movidos sem evento; abertos ganham `stage_changed`
  com `source = stage_deleted`; `stage_changed_at` e `sla_breached` não mudam.
- **Decisão aprovada (2026-12-08) — `legacy_key`:** uma etapa só guarda uma chave (índice único por pipeline). Excluir
  etapa com chave exige destino mesmo vazia (409), e um destino que já tem outra chave é recusado (409).
  Assim todo valor do enum continua com uma etapa viva para o trigger.
- **409 na exclusão sem destino (aprovado 2026-12-08):** a §6 da spec dizia 400; foi alinhada à §4.4 e a este
  plano (409 com a contagem).
- Gate técnico aprovado em 2026-12-08: 28 pacotes ok; `internal/database` 210 ok (`-timeout 30m`);
  `internal/handlers` 3.817 ok, 3 falhas preexistentes (2 symlink no Windows, `TestUpdateContactChatbotMessage`),
  7 pulados (`-timeout 60m`, só o teste de fencing excluído; 2.491 de 2.492 testes de topo executados).
  Fencing isolado: aprovado em 19,17 s; segue "preexistente provável, investigação pendente" (falhou na base
  2e680fdf, 3 de 5 isolado, travou 9m12s sob carga). O limite padrão de 10 min do `go test` não basta para
  `internal/database` e `internal/handlers` nesta máquina.
- Travas: pipeline → etapas → negócios. Mover e criar negócio travam a etapa alvo com `FOR SHARE` antes do
  negócio (`lockLiveStage`); a criação refaz a escolha da primeira etapa se ela for excluída no meio.
  Mutação: sem a trava, o teste concorrente falhou em 12 de 15 rodadas.
- Auditoria: `crm_stage` (criar/alterar/excluir, com destino e quantidade) e `crm_pipeline` (ordem antes/depois).

## Etapa 5 — Tela Negócios
- `api.ts`: tipos `CRMPipeline`, `CRMStage`; cliente dos endpoints.
- `CrmPipelineBoard.vue` + `views/crm/DealsView.vue`, rota `/crm/deals`, menu CRM › Negócios.
- Barra com seletor de pipeline (via URL), faixa de indicadores, colunas em seta, "+ Negócio rápido",
  "+" entre colunas, edição inline, popover de etapa, reordenar, arrastar cartões, zonas Ganho/Perdido
  que abrem os diálogos atuais. Controles de etapa ocultos sem `crm.stages` write (excluir: delete).
- **Aviso de configuração (revisão da etapa 1):** quando o interruptor de SLA (ou de direcionamento)
  da organização estiver desligado, o popover da etapa mostra o campo com o aviso "SLA desativado nas
  configurações da organização", em vez de sugerir que a regra está ativa.
- Endpoint de indicadores (abertos, valor, conversão) por pipeline.
- i18n pt-BR/en. Spec do board (criar inline, renomear, mover com rollback, sem permissão).
- Central de Vendas continua no menu.

### Etapa 5 — nota de implementação (2026-12-08)
Plano detalhado: `2026-12-08-crm-etapa5-negocios.md`. Branch `feature/crm-etapa5-negocios` sobre `d3dcf3b4`, um commit por tarefa.
- **D1 (aprovada):** `POST /api/sales-opportunities` aceita `stage_id` (aditivo). A etapa é validada na org e travada
  na transação; excluída no meio → 400, sem cair na primeira etapa. Contato com negócio aberto recebe o mesmo
  negócio, sem mudar a etapa, e a resposta traz `existing: true` (aditivo; vem do caminho que a criação seguiu).
  Negócio novo não nasce em etapa que exige direcionamento (400, igual a mover para ela), salvo com o interruptor
  da org desligado; o quadro esconde "+ Negócio rápido" nessas colunas.
- **D2 (aprovada):** `GET /api/sales-opportunities/summary?pipeline_id=` acrescenta `stages: [{stage_id, count, value}]`
  (só abertos), com os mesmos filtros e escopo da lista. Sem `pipeline_id` a resposta não muda.
- **D3:** checkpoint visual depois da tela só leitura; aprovado com ajustes (seta sem sombra, contador centralizado).
- **D4:** o sino continua abrindo `/sales/operation`; `/crm/deals?opportunity=<id>` também abre o cartão.
- Tela: `DealsView.vue` + `CrmPipelineBoard.vue`, menu CRM › Central de Vendas / Negócios. Indicadores numa linha
  (abertos, em negociação, conversão no período), cabeçalho em seta com contagem e soma vindas do resumo.
- Arrastar: `PUT /stage`; erro devolve o cartão à etapa de origem e os totais não mudam (o resumo é sempre
  recarregado do servidor, não ajustado no cliente). 400 numa etapa que exige direcionamento abre o cartão.
- Ganho/Perdido: faixas só durante o arrasto. Soltar não faz requisição: Ganho pede confirmação, Perdido abre o
  diálogo de perda; cancelar não muda nada.
- Etapas: "+" depois de cada coluna, renomear clicando no nome (Esc cancela), arrastar o cabeçalho para reordenar,
  popover com cor, exige direcionamento, SLA em dias e avisos quando o interruptor da org está desligado
  (`/api/sales-features` ganhou `sla`, aditivo), diálogo de exclusão com destino e o 409 da API na tela.
- Negócio rápido: "+ Negócio rápido" em cada coluna, escolhe o contato e cria naquela etapa; contato que já tem
  negócio aberto recebe o aviso e o cartão dele abre.
- `SalesOpportunityDialog`: "Ganho/Perdido" no cartão seguem a etapa (`requires_direcionamento`); na Central vale o
  enum, como antes.
- Homologação na prévia (`whatomate_crm`), por API, com 4 perfis: admin, gerente comercial, vendedor sem
  `crm.stages` e consulta comercial. Etapas: só gerente e admin (os demais 403). Mover e negócio rápido: admin,
  gerente e vendedor. Consulta: só leitura (403 ao mover, criar e converter). Total de cada coluna = total da lista
  em todos os perfis. A Central abre com os mesmos dados.
- Revisão independente da branch: nenhum bloqueante. Corrigidos em `02a7f9d5`: `existing` sujeito a corrida (I1),
  criação direta em etapa que exige direcionamento (I2), "carregar mais" depois de mover (M1) e contagem filtrada no
  diálogo de exclusão (M4). Desvios aceitos: totais recarregados do servidor (não ajustados no cliente) e, no 400
  de direcionamento, abrir o cartão em vez de um diálogo próprio.
- Débitos registrados (não corrigidos nesta etapa): resposta fora de ordem ao trocar filtros rápido (M2); renomear e
  popover reenviam a etapa inteira e podem desfazer alteração simultânea de outro admin (M3); mensagens 400/409 do
  servidor em inglês (M5); `existing` pode abrir cartão de negócio fora do escopo do usuário, pré-existente na
  criação (M6); cartão do negócio rápido sem vendedor/enriquecimento até recarregar (M7); renomear e reordenar
  sem alternativa de teclado (M8).
  Destino aprovado em 2026-12-08: M2, M3, M5, M6 e M7 na consolidação (plano próprio, revisão 3 aprovada, ainda não versionado);
  M8 como débito formal de acessibilidade, entrega separada.
- Gates finais em `316f3222` (2026-12-08): `go vet ./...` limpo; `go test -p 1 ./...`: 29 pacotes ok, 5 sem
  testes, só `internal/handlers` falha, com as 3 falhas pré-existentes (`TestServeLoginBackground_RejectsSymlink` e
  `TestApp_ServeMedia_RejectsSymlink` — Windows sem symlink; `TestUpdateContactChatbotMessage_SetsTimestampAndResetsReminder`).
  `internal/handlers` em `-v`: 2503 passaram, 3 falharam, 7 pulados (helper do teste de kill; 5 de homologação do
  ClamAV sem `TEST_CLAMD_ADDR`; webhook com tokens vazios nos dados de teste), nenhum ligado ao CRM. Fencing: os 11
  `TestFencing_*` passaram, inclusive a corrida real no banco. vitest: 82 arquivos, 680 testes; vue-tsc limpo.
- Produção: a Etapa 5 não vai sozinha para produção enquanto a Central existir; entra junto com a consolidação.

## Etapa 6 — Homologação
- Ambiente de treino (Contabo) com cópia de dados reais anonimizada: roteiro cobrindo §1.1 e §6.
- Só após aprovação: PR que tira a Central de Vendas do menu (rota fica redirecionando para `/crm/deals`).
- Remoção do enum `stage` fica para entrega posterior, depois de um ciclo em produção.

## Fora deste plano
Vários pipelines, túneis, origem do lead, visões Lista/Atividades/Calendário, relatórios do §7 do spec.
