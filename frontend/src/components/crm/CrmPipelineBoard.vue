<script setup lang="ts">
import { ref, computed, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { toast } from 'vue-sonner'
import axios from 'axios'
import draggable from 'vuedraggable'
import { getErrorMessage } from '@/lib/api-utils'
import { formatCurrency } from '@/lib/currency'
import { byOpenedAtDesc, cardOrder, placePreview } from '@/lib/board-order'
import { Spinner } from '@/components/ui/spinner'
import { Button } from '@/components/ui/button'
import { Trophy, XCircle } from 'lucide-vue-next'
import { useAuthStore } from '@/stores/auth'
import { salesOpportunitiesService } from '@/services/api'
import type { CRMPipeline, CRMStage, SalesOpportunity } from '@/services/api'
import SalesOpportunityCard from '@/components/sales/SalesOpportunityCard.vue'
import SalesOpportunityDialog from '@/components/sales/SalesOpportunityDialog.vue'

// The CRM board (CRM › Negócios): one column per stage of the pipeline, open deals only. Won/lost are the deal's
// status, not stages: while a card is dragged, two drop zones (Ganho, Perdido) show at the bottom, and dropping there
// only asks the screen to confirm (nothing changes before that). Cards come from the list (by stage_id); the header's
// count and sum come from the summary (stageTotals), which the server scopes and filters exactly like the list, and
// which the screen refetches after every change (the totals are never guessed on the client).
const props = defineProps<{
  pipeline: CRMPipeline
  filters: Record<string, string>
  stageTotals: Record<string, { count: number; value: number }>
}>()

const emit = defineEmits<{
  convert: [opportunity: SalesOpportunity]
  lose: [opportunity: SalesOpportunity]
  /** Something changed on the server: refetch the totals. */
  changed: []
  /** The pipeline changed under us (a stage is gone): refetch it. */
  reload: []
}>()

const { t } = useI18n()
const authStore = useAuthStore()
const canMoveDeals = computed(() => authStore.hasPermission('sales_opportunities', 'write'))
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
const columnOf = (stageId: string) => columns.value.find(c => c.stage.id === stageId)

// --- Dragging ---------------------------------------------------------------------------------------------------
/** Deals with a request in flight can't be dragged again. */
const pending = ref(new Set<string>())
/** Where the dragged card came from: the rollback puts it back there, whatever the screen shows by then. */
let dragOrigin: { id: string; stageId: string } | null = null
const dragging = ref(false)
// The outcome zones are drop targets only (their lists stay empty: a dropped card goes straight back).
const wonZone = ref<SalesOpportunity[]>([])
const lostZone = ref<SalesOpportunity[]>([])

function onDragStart(col: Column, evt: { oldIndex: number }) {
  const item = col.items[evt.oldIndex]
  dragOrigin = item ? { id: item.id, stageId: col.stage.id } : null
  dragging.value = true
}
function onDragEnd() {
  dragging.value = false
}

// Also places the card's gap where it will land (opened_at DESC), so it doesn't jump on drop.
function canMove(evt: { draggedContext: { element: SalesOpportunity }; relatedContext?: { list?: SalesOpportunity[] }; dragged?: HTMLElement }): boolean {
  if (pending.value.has(evt.draggedContext.element.id)) return false
  if (evt.relatedContext?.list) placePreview(evt.dragged, evt.relatedContext.list, evt.draggedContext.element)
  return true
}

/** Puts the card back in its origin column (and out of wherever it is now). */
function putBack(opp: SalesOpportunity, originStageId: string) {
  for (const list of [...columns.value.map(c => c.items), wonZone.value, lostZone.value]) {
    const idx = list.findIndex(i => i.id === opp.id)
    if (idx !== -1) list.splice(idx, 1)
  }
  const origin = columnOf(originStageId)
  if (origin) {
    origin.items.push(opp)
    origin.items.sort(byOpenedAtDesc)
  }
}

async function onColumnChange(toCol: Column, evt: { added?: { element: SalesOpportunity } }) {
  toCol.items.sort(byOpenedAtDesc) // the order is never manual
  if (!evt.added) return
  const origin = dragOrigin
  dragOrigin = null
  const opp = evt.added.element
  if (!origin || origin.stageId === toCol.stage.id) return

  pending.value.add(opp.id)
  try {
    const { data } = await salesOpportunitiesService.moveToStage(opp.id, toCol.stage.id)
    const idx = toCol.items.findIndex(i => i.id === opp.id)
    if (idx !== -1) toCol.items.splice(idx, 1, data.data)
    emit('changed')
  } catch (e) {
    putBack(opp, origin.stageId)
    const status = axios.isAxiosError(e) ? e.response?.status : undefined
    if (status === 400 && toCol.stage.requires_direcionamento && !opp.direcionamento) {
      // The stage needs a direcionamento first: say so and open the card, where it is set.
      toast.error(t('sales.direcionamentoRequired'))
      openCard(opp)
    } else {
      toast.error(getErrorMessage(e, t('sales.stageChangeFailed')))
      if (status === 400 || status === 404) emit('reload') // the stage is gone or moved: the board is stale
    }
  } finally {
    pending.value.delete(opp.id)
  }
}

// Ganho/Perdido: the card goes straight back to its column and the screen opens the confirmation. Cancelling it
// leaves everything as it was; confirming changes the deal on the server, then the board refreshes.
function onOutcomeDrop(kind: 'convert' | 'lose', evt: { added?: { element: SalesOpportunity } }) {
  if (!evt.added) return
  const origin = dragOrigin
  dragOrigin = null
  dragging.value = false
  const opp = evt.added.element
  if (origin) putBack(opp, origin.stageId)
  if (kind === 'convert') emit('convert', opp)
  else emit('lose', opp)
}

// --- Card popup -------------------------------------------------------------------------------------------------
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
const selectedStage = computed(() => stages.value.find(s => s.id === selected.value?.stage_id))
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
  <div class="relative h-full">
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

          <div class="flex min-h-24 flex-1 flex-col overflow-y-auto rounded-xl bg-muted/50">
            <!-- The drop zone fills the column body, so a drop anywhere in the column counts. -->
            <draggable
              v-model="col.items"
              :group="{ name: 'crm-deals' }"
              :move="canMove"
              :disabled="!canMoveDeals"
              item-key="id"
              data-testid="stage-dropzone"
              class="flex flex-1 flex-col gap-2 p-2"
              @start="onDragStart(col, $event)"
              @end="onDragEnd"
              @change="onColumnChange(col, $event)"
            >
              <template #item="{ element, index }">
                <SalesOpportunityCard
                  :style="{ order: cardOrder(index) }"
                  :opportunity="element"
                  :disabled="pending.has(element.id)"
                  @open="openCard"
                />
              </template>
              <template #footer>
                <div v-if="loading" class="order-last my-auto flex justify-center p-3"><Spinner class="h-4 w-4" /></div>
                <p v-else-if="col.items.length === 0" class="order-last my-auto p-3 text-center text-xs text-muted-foreground">{{ $t('crmDeals.columnEmpty') }}</p>
                <Button
                  v-if="col.hasMore"
                  data-testid="load-more"
                  variant="ghost"
                  size="sm"
                  class="order-last w-full shrink-0 text-xs"
                  :disabled="col.loadingMore"
                  @click="loadMore(col)"
                >
                  <Spinner v-if="col.loadingMore" class="mr-1.5 h-3 w-3" />
                  {{ $t('sales.loadMore') }} ({{ col.total - col.items.length }})
                </Button>
              </template>
            </draggable>
          </div>
        </section>
      </template>
    </div>

    <!-- Ganho / Perdido: only while a card is dragged, big and coloured so the destination is unmistakable. -->
    <div
      v-show="dragging"
      data-testid="outcome-zones"
      class="pointer-events-none absolute inset-x-4 bottom-4 z-20 grid grid-cols-2 gap-3"
    >
      <draggable
        v-model="wonZone"
        :group="{ name: 'crm-deals', pull: false }"
        item-key="id"
        data-testid="drop-won"
        class="crm-outcome pointer-events-auto border-emerald-500 bg-emerald-500/90 text-white"
        @change="onOutcomeDrop('convert', $event)"
      >
        <template #item><span /></template>
        <template #header>
          <span class="flex items-center justify-center gap-2 text-sm font-semibold"><Trophy class="h-4 w-4" aria-hidden="true" />{{ $t('crmDeals.dropWon') }}</span>
        </template>
      </draggable>
      <draggable
        v-model="lostZone"
        :group="{ name: 'crm-deals', pull: false }"
        item-key="id"
        data-testid="drop-lost"
        class="crm-outcome pointer-events-auto border-rose-500 bg-rose-500/90 text-white"
        @change="onOutcomeDrop('lose', $event)"
      >
        <template #item><span /></template>
        <template #header>
          <span class="flex items-center justify-center gap-2 text-sm font-semibold"><XCircle class="h-4 w-4" aria-hidden="true" />{{ $t('crmDeals.dropLost') }}</span>
        </template>
      </draggable>
    </div>

    <SalesOpportunityDialog
      v-if="selected"
      v-model:open="dialogOpen"
      :opportunity="selected"
      :requires-direcionamento="selectedStage?.requires_direcionamento"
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
/* Outcome drop zones: tall enough to aim at, the dropped card's ghost hidden inside. */
.crm-outcome {
  display: flex;
  min-height: 72px;
  align-items: center;
  justify-content: center;
  border-width: 2px;
  border-style: dashed;
  border-radius: 0.75rem;
  box-shadow: 0 8px 24px rgb(0 0 0 / 0.25);
}
.crm-outcome :deep(.sortable-ghost) {
  display: none;
}
</style>
