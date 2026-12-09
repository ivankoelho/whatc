// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import pt from '@/i18n/locales/pt-BR.json'

const crm = vi.hoisted(() => ({ updateStage: vi.fn() }))
const features = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('@/services/api', () => ({ crmService: crm, salesFeaturesService: features }))
const toast = vi.hoisted(() => ({ error: vi.fn() }))
vi.mock('vue-sonner', () => ({ toast }))

import CrmStagePopover from './CrmStagePopover.vue'

const i18n = createI18n({ legacy: false, locale: 'pt-BR', messages: { 'pt-BR': pt } })
const ok = (data: unknown) => Promise.resolve({ data: { data } })
const stage = { id: 's1', pipeline_id: 'p1', name: 'Direcionada', color: '#8b5cf6', position: 2, requires_direcionamento: true, sla_days: 3, legacy_key: 'direcionada' as const }

// The popover opens itself on mount, so its fields are loaded as if the pencil had been clicked.
const Popover = { props: ['open'], emits: ['update:open'], template: '<div><slot /></div>', mounted(this: { $emit: (e: string, v: boolean) => void }) { this.$emit('update:open', true) } }
const Plain = { template: '<div><slot /></div>' }

function mountIt(canDelete = true) {
  return mount(CrmStagePopover, {
    props: { stage, canDelete },
    global: { plugins: [i18n], stubs: { Popover, PopoverTrigger: Plain, PopoverContent: Plain } },
  })
}

describe('CrmStagePopover', () => {
  beforeEach(() => {
    crm.updateStage.mockReset()
    features.get.mockReturnValue(ok({ xprocess: false, direcionamento: true, sla: true }))
  })

  it('sends only the fields changed (M3); an empty SLA is sent as null', async () => {
    crm.updateStage.mockReturnValue(ok({ ...stage, sla_days: undefined }))
    const w = mountIt()
    await flushPromises()
    expect((w.find('[data-testid="stage-sla"]').element as HTMLInputElement).value).toBe('3')
    await w.find('[data-testid="stage-color"]').setValue('#10b981')
    await w.find('[data-testid="stage-direcionamento"]').setValue(false)
    await w.find('[data-testid="stage-sla"]').setValue('')
    await w.find('[data-testid="stage-save"]').trigger('click')
    await flushPromises()
    expect(crm.updateStage).toHaveBeenCalledWith('s1', { color: '#10b981', requires_direcionamento: false, sla_days: null })
    expect(w.emitted('saved')).toHaveLength(1)
  })

  it('changing only the colour sends only the colour', async () => {
    crm.updateStage.mockReturnValue(ok({ ...stage, color: '#10b981' }))
    const w = mountIt()
    await flushPromises()
    await w.find('[data-testid="stage-color"]').setValue('#10b981')
    await w.find('[data-testid="stage-save"]').trigger('click')
    await flushPromises()
    expect(crm.updateStage).toHaveBeenCalledWith('s1', { color: '#10b981' })
  })

  it('saving with nothing changed calls nothing', async () => {
    const w = mountIt()
    await flushPromises()
    await w.find('[data-testid="stage-sla"]').setValue('3') // same value retyped
    await w.find('[data-testid="stage-save"]').trigger('click')
    await flushPromises()
    expect(crm.updateStage).not.toHaveBeenCalled()
    expect(w.emitted('saved')).toBeUndefined()
  })

  it("the server's reason is shown translated (M5)", async () => {
    crm.updateStage.mockRejectedValue({ isAxiosError: true, response: { status: 400, data: { message: 'sla_days must be between 1 and 365' } } })
    const w = mountIt()
    await flushPromises()
    await w.find('[data-testid="stage-sla"]').setValue('400')
    await w.find('[data-testid="stage-save"]').trigger('click')
    await flushPromises()
    expect(toast.error).toHaveBeenCalledWith(pt.crmDeals.errors.slaInvalid)
  })

  it('warns when the organization has SLA or direcionamento turned off', async () => {
    let w = mountIt()
    await flushPromises()
    expect(w.find('[data-testid="warn-sla"]').exists()).toBe(false)
    expect(w.find('[data-testid="warn-direcionamento"]').exists()).toBe(false)

    features.get.mockReturnValue(ok({ xprocess: false, direcionamento: false, sla: false }))
    w = mountIt()
    await flushPromises()
    expect(w.find('[data-testid="warn-sla"]').text()).toBe(pt.crmDeals.slaOff)
    expect(w.find('[data-testid="warn-direcionamento"]').text()).toBe(pt.crmDeals.direcionamentoOff)
  })

  it('shows delete only with crm.stages:delete', async () => {
    const w = mountIt(true)
    await flushPromises()
    await w.find('[data-testid="stage-delete"]').trigger('click')
    expect(w.emitted('delete')).toEqual([[stage]])
    const ro = mountIt(false)
    await flushPromises()
    expect(ro.find('[data-testid="stage-delete"]').exists()).toBe(false)
  })
})
