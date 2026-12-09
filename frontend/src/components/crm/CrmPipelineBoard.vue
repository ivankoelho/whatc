<script setup lang="ts">
import { ref, computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { toast } from 'vue-sonner'
import axios from 'axios'
import draggable from 'vuedraggable'
import { getErrorMessage } from '@/lib/api-utils'
import { crmErrorMessage } from '@/lib/crmErrors'
import { formatCurrency } from '@/lib/currency'
import { appendNew, byOpenedAtDesc, cardOrder, cursorAfter, placePreview } from '@/lib/board-order'
import { Spinner } from '@/components/ui/spinner'
import { Button } from '@/components/ui/button'
import { Plus, Trophy, XCircle } from 'lucide-vue-next'
import { useAuthStore } from '@/stores/auth'
import { useOpportunityFromQuery } from '@/composables/useCrmDealFilters'
import { crmService, salesOpportunitiesService } from '@/services/api'
import type { CRMPipeline, CRMStage, SalesOpportunity } from '@/services/api'
import SalesOpportunityCard from '@/components/sales/SalesOpportunityCard.vue'
import SalesOpportunityDialog from '@/components/sales/SalesOpportunityDialog.vue'
import PickContactForOpportunityDialog from '@/components/sales/PickContactForOpportunityDialog.vue'
import CreateSalesOpportunityDialog from '@/components/sales/CreateSalesOpportunityDialog.vue'
import CrmStagePopover from './CrmStagePopover.vue'
import DeleteCrmStageDialog from './DeleteCrmStageDialog.vue'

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
const canEditStages = computed(() => authStore.hasPermission('crm.stages', 'write'))
const canDeleteStages = computed(() => authStore.hasPermission('crm.stages', 'delete'))
const PAGE_SIZE = 20

interface Column {
  stage: CRMStage
  items: SalesOpportunity[]
  cursor: string | null // the last deal the server sent for this column; only a received page moves it
  total: number
  hasMore: boolean
  loadingMore: boolean
}

const stages = computed(() => [...props.pipeline.stages].sort((a, b) => a.position - b.position))
const columns = ref<Column[]>([])
const loading = ref(false)
const failed = ref(false)

function paramsFor(stageId: string, before: string | null): Record<string, string> {
  const params: Record<string, string> = { ...props.filters, stage_id: stageId, status: 'aberta', limit: String(PAGE_SIZE) }
  if (before) params.before = before
  return params
}

// Every reload (filters changed, refresh) is a new generation: only the newest one fills the columns and ends the
// spinner, and a page that was asked for before it belongs to the columns it replaced, so it is dropped. The board
// never shows cards of a previous filter, nor pages the new filter from an old cursor.
let generation = 0

async function loadAll() {
  const gen = ++generation
  loading.value = true
  failed.value = false
  try {
    const list = stages.value
    const results = await Promise.all(list.map(s => salesOpportunitiesService.list(paramsFor(s.id, null))))
    if (gen !== generation) return
    columns.value = list.map((stage, i) => {
      const { opportunities, total, has_more } = results[i]!.data.data
      return { stage, items: [...opportunities].sort(byOpenedAtDesc), cursor: cursorAfter(opportunities), total, hasMore: has_more, loadingMore: false }
    })
  } catch {
    if (gen === generation) failed.value = true
  } finally {
    if (gen === generation) loading.value = false
  }
}

async function loadMore(col: Column) {
  if (loading.value || col.loadingMore) return // during a reload these columns and cursors are on their way out
  const gen = generation
  col.loadingMore = true
  try {
    const { data } = await salesOpportunitiesService.list(paramsFor(col.stage.id, col.cursor))
    if (gen !== generation) return
    const page = data.data.opportunities
    appendNew(col.items, page)
    col.items.sort(byOpenedAtDesc)
    col.cursor = cursorAfter(page) ?? col.cursor
    col.total = data.data.total
    col.hasMore = data.data.has_more
  } catch (e) {
    if (gen === generation) toast.error(getErrorMessage(e, t('crmDeals.loadFailed')))
  } finally {
    col.loadingMore = false
  }
}

// A card that moved in or out of a column changes its count; the cursor stays (the next page is still what follows
// the last deal the server sent, and a card already shown is skipped if it comes back).
function shiftTotal(col: Column | undefined, by: 1 | -1) {
  if (col) col.total += by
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
    shiftTotal(columnOf(origin.stageId), -1)
    shiftTotal(toCol, 1)
    emit('changed')
  } catch (e) {
    putBack(opp, origin.stageId)
    const status = axios.isAxiosError(e) ? e.response?.status : undefined
    if (status === 400 && toCol.stage.requires_direcionamento && !opp.direcionamento) {
      // The stage needs a direcionamento first: say so and open the card, where it is set.
      toast.error(t('sales.direcionamentoRequired'))
      openCard(opp)
    } else {
      toast.error(crmErrorMessage(e, t('sales.stageChangeFailed'), t))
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

// --- Stages (crm.stages) -----------------------------------------------------------------------------------------
// Every change goes to the server, which validates, audits and keeps the SLA/legacy rules; then the screen reloads
// the pipeline (reload), so the board always shows the stages as saved.
// Rename: click the name, Enter (or leaving the field) saves, Esc cancels.
const renaming = ref<string | null>(null)
const renameValue = ref('')
function startRename(stage: CRMStage) {
  if (!canEditStages.value) return
  renaming.value = stage.id
  renameValue.value = stage.name
}
async function saveRename(stage: CRMStage) {
  if (renaming.value !== stage.id) return // already cancelled (Esc) or saved (Enter, then blur)
  renaming.value = null
  const name = renameValue.value.trim()
  if (!name || name === stage.name) return
  try {
    await crmService.updateStage(stage.id, { name }) // only the name: another admin's SLA or colour stays (M3)
    emit('reload')
  } catch (e) {
    toast.error(crmErrorMessage(e, t('crmDeals.stageSaveFailed'), t))
  }
}

// New stage: the "+" after a column opens a name field there; it is created at that position with a suggested colour.
const STAGE_COLORS = ['#0ea5e9', '#8b5cf6', '#f59e0b', '#10b981', '#ec4899', '#64748b']
const addingAt = ref<number | null>(null)
const newName = ref('')
function startAdd(position: number) {
  addingAt.value = position
  newName.value = ''
}
async function saveAdd() {
  const position = addingAt.value
  addingAt.value = null
  const name = newName.value.trim()
  if (position === null || !name) return
  try {
    await crmService.createStage(props.pipeline.id, {
      name, color: STAGE_COLORS[stages.value.length % STAGE_COLORS.length], requires_direcionamento: false, sla_days: null, position,
    })
    emit('reload')
  } catch (e) {
    toast.error(crmErrorMessage(e, t('crmDeals.stageSaveFailed'), t))
  }
}

// Reorder: drag a column by its header. On error the columns go back to the saved order (stage.position).
async function onColumnsChange(evt: { moved?: unknown }) {
  if (!evt.moved) return
  try {
    await crmService.reorderStages(props.pipeline.id, columns.value.map(c => c.stage.id))
    emit('reload')
  } catch (e) {
    columns.value.sort((a, b) => a.stage.position - b.stage.position)
    toast.error(crmErrorMessage(e, t('crmDeals.stageSaveFailed'), t))
  }
}

const deleteTarget = ref<CRMStage | null>(null)
const deleteOpen = ref(false)
function askDelete(stage: CRMStage) {
  deleteTarget.value = stage
  deleteOpen.value = true
}

// --- Quick deal -------------------------------------------------------------------------------------------------
// The column's "+ Negócio rápido": pick the contact, then the usual create dialog, straight into that stage. A
// contact with an open deal gets that one back unchanged (existing): it is opened instead of a new card.
const quickStageId = ref('')
const quickContactId = ref('')
const pickContactOpen = ref(false)
const createOpen = ref(false)
function startQuickDeal(stage: CRMStage) {
  quickStageId.value = stage.id
  pickContactOpen.value = true
}
function onContactPicked(contactId: string) {
  quickContactId.value = contactId
  createOpen.value = true
}
async function onQuickCreated(o: SalesOpportunity & { existing?: boolean }) {
  if (o.existing) {
    openCard(o)
    return
  }
  const col = columnOf(o.stage_id)
  if (!col || col.items.some(i => i.id === o.id)) {
    emit('changed')
    return
  }
  col.items.unshift(o) // newest: top of the column
  shiftTotal(col, 1)
  emit('changed')
  // M7: the create answer has no seller, ad origin or meeting; the deal's own GET has them. The card is swapped in
  // place (same position, never twice); if the GET fails the basic card simply stays: the deal was created.
  try {
    const full = (await salesOpportunitiesService.get(o.id)).data.data
    const idx = col.items.findIndex(i => i.id === o.id)
    if (idx !== -1 && full.status === 'aberta' && full.stage_id === col.stage.id) col.items.splice(idx, 1, full)
  } catch {
    // keep the basic card
  }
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

// ?opportunity=<id> opens that deal's popup, then leaves the URL clean.
useOpportunityFromQuery(openCard, e => toast.error(getErrorMessage(e, t('common.error'))))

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

      <draggable
        v-else
        v-model="columns"
        :group="{ name: 'crm-stages' }"
        handle=".crm-stage-handle"
        :disabled="!canEditStages"
        :item-key="(c: Column) => c.stage.id"
        data-testid="stage-columns"
        class="flex h-full gap-2"
        @change="onColumnsChange"
      >
        <template #item="{ element: col, index: colIndex }">
          <div class="flex h-full shrink-0 gap-2">
            <section
              :data-stage-id="col.stage.id"
              class="flex min-h-0 w-[272px] shrink-0 flex-col gap-2"
              :aria-label="col.stage.name"
            >
              <!-- Name and value on the left, the counter centred on the arrow's height (pr clears the tip). -->
              <header
                data-testid="stage-header"
                class="crm-stage-arrow group flex shrink-0 items-center gap-2 py-2 pl-3 pr-6"
                :class="{ 'crm-stage-handle cursor-grab active:cursor-grabbing': canEditStages }"
                :style="{ backgroundColor: `color-mix(in srgb, ${col.stage.color} 28%, hsl(var(--card)))` }"
              >
                <div class="min-w-0 flex-1">
                  <input
                    v-if="renaming === col.stage.id"
                    v-model="renameValue"
                    data-testid="stage-rename"
                    maxlength="100"
                    class="w-full rounded bg-card px-1 text-[13px] font-semibold text-foreground outline-none ring-1 ring-ring"
                    :aria-label="$t('crmDeals.stageName')"
                    @keydown.enter.prevent="saveRename(col.stage)"
                    @keydown.esc.prevent="renaming = null"
                    @blur="saveRename(col.stage)"
                    @vue:mounted="({ el }: { el: HTMLInputElement }) => el.focus()"
                  />
                  <h3
                    v-else
                    class="truncate text-[13px] font-semibold text-foreground"
                    :class="{ 'cursor-text': canEditStages }"
                    :title="col.stage.name"
                    @click="startRename(col.stage)"
                  >{{ col.stage.name }}</h3>
                  <p data-testid="stage-value" class="mt-0.5 text-xs tabular-nums text-muted-foreground">{{ formatCurrency(totalsOf(col.stage.id).value) }}</p>
                </div>
                <CrmStagePopover
                  v-if="canEditStages"
                  :stage="col.stage"
                  :can-delete="canDeleteStages"
                  @saved="emit('reload')"
                  @delete="askDelete"
                />
                <span data-testid="stage-count" class="min-w-[24px] shrink-0 rounded-full bg-card/80 px-2 py-0.5 text-center text-xs font-semibold tabular-nums text-foreground">
                  {{ totalsOf(col.stage.id).count }}
                </span>
              </header>

              <div class="flex min-h-24 flex-1 flex-col overflow-y-auto rounded-xl bg-muted/50">
                <button
                  v-if="canMoveDeals && !col.stage.requires_direcionamento"
                  type="button"
                  data-testid="quick-deal"
                  class="mx-2 mt-2 flex shrink-0 items-center justify-center gap-1 rounded-lg border border-dashed border-border py-1.5 text-xs text-muted-foreground transition-colors hover:border-primary hover:text-primary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                  :aria-label="$t('crmDeals.quickDealIn', { name: col.stage.name })"
                  @click="startQuickDeal(col.stage)"
                >
                  <Plus class="h-3.5 w-3.5" aria-hidden="true" />{{ $t('crmDeals.quickDeal') }}
                </button>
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
                      :disabled="loading || col.loadingMore"
                      @click="loadMore(col)"
                    >
                      <Spinner v-if="col.loadingMore" class="mr-1.5 h-3 w-3" />
                      {{ $t('sales.loadMore') }} ({{ col.total - col.items.length }})
                    </Button>
                  </template>
                </draggable>
              </div>
            </section>

            <!-- New stage after this column: the field when open, else a "+" on the gap. -->
            <template v-if="canEditStages">
              <div v-if="addingAt === colIndex + 1" class="w-[272px] shrink-0">
                <input
                  v-model="newName"
                  data-testid="stage-new-name"
                  maxlength="100"
                  class="w-full rounded-xl border border-ring bg-card px-3 py-2.5 text-[13px] font-semibold text-foreground outline-none"
                  :placeholder="$t('crmDeals.stageNewPlaceholder')"
                  :aria-label="$t('crmDeals.stageName')"
                  @keydown.enter.prevent="saveAdd"
                  @keydown.esc.prevent="addingAt = null"
                  @blur="saveAdd"
                  @vue:mounted="({ el }: { el: HTMLInputElement }) => el.focus()"
                />
              </div>
              <button
                v-else
                type="button"
                data-testid="stage-add"
                class="mt-2 flex h-7 w-7 shrink-0 items-center justify-center rounded-full border border-dashed border-border text-muted-foreground transition-colors hover:border-primary hover:text-primary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                :aria-label="$t('crmDeals.stageAdd')"
                :title="$t('crmDeals.stageAdd')"
                @click="startAdd(colIndex + 1)"
              >
                <Plus class="h-3.5 w-3.5" aria-hidden="true" />
              </button>
            </template>
          </div>
        </template>
      </draggable>
    </div>

    <!-- Ganho / Perdido: only while a card is dragged, big and coloured so the destination is unmistakable. -->
    <!-- Their #item must stay bound to the deal (:key): a static <span /> is cached by Vue, vuedraggable then finds no
         element for it, its update throws and the drop's change event is lost (card gone, bands stuck). -->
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
        <template #item="{ element }"><span :key="element.id" /></template>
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
        <template #item="{ element }"><span :key="element.id" /></template>
        <template #header>
          <span class="flex items-center justify-center gap-2 text-sm font-semibold"><XCircle class="h-4 w-4" aria-hidden="true" />{{ $t('crmDeals.dropLost') }}</span>
        </template>
      </draggable>
    </div>

    <PickContactForOpportunityDialog v-model:open="pickContactOpen" @select="onContactPicked" />
    <CreateSalesOpportunityDialog
      v-model:open="createOpen"
      :contact-id="quickContactId"
      :stage-id="quickStageId"
      @created="onQuickCreated"
    />

    <DeleteCrmStageDialog
      v-model:open="deleteOpen"
      :stage="deleteTarget"
      :stages="stages"
      :open-deals="deleteTarget && !Object.keys(filters).length ? totalsOf(deleteTarget.id).count : 0"
      @deleted="emit('reload')"
    />

    <SalesOpportunityDialog
      v-if="selected"
      v-model:open="dialogOpen"
      :opportunity="selected"
      :requires-direcionamento="selectedStage?.requires_direcionamento"
      :stage-name="selectedStage?.name"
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
