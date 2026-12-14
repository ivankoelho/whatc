<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { toast } from 'vue-sonner'
import { Trash2, SquareKanban, FileDown } from 'lucide-vue-next'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { Checkbox } from '@/components/ui/checkbox'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { DataTable, DeleteConfirmDialog, type Column } from '@/components/shared'
import { useAuthStore } from '@/stores/auth'
import { useLatest, useOpportunityFromQuery } from '@/composables/useCrmDealFilters'
import { salesOpportunitiesService } from '@/services/api'
import type { CRMPipeline, SalesOpportunity } from '@/services/api'
import { getErrorMessage } from '@/lib/api-utils'
import { formatCurrency } from '@/lib/currency'
import { formatDate } from '@/lib/datetime'
import { formatQuantity } from '@/lib/salesUnits'
import SalesOpportunityDialog from '@/components/sales/SalesOpportunityDialog.vue'

// CRM › Negócios › Lista: every deal of the pipeline, open and closed, paged on the server (50 per page, ordered
// opened_at DESC, id DESC). Page and stage/situation selector live in the URL; any filter change goes back to page 1.
// Known limit (accepted): offset paging, so a deal entering or leaving the filter while someone pages can repeat or
// skip one row; the list reloads the current page after every action to keep that window small.
const props = defineProps<{ pipeline: CRMPipeline; filters: Record<string, string> }>()
const emit = defineEmits<{ changed: []; convert: [o: SalesOpportunity]; lose: [o: SalesOpportunity] }>()

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const authStore = useAuthStore()
const isSuperAdmin = computed(() => authStore.user?.is_super_admin ?? false)
const PAGE_SIZE = 50

const stages = computed(() => [...props.pipeline.stages].sort((a, b) => a.position - b.position))
const CLOSED = [
  { key: 'convertida', labelKey: 'crmDeals.listFilterWon' },
  { key: 'perdida', labelKey: 'crmDeals.listFilterLost' },
  { key: 'cancelada', labelKey: 'crmDeals.listFilterCancelled' },
] as const
const STATUS_LABEL: Record<string, string> = {
  convertida: 'crmDeals.statusConvertida',
  perdida: 'crmDeals.statusPerdida',
  cancelada: 'crmDeals.statusCancelada',
}

function setQuery(changes: Record<string, string | null>) {
  const query: Record<string, unknown> = { ...route.query }
  for (const [k, v] of Object.entries(changes)) {
    if (v) query[k] = v
    else delete query[k]
  }
  router.replace({ query: query as Record<string, string> })
}

const listFilter = computed({
  get: () => (typeof route.query.list_filter === 'string' && route.query.list_filter) || 'all',
  set: (v: string) => setQuery({ list_filter: v === 'all' ? null : v, page: null }),
})
const page = computed(() => {
  const n = Number(route.query.page)
  return Number.isInteger(n) && n > 1 ? n : 1
})
function goToPage(n: number) {
  setQuery({ page: n > 1 ? String(n) : null })
}

function selectorParams(key: string): Record<string, string> {
  if (key === 'all') return {}
  if (CLOSED.some(c => c.key === key)) return { status: key }
  return { stage_id: key, status: 'aberta' }
}

const items = ref<SalesOpportunity[]>([])
const total = ref(0)
const loading = ref(false)
const latest = useLatest()

// Exportar PDF: the server builds the report from the same selection and screen filters, every deal (not
// only this page), scoped to the caller. The file name comes from the server.
const exporting = ref(false)
async function exportPdf() {
  if (exporting.value) return
  exporting.value = true
  try {
    const res = await salesOpportunitiesService.report({ ...props.filters, ...selectorParams(listFilter.value) })
    const cd = (res.headers?.['content-disposition'] as string | undefined) ?? ''
    const url = URL.createObjectURL(res.data as Blob)
    const a = document.createElement('a')
    a.href = url
    a.download = /filename="?([^";]+)"?/.exec(cd)?.[1] ?? 'negocios.pdf'
    document.body.appendChild(a)
    a.click()
    a.remove()
    setTimeout(() => URL.revokeObjectURL(url), 10_000)
  } catch (err) {
    const status = (err as { response?: { status?: number } }).response?.status
    toast.error(t(status === 413 ? 'crmDeals.exportTooLarge' : status === 403 ? 'crmDeals.exportForbidden' : 'crmDeals.exportFailed'))
  } finally {
    exporting.value = false
  }
}

async function load() {
  loading.value = true
  try {
    const res = await latest('list', salesOpportunitiesService.list({
      ...props.filters, page: String(page.value), limit: String(PAGE_SIZE), ...selectorParams(listFilter.value),
    }))
    if (!res) return
    items.value = res.data.data.opportunities
    total.value = res.data.data.total
    loading.value = false
  } catch (e) {
    toast.error(getErrorMessage(e, t('crmDeals.loadFailed')))
    loading.value = false
  }
}

