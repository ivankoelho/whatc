<script setup lang="ts">
// Phone (softphone) call banner. Mounted once per layout: it also owns the life of the
// registration, so signing out (which unmounts the layout) unregisters the extension.
import { computed, onMounted, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { useSoftphoneStore } from '@/stores/softphone'
import { Button } from '@/components/ui/button'
import { Mic, MicOff, Phone, PhoneIncoming, PhoneOff } from 'lucide-vue-next'

const { t } = useI18n()
const store = useSoftphoneStore()

const title = computed(() => store.remoteName || store.remoteNumber || t('phone.unknownNumber'))
const clock = computed(() => {
  const two = (n: number) => String(n).padStart(2, '0')
  return `${two(Math.floor(store.duration / 60))}:${two(store.duration % 60)}`
})

// Without this the provider holds the line for a page that no longer exists.
const leave = () => store.stop()
const back = (e: PageTransitionEvent) => { if (e.persisted) void store.start() }
const confirmLeave = (e: BeforeUnloadEvent) => { if (store.callState !== 'idle') e.preventDefault() }

onMounted(() => {
  void store.start()
  window.addEventListener('pagehide', leave)
  window.addEventListener('pageshow', back)
  window.addEventListener('beforeunload', confirmLeave)
})
onUnmounted(() => {
  window.removeEventListener('pagehide', leave)
  window.removeEventListener('pageshow', back)
  window.removeEventListener('beforeunload', confirmLeave)
  store.stop()
})
</script>

<template>
  <Teleport to="body">
    <div
      v-if="store.callState !== 'idle'"
      role="region"
      :aria-label="t('phone.panelTitle')"
      data-testid="softphone-panel"
      class="fixed left-1/2 top-4 z-50 flex w-[min(26rem,calc(100vw-1.5rem))] -translate-x-1/2 items-center gap-3 rounded-2xl border border-zinc-700 bg-zinc-900 p-3 pl-4 text-zinc-100 shadow-2xl"
    >
      <component
        :is="store.callState === 'incoming' ? PhoneIncoming : Phone"
        class="h-5 w-5 shrink-0 text-green-400"
        :class="{ 'animate-pulse motion-reduce:animate-none': store.callState !== 'active' }"
        aria-hidden="true"
      />
      <div class="min-w-0 flex-1" :role="store.callState === 'incoming' ? 'alert' : 'status'" aria-atomic="true">
        <p class="truncate text-sm font-medium">{{ title }}</p>
        <p class="truncate text-xs text-zinc-400">
          <template v-if="store.remoteName && store.remoteNumber">{{ store.remoteNumber }} · </template>{{ t(`phone.state.${store.callState}`) }}
        </p>
      </div>
      <span v-if="store.callState === 'active'" class="font-mono text-sm tabular-nums" role="timer" aria-live="off">{{ clock }}</span>
      <Button
        v-if="store.callState === 'active'"
        variant="ghost"
        size="icon"
        class="h-10 w-10 shrink-0 rounded-full border !text-zinc-200"
        :class="store.muted ? '!border-red-700 !bg-red-900/40 hover:!bg-red-900/60' : '!border-zinc-600 !bg-zinc-800 hover:!bg-zinc-700'"
        :aria-label="t(store.muted ? 'callTransfers.unmute' : 'callTransfers.mute')"
        :aria-pressed="store.muted"
        @click="store.toggleMute()"
      >
        <MicOff v-if="store.muted" class="h-4 w-4 !text-red-400" aria-hidden="true" />
        <Mic v-else class="h-4 w-4" aria-hidden="true" />
      </Button>
      <Button
        v-if="store.callState === 'incoming'"
        variant="ghost"
        size="icon"
        class="h-10 w-10 shrink-0 rounded-full !bg-green-600 !text-white hover:!bg-green-500"
        :aria-label="t('phone.answer')"
        @click="store.accept()"
      >
        <Phone class="h-4 w-4" aria-hidden="true" />
      </Button>
      <Button
        variant="ghost"
        size="icon"
        class="h-10 w-10 shrink-0 rounded-full !bg-red-600 !text-white hover:!bg-red-500"
        :aria-label="t(store.callState === 'incoming' ? 'phone.reject' : 'callTransfers.hangup')"
        @click="store.hangup()"
      >
        <PhoneOff class="h-4 w-4" aria-hidden="true" />
      </Button>
    </div>
  </Teleport>
</template>
