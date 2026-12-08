import { describe, expect, it } from 'vitest'
import { navigationItems } from './navigation'

// Consolidation T5 (C1): one CRM group — Central de Vendas (until T9), Painel, Negócios — for whoever reads sales
// opportunities. Ocorrências stays on its own, unchanged.
describe('navigation: CRM group', () => {
  it('CRM holds Central de Vendas, Painel and Negócios, all under sales_opportunities', () => {
    const crm = navigationItems.find(i => i.name === 'nav.salesOperation')
    expect(crm?.permission).toBe('sales_opportunities')
    expect(crm?.children?.map(c => [c.name, c.path, c.permission])).toEqual([
      ['nav.salesCentral', '/sales/operation', 'sales_opportunities'],
      ['nav.crmPanel', '/crm/painel', 'sales_opportunities'],
      ['nav.deals', '/crm/deals', 'sales_opportunities'],
    ])
  })

  it('Ocorrências is unchanged and outside the CRM group', () => {
    const occ = navigationItems.find(i => i.path === '/crm/occurrences')
    expect(occ).toMatchObject({ name: 'nav.crm', permission: 'occurrences' })
    expect(occ?.children).toBeUndefined()
  })
})
