// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { reactive } from 'vue'
import { createI18n } from 'vue-i18n'
import pt from '@/i18n/locales/pt-BR.json'

const crm = vi.hoisted(() => ({ pipelines: vi.fn() }))
const sales = vi.hoisted(() => ({ summary: vi.fn(), scope: vi.fn(), convert: vi.fn() }))
vi.mock('@/services/api', () => ({ crmService: crm, salesOpportunitiesService: sales }))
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

  it('Perdido opens the loss dialog and changes nothing by itself', async () => {
    const w = await dropOn('lose')
    expect(w.find('[data-testid="lose-dialog"]').exists()).toBe(true)
    expect(sales.convert).not.toHaveBeenCalled()
  })
})
