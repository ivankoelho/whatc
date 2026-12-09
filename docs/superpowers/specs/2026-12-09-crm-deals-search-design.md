# Busca na tela Negócios — desenho (aprovado em 2026-12-09)

## Intenção
Localizar um cartão rápido na tela CRM › Negócios a partir do que a pessoa tem na mão: o código do negócio
(ex.: HOM-T10A-0021, ou só "0021"), o nome ou o telefone do cliente, o CPF/CNPJ, a NF ou o pedido. Inspirado no
filtro do Bitrix, mas uma caixa só: não é um construtor de filtros.

## Metas
- Uma caixa de busca na barra da tela Negócios, ao lado de Quadro/Lista e Filtros.
- Procura em: número do negócio; nome e telefone do contato; CPF/CNPJ (com ou sem máscara); número da NF; número do
  pedido; pedido do XProcess. Sem diferença de maiúsculas, em qualquer parte do texto.
- Busca enquanto digita (pausa curta); ✕ limpa. Guardada na URL (`?q=`), como os filtros.
- Vale para Quadro, Lista, indicadores e o PDF da Lista (todos já usam os mesmos filtros no servidor).
- Sem resultado: "Nenhum negócio encontrado para '…'".

## Não-metas
- Campos separados por critério, filtros salvos, operadores (o painel completo do Bitrix).
- Busca em outras telas (Painel, Ocorrências, Contatos).

## Anti-metas
- A busca nunca amplia o escopo do perfil: um vendedor só encontra o que já enxerga.
- `%` e `_` digitados são texto literal, não curingas.

## Restrições
- O Quadro mostra só abertos; a busca respeita o que cada visão mostra (ganhos/perdidos: Lista).
- Mudar a busca volta a Lista para a página 1 (como os filtros).

## Abordagens
1. **Caixa única, busca no servidor, somada aos filtros existentes** — escolhida. Funciona com a paginação do
   Quadro ("Carregar mais") e reaproveita a regra da busca de Contatos.
2. Filtrar só os cartões já carregados — descartada: não acha o que ainda não foi carregado.
3. Painel de campos no estilo Bitrix — descartada: mais do que o pedido.

## Decidido
- Servidor: parâmetro `q` em `filterSalesOpportunities` (usado pela listagem, resumo e PDF).
- Tela: `q` entra em `filterParams` de `useCrmDealFilters`; a caixa fica em `DealsView`.

## Deixado ao construtor
- Tempo exato da pausa, texto do placeholder, ícones, onde a mensagem de "nada encontrado" aparece no Quadro.
