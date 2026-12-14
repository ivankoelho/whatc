import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'

const api = vi.hoisted(() => ({
  config: vi.fn(), createCall: vi.fn(), updateCall: vi.fn(), heartbeat: vi.fn(),
}))
const perms = vi.hoisted(() => ({ denied: [] as string[] }))
const toastError = vi.hoisted(() => vi.fn())
vi.mock('@/services/api', () => ({
  softphoneService: api,
  callLogsService: {}, ivrFlowsService: {}, callTransfersService: {},
  outgoingCallsService: { getICEServers: vi.fn(async () => ({ data: { ice_servers: [] } })) },
}))
vi.mock('vue-sonner', () => ({ toast: { success: vi.fn(), error: toastError } }))
vi.mock('@/i18n', () => ({ i18n: { global: { t: (k: string) => k } } }))
vi.mock('@/stores/auth', () => ({
  useAuthStore: () => ({ hasPermission: (r: string, a: string) => !perms.denied.includes(`${r}:${a}`) }),
}))

import { agentCallHeld, reserveAgentCall } from '@/lib/agent-call-lock'
import { toDialable } from '@/services/verto'
import { useCallingStore } from '@/stores/calling'
import { outcome, useSoftphoneStore } from './softphone'

const flush = () => new Promise(r => setTimeout(r, 5))

// The provider: answers the protocol and lets the test push messages.
class FakeServer {
  static last: FakeServer
  static opened = 0
  static refuse = false
  readyState = 1
  sent: any[] = []
  onopen?: () => void
  onmessage?: (e: { data: string }) => void
  onclose?: () => void
  constructor() {
    FakeServer.last = this
    FakeServer.opened++
    queueMicrotask(() => this.onopen?.())
  }
  send(raw: string) {
    const m = JSON.parse(raw)
    this.sent.push(m)
    if (!m.method) return
    const error = m.method === 'login' && FakeServer.refuse ? { code: -32001, message: 'Authentication Failure' } : undefined
    queueMicrotask(() => this.onmessage?.({ data: JSON.stringify({ jsonrpc: '2.0', id: m.id, ...(error ? { error } : { result: {} }) }) }))
  }
  close() { this.readyState = 3; this.onclose?.() }
  push(method: string, params: object) { this.onmessage?.({ data: JSON.stringify({ jsonrpc: '2.0', id: 9000, method, params }) }) }
  of(method: string) { return this.sent.filter(m => m.method === method) }
}

const stopTrack = vi.fn()
let micDenied = false

class FakePeer {
  static last: FakePeer
  signalingState = 'stable'
  iceGatheringState = 'complete'
  connectionState = 'new'
  localDescription = { sdp: 'local-sdp' }
  remote: any = null
  onconnectionstatechange?: () => void
  constructor() { FakePeer.last = this }
  addTrack() {}
  async createOffer() { return { type: 'offer', sdp: '' } }
  async createAnswer() { return { type: 'answer', sdp: '' } }
  async setLocalDescription(d: { type: string }) { if (d.type === 'offer') this.signalingState = 'have-local-offer' }
  async setRemoteDescription(d: { type: string }) { this.remote = d; if (d.type === 'answer') this.signalingState = 'stable' }
  close() {}
}

// One browser shared by "tabs": same semantics as the Web Locks API for what is used here.
class FakeLocks {
  held = new Map<string, boolean>()
  queue = new Map<string, (() => void)[]>()
  async request(name: string, opts: any, run: (lock: unknown) => unknown) {
    if (this.held.get(name)) {
      if (opts.ifAvailable) return run(null)
      await new Promise<void>((resolve, reject) => {
        this.queue.set(name, [...(this.queue.get(name) ?? []), resolve])
        opts.signal?.addEventListener('abort', () => reject(new Error('aborted')))
      })
    }
    this.held.set(name, true)
    try { return await run({ name }) } finally {
      this.held.set(name, false)
      this.queue.get(name)?.shift()?.()
    }
  }
}
let locks: FakeLocks

beforeEach(() => {
  vi.clearAllMocks()
  setActivePinia(createPinia())
  FakeServer.refuse = false
  FakeServer.opened = 0
  micDenied = false
  perms.denied = []
  locks = new FakeLocks()
  api.config.mockResolvedValue({ data: { data: { configured: true, wss_url: 'wss://pbx', domain: 'pbx', username: '1001', password: 'secret', display_name: '' } } })
  api.createCall.mockResolvedValue({ data: { data: { id: 'log-1' } } })
  api.updateCall.mockResolvedValue({})
  vi.stubGlobal('WebSocket', FakeServer)
  vi.stubGlobal('RTCPeerConnection', FakePeer)
  vi.stubGlobal('Audio', class { srcObject = null; play = async () => undefined })
  vi.stubGlobal('navigator', {
    locks,
    mediaDevices: {
      getUserMedia: async () => {
        if (micDenied) throw Object.assign(new Error('x'), { name: 'NotAllowedError' })
        const track = { enabled: true, stop: stopTrack }
        return { getTracks: () => [track], getAudioTracks: () => [track] }
      },
    },
  })
})

