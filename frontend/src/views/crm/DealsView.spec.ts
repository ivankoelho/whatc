// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { reactive } from 'vue'
import { createI18n } from 'vue-i18n'
import pt from '@/i18n/locales/pt-BR.json'

const crm = vi.hoisted(() => ({ pipelines: vi.fn() }))
const sales = vi.hoisted(() => ({ summary: vi.fn(), scope: vi.fn(), convert: vi.fn() }))
const nextcloud = vi.hoisted(() => ({ getCalendarEmbed: vi.fn() }))
vi.mock('@/services/api', () => ({ crmService: crm, salesOpportunitiesService: sales, nextcloudService: nextcloud }))
const route = vi.hoisted(() => ({ query: {} as Record<string, string> }))
const replace = vi.hoisted(() => vi.fn())
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({ replace }) }))

import DealsView from './DealsView.vue'

const i18n = createI18n({ legacy: false, locale: 'pt-BR', messages: { 'pt-BR': pt } })
const ok = (data: unknown) => Promise.resolve({ data: { data } })
const pipelines = [
  { id: 'p0', name: 'Projetos', is_default: false, stages: [] },
  { id: 'p1', name: 'Vendas', is_default: true, stages: [] },
]

function mountIt() {
  return mount(DealsView, {
    global: {
      plugins: [i18n],
      stubs: {
        PageHeader: { template: '<div><slot name="actions" /></div>' },
        DateRangePicker: true,
        LoseSalesOpportunityDialog: { props: ['open', 'opportunity'], template: '<div v-if="open" data-testid="lose-dialog" />' },
        ConfirmDialog: {
          props: ['open', 'title'],
          emits: ['confirm', 'update:open'],
          template: `<div v-if="open" data-testid="won-dialog"><button data-testid="won-ok" @click="$emit('confirm')" /><button data-testid="won-cancel" @click="$emit('update:open', false)" /></div>`,
        },
        CrmPipelineBoard: { props: ['pipeline', 'stageTotals'], emits: ['convert', 'lose'], methods: { refresh() {} }, template: '<div data-testid="board">{{ pipeline.id }}</div>' },
        Popover: { template: '<div><slot /></div>' },
        PopoverTrigger: { template: '<div><slot /></div>' },
        PopoverContent: { template: '<div data-testid="filters-menu"><slot /></div>' },
        Checkbox: { props: ['checked', 'id'], emits: ['update:checked'], template: '<input type="checkbox" :id="id" :checked="checked" @change="$emit(\'update:checked\', !checked)" />' },
        CrmDealsList: { props: ['pipeline', 'filters'], emits: ['changed'], template: '<div data-testid="list">{{ pipeline.id }}|{{ JSON.stringify(filters) }}</div>' },
      },
    },
  })
}

