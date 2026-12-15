# Notas dentro da conversa — plano de implementação

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** a nota interna aparece no meio da conversa, é escrita na caixa de digitação e tem uma lista de leitura rápida no cabeçalho; o painel lateral de Notas sai do chat.

**Architecture:** uma função pura monta a linha do tempo (mensagens + notas por `created_at`); `ChatView` itera sobre ela e usa dois componentes novos, `NoteBubble` (exibir/editar/excluir) e `NotesListPopover` (lista + pular). O modo Nota do compositor chama `notesStore.createNote`. Sem mudança de backend.

**Tech Stack:** Vue 3 + Pinia + reka-ui (shadcn-vue), Tailwind, vitest (unidade), Playwright (e2e).

**Spec:** `docs/superpowers/specs/2026-12-14-notas-na-conversa-design.md`

## Global Constraints

- Nota nunca passa pelo envio de mensagem (`sendMessage`/`messagesService`): só `notesStore.createNote`.
- Notas não alteram não lidas, prévia da lista, contador "Novo" nem a janela de 24h.
- Editar/excluir só para o autor: `note.created_by_id === authStore.user?.id`; excluir pede `confirm(t('chat.confirmDeleteNote'))`.
- Textos novos em `pt-BR.json` e `en.json`, sob `chat.*`.
- Tema escuro e claro (`light:` variantes), como os balões existentes.
- `NotesView` (página Notas) e `ConversationNotes` com `embedded` continuam funcionando.

## Review Focus

- Nota mais antiga que a mensagem mais antiga carregada, com `hasMoreMessages = true`: não aparece no meio da conversa (só na lista) — teste unitário na Task 1.
- Contato sem mensagens, só com notas: todas as notas aparecem — teste unitário na Task 1.
- Enter no modo Nota com a janela de 24h fechada: cria a nota, não chama o envio — e2e na Task 2.
- "Ver na conversa" numa nota que ainda não está carregada na lista de notas (`hasMore` das notas): "carregar mais" busca e permite pular — coberto pelo e2e da Task 3 com 35 notas.
- Trocar de contato com o modo Nota ativo: volta a Mensagem e a lista fecha — e2e na Task 2.

---

### Task 1: Linha do tempo com notas

**Files:**
- Create: `frontend/src/lib/chat-timeline.ts`, `frontend/src/lib/chat-timeline.spec.ts`
- Create: `frontend/src/components/chat/NoteBubble.vue`
- Modify: `frontend/src/views/chat/ChatView.vue` (loop `v-for="(message, index) in contactsStore.messages"` ~2493, `shouldShowDateSeparator` ~1690)
- Modify: `frontend/src/i18n/locales/pt-BR.json`, `en.json`

**Interfaces:**
- Produces: `type TimelineItem = { kind: 'message'; message: Message } | { kind: 'note'; note: ConversationNote }` e `buildTimeline(messages: Message[], notes: ConversationNote[], hasMoreMessages: boolean): TimelineItem[]` em `chat-timeline.ts`.
- Produces: `<NoteBubble :note :contact-id />`, raiz com `:id="\`note-${note.id}\`"` e `data-testid="note-bubble"`.

- [ ] **Step 1: testes de `buildTimeline`** em `chat-timeline.spec.ts`:
  - intercala por `created_at` (msg 10:00, nota 10:05, msg 10:10 → message, note, message);
  - empate de horário: mensagem antes da nota;
  - `hasMoreMessages=true` e nota anterior à mensagem mais antiga → nota fica de fora;
  - `hasMoreMessages=false` → a mesma nota entra no começo;
  - sem mensagens → todas as notas, em ordem.
