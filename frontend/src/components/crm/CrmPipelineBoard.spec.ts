// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent, reactive } from 'vue'
import { createI18n } from 'vue-i18n'
import pt from '@/i18n/locales/pt-BR.json'

const sales = vi.hoisted(() => ({ list: vi.fn(), get: vi.fn(), moveToStage: vi.fn() }))
vi.mock('@/services/api', () => ({ salesOpportunitiesService: sales }))
const route = vi.hoisted(() => ({ query: {} as Record<string, string> }))
const replace = vi.hoisted(() => vi.fn())
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({ replace }) }))
const perms = vi.hoisted(() => ({ write: true }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ hasPermission: (_: string, action: string) => action !== 'write' || perms.write }) }))
const toast = vi.hoisted(() => ({ error: vi.fn(), success: vi.fn() }))
vi.mock('vue-sonner', () => ({ toast }))

import CrmPipelineBoard from './CrmPipelineBoard.vue'

const i18n = createI18n({ legacy: false, locale: 'pt-BR', messages: { 'pt-BR': pt } })
const ok = (data: unknown) => Promise.resolve({ data: { data } })
const stage = (id: string, position: number, name = id) => ({ id, pipeline_id: 'p1', name, color: '#0ea5e9', position, requires_direcionamento: false })
const pipeline = { id: 'p1', name: 'Vendas', is_default: true, stages: [stage('s3', 2, 'Direcionada'), stage('s1', 0, 'Potencial'), stage('s2', 1, 'Orçamento')] }
const deal = (id: string, stageId: string) => ({ id, stage_id: stageId, status: 'aberta', opened_at: '2026-12-08T10:00:00Z', opportunity_number: id })

// vuedraggable stand-in: renders the slots; the tests play Sortable's part by emitting what it emits on a drop.
const Draggable = defineComponent({
  name: 'draggable',
  props: ['modelValue', 'disabled', 'group', 'move', 'itemKey'],
  emits: ['update:modelValue', 'start', 'end', 'change'],
  template: `<div :data-disabled="String(!!disabled)"><slot name="header" /><template v-for="(el, i) in modelValue" :key="el.id"><slot name="item" :element="el" :index="i" /></template><slot name="footer" /></div>`,
})

function mountIt(props: Record<string, unknown> = {}) {
  return mount(CrmPipelineBoard, {
    props: { pipeline, filters: { unit_id: 'u1' }, stageTotals: { s1: { count: 7, value: 1234.5 } }, ...props },
    global: {
      plugins: [i18n],
      stubs: {
        SalesOpportunityCard: { props: ['opportunity'], template: '<div data-testid="card">{{ opportunity.id }}</div>' },
        SalesOpportunityDialog: { props: ['opportunity', 'open', 'requiresDirecionamento'], template: '<div data-testid="dialog">{{ opportunity.id }}</div>' },
        draggable: Draggable,
      },
    },
  })
}

