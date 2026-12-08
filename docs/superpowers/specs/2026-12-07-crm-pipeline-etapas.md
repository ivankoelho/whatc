# CRM — pipeline de negócios com etapas editáveis no quadro

Data: 2026-12-07 · Status: **rev 2 — aprovado conceitualmente em 2026-12-07; ajustes A/B/C incorporados** · Base: `origin/development` 2e680fdf

## 1. Contexto e decisão

O whatc tem dois pipelines com papéis diferentes:

| | Protocolos | CRM |
|---|---|---|
| Cartão nasce de | atendimento no WhatsApp ou demanda entre departamentos | lead (WhatsApp, Instagram, site, telefone) |
| Objetivo | tratar e resolver dentro do SLA | converter em venda |
| Fim | resolvido / encerrado | **ganho** ou **perdido** (com motivo) |

Decisão (2026-12-07): o CRM **não cria uma tabela de negócios nova**. A entidade de negócio é a
`sales_opportunities` que já existe (contato, valor, unidade, motivos de perda, NF/pedido #188,
vínculo X-Process). O que muda é que as etapas deixam de ser um enum fixo
(`potencial`, `abrir_orcamento`, `direcionada`) e passam a ser linhas editáveis de um pipeline.

### 1.1 Requisito de compatibilidade (obrigatório)
Todo negócio existente continua funcionando sem intervenção: gatilho do chatbot, vínculo X-Process,
NF e pedido, SLA, motivos de perda, conversão, painel de contato no chat, widgets e a tela Central de
Vendas. Nenhuma rota ou campo de resposta existente é removido nesta entrega; os novos são aditivos.

## 2. Escopo

**Nesta entrega**
- Tabelas `crm_pipelines` e `crm_stages`; um pipeline "Vendas" por organização.
- `sales_opportunities.stage_id` substitui o enum `stage` como fonte da verdade.
- Tela **Negócios** (kanban estilo Bitrix) com edição de etapas direto no quadro.
- Comportamentos ligados hoje a "Direcionada" viram propriedades da etapa (§4.3).

**Fora (próximas entregas, o modelo já comporta)**
- Vários pipelines por organização + seletor "Pipeline ▾" + permissão por pipeline.
- Túneis (negócio ganho → protocolo; protocolo → negócio; pipeline → pipeline).
- Origem do lead como campo de primeira classe (Instagram, site, telefone).
- Visões Lista / Atividades / Calendário.

## 3. Modelo de dados

```text
crm_pipelines
  id uuid pk, organization_id uuid not null, name varchar(100) not null,
  is_default bool not null default false, created_at, updated_at, deleted_at
  unique (organization_id) where is_default and deleted_at is null

crm_stages
  id uuid pk, organization_id uuid not null, pipeline_id uuid not null fk,
  name varchar(100) not null, color varchar(9) not null,   -- "#RRGGBB"
  position int not null,
  requires_direcionamento bool not null default false,     -- §4.3
  sla_days int null,                                       -- §4.3; null = sem SLA
  legacy_key varchar(32) null,                             -- 'potencial' | 'abrir_orcamento' | 'direcionada'
  created_at, updated_at, deleted_at
  unique (pipeline_id, lower(name)) where deleted_at is null   -- sem diferenciar maiúsculas; nome exibido como digitado
  unique (organization_id, id)                                -- alvo da FK composta abaixo

sales_opportunities
  + stage_id uuid null; FK composta (organization_id, stage_id) -> crm_stages (organization_id, id)   -- not null após o backfill
  stage (enum) permanece durante a transição, preenchido a partir de legacy_key; removido numa entrega posterior
```

Ganho e perdido **não** são etapas: continuam sendo `status` (`convertida`, `perdida`, `cancelada`).
No quadro aparecem como zonas de soltura fixas no rodapé ("Ganho" / "Perdido"), que abrem os fluxos
de conversão e perda que já existem (motivo obrigatório, NF/pedido). Assim a máquina de estados de
status (spec de vendas §5.1) não muda.

### 3.1 Migração (idempotente)
1. Para cada organização sem pipeline padrão: cria "Vendas" com as 3 etapas atuais, mesmas cores do
   `SalesOpportunityBoard` (Potencial, Abrir orçamento `#f59e0b`, Direcionada `#6366f1`), com
   `legacy_key` preenchido. "Direcionada" recebe `requires_direcionamento = <flag atual da org>` e
   `sla_days = 7` se o SLA de oportunidade estiver ligado.
2. `UPDATE sales_opportunities SET stage_id = s.id FROM crm_stages s WHERE s.legacy_key = stage AND s.organization_id = ...`.
3. Verificação: zero oportunidades com `stage_id IS NULL`; senão a migração aborta.
4. Organizações novas recebem o mesmo pipeline semeado na criação.

