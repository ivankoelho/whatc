// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { reactive } from 'vue'
import { createI18n } from 'vue-i18n'
import pt from '@/i18n/locales/pt-BR.json'

const crm = vi.hoisted(() => ({ pipelines: vi.fn() }))
const sales = vi.hoisted(() => ({ summary: vi.fn(), scope: vi.fn() }))
const features = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('@/services/api', () => ({ crmService: crm, salesOpportunitiesService: sales, salesFeaturesService: features }))
const route = vi.hoisted(() => ({ query: {} as Record<string, string> }))
const replace = vi.hoisted(() => vi.fn())
const push = vi.hoisted(() => vi.fn())
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({ replace, push }) }))
vi.mock('@/lib/charts', () => ({
  Bar: { props: ['data'], template: '<div data-testid="bar-chart">{{ JSON.stringify(data) }}</div>' },
  Line: { props: ['data'], template: '<div data-testid="line-chart">{{ JSON.stringify(data) }}</div>' },
}))

import CrmPanelView from './CrmPanelView.vue'

const i18n = createI18n({ legacy: false, locale: 'pt-BR', messages: { 'pt-BR': pt } })
const ok = (data: unknown) => Promise.resolve({ data: { data } })
// Stages come out of position order on purpose: the panel orders them.
const stages = [
  { id: 's2', name: 'Orçamento', color: '#f59e0b', position: 2 },
  { id: 's1', name: 'Potencial', color: '#3b82f6', position: 1 },
  { id: 's3', name: 'Fechamento', color: '#10b981', position: 3 },
]
const pipelines = [{ id: 'p1', name: 'Vendas', is_default: true, stages }]
const summary = {
  total: 16, abertas: 4, valor_prospecto: 1500, convertida: 10, perdida: 2, valor_perdido: 800, conversion_rate: 83.3333,
  valor_convertido: 100000, valor_realizado: 72000, conciliados: 7, conciliacao_pendente: 3,
  potencial: 9, sem_direcionamento: 9, sla_overdue: 2,
  stages: [{ stage_id: 's1', count: 3, value: 1000, sla_overdue: 2 }, { stage_id: 's3', count: 1, value: 500, sla_overdue: 0 }],
  series: [
    { start: '2026-12-03', end: '2026-12-06', partial: true, opened: 1, converted: 0, converted_value: 0, lost: 0 },
    { start: '2026-12-07', end: '2026-12-13', partial: false, opened: 2, converted: 1, converted_value: 10, lost: 1 },
  ],
}

function mountIt() {
  return mount(CrmPanelView, {
    global: {
      plugins: [i18n],
      stubs: {
        PageHeader: { template: '<div><slot name="actions" /></div>' },
        DateRangePicker: true,
        Popover: { template: '<div><slot /></div>' },
        PopoverTrigger: { template: '<div><slot /></div>' },
        PopoverContent: { template: '<div data-testid="filters-menu"><slot /></div>' },
        Checkbox: { props: ['checked', 'id'], emits: ['update:checked'], template: '<input type="checkbox" :id="id" :checked="checked" @change="$emit(\'update:checked\', !checked)" />' },
      },
    },
  })
}

function setPeriod(from: [number, number, number], to: [number, number, number]) {
  localStorage.setItem('crm_panel_range', 'custom')
  localStorage.setItem('crm_panel_custom', JSON.stringify({
    start: { year: from[0], month: from[1], day: from[2] }, end: { year: to[0], month: to[1], day: to[2] },
  }))
}
const text = (w: ReturnType<typeof mountIt>, id: string) => w.find(`[data-testid="${id}"]`).text().replace(/\s+/g, ' ')

