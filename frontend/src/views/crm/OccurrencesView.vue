<script setup lang="ts">
import { ref, computed, onMounted, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { Card, CardContent } from '@/components/ui/card'
import { ScrollArea } from '@/components/ui/scroll-area'
import { Badge } from '@/components/ui/badge'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { PageHeader, SearchInput, DataTable, ErrorState, type Column } from '@/components/shared'
import { useOccurrencesStore } from '@/stores/occurrences'
import type { Occurrence } from '@/services/api'
import { formatDate } from '@/lib/utils'
import { slaStatus } from '@/lib/occurrence-sla'
import { getErrorMessage } from '@/lib/api-utils'
import { toast } from 'vue-sonner'
import { useSearchPagination } from '@/composables/useSearchPagination'
import { ClipboardList, List, LayoutGrid, ListTodo, FilePlus2, Headphones, Building2, ArrowLeft } from 'lucide-vue-next'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { useOccurrenceViewMode } from '@/composables/useOccurrenceViewMode'
import OccurrenceBoard from '@/components/crm/OccurrenceBoard.vue'
import OpenProtocolForm from '@/components/crm/OpenProtocolForm.vue'
import OpenInternalTicketForm from '@/components/crm/OpenInternalTicketForm.vue'
import { Button } from '@/components/ui/button'

const { t } = useI18n()
const router = useRouter()
const store = useOccurrencesStore()
const { mode } = useOccurrenceViewMode()

const activeTab = ref<'list' | 'open'>('list')
// What the "open" tab is showing: the type chooser (null) or one of the two forms.
const openKind = ref<'service' | 'internal' | null>(null)
const kindFilter = ref('all')
const stageFilter = ref('all')
const error = ref(false)

const columns = computed<Column<Occurrence>[]>(() => [
  { key: 'protocol_number', label: t('occurrences.columnProtocol') },
  { key: 'title', label: t('occurrences.columnTitle') },
  { key: 'contact_name', label: t('occurrences.columnContactOrRequester') },
  { key: 'contact_phone', label: t('occurrences.columnPhone') },
  { key: 'stage_name', label: t('occurrences.columnStage') },
  { key: 'unit_name', label: t('occurrences.columnUnit') },
  { key: 'sla', label: t('occurrences.columnSLA') },
  { key: 'assigned_user_name', label: t('occurrences.columnAssignee') },
  { key: 'opened_at', label: t('occurrences.columnOpenedAt') },
])

async function fetchOccurrences() {
  // O quadro reusa `searchQuery` (useSearchPagination não sabe de modo), mas
  // a requisição da lista não deve rodar enquanto o quadro está visível: cada
  // tecla dispararia um fetch que ninguém renderiza, e se ele falhar, o
  // quadro — que carrega sozinho, por coluna — seria escondido atrás de um
  // erro que não é dele. `useSearchPagination` não é tocado (outras telas o
  // usam); a guarda fica aqui, no ponto de chamada.
  if (mode.value !== 'list') return
  error.value = false
  try {
    await store.fetchOccurrences({
      protocol: searchQuery.value || undefined,
      stage_id: stageFilter.value !== 'all' ? stageFilter.value : undefined,
      kind: kindFilter.value !== 'all' ? kindFilter.value : undefined,
      page: String(currentPage.value),
      limit: String(pageSize),
    } as Record<string, string>)
    totalItems.value = store.total
  } catch (e) {
    error.value = true
    toast.error(getErrorMessage(e, t('common.failedLoad', { resource: t('resources.occurrences') })))
  }
}

const { searchQuery, currentPage, totalItems, pageSize, handlePageChange } = useSearchPagination({
  fetchFn: fetchOccurrences,
})

// Cobre o caminho inverso da guarda acima: sair do quadro não deixa a lista
// com dado velho (ou com a paginação da última vez que ela rodou).
watch(mode, newMode => {
  if (newMode === 'list') fetchOccurrences()
})

// Refetch when coming back from "Abrir protocolo" — a protocol just
// registered there wouldn't otherwise show up until a manual refresh.
watch(activeTab, newTab => {
  if (newTab === 'list') fetchOccurrences()
  if (newTab === 'open') openKind.value = null
})

function onKindFilterChange() {
  currentPage.value = 1
  fetchOccurrences()
}

function onStageFilterChange() {
  currentPage.value = 1
  fetchOccurrences()
}

function goToDetail(occurrence: Occurrence) {
  router.push({ name: 'occurrence-detail', params: { id: occurrence.id } })
}

onMounted(async () => {
  // Em modo quadro, OccurrenceBoard busca as etapas sozinho (é self-sufficient
  // de propósito); chamar aqui também duplicaria a requisição, já que os dois
  // `onMounted` veem `stages` vazio ao mesmo tempo.
  if (mode.value === 'list') await store.fetchStages()
  await fetchOccurrences()
})
</script>

<template>
  <div class="flex h-full bg-[#0a0a0b] light:bg-gray-50">
    <Tabs v-model="activeTab" orientation="vertical" class="flex min-h-0 min-w-0 flex-1">
      <TabsList class="page-rail">
        <TabsTrigger value="list" :title="$t('occurrences.tabInProgress')" class="page-rail-item"><ListTodo class="h-5 w-5" aria-hidden="true" /><span class="page-rail-label">{{ $t('occurrences.tabInProgress') }}</span></TabsTrigger>
        <TabsTrigger value="open" :title="$t('occurrences.tabOpenProtocol')" class="page-rail-item"><FilePlus2 class="h-5 w-5" aria-hidden="true" /><span class="page-rail-label">{{ $t('occurrences.tabOpenProtocol') }}</span></TabsTrigger>
      </TabsList>

      <div class="flex min-h-0 min-w-0 flex-1 flex-col">
      <!-- Search, stage filter and the List/Board switch sit next to the title. -->
      <PageHeader :title="$t('occurrences.title')" :description="$t('occurrences.subtitle')" :icon="ClipboardList" icon-gradient="bg-gradient-to-br from-violet-500 to-purple-600 shadow-violet-500/20">
        <template v-if="activeTab === 'list'" #actions>
          <div class="flex flex-wrap items-center gap-2">
            <SearchInput v-model="searchQuery" :placeholder="$t('occurrences.searchPlaceholder')" class="w-64" />
            <Select v-if="mode === 'list'" v-model="kindFilter" @update:model-value="onKindFilterChange">
              <SelectTrigger id="occurrences-kind-filter" class="w-44"><SelectValue /></SelectTrigger>
              <SelectContent>
                <SelectItem value="all">{{ $t('occurrences.internal.filterAll') }}</SelectItem>
                <SelectItem value="service">{{ $t('occurrences.internal.serviceName') }}</SelectItem>
                <SelectItem value="internal">{{ $t('occurrences.internal.internalName') }}</SelectItem>
              </SelectContent>
            </Select>
            <Select v-if="mode === 'list'" v-model="stageFilter" @update:model-value="onStageFilterChange">
              <SelectTrigger id="occurrences-stage-filter" class="w-48">
                <SelectValue :placeholder="$t('occurrences.filterByStage')" />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">{{ $t('occurrences.allStages') }}</SelectItem>
                <SelectItem v-for="stage in store.stages" :key="stage.id" :value="stage.id">
                  {{ stage.name }}
                </SelectItem>
              </SelectContent>
            </Select>
            <ToggleGroup v-model="mode" type="single" :aria-label="$t('occurrences.viewModeLabel')">
              <ToggleGroupItem value="list" :aria-label="$t('occurrences.viewList')">
                <List class="h-4 w-4 mr-1.5" />
                {{ $t('occurrences.viewList') }}
              </ToggleGroupItem>
              <ToggleGroupItem value="board" :aria-label="$t('occurrences.viewBoard')">
                <LayoutGrid class="h-4 w-4 mr-1.5" />
                {{ $t('occurrences.viewBoard') }}
              </ToggleGroupItem>
            </ToggleGroup>
          </div>
        </template>
      </PageHeader>

      <TabsContent value="open" class="flex-1 min-h-0">
        <ScrollArea orientation="vertical" class="flex-1 h-full">
          <div class="p-6">
            <div v-if="openKind === null" class="max-w-3xl space-y-4">
              <div>
                <h2 class="text-lg font-semibold">{{ $t('occurrences.internal.chooseTitle') }}</h2>
                <p class="text-sm text-muted-foreground">{{ $t('occurrences.internal.chooseHint') }}</p>
              </div>
              <div class="grid gap-4 sm:grid-cols-2">
                <button type="button" data-testid="open-kind-service" class="text-left rounded-lg border p-5 hover:border-primary hover:bg-accent/40 transition-colors" @click="openKind = 'service'">
                  <Headphones class="h-6 w-6 mb-3 text-violet-500" aria-hidden="true" />
                  <div class="font-medium">{{ $t('occurrences.internal.serviceName') }}</div>
                  <p class="text-sm text-muted-foreground mt-1">{{ $t('occurrences.internal.serviceDesc') }}</p>
                </button>
                <button type="button" data-testid="open-kind-internal" class="text-left rounded-lg border p-5 hover:border-primary hover:bg-accent/40 transition-colors" @click="openKind = 'internal'">
                  <Building2 class="h-6 w-6 mb-3 text-emerald-500" aria-hidden="true" />
                  <div class="font-medium">{{ $t('occurrences.internal.internalName') }}</div>
                  <p class="text-sm text-muted-foreground mt-1">{{ $t('occurrences.internal.internalDesc') }}</p>
                </button>
              </div>
            </div>
            <template v-else>
              <Button variant="ghost" size="sm" class="mb-3" @click="openKind = null">
                <ArrowLeft class="h-4 w-4 mr-1.5" />{{ $t('occurrences.internal.back') }}
              </Button>
              <OpenProtocolForm v-if="openKind === 'service'" />
              <OpenInternalTicketForm v-else @cancel="openKind = null" />
            </template>
          </div>
        </ScrollArea>
      </TabsContent>

      <TabsContent value="list" class="flex-1 min-h-0">
    <ErrorState
      v-if="error"
      :title="$t('common.loadErrorTitle')"
      :description="$t('common.loadErrorDescription')"
      :retry-label="$t('common.retryLoad')"
      class="flex-1"
      @retry="fetchOccurrences"
    />

    <!-- Board: the Kanban takes the whole area, no card behind it. -->
    <div v-else-if="mode === 'board'" class="h-full">
      <OccurrenceBoard :protocol="searchQuery || undefined" />
    </div>

    <!-- List: the table keeps its card. -->
    <ScrollArea v-else orientation="vertical" class="flex-1 h-full">
      <div class="p-6 max-md:p-3">
        <Card>
          <CardContent class="pt-6">
            <div id="occurrences-list">
              <DataTable
                :items="store.occurrences"
                :columns="columns"
                :is-loading="store.isLoading"
                :empty-icon="ClipboardList"
                :empty-title="searchQuery || stageFilter !== 'all' ? $t('occurrences.noMatchingOccurrences') : $t('occurrences.noOccurrencesYet')"
                :empty-description="searchQuery || stageFilter !== 'all' ? $t('occurrences.noMatchingOccurrencesDesc') : $t('occurrences.noOccurrencesYetDesc')"
                server-pagination
                :current-page="currentPage"
                :total-items="totalItems"
                :page-size="pageSize"
                item-name="occurrences"
                @page-change="handlePageChange"
              >
                <template #cell-protocol_number="{ item: occ }">
                  <div class="cursor-pointer font-mono text-sm" @click="goToDetail(occ)">
                    {{ occ.protocol_number }}
                    <Badge v-if="occ.kind === 'internal'" variant="secondary" class="ml-2 align-middle">{{ $t('occurrences.internal.badge') }}</Badge>
                  </div>
                </template>
                <template #cell-title="{ item: occ }">
                  <div class="cursor-pointer font-medium truncate max-w-[240px]" @click="goToDetail(occ)">
                    {{ occ.title }}
                  </div>
                </template>
                <template #cell-contact_name="{ item: occ }">
                  <div class="cursor-pointer" @click="goToDetail(occ)">
                    {{ occ.kind === 'internal' ? (occ.opened_by_name || '—') : occ.contact_name }}
                  </div>
                </template>
                <template #cell-contact_phone="{ item: occ }">
                  <div class="cursor-pointer text-muted-foreground" @click="goToDetail(occ)">
                    {{ occ.contact_phone }}
                  </div>
                </template>
                <template #cell-stage_name="{ item: occ }">
                  <div class="cursor-pointer" @click="goToDetail(occ)">
                    <Badge
                      variant="outline"
                      :style="{ borderColor: store.stageColor(occ.stage_id), color: store.stageColor(occ.stage_id) }"
                    >{{ occ.stage_name }}</Badge>
                  </div>
                </template>
                <template #cell-unit_name="{ item: occ }">
                  <div class="cursor-pointer text-muted-foreground" @click="goToDetail(occ)">
                    {{ occ.unit_name || '—' }}
                  </div>
                </template>
                <template #cell-sla="{ item: occ }">
                  <div class="cursor-pointer" @click="goToDetail(occ)">
                    <Badge v-if="slaStatus(occ) === 'overdue'" variant="destructive">{{ $t('occurrences.slaOverdue') }}</Badge>
                    <Badge v-else-if="slaStatus(occ) === 'on_time'" variant="outline">{{ $t('occurrences.slaOnTime') }}</Badge>
                    <span v-else class="text-muted-foreground">{{ $t('occurrences.slaNone') }}</span>
                  </div>
                </template>
                <template #cell-assigned_user_name="{ item: occ }">
                  <div class="cursor-pointer text-muted-foreground" @click="goToDetail(occ)">
                    {{ occ.assigned_user_name || $t('occurrences.unassigned') }}
                  </div>
                </template>
                <template #cell-opened_at="{ item: occ }">
                  <div class="cursor-pointer text-muted-foreground" @click="goToDetail(occ)">
                    {{ formatDate(occ.opened_at) }}
                  </div>
                </template>
              </DataTable>
            </div>
          </CardContent>
        </Card>
      </div>
    </ScrollArea>
      </TabsContent>
      </div>
    </Tabs>
  </div>
</template>
