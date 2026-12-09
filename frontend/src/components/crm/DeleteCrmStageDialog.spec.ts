// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import pt from '@/i18n/locales/pt-BR.json'

const crm = vi.hoisted(() => ({ deleteStage: vi.fn() }))
vi.mock('@/services/api', () => ({ crmService: crm }))

import DeleteCrmStageDialog from './DeleteCrmStageDialog.vue'

const i18n = createI18n({ legacy: false, locale: 'pt-BR', messages: { 'pt-BR': pt } })
const st = (id: string, legacy?: 'potencial' | 'direcionada') => ({ id, pipeline_id: 'p1', name: id, color: '#0ea5e9', position: 0, requires_direcionamento: false, legacy_key: legacy })
const stages = [st('s1', 'potencial'), st('s2'), st('s3', 'direcionada')]
const Plain = { template: '<div><slot /></div>' }
const Fragment = { template: '<slot />' }
const stubs = {
  Dialog: { props: ['open'], template: '<div v-if="open"><slot /></div>' },
  DialogContent: Plain, DialogHeader: Plain, DialogTitle: Plain, DialogDescription: Plain, DialogFooter: Plain,
  Select: { props: ['modelValue'], emits: ['update:modelValue'], template: `<select data-testid="dest" :value="modelValue" @change="$emit('update:modelValue', $event.target.value)"><option value="" /><slot /></select>` },
  SelectTrigger: Fragment, SelectValue: true, SelectContent: Fragment,
  SelectItem: { props: ['value'], template: '<option :value="value"><slot /></option>' },
}

function mountIt(stage: ReturnType<typeof st>, openDeals: number) {
  return mount(DeleteCrmStageDialog, { props: { open: true, stage, stages, openDeals }, global: { plugins: [i18n], stubs } })
}
const options = (w: ReturnType<typeof mountIt>) => w.findAll('option').map(o => o.attributes('value')).filter(Boolean)

describe('DeleteCrmStageDialog', () => {
  beforeEach(() => { crm.deleteStage.mockReset() })

  it('with open deals the destination is required, and the deals go there', async () => {
    crm.deleteStage.mockResolvedValue({ data: { data: { deleted: true, moved_deals: 2 } } })
    const w = mountIt(st('s2'), 2)
    expect(w.find('[data-testid="delete-confirm"]').attributes('disabled')).toBeDefined()
    expect(options(w)).toEqual(['s1', 's3'])
    await w.find('[data-testid="dest"]').setValue('s3')
    await w.find('[data-testid="delete-confirm"]').trigger('click')
    await flushPromises()
    expect(crm.deleteStage).toHaveBeenCalledWith('s2', 's3')
    expect(w.emitted('deleted')).toHaveLength(1)
    expect(w.emitted('update:open')).toEqual([[false]])
  })

  it('a stage standing for a legacy stage needs a destination that stands for none', () => {
    const w = mountIt(st('s1', 'potencial'), 0)
    expect(w.find('[data-testid="delete-confirm"]').attributes('disabled')).toBeDefined()
    expect(options(w)).toEqual(['s2'])
  })

  it('an empty stage is deleted without a destination', async () => {
    crm.deleteStage.mockResolvedValue({ data: { data: { deleted: true, moved_deals: 0 } } })
    const w = mountIt(st('s2'), 0)
    await w.find('[data-testid="delete-confirm"]').trigger('click')
    await flushPromises()
    expect(crm.deleteStage).toHaveBeenCalledWith('s2', undefined)
  })

  it("the API's 409 is shown translated (M5) and the dialog stays open", async () => {
    crm.deleteStage.mockRejectedValue({ isAxiosError: true, response: { status: 409, data: { message: 'The last stage of a pipeline cannot be deleted' } } })
    const w = mountIt(st('s2'), 0)
    await w.find('[data-testid="delete-confirm"]').trigger('click')
    await flushPromises()
    expect(w.find('[data-testid="delete-error"]').text()).toBe(pt.crmDeals.errors.lastStage)
    expect(w.emitted('update:open')).toBeUndefined()
    expect(w.emitted('deleted')).toBeUndefined()
  })

  it('the "stage has deals" 409 keeps the count the server sends; an unknown 409 shows as it came', async () => {
    crm.deleteStage.mockRejectedValue({ isAxiosError: true, response: { status: 409, data: { message: 'The stage has deals; choose a stage to move them to (move_to_stage_id)', data: { deals: 4 } } } })
    let w = mountIt(st('s2'), 0)
    await w.find('[data-testid="delete-confirm"]').trigger('click')
    await flushPromises()
    expect(w.find('[data-testid="delete-error"]').text()).toContain('4')
    expect(w.find('[data-testid="delete-error"]').text()).not.toContain('move_to_stage_id')
    crm.deleteStage.mockRejectedValue({ isAxiosError: true, response: { status: 409, data: { message: 'a new rule' } } })
    w = mountIt(st('s2'), 0)
    await w.find('[data-testid="delete-confirm"]').trigger('click')
    await flushPromises()
    expect(w.find('[data-testid="delete-error"]').text()).toBe('a new rule')
  })
})
