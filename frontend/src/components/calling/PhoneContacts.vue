<script setup lang="ts">
// Colleagues who can be called on their extension: first the ones of the agent's own unit.
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Phone } from 'lucide-vue-next'
import { softphoneService, type SipContact } from '@/services/api'
import { useSoftphoneStore } from '@/stores/softphone'
import { SearchInput } from '@/components/shared'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { getInitials } from '@/lib/utils'

defineProps<{ ready: boolean }>()
const { t } = useI18n()
const softphone = useSoftphoneStore()

const contacts = ref<SipContact[]>([])
const unitId = ref<string | null>(null)
const scope = ref<'unit' | 'all'>('unit')
const search = ref('')
const state = ref<'loading' | 'ready' | 'failed'>('loading')

const plain = (s: string) => s.normalize('NFD').replace(/\p{M}/gu, '').toLowerCase()
const shown = computed(() => {
  const q = plain(search.value.trim())
  return contacts.value.filter(c =>
    (scope.value === 'all' || (!!unitId.value && c.unit_id === unitId.value)) && (!q || plain(c.name).includes(q) || c.extension.includes(q)))
})
const emptyText = computed(() => {
  if (scope.value === 'all' || search.value) return t('phone.contactsEmpty')
  return t(unitId.value ? 'phone.contactsEmptyUnit' : 'phone.contactsNoUnit')
})

async function load() {
  state.value = 'loading'
  try {
    const { data } = (await softphoneService.contacts()).data
    contacts.value = data.contacts
    unitId.value = data.unit_id
    if (!data.unit_id) scope.value = 'all'
    state.value = 'ready'
  } catch {
    state.value = 'failed'
  }
}
onMounted(load)
</script>

<template>
  <section class="rounded-3xl bg-card p-4 shadow-lg ring-1 ring-black/5 dark:ring-white/10" :aria-label="t('phone.contactsTab')" data-testid="phone-contacts">
    <div class="flex items-center gap-1 border-b pb-3" role="group" :aria-label="t('phone.contactsTab')">
      <button
        v-for="s in (['unit', 'all'] as const)"
        :key="s"
        type="button"
        class="h-10 rounded-full px-4 text-sm font-medium transition"
        :class="scope === s ? 'bg-emerald-600 text-white' : 'text-muted-foreground hover:bg-muted'"
        :aria-pressed="scope === s"
        @click="scope = s"
      >
        {{ t(s === 'unit' ? 'phone.myUnit' : 'phone.allUnits') }}
      </button>
    </div>
    <SearchInput v-model="search" :placeholder="t('phone.searchContacts')" class="mt-3 w-full" />

    <div v-if="state === 'loading'" class="mt-3 space-y-2"><Skeleton v-for="i in 4" :key="i" class="h-14 w-full rounded-xl" /></div>
    <div v-else-if="state === 'failed'" class="py-8 text-center text-sm text-muted-foreground" role="alert">
      <p>{{ t('phone.contactsFailed') }}</p>
      <Button variant="outline" size="sm" class="mt-3" @click="load">{{ t('common.retryLoad') }}</Button>
    </div>
    <p v-else-if="!shown.length" class="px-4 py-8 text-center text-sm text-muted-foreground">{{ emptyText }}</p>
    <ul v-else class="mt-2 lg:max-h-[26rem] lg:overflow-y-auto">
      <li v-for="c in shown" :key="c.user_id" class="flex items-center gap-3 rounded-xl px-2 py-2 hover:bg-muted/60">
        <span class="relative flex h-10 w-10 shrink-0 items-center justify-center rounded-full bg-muted text-xs font-semibold text-foreground" aria-hidden="true">
          {{ getInitials(c.name) }}
          <span class="absolute bottom-0 right-0 h-3 w-3 rounded-full border-2 border-card" :class="c.online ? 'bg-emerald-500' : 'bg-zinc-400'" />
        </span>
        <div class="min-w-0 flex-1">
          <p class="truncate text-sm font-medium text-foreground">{{ c.name }}<span class="sr-only">, {{ t(c.online ? 'phone.online' : 'phone.offline') }}</span></p>
          <p class="truncate text-xs text-muted-foreground">
            <span class="tabular-nums">{{ c.extension }}</span><template v-if="c.department"> · {{ c.department }}</template><template v-if="scope === 'all' && c.unit"> · {{ c.unit }}</template>
          </p>
        </div>
        <Button
          size="icon"
          class="h-11 w-11 shrink-0 rounded-full bg-emerald-600 text-white hover:bg-emerald-700"
          :disabled="!ready"
          :aria-label="t('phone.callContact', { name: c.name })"
          @click="softphone.dial(c.extension, { name: c.name })"
        >
          <Phone class="h-4 w-4" aria-hidden="true" />
        </Button>
      </li>
    </ul>
  </section>
</template>
