// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent } from 'vue'
import { createI18n } from 'vue-i18n'
import pt from '@/i18n/locales/pt-BR.json'

const sales = vi.hoisted(() => ({ list: vi.fn(), get: vi.fn(), changeStage: vi.fn() }))
vi.mock('@/services/api', () => ({ salesOpportunitiesService: sales }))
vi.mock('vue-router', () => ({ useRoute: () => ({ query: {} }), useRouter: () => ({ replace: vi.fn() }) }))
const toast = vi.hoisted(() => ({ error: vi.fn(), success: vi.fn() }))
vi.mock('vue-sonner', () => ({ toast }))

import SalesOpportunityBoard from './SalesOpportunityBoard.vue'

const i18n = createI18n({ legacy: false, locale: 'pt-BR', messages: { 'pt-BR': pt } })
const ok = (data: unknown) => Promise.resolve({ data: { data } })
const at = (minutes: number) => new Date(Date.UTC(2026, 11, 8, 12) - minutes * 60_000).toISOString()
type Row = { id: string; stage: string; status: string; opened_at: string }
const seed = (stage: string, n: number, from: number): Row[] =>
  Array.from({ length: n }, (_, i) => ({ id: `${stage}-${String(i).padStart(2, '0')}`, stage, status: 'aberta', opened_at: at(from + i) }))

// The list endpoint with the API's cursor semantics (opened_at DESC, id DESC; before=<opened_at>,<id>).
function fakeServer(db: Row[]) {
  const serve = (p: Record<string, string>) => {
    let rows = db.filter(d => d.status === p.status && (p.status !== 'aberta' || d.stage === p.stage))
      .sort((a, b) => (a.opened_at === b.opened_at ? (a.id < b.id ? 1 : -1) : a.opened_at < b.opened_at ? 1 : -1))
    const total = rows.length
    if (p.before) {
      const [t, id] = p.before.split(',')
      rows = rows.filter(d => d.opened_at < t! || (d.opened_at === t && d.id < id!))
    }
    const limit = Number(p.limit)
    return ok({ opportunities: rows.slice(0, limit).map(d => ({ ...d })), total, has_more: rows.length > limit })
  }
  sales.list.mockImplementation(serve)
  sales.changeStage.mockImplementation((id: string, stage: string) => {
    const row = db.find(d => d.id === id)!
    row.stage = stage
    return ok({ ...row })
  })
  return serve
}

const Draggable = defineComponent({
  name: 'draggable',
  props: ['modelValue', 'disabled', 'group', 'move', 'itemKey'],
  emits: ['update:modelValue', 'start', 'end', 'change'],
  template: `<div><template v-for="(el, i) in modelValue" :key="i"><slot name="item" :element="el" :index="i" /></template><slot name="footer" /></div>`,
})

function mountIt(filters: Record<string, string> = {}) {
  return mount(SalesOpportunityBoard, {
    props: { filters },
    global: {
      plugins: [i18n],
      stubs: {
        draggable: Draggable,
        SalesOpportunityCard: { props: ['opportunity'], template: '<div data-testid="card">{{ opportunity.id }}</div>' },
        SalesOpportunityDialog: true,
      },
    },
  })
}
const cardsIn = (w: ReturnType<typeof mountIt>, key: string) => w.find(`[data-board-column="${key}"]`).findAll('[data-testid="card"]').map(c => c.text())
const moreIn = (w: ReturnType<typeof mountIt>, key: string) => w.find(`[data-board-column="${key}"] [data-board-load-more]`)
async function loadEverything(w: ReturnType<typeof mountIt>, key: string) {
  for (let i = 0; i < 20 && moreIn(w, key).exists(); i++) {
    await moreIn(w, key).trigger('click')
    await flushPromises()
  }
}
const idsIn = (db: Row[], stage: string) => db.filter(d => d.stage === stage).sort((a, b) => (a.opened_at < b.opened_at ? 1 : -1)).map(d => d.id)