## 4. Backend

### 4.0 Permissões (ajuste A)
Gerir etapas e mexer em negócios são permissões **independentes**:

| Recurso | Ações | Cobre |
|---|---|---|
| `sales_opportunities` (existente) | read / create / update / delete | ver, criar, editar e **mover** negócios |
| `crm.stages` (novo) | read / write / delete | criar, renomear, recolorir, reordenar, configurar e excluir etapas |
| `crm.pipelines` (novo, reservado) | write | criar/renomear pipelines — só no catálogo; sem endpoint nesta entrega |

Perfis semeados (editáveis pelo admin depois):
- **Administrador**: tudo, incluindo `crm.pipelines`.
- **Gerente comercial**: `crm.stages` read/write/delete + `sales_opportunities` completo.
- **Vendedor**: `sales_opportunities` read/create/update (escopo de dados igual ao de hoje); sem `crm.stages`.
- **Consulta**: `sales_opportunities` read + `crm.stages` read.

Ações: as mesmas de `occurrences.stages` (read/write/delete), por consistência; o catálogo também tem `manage`, usado só pelo chat interno. Permissões comerciais ficam separadas das de Protocolos: nenhuma permissão de `occurrences*` é reaproveitada.

`crm.stages`/`crm.pipelines` entram no grupo "sales" do `permission_catalog.go` e no backfill de
permissões (mesmo padrão do `permissions-backfill`), para que perfis existentes não percam acesso.
Ler etapas (GET) basta `sales_opportunities` read — quem vê o quadro precisa das colunas.

Dependência: a permissão de CRM de `feature/crm-permissao` (9eedda30) só existe no `development`
local, não no `origin/development`. Ela precisa entrar antes, ou esta branch é rebaseada sobre ela.

### 4.1 Endpoints novos (criar/alterar/reordenar exige `crm.stages` write; excluir exige `crm.stages` delete)
| Método | Rota | Função |
|---|---|---|
| GET | `/api/crm/pipelines` | pipelines + etapas ordenadas |
| POST | `/api/crm/pipelines/{id}/stages` | cria etapa (`name`, `color`, `position`) — insere e desloca as seguintes |
| PUT | `/api/crm/stages/{id}` | renomeia / recolore / altera §4.3 |
| PUT | `/api/crm/pipelines/{id}/stages/order` | recebe a lista completa de ids na nova ordem |
| DELETE | `/api/crm/stages/{id}` | soft delete; regras em §4.4 |

Todas filtram por `organization_id`; uma etapa de outra org responde 404.

A resposta do GET já é uma **lista** de pipelines (ajuste C), mesmo com um só.

### 4.4 Exclusão e auditoria de etapas (ajuste B)
- Etapa com **qualquer** negócio (aberto ou fechado) exige `move_to_stage_id` do mesmo pipeline;
  sem ele → 409 com a contagem. A transferência e o soft delete acontecem na mesma transação.
- Recusa (409) excluir a última etapa do pipeline.
- Transferências por exclusão geram `stage_changed` com `source = stage_deleted` em cada negócio aberto
  movido, mas **não** alteram `stage_changed_at` (o relógio de SLA não reinicia por ação administrativa).
- Criar, alterar (com antes/depois), reordenar (lista antes/depois) e excluir (com destino e contagem)
  gravam em `audit_logs` via `audit.LogAuditTx`, na mesma transação da alteração.
- Etapa excluída é soft delete: continua resolvível por id para histórico e relatórios.

### 4.5 Histórico de movimentações
`sales_opportunity_events` ganha `from_stage_id`, `to_stage_id` (uuid null) e `from_stage_name`,
`to_stage_name` (snapshot do nome no momento do evento). Eventos antigos ficam como estão (`from_stage`/
`to_stage` texto); a leitura mostra o snapshot quando existe e o rótulo legado quando não. Renomear ou
excluir uma etapa nunca reescreve eventos passados.

### 4.2 Endpoints existentes
- `ChangeSalesOpportunityStage` aceita `stage_id` (e ainda `stage` legado, traduzido via `legacy_key`).
  Valida que a etapa é do mesmo pipeline e da mesma org. Mantém: no-op se for a mesma etapa,
  `stage_changed_at`, evento `stage_changed`, só oportunidades `aberta`.
- Listagem aceita `stage_id`; o filtro `stage` legado continua funcionando.
- Criação (manual e gatilho do chatbot) usa a **primeira etapa** do pipeline padrão.

