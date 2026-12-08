<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { AlarmClock, Bell, X } from 'lucide-vue-next'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import { useAuthStore } from '@/stores/auth'
import { occurrenceAlertsService, salesTaskAlertsService, type OccurrenceAlert, type SalesTaskAlert } from '@/services/api'

// Notifications bell for the shell header (the clock is HeaderClock): protocol alerts and overdue sales tasks.
const router = useRouter()
const { t } = useI18n()
const authStore = useAuthStore()

// Alerts live on the server (per-user dismissal). The WebSocket pushes a
// refetch hint; the 60s poll is only the fallback while the socket is down.
// 'now' only feeds the 'time since' labels; it is refreshed on every load.
const now = ref(new Date())
const protocols = ref<OccurrenceAlert[]>([])
const tasks = ref<SalesTaskAlert[]>([])
const unseen = ref(0)
const isOpen = ref(false)
const canProtocols = computed(() => authStore.hasPermission('occurrences', 'read'))
const canTasks = computed(() => authStore.hasPermission('sales_opportunities', 'read'))
const canSee = computed(() => canProtocols.value || canTasks.value)

type Item = { kind: 'protocol'; at: string; seen: boolean; p: OccurrenceAlert } | { kind: 'task'; at: string; seen: boolean; s: SalesTaskAlert }
const items = computed<Item[]>(() => [
  ...protocols.value.map(p => ({ kind: 'protocol' as const, at: p.created_at, seen: !!p.seen_at, p })),
  ...tasks.value.map(s => ({ kind: 'task' as const, at: s.created_at, seen: !!s.seen_at, s })),
].sort((a, b) => b.at.localeCompare(a.at)))

async function load() {
  if (!canSee.value) return
  now.value = new Date()
  const [p, s] = await Promise.allSettled([
    canProtocols.value ? occurrenceAlertsService.list() : null,
    canTasks.value ? salesTaskAlertsService.list() : null,
  ])
  let n = 0
  if (p.status === 'fulfilled' && p.value) { protocols.value = p.value.data.data.alerts; n += p.value.data.data.unseen }
  if (s.status === 'fulfilled' && s.value) { tasks.value = s.value.data.data.alerts; n += s.value.data.data.unseen }
  unseen.value = n
}

async function onOpenChange(open: boolean) {
  isOpen.value = open
  if (open) { await load(); return }
  // Closing the list is what marks it seen: new items stay highlighted while visible.
  if (unseen.value > 0) {
    await Promise.allSettled([
      protocols.value.some(p => !p.seen_at) && occurrenceAlertsService.markSeen(),
      tasks.value.some(s => !s.seen_at) && salesTaskAlertsService.markSeen(),
    ])
    await load()
  }
}
async function dismiss(it: Item) {
  try {
    if (it.kind === 'protocol') {
      protocols.value = protocols.value.filter(n => n.id !== it.p.id)
      await occurrenceAlertsService.dismiss(it.p.id)
    } else {
      tasks.value = tasks.value.filter(n => n.id !== it.s.id)
      await salesTaskAlertsService.dismiss(it.s.id)
    }
  } catch { await load() }
}
async function dismissAll() {
  const calls = [protocols.value.length && occurrenceAlertsService.dismissAll(), tasks.value.length && salesTaskAlertsService.dismissAll()]
  protocols.value = []
  tasks.value = []
  const r = await Promise.allSettled(calls)
  if (r.some(x => x.status === 'rejected')) await load()
}
// Opening an item closes the list without marking the rest seen (only closing the list does that). A task alert
// that is opened is seen; protocol alerts keep their previous behaviour.
function open(it: Item) {
  isOpen.value = false
  if (it.kind === 'protocol') {
    router.push(`/crm/occurrences/${it.p.occurrence_id}`)
    return
  }
  if (!it.s.seen_at) {
    it.s.seen_at = new Date().toISOString()
    unseen.value = Math.max(0, unseen.value - 1)
    salesTaskAlertsService.markOneSeen(it.s.id).catch(() => load())
  }
  router.push({ path: '/sales/operation', query: { tab: 'board', opportunity: it.s.sales_opportunity_id } })
}

