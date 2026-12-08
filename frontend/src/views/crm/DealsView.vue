<script setup lang="ts">
import { ref, computed, watch, onMounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { toast } from 'vue-sonner'
import { Button } from '@/components/ui/button'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import { PageHeader, DateRangePicker, ConfirmDialog } from '@/components/shared'
import { SquareKanban, Store, UserRound, X, GitBranch, List } from 'lucide-vue-next'
import { useDateRange } from '@/composables/useDateRange'
import { useCrmDealFilters, useLatest, QUICK_FILTERS } from '@/composables/useCrmDealFilters'
import { crmService, salesOpportunitiesService } from '@/services/api'
import type { CRMPipeline, SalesOpportunity, SalesSummary } from '@/services/api'
import { getErrorMessage } from '@/lib/api-utils'
import { formatCurrency } from '@/lib/currency'
import CrmPipelineBoard from '@/components/crm/CrmPipelineBoard.vue'
import CrmDealsList from '@/components/crm/CrmDealsList.vue'
import LoseSalesOpportunityDialog from '@/components/sales/LoseSalesOpportunityDialog.vue'

// CRM › Negócios: the pipeline board. The Central de Vendas (/sales/operation) keeps working on the same deals.
const { t } = useI18n()
const route = useRoute()
const router = useRouter()

// Pipelines: the selector lists them all (one today); the chosen one lives in the URL (?pipeline=<id>).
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

// An unknown or missing ?pipeline= falls back to the default (else the first) pipeline, and the URL is corrected.
watch([pipelines, () => route.query.pipeline], () => {
  if (!pipelines.value.length || pipeline.value) return
  const fallback = pipelines.value.find(p => p.is_default) ?? pipelines.value[0]
  router.replace({ query: { ...route.query, pipeline: fallback.id } })
})

function choosePipeline(id: unknown) {
  if (typeof id === 'string') router.replace({ query: { ...route.query, pipeline: id } })
}

// Filters: the same ones as the Central (store/seller for supervisors; quick filters for everyone), kept in the URL.
// The server applies them identically to the cards, the column totals and the indicators.
const { unitFilter, sellerFilter, quick, toggleQuick, filterParams, hasFilters, clearFilters, scopeInfo } = useCrmDealFilters()
const latest = useLatest()

// Quadro (open deals by stage) or Lista (every deal, closed ones included), in the URL as ?view=board|list.
const view = computed(() => (route.query.view === 'list' ? 'list' : 'board'))
function setView(v: 'board' | 'list') {
  const { page: _, ...rest } = route.query
  router.replace({ query: { ...rest, view: v } })
}

// Indicators of the selected pipeline: open deals and their value are "now"; the conversion is over the period.
const { selectedRange, customDateRange, isDatePickerOpen, dateRange, formatDateRangeDisplay, applyCustomRange: applyRangeBase } =
  useDateRange({ storageKey: 'crm_deals' })
const summary = ref<SalesSummary | null>(null)
const stageTotals = computed(() => Object.fromEntries((summary.value?.stages ?? []).map(s => [s.stage_id, s])))

async function fetchSummary() {
  if (!pipeline.value) return
  try {
    const { from, to } = dateRange.value
    const res = await latest('summary', salesOpportunitiesService.summary({ ...filterParams.value, from, to, pipeline_id: pipeline.value.id }))
    if (res) summary.value = res.data.data
  } catch (e) {
    toast.error(getErrorMessage(e, t('crmDeals.loadFailed')))
  }
}
function applyCustomRange() {
  applyRangeBase()
  fetchSummary()
}
watch([pipeline, filterParams, selectedRange], fetchSummary)

const indicators = computed(() => {
  const s = summary.value
  return [
    { key: 'open', label: t('crmDeals.indicatorOpen'), value: String(s?.abertas ?? 0) },
    { key: 'value', label: t('crmDeals.indicatorValue'), value: formatCurrency(s?.valor_prospecto ?? 0) },
    { key: 'conversion', label: t('crmDeals.indicatorConversion'), value: `${(s?.conversion_rate ?? 0).toFixed(1)}%` },
  ]
})

// Won/lost (dropped on Ganho/Perdido, or from the card popup): nothing changes until it is confirmed. Ganho asks
// first; Perdido opens the loss dialog (reason). Cancelling either leaves the deal where and as it was.
const boardRef = ref<InstanceType<typeof CrmPipelineBoard> | null>(null)
const listRef = ref<InstanceType<typeof CrmDealsList> | null>(null)
function refreshAll() {
  boardRef.value?.refresh()
  listRef.value?.refresh()
  fetchSummary()
}
const convertTarget = ref<SalesOpportunity | null>(null)
const convertDialogOpen = ref(false)
const converting = ref(false)
function handleConvert(o: SalesOpportunity) {
  convertTarget.value = o
  convertDialogOpen.value = true
}
async function confirmConvert() {
  const o = convertTarget.value
  if (!o) return
  converting.value = true
  try {
    await salesOpportunitiesService.convert(o.id)
    toast.success(t('sales.conversionRecorded'))
    convertDialogOpen.value = false
    refreshAll()
  } catch (e) {
    toast.error(getErrorMessage(e, t('sales.conversionFailed')))
  } finally {
    converting.value = false
  }
}
const loseDialogOpen = ref(false)
const loseTarget = ref<SalesOpportunity | null>(null)
function handleLose(o: SalesOpportunity) {
  loseTarget.value = o
  loseDialogOpen.value = true
}

onMounted(async () => {
  await fetchPipelines()
})
</script>

<template>
  <div class="flex h-full min-h-0 min-w-0 flex-col bg-[#0a0a0b] light:bg-gray-50">
    <PageHeader :title="$t('crmDeals.title')" :description="$t('sales.scope_' + scopeInfo.scope)" :icon="SquareKanban" icon-gradient="bg-gradient-to-br from-emerald-500 to-teal-600 shadow-emerald-500/20">
      <template #actions>
        <div class="flex flex-wrap items-center justify-end gap-2" role="group" :aria-label="$t('sales.filtersLabel')">
          <Select v-if="pipelines.length" :model-value="pipeline?.id" @update:model-value="choosePipeline">
            <SelectTrigger class="h-9 w-48 text-[13px]" :aria-label="$t('crmDeals.pipeline')" data-testid="pipeline-select">
              <GitBranch class="mr-1.5 h-3.5 w-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem v-for="p in pipelines" :key="p.id" :value="p.id">{{ p.name }}</SelectItem>
            </SelectContent>
          </Select>
          <template v-if="scopeInfo.scope !== 'own'">
            <Select v-if="scopeInfo.units.length" v-model="unitFilter">
              <SelectTrigger class="h-9 w-44 text-[13px]" :aria-label="$t('sales.filterStore')">
                <Store class="mr-1.5 h-3.5 w-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">{{ $t('sales.allStores') }}</SelectItem>
                <SelectItem v-for="u in scopeInfo.units" :key="u.id" :value="u.id">{{ u.name }}</SelectItem>
              </SelectContent>
            </Select>
            <Select v-model="sellerFilter">
              <SelectTrigger class="h-9 w-52 text-[13px]" :aria-label="$t('sales.filterSeller')">
                <UserRound class="mr-1.5 h-3.5 w-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">{{ $t('sales.allSellers') }}</SelectItem>
                <SelectItem v-for="s in scopeInfo.sellers" :key="s.id" :value="s.id">{{ s.name }}</SelectItem>
              </SelectContent>
            </Select>
          </template>
          <DateRangePicker
            v-model:selected-range="selectedRange"
            v-model:custom-date-range="customDateRange"
            v-model:is-date-picker-open="isDatePickerOpen"
            :format-date-range-display="formatDateRangeDisplay"
            @apply-custom="applyCustomRange"
          />
        </div>
      </template>
    </PageHeader>

    <!-- Indicators of the pipeline, and the quick filters -->
    <div class="flex shrink-0 flex-wrap items-center gap-x-6 gap-y-2 px-4 pt-3">
      <div class="inline-flex rounded-md border border-border bg-card p-0.5" role="group" :aria-label="$t('crmDeals.viewLabel')">
        <button
          v-for="v in (['board', 'list'] as const)"
          :key="v"
          type="button"
          :data-testid="'view-' + v"
          :aria-pressed="view === v"
          class="inline-flex items-center gap-1.5 rounded px-2.5 py-1 text-xs font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
          :class="view === v ? 'bg-primary text-primary-foreground' : 'text-muted-foreground hover:text-foreground'"
          @click="setView(v)"
        >
          <component :is="v === 'board' ? SquareKanban : List" class="h-3.5 w-3.5" aria-hidden="true" />
          {{ $t(v === 'board' ? 'crmDeals.viewBoard' : 'crmDeals.viewList') }}
        </button>
      </div>
      <dl class="flex flex-wrap items-baseline gap-x-6 gap-y-1" data-testid="deal-indicators">
        <div v-for="k in indicators" :key="k.key" class="flex items-baseline gap-2">
          <dt class="text-xs text-muted-foreground">{{ k.label }}</dt>
          <dd class="text-base font-semibold tabular-nums text-foreground">
            <Skeleton v-if="!summary" class="inline-block h-4 w-12 align-middle" />
            <template v-else>{{ k.value }}</template>
          </dd>
        </div>
      </dl>
      <div class="ml-auto flex flex-wrap items-center gap-2" role="group" :aria-label="$t('sales.quickFilters')">
        <button
          v-for="k in QUICK_FILTERS"
          :key="k.key"
          type="button"
          :aria-pressed="quick[k.key]"
          class="rounded-full border px-3 py-1 text-xs font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
          :class="quick[k.key] ? 'border-primary bg-primary text-primary-foreground' : 'border-border bg-card text-muted-foreground hover:text-foreground'"
          @click="toggleQuick(k.key)"
        >{{ $t(k.labelKey) }}</button>
        <Button v-if="hasFilters" variant="ghost" size="sm" class="h-7 text-xs" @click="clearFilters">
          <X class="mr-1 h-3 w-3" aria-hidden="true" />{{ $t('common.clear') }}
        </Button>
      </div>
    </div>

    <div class="min-h-0 flex-1">
      <div v-if="pipelinesFailed" class="p-6 text-center">
        <p class="text-sm text-muted-foreground">{{ $t('crmDeals.loadFailed') }}</p>
        <Button variant="outline" size="sm" class="mt-2" @click="fetchPipelines">{{ $t('common.retryLoad') }}</Button>
      </div>
      <CrmDealsList
        v-else-if="pipeline && view === 'list'"
        ref="listRef"
        :key="'list-' + pipeline.id"
        :pipeline="pipeline"
        :filters="filterParams"
        @convert="handleConvert"
        @lose="handleLose"
        @changed="fetchSummary"
      />
      <CrmPipelineBoard
        v-else-if="pipeline"
        ref="boardRef"
        :key="pipeline.id"
        :pipeline="pipeline"
        :filters="filterParams"
        :stage-totals="stageTotals"
        @convert="handleConvert"
        @lose="handleLose"
        @changed="fetchSummary"
        @reload="fetchPipelines"
      />
    </div>

    <ConfirmDialog
      v-model:open="convertDialogOpen"
      :title="$t('crmDeals.confirmWonTitle')"
      :description="$t('crmDeals.confirmWonDescription', { name: convertTarget?.contact?.profile_name || convertTarget?.contact?.phone_number || convertTarget?.opportunity_number || '' })"
      :confirm-label="$t('crmDeals.confirmWon')"
      :cancel-label="$t('common.cancel')"
      :is-submitting="converting"
      @confirm="confirmConvert"
    />
    <LoseSalesOpportunityDialog v-model:open="loseDialogOpen" :opportunity="loseTarget" @lost="refreshAll" />
  </div>
</template>
