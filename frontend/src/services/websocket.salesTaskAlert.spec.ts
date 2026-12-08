// @vitest-environment happy-dom
import { describe, expect, it, vi } from 'vitest'

const push = vi.hoisted(() => vi.fn())
vi.mock('@/router', () => ({ default: { push } }))
const warning = vi.hoisted(() => vi.fn())
vi.mock('vue-sonner', () => ({ toast: { warning, success: vi.fn(), error: vi.fn(), info: vi.fn() } }))

import { wsService } from './websocket'

// Consolidation T5: the task-alert toast opens the deal in CRM › Negócios.
describe('sales task alert toast', () => {
  it('"Abrir" goes to /crm/deals with the deal', () => {
    ;(wsService as unknown as { handleSalesTaskAlert: (p: unknown) => void })
      .handleSalesTaskAlert({ alerts: [{ sales_opportunity_id: 'o1', contact_name: 'Ana', task_note: 'Ligar' }] })
    const action = warning.mock.calls[0][1].action as { onClick: () => void }
    action.onClick()
    expect(push).toHaveBeenCalledWith({ path: '/crm/deals', query: { opportunity: 'o1' } })
  })
})