let store: ReturnType<typeof useSoftphoneStore>
async function registered() {
  store = useSoftphoneStore()
  await store.start()
  await flush()
  expect(store.status).toBe('registered')
}
afterEach(async () => {
  store?.stop()
  await flush()
  expect(agentCallHeld.value).toBe(false) // no test may leak the reservation
  vi.unstubAllGlobals()
})

const reported = () => api.updateCall.mock.calls.map(c => c[1].status)
const lastReport = () => api.updateCall.mock.calls.at(-1)?.[1]

describe('registration', () => {
  it('a refused password is not retried', async () => {
    FakeServer.refuse = true
    store = useSoftphoneStore()
    await store.start()
    await flush()
    expect(store.status).toBe('refused')
    await new Promise(r => setTimeout(r, 1100))
    expect(FakeServer.opened).toBe(1)
  })

  it('reconnects with the same session after the connection drops', async () => {
    await registered()
    const sessid = FakeServer.last.of('login')[0].params.sessid
    FakeServer.last.close()
    expect(store.status).toBe('reconnecting')
    await new Promise(r => setTimeout(r, 1100))
    expect(store.status).toBe('registered')
    expect(FakeServer.last.of('login')[0].params.sessid).toBe(sessid)
  })

  it('does nothing without permission or extension, and says so without the lock API', async () => {
    store = useSoftphoneStore()
    perms.denied = ['sip_calls:read']
    await store.start()
    expect(api.config).not.toHaveBeenCalled()
    perms.denied = []
    api.config.mockResolvedValueOnce({ data: { data: { configured: false } } })
    await store.start()
    expect(store.status).toBe('none')
    vi.stubGlobal('navigator', {})
    await store.start()
    expect(store.status).toBe('unsupported')
    expect(FakeServer.opened).toBe(0)
  })

  it('a second tab waits for the first and then takes over', async () => {
    await registered()
    setActivePinia(createPinia())
    const other = useSoftphoneStore()
    await other.start()
    await flush()
    expect(other.status).toBe('other_tab')
    expect(FakeServer.opened).toBe(1)
    store.stop()
    await flush()
    expect(other.status).toBe('registered')
    other.stop()
  })

  it('stop during the configuration request does not connect', async () => {
    store = useSoftphoneStore()
    const starting = store.start()
    store.stop()
    await starting
    await flush()
    expect(FakeServer.opened).toBe(0)
  })
})

describe('outgoing call', () => {
  it('goes from dialing to ended and reports each step in order', async () => {
    await registered()
    await store.dial('+55 (73) 99999-0000', { name: 'Ana', contactId: 'c1' })
    const { sdp, dialogParams } = FakeServer.last.of('verto.invite')[0].params
    expect(sdp).toBe('local-sdp')
    expect(dialogParams.destination_number).toBe('73999990000')
    expect(store.callState).toBe('dialing')

    const callID = dialogParams.callID
    FakeServer.last.push('verto.media', { callID, sdp: 'early' })
    await flush()
    expect(store.callState).toBe('ringing')
    FakeServer.last.push('verto.answer', { callID })
    await flush()
    expect(store.callState).toBe('active')
    expect(FakePeer.last.remote.sdp).toBe('early')
    store.toggleMute()
    expect(store.muted).toBe(true)

    FakeServer.last.push('verto.bye', { callID, cause: 'NORMAL_CLEARING' })
    await flush()
    expect(store.callState).toBe('idle')
    expect(stopTrack).toHaveBeenCalled()
    expect(api.createCall.mock.calls[0][0]).toMatchObject({ direction: 'outgoing', phone: '73999990000', contact_id: 'c1', provider_call_id: callID })
    expect(reported()).toEqual(['ringing', 'answered', 'completed'])
    expect(lastReport()).toMatchObject({ disconnected_by: 'client' })
  })

  it('the agent gives up: sent to the provider and recorded as cancelled', async () => {
    await registered()
    await store.dial('1002')
    store.hangup()
    await flush()
    expect(FakeServer.last.of('verto.bye')).toHaveLength(1)
    expect(lastReport()).toMatchObject({ status: 'completed', outcome_reason: 'cancelled', disconnected_by: 'agent' })
  })

  it('without a microphone it ends as failed and frees the agent', async () => {
    await registered()
    micDenied = true
    await store.dial('1002')
    await flush()
    expect(store.callState).toBe('idle')
    expect(lastReport()).toMatchObject({ status: 'failed', error_message: 'MICROPHONE' })
    expect(toastError).toHaveBeenCalledWith('phone.noMicrophone')
  })

  it('is blocked while a WhatsApp call is on, and blocks one while it is on', async () => {
    await registered()
    const release = await reserveAgentCall()
    await store.dial('1002')
    expect(FakeServer.last.of('verto.invite')).toHaveLength(0)
    expect(toastError).toHaveBeenCalledWith('phone.busyOtherCall')
    release!()
    await flush()

    await store.dial('1002')
    await expect(useCallingStore().makeOutgoingCall('c', 'n', 'acc')).rejects.toThrow('phone.busyOtherCall')
    expect(store.callState).toBe('dialing') // the refused attempt did not free our reservation
    expect(agentCallHeld.value).toBe(true)
  })

  it('a WhatsApp call that fails to start frees the agent', async () => {
    await registered()
    micDenied = true
    await expect(useCallingStore().makeOutgoingCall('c', 'n', 'acc')).rejects.toThrow()
    expect(agentCallHeld.value).toBe(false)
  })

  it('a history failure does not disturb the call', async () => {
    await registered()
    api.createCall.mockRejectedValue({ response: { status: 409 } })
    await store.dial('1002')
    const callID = FakeServer.last.of('verto.invite')[0].params.dialogParams.callID
    FakeServer.last.push('verto.answer', { callID, sdp: 'x' })
    await flush()
    expect(store.callState).toBe('active')
    expect(api.updateCall).not.toHaveBeenCalled()
  })

  it('a call in progress survives a drop of the signalling', async () => {
    await registered()
    await store.dial('1002')
    const callID = FakeServer.last.of('verto.invite')[0].params.dialogParams.callID
    FakeServer.last.push('verto.answer', { callID, sdp: 'x' })
    await flush()
    FakeServer.last.close()
    expect(store.callState).toBe('active')
  })
})

