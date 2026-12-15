// The conversation shows messages and internal notes in one timeline, ordered by time.
type Timed = { id: string; created_at: string }

export type TimelineItem<M extends Timed = Timed, N extends Timed = Timed> =
  | { kind: 'message'; message: M; index: number }
  | { kind: 'note'; note: N }

/**
 * Merges the loaded messages (oldest first) with the contact's notes. While older messages remain unloaded,
 * a note older than the first loaded message is left out: its place in the conversation is not on screen yet
 * (the notes list in the header still shows it). A message item keeps its index in `messages`.
 */
export function buildTimeline<M extends Timed, N extends Timed>(
  messages: M[],
  notes: N[],
  hasMoreMessages: boolean,
): TimelineItem<M, N>[] {
  const time = (x: Timed) => new Date(x.created_at).getTime()
  const from = hasMoreMessages && messages.length ? time(messages[0]) : -Infinity
  const items: TimelineItem<M, N>[] = [
    ...messages.map((message, index) => ({ kind: 'message' as const, message, index })),
    ...notes.filter((n) => time(n) >= from).map((note) => ({ kind: 'note' as const, note })),
  ]
  const at = (i: TimelineItem<M, N>) => time(i.kind === 'message' ? i.message : i.note)
  // Stable sort: messages come first in the array, so on a tie the message stays before the note.
  return items.sort((a, b) => at(a) - at(b))
}
