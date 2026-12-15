import { describe, expect, it } from 'vitest'
import { buildTimeline } from './chat-timeline'

const msg = (id: string, at: string) => ({ id, created_at: `2026-12-14T${at}:00Z` })
const note = (id: string, at: string) => ({ id, created_at: `2026-12-14T${at}:00Z` })
const ids = (items: ReturnType<typeof buildTimeline>) =>
  items.map((i) => (i.kind === 'message' ? `m:${i.message.id}` : i.kind === 'note' ? `n:${i.note.id}` : `s:${i.marker.id}`))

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

  it('places attendance markers by time, after a message of the same time', () => {
    expect(ids(buildTimeline([msg('1', '10:00'), msg('2', '12:00')], [], false, [note('c', '10:00'), note('r', '11:00')])))
      .toEqual(['m:1', 's:c', 's:r', 'm:2'])
  })

  it('leaves out a marker older than the loaded messages while older messages remain', () => {
    expect(ids(buildTimeline([msg('1', '10:00')], [], true, [note('c', '09:00')]))).toEqual(['m:1'])
  })
})
