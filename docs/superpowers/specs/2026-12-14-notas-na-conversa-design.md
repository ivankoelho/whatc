# Notas dentro da conversa

## Por quê

Hoje a nota interna mora num painel lateral: para ler ou escrever, o atendente sai da conversa. Ele quer
ver as notas no meio das mensagens, destacadas, e também ler todas as notas do contato rapidamente, sem
rolar a conversa procurando a data em que foram escritas.

## Objetivos

- A nota aparece na conversa, na posição do horário em que foi escrita, com destaque de nota interna
  (balão âmbar, rótulo "Nota interna · Autor", horário).
- A nota é escrita na própria caixa de digitação, num modo "Nota" que nunca envia nada ao cliente.
- O botão de notas do cabeçalho abre uma lista com o texto completo de cada nota (leitura sem sair do
  lugar) e, em cada uma, "Ver na conversa", que leva até a nota e a destaca.

## Fora do escopo

- Mudança no backend: notas já têm autor, horário, paginação e evento em tempo real.
- Menções, anexos ou formatação em notas.
- A página Notas (`NotesView`), que continua usando `ConversationNotes` como está.

## Anti-objetivos

- Uma nota nunca pode sair para o cliente, nem por engano: o modo Nota precisa ser visualmente
  inconfundível e não usar o caminho de envio de mensagens.
- Notas não contam como mensagem: não mexem em não lidas, prévia da lista, janela de 24h, contador "Novo".

## Abordagens consideradas

1. **Lista no topo da conversa (escolhida pelo usuário).** O botão de notas vira um popover com a lista
   completa; ler ali, clicar para pular. Não ocupa espaço permanente.
2. Faixa fixa com a última nota no topo: sempre visível, mas come altura da conversa o tempo todo.
3. Manter o painel lateral como índice: continua tirando o atendente da conversa, que é o que ele quer evitar.

## Desenho

**Linha do tempo.** A conversa passa a renderizar uma lista combinada de mensagens e notas, ordenada por
`created_at`. Uma nota entra só se cair dentro do período das mensagens já carregadas (ou se não há mais
mensagens antigas), para não aparecer fora de ordem antes de a época dela ser carregada. Separadores de
data continuam valendo para ambos. A nota fica alinhada à direita (lado do atendente), com fundo âmbar,
largura máxima igual à do balão, e `id="note-<id>"`.

**Editar e excluir.** Ações flutuantes na nota, como na barrinha de ações das mensagens, só para o autor
(mesma regra de hoje: `created_by_id === usuário`). Editar abre a edição no próprio balão; excluir pede
confirmação, como hoje.

**Escrever.** Uma alternância "Mensagem | Nota" acima da caixa de digitação. Em Nota: fundo âmbar na
caixa, placeholder "Nota interna, o cliente não vê", botões de mídia, modelos e respostas prontas
escondidos, e o enviar chama `notesStore.createNote`. Funciona com a janela de 24h fechada. Depois de
salvar, a caixa volta ao modo Mensagem (evita a próxima mensagem virar nota sem querer).

**Lista de notas.** O botão `#notes-button` do cabeçalho abre um popover com contador ("Notas (3)"), as
notas da mais nova para a mais antiga, texto completo, autor e data/hora absolutas, "carregar mais" quando
`hasMore`, e "Ver na conversa" em cada uma. Pular: carrega mensagens antigas (`fetchOlderMessages`) até a
mais antiga carregada ser anterior à nota ou acabarem as mensagens, depois rola até `note-<id>` e aplica o
destaque que `scrollToMessage` já usa.

**Painel lateral.** Sai da tela de conversa: some o `ConversationNotes` do ChatView e o modo uma-tela-por-vez
para Notas (`isNotesPanelOpen`, a prop `fullWidth` de `ConversationNotes`, o `NOTES_WIDTH` no cálculo
da largura). O e2e `chat-responsive` perde as combinações com o painel de Notas.

**Tempo real.** As notas criadas por outro atendente já chegam pelo evento `conversation_note_created`
no `notesStore`; como a linha do tempo lê do store, aparecem sozinhas.

## Testes

- e2e: escrever nota pelo modo Nota → aparece âmbar na conversa e não vira mensagem; a lista mostra o
  texto completo; "Ver na conversa" numa nota anterior às mensagens carregadas carrega e destaca.
- Atualizar `chat-responsive.spec.ts` para o fim do painel de Notas.

## Decisões deixadas ao implementador

- Texto exato dos rótulos (em pt-BR e en).
- Ícones e tons do âmbar, dentro do padrão dos balões existentes, em tema escuro e claro.

## Entrega

Branch `feature/notas-na-conversa`, a partir de `fix/chat-responsive` (PR #219), PR para `development`
depois que o #219 for mesclado.