describe('CrmPanelView', () => {
  beforeEach(() => {
    localStorage.clear()
    replace.mockReset()
    push.mockReset()
    route.query = reactive({ pipeline: 'p1' })
    crm.pipelines.mockReturnValue(ok({ pipelines }))
    sales.summary.mockReset()
    sales.summary.mockReturnValue(ok(summary))
    sales.scope.mockReturnValue(ok({ scope: 'all', sellers: [], units: [] }))
    features.get.mockReturnValue(ok({ xprocess: false, direcionamento: true, sla: true }))
  })

  it('each card shows its field from the summary, with the period it covers', async () => {
    const w = mountIt()
    await flushPromises()
    expect(text(w, 'card-open')).toContain('4')
    expect(text(w, 'card-open')).toContain('R$ 1.500,00')
    expect(text(w, 'card-open')).toContain(pt.crmPanel.now)
    expect(text(w, 'card-converted')).toContain('R$ 100.000,00')
    expect(text(w, 'card-converted')).toContain('10')
    expect(text(w, 'card-realized')).toContain('R$ 72.000,00')
    expect(text(w, 'card-realized')).toContain('7 de 10')
    expect(text(w, 'card-conversion')).toContain('83.3%')
    expect(text(w, 'card-sla')).toContain('2')
  })

  it('never shows Potencial or Sem direcionamento (F3)', async () => {
    const w = mountIt()
    await flushPromises()
    expect(w.text()).not.toMatch(/Sem direcionamento/i)
    expect(w.find('[data-testid="cards"]').text()).not.toContain('Potencial')
  })

  it('filters, pipeline and period go into the call', async () => {
    route.query = reactive({ pipeline: 'p1', unit_id: 'u1', from_ad: 'true' })
    setPeriod([2026, 12, 1], [2026, 12, 10])
    mountIt()
    await flushPromises()
    expect(sales.summary).toHaveBeenLastCalledWith({
      unit_id: 'u1', from_ad: 'true', pipeline_id: 'p1', from: '2026-12-01', to: '2026-12-10', interval: 'day',
    })
  })

  it('SLA off: no SLA card or column, a notice instead', async () => {
    features.get.mockReturnValue(ok({ xprocess: false, direcionamento: true, sla: false }))
    const { sla_overdue: _, ...rest } = summary
    sales.summary.mockReturnValue(ok(rest))
    const w = mountIt()
    await flushPromises()
    expect(w.find('[data-testid="card-sla"]').exists()).toBe(false)
    expect(w.find('[data-testid="sla-off"]').exists()).toBe(true)
    expect(w.find('[data-testid="stage-table"]').text()).not.toContain(pt.crmPanel.slaOverdue)
  })

  it('stages in pipeline order, the empty one with zero, SLA per stage', async () => {
    const w = mountIt()
    await flushPromises()
    const rows = w.findAll('[data-testid="stage-table"] tbody tr')
      .map(r => r.findAll('th, td').map(c => c.text().replace(/\s+/g, ' ')).join(' | '))
    expect(rows).toEqual(['Potencial | 3 | R$ 1.000,00 | 2', 'Orçamento | 0 | R$ 0,00 | 0', 'Fechamento | 1 | R$ 500,00 | 0'])
    const bar = JSON.parse(w.find('[data-testid="bar-chart"]').text())
    expect(bar.labels).toEqual(['Potencial', 'Orçamento', 'Fechamento'])
    expect(bar.datasets[0].data).toEqual([3, 0, 1])
  })

  it.each([
    [[2026, 12, 1], [2026, 12, 31], 'day'],
    [[2026, 12, 1], [2027, 1, 1], 'week'],
    [[2026, 7, 1], [2026, 12, 31], 'week'],
    [[2026, 7, 1], [2027, 1, 1], 'month'],
    [[2024, 1, 1], [2026, 12, 31], 'month'],
  ] as const)('period %j..%j asks for %s', async (from, to, interval) => {
    setPeriod([...from] as [number, number, number], [...to] as [number, number, number])
    mountIt()
    await flushPromises()
    expect(sales.summary).toHaveBeenLastCalledWith(expect.objectContaining({ interval }))
  })

  it('a period longer than 36 months asks no series and says so', async () => {
    setPeriod([2023, 1, 1], [2026, 1, 31])
    const w = mountIt()
    await flushPromises()
    expect(sales.summary.mock.lastCall?.[0]).not.toHaveProperty('interval')
    expect(w.find('[data-testid="series-too-long"]').exists()).toBe(true)
  })

  it('the evolution marks partial points and plots opened/converted/lost', async () => {
    const w = mountIt()
    await flushPromises()
    const line = JSON.parse(w.find('[data-testid="line-chart"]').text())
    expect(line.labels[0]).toContain(pt.crmPanel.partial)
    expect(line.labels[1]).not.toContain(pt.crmPanel.partial)
    expect(line.datasets.map((d: { data: number[] }) => d.data)).toEqual([[1, 2], [0, 1], [0, 1]])
  })

  it('clicking a stage opens the Lista filtered by it, with the same filters', async () => {
    route.query = reactive({ pipeline: 'p1', unit_id: 'u1', ai: 'true' })
    const w = mountIt()
    await flushPromises()
    await w.find('[data-testid="stage-link-s3"]').trigger('click')
    expect(push).toHaveBeenCalledWith({
      path: '/crm/deals',
      query: { pipeline: 'p1', unit_id: 'u1', ai: 'true', view: 'list', list_filter: 's3' },
    })
  })

  it('D2 and D3: lost value in the period, and the attendances total with its scope note', async () => {
    const w = mountIt()
    await flushPromises()
    expect(text(w, 'card-lost')).toContain(pt.crmPanel.lostValue)
    expect(text(w, 'card-lost')).toContain('R$ 800,00')
    expect(text(w, 'card-lost')).toContain(pt.crmPanel.inPeriod)
    expect(text(w, 'card-lost')).toContain('2')
    expect(text(w, 'card-attendances')).toContain(pt.sales.statAttendances)
    expect(text(w, 'card-attendances')).toContain('16')
    expect(text(w, 'card-attendances')).toContain(pt.crmPanel.attendancesNote)
  })
})