const category = (n: OccurrenceAlert) => n.what_happened || n.category_name || t('occurrences.alerts.uncategorized')
const PRIORITY: Record<string, string> = { low: 'priorityLow', normal: 'priorityNormal', high: 'priorityHigh', urgent: 'priorityUrgent' }
function since(iso: string) {
  const m = Math.max(0, Math.floor((now.value.getTime() - new Date(iso).getTime()) / 60000))
  if (m < 60) return `${m} min`
  if (m < 1440) return `${Math.floor(m / 60)} h`
  return `${Math.floor(m / 1440)} d`
}

let poll: number
const onPush = () => load()
onMounted(() => {
  poll = window.setInterval(load, 60_000)
  window.addEventListener('occurrence-alert', onPush)
  window.addEventListener('sales-task-alert', onPush)
  load()
})
onUnmounted(() => {
  clearInterval(poll)
  window.removeEventListener('occurrence-alert', onPush)
  window.removeEventListener('sales-task-alert', onPush)
})
</script>

<template>
  <div class="flex shrink-0 items-center text-white" data-testid="header-tools">
    <Popover v-if="canSee" :open="isOpen" @update:open="onOpenChange">
      <PopoverTrigger as-child>
        <button type="button" data-testid="bell" class="shell-chip relative h-9 w-9 justify-center" :aria-label="$t('notifications.title')">
          <Bell class="h-4 w-4" aria-hidden="true" />
          <span v-if="unseen" class="absolute -right-0.5 -top-0.5 min-w-4 rounded-full bg-red-500 px-1 text-center text-[10px] leading-4 text-white">{{ unseen }}</span>
        </button>
      </PopoverTrigger>
      <PopoverContent align="end" class="w-[min(24rem,calc(100vw-1rem))] p-0 text-foreground">
        <p v-if="!items.length" class="p-4 text-sm text-muted-foreground">{{ $t('notifications.empty') }}</p>
        <ul v-else class="max-h-96 divide-y overflow-y-auto">
          <li v-for="it in items" :key="it.kind + (it.kind === 'protocol' ? it.p.id : it.s.id)" :data-testid="it.kind === 'protocol' ? 'alert' : 'task-alert'"
            :class="['flex items-start gap-2 p-3', !it.seen && 'bg-emerald-500/10']">
            <button type="button" class="min-w-0 flex-1 text-left" @click="open(it)">
              <template v-if="it.kind === 'protocol'">
                <span class="flex items-center gap-1.5 text-xs text-muted-foreground">
                  <span v-if="!it.seen" class="h-1.5 w-1.5 rounded-full bg-emerald-500" aria-hidden="true" />
                  <span class="whitespace-nowrap font-mono">{{ it.p.protocol_number }}</span> · {{ $t('occurrences.alerts.kind_' + it.p.kind) }} · {{ since(it.p.opened_at) }}
                </span>
                <span class="block truncate text-sm">{{ it.p.title }}</span>
                <span class="block truncate text-xs text-muted-foreground">{{ it.p.contact_name }} · {{ category(it.p) }} · {{ $t('occurrences.' + PRIORITY[it.p.priority]) }}</span>
              </template>
              <template v-else>
                <span class="flex items-center gap-1.5 text-xs text-red-600 dark:text-red-400">
                  <span v-if="!it.seen" class="h-1.5 w-1.5 rounded-full bg-emerald-500" aria-hidden="true" />
                  <AlarmClock class="h-3 w-3" aria-hidden="true" />
                  {{ $t('sales.taskAlert.title') }} · {{ since(it.s.task_at) }}
                </span>
                <span class="block truncate text-sm">{{ it.s.task_note || $t('sales.taskAlert.noNote') }}</span>
                <span class="block truncate text-xs text-muted-foreground">{{ it.s.contact_name }} · <span class="font-mono">{{ it.s.opportunity_number }}</span></span>
              </template>
            </button>
            <button type="button" class="p-1 text-muted-foreground hover:text-foreground" :aria-label="$t('occurrences.alerts.dismiss')" @click="dismiss(it)">
              <X class="h-3.5 w-3.5" />
            </button>
          </li>
        </ul>
        <button v-if="items.length" type="button" class="w-full border-t p-2 text-xs text-muted-foreground hover:text-foreground" @click="dismissAll">
          {{ $t('occurrences.alerts.dismissAll') }}
        </button>
      </PopoverContent>
    </Popover>
  </div>
</template>
