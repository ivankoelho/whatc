// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'

// Consolidation T9: the Central de Vendas is retired. Its old links land on CRM › Painel or Negócios; every query
// parameter passes through (store, seller, quick filters, unknown ones) except tab, which becomes the destination.
const stub = { default: { render: () => null } }
vi.mock('@/components/layout/AppLayout.vue', () => stub)
vi.mock('@/views/auth/LoginView.vue', () => stub)
vi.mock('@/views/crm/DealsView.vue', () => stub)
vi.mock('@/views/crm/CrmPanelView.vue', () => stub)
vi.mock('@/views/dashboard/DashboardView.vue', () => stub)

import { useAuthStore } from '@/stores/auth'
import router from './index'

function login(permissions: Array<[string, string]>) {
  useAuthStore().user = {
    id: 'u1',
    email: 'u1@example.com',
    full_name: 'U One',
    is_super_admin: false,
    role: { permissions: permissions.map(([resource, action]) => ({ resource, action })) },
  } as never
}

beforeEach(async () => {
  setActivePinia(createPinia())
  localStorage.clear()
  login([['sales_opportunities', 'read']])
  await router.push('/crm/painel') // a neutral start, so every case is a real navigation
})

const kept = { unit_id: 'u1', task_overdue: 'true', foo: 'bar' }
async function landing(url: string) {
  await router.push(url)
  const { path, query } = router.currentRoute.value
  return { path, query }
}

describe('Central de Vendas redirects', () => {
  it.each([
    ['?tab=dashboard', '/crm/painel', {}],
    ['?tab=board', '/crm/deals', {}],
    ['', '/crm/deals', {}],
    ['?tab=list', '/crm/deals', { view: 'list' }],
    ['?tab=dashboard&opportunity=123', '/crm/deals', { opportunity: '123' }],
    ['?tab=list&opportunity=123', '/crm/deals', { view: 'list', opportunity: '123' }],
    ['?tab=board&opportunity=123', '/crm/deals', { opportunity: '123' }],
    ['?opportunity=123', '/crm/deals', { opportunity: '123' }],
  ])('/sales/operation%s → %s, keeping store, quick filter and unknown parameters', async (q, path, extra) => {
    const sep = q ? '&' : '?'
    const got = await landing(`/sales/operation${q}${sep}unit_id=u1&task_overdue=true&foo=bar`)
    expect(got).toEqual({ path, query: { ...kept, ...extra } })
  })

  it('/sales/dashboard → /crm/painel, keeping its parameters', async () => {
    expect(await landing('/sales/dashboard?unit_id=u1')).toEqual({ path: '/crm/painel', query: { unit_id: 'u1' } })
  })

  it('a bare /sales/operation link lands on Negócios', async () => {
    expect(await landing('/sales/operation')).toEqual({ path: '/crm/deals', query: {} })
  })

  it('someone who only reads sales lands on Negócios when the app picks their first screen', async () => {
    login([['sales_opportunities', 'read']]) // no analytics: "/" is not theirs
    await router.push('/')
    expect(router.currentRoute.value.path).toBe('/crm/deals')
  })
})
