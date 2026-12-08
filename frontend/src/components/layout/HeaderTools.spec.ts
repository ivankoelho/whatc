// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import pt from '@/i18n/locales/pt-BR.json'

const svc = vi.hoisted(() => ({ list: vi.fn(), markSeen: vi.fn(), dismiss: vi.fn(), dismissAll: vi.fn() }))
const tasks = vi.hoisted(() => ({ list: vi.fn(), markSeen: vi.fn(), markOneSeen: vi.fn(), dismiss: vi.fn(), dismissAll: vi.fn() }))
vi.mock('@/services/api', () => ({ occurrenceAlertsService: svc, salesTaskAlertsService: tasks }))
const push = vi.hoisted(() => vi.fn())
vi.mock('vue-router', () => ({ useRouter: () => ({ push }) }))
const perms = vi.hoisted(() => ({ canRead: true, canSales: true }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ hasPermission: (r: string) => (r === 'sales_opportunities' ? perms.canSales : perms.canRead) }) }))

import HeaderTools from './HeaderTools.vue'

const i18n = createI18n({ legacy: false, locale: 'pt-BR', messages: { 'pt-BR': pt } })
const ok = (data: unknown) => Promise.resolve({ data: { data } })
const alert = (o: object = {}) => ({ id: 'a1', kind: 'assigned', created_at: '2026-11-20T12:00:00Z', occurrence_id: 'o1', protocol_number: '2026-000001',
  title: 'Pneu', contact_name: 'Cliente', what_happened: 'Ocorrência com Caminhão', priority: 'high', opened_at: '2026-11-20T12:00:00Z', ...o })
const taskAlert = (o: object = {}) => ({ id: 't1', created_at: '2026-11-20T23:00:00Z', sales_opportunity_id: 'opp1', opportunity_number: 'OPP-20261208-000001',
  contact_name: 'Cliente Teste', task_at: '2026-11-20T22:59:00Z', task_note: 'Ligar com o orçamento', ...o })
const mounted: ReturnType<typeof mount>[] = []
const mountIt = () => { const w = mount(HeaderTools, { global: { plugins: [i18n] }, attachTo: document.body }); mounted.push(w); return w }

describe('HeaderTools', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] })
    vi.setSystemTime(new Date('2026-11-20T23:38:16Z')) // 20:38:16 in São Paulo (UTC-3)
    Object.values(svc).forEach(f => f.mockReset())
    svc.list.mockReturnValue(ok({ alerts: [alert(), alert({ id: 'a2', seen_at: '2026-11-20T12:30:00Z', what_happened: undefined })], unseen: 1 }))
    svc.dismiss.mockReturnValue(Promise.resolve({}))
    Object.values(tasks).forEach(f => f.mockReset())
    tasks.list.mockReturnValue(ok({ alerts: [], unseen: 0 }))
    tasks.markSeen.mockReturnValue(Promise.resolve({}))
    tasks.markOneSeen.mockReturnValue(Promise.resolve({}))
    svc.markSeen.mockReturnValue(Promise.resolve({}))
    push.mockReset()
    perms.canRead = true
    perms.canSales = true
  })
  afterEach(() => { mounted.splice(0).forEach(w => w.unmount()); vi.useRealTimers(); document.body.innerHTML = '' })

  it('badges only the unseen alerts, not every open protocol', async () => {
    const w = mountIt()
    await flushPromises()
    expect(w.find('[data-testid="bell"]').text()).toBe('1')
  })

  it('hides the bell without occurrences:read nor sales_opportunities:read', async () => {
    perms.canRead = false
    perms.canSales = false
    const w = mountIt()
    await flushPromises()
    expect(w.find('[data-testid="bell"]').exists()).toBe(false)
    expect(svc.list).not.toHaveBeenCalled()
  })

  it('refetches when the server pushes an alert', async () => {
    mountIt()
    await flushPromises()
    svc.list.mockClear()
    window.dispatchEvent(new CustomEvent('occurrence-alert'))
    await flushPromises()
    expect(svc.list).toHaveBeenCalledTimes(1)
  })

  it('lists overdue tasks with the protocols, newest first, and adds their unseen count', async () => {
    tasks.list.mockReturnValue(ok({ alerts: [taskAlert()], unseen: 1 }))
    const w = mountIt()
    await flushPromises()
    expect(w.find('[data-testid="bell"]').text()).toBe('2')
    await w.find('[data-testid="bell"]').trigger('click')
    await flushPromises()
    const rows = document.querySelectorAll('[data-testid="alert"], [data-testid="task-alert"]')
    expect(rows).toHaveLength(3)
    expect(rows[0].getAttribute('data-testid')).toBe('task-alert')
    expect(rows[0].textContent).toContain('Ligar com o orçamento')
    expect(rows[0].textContent).toContain('OPP-20261208-000001')
  })

  it('opens the opportunity from a task alert and marks only that alert seen', async () => {
    tasks.list.mockReturnValue(ok({ alerts: [taskAlert(), taskAlert({ id: 't2', sales_opportunity_id: 'opp2' })], unseen: 2 }))
    const w = mountIt()
    await flushPromises()
    await w.find('[data-testid="bell"]').trigger('click')
    await flushPromises()
    ;(document.querySelector('[data-testid="task-alert"] button') as HTMLButtonElement).click()
    await flushPromises()
    expect(push).toHaveBeenCalledWith({ path: '/sales/operation', query: { tab: 'board', opportunity: 'opp1' } })
    expect(tasks.markOneSeen).toHaveBeenCalledWith('t1')
    expect(tasks.markSeen).not.toHaveBeenCalled()
    expect(svc.markSeen).not.toHaveBeenCalled()
    expect(w.find('[data-testid="bell"]').text()).toBe('2') // 1 protocol + t2 still unseen
  })

  it('opening a protocol alert keeps the previous behaviour: nothing is marked seen', async () => {
    const w = mountIt()
    await flushPromises()
    await w.find('[data-testid="bell"]').trigger('click')
    await flushPromises()
    ;(document.querySelector('[data-testid="alert"] button') as HTMLButtonElement).click()
    await flushPromises()
    expect(push).toHaveBeenCalledWith('/crm/occurrences/o1')
    expect(svc.markSeen).not.toHaveBeenCalled()
    expect(tasks.markOneSeen).not.toHaveBeenCalled()
  })

  it('shows only task alerts to a seller without protocols', async () => {
    perms.canRead = false
    tasks.list.mockReturnValue(ok({ alerts: [taskAlert()], unseen: 1 }))
    const w = mountIt()
    await flushPromises()
    expect(svc.list).not.toHaveBeenCalled()
    expect(w.find('[data-testid="bell"]').text()).toBe('1')
  })

  it('refetches when a task becomes overdue', async () => {
    mountIt()
    await flushPromises()
    tasks.list.mockClear()
    window.dispatchEvent(new CustomEvent('sales-task-alert'))
    await flushPromises()
    expect(tasks.list).toHaveBeenCalledTimes(1)
  })
})