### 4.3 Regras que hoje dependem de "Direcionada"
| Regra atual | Vira |
|---|---|
| exige direcionamento antes de entrar | `stage.requires_direcionamento` |
| SLA vencido após 7 dias (`sla_processor.go:777`) | `stage.sla_days` (qualquer etapa) |
| concluir só a partir de Direcionada (`SalesOpportunityDialog.vue:202`) | permitido a partir da última etapa do pipeline, ou de qualquer uma se nenhuma etapa exigir direcionamento |
| widgets "abertas" / "SLA vencido" (`widgets.go`) | contam por status e por `sla_days`, sem nomear etapas |

## 5. Frontend — tela Negócios

Menu **CRM › Negócios**, rota `/crm/deals` (Central de Vendas continua em `/sales/operation`, sobre os mesmos dados, até ser
aposentada). Componente novo `CrmPipelineBoard.vue`, substitui `SalesOpportunityBoard.vue`.

- **Barra superior preparada para vários pipelines (ajuste C)**: `Pipeline: [Vendas ▾]` já é um
  seletor que lista `GET /api/crm/pipelines`; com um só item, abre mostrando-o (sem opção de criar). O
  id do pipeline vai na URL (`/crm/deals?pipeline=<id>`) e o estado do board é indexado por pipeline,
  para que o segundo pipeline não exija reescrever o componente. Ao lado: busca e filtros.
- **Faixa de indicadores** acima do quadro: negócios abertos, valor em negociação e conversão
  (convertidas / fechadas no período), calculados pelo backend para o pipeline selecionado.
- **Cabeçalho de coluna**: seta colorida (cor da etapa), nome, contador e soma de valor em R$.
- **"+ Negócio rápido"** no topo de cada coluna: título + contato, cria direto naquela etapa.
- **"+" entre colunas** (aparece no hover da borda): cria etapa naquela posição, com nome em edição
  inline e cor sugerida.
- **Editar etapa**: clicar no nome renomeia inline; ícone de lápis abre popover com cor,
  "exige direcionamento", "SLA em dias" e excluir. Sem permissão de gestão, nada disso aparece.
- **Reordenar etapas**: arrastar o cabeçalho.
- **Arrastar cartões** entre colunas; soltar em "Ganho"/"Perdido" abre os diálogos existentes.
  Atualização otimista, com rollback e toast em erro (mesmo padrão do board atual).
- **Excluir etapa com negócios**: diálogo pede a etapa de destino.
- Scroll horizontal; colunas de largura fixa. Usar os tokens do redesign (#112) e o padrão Kommo.

`frontend/src/services/api.ts`: `SalesOpportunityStage` passa a ser `{ id, name, color, position, ... }`;
rótulos `sales.stage*` ficam só como fallback.

## 6. Testes
- Migração: org com oportunidades nas 3 etapas → todas com `stage_id` correto; rodar 2x não duplica.
- Isolamento: criar/editar/apagar/mover para etapa de outra org → 404.
- Apagar etapa com negócios sem `move_to_stage_id` → 409 com a contagem (§4.4); com → negócios movidos.
- Reordenar com lista incompleta ou ids estranhos → 400.
- `requires_direcionamento` e `sla_days` numa etapa criada pelo usuário se comportam como Direcionada hoje.
- Vendedor sem `crm.stages` move negócio (200) mas não cria/edita/exclui etapa (403); Consulta só lê.
- Excluir etapa com negócio fechado sem destino → 409; última etapa → 409.
- Auditoria: cada operação de etapa gera exatamente uma linha em `audit_logs`, com antes/depois.
- Renomear etapa não altera `to_stage_name` de eventos já gravados.
- Regressão de compatibilidade (§1.1): chatbot cria na primeira etapa; X-Process converte; NF/pedido,
  perda com motivo e SLA funcionam com etapas criadas pelo usuário; filtro `stage` legado responde igual.
- Testes existentes de vendas (`sales_next_task_test`, `chatbot_sales_trigger_test`) seguem verdes.
- Front: spec do board (criar etapa inline, renomear, mover cartão com rollback).

## 7. Visão futura (fora desta entrega, registrada para orientar o modelo)
Conversão por etapa, desempenho por vendedor e unidade, tempo médio em cada etapa (base: eventos de
§4.5), painel de motivos de perda, histórico completo de interações, tarefas e próximos contatos,
integração mais profunda com WhatsApp e chatbot, vários pipelines e túneis com Protocolos.

## 8. Decisões (2026-12-07, aprovadas)
1. Menu **CRM** › tela **Negócios**.
2. Permissão `crm.stages`, independente da de negócios (§4.0).
3. Central de Vendas sai do menu só após homologação com dados reais.