- [ ] **Step 2:** `npx vitest run src/lib/chat-timeline.spec.ts` → FAIL (módulo não existe).
- [ ] **Step 3: implementar `buildTimeline`** (merge de duas listas já ordenadas; corte pela `created_at` da primeira mensagem quando `hasMoreMessages`).
- [ ] **Step 4:** vitest → PASS.
- [ ] **Step 5: `NoteBubble.vue`**: balão alinhado à direita, `max-width` igual a `.chat-bubble`, fundo âmbar (`bg-amber-500/10`, borda tracejada `border-amber-500/30`; `light:bg-amber-50 light:border-amber-300`), rótulo com `Lock` "Nota interna · {autor}" (`chat.internalNote`), horário (`formatTime` de `@/lib/utils`), texto com `whitespace-pre-wrap` e `overflow-wrap:anywhere`. Barrinha flutuante de ações (mesmo padrão da barrinha das mensagens) com editar/excluir só para o autor; edição inline com `Textarea`, Ctrl/Cmd+Enter salva, Esc cancela, via `notesStore.updateNote/deleteNote` e os toasts que `ConversationNotes` já usa.
- [ ] **Step 6: ChatView**: `const timeline = computed(() => buildTimeline(contactsStore.messages, notesStore.notes, contactsStore.hasMoreMessages))`; o loop passa a iterar `timeline`, renderizando `NoteBubble` para `kind === 'note'` e o bloco atual para `kind === 'message'`; `shouldShowDateSeparator(index)` passa a comparar `created_at` dos itens da `timeline`. Chave do `v-for`: `item.kind + (id)`.
- [ ] **Step 7:** `npm run typecheck` sem erros; conferir na prévia (contato com notas criadas pela API).
- [ ] **Step 8: commit** `feat(chat): notas internas no meio da conversa`.

### Task 2: Modo Nota no compositor

**Files:**
- Modify: `frontend/src/views/chat/ChatView.vue` (form do compositor ~2930–2995, `sendMessage` ~998, watcher de troca de contato ~767)
- Modify: `frontend/e2e/tests/chat/conversation-notes.spec.ts` (reescrever), `frontend/e2e/pages/ChatPage.ts` (helpers de notas ~216–270)
- Modify: locales

**Interfaces:**
- Produces: `const composerMode = ref<'message' | 'note'>('message')`; alternância com `data-testid="composer-mode-message"` e `data-testid="composer-mode-note"`.
- Produces (ChatPage): `switchToNoteMode()`, `writeNote(text)`, `noteBubble(text): Locator` (`[data-testid="note-bubble"]` filtrado por texto).

- [ ] **Step 1: e2e** em `conversation-notes.spec.ts` (substitui os testes do painel):
  - "cria nota pelo modo Nota": `writeNote('nota e2e')` → `noteBubble('nota e2e')` visível; `GET /api/contacts/{id}/messages` não contém o texto; o botão `composer-mode-message` volta a `aria-pressed="true"`.
  - "não cria nota vazia".
  - "edita e exclui a própria nota" pela barrinha da nota.
  - "nota funciona com a janela de 24h fechada" (contato sem mensagem recebida nas últimas 24h).
  - "trocar de contato volta ao modo Mensagem".
- [ ] **Step 2:** rodar o spec → FAIL.
- [ ] **Step 3: implementar**: alternância "Mensagem | Nota" (`chat.composerMessage`, `chat.composerNote`) acima do form; em `note`, form com `bg-amber-500/10 border-amber-500/30`, placeholder `chat.notePlaceholder` ("Nota interna, o cliente não vê"), emoji mantido, respostas prontas/modelos/anexo escondidos, botão enviar âmbar; submit/Enter chamam `saveNoteFromComposer()` que usa `notesStore.createNote(contactId, text)`, limpa a caixa, volta `composerMode` a `'message'`, rola ao fim. O resposta-a (`replyingTo`) não se aplica a nota: limpar ao entrar no modo Nota. Ao trocar de contato, `composerMode = 'message'`.
- [ ] **Step 4:** e2e → PASS; typecheck.
- [ ] **Step 5: commit** `feat(chat): escrever nota interna na caixa da conversa`.

### Task 3: Lista de notas no cabeçalho e pular até a nota

**Files:**
- Create: `frontend/src/components/chat/NotesListPopover.vue`
- Modify: `frontend/src/views/chat/ChatView.vue` (botão `#notes-button` ~2374, `scrollToMessage` ~1105)
- Modify: `frontend/e2e/tests/chat/conversation-notes.spec.ts`, locales