// A change in the screen filters goes back to page 1 (when already there, it just reloads).
watch(() => JSON.stringify(props.filters), () => {
  if (page.value !== 1) goToPage(1)
  else load()
})
watch([() => props.pipeline.id, listFilter, page], load, { immediate: true })

const columns = computed<Column<SalesOpportunity>[]>(() => [
  ...(isSuperAdmin.value ? [{ key: 'select', label: '', width: 'w-10' }] : []),
  { key: 'number', label: t('crmDeals.columnNumber') },
  { key: 'contact', label: t('crmDeals.columnContact') },
  { key: 'stage', label: t('crmDeals.columnStage') },
  { key: 'value', label: t('crmDeals.columnValue') },
  { key: 'seller', label: t('crmDeals.columnSeller') },
  { key: 'opened_at', label: t('crmDeals.columnOpenedAt') },
  // D1: what the Central's list showed for closed deals (all of it comes in each row of the list).
  { key: 'quantity', label: t('sales.columnQuantity') },
  { key: 'realized', label: t('sales.columnRealized') },
  { key: 'conversion_source', label: t('crmDeals.conversionSource') },
  { key: 'closed_at', label: t('sales.columnClosedDate') },
  { key: 'loss_reason', label: t('sales.columnLossReason') },
])
// cliente_desistiu -> sales.lossReasonClienteDesistiu (the keys the lose dialog uses)
const lossReasonKey = (r: string) => 'sales.lossReason' + r.split('_').map(p => p[0].toUpperCase() + p.slice(1)).join('')
const closedAt = (o: SalesOpportunity) => o.status === 'aberta' ? '—' : formatDate(o.converted_at || o.lost_at || o.cancelled_at || o.stage_changed_at)
const stageOf = (id: string) => stages.value.find(s => s.id === id)

// Opening a deal: same dialog as the board, with the stage's direcionamento rule.
const selected = ref<SalesOpportunity | null>(null)
const dialogOpen = ref(false)
function openDeal(o: SalesOpportunity) {
  selected.value = o
  dialogOpen.value = true
}
useOpportunityFromQuery(openDeal, e => toast.error(getErrorMessage(e, t('common.error'))))
function onSaved(updated: SalesOpportunity) {
  selected.value = updated
  load()
  emit('changed')
}

// Bulk delete: super admin only (the backend has the same gate), within the current page.
const selectedIds = ref<Set<string>>(new Set())
watch([listFilter, page, () => JSON.stringify(props.filters)], () => { selectedIds.value = new Set() })
const allSelected = computed(() => items.value.length > 0 && items.value.every(o => selectedIds.value.has(o.id)))
function toggleSelectAll() {
  selectedIds.value = allSelected.value ? new Set() : new Set(items.value.map(o => o.id))
}
function toggleSelect(id: string) {
  const next = new Set(selectedIds.value)
  if (next.has(id)) next.delete(id)
  else next.add(id)
  selectedIds.value = next
}
const bulkOpen = ref(false)
const bulkDeleting = ref(false)
async function confirmBulkDelete() {
  bulkDeleting.value = true
  const ids = Array.from(selectedIds.value)
  try {
    await Promise.all(ids.map(id => salesOpportunitiesService.delete(id)))
    toast.success(t('crmDeals.deleted', { count: ids.length }))
    selectedIds.value = new Set()
  } catch (e) {
    toast.error(getErrorMessage(e, t('crmDeals.deleteFailed')))
  } finally {
    bulkDeleting.value = false
    bulkOpen.value = false
    load()
    emit('changed')
  }
}

defineExpose({ refresh: load })
</script>

