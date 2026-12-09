// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { defineComponent, reactive } from 'vue'
import { createI18n } from 'vue-i18n'
import pt from '@/i18n/locales/pt-BR.json'

const sales = vi.hoisted(() => ({ list: vi.fn(), get: vi.fn(), moveToStage: vi.fn() }))
const crm = vi.hoisted(() => ({ createStage: vi.fn(), updateStage: vi.fn(), reorderStages: vi.fn() }))
vi.mock('@/services/api', () => ({ salesOpportunitiesService: sales, crmService: crm }))
const route = vi.hoisted(() => ({ query: {} as Record<string, string> }))
const replace = vi.hoisted(() => vi.fn())
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({ replace }) }))
const ALL = ['sales_opportunities:read', 'sales_opportunities:write', 'crm.stages:write', 'crm.stages:delete']
const perms = vi.hoisted(() => ({ keys: new Set<string>() }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ hasPermission: (r: string, a: string) => perms.keys.has(`${r}:${a}`) }) }))
const toast = vi.hoisted(() => ({ error: vi.fn(), success: vi.fn() }))
vi.mock('vue-sonner', () => ({ toast }))

import CrmPipelineBoard from './CrmPipelineBoard.vue'
import { Spinner } from '@/components/ui/spinner'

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
  template: `<div :data-disabled="String(!!disabled)"><slot name="header" /><template v-for="(el, i) in modelValue" :key="i"><slot name="item" :element="el" :index="i" /></template><slot name="footer" /></div>`,
})

