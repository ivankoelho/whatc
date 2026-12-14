// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import pt from '@/i18n/locales/pt-BR.json'

const sales = vi.hoisted(() => ({ create: vi.fn() }))
vi.mock('@/services/api', () => ({ salesOpportunitiesService: sales }))
const toast = vi.hoisted(() => ({ success: vi.fn(), info: vi.fn(), error: vi.fn() }))
vi.mock('vue-sonner', () => ({ toast }))

import CreateSalesOpportunityDialog from './CreateSalesOpportunityDialog.vue'

const i18n = createI18n({ legacy: false, locale: 'pt-BR', messages: { 'pt-BR': pt } })
const Plain = { template: '<div><slot /></div>' }

function mountIt(stageId?: string) {
  return mount(CreateSalesOpportunityDialog, {
    props: { open: true, contactId: 'c1', stageId },
    global: {
      plugins: [i18n],
      stubs: {
        Dialog: Plain, DialogContent: Plain, DialogHeader: Plain, DialogTitle: Plain, DialogDescription: Plain,
        Select: Plain, SelectTrigger: Plain, SelectValue: true, SelectContent: Plain, SelectItem: Plain, MoneyInput: true,
      },
    },
  })
}
const submit = (w: ReturnType<typeof mountIt>) => w.findAll('button').find(b => b.text() === pt.sales.createOpportunity)!.trigger('click')

describe('CreateSalesOpportunityDialog', () => {
  beforeEach(() => {
    sales.create.mockReset()
    toast.success.mockReset()
    toast.info.mockReset()
    toast.error.mockReset()
  })

  it('creates in the given stage (the CRM quick deal)', async () => {
    sales.create.mockResolvedValue({ data: { data: { id: 'd1', opportunity_number: 'OPP-1', existing: false } } })
    const w = mountIt('s2')
    await submit(w)
    await flushPromises()
    expect(sales.create).toHaveBeenCalledWith(expect.objectContaining({ contact_id: 'c1', stage_id: 's2' }))
    expect(toast.success).toHaveBeenCalledWith(pt.sales.opportunityCreated)
    expect(w.emitted('created')?.[0][0]).toMatchObject({ id: 'd1' })
  })

  it('without a stage, sends none (Central and chat as before)', async () => {
    sales.create.mockResolvedValue({ data: { data: { id: 'd1' } } })
    const w = mountIt()
    await submit(w)
    await flushPromises()
    expect(sales.create.mock.calls[0][0].stage_id).toBeUndefined()
  })

  it('says so when the contact already had an open deal', async () => {
    sales.create.mockResolvedValue({ data: { data: { id: 'd7', opportunity_number: 'OPP-7', existing: true } } })
    const w = mountIt('s2')
    await submit(w)
    await flushPromises()
    expect(toast.success).not.toHaveBeenCalled()
    expect(toast.info).toHaveBeenCalledWith('Este contato já tem o negócio OPP-7 em aberto')
    expect(w.emitted('created')?.[0][0]).toMatchObject({ id: 'd7', existing: true })
  })

  it('a 409 (open deal with someone else, M6) says so and opens nothing', async () => {
    sales.create.mockRejectedValue({ isAxiosError: true, response: { status: 409, data: { message: 'This contact already has an open deal' } } })
    const w = mountIt('s2')
    await submit(w)
    await flushPromises()
    expect(toast.error).toHaveBeenCalledWith(pt.sales.opportunityExistsOtherOwner)
    expect(w.emitted('created')).toBeUndefined()
    expect(w.emitted('update:open')).toBeUndefined()
  })
})
