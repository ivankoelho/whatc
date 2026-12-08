# Bloqueios de promoção para main

Uma linha por bloqueio. Uma linha `[ATIVO]` impede qualquer PR para `main` (job `release-blockers`, exigido pela
proteção da `main`, inclusive para admins). Para liberar, troque `[ATIVO]` por `[REMOVIDO]` só com a autorização
registrada na própria linha.

- [ATIVO] crm-etapa5-sem-consolidacao: etapas personalizadas convivem com a Central de Vendas; sai só depois de
  feature/crm-consolidacao-negocios integrada em development e homologada em conjunto com a Etapa 5, em commit
  próprio e com autorização específica.
