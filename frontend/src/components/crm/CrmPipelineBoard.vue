<script setup lang="ts">
import { ref, computed, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { toast } from 'vue-sonner'
import { getErrorMessage } from '@/lib/api-utils'
import { formatCurrency } from '@/lib/currency'
import { byOpenedAtDesc } from '@/lib/board-order'
import { Spinner } from '@/components/ui/spinner'
import { Button } from '@/components/ui/button'
import { salesOpportunitiesService } from '@/services/api'
import type { CRMPipeline, CRMStage, SalesOpportunity } from '@/services/api'
import SalesOpportunityCard from '@/components/sales/SalesOpportunityCard.vue'
import SalesOpportunityDialog from '@/components/sales/SalesOpportunityDialog.vue'

// The CRM board (CRM › Negócios): one column per stage of the pipeline, open deals only. Won/lost are the deal's
// status, not stages. Cards come from the list (by stage_id); the header's count and sum come from the summary
// (stageTotals), which the server scopes and filters exactly like the list.
const props = defineProps<{
  pipeline: CRMPipeline
  filters: Record<string, string>
  stageTotals: Record<string, { count: number; value: number }>
}>()

const emit = defineEmits<{
  convert: [opportunity: SalesOpportunity]
  lose: [opportunity: SalesOpportunity]
  changed: []
}>()

const { t } = useI18n()
const PAGE_SIZE = 20

interface Column {
  stage: CRMStage
  items: SalesOpportunity[]
  offset: number
  total: number
  hasMore: boolean
  loadingMore: boolean
}

const stages = computed(() => [...props.pipeline.stages].sort((a, b) => a.position - b.position))
const columns = ref<Column[]>([])
const loading = ref(false)
const failed = ref(false)

function paramsFor(stageId: string, offset: number): Record<string, string> {
  return { ...props.filters, stage_id: stageId, status: 'aberta', limit: String(PAGE_SIZE), offset: String(offset) }
}

async function loadAll() {
  loading.value = true
  failed.value = false
  try {
    const list = stages.value
    const results = await Promise.all(list.map(s => salesOpportunitiesService.list(paramsFor(s.id, 0))))
    columns.value = list.map((stage, i) => {
      const { opportunities, total, has_more } = results[i].data.data
      return { stage, items: [...opportunities].sort(byOpenedAtDesc), offset: opportunities.length, total, hasMore: has_more, loadingMore: false }
    })
  } catch {
    failed.value = true
  } finally {
    loading.value = false
  }
}

async function loadMore(col: Column) {
  col.loadingMore = true
  try {
    const { data } = await salesOpportunitiesService.list(paramsFor(col.stage.id, col.offset))
    col.items.push(...data.data.opportunities)
    col.offset += data.data.opportunities.length
    col.total = data.data.total
    col.hasMore = data.data.has_more
  } catch (e) {
    toast.error(getErrorMessage(e, t('crmDeals.loadFailed')))
  } finally {
    col.loadingMore = false
  }
}

const totalsOf = (stageId: string) => props.stageTotals[stageId] ?? { count: 0, value: 0 }

// A saved popup replaces the card in place; a deal that left the open stages (converted, lost) leaves the board.
function replaceCard(updated: SalesOpportunity) {
  for (const col of columns.value) {
    const idx = col.items.findIndex(i => i.id === updated.id)
    if (idx === -1) continue
    if (updated.status === 'aberta' && updated.stage_id === col.stage.id) col.items.splice(idx, 1, updated)
    else loadAll()
  }
  emit('changed')
}

const selected = ref<SalesOpportunity | null>(null)
const dialogOpen = ref(false)
function openCard(o: SalesOpportunity) {
  selected.value = o
  dialogOpen.value = true
}
function onDialogSaved(updated: SalesOpportunity) {
  selected.value = updated
  replaceCard(updated)
}

// ?opportunity=<id> opens that deal's popup (same as the Central's board), then leaves the URL clean.
const route = useRoute()
const router = useRouter()
watch(() => route.query.opportunity, async (id) => {
  if (typeof id !== 'string' || !id) return
  const { opportunity: _, ...rest } = route.query
  router.replace({ query: rest })
  try {
    openCard((await salesOpportunitiesService.get(id)).data.data)
  } catch (e) {
    toast.error(getErrorMessage(e, t('common.error')))
  }
}, { immediate: true })

watch(() => [props.pipeline, JSON.stringify(props.filters)], loadAll, { immediate: true })

defineExpose({ refresh: loadAll })
</script>

<template>
  <div class="flex h-full gap-2 overflow-x-auto p-4" data-testid="crm-board">
    <div v-if="failed" class="w-full p-3 text-center">
      <p class="text-xs text-muted-foreground">{{ $t('crmDeals.loadFailed') }}</p>
      <Button variant="outline" size="sm" class="mt-2" @click="loadAll">{{ $t('common.retryLoad') }}</Button>
    </div>

    <template v-else>
      <section
        v-for="col in columns"
        :key="col.stage.id"
        :data-stage-id="col.stage.id"
        class="flex min-h-0 w-[272px] shrink-0 flex-col gap-2"
        :aria-label="col.stage.name"
      >
        <!-- Stage arrow: the stage colour, its name, how many open deals and their value (Kommo/Bitrix funnel). -->
        <!-- Name and value on the left, the counter centred on the arrow's height (pr clears the tip). -->
        <header
          data-testid="stage-header"
          class="crm-stage-arrow flex shrink-0 items-center gap-2 py-2 pl-3 pr-6"
          :style="{ backgroundColor: `color-mix(in srgb, ${col.stage.color} 28%, hsl(var(--card)))` }"
        >
          <div class="min-w-0 flex-1">
            <h3 class="truncate text-[13px] font-semibold text-foreground" :title="col.stage.name">{{ col.stage.name }}</h3>
            <p data-testid="stage-value" class="mt-0.5 text-xs tabular-nums text-muted-foreground">{{ formatCurrency(totalsOf(col.stage.id).value) }}</p>
          </div>
          <span data-testid="stage-count" class="min-w-[24px] shrink-0 rounded-full bg-card/80 px-2 py-0.5 text-center text-xs font-semibold tabular-nums text-foreground">
            {{ totalsOf(col.stage.id).count }}
          </span>
        </header>

        <div class="flex min-h-24 flex-1 flex-col gap-2 overflow-y-auto rounded-xl bg-muted/50 p-2">
          <SalesOpportunityCard v-for="o in col.items" :key="o.id" :opportunity="o" @open="openCard" />
          <div v-if="loading" class="my-auto flex justify-center p-3"><Spinner class="h-4 w-4" /></div>
          <p v-else-if="col.items.length === 0" class="my-auto p-3 text-center text-xs text-muted-foreground">{{ $t('crmDeals.columnEmpty') }}</p>
          <Button
            v-if="col.hasMore"
            data-testid="load-more"
            variant="ghost"
            size="sm"
            class="w-full shrink-0 text-xs"
            :disabled="col.loadingMore"
            @click="loadMore(col)"
          >
            <Spinner v-if="col.loadingMore" class="mr-1.5 h-3 w-3" />
            {{ $t('sales.loadMore') }} ({{ col.total - col.items.length }})
          </Button>
        </div>
      </section>
    </template>

    <SalesOpportunityDialog
      v-if="selected"
      v-model:open="dialogOpen"
      :opportunity="selected"
      @saved="onDialogSaved"
      @direcionamento-change="onDialogSaved"
      @convert="emit('convert', $event)"
      @lose="emit('lose', $event)"
    />
  </div>
</template>

<style scoped>
/* The arrow: the right edge points to the next stage. */
.crm-stage-arrow {
  clip-path: polygon(0 0, calc(100% - 12px) 0, 100% 50%, calc(100% - 12px) 100%, 0 100%);
  border-radius: 0.75rem 0 0 0.75rem;
}
</style>