describe('CrmPipelineBoard', () => {
  beforeEach(() => {
    sales.list.mockReset()
    sales.get.mockReset()
    sales.moveToStage.mockReset()
    replace.mockReset()
    toast.error.mockReset()
    perms.write = true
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

  // Drags d1 from Potencial (s1) to `to`: what Sortable does, as vuedraggable reports it.
  async function drag(w: ReturnType<typeof mountIt>, to: 'col-s2' | 'won' | 'lost') {
    const zones = w.findAllComponents(Draggable)
    const from = zones[0]
    const target = to === 'won' ? zones[3] : to === 'lost' ? zones[4] : zones[1]
    const d1 = from.props('modelValue')[0]
    from.vm.$emit('start', { oldIndex: 0 })
    await w.vm.$nextTick()
    from.vm.$emit('update:modelValue', [])
    target.vm.$emit('update:modelValue', [d1])
    target.vm.$emit('change', { added: { element: d1, newIndex: 0 } })
    from.vm.$emit('change', { removed: { element: d1, oldIndex: 0 } })
    from.vm.$emit('end')
    await flushPromises()
    return d1
  }
  const cardsIn = (w: ReturnType<typeof mountIt>, s: string) => w.find(`[data-stage-id="${s}"]`).findAll('[data-testid="card"]').map(c => c.text())

  it('moves a dropped deal to the stage on the server, then asks for fresh totals', async () => {
    sales.moveToStage.mockReturnValue(ok({ ...deal('d1', 's2') }))
    const w = mountIt()
    await flushPromises()
    await drag(w, 'col-s2')
    expect(sales.moveToStage).toHaveBeenCalledWith('d1', 's2')
    expect(cardsIn(w, 's2')).toEqual(['d1'])
    expect(cardsIn(w, 's1')).toEqual([])
    expect(w.emitted('changed')).toHaveLength(1)
  })

  it('puts the card back in its stage when the server refuses the move, totals untouched', async () => {
    sales.moveToStage.mockRejectedValue(new Error('boom'))
    const w = mountIt()
    await flushPromises()
    await drag(w, 'col-s2')
    expect(cardsIn(w, 's1')).toEqual(['d1'])
    expect(cardsIn(w, 's2')).toEqual([])
    expect(w.emitted('changed')).toBeUndefined()
    expect(toast.error).toHaveBeenCalled()
    expect(w.findAll('[data-testid="stage-count"]').map(c => c.text())).toEqual(['7', '0', '0'])
  })

  it('a stage that needs a direcionamento: the card goes back, the reason is shown and the card opens', async () => {
    const needs = { ...pipeline, stages: pipeline.stages.map(s => s.id === 's2' ? { ...s, requires_direcionamento: true } : s) }
    sales.moveToStage.mockRejectedValue(Object.assign(new Error('400'), { isAxiosError: true, response: { status: 400 } }))
    const w = mountIt({ pipeline: needs })
    await flushPromises()
    await drag(w, 'col-s2')
    expect(cardsIn(w, 's1')).toEqual(['d1'])
    expect(toast.error).toHaveBeenCalledWith(pt.sales.direcionamentoRequired)
    expect(w.find('[data-testid="dialog"]').text()).toBe('d1')
  })

  it('shows Ganho/Perdido only while a card is dragged', async () => {
    const w = mountIt()
    await flushPromises()
    const shown = () => !w.find('[data-testid="outcome-zones"]').attributes('style')?.includes('display: none')
    expect(shown()).toBe(false)
    w.findAllComponents(Draggable)[0].vm.$emit('start', { oldIndex: 0 })
    await w.vm.$nextTick()
    expect(shown()).toBe(true)
    w.findAllComponents(Draggable)[0].vm.$emit('end')
    await w.vm.$nextTick()
    expect(shown()).toBe(false)
  })

  it('dropping on Ganho only asks to convert: no request, the card stays in its stage', async () => {
    const w = mountIt()
    await flushPromises()
    const d1 = await drag(w, 'won')
    expect(w.emitted('convert')).toEqual([[d1]])
    expect(sales.moveToStage).not.toHaveBeenCalled()
    expect(cardsIn(w, 's1')).toEqual(['d1'])
  })

  it('dropping on Perdido only asks to lose: no request, the card stays in its stage', async () => {
    const w = mountIt()
    await flushPromises()
    const d1 = await drag(w, 'lost')
    expect(w.emitted('lose')).toEqual([[d1]])
    expect(sales.moveToStage).not.toHaveBeenCalled()
    expect(cardsIn(w, 's1')).toEqual(['d1'])
  })

  it('without sales write the cards cannot be dragged', async () => {
    perms.write = false
    const w = mountIt()
    await flushPromises()
    expect(w.findAll('[data-testid="stage-dropzone"]').map(z => z.attributes('data-disabled'))).toEqual(['true', 'true', 'true'])
  })
})
