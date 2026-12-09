// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent, reactive } from 'vue'
import { createI18n } from 'vue-i18n'
import pt from '@/i18n/locales/pt-BR.json'

const sales = vi.hoisted(() => ({ list: vi.fn(), delete: vi.fn(), get: vi.fn(), report: vi.fn() }))
vi.mock('@/services/api', () => ({ salesOpportunitiesService: sales }))
// A reactive route, like vue-router's: replace() swaps the whole query object.
const state = vi.hoisted(() => ({ route: { query: {} as Record<string, string> } }))
const replace = vi.hoisted(() => vi.fn())
vi.mock('vue-router', () => ({ useRoute: () => state.route, useRouter: () => ({ replace }) }))
const auth = vi.hoisted(() => ({ user: { is_super_admin: false } as { is_super_admin?: boolean } }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => auth }))
const toastMock = vi.hoisted(() => ({ error: vi.fn(), success: vi.fn() }))
vi.mock('vue-sonner', () => ({ toast: toastMock }))

import CrmDealsList from './CrmDealsList.vue'
import { formatDate } from '@/lib/datetime'

const i18n = createI18n({ legacy: false, locale: 'pt-BR', messages: { 'pt-BR': pt } })
const ok = (data: unknown) => Promise.resolve({ data: { data } })
const stage = (id: string, position: number, name: string, extra = {}) =>
  ({ id, pipeline_id: 'p1', name, color: '#0ea5e9', position, requires_direcionamento: false, ...extra })
const pipeline = { id: 'p1', name: 'Vendas', is_default: true, stages: [stage('s2', 1, 'Orçamento', { requires_direcionamento: true }), stage('s1', 0, 'Potencial')] }
const deal = (id: string, extra = {}) => ({
  id, opportunity_number: `OPP-${id}`, contact_id: 'c-' + id, contact: { id: 'c-' + id, profile_name: 'Cliente ' + id },
  stage_id: 's1', status: 'aberta', estimated_value: 100, opened_at: '2026-12-08T10:00:00Z',
  assigned_user: { id: 'u1', full_name: 'Vend One' }, ...extra,
})

// Stand-ins: the table renders each column's cell slot; the selector is a plain component we can drive.
const DataTable = defineComponent({
  name: 'DataTable',
  props: ['items', 'columns', 'totalItems', 'currentPage', 'pageSize', 'serverPagination', 'isLoading', 'emptyTitle'],
  emits: ['page-change', 'update:currentPage'],
  template: `<div data-testid="table" :data-empty-title="emptyTitle" :data-total="totalItems" :data-page="currentPage" :data-page-size="pageSize">
    <div v-for="item in items" :key="item.id" data-testid="row">
      <span v-for="c in columns" :key="c.key" :data-col="c.key"><slot :name="'cell-' + c.key" :item="item" :index="0">{{ item[c.key] }}</slot></span>
    </div></div>`,
})
const Select = defineComponent({
  name: 'Select',
  props: ['modelValue'],
  emits: ['update:modelValue'],
  template: '<div data-testid="list-filter" :data-value="modelValue"><slot /></div>',
})

function mountIt(props: Record<string, unknown> = {}) {
  return mount(CrmDealsList, {
    props: { pipeline, filters: { unit_id: 'u1' }, ...props },
    global: {
      plugins: [i18n],
      stubs: {
        DataTable,
        Select,
        SelectTrigger: { template: '<div><slot /></div>' },
        SelectValue: true,
        SelectContent: { template: '<div><slot /></div>' },
        SelectItem: { props: ['value'], template: '<div data-testid="filter-option" :data-value="value"><slot /></div>' },
        SalesOpportunityDialog: { props: ['opportunity', 'open', 'requiresDirecionamento', 'stageName'], template: '<div v-if="open" data-testid="dialog" :data-stage-name="stageName">{{ opportunity.id }}|{{ String(requiresDirecionamento) }}</div>' },
        DeleteConfirmDialog: { props: ['open'], emits: ['confirm', 'update:open'], template: '<div v-if="open" data-testid="bulk-confirm"><button data-testid="bulk-ok" @click="$emit(\'confirm\')" /></div>' },
        Checkbox: { props: ['checked'], emits: ['update:checked'], template: '<input type="checkbox" :checked="checked" @change="$emit(\'update:checked\', !checked)" />' },
      },
    },
  })
}