function mountIt(props: Record<string, unknown> = {}) {
  return mount(CrmPipelineBoard, {
    props: { pipeline, filters: { unit_id: 'u1' }, stageTotals: { s1: { count: 7, value: 1234.5 } }, ...props },
    global: {
      plugins: [i18n],
      stubs: {
        SalesOpportunityCard: { props: ['opportunity'], template: '<div data-testid="card" :data-seller="opportunity.assigned_user?.full_name">{{ opportunity.id }}</div>' },
        SalesOpportunityDialog: { props: ['opportunity', 'open', 'requiresDirecionamento', 'stageName'], template: '<div data-testid="dialog" :data-stage-name="stageName">{{ opportunity.id }}</div>' },
        draggable: Draggable,
        CrmStagePopover: { props: ['stage', 'canDelete'], template: '<button data-testid="stage-edit" />' },
        DeleteCrmStageDialog: true,
        PickContactForOpportunityDialog: { props: ['open'], emits: ['select'], template: '<div v-if="open" data-testid="pick-contact" />' },
        CreateSalesOpportunityDialog: { props: ['open', 'contactId', 'stageId'], emits: ['created'], template: '<div v-if="open" data-testid="create-deal">{{ contactId }}|{{ stageId }}</div>' },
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
    perms.keys = new Set(ALL)
    crm.createStage.mockReset()
    crm.updateStage.mockReset()
    crm.reorderStages.mockReset()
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
    expect(sales.list).toHaveBeenCalledWith(expect.objectContaining({ stage_id: 's1', status: 'aberta', unit_id: 'u1', limit: '20' }))
    expect(sales.list.mock.calls.every(([p]) => !('before' in p) && !('offset' in p))).toBe(true)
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

  it('columns for an older filter that arrive late are not shown (Foco 4)', async () => {
    let releaseOld!: () => void
    const oldS1 = new Promise(res => { releaseOld = () => res({ data: { data: { opportunities: [deal('stale', 's1')], total: 1, has_more: false } } }) })
    sales.list.mockImplementation((p: Record<string, string>) => {
      if (p.stage_id === 's1' && p.unit_id === 'u1') return oldS1
      return ok({ opportunities: p.stage_id === 's1' ? [deal('fresh', 's1')] : [], total: p.stage_id === 's1' ? 1 : 0, has_more: false })
    })
    const w = mountIt()
    await flushPromises()
    await w.setProps({ filters: { unit_id: 'u2' } })
    await flushPromises()
    releaseOld()
    await flushPromises()
    expect(w.findAll('[data-testid="card"]').map(c => c.text())).toEqual(['fresh'])
  })

  it('opens ?opportunity=<id> in the popup and cleans the URL', async () => {
    route.query = reactive({ pipeline: 'p1', opportunity: 'd9' })
    sales.get.mockReturnValue(ok(deal('d9', 's2')))
    const w = mountIt()
    await flushPromises()
    expect(replace).toHaveBeenCalledWith({ query: { pipeline: 'p1' } })
    expect(sales.get).toHaveBeenCalledWith('d9')
    expect(w.find('[data-testid="dialog"]').text()).toBe('d9')
    // I-2: the popup gets the deal's CRM stage by name (renamed or new stages too), not the legacy enum.
    expect(w.find('[data-testid="dialog"]').attributes('data-stage-name')).toBe('Orçamento')
  })

  // Foco 3: a closed deal is not on the board, but its link still opens its popup.
  it('opens ?opportunity=<id> of a lost deal too', async () => {
    route.query = reactive({ pipeline: 'p1', opportunity: 'lost1' })
    sales.get.mockReturnValue(ok({ ...deal('lost1', 's2'), status: 'perdida' }))
    const w = mountIt()
    await flushPromises()
    expect(w.find('[data-testid="dialog"]').text()).toBe('lost1')
  })

  // Drags d1 from Potencial (s1) to `to`: what Sortable does, as vuedraggable reports it.
  async function drag(w: ReturnType<typeof mountIt>, to: 'col-s2' | 'won' | 'lost') {
    const zone = (id: string) => w.findAllComponents(Draggable).filter(z => z.attributes('data-testid') === id)
    const from = zone('stage-dropzone')[0]
    const target = to === 'won' ? zone('drop-won')[0] : to === 'lost' ? zone('drop-lost')[0] : zone('stage-dropzone')[1]
    const d1 = from.props('modelValue')[0]
    from.vm.$emit('start', { oldIndex: 0 })
    await w.vm.$nextTick()
    from.vm.$emit('update:modelValue', from.props('modelValue').slice(1))
    target.vm.$emit('update:modelValue', [d1, ...target.props('modelValue')])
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

  it('a refused move shows the server reason translated (M5); an unknown one as it came', async () => {
    sales.moveToStage.mockRejectedValue({ isAxiosError: true, response: { status: 400, data: { message: 'Only open opportunities can change stage' } } })
    let w = mountIt()
    await flushPromises()
    await drag(w, 'col-s2')
    expect(toast.error).toHaveBeenLastCalledWith(pt.crmDeals.errors.notOpen)
    sales.moveToStage.mockRejectedValue({ isAxiosError: true, response: { status: 400, data: { message: 'brand new reason' } } })
    w = mountIt()
    await flushPromises()
    await drag(w, 'col-s2')
    expect(toast.error).toHaveBeenLastCalledWith('brand new reason')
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
    const first = w.findAllComponents(Draggable).find(z => z.attributes('data-testid') === 'stage-dropzone')!
    first.vm.$emit('start', { oldIndex: 0 })
    await w.vm.$nextTick()
    expect(shown()).toBe(true)
    first.vm.$emit('end')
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
    perms.keys = new Set(['sales_opportunities:read'])
    const w = mountIt()
    await flushPromises()
    expect(w.findAll('[data-testid="stage-dropzone"]').map(z => z.attributes('data-disabled'))).toEqual(['true', 'true', 'true'])
  })

  // --- Stages --------------------------------------------------------------------------------------------------

  it('the "+" after a column creates the stage at that position, then reloads the pipeline', async () => {
    crm.createStage.mockReturnValue(ok({}))
    const w = mountIt()
    await flushPromises()
    await w.findAll('[data-testid="stage-add"]')[0].trigger('click')
    const input = w.find('[data-testid="stage-new-name"]')
    await input.setValue('  Proposta  ')
    await input.trigger('keydown', { key: 'Enter' })
    await flushPromises()
    expect(crm.createStage).toHaveBeenCalledWith('p1', expect.objectContaining({ name: 'Proposta', position: 1, requires_direcionamento: false }))
    expect(crm.createStage.mock.calls[0][1].color).toMatch(/^#[0-9a-f]{6}$/)
    expect(w.emitted('reload')).toHaveLength(1)
  })

  it('Esc on the new stage field creates nothing', async () => {
    const w = mountIt()
    await flushPromises()
    await w.findAll('[data-testid="stage-add"]')[1].trigger('click')
    const input = w.find('[data-testid="stage-new-name"]')
    await input.setValue('Proposta')
    await input.trigger('keydown', { key: 'Escape' })
    await flushPromises()
    expect(w.find('[data-testid="stage-new-name"]').exists()).toBe(false)
    expect(crm.createStage).not.toHaveBeenCalled()
  })

  it('clicking the name renames it with updateStage, sending only the name (M3); Esc cancels', async () => {
    crm.updateStage.mockReturnValue(ok({}))
    const w = mountIt()
    await flushPromises()
    await w.find('[data-stage-id="s2"] h3').trigger('click')
    let input = w.find('[data-testid="stage-rename"]')
    await input.setValue('Cancelado')
    await input.trigger('keydown', { key: 'Escape' })
    await input.trigger('blur')
    await flushPromises()
    expect(crm.updateStage).not.toHaveBeenCalled()
    expect(w.find('[data-stage-id="s2"] h3').text()).toBe('Orçamento')

    await w.find('[data-stage-id="s2"] h3').trigger('click')
    input = w.find('[data-testid="stage-rename"]')
    await input.setValue('Proposta')
    await input.trigger('keydown', { key: 'Enter' })
    await input.trigger('blur') // the field goes away after Enter: no second save
    await flushPromises()
    expect(crm.updateStage).toHaveBeenCalledTimes(1)
    expect(crm.updateStage).toHaveBeenCalledWith('s2', { name: 'Proposta' })
    expect(w.emitted('reload')).toHaveLength(1)
  })

  async function dragColumn(w: ReturnType<typeof mountIt>) {
    const outer = w.findAllComponents(Draggable).find(z => z.attributes('data-testid') === 'stage-columns')!
    const cols = [...outer.props('modelValue')]
    outer.vm.$emit('update:modelValue', [cols[2], cols[0], cols[1]])
    outer.vm.$emit('change', { moved: { element: cols[2], oldIndex: 2, newIndex: 0 } })
    await flushPromises()
  }
  const order = (w: ReturnType<typeof mountIt>) => w.findAll('[data-stage-id]').map(c => c.attributes('data-stage-id'))

  it('dragging a header sends the whole new order, then reloads', async () => {
    crm.reorderStages.mockReturnValue(ok({}))
    const w = mountIt()
    await flushPromises()
    await dragColumn(w)
    expect(crm.reorderStages).toHaveBeenCalledWith('p1', ['s3', 's1', 's2'])
    expect(order(w)).toEqual(['s3', 's1', 's2'])
    expect(w.emitted('reload')).toHaveLength(1)
  })

  it('a refused reorder puts the columns back', async () => {
    crm.reorderStages.mockRejectedValue(new Error('400'))
    const w = mountIt()
    await flushPromises()
    await dragColumn(w)
    expect(order(w)).toEqual(['s1', 's2', 's3'])
    expect(toast.error).toHaveBeenCalled()
    expect(w.emitted('reload')).toBeUndefined()
  })

  it('renaming to a name in use shows the 409 translated (M5)', async () => {
    crm.updateStage.mockRejectedValue({ isAxiosError: true, response: { status: 409, data: { message: 'A stage with this name already exists in the pipeline' } } })
    const w = mountIt()
    await flushPromises()
    await w.find('[data-stage-id="s2"] h3').trigger('click')
    const input = w.find('[data-testid="stage-rename"]')
    await input.setValue('Potencial')
    await input.trigger('keydown', { key: 'Enter' })
    await flushPromises()
    expect(toast.error).toHaveBeenCalledWith(pt.crmDeals.errors.nameTaken)
  })

  it('without crm.stages:write: no "+", no pencil, no rename, no header drag', async () => {
    perms.keys = new Set(['sales_opportunities:read', 'sales_opportunities:write'])
    const w = mountIt()
    await flushPromises()
    expect(w.find('[data-testid="stage-add"]').exists()).toBe(false)
    expect(w.find('[data-testid="stage-edit"]').exists()).toBe(false)
    await w.find('[data-stage-id="s1"] h3').trigger('click')
    expect(w.find('[data-testid="stage-rename"]').exists()).toBe(false)
    const outer = w.findAllComponents(Draggable).find(z => z.attributes('data-testid') === 'stage-columns')!
    expect(outer.attributes('data-disabled')).toBe('true')
  })

  // --- Quick deal ----------------------------------------------------------------------------------------------
  async function quickDeal(w: ReturnType<typeof mountIt>, created: Record<string, unknown>) {
    await w.find('[data-stage-id="s2"] [data-testid="quick-deal"]').trigger('click')
    expect(w.find('[data-testid="pick-contact"]').exists()).toBe(true)
    const pick_contact = w.findComponent('[data-testid="pick-contact"]') as VueWrapper
    pick_contact.vm.$emit('select', 'c9')
    await flushPromises()
    expect(w.find('[data-testid="create-deal"]').text()).toBe('c9|s2')
    const create_deal = w.findComponent('[data-testid="create-deal"]') as VueWrapper
    create_deal.vm.$emit('created', created)
    await flushPromises()
  }

  it('quick deal: contact, then the create dialog in that stage; the new deal tops the column, complete (M7)', async () => {
    sales.list.mockImplementation((p: Record<string, string>) =>
      ok({ opportunities: p.stage_id === 's2' ? [deal('d2', 's2')] : [], total: 0, has_more: false }))
    sales.get.mockReturnValue(ok({ ...deal('d9', 's2'), assigned_user: { id: 'u1', full_name: 'Vendedor Teste' } }))
    const w = mountIt()
    await flushPromises()
    await quickDeal(w, { ...deal('d9', 's2'), existing: false })
    expect(sales.get).toHaveBeenCalledWith('d9')
    expect(cardsIn(w, 's2')).toEqual(['d9', 'd2'])
    expect(w.find('[data-stage-id="s2"] [data-testid="card"]').attributes('data-seller')).toBe('Vendedor Teste')
    expect(w.emitted('changed')).toHaveLength(1)
  })

  it('quick deal whose re-read fails: the basic card still goes in, once, and no error is shown', async () => {
    sales.get.mockRejectedValue(new Error('offline'))
    const w = mountIt()
    await flushPromises()
    await quickDeal(w, { ...deal('d9', 's2'), existing: false })
    expect(cardsIn(w, 's2')).toEqual(['d9'])
    expect(toast.error).not.toHaveBeenCalled()
    expect(w.emitted('changed')).toHaveLength(1)
  })

  it('quick deal for a contact that already has an open deal: no new card, that deal is opened', async () => {
    const w = mountIt()
    await flushPromises()
    await quickDeal(w, { ...deal('d1', 's1'), existing: true })
    expect(sales.get).not.toHaveBeenCalled()
    expect(cardsIn(w, 's2')).toEqual([])
    expect(cardsIn(w, 's1')).toEqual(['d1'])
    expect(w.find('[data-testid="dialog"]').text()).toBe('d1')
    expect(w.emitted('changed')).toBeUndefined()
  })

  it('no quick deal without sales write', async () => {
    perms.keys = new Set(['sales_opportunities:read'])
    const w = mountIt()
    await flushPromises()
    expect(w.find('[data-testid="quick-deal"]').exists()).toBe(false)
  })

  it('no quick deal on a stage that requires a direcionamento (a new deal has none)', async () => {
    const needs = { ...pipeline, stages: pipeline.stages.map(s => s.id === 's3' ? { ...s, requires_direcionamento: true } : s) }
    const w = mountIt({ pipeline: needs })
    await flushPromises()
    expect(w.find('[data-stage-id="s3"] [data-testid="quick-deal"]').exists()).toBe(false)
    expect(w.find('[data-stage-id="s1"] [data-testid="quick-deal"]').exists()).toBe(true)
  })

  // "Load more" pages with the API's cursor. This fake server follows the API: deals of a stage in opened_at DESC,
  // id DESC order, before=<opened_at>,<id> returns what follows it, has_more when anything is left after the page.
  type Row = ReturnType<typeof deal>
  function fakeServer(db: Row[]) {
    const desc = (a: Row, b: Row) => (a.opened_at === b.opened_at ? (a.id < b.id ? 1 : -1) : a.opened_at < b.opened_at ? 1 : -1)
    sales.list.mockImplementation((p: Record<string, string>) => {
      let rows = db.filter(d => d.stage_id === p.stage_id).sort(desc)
      const total = rows.length
      if (p.before) {
        const [at, id] = p.before.split(',')
        rows = rows.filter(d => d.opened_at < at! || (d.opened_at === at && d.id < id!))
      }
      const limit = Number(p.limit)
      return ok({ opportunities: rows.slice(0, limit).map(d => ({ ...d })), total, has_more: rows.length > limit })
    })
    sales.moveToStage.mockImplementation((id: string, stageId: string) => {
      const row = db.find(d => d.id === id)!
      row.stage_id = stageId
      return ok({ ...row })
    })
  }
  // Deal `n` of a stage, `minutes` before a fixed instant: ISO strings that order like the dates they hold.
  const at = (minutes: number) => new Date(Date.UTC(2026, 11, 8, 12) - minutes * 60_000).toISOString()
  const seed = (stageId: string, n: number, from: number) =>
    Array.from({ length: n }, (_, i) => ({ ...deal(`${stageId}-${String(i).padStart(2, '0')}`, stageId), opened_at: at(from + i) }))
  async function loadEverything(w: ReturnType<typeof mountIt>, s: string) {
    for (let i = 0; i < 20 && w.find(`[data-stage-id="${s}"] [data-testid="load-more"]`).exists(); i++) {
      await w.find(`[data-stage-id="${s}"] [data-testid="load-more"]`).trigger('click')
      await flushPromises()
    }
  }
  const idsIn = (db: Row[], s: string) => db.filter(d => d.stage_id === s).sort((a, b) => (a.opened_at < b.opened_at ? 1 : -1)).map(d => d.id)

  it('"load more" asks for the deals after the last one the server sent, until every deal is shown exactly once', async () => {
    const db = seed('s1', 45, 0)
    fakeServer(db)
    const w = mountIt()
    await flushPromises()
    expect(cardsIn(w, 's1')).toHaveLength(20)
    await w.find('[data-stage-id="s1"] [data-testid="load-more"]').trigger('click')
    await flushPromises()
    const last = db[19]!
    expect(sales.list).toHaveBeenLastCalledWith(expect.objectContaining({ stage_id: 's1', before: `${last.opened_at},${last.id}` }))
    await loadEverything(w, 's1')
    expect(cardsIn(w, 's1')).toEqual(idsIn(db, 's1'))
    expect(w.find('[data-stage-id="s1"] [data-testid="load-more"]').exists()).toBe(false)
  })

  it('with 40 cards loaded, an older deal dragged in neither moves the cursors nor leaves gaps or repeats in either column', async () => {
    // s2: 50 deals; s1: 30 deals, all older than every s2 deal, so the one dragged lands past s2's cursor.
    const db = [...seed('s2', 50, 0), ...seed('s1', 30, 100)]
    fakeServer(db)
    const w = mountIt()
    await flushPromises()
    await w.find('[data-stage-id="s2"] [data-testid="load-more"]').trigger('click')
    await flushPromises()
    expect(cardsIn(w, 's2')).toHaveLength(40)
    const s2Cursor = `${db[39]!.opened_at},${db[39]!.id}`

    const moved = await drag(w, 'col-s2')
    expect(moved.id).toBe('s1-00')
    expect(sales.moveToStage).toHaveBeenCalledWith('s1-00', 's2')
    expect(cardsIn(w, 's2')).toHaveLength(41)
    expect(cardsIn(w, 's2').at(-1)).toBe('s1-00') // in its place by opened_at, below the loaded part

    sales.list.mockClear()
    await w.find('[data-stage-id="s2"] [data-testid="load-more"]').trigger('click')
    await flushPromises()
    expect(sales.list).toHaveBeenCalledWith(expect.objectContaining({ stage_id: 's2', before: s2Cursor }))
    await w.find('[data-stage-id="s1"] [data-testid="load-more"]').trigger('click')
    await flushPromises()
    const s1First = db.find(d => d.id === 's1-19')!
    expect(sales.list).toHaveBeenCalledWith(expect.objectContaining({ stage_id: 's1', before: `${s1First.opened_at},${s1First.id}` }))

    await loadEverything(w, 's2')
    await loadEverything(w, 's1')
    expect(cardsIn(w, 's2')).toEqual(idsIn(db, 's2')) // 51, the moved deal once
    expect(cardsIn(w, 's1')).toEqual(idsIn(db, 's1')) // 29, none skipped
    expect(cardsIn(w, 's2')).toHaveLength(51)
    expect(cardsIn(w, 's1')).toHaveLength(29)
  })

  it('a page that fails keeps the cursor: the next click asks for the same page', async () => {
    const db = seed('s1', 45, 0)
    fakeServer(db)
    const w = mountIt()
    await flushPromises()
    const serve = sales.list.getMockImplementation()!
    sales.list.mockImplementationOnce(() => Promise.reject(new Error('boom')))
    await w.find('[data-stage-id="s1"] [data-testid="load-more"]').trigger('click')
    await flushPromises()
    expect(toast.error).toHaveBeenCalled()
    sales.list.mockImplementation(serve)
    await w.find('[data-stage-id="s1"] [data-testid="load-more"]').trigger('click')
    await flushPromises()
    const before = sales.list.mock.calls.slice(-2).map(([p]) => p.before)
    expect(before[0]).toBe(before[1])
    expect(cardsIn(w, 's1')).toEqual(idsIn(db, 's1').slice(0, 40))
  })

  it('a "load more" still in flight when the filters change never reaches the new columns', async () => {
    const db = seed('s1', 45, 0)
    fakeServer(db)
    const serve = sales.list.getMockImplementation()!
    const w = mountIt()
    await flushPromises()
    let release!: () => void
    sales.list.mockImplementationOnce((p: Record<string, string>) => new Promise(res => { release = () => res(serve(p)) }))
    await w.find('[data-stage-id="s1"] [data-testid="load-more"]').trigger('click')
    sales.list.mockImplementation((p: Record<string, string>) => ok({ opportunities: p.stage_id === 's1' ? [deal('fresh', 's1')] : [], total: p.stage_id === 's1' ? 1 : 0, has_more: false }))
    await w.setProps({ filters: { unit_id: 'u2' } })
    await flushPromises()
    release()
    await flushPromises()
    expect(cardsIn(w, 's1')).toEqual(['fresh'])
  })

  // I-1: "load more" clicked while the board reloads (filters changed, a deal won) used to take over the column's
  // request: the reload then never finished (spinner forever, old cards) and the page mixed the new filters with the
  // old cursor.
  it('a "load more" clicked during a reload asks for nothing, and the reload ends with the new cards and no spinner', async () => {
    fakeServer(seed('s1', 45, 0))
    const w = mountIt()
    await flushPromises()
    const pending: (() => void)[] = []
    const fresh = (p: Record<string, string>) =>
      ({ data: { data: { opportunities: p.stage_id === 's1' ? [deal('fresh', 's1')] : [], total: p.stage_id === 's1' ? 1 : 0, has_more: false } } })
    sales.list.mockClear()
    sales.list.mockImplementation((p: Record<string, string>) => new Promise(res => { pending.push(() => res(fresh(p))) }))
    await w.setProps({ filters: { unit_id: 'u2' } })
    await w.find('[data-stage-id="s1"] [data-testid="load-more"]').trigger('click')
    pending.forEach(release => release())
    await flushPromises()
    expect(w.findAllComponents(Spinner)).toHaveLength(0)
    expect(cardsIn(w, 's1')).toEqual(['fresh'])
    expect(sales.list.mock.calls.filter(([p]) => p.before)).toEqual([])
  })

  it('"load more" is disabled while the board reloads', async () => {
    fakeServer(seed('s1', 45, 0))
    const w = mountIt()
    await flushPromises()
    sales.list.mockImplementation(() => new Promise(() => {}))
    await w.setProps({ filters: { unit_id: 'u2' } })
    expect(w.find('[data-stage-id="s1"] [data-testid="load-more"]').attributes('disabled')).toBeDefined()
  })

  // With the real vuedraggable (the stand-in above cannot show it): Sortable's callbacks in the order a real drop
  // fires them. An outcome zone whose item rendered a cached static node broke vuedraggable's update
  // (__draggable_context of null), so the change event was lost: the card vanished and the bands stayed up.
  describe('outcome zones with the real vuedraggable', () => {
    function mountReal() {
      return mount(CrmPipelineBoard, {
        props: { pipeline, filters: {}, stageTotals: {} },
        attachTo: document.body,
        global: {
          plugins: [i18n],
          stubs: {
            SalesOpportunityCard: { props: ['opportunity'], template: '<div data-testid="card">{{ opportunity.id }}</div>' },
            SalesOpportunityDialog: true,
            CrmStagePopover: true,
            DeleteCrmStageDialog: true,
            PickContactForOpportunityDialog: true,
            CreateSalesOpportunityDialog: true,
          },
        },
      })
    }
    type Sortable = { options: Record<string, (evt: Record<string, unknown>) => void> }
    const sortableOf = (w: VueWrapper, testid: string) =>
      (w.findAllComponents({ name: 'draggable' }).find(z => z.attributes('data-testid') === testid)!.vm as unknown as { _sortable: Sortable })._sortable

    async function dropOn(w: VueWrapper, zone: 'drop-won' | 'drop-lost') {
      const from = sortableOf(w, 'stage-dropzone')
      const to = sortableOf(w, zone)
      const item = w.find('[data-stage-id="s1"] [data-testid="card"]').element as HTMLElement
      from.options.onStart!({ item, oldIndex: 0 })
      await flushPromises()
      const target = w.find(`[data-testid="${zone}"]`).element
      target.appendChild(item) // Sortable has moved the node by the time it reports the drop
      to.options.onAdd!({ item, newIndex: 0, oldIndex: 0, from: item.parentElement, to: target })
      from.options.onRemove!({ item, oldIndex: 0, newIndex: 0 })
      from.options.onEnd!({ item, oldIndex: 0, newIndex: 0 })
      await flushPromises()
    }

    for (const [zone, event] of [['drop-won', 'convert'], ['drop-lost', 'lose']] as const) {
      it(`a drop on ${zone} asks to ${event}, puts the card back and hides the bands, with no request and no error`, async () => {
        const errors: unknown[] = []
        const onError = (e: unknown) => errors.push(e)
        process.on('unhandledRejection', onError)
        try {
          const w = mountReal()
          await flushPromises()
          expect(w.find('[data-stage-id="s1"]').findAll('[data-testid="card"]').map(c => c.text())).toEqual(['d1'])
          await dropOn(w, zone)
          expect(errors).toEqual([])
          expect(w.emitted(event)?.[0]?.[0]).toMatchObject({ id: 'd1' })
          expect(w.find('[data-stage-id="s1"]').findAll('[data-testid="card"]').map(c => c.text())).toEqual(['d1'])
          expect(w.find(`[data-testid="${zone}"]`).findAll('[data-testid="card"]')).toHaveLength(0)
          expect((w.find('[data-testid="outcome-zones"]').element as HTMLElement).style.display).toBe('none')
          expect(sales.moveToStage).not.toHaveBeenCalled()
          w.unmount()
        } finally {
          process.off('unhandledRejection', onError)
        }
      })
    }
  })
})
