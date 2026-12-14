<script setup lang="ts">
import { ref, computed, watch, onMounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { toast } from 'vue-sonner'
import { Button } from '@/components/ui/button'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import { Checkbox } from '@/components/ui/checkbox'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import { PageHeader, DateRangePicker } from '@/components/shared'
import { LayoutDashboard, Store, UserRound, X, GitBranch, ListFilter, Info } from 'lucide-vue-next'
import { Bar, Line } from '@/lib/charts'
import { useDateRange } from '@/composables/useDateRange'
import { useCrmDealFilters, useLatest, QUICK_FILTERS } from '@/composables/useCrmDealFilters'
import { crmService, salesOpportunitiesService, salesFeaturesService } from '@/services/api'
import type { CRMPipeline, SalesSummary } from '@/services/api'
import { getErrorMessage } from '@/lib/api-utils'
import { formatCurrency } from '@/lib/currency'

// CRM › Painel: the managerial view of one pipeline. Every number comes from the summary endpoint, with the same
// scope and filters as Negócios (Quadro and Lista); nothing is computed here beyond laying it out.
// ponytail: the pipeline selector and the filter controls repeat DealsView's; extract them if a third screen needs them.
const { t } = useI18n()
const route = useRoute()
const router = useRouter()

const pipelines = ref<CRMPipeline[]>([])
const pipelinesFailed = ref(false)
const pipeline = computed(() => pipelines.value.find(p => p.id === route.query.pipeline) ?? null)
async function fetchPipelines() {
  pipelinesFailed.value = false
  try {
    const { data } = await crmService.pipelines()
    pipelines.value = data.data.pipelines
  } catch {
    pipelinesFailed.value = true
  }
}
watch([pipelines, () => route.query.pipeline], () => {
  if (!pipelines.value.length || pipeline.value) return
  const fallback = pipelines.value.find(p => p.is_default) ?? pipelines.value[0]
  router.replace({ query: { ...route.query, pipeline: fallback.id } })
})
function choosePipeline(id: unknown) {
  if (typeof id === 'string') router.replace({ query: { ...route.query, pipeline: id } })
}

const { unitFilter, sellerFilter, quick, toggleQuick, filterParams, activeQuickCount, clearQuickFilters, scopeInfo } = useCrmDealFilters()
const latest = useLatest()
const { selectedRange, customDateRange, isDatePickerOpen, dateRange, formatDateRangeDisplay, applyCustomRange: applyRangeBase } =
  useDateRange({ storageKey: 'crm_panel' })

// The series' grain follows the period: up to 31 days by day, up to 6 months by week, then by month (the server
// takes at most 36 months; beyond that no series is asked and the panel says so).
type Interval = 'day' | 'week' | 'month'
function seriesInterval(from: string, to: string): Interval | null {
  const [fy, fm, fd] = from.split('-').map(Number)
  const [ty, tm, td] = to.split('-').map(Number)
  const f = Date.UTC(fy, fm - 1, fd)
  const e = Date.UTC(ty, tm - 1, td)
  if ((e - f) / 86_400_000 + 1 <= 31) return 'day'
  if (e < Date.UTC(fy, fm - 1 + 6, fd)) return 'week'
  return (ty - fy) * 12 + (tm - fm) + 1 <= 36 ? 'month' : null
}
const interval = computed(() => seriesInterval(dateRange.value.from, dateRange.value.to))

const slaFeature = ref(false)
salesFeaturesService.get().then(r => { slaFeature.value = r.data.data.sla }).catch(() => {})

const summary = ref<SalesSummary | null>(null)
async function fetchSummary() {
  if (!pipeline.value) return
  const { from, to } = dateRange.value
  const params: Record<string, string> = { ...filterParams.value, pipeline_id: pipeline.value.id, from, to }
  if (interval.value) params.interval = interval.value
  try {
    const res = await latest('summary', salesOpportunitiesService.summary(params))
    if (res) summary.value = res.data.data
  } catch (e) {
    toast.error(getErrorMessage(e, t('crmPanel.loadFailed')))
  }
}
function applyCustomRange() {
  applyRangeBase()
  fetchSummary()
}
watch([pipeline, filterParams, selectedRange], fetchSummary)

const showSLA = computed(() => slaFeature.value && summary.value?.sla_overdue !== undefined)

const cards = computed(() => {
  const s = summary.value
  const done = s?.conciliados ?? 0
  return [
    { key: 'open', label: t('crmPanel.open'), when: t('crmPanel.now'), value: String(s?.abertas ?? 0), detail: formatCurrency(s?.valor_prospecto ?? 0) },
    { key: 'converted', label: t('crmPanel.convertedValue'), when: t('crmPanel.inPeriod'), value: formatCurrency(s?.valor_convertido ?? 0),
      detail: t('crmPanel.convertedCount', { count: s?.convertida ?? 0 }) },
    { key: 'lost', label: t('crmPanel.lostValue'), when: t('crmPanel.inPeriod'), value: formatCurrency(s?.valor_perdido ?? 0),
      detail: t('crmPanel.lostCount', { count: s?.perdida ?? 0 }) },
    { key: 'realized', label: t('crmPanel.realizedValue'), when: t('crmPanel.soFar'), value: formatCurrency(s?.valor_realizado ?? 0),
      detail: t('crmPanel.reconciliation', { done, total: done + (s?.conciliacao_pendente ?? 0) }) },
    { key: 'conversion', label: t('crmPanel.conversionRate'), when: t('crmPanel.inPeriod'), value: `${(s?.conversion_rate ?? 0).toFixed(1)}%`,
      detail: t('crmPanel.conversionDetail', { won: s?.convertida ?? 0, lost: s?.perdida ?? 0 }) },
    // D3: the Central's rule: every deal in scope and filters, any status, whatever the period.
    { key: 'attendances', label: t('sales.statAttendances'), when: '', value: String(s?.total ?? 0), detail: t('crmPanel.attendancesNote') },
    ...(showSLA.value ? [{ key: 'sla', label: t('crmPanel.slaOverdue'), when: t('crmPanel.now'), value: String(s?.sla_overdue ?? 0), detail: '' }] : []),
  ]
})

// By stage: the pipeline's order, every stage (zero when it has no open deal).
const stageRows = computed(() => {
  const totals = Object.fromEntries((summary.value?.stages ?? []).map(s => [s.stage_id, s]))
  return [...(pipeline.value?.stages ?? [])].sort((a, b) => a.position - b.position).map(st => ({
    stage: st, count: totals[st.id]?.count ?? 0, value: totals[st.id]?.value ?? 0, slaOverdue: totals[st.id]?.sla_overdue ?? 0,
  }))
})
const barData = computed(() => ({
  labels: stageRows.value.map(r => r.stage.name),
  datasets: [{ label: t('crmPanel.openDeals'), data: stageRows.value.map(r => r.count), backgroundColor: stageRows.value.map(r => r.stage.color) }],
}))
function openStage(stageId: string) {
  router.push({ path: '/crm/deals', query: { ...route.query, view: 'list', list_filter: stageId } })
}
const barOptions = computed(() => ({
  responsive: true,
  maintainAspectRatio: false,
  plugins: { legend: { display: false } },
  scales: { y: { beginAtZero: true, ticks: { precision: 0 } } },
  onClick: (_e: unknown, els: { index: number }[]) => { if (els.length) openStage(stageRows.value[els[0].index].stage.id) },
}))

// Evolution: one point per day/week/month; the clipped first/last points are labelled partial.
function pointLabel(p: { start: string; end: string; partial: boolean }) {
  const dm = (d: string) => `${d.slice(8, 10)}/${d.slice(5, 7)}`
  const base = interval.value === 'month' ? `${p.start.slice(5, 7)}/${p.start.slice(0, 4)}`
    : interval.value === 'week' ? `${dm(p.start)}–${dm(p.end)}` : dm(p.start)
  return p.partial ? `${base} (${t('crmPanel.partial')})` : base
}
const lineData = computed(() => {
  const pts = summary.value?.series ?? []
  return {
    labels: pts.map(pointLabel),
    datasets: [
      { label: t('crmPanel.opened'), data: pts.map(p => p.opened), borderColor: '#3b82f6', backgroundColor: '#3b82f6' },
      { label: t('crmPanel.converted'), data: pts.map(p => p.converted), borderColor: '#10b981', backgroundColor: '#10b981' },
      { label: t('crmPanel.lost'), data: pts.map(p => p.lost), borderColor: '#ef4444', backgroundColor: '#ef4444' },
    ],
  }
})
const lineOptions = { responsive: true, maintainAspectRatio: false, scales: { y: { beginAtZero: true, ticks: { precision: 0 } } } }
const hasPartial = computed(() => (summary.value?.series ?? []).some(p => p.partial))

onMounted(fetchPipelines)
</script>

<template>
  <div class="flex h-full min-h-0 min-w-0 flex-col bg-[#0a0a0b] light:bg-gray-50">
    <PageHeader :title="$t('crmPanel.title')" :description="$t('sales.scope_' + scopeInfo.scope)" :icon="LayoutDashboard" icon-gradient="bg-gradient-to-br from-emerald-500 to-teal-600 shadow-emerald-500/20">
      <template #actions>
        <div class="flex flex-wrap items-center justify-end gap-1.5 max-md:justify-start" role="group" :aria-label="$t('sales.filtersLabel')">
          <Select v-if="pipelines.length" :model-value="pipeline?.id" @update:model-value="choosePipeline">
            <SelectTrigger class="h-8 w-auto max-w-48 gap-1 px-2.5 text-xs" :aria-label="$t('crmDeals.pipeline')">
              <GitBranch class="mr-1.5 h-3.5 w-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem v-for="p in pipelines" :key="p.id" :value="p.id">{{ p.name }}</SelectItem>
            </SelectContent>
          </Select>
          <template v-if="scopeInfo.scope !== 'own'">
            <Select v-if="scopeInfo.units.length" v-model="unitFilter">
              <SelectTrigger class="h-8 w-auto max-w-48 gap-1 px-2.5 text-xs" :aria-label="$t('sales.filterStore')">
                <Store class="mr-1.5 h-3.5 w-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">{{ $t('sales.allStores') }}</SelectItem>
                <SelectItem v-for="u in scopeInfo.units" :key="u.id" :value="u.id">{{ u.name }}</SelectItem>
              </SelectContent>
            </Select>
            <Select v-model="sellerFilter">
              <SelectTrigger class="h-8 w-auto max-w-48 gap-1 px-2.5 text-xs" :aria-label="$t('sales.filterSeller')">
                <UserRound class="mr-1.5 h-3.5 w-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">{{ $t('sales.allSellers') }}</SelectItem>
                <SelectItem v-for="s in scopeInfo.sellers" :key="s.id" :value="s.id">{{ s.name }}</SelectItem>
              </SelectContent>
            </Select>
          </template>
          <!-- The shared picker has two roots: its buttons are compacted from here, the component stays as is. -->
          <div class="flex items-center gap-1.5 [&_button]:h-8 [&_button]:text-xs">
            <DateRangePicker
              v-model:selected-range="selectedRange"
              v-model:custom-date-range="customDateRange"
              v-model:is-date-picker-open="isDatePickerOpen"
              :format-date-range-display="formatDateRangeDisplay"
              @apply-custom="applyCustomRange"
            />
          </div>
        </div>
      </template>
    </PageHeader>

    <div class="min-h-0 flex-1 overflow-y-auto px-4 pb-6 pt-3">
      <div v-if="pipelinesFailed" class="p-6 text-center">
        <p class="text-sm text-muted-foreground">{{ $t('crmPanel.loadFailed') }}</p>
        <Button variant="outline" size="sm" class="mt-2" @click="fetchPipelines">{{ $t('common.retryLoad') }}</Button>
      </div>
      <template v-else>
        <!-- Quick filters: the same menu and URL params as Negócios -->
        <Popover>
          <PopoverTrigger as-child>
            <Button
              variant="outline"
              size="sm"
              class="h-7 gap-1.5 text-xs"
              :aria-label="activeQuickCount ? $t('crmDeals.filtersActive', { count: activeQuickCount }) : $t('crmDeals.filters')"
            >
              <ListFilter class="h-3.5 w-3.5" aria-hidden="true" />
              {{ $t('crmDeals.filters') }}
              <span
                v-if="activeQuickCount"
                class="ml-0.5 inline-flex h-4 min-w-4 items-center justify-center rounded-full bg-primary px-1 text-[10px] font-semibold tabular-nums text-primary-foreground"
                aria-hidden="true"
              >{{ activeQuickCount }}</span>
            </Button>
          </PopoverTrigger>
          <PopoverContent align="start" class="w-64 p-3">
            <fieldset>
              <legend class="mb-2 text-xs font-medium text-muted-foreground">{{ $t('crmDeals.filtersQuick') }}</legend>
              <div class="space-y-2">
                <label v-for="k in QUICK_FILTERS" :key="k.key" :for="'panel-quick-' + k.key" class="flex cursor-pointer items-center gap-2 text-sm">
                  <Checkbox :id="'panel-quick-' + k.key" :checked="quick[k.key]" @update:checked="toggleQuick(k.key)" />
                  {{ $t(k.labelKey) }}
                </label>
              </div>
            </fieldset>
            <Button variant="ghost" size="sm" class="mt-3 h-7 w-full justify-center text-xs" :disabled="!activeQuickCount" @click="clearQuickFilters">
              <X class="mr-1 h-3 w-3" aria-hidden="true" />{{ $t('crmDeals.clearFilters') }}
            </Button>
          </PopoverContent>
        </Popover>

        <!-- Cards: each with the period it covers ("agora", "no período", "até agora") -->
        <div class="mt-3 grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-4" data-testid="cards">
          <section v-for="c in cards" :key="c.key" :data-testid="'card-' + c.key" class="rounded-lg border border-border bg-card p-4">
            <h2 class="flex items-baseline justify-between gap-2 text-xs font-medium text-muted-foreground">
              {{ c.label }}<span class="text-[11px] font-normal">{{ c.when }}</span>
            </h2>
            <p class="mt-1 text-2xl font-semibold tabular-nums text-foreground">
              <Skeleton v-if="!summary" class="inline-block h-6 w-20 align-middle" />
              <template v-else>{{ c.value }}</template>
            </p>
            <p v-if="c.detail" class="mt-0.5 text-xs text-muted-foreground">{{ c.detail }}</p>
          </section>
          <section v-if="!slaFeature" data-testid="sla-off" class="flex items-start gap-2 rounded-lg border border-dashed border-border p-4 text-xs text-muted-foreground">
            <Info class="mt-0.5 h-3.5 w-3.5 shrink-0" aria-hidden="true" />{{ $t('crmPanel.slaOff') }}
          </section>
        </div>

        <div class="mt-3 grid grid-cols-1 gap-3 xl:grid-cols-2">
          <!-- By stage: bars in pipeline order and the same numbers as an accessible table -->
          <section class="rounded-lg border border-border bg-card p-4">
            <h2 class="text-sm font-semibold text-foreground">{{ $t('crmPanel.byStage') }} <span class="text-xs font-normal text-muted-foreground">· {{ $t('crmPanel.now') }}</span></h2>
            <div class="mt-3 h-48" aria-hidden="true"><Bar :data="barData" :options="barOptions" /></div>
            <table class="mt-3 w-full text-sm" data-testid="stage-table">
              <thead class="text-xs text-muted-foreground">
                <tr>
                  <th scope="col" class="py-1 text-left font-medium">{{ $t('crmPanel.stage') }}</th>
                  <th scope="col" class="py-1 text-right font-medium">{{ $t('crmPanel.deals') }}</th>
                  <th scope="col" class="py-1 text-right font-medium">{{ $t('crmPanel.value') }}</th>
                  <th v-if="showSLA" scope="col" class="py-1 text-right font-medium">{{ $t('crmPanel.slaOverdue') }}</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="r in stageRows" :key="r.stage.id" class="border-t border-border">
                  <th scope="row" class="py-1.5 text-left font-normal">
                    <button
                      type="button"
                      :data-testid="'stage-link-' + r.stage.id"
                      class="inline-flex items-center gap-2 rounded hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                      :aria-label="$t('crmPanel.openStageList', { stage: r.stage.name })"
                      @click="openStage(r.stage.id)"
                    >
                      <span class="h-2 w-2 shrink-0 rounded-full" :style="{ backgroundColor: r.stage.color }" aria-hidden="true" />{{ r.stage.name }}
                    </button>
                  </th>
                  <td class="py-1.5 text-right tabular-nums">{{ r.count }}</td>
                  <td class="py-1.5 text-right tabular-nums">{{ formatCurrency(r.value) }}</td>
                  <td v-if="showSLA" class="py-1.5 text-right tabular-nums">{{ r.slaOverdue }}</td>
                </tr>
              </tbody>
            </table>
          </section>

          <!-- Evolution: opened / converted / lost per point of the period -->
          <section class="rounded-lg border border-border bg-card p-4">
            <h2 class="text-sm font-semibold text-foreground">{{ $t('crmPanel.evolution') }} <span class="text-xs font-normal text-muted-foreground">· {{ $t('crmPanel.inPeriod') }}</span></h2>
            <p v-if="!interval" data-testid="series-too-long" class="mt-3 text-sm text-muted-foreground">{{ $t('crmPanel.seriesTooLong') }}</p>
            <template v-else>
              <div class="mt-3 h-64"><Line :data="lineData" :options="lineOptions" /></div>
              <p v-if="hasPartial" class="mt-2 text-xs text-muted-foreground">{{ $t('crmPanel.partialNote') }}</p>
            </template>
          </section>
        </div>
      </template>
    </div>
  </div>
</template>