<template>
  <div class="flex h-full min-h-0 flex-col gap-3 overflow-auto p-4">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <label v-if="isSuperAdmin" class="flex cursor-pointer select-none items-center gap-2 text-sm" data-testid="select-all">
        <Checkbox :checked="allSelected" @update:checked="toggleSelectAll" />
        {{ $t('crmDeals.selectAll') }}
      </label>
      <div v-else />
      <div class="flex items-center gap-3 max-md:w-full max-md:flex-wrap">
        <Button v-if="isSuperAdmin && selectedIds.size > 0" variant="destructive" size="sm" data-testid="bulk-delete" @click="bulkOpen = true">
          <Trash2 class="mr-2 h-4 w-4" aria-hidden="true" />
          {{ $t('crmDeals.deleteSelected', { count: selectedIds.size }) }}
        </Button>
        <Button variant="outline" size="sm" class="h-9" data-testid="export-pdf" :disabled="exporting" @click="exportPdf">
          <FileDown class="mr-2 h-4 w-4" aria-hidden="true" />
          {{ exporting ? $t('crmDeals.exporting') : $t('crmDeals.exportPdf') }}
        </Button>
        <Select v-model="listFilter">
          <SelectTrigger class="h-9 w-52 text-[13px] max-md:w-auto max-md:min-w-0 max-md:flex-1" :aria-label="$t('crmDeals.listFilterLabel')">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">{{ $t('crmDeals.listFilterAll') }}</SelectItem>
            <SelectItem v-for="s in stages" :key="s.id" :value="s.id">{{ s.name }}</SelectItem>
            <SelectItem v-for="c in CLOSED" :key="c.key" :value="c.key">{{ $t(c.labelKey) }}</SelectItem>
          </SelectContent>
        </Select>
      </div>
    </div>

    <Card>
      <DataTable
        :items="items"
        :columns="columns"
        :is-loading="loading"
        :empty-icon="SquareKanban"
        :empty-title="filters.q ? $t('crmDeals.searchEmpty', { term: filters.q }) : $t('crmDeals.listEmpty')"
        server-pagination
        :current-page="page"
        :total-items="total"
        :page-size="PAGE_SIZE"
        item-name="deals"
        @page-change="goToPage"
      >
        <template #cell-select="{ item }">
          <Checkbox
            :checked="selectedIds.has(item.id)"
            :aria-label="$t('crmDeals.selectDeal', { number: item.opportunity_number })"
            @update:checked="toggleSelect(item.id)"
          />
        </template>
        <template #cell-number="{ item }">
          <button
            type="button"
            data-testid="open-deal"
            class="font-medium text-foreground underline-offset-2 hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring rounded"
            :aria-label="$t('crmDeals.openDeal', { number: item.opportunity_number })"
            @click="openDeal(item)"
          >{{ item.opportunity_number }}</button>
        </template>
        <template #cell-contact="{ item }">
          {{ item.contact?.profile_name || item.contact?.phone_number || '—' }}
        </template>
        <template #cell-stage="{ item }">
          <span v-if="item.status === 'aberta'" class="inline-flex items-center gap-1.5">
            <span class="h-2 w-2 shrink-0 rounded-full" :style="{ backgroundColor: stageOf(item.stage_id)?.color }" aria-hidden="true" />{{ stageOf(item.stage_id)?.name ?? '—' }}
          </span>
          <span v-else class="text-muted-foreground">{{ $t(STATUS_LABEL[item.status]) }}</span>
        </template>
        <template #cell-value="{ item }">
          <span class="tabular-nums">{{ item.estimated_value != null ? formatCurrency(item.estimated_value) : '—' }}</span>
        </template>
        <template #cell-seller="{ item }">
          {{ item.assigned_user?.full_name || '—' }}
        </template>
        <template #cell-opened_at="{ item }">
          {{ formatDate(item.opened_at) }}
        </template>
        <template #cell-quantity="{ item }">
          <span class="tabular-nums">{{ formatQuantity(item.estimated_quantity, item.unit_of_measure) }}</span>
        </template>
        <template #cell-realized="{ item }">
          <span v-if="item.status === 'convertida'" class="tabular-nums">{{ formatCurrency(item.realized_value) }}<template v-if="item.realized_quantity != null"> · {{ formatQuantity(item.realized_quantity, item.unit_of_measure) }}</template></span>
          <span v-else>—</span>
        </template>
        <template #cell-conversion_source="{ item }">
          <span v-if="item.status === 'convertida' && item.conversion_source">{{ $t(item.conversion_source === 'xprocess' ? 'sales.conversionSourceXProcess' : 'sales.conversionSourceManual') }}</span>
          <span v-else>—</span>
        </template>
        <template #cell-closed_at="{ item }">
          {{ closedAt(item) }}
        </template>
        <template #cell-loss_reason="{ item }">
          <span v-if="item.loss_reason" class="block max-w-56">
            {{ $t(lossReasonKey(item.loss_reason)) }}
            <span v-if="item.loss_notes" class="block truncate text-xs text-muted-foreground" :title="item.loss_notes">{{ item.loss_notes }}</span>
          </span>
          <span v-else>—</span>
        </template>
      </DataTable>
    </Card>

    <SalesOpportunityDialog
      v-if="selected"
      v-model:open="dialogOpen"
      :opportunity="selected"
      :requires-direcionamento="stageOf(selected.stage_id)?.requires_direcionamento"
      :stage-name="stageOf(selected.stage_id)?.name"
      @saved="onSaved"
      @direcionamento-change="onSaved"
      @convert="emit('convert', $event)"
      @lose="emit('lose', $event)"
    />
    <DeleteConfirmDialog
      v-model:open="bulkOpen"
      :title="$t('crmDeals.deleteSelectedTitle')"
      :is-submitting="bulkDeleting"
      @confirm="confirmBulkDelete"
    >
      <template #description>
        <p class="text-sm text-muted-foreground">{{ $t('crmDeals.deleteSelectedWarning', { count: selectedIds.size }) }}</p>
      </template>
    </DeleteConfirmDialog>
  </div>
</template>