describe('DealsView', () => {
  beforeEach(() => {
    replace.mockReset()
    replace.mockImplementation(({ query }: { query: Record<string, string> }) => { Object.assign(route.query, query) })
    crm.pipelines.mockReturnValue(ok({ pipelines }))
    sales.summary.mockReturnValue(ok({ abertas: 3, valor_prospecto: 150, conversion_rate: 25, stages: [{ stage_id: 's1', count: 3, value: 150 }] }))
    sales.convert.mockReset()
    sales.scope.mockReturnValue(ok({ scope: 'own', sellers: [], units: [] }))
    nextcloud.getCalendarEmbed.mockReset()
    nextcloud.getCalendarEmbed.mockReturnValue(ok({ url: '' }))
  })

  it('falls back to the default pipeline when ?pipeline= is unknown, and fixes the URL', async () => {
    route.query = reactive({ pipeline: 'from-another-org' })
    const w = mountIt()
    await flushPromises()
    expect(replace).toHaveBeenCalledWith({ query: { pipeline: 'p1' } })
    expect(w.find('[data-testid="board"]').text()).toBe('p1')
  })

  it('keeps a valid ?pipeline= and asks the summary for that pipeline', async () => {
    route.query = reactive({ pipeline: 'p0' })
    const w = mountIt()
    await flushPromises()
    expect(replace).not.toHaveBeenCalled()
    expect(w.find('[data-testid="board"]').text()).toBe('p0')
    expect(sales.summary).toHaveBeenCalledWith(expect.objectContaining({ pipeline_id: 'p0' }))
  })

  it('shows the pipeline indicators from the summary', async () => {
    route.query = reactive({ pipeline: 'p1' })
    const w = mountIt()
    await flushPromises()
    const text = w.find('[data-testid="deal-indicators"]').text().replace(/\s/g, ' ')
    expect(text).toContain('3')
    expect(text).toContain('R$ 150,00')
    expect(text).toContain('25.0%')
  })

  const d1 = { id: 'd1', contact: { id: 'c1', profile_name: 'Ana' }, stage_id: 's1', status: 'aberta' }
  async function dropOn(kind: 'convert' | 'lose') {
    route.query = reactive({ pipeline: 'p1' })
    const w = mountIt()
    await flushPromises()
    const board = w.findComponent('[data-testid="board"]') as VueWrapper
    board.vm.$emit(kind, d1)
    await flushPromises()
    return w
  }

  it('Ganho asks first: cancelling changes nothing', async () => {
    const w = await dropOn('convert')
    expect(w.find('[data-testid="won-dialog"]').exists()).toBe(true)
    await w.find('[data-testid="won-cancel"]').trigger('click')
    await flushPromises()
    expect(sales.convert).not.toHaveBeenCalled()
    expect(w.find('[data-testid="won-dialog"]').exists()).toBe(false)
  })

  it('Ganho confirmed: converts the deal, then refetches the totals', async () => {
    sales.convert.mockReturnValue(ok({}))
    const w = await dropOn('convert')
    sales.summary.mockClear()
    await w.find('[data-testid="won-ok"]').trigger('click')
    await flushPromises()
    expect(sales.convert).toHaveBeenCalledWith('d1')
    expect(sales.summary).toHaveBeenCalled()
    expect(w.find('[data-testid="won-dialog"]').exists()).toBe(false)
  })

  it('a summary for an older filter that arrives late is not shown (Foco 4)', async () => {
    route.query = reactive({ pipeline: 'p1' })
    let releaseOld!: () => void
    sales.summary
      .mockReturnValueOnce(new Promise(res => { releaseOld = () => res({ data: { data: { abertas: 111, valor_prospecto: 0, conversion_rate: 0, stages: [] } } }) }))
      .mockReturnValueOnce(ok({ abertas: 7, valor_prospecto: 0, conversion_rate: 0, stages: [] }))
    const w = mountIt()
    await flushPromises()
    route.query.unit_id = 'u1'
    await flushPromises()
    releaseOld()
    await flushPromises()
    const text = w.find('[data-testid="deal-indicators"]').text()
    expect(text).toContain('7')
    expect(text).not.toContain('111')
  })

  it('a filter in the URL reaches the summary and the board', async () => {
    route.query = reactive({ pipeline: 'p1', unit_id: 'u1', from_ad: 'true' })
    mountIt()
    await flushPromises()
    expect(sales.summary).toHaveBeenCalledWith(expect.objectContaining({ unit_id: 'u1', from_ad: 'true' }))
  })

  it('a URL change that is not a filter (?opportunity=, ?view=) does not refetch the summary', async () => {
    route.query = reactive({ pipeline: 'p1' })
    mountIt()
    await flushPromises()
    sales.summary.mockClear()
    route.query.opportunity = 'd9'
    route.query.view = 'list'
    await flushPromises()
    expect(sales.summary).not.toHaveBeenCalled()
  })

  it('shows the board by default and the list with ?view=list, with the same filters', async () => {
    route.query = reactive({ pipeline: 'p1', unit_id: 'u1' })
    const w = mountIt()
    await flushPromises()
    expect(w.find('[data-testid="board"]').exists()).toBe(true)
    expect(w.find('[data-testid="list"]').exists()).toBe(false)
    route.query.view = 'list'
    await flushPromises()
    expect(w.find('[data-testid="board"]').exists()).toBe(false)
    expect(w.find('[data-testid="list"]').text()).toBe('p1|{"unit_id":"u1"}')
  })

  it('the Quadro/Lista switch writes ?view= and drops the list page', async () => {
    route.query = reactive({ pipeline: 'p1', view: 'list', page: '4', list_filter: 'perdida' })
    const w = mountIt()
    await flushPromises()
    await w.find('[data-testid="view-board"]').trigger('click')
    expect(replace).toHaveBeenLastCalledWith({ query: { pipeline: 'p1', view: 'board', list_filter: 'perdida' } })
    await w.find('[data-testid="view-list"]').trigger('click')
    expect(replace).toHaveBeenLastCalledWith({ query: { pipeline: 'p1', view: 'list', list_filter: 'perdida' } })
  })

  it('a change in the list refreshes the indicators', async () => {
    route.query = reactive({ pipeline: 'p1', view: 'list' })
    const w = mountIt()
    await flushPromises()
    sales.summary.mockClear()
    ;(w.findComponent('[data-testid="list"]') as VueWrapper).vm.$emit('changed')
    await flushPromises()
    expect(sales.summary).toHaveBeenCalled()
  })

  const quickInput = (w: VueWrapper, key: string) => w.find(`[data-testid="filters-menu"] input[id="quick-${key}"]`)

  it('one Filtros button with the count of active quick filters; no loose quick-filter buttons', async () => {
    route.query = reactive({ pipeline: 'p1', from_ad: 'true', task_overdue: 'true', unit_id: 'u1' })
    const w = mountIt()
    await flushPromises()
    expect(w.find('[data-testid="filters-count"]').text()).toBe('2')
    expect(w.findAll('[aria-pressed]').map(b => b.attributes('data-testid'))).toEqual(['view-board', 'view-list'])
  })

  it('no count when no quick filter is on', async () => {
    route.query = reactive({ pipeline: 'p1' })
    const w = mountIt()
    await flushPromises()
    expect(w.find('[data-testid="filters-count"]').exists()).toBe(false)
  })

  it('the menu lists the five quick filters, checked as in the URL', async () => {
    route.query = reactive({ pipeline: 'p1', ai: 'true' })
    const w = mountIt()
    await flushPromises()
    const keys = ['has_meeting', 'from_ad', 'ai', 'unassigned', 'task_overdue']
    expect(keys.map(k => (quickInput(w, k).element as HTMLInputElement).checked)).toEqual([false, false, true, false, false])
  })

  it('checking two quick filters keeps both on, in the URL', async () => {
    route.query = reactive({ pipeline: 'p1' })
    const w = mountIt()
    await flushPromises()
    await quickInput(w, 'has_meeting').trigger('change')
    await flushPromises()
    await quickInput(w, 'task_overdue').trigger('change')
    await flushPromises()
    expect(replace).toHaveBeenLastCalledWith({ query: { pipeline: 'p1', has_meeting: 'true', task_overdue: 'true' } })
    expect(w.find('[data-testid="filters-count"]').text()).toBe('2')
    expect(sales.summary).toHaveBeenLastCalledWith(expect.objectContaining({ has_meeting: 'true', task_overdue: 'true' }))
  })

  it('Limpar filtros removes only the quick filters: store and seller stay', async () => {
    route.query = reactive({ pipeline: 'p1', view: 'list', unit_id: 'u1', assigned_user_id: 's9', ai: 'true', from_ad: 'true' })
    const w = mountIt()
    await flushPromises()
    await w.find('[data-testid="filters-clear"]').trigger('click')
    expect(replace).toHaveBeenLastCalledWith({ query: { pipeline: 'p1', view: 'list', unit_id: 'u1', assigned_user_id: 's9' } })
  })

  it('switching between Quadro and Lista keeps the quick filters', async () => {
    route.query = reactive({ pipeline: 'p1', from_ad: 'true' })
    const w = mountIt()
    await flushPromises()
    await w.find('[data-testid="view-list"]').trigger('click')
    expect(replace).toHaveBeenLastCalledWith({ query: { pipeline: 'p1', from_ad: 'true', view: 'list' } })
  })

  it('Perdido opens the loss dialog and changes nothing by itself', async () => {
    const w = await dropOn('lose')
    expect(w.find('[data-testid="lose-dialog"]').exists()).toBe(true)
    expect(sales.convert).not.toHaveBeenCalled()
  })

  it('D4: the Agenda button opens the saved Nextcloud address in a new tab, as on the Central; none without an address', async () => {
    route.query = reactive({})
    nextcloud.getCalendarEmbed.mockReturnValue(ok({ url: 'https://cloud.example.test/apps/calendar' }))
    let w = mountIt()
    await flushPromises()
    const a = w.find('[data-testid="crm-calendar-open"]')
    expect(a.attributes('href')).toBe('https://cloud.example.test/apps/calendar')
    expect(a.attributes('target')).toBe('_blank')
    expect(a.attributes('rel')).toBe('noopener noreferrer')
    expect(a.text()).toContain(pt.sales.tabCalendar)
    nextcloud.getCalendarEmbed.mockReturnValue(ok({ url: '' }))
    w = mountIt()
    await flushPromises()
    expect(w.find('[data-testid="crm-calendar-open"]').exists()).toBe(false)
    nextcloud.getCalendarEmbed.mockRejectedValue(new Error('403'))
    w = mountIt()
    await flushPromises()
    expect(w.find('[data-testid="crm-calendar-open"]').exists()).toBe(false)
  })

  describe('search box', () => {
    const lastQuery = () => replace.mock.calls.at(-1)?.[0]?.query as Record<string, string> | undefined
    afterEach(() => { vi.useRealTimers() })

    it('typing writes ?q= only after the pause', async () => {
      route.query = reactive({ pipeline: 'p1' })
      const w = mountIt()
      await flushPromises()
      vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
      replace.mockClear()
      await w.find('[data-testid="deals-search"] input').setValue('0021')
      vi.advanceTimersByTime(299)
      expect(replace).not.toHaveBeenCalled()
      vi.advanceTimersByTime(1)
      expect(lastQuery()).toEqual(expect.objectContaining({ pipeline: 'p1', q: '0021' }))
    })

    it('?q= fills the box and reaches the summary; the clear button removes it', async () => {
      route.query = reactive({ pipeline: 'p1', q: 'maria' })
      const w = mountIt()
      await flushPromises()
      expect((w.find('[data-testid="deals-search"] input').element as HTMLInputElement).value).toBe('maria')
      expect(sales.summary).toHaveBeenCalledWith(expect.objectContaining({ q: 'maria' }))
      vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
      await w.find('[data-testid="deals-search"] button').trigger('click')
      vi.advanceTimersByTime(300)
      expect(lastQuery()).not.toHaveProperty('q')
    })

    it('follows a URL change from outside (back/forward) without rewriting the URL', async () => {
      route.query = reactive({ pipeline: 'p1', q: 'old', page: '3' })
      const w = mountIt()
      await flushPromises()
      vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
      replace.mockClear()
      route.query.q = 'new'
      await flushPromises()
      vi.advanceTimersByTime(300)
      expect((w.find('[data-testid="deals-search"] input').element as HTMLInputElement).value).toBe('new')
      expect(replace).not.toHaveBeenCalled()
    })

    it('on the board, a search with no open deal says so', async () => {
      sales.summary.mockReturnValue(ok({ abertas: 0, stages: [] }))
      route.query = reactive({ pipeline: 'p1', q: 'zzz' })
      const w = mountIt()
      await flushPromises()
      expect(w.find('[data-testid="search-empty"]').text()).toBe("Nenhum negócio encontrado para 'zzz'")
    })

    it('a new search hides the old "nothing found" until its own count arrives, and on failure too', async () => {
      sales.summary.mockReturnValue(ok({ abertas: 0, stages: [] }))
      route.query = reactive({ pipeline: 'p1', q: 'zzz' })
      const w = mountIt()
      await flushPromises()
      expect(w.find('[data-testid="search-empty"]').exists()).toBe(true)
      sales.summary.mockReturnValue(new Promise(() => {}))
      route.query.q = 'maria'
      await flushPromises()
      expect(w.find('[data-testid="search-empty"]').exists()).toBe(false)
      sales.summary.mockReturnValue(Promise.reject(new Error('boom')))
      route.query.q = 'joao'
      await flushPromises()
      expect(w.find('[data-testid="search-empty"]').exists()).toBe(false)
    })

    it('no such message without a search, or when something was found', async () => {
      sales.summary.mockReturnValue(ok({ abertas: 0, stages: [] }))
      route.query = reactive({ pipeline: 'p1' })
      const w = mountIt()
      await flushPromises()
      expect(w.find('[data-testid="search-empty"]').exists()).toBe(false)
      sales.summary.mockReturnValue(ok({ abertas: 2, stages: [] }))
      route.query.q = 'abc'
      await flushPromises()
      expect(w.find('[data-testid="search-empty"]').exists()).toBe(false)
    })
  })
})
