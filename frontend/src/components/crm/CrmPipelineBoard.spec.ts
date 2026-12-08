// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { reactive } from 'vue'
import { createI18n } from 'vue-i18n'
import pt from '@/i18n/locales/pt-BR.json'

const sales = vi.hoisted(() => ({ list: vi.fn(), get: vi.fn() }))
vi.mock('@/services/api', () => ({ salesOpportunitiesService: sales }))
const route = vi.hoisted(() => ({ query: {} as Record<string, string> }))
const replace = vi.hoisted(() => vi.fn())
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({ replace }) }))

import CrmPipelineBoard from './CrmPipelineBoard.vue'

const i18n = createI18n({ legacy: false, locale: 'pt-BR', messages: { 'pt-BR': pt } })
const ok = (data: unknown) => Promise.resolve({ data: { data } })
const stage = (id: string, position: number, name = id) => ({ id, pipeline_id: 'p1', name, color: '#0ea5e9', position, requires_direcionamento: false })
const pipeline = { id: 'p1', name: 'Vendas', is_default: true, stages: [stage('s3', 2, 'Direcionada'), stage('s1', 0, 'Potencial'), stage('s2', 1, 'Orçamento')] }
const deal = (id: string, stageId: string) => ({ id, stage_id: stageId, status: 'aberta', opened_at: '2026-12-08T10:00:00Z', opportunity_number: id })

function mountIt(props: Record<string, unknown> = {}) {
  return mount(CrmPipelineBoard, {
    props: { pipeline, filters: { unit_id: 'u1' }, stageTotals: { s1: { count: 7, value: 1234.5 } }, ...props },
    global: {
      plugins: [i18n],
      stubs: {
        SalesOpportunityCard: { props: ['opportunity'], template: '<div data-testid="card">{{ opportunity.id }}</div>' },
        SalesOpportunityDialog: { props: ['opportunity', 'open'], template: '<div data-testid="dialog">{{ opportunity.id }}</div>' },
      },
    },
  })
}

describe('CrmPipelineBoard', () => {
  beforeEach(() => {
    sales.list.mockReset()
    sales.get.mockReset()
    replace.mockReset()
    route.query = reactive({})
    sales.list.mockImplementation((p: Record<string, string>) =>
      ok({ opportunities: p.stage_id === 's1' ? [deal('d1', 's1')] : [], total: p.stage_id === 's1' ? 1 : 0, has_more: false }))
  })

  it('renders one column per stage, in pipeline order', async () => {
    const w = mountIt()
    await flushPromises()
    expect(w.findAll('[data-stage-id]').map(c => c.attributes('data-stage-id'))).toEqual(['s1', 's2', 's3'])
    expect(w.findAll('[data-testid="stage-header"] h3').map(h => h.text())).toEqual(['Potencial', 'Orçamento', 'Direcionada'])
  })

  it('takes the column count and value from the summary totals, zero when a stage has none', async () => {
    const w = mountIt()
    await flushPromises()
    const counts = w.findAll('[data-testid="stage-count"]').map(c => c.text())
    const values = w.findAll('[data-testid="stage-value"]').map(c => c.text().replace(/\s/g, ' '))
    expect(counts).toEqual(['7', '0', '0'])
    expect(values[0]).toBe('R$ 1.234,50')
    expect(values[1]).toBe('R$ 0,00')
  })

  it('loads each column from the list: its stage, open deals only, with the screen filters', async () => {
    const w = mountIt()
    await flushPromises()
    expect(sales.list).toHaveBeenCalledTimes(3)
    expect(sales.list).toHaveBeenCalledWith(expect.objectContaining({ stage_id: 's1', status: 'aberta', unit_id: 'u1', offset: '0' }))
    expect(w.find('[data-stage-id="s1"]').findAll('[data-testid="card"]').map(c => c.text())).toEqual(['d1'])
  })

  it('reloads the columns when the filters change', async () => {
    const w = mountIt()
    await flushPromises()
    sales.list.mockClear()
    await w.setProps({ filters: { task_overdue: 'true' } })
    await flushPromises()
    expect(sales.list).toHaveBeenCalledWith(expect.objectContaining({ stage_id: 's2', task_overdue: 'true' }))
  })

  it('opens ?opportunity=<id> in the popup and cleans the URL', async () => {
    route.query = reactive({ pipeline: 'p1', opportunity: 'd9' })
    sales.get.mockReturnValue(ok(deal('d9', 's2')))
    const w = mountIt()
    await flushPromises()
    expect(replace).toHaveBeenCalledWith({ query: { pipeline: 'p1' } })
    expect(sales.get).toHaveBeenCalledWith('d9')
    expect(w.find('[data-testid="dialog"]').text()).toBe('d9')
  })
})