describe('SalesOpportunityBoard paging', () => {
  beforeEach(() => {
    sales.list.mockReset()
    sales.changeStage.mockReset()
    toast.error.mockReset()
  })

  it('"load more" sends the cursor of the last deal the server sent, until every deal is shown exactly once', async () => {
    const db = seed('potencial', 45, 0)
    fakeServer(db)
    const w = mountIt()
    await flushPromises()
    expect(sales.list.mock.calls.every(([p]) => !('before' in p) && !('offset' in p))).toBe(true)
    await moreIn(w, 'potencial').trigger('click')
    await flushPromises()
    expect(sales.list).toHaveBeenLastCalledWith(expect.objectContaining({ stage: 'potencial', before: `${db[19]!.opened_at},${db[19]!.id}` }))
    await loadEverything(w, 'potencial')
    expect(cardsIn(w, 'potencial')).toEqual(idsIn(db, 'potencial'))
  })

  it('with 40 cards loaded, an older deal dragged in is shown once and no deal is skipped in either column', async () => {
    const db = [...seed('abrir_orcamento', 50, 0), ...seed('potencial', 30, 100)]
    fakeServer(db)
    const w = mountIt()
    await flushPromises()
    await moreIn(w, 'abrir_orcamento').trigger('click')
    await flushPromises()
    expect(cardsIn(w, 'abrir_orcamento')).toHaveLength(40)

    const zones = w.findAllComponents(Draggable)
    const from = zones[0]!
    const to = zones[1]!
    const d = from.props('modelValue')[0]
    from.vm.$emit('start', { oldIndex: 0 })
    from.vm.$emit('update:modelValue', from.props('modelValue').slice(1))
    to.vm.$emit('update:modelValue', [d, ...to.props('modelValue')])
    to.vm.$emit('change', { added: { element: d, newIndex: 0 } })
    await flushPromises()
    expect(sales.changeStage).toHaveBeenCalledWith('potencial-00', 'abrir_orcamento')

    await loadEverything(w, 'abrir_orcamento')
    await loadEverything(w, 'potencial')
    expect(cardsIn(w, 'abrir_orcamento')).toEqual(idsIn(db, 'abrir_orcamento'))
    expect(cardsIn(w, 'abrir_orcamento')).toHaveLength(51)
    expect(cardsIn(w, 'potencial')).toEqual(idsIn(db, 'potencial'))
    expect(cardsIn(w, 'potencial')).toHaveLength(29)
  })

  it('a page that fails keeps the cursor: the next click asks for the same page', async () => {
    const db = seed('potencial', 45, 0)
    const serve = fakeServer(db)
    const w = mountIt()
    await flushPromises()
    sales.list.mockImplementationOnce(() => Promise.reject(new Error('boom')))
    await moreIn(w, 'potencial').trigger('click')
    await flushPromises()
    expect(toast.error).toHaveBeenCalled()
    sales.list.mockImplementation(serve)
    await moreIn(w, 'potencial').trigger('click')
    await flushPromises()
    const before = sales.list.mock.calls.slice(-2).map(([p]) => p.before)
    expect(before[0]).toBe(before[1])
    expect(cardsIn(w, 'potencial')).toEqual(idsIn(db, 'potencial').slice(0, 40))
  })

  it('a "load more" still in flight when the filters change never reaches the current columns', async () => {
    const db = seed('potencial', 45, 0)
    const serve = fakeServer(db)
    const w = mountIt({ unit_id: 'u1' })
    await flushPromises()
    let releaseMore!: () => void
    sales.list.mockImplementationOnce((p: Record<string, string>) => new Promise(res => { releaseMore = () => res(serve(p)) }))
    await moreIn(w, 'potencial').trigger('click')

    // The filter changes while that page is in flight.
    sales.list.mockImplementation((p: Record<string, string>) =>
      ok({ opportunities: p.stage === 'potencial' ? [{ id: 'fresh', stage: 'potencial', status: 'aberta', opened_at: at(0) }] : [], total: p.stage === 'potencial' ? 1 : 0, has_more: false }))
    await w.setProps({ filters: { unit_id: 'u2' } })
    await flushPromises()
    releaseMore()
    await flushPromises()
    expect(cardsIn(w, 'potencial')).toEqual(['fresh'])
    expect(moreIn(w, 'potencial').exists()).toBe(false)
  })

  it('columns of a previous filter that arrive late never replace the current ones', async () => {
    const slow: Array<() => void> = []
    const answer = (id: string) => (p: Record<string, string>) =>
      ok({ opportunities: p.stage === 'potencial' ? [{ id, stage: 'potencial', status: 'aberta', opened_at: at(0) }] : [], total: p.stage === 'potencial' ? 1 : 0, has_more: false })
    sales.list.mockImplementation((p: Record<string, string>) =>
      p.unit_id === 'u1' ? new Promise(res => slow.push(() => res(answer('stale')(p)))) : answer('fresh')(p))
    const w = mountIt({ unit_id: 'u1' })
    await flushPromises()
    await w.setProps({ filters: { unit_id: 'u2' } })
    await flushPromises()
    expect(cardsIn(w, 'potencial')).toEqual(['fresh'])
    slow.forEach(release => release())
    await flushPromises()
    expect(cardsIn(w, 'potencial')).toEqual(['fresh'])
  })
})
