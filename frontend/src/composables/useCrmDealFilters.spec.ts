// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick, reactive } from 'vue'

const route = vi.hoisted(() => ({ query: {} as Record<string, string> }))
const holder = vi.hoisted(() => ({ route: null as null | { query: Record<string, string> } }))
const replace = vi.hoisted(() => vi.fn())
vi.mock('vue-router', () => ({ useRoute: () => holder.route ?? route, useRouter: () => ({ replace }) }))
const sales = vi.hoisted(() => ({ scope: vi.fn() }))
vi.mock('@/services/api', () => ({ salesOpportunitiesService: sales }))

import { useCrmDealFilters, useLatest } from './useCrmDealFilters'

function deferred<T>() {
  let resolve!: (v: T) => void
  let reject!: (e: unknown) => void
  const promise = new Promise<T>((res, rej) => { resolve = res; reject = rej })
  return { promise, resolve, reject }
}

describe('useLatest', () => {
  it('applies only the latest call of a key, even when the first one resolves last', async () => {
    const latest = useLatest()
    const first = deferred<string>()
    const second = deferred<string>()
    const a = latest('summary', first.promise)
    const b = latest('summary', second.promise)
    second.resolve('new')
    first.resolve('old')
    expect(await b).toBe('new')
    expect(await a).toBeUndefined()
  })

  it('a newer summary call does not drop a column response in flight', async () => {
    const latest = useLatest()
    const col = deferred<string>()
    const s1 = deferred<string>()
    const pendingCol = latest('column:A', col.promise)
    latest('summary', s1.promise)
    latest('summary', Promise.resolve('s2'))
    col.resolve('cards')
    expect(await pendingCol).toBe('cards')
  })

  it('columns do not invalidate each other', async () => {
    const latest = useLatest()
    const a = latest('column:A', Promise.resolve('a'))
    const b = latest('column:B', Promise.resolve('b'))
    expect(await a).toBe('a')
    expect(await b).toBe('b')
  })

  it('a superseded call that fails is dropped too; the latest one still rejects', async () => {
    const latest = useLatest()
    const old = deferred<string>()
    const a = latest('list', old.promise)
    const b = latest('list', Promise.reject(new Error('boom')))
    old.reject(new Error('stale'))
    expect(await a).toBeUndefined()
    await expect(b).rejects.toThrow('boom')
  })
})

describe('useCrmDealFilters', () => {
  beforeEach(() => {
    replace.mockReset()
    replace.mockImplementation(({ query }: { query: Record<string, string> }) => { route.query = reactive({ ...query }) })
    sales.scope.mockResolvedValue({ data: { data: { scope: 'all', sellers: [], units: [] } } })
  })

  it('changing a filter writes it to the route query, keeps other params and drops the page', async () => {
    route.query = reactive({ pipeline: 'p1', view: 'list', page: '3' })
    const f = useCrmDealFilters()
    f.unitFilter.value = 'u1'
    expect(replace).toHaveBeenLastCalledWith({ query: { pipeline: 'p1', view: 'list', unit_id: 'u1' } })
    f.toggleQuick('from_ad')
    expect(replace).toHaveBeenLastCalledWith({ query: { pipeline: 'p1', view: 'list', unit_id: 'u1', from_ad: 'true' } })
    f.sellerFilter.value = 'all'
    expect(route.query).not.toHaveProperty('assigned_user_id')
  })

  it('restores the filters from the route on reload', async () => {
    route.query = reactive({ pipeline: 'p1', unit_id: 'u1', assigned_user_id: 's9', task_overdue: 'true', junk: 'x' })
    const f = useCrmDealFilters()
    await nextTick()
    expect(f.unitFilter.value).toBe('u1')
    expect(f.sellerFilter.value).toBe('s9')
    expect(f.quick.value.task_overdue).toBe(true)
    expect(f.activeQuickCount.value).toBe(1)
    expect(f.filterParams.value).toEqual({ assigned_user_id: 's9', unit_id: 'u1', task_overdue: 'true' })
  })

  it('filterParams keeps its identity when the router swaps the query for one with the same filters', async () => {
    const live = reactive({ query: { pipeline: 'p1', unit_id: 'u1' } as Record<string, string> })
    holder.route = live
    try {
      const f = useCrmDealFilters()
      const before = f.filterParams.value
      live.query = { pipeline: 'p1', unit_id: 'u1', opportunity: 'd9', view: 'list' }
      await nextTick()
      expect(f.filterParams.value).toBe(before)
      live.query = { pipeline: 'p1', unit_id: 'u2' }
      await nextTick()
      expect(f.filterParams.value).toEqual({ unit_id: 'u2' })
    } finally {
      holder.route = null
    }
  })

  it('several quick filters stay on together and are counted', () => {
    // A reactive route whose query the router swaps on each replace(), as vue-router does.
    const live = reactive({ query: { pipeline: 'p1' } as Record<string, string> })
    holder.route = live
    replace.mockImplementation(({ query }: { query: Record<string, string> }) => { live.query = { ...query } })
    try {
      const f = useCrmDealFilters()
      f.toggleQuick('has_meeting')
      f.toggleQuick('ai')
      expect(live.query).toEqual({ pipeline: 'p1', has_meeting: 'true', ai: 'true' })
      expect(f.activeQuickCount.value).toBe(2)
      f.toggleQuick('has_meeting')
      expect(live.query).toEqual({ pipeline: 'p1', ai: 'true' })
      expect(f.activeQuickCount.value).toBe(1)
    } finally {
      holder.route = null
    }
  })

  it('the search term comes from ?q= and reaches filterParams', async () => {
    route.query = reactive({ pipeline: 'p1', q: '0021' })
    const f = useCrmDealFilters()
    await nextTick()
    expect(f.search.value).toBe('0021')
    expect(f.filterParams.value).toEqual({ q: '0021' })
  })

  it('setting the search writes ?q= trimmed and drops the page; blank removes it', () => {
    route.query = reactive({ pipeline: 'p1', view: 'list', page: '4' })
    const f = useCrmDealFilters()
    f.search.value = '  maria '
    expect(replace).toHaveBeenLastCalledWith({ query: { pipeline: 'p1', view: 'list', q: 'maria' } })
    f.search.value = '   '
    expect(route.query).not.toHaveProperty('q')
  })

  it('clearQuickFilters removes only the quick filters: store, seller and the rest stay', () => {
    route.query = reactive({ pipeline: 'p1', view: 'list', unit_id: 'u1', assigned_user_id: 's9', ai: 'true', from_ad: 'true', page: '2' })
    const f = useCrmDealFilters()
    f.clearQuickFilters()
    expect(replace).toHaveBeenLastCalledWith({ query: { pipeline: 'p1', view: 'list', unit_id: 'u1', assigned_user_id: 's9' } })
    expect(f.activeQuickCount.value).toBe(0)
    expect(f.filterParams.value).toEqual({ assigned_user_id: 's9', unit_id: 'u1' })
  })
})
