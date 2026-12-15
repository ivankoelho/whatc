// The conversation shows messages, internal notes and attendance markers (concluded, reopened) in one
// timeline, ordered by time.
type Timed = { id: string; created_at: string }

export type TimelineItem<M extends Timed = Timed, N extends Timed = Timed, S extends Timed = Timed> =
  | { kind: 'message'; message: M; index: number }
  | { kind: 'note'; note: N }
  | { kind: 'status'; marker: S }

/**
 * Merges the loaded messages (oldest first) with the contact's notes and attendance markers. While older
 * messages remain unloaded, a note or marker older than the first loaded message is left out: its place in the
 * conversation is not on screen yet (the notes list in the header still shows the notes). A message item keeps
 * its index in `messages`.
 */
export function buildTimeline<M extends Timed, N extends Timed, S extends Timed = Timed>(
  messages: M[],
  notes: N[],
  hasMoreMessages: boolean,
  markers: S[] = [],
): TimelineItem<M, N, S>[] {
  const time = (x: Timed) => new Date(x.created_at).getTime()
  const from = hasMoreMessages && messages.length ? time(messages[0]) : -Infinity
  const items: TimelineItem<M, N, S>[] = [
    ...messages.map((message, index) => ({ kind: 'message' as const, message, index })),
    ...notes.filter((n) => time(n) >= from).map((note) => ({ kind: 'note' as const, note })),
    ...markers.filter((m) => time(m) >= from).map((marker) => ({ kind: 'status' as const, marker })),
  ]
  const at = (i: TimelineItem<M, N, S>) => time(i.kind === 'message' ? i.message : i.kind === 'note' ? i.note : i.marker)
  // Stable sort: messages, then notes, then markers in the array, so on a tie that order holds (a closing
  // message sent with the conclusion shows before its "concluded" marker).
  return items.sort((a, b) => at(a) - at(b))
}