const lastParams = () => sales.list.mock.calls.at(-1)![0] as Record<string, string>

describe('CrmDealsList', () => {
  beforeEach(() => {
    sales.list.mockReset()
    sales.delete.mockReset()
    replace.mockReset()
    state.route = reactive({ query: { view: 'list' } as Record<string, string> })
    replace.mockImplementation(({ query }: { query: Record<string, string> }) => { state.route.query = { ...query } })
    auth.user = { is_super_admin: false }
    sales.list.mockReturnValue(ok({ opportunities: [deal('d1'), deal('d2', { status: 'perdida' })], total: 120, has_more: true }))
  })

  it('asks the server for page 1 with 50 per page and the screen filters, and shows the API total', async () => {
    const w = mountIt()
    await flushPromises()
    expect(lastParams()).toEqual({ unit_id: 'u1', page: '1', limit: '50' })
    const table = w.find('[data-testid="table"]')
    expect(table.attributes('data-total')).toBe('120')
    expect(table.attributes('data-page-size')).toBe('50')
  })

  it('changing page puts it in the URL and asks for that page', async () => {
    const w = mountIt()
    await flushPromises()
    w.findComponent(DataTable).vm.$emit('page-change', 2)
    await flushPromises()
    expect(state.route.query.page).toBe('2')
    expect(lastParams()).toEqual(expect.objectContaining({ page: '2', limit: '50' }))
  })

  it('on page 3, changing the stage/situation selector goes back to page 1', async () => {
    state.route.query = ({ view: 'list', page: '3' })
    const w = mountIt()
    await flushPromises()
    expect(lastParams().page).toBe('3')
    w.findComponent(Select).vm.$emit('update:modelValue', 'perdida')
    await flushPromises()
    expect(state.route.query).not.toHaveProperty('page')
    expect(state.route.query.list_filter).toBe('perdida')
    expect(lastParams()).toEqual(expect.objectContaining({ page: '1', status: 'perdida' }))
  })

  it('on page 3, a change in the screen filters goes back to page 1', async () => {
    state.route.query = ({ view: 'list', page: '3' })
    const w = mountIt()
    await flushPromises()
    await w.setProps({ filters: { unit_id: 'u2' } })
    await flushPromises()
    expect(state.route.query).not.toHaveProperty('page')
    expect(lastParams()).toEqual(expect.objectContaining({ page: '1', unit_id: 'u2' }))
  })

  it('restores the selector and the page from ?list_filter=&page= on reload', async () => {
    state.route.query = ({ view: 'list', list_filter: 's2', page: '2' })
    const w = mountIt()
    await flushPromises()
    expect(w.find('[data-testid="list-filter"]').attributes('data-value')).toBe('s2')
    expect(lastParams()).toEqual({ unit_id: 'u1', page: '2', limit: '50', stage_id: 's2', status: 'aberta' })
  })

  it('the selector lists Todos, each stage in pipeline order, then Convertidos, Perdidos, Cancelados', async () => {
    const w = mountIt()
    await flushPromises()
    expect(w.findAll('[data-testid="filter-option"]').map(o => o.attributes('data-value')))
      .toEqual(['all', 's1', 's2', 'convertida', 'perdida', 'cancelada'])
  })

  it('a stage sends stage_id + status=aberta; Perdidos sends only status=perdida', async () => {
    const w = mountIt()
    await flushPromises()
    w.findComponent(Select).vm.$emit('update:modelValue', 's1')
    await flushPromises()
    expect(lastParams()).toEqual(expect.objectContaining({ stage_id: 's1', status: 'aberta' }))
    w.findComponent(Select).vm.$emit('update:modelValue', 'perdida')
    await flushPromises()
    expect(lastParams()).toEqual({ unit_id: 'u1', page: '1', limit: '50', status: 'perdida' })
  })

  it('shows closed deals: an open one shows its stage, a lost one its situation', async () => {
    const w = mountIt()
    await flushPromises()
    const stages = w.findAll('[data-col="stage"]').map(c => c.text())
    expect(stages).toEqual(['Potencial', 'Perdida'])
    expect(w.findAll('[data-col="seller"]').map(c => c.text())).toEqual(['Vend One', 'Vend One'])
  })

  it('no selection or bulk delete for someone who is not super admin', async () => {
    const w = mountIt()
    await flushPromises()
    expect(w.findAll('[data-col="select"]')).toHaveLength(0)
    expect(w.find('[data-testid="select-all"]').exists()).toBe(false)
  })

  it('super admin selects rows and deletes them after confirming, then the page reloads', async () => {
    auth.user = { is_super_admin: true }
    sales.delete.mockReturnValue(ok({}))
    const w = mountIt()
    await flushPromises()
    await w.findAll('[data-col="select"] input')[1].trigger('change')
    await w.find('[data-testid="bulk-delete"]').trigger('click')
    sales.list.mockClear()
    await w.find('[data-testid="bulk-ok"]').trigger('click')
    await flushPromises()
    expect(sales.delete).toHaveBeenCalledTimes(1)
    expect(sales.delete).toHaveBeenCalledWith('d2')
    expect(sales.list).toHaveBeenCalled()
    expect(w.emitted('changed')).toBeTruthy()
  })

  it('clicking a deal opens its dialog with its stage rule', async () => {
    sales.list.mockReturnValue(ok({ opportunities: [deal('d3', { stage_id: 's2' })], total: 1, has_more: false }))
    const w = mountIt()
    await flushPromises()
    await w.find('[data-testid="open-deal"]').trigger('click')
    expect(w.find('[data-testid="dialog"]').text()).toBe('d3|true')
    // I-2: and its CRM stage by name (renamed or new stages too), not the legacy enum.
    expect(w.find('[data-testid="dialog"]').attributes('data-stage-name')).toBe('Orçamento')
  })

  // Foco 3: a link to a converted deal opens its dialog on the Lista too, and the URL is left clean.
  it('opens ?opportunity=<id> of a converted deal in the dialog and cleans the URL', async () => {
    state.route = reactive({ query: { view: 'list', opportunity: 'won1' } as Record<string, string> })
    sales.get.mockReturnValue(ok(deal('won1', { status: 'convertida', stage_id: 's2' })))
    const w = mountIt()
    await flushPromises()
    expect(sales.get).toHaveBeenCalledWith('won1')
    expect(replace).toHaveBeenCalledWith({ query: { view: 'list' } })
    expect(w.find('[data-testid="dialog"]').text()).toBe('won1|true')
  })

  it('D1: closed deals show quantity, realized, conversion source, closing date and the loss reason with its note', async () => {
    sales.list.mockReturnValue(ok({ opportunities: [
      deal('w', { status: 'convertida', estimated_quantity: 30, unit_of_measure: 'UN', realized_value: 4800, realized_quantity: 28, conversion_source: 'xprocess', converted_at: '2026-12-05T15:00:00Z' }),
      deal('l', { status: 'perdida', loss_reason: 'cliente_desistiu', loss_notes: 'Perdeu o interesse', lost_at: '2026-12-06T15:00:00Z' }),
      deal('c', { status: 'cancelada', cancelled_at: '2026-12-07T15:00:00Z' }),
      deal('w2', { status: 'convertida', converted_at: '2026-12-05T15:00:00Z' }),
      deal('o'),
    ], total: 5, has_more: false }))
    const w = mountIt()
    await flushPromises()
    const rows = w.findAll('[data-testid="row"]')
    const cell = (r: number, col: string) => rows[r].find(`[data-col="${col}"]`).text().replace(/\s+/g, ' ').trim()
    expect(cell(0, 'quantity')).toBe('30 UN')
    expect(cell(0, 'realized')).toBe('R$ 4.800,00 · 28 UN')
    expect(cell(0, 'conversion_source')).toBe(pt.sales.conversionSourceXProcess)
    expect(cell(0, 'closed_at')).toBe(formatDate('2026-12-05T15:00:00Z'))
    expect(cell(1, 'closed_at')).toBe(formatDate('2026-12-06T15:00:00Z'))
    expect(cell(1, 'loss_reason')).toContain(pt.sales.lossReasonClienteDesistiu)
    expect(cell(1, 'loss_reason')).toContain('Perdeu o interesse')
    expect(cell(1, 'realized')).toBe('—')
    expect(cell(2, 'closed_at')).toBe(formatDate('2026-12-07T15:00:00Z'))
    expect(cell(3, 'realized')).toBe('—') // converted, nothing realized yet: as on the Central
    expect(cell(4, 'closed_at')).toBe('—')
    expect(cell(4, 'loss_reason')).toBe('—')
    expect(cell(4, 'conversion_source')).toBe('—')
  })

  describe('Exportar PDF', () => {
    const pdf = () => Promise.resolve({ data: new Blob(['%PDF-']), headers: { 'content-disposition': 'attachment; filename="negocios-perdidos-20261209-1000.pdf"' } })
    let clicked: string[]
    beforeEach(() => {
      sales.report.mockReset()
      toastMock.error.mockReset()
      clicked = []
      URL.createObjectURL = vi.fn(() => 'blob:x')
      URL.revokeObjectURL = vi.fn()
      vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) { clicked.push(this.download) })
    })

    it('asks the server for every deal of the selection and the screen filters, without the page, and downloads the file', async () => {
      sales.report.mockReturnValue(pdf())
      const w = mountIt({ filters: { unit_id: 'u1', task_overdue: 'true' } })
      await flushPromises()
      w.findComponent(Select).vm.$emit('update:modelValue', 'perdida')
      await flushPromises()
      await w.get('[data-testid="export-pdf"]').trigger('click')
      await flushPromises()
      expect(sales.report).toHaveBeenCalledWith({ unit_id: 'u1', task_overdue: 'true', status: 'perdida' })
      expect(clicked).toEqual(['negocios-perdidos-20261209-1000.pdf'])
    })

    it('a stage exports the open deals of that stage', async () => {
      sales.report.mockReturnValue(pdf())
      const w = mountIt()
      await flushPromises()
      w.findComponent(Select).vm.$emit('update:modelValue', 's2')
      await flushPromises()
      await w.get('[data-testid="export-pdf"]').trigger('click')
      await flushPromises()
      expect(sales.report).toHaveBeenCalledWith({ unit_id: 'u1', stage_id: 's2', status: 'aberta' })
    })

    it('past the limit it asks to narrow the filters', async () => {
      sales.report.mockRejectedValue({ response: { status: 413 } })
      const w = mountIt()
      await flushPromises()
      await w.get('[data-testid="export-pdf"]').trigger('click')
      await flushPromises()
      expect(toastMock.error).toHaveBeenCalledWith(pt.crmDeals.exportTooLarge)
      expect(clicked).toEqual([])
    })

    it('the button is disabled while the report is generated', async () => {
      let resolve!: (v: unknown) => void
      sales.report.mockReturnValue(new Promise(r => { resolve = r }))
      const w = mountIt()
      await flushPromises()
      await w.get('[data-testid="export-pdf"]').trigger('click')
      expect(w.get('[data-testid="export-pdf"]').attributes('disabled')).toBeDefined()
      await w.get('[data-testid="export-pdf"]').trigger('click')
      expect(sales.report).toHaveBeenCalledTimes(1)
      resolve({ data: new Blob(), headers: {} })
      await flushPromises()
      expect(w.get('[data-testid="export-pdf"]').attributes('disabled')).toBeUndefined()
    })
  })

  it('with a search and nothing found, the empty title names the term; without one, the usual text', async () => {
    sales.list.mockReturnValue(ok({ opportunities: [], total: 0 }))
    const w = mountIt({ filters: { q: 'xyz' } })
    await flushPromises()
    expect(w.find('[data-testid="table"]').attributes('data-empty-title')).toBe("Nenhum negócio encontrado para 'xyz'")
    await w.setProps({ filters: {} })
    await flushPromises()
    expect(w.find('[data-testid="table"]').attributes('data-empty-title')).toBe('Nenhum negócio encontrado')
  })
})
