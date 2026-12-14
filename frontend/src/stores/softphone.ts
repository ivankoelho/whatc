import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import { toast } from 'vue-sonner'
import { i18n } from '@/i18n'
import { softphoneService, type SipCallEvent } from '@/services/api'
import { toDialable, VertoClient, type Registration } from '@/services/verto'
import { locksSupported, reserveAgentCall } from '@/lib/agent-call-lock'
import { useAuthStore } from '@/stores/auth'
import { useCallingStore } from '@/stores/calling'

/** `none`: no extension. `other_tab`: another tab owns the registration. */
export type SoftphoneStatus = Registration | 'none' | 'other_tab' | 'unsupported'
export type SoftphoneCallState = 'idle' | 'dialing' | 'ringing' | 'incoming' | 'connecting' | 'active'

interface CurrentCall {
  id: string
  direction: 'incoming' | 'outgoing'
  number: string
  name: string
  answered: boolean
  release: () => void
  history: History
}

const HEARTBEAT_MS = 30000
const RETRY_MS = [1000, 4000]

/** Reports one call to the server, in order and with retries. A failure never disturbs the call. */
class History {
  private chain: Promise<string | null>
  private readonly heartbeat: ReturnType<typeof setInterval>

  constructor(direction: 'incoming' | 'outgoing', phone: string, providerCallId: string, contactId?: string) {
    const body = {
      client_call_ref: crypto.randomUUID(), // before anything else: refused and missed calls have one too
      direction, provider_call_id: providerCallId, contact_id: contactId,
      phone: phone.replace(/[^0-9A-Za-z+*#._-]/g, '').slice(0, 50) || 'anonymous',
    }
    this.chain = this.retry(() => softphoneService.createCall(body).then(r => r.data.data.id))
    this.heartbeat = setInterval(() => {
      void this.chain.then(async (id) => { if (id) await softphoneService.heartbeat(id) }).catch(() => {})
    }, HEARTBEAT_MS)
  }

  report(event: SipCallEvent) {
    if (event.status !== 'ringing' && event.status !== 'answered') clearInterval(this.heartbeat)
    this.chain = this.chain.then(async (id) => {
      if (id) await this.retry(() => softphoneService.updateCall(id, event))
      return id
    })
  }

  private async retry<T>(run: () => Promise<T>): Promise<T | null> {
    for (let i = 0; ; i++) {
      try {
        return await run()
      } catch (e) {
        const status = (e as { response?: { status?: number } }).response?.status
        if (i >= RETRY_MS.length || (status && status < 500)) {
          console.warn('[Softphone] call history not recorded', status ?? 'network')
          return null
        }
        await new Promise(r => setTimeout(r, RETRY_MS[i]))
      }
    }
  }
}

const REFUSED = ['USER_BUSY', 'CALL_REJECTED']
const UNANSWERED = ['NO_ANSWER', 'NO_USER_RESPONSE', 'ALLOTTED_TIMEOUT', 'ORIGINATOR_CANCEL']

/** How a call that ended goes to the history. `local`: this agent ended it. */
export function outcome(direction: 'incoming' | 'outgoing', answered: boolean, local: boolean, cause: string): SipCallEvent {
  const by = local ? 'agent' as const : 'client' as const
  if (cause === 'MEDIA_TIMEOUT' || cause === 'INCOMPATIBLE_DESTINATION') return { status: 'failed', disconnected_by: 'system', error_message: cause }
  if (answered) return { status: 'completed', disconnected_by: by }
  if (direction === 'incoming') return { status: local ? 'rejected' : 'missed', disconnected_by: by }
  if (local) return { status: 'completed', disconnected_by: by, outcome_reason: 'cancelled' }
  if (REFUSED.includes(cause)) return { status: 'rejected', disconnected_by: by }
  if (UNANSWERED.includes(cause)) return { status: 'missed', disconnected_by: by }
  return { status: 'failed', disconnected_by: 'system', error_message: cause }
}

export const useSoftphoneStore = defineStore('softphone', () => {
  const t = i18n.global.t
  const status = ref<SoftphoneStatus>('none')
  const callState = ref<SoftphoneCallState>('idle')
  const remoteNumber = ref('')
  const remoteName = ref('')
  const muted = ref(false)
  const duration = ref(0)
  const canDial = computed(() => status.value === 'registered' && useAuthStore().hasPermission('sip_calls', 'write'))

  // Outside the reactive state on purpose: the client holds the password.
  let client: VertoClient | null = null
  let call: CurrentCall | null = null
  let localHangup = false
  let timer: ReturnType<typeof setInterval> | null = null
  let session: AbortController | null = null
  let releaseRegistration = () => {}

  async function start() {
    stop()
    if (!useAuthStore().hasPermission('sip_calls', 'read')) return
    const mine = session = new AbortController()
    const gone = () => mine.signal.aborted
    let config
    try {
      config = (await softphoneService.config()).data.data
    } catch {
      return // not set up is the safe reading; the next page load tries again
    }
    if (gone() || !config.configured) return
    if (!locksSupported()) {
      status.value = 'unsupported'
      return
    }
    const { wss_url, domain, username, password, display_name } = config
    status.value = 'other_tab' // until the registration lock is ours
    navigator.locks.request('whatc-softphone-registration', { signal: mine.signal }, () => {
      if (gone()) return
      client = new VertoClient(
        { wssUrl: wss_url, domain, username, password, displayName: display_name },
        {
          onRegistration: (s) => { if (!gone()) status.value = s },
          onIncoming: (id, number, name) => { void incoming(id, number, name) },
          onRinging: (id) => {
            if (call?.id !== id || call.answered) return
            callState.value = 'ringing'
            useCallingStore().startRingTone()
            call.history.report({ status: 'ringing' })
          },
          onEarlyMedia: (id) => {
            if (call?.id !== id || call.answered) return
            useCallingStore().stopRingTone() // the provider plays its own
            callState.value = 'ringing'
            call.history.report({ status: 'ringing' })
          },
          onAnswered: answered,
          onEnded: ended,
          onAudioBlocked: () => toast.error(t('phone.audioBlocked')),
        },
        () => useCallingStore().getICEServers(),
      )
      client.start()
      return new Promise<void>((resolve) => { releaseRegistration = resolve })
    }).catch(() => {}) // aborted while waiting for the other tab
  }

  /** Logout, organization switch or page leave: hangs up, unregisters and frees both locks. */
  function stop() {
    localHangup = true
    client?.stop()
    localHangup = false
    client = null
    session?.abort()
    session = null
    releaseRegistration()
    releaseRegistration = () => {}
    status.value = 'none'
  }

  async function dial(phone: string, opts: { name?: string; contactId?: string } = {}) {
    const number = toDialable(phone)
    if (!client || !canDial.value || !number) return
    const using = client
    const release = await reserveAgentCall()
    if (!release) {
      toast.error(t('phone.busyOtherCall'))
      return
    }
    if (client !== using || !canDial.value) { // stopped or disconnected while waiting for the reservation
      release()
      return
    }
    const id = crypto.randomUUID()
    const mine = open({ id, direction: 'outgoing', number, name: opts.name ?? '', release }, opts.contactId)
    callState.value = 'dialing'
    try {
      await using.dial(id, number)
    } catch (e) {
      if (call !== mine) return // hung up meanwhile
      fail(e)
    }
  }

  async function incoming(id: string, number: string, name: string) {
    const using = client
    // Reserved while it rings, so nothing else can start in the middle of the answer.
    const release = call ? null : await reserveAgentCall()
    if (!release || client !== using) {
      release?.()
      new History('incoming', number, id).report({ status: 'missed', outcome_reason: 'busy', disconnected_by: 'system' })
      using?.refuseBusy(id, number)
      return
    }
    if (!using?.has(id)) { // the caller gave up during the reservation
      release()
      new History('incoming', number, id).report({ status: 'missed', disconnected_by: 'client' })
      return
    }
    open({ id, direction: 'incoming', number, name, release })
    callState.value = 'incoming'
    useCallingStore().startRingTone()
  }

  function open(c: Omit<CurrentCall, 'answered' | 'history'>, contactId?: string): CurrentCall {
    remoteNumber.value = c.number
    remoteName.value = c.name
    muted.value = false
    duration.value = 0
    call = { ...c, answered: false, history: new History(c.direction, c.number, c.id, contactId) }
    return call
  }

  async function accept() {
    const mine = call
    if (callState.value !== 'incoming' || !mine) return
    callState.value = 'connecting'
    useCallingStore().stopRingTone()
    try {
      await client!.answer()
    } catch (e) {
      if (call === mine) fail(e)
    }
  }

  function answered(id: string) {
    if (call?.id !== id || call.answered) return
    call.answered = true
    useCallingStore().stopRingTone()
    callState.value = 'active'
    call.history.report({ status: 'answered' })
    const startedAt = Date.now()
    timer = setInterval(() => { duration.value = Math.floor((Date.now() - startedAt) / 1000) }, 1000)
  }

  /** Hangs up, cancels the dialing or refuses the incoming call. */
  function hangup() {
    localHangup = true
    client?.hangup(callState.value === 'incoming' ? 'CALL_REJECTED' : 'NORMAL_CLEARING')
    localHangup = false
  }

  function ended(id: string, cause: string) {
    if (call?.id !== id) return
    const result = outcome(call.direction, call.answered, localHangup, cause)
    close(result)
    if (result.status === 'failed') toast.error(t('phone.providerEnded'), { description: cause })
  }

  function fail(e: unknown) {
    const name = (e as Error)?.name
    const noMic = name === 'NotAllowedError' || name === 'NotFoundError' || name === 'NotReadableError'
    close({ status: 'failed', disconnected_by: 'system', error_message: noMic ? 'MICROPHONE' : 'SETUP_FAILED' })
    toast.error(t(noMic ? 'phone.noMicrophone' : 'phone.callFailed'))
  }

  function close(result: SipCallEvent) {
    if (!call) return
    useCallingStore().stopRingTone()
    if (timer) clearInterval(timer)
    timer = null
    call.history.report(result)
    call.release()
    call = null
    callState.value = 'idle'
    muted.value = false
  }

  function toggleMute() {
    if (client) muted.value = client.toggleMute()
  }

  return { status, callState, remoteNumber, remoteName, muted, duration, canDial, start, stop, dial, accept, hangup, toggleMute }
})
