import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { salesOpportunitiesService } from '@/services/api'
import type { SalesOpportunity, SalesScopeInfo } from '@/services/api'

/**
 * ?opportunity=<id> (bell, toast and old links) opens that deal whatever its situation — open, converted or lost —
 * and leaves the URL clean. Used by Negócios' Quadro and Lista, whichever is on screen.
 */
export function useOpportunityFromQuery(open: (o: SalesOpportunity) => void, onError: (e: unknown) => void) {
  const route = useRoute()
  const router = useRouter()
  watch(() => route.query.opportunity, async (id) => {
    if (typeof id !== 'string' || !id) return
    const { opportunity: _, ...rest } = route.query
    router.replace({ query: rest })
    try {
      open((await salesOpportunitiesService.get(id)).data.data)
    } catch (e) {
      onError(e)
    }
  }, { immediate: true })
}

/**
 * Drops responses that a newer call of the same key already superseded: the returned promise resolves to
 * undefined (or swallows the error) when another call with that key started after this one. Keys are independent:
 * `summary`, `column:<stage_id>`, `list`, `series`.
 */
export function useLatest() {
  const seq = new Map<string, number>()
  return async function latest<T>(key: string, p: Promise<T>): Promise<T | undefined> {
    const n = (seq.get(key) ?? 0) + 1
    seq.set(key, n)
    try {
      const v = await p
      return seq.get(key) === n ? v : undefined
    } catch (e) {
      if (seq.get(key) !== n) return undefined
      throw e
    }
  }
}

export type QuickKey = 'has_meeting' | 'from_ad' | 'ai' | 'unassigned' | 'task_overdue'
export const QUICK_FILTERS: { key: QuickKey; labelKey: string }[] = [
  { key: 'has_meeting', labelKey: 'sales.quickHasMeeting' },
  { key: 'from_ad', labelKey: 'sales.quickFromAd' },
  { key: 'ai', labelKey: 'sales.quickAI' },
  { key: 'unassigned', labelKey: 'sales.quickUnassigned' },
  { key: 'task_overdue', labelKey: 'sales.quickTaskOverdue' },
]

/**
 * CRM deal filters (the same names as the Central de Vendas: store, seller, quick filters, plus the search), kept in the URL so a
 * reload or a shared link restores them. Any filter change drops `page`, so a paged list goes back to page 1.
 */
export function useCrmDealFilters() {
  const route = useRoute()
  const router = useRouter()

  const q = (k: string) => (typeof route.query[k] === 'string' ? (route.query[k] as string) : '')
  function setParams(changes: Record<string, string | null>) {
    const query: Record<string, unknown> = { ...route.query }
    delete query.page
    for (const [k, v] of Object.entries(changes)) {
      if (v) query[k] = v
      else delete query[k]
    }
    router.replace({ query: query as Record<string, string> })
  }

  const unitFilter = computed({
    get: () => q('unit_id') || 'all',
    set: (v: string) => setParams({ unit_id: v === 'all' ? null : v }),
  })
  const sellerFilter = computed({
    get: () => q('assigned_user_id') || 'all',
    set: (v: string) => setParams({ assigned_user_id: v === 'all' ? null : v }),
  })
  // The Negócios search box (?q=): trimmed; blank removes it.
  const search = computed({
    get: () => q('q'),
    set: (v: string) => setParams({ q: v.trim() || null }),
  })
  const quick = computed(() =>
    Object.fromEntries(QUICK_FILTERS.map(k => [k.key, q(k.key) === 'true'])) as Record<QuickKey, boolean>)
  function toggleQuick(k: QuickKey) {
    setParams({ [k]: quick.value[k] ? null : 'true' })
  }

  // The router swaps the whole query object on every navigation (?opportunity=, ?view=, ?page=): keep the previous
  // object while the filters are the same, so watchers on filterParams only fire when a filter really changed.
  const filterParams = computed<Record<string, string>>((prev) => {
    const p: Record<string, string> = {}
    if (sellerFilter.value !== 'all') p.assigned_user_id = sellerFilter.value
    if (unitFilter.value !== 'all') p.unit_id = unitFilter.value
    for (const k of QUICK_FILTERS) if (quick.value[k.key]) p[k.key] = 'true'
    if (search.value.trim()) p.q = search.value.trim()
    return prev && JSON.stringify(prev) === JSON.stringify(p) ? prev : p
  })
  // "Limpar filtros" in the Filtros menu: only the quick filters; store and seller have their own selectors.
  const activeQuickCount = computed(() => QUICK_FILTERS.filter(k => quick.value[k.key]).length)
  function clearQuickFilters() {
    setParams(Object.fromEntries(QUICK_FILTERS.map(k => [k.key, null])))
  }

  const scopeInfo = ref<SalesScopeInfo>({ scope: 'own', sellers: [], units: [] })
  salesOpportunitiesService.scope().then(r => { scopeInfo.value = r.data.data }).catch(() => {})

  return { unitFilter, sellerFilter, search, quick, toggleQuick, filterParams, activeQuickCount, clearQuickFilters, scopeInfo }
}