describe('incoming call', () => {
  const ring = async (callID = 'in-1') => {
    FakeServer.last.push('verto.invite', { callID, sdp: 'offer', caller_id_number: '73988887777', caller_id_name: 'Bia' })
    await flush()
  }

  it('rings, is answered and ended by the agent', async () => {
    await registered()
    await ring()
    expect(store.callState).toBe('incoming')
    expect(store.remoteNumber).toBe('73988887777')
    await store.accept()
    expect(store.callState).toBe('active')
    expect(FakeServer.last.of('verto.answer')[0].params).toMatchObject({ sdp: 'local-sdp', dialogParams: { callID: 'in-1' } })
    store.hangup()
    await flush()
    expect(reported()).toEqual(['answered', 'completed'])
    expect(lastReport()).toMatchObject({ disconnected_by: 'agent' })
  })

  it('refused by the agent, or given up by the caller', async () => {
    await registered()
    await ring()
    store.hangup()
    await flush()
    expect(FakeServer.last.of('verto.bye')[0].params.cause).toBe('CALL_REJECTED')
    expect(lastReport()).toMatchObject({ status: 'rejected', disconnected_by: 'agent' })
    await ring('in-2')
    FakeServer.last.push('verto.bye', { callID: 'in-2', cause: 'ORIGINATOR_CANCEL' })
    await flush()
    expect(store.callState).toBe('idle')
    expect(lastReport()).toMatchObject({ status: 'missed' })
  })

  it('during another call it is refused as busy and the current one stays', async () => {
    await registered()
    await ring()
    await store.accept()
    await ring('in-2')
    expect(store.callState).toBe('active')
    expect(FakeServer.last.of('verto.bye').map(m => [m.params.dialogParams.callID, m.params.cause])).toEqual([['in-2', 'USER_BUSY']])
    expect(lastReport()).toEqual({ status: 'missed', outcome_reason: 'busy', disconnected_by: 'system' })
  })

  it('during a WhatsApp call it is refused, and the next one rings', async () => {
    await registered()
    const release = await reserveAgentCall()
    await ring()
    expect(store.callState).toBe('idle')
    release!()
    await flush()
    await ring('in-2')
    expect(store.callState).toBe('incoming')
  })
})

describe('pure rules', () => {
  it('maps the ending to the history', () => {
    expect(outcome('outgoing', false, false, 'USER_BUSY').status).toBe('rejected')
    expect(outcome('outgoing', false, false, 'NO_ANSWER').status).toBe('missed')
    expect(outcome('outgoing', false, false, 'NORMAL_CLEARING').status).toBe('failed')
    expect(outcome('incoming', false, false, 'NORMAL_CLEARING').status).toBe('missed')
    expect(outcome('outgoing', true, true, 'MEDIA_TIMEOUT')).toMatchObject({ status: 'failed', disconnected_by: 'system' })
  })

  it('keeps only what the provider dials', () => {
    expect(toDialable('5573999990000')).toBe('73999990000')
    expect(toDialable('+557333330000')).toBe('7333330000')
    expect(toDialable('9653')).toBe('9653')
    expect(toDialable('55999990000')).toBe('55999990000') // area code 55, no country code
    expect(toDialable('abc')).toBe('')
  })
})