**Interfaces:**
- Consumes: `NoteBubble` com `id="note-<id>"` (Task 1).
- Produces: `<NotesListPopover :contact-id @jump="(note: ConversationNote) => void">` envolvendo o `#notes-button` (o botão vira `PopoverTrigger`, mantém `id="notes-button"` e o badge `#notes-badge` com a contagem). Lista com `data-testid="notes-list"`, itens `data-testid="notes-list-item"`, botão "Ver na conversa" (`chat.showInConversation`), "Carregar mais" (`chat.loadMoreNotes`) quando `notesStore.hasMore`.
- Produces (ChatView): `async function jumpToNote(note: ConversationNote): Promise<void>`.

- [ ] **Step 1: e2e**:
  - "lista mostra o texto completo": nota de 600 caracteres via API → abrir lista → item contém o texto inteiro.
  - "pula até nota antiga": semear 60 mensagens (SQL como em `chat-responsive.spec.ts`) e uma nota com `created_at` anterior a todas (UPDATE direto no banco) → abrir lista → "Ver na conversa" → `#note-<id>` visível no viewport e com a classe `highlight-message`.
  - "carregar mais": 35 notas → lista mostra 30, "Carregar mais" mostra 35.
- [ ] **Step 2:** FAIL.
- [ ] **Step 3: implementar `NotesListPopover`**: `PopoverContent` `w-80 max-w-[calc(100vw-1rem)]`, título com contagem, notas da mais nova para a mais antiga (inverso de `notesStore.notes`), autor + data/hora absolutas (`formatDate`/`formatTime` de `@/lib/utils`), texto completo `whitespace-pre-wrap`, área com `ScrollArea orientation="vertical"` de altura máx. `60vh`; estado vazio com `chat.noNotesYet` (chave já existente, conferir).
- [ ] **Step 4: implementar `jumpToNote`**: fecha a lista; enquanto `contactsStore.hasMoreMessages` e a primeira mensagem carregada for posterior à nota, `await contactsStore.fetchOlderMessages(contactId, selectedAccount.value || undefined)`; depois `nextTick` e o mesmo efeito de `scrollToMessage` aplicado a `note-<id>` (extrair `highlightElement(el: HTMLElement)` de `scrollToMessage` e usar nos dois). Durante o carregamento, o indicador existente de "carregando mensagens antigas" basta.
- [ ] **Step 5:** e2e → PASS; typecheck.
- [ ] **Step 6: commit** `feat(chat): lista de notas no cabeçalho com atalho para a conversa`.

### Task 4: Tirar o painel lateral de Notas do chat

**Files:**
- Modify: `frontend/src/views/chat/ChatView.vue` (remover `isNotesPanelOpen`, `NOTES_WIDTH`, o termo de Notas em `roomForChat`, o `ConversationNotes` ~3001 e seu import, o `isNotesPanelOpen` da classe `hidden` da coluna e do watcher de contato)
- Modify: `frontend/src/components/chat/ConversationNotes.vue` (remover a prop `fullWidth` e o modo não-embedded se nada mais o usar; `NotesView` usa `embedded`)
- Modify: `frontend/e2e/tests/chat/chat-responsive.spec.ts` (PANELS sem Notas; o teste de celular sem o passo de Notas), `frontend/e2e/tests/chat/chat-layout.spec.ts` (sem `#notes-panel`), `frontend/e2e/tests/crm/occurrence-permissions.spec.ts` e `ChatPage.ts` (remover helpers do painel)

- [ ] **Step 1:** remover e ajustar; `grep -rn "isNotesPanelOpen\|notes-panel\|NOTES_WIDTH" frontend/src frontend/e2e` → só `NotesView`/`ConversationNotes` embedded.
- [ ] **Step 2:** typecheck, `npm run test:unit`, e2e `chat-responsive`, `chat-layout`, `conversation-notes`, `occurrence-permissions` → PASS.
- [ ] **Step 3: commit** `refactor(chat): notas saem do painel lateral da conversa`.

## Verificação final

- Prévia: contato com mensagens e notas; desktop 1366px, 820px e celular 390px; tema claro e escuro.
- PR para `development` depois do merge do #219 (a branch parte de `fix/chat-responsive`).
