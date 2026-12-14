<script setup lang="ts">
// "Telefone": the dial pad and the colleagues who have an extension.
// The call itself lives in the softphone store (SoftphonePanel shows it on any page);
// here the agent only types the number and sees whether the extension is ready.
import { ref, computed } from 'vue'
import PhoneContacts from '@/components/calling/PhoneContacts.vue'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '@/stores/auth'
import { useSoftphoneStore } from '@/stores/softphone'
import { Button } from '@/components/ui/button'
import { Phone, Delete, Settings2, PhoneOff } from 'lucide-vue-next'

const { t } = useI18n()
const authStore = useAuthStore()
const isAdmin = computed(() => !!authStore.user?.is_super_admin || authStore.hasPermission('sip_extensions', 'write'))

const softphone = useSoftphoneStore()
const configured = computed(() => softphone.status !== 'none')
const ready = computed(() => softphone.canDial && softphone.callState === 'idle')

const number = ref('')
const mobileTab = ref<'keypad' | 'contacts'>('keypad') // side by side from lg up
const KEYS: { digit: string; letters: string }[] = [
  { digit: '1', letters: '' }, { digit: '2', letters: 'ABC' }, { digit: '3', letters: 'DEF' },
  { digit: '4', letters: 'GHI' }, { digit: '5', letters: 'JKL' }, { digit: '6', letters: 'MNO' },
  { digit: '7', letters: 'PQRS' }, { digit: '8', letters: 'TUV' }, { digit: '9', letters: 'WXYZ' },
  { digit: '*', letters: '' }, { digit: '0', letters: '+' }, { digit: '#', letters: '' },
]

function press(d: string) {
  if (number.value.length < 20) number.value += d
}
function backspace() {
  number.value = number.value.slice(0, -1)
}
// Typing in the field keeps only what a dial pad can send.
function onInput(e: Event) {
  const el = e.target as HTMLInputElement
  number.value = el.value.replace(/[^\d*#+]/g, '').slice(0, 20)
  el.value = number.value
}
</script>

<template>
  <div class="flex h-full items-start justify-center gap-8 overflow-y-auto bg-muted/40 px-4 py-4 max-lg:flex-col max-lg:items-center max-lg:justify-start max-lg:gap-4 lg:py-10">
    <div v-if="configured" class="flex w-full max-w-sm shrink-0 rounded-full bg-muted p-1 lg:hidden" role="group" :aria-label="t('nav.phone')">
      <button
        v-for="tab in (['keypad', 'contacts'] as const)"
        :key="tab"
        type="button"
        class="h-10 flex-1 rounded-full text-sm font-medium transition"
        :class="mobileTab === tab ? 'bg-card text-foreground shadow-sm' : 'text-muted-foreground'"
        :aria-pressed="mobileTab === tab"
        @click="mobileTab = tab"
      >
        {{ t(`phone.${tab}Tab`) }}
      </button>
    </div>

    <div class="w-full max-w-sm shrink-0" :class="{ 'max-lg:hidden': configured && mobileTab !== 'keypad' }">
      <!-- Status: honest about what works today -->
      <div
        v-if="!configured"
        class="mb-6 flex gap-3 rounded-2xl border border-amber-500/30 bg-amber-500/10 p-4 text-sm"
        role="status"
      >
        <PhoneOff class="mt-0.5 h-5 w-5 shrink-0 text-amber-600 dark:text-amber-300" aria-hidden="true" />
        <div>
          <p class="font-medium text-foreground">{{ t('phone.notConfiguredTitle') }}</p>
          <p class="mt-1 text-muted-foreground">{{ isAdmin ? t('phone.notConfiguredAdmin') : t('phone.notConfiguredAgent') }}</p>
          <p v-if="isAdmin" class="mt-2 flex items-center gap-1.5 text-xs text-muted-foreground">
            <Settings2 class="h-3.5 w-3.5" aria-hidden="true" />{{ t('phone.configPath') }}
          </p>
        </div>
      </div>

      <p
        v-else
        class="mb-4 flex items-center justify-center gap-2 text-sm text-muted-foreground"
        role="status"
        data-testid="softphone-status"
      >
        <span class="h-2 w-2 rounded-full" :class="softphone.status === 'registered' ? 'bg-emerald-500' : 'bg-amber-500'" aria-hidden="true" />
        {{ t(`phone.status.${softphone.status}`) }}
      </p>

      <div class="rounded-3xl bg-card p-6 shadow-lg max-lg:p-4 ring-1 ring-black/5 dark:ring-white/10">
        <label class="sr-only" for="dialer-number">{{ t('phone.numberLabel') }}</label>
        <div class="flex items-center gap-2 border-b pb-4 max-lg:pb-2">
          <input
            id="dialer-number"
            :value="number"
            inputmode="tel"
            autocomplete="off"
            :placeholder="t('phone.numberPlaceholder')"
            class="h-12 min-w-0 flex-1 bg-transparent text-center text-[26px] [@media(max-height:700px)]:max-lg:h-10 font-semibold tracking-wider text-foreground placeholder:text-base placeholder:font-normal placeholder:tracking-normal placeholder:text-muted-foreground focus:outline-none"
            @input="onInput"
            @keydown.enter="ready && softphone.dial(number)"
          >
          <button
            type="button"
            class="flex h-10 w-10 shrink-0 items-center justify-center rounded-full text-muted-foreground transition hover:bg-muted hover:text-foreground disabled:opacity-0"
            :disabled="!number"
            :aria-label="t('phone.backspace')"
            @click="backspace"
          >
            <Delete class="h-5 w-5" aria-hidden="true" />
          </button>
        </div>

        <div class="mx-auto mt-5 grid max-w-[18rem] grid-cols-3 justify-items-center gap-3 max-lg:mt-4 max-lg:gap-2" role="group" :aria-label="t('phone.keypad')">
          <button
            v-for="k in KEYS"
            :key="k.digit"
            type="button"
            class="flex h-[76px] w-[76px] flex-col max-lg:h-16 max-lg:w-16 [@media(max-height:700px)]:max-lg:h-12 items-center justify-center rounded-full bg-muted/70 transition hover:bg-muted active:scale-95 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            :aria-label="k.digit"
            @click="press(k.digit)"
          >
            <span class="text-[24px] font-medium leading-none text-foreground">{{ k.digit }}</span>
            <span class="mt-1 h-3 text-[10px] font-semibold tracking-[0.18em] text-muted-foreground">{{ k.letters }}</span>
          </button>
        </div>

        <div class="mt-6 flex justify-center max-lg:mt-4">
          <Button
            size="lg"
            class="h-16 w-16 rounded-full bg-emerald-600 max-lg:h-14 max-lg:w-14 p-0 text-white hover:bg-emerald-700"
            :disabled="!ready || !number"
            :aria-label="t('phone.call')"
            :title="configured ? t('phone.call') : t('phone.notConfiguredTitle')"
            @click="softphone.dial(number)"
          >
            <Phone class="h-6 w-6" aria-hidden="true" />
          </Button>
        </div>
      </div>
    </div>

    <PhoneContacts v-if="configured" class="w-full max-w-sm" :class="{ 'max-lg:hidden': mobileTab !== 'contacts' }" :ready="ready" />
  </div>
</template>
