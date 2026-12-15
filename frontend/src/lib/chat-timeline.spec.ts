import { describe, expect, it } from 'vitest'
import { buildTimeline } from './chat-timeline'

const msg = (id: string, at: string) => ({ id, created_at: `2026-12-14T${at}:00Z` })
const note = (id: string, at: string) => ({ id, created_at: `2026-12-14T${at}:00Z` })
const ids = (items: ReturnType<typeof buildTimeline>) =>
  items.map((i) => (i.kind === 'message' ? `m:${i.message.id}` : `n:${i.note.id}`))

describe('buildTimeline', () => {
  it('interleaves notes and messages by time', () => {
    expect(ids(buildTimeline([msg('1', '10:00'), msg('2', '10:10')], [note('a', '10:05')], false)))
      .toEqual(['m:1', 'n:a', 'm:2'])
  })

  it('puts the message first when a note has the same time', () => {
    expect(ids(buildTimeline([msg('1', '10:00')], [note('a', '10:00')], false))).toEqual(['m:1', 'n:a'])
  })

  it('leaves out a note older than the loaded messages while older messages remain', () => {
    expect(ids(buildTimeline([msg('1', '10:00')], [note('a', '09:00'), note('b', '11:00')], true)))
      .toEqual(['m:1', 'n:b'])
  })

  it('shows that note once every message is loaded', () => {
    expect(ids(buildTimeline([msg('1', '10:00')], [note('a', '09:00')], false))).toEqual(['n:a', 'm:1'])
  })

  it('shows every note of a contact without messages, in order', () => {
    expect(ids(buildTimeline([], [note('b', '11:00'), note('a', '09:00')], false))).toEqual(['n:a', 'n:b'])
  })
})
