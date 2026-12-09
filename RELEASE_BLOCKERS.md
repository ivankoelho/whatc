# Bloqueios de promoção para main

Uma linha por bloqueio. Uma linha `[ATIVO]` impede qualquer PR para `main` (job `release-blockers`, exigido pela
proteção da `main`, inclusive para admins). Para liberar, troque `[ATIVO]` por `[REMOVIDO]` só com a autorização
registrada na própria linha.

- [REMOVIDO] crm-etapa5-sem-consolidacao: etapas personalizadas convivem com a Central de Vendas; sai só depois de
  feature/crm-consolidacao-negocios integrada em development e homologada em conjunto com a Etapa 5, em commit
  próprio e com autorização específica.
  Removido em 2026-12-09 com autorização do usuário ("Autorizo a etapa 2"): consolidação integrada em development
  (#201) e homologação T10-B encerrada com ressalvas; A1 (SLA) e A4 (dados reais) dispensados como pré-requisito da
  promoção, seguem pendentes em etapas próprias.
