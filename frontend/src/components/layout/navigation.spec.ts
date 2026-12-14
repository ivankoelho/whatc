import { describe, expect, it } from 'vitest'
import { navigationItems } from './navigation'

// Consolidation T5 (C1) and T9: one CRM group — Painel and Negócios (the Central de Vendas was retired) — for
// whoever reads sales opportunities. Ocorrências stays on its own, unchanged.
describe('navigation: CRM group', () => {
  it('CRM holds Painel and Negócios, all under sales_opportunities, and opens on Negócios', () => {
    const crm = navigationItems.find(i => i.name === 'nav.salesOperation')
    expect(crm?.permission).toBe('sales_opportunities')
    expect(crm?.path).toBe('/crm/deals')
    expect(crm?.children?.map(c => [c.name, c.path, c.permission])).toEqual([
      ['nav.crmPanel', '/crm/painel', 'sales_opportunities'],
      ['nav.deals', '/crm/deals', 'sales_opportunities'],
    ])
  })

  it('the phone is a module of its own, for whoever may use it', () => {
    expect(navigationItems.find(i => i.name === 'nav.phone')).toMatchObject({ path: '/phone', permission: 'sip_calls' })
    expect(navigationItems.flatMap(i => i.children ?? []).some(c => c.name === 'nav.phone')).toBe(false)
  })

  it('Ocorrências is unchanged and outside the CRM group', () => {
    const occ = navigationItems.find(i => i.path === '/crm/occurrences')
    expect(occ).toMatchObject({ name: 'nav.crm', permission: 'occurrences' })
    expect(occ?.children).toBeUndefined()
  })
})
