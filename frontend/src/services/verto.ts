// Browser softphone transport: FreeSWITCH Verto (JSON-RPC over a secure WebSocket) plus one
// WebRTC peer connection. It knows nothing about the app; the softphone store gives it a
// meaning. Nothing from the protocol leaks past the events below, and neither the password
// nor any message body is ever logged.

export type Registration = 'offline' | 'connecting' | 'registered' | 'refused' | 'reconnecting'

export interface VertoConfig {
  wssUrl: string
  domain: string
  username: string
  password: string
  displayName?: string
}

export interface VertoEvents {
  onRegistration(state: Registration): void
  onIncoming(callId: string, number: string, name: string): void
  onRinging(callId: string): void
  /** The provider sent audio before the answer (its own ringback or an announcement). */
  onEarlyMedia(callId: string): void
  onAnswered(callId: string): void
  onEnded(callId: string, cause: string): void
  onAudioBlocked(): void
}

interface Call {
  id: string
  number: string
  remoteOffer?: string
  answering?: boolean
  pc?: RTCPeerConnection
  stream?: MediaStream
}

interface Params { callID?: string; sdp?: string; cause?: string; caller_id_number?: string; caller_id_name?: string }

const LOGIN_REFUSED = -32001
const RECONNECT_MS = [1000, 2000, 5000, 10000, 30000]
const KEEPALIVE_MS = 30000

/** Digits the provider accepts. Contacts are stored with the country code (5573...). */
// ponytail: Brazil only, and no trunk prefix; add a per-extension prefix if the provider asks for one.
export function toDialable(phone: string): string {
  const digits = phone.replace(/[^\d*#]/g, '')
  return /^55\d{10,11}$/.test(digits) ? digits.slice(2) : digits
}

export class VertoClient {
  private ws: WebSocket | null = null
  // Kept for the life of the page: the server uses it to hand a call back after a reconnection.
  private readonly sessid = crypto.randomUUID()
  private nextId = 1
  private pending = new Map<number, { resolve: () => void; reject: (e: Error & { code?: number }) => void }>()
  private call: Call | null = null
  private stopped = true
  private attempts = 0
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null
  private keepalive: ReturnType<typeof setInterval> | null = null
  private audio: HTMLAudioElement | null = null

  constructor(
    private readonly config: VertoConfig,
    private readonly events: VertoEvents,
    private readonly iceServers: () => Promise<RTCIceServer[]>,
  ) {}

  start() {
    this.stopped = false
    this.connect()
  }

  stop() {
    this.hangup('NORMAL_CLEARING')
    this.stopped = true
    if (this.reconnectTimer) clearTimeout(this.reconnectTimer)
    this.ws?.close()
    this.events.onRegistration('offline')
  }

  private connect() {
    this.events.onRegistration(this.attempts ? 'reconnecting' : 'connecting')
    const ws = new WebSocket(this.config.wssUrl)
    this.ws = ws
    let refused = false
    ws.onopen = () => {
      this.request('login', {
        login: this.login, passwd: this.config.password, loginParams: {}, userVariables: {},
      }).then(() => {
        this.attempts = 0
        this.events.onRegistration('registered')
        // Any round trip keeps the socket alive, even when the server denies the method.
        this.keepalive = setInterval(() => this.request('echo').catch(() => {}), KEEPALIVE_MS)
      }).catch((e: Error & { code?: number }) => {
        refused = e.code === LOGIN_REFUSED
        ws.close()
      })
    }
    ws.onmessage = (e) => {
      let message
      try { message = JSON.parse(String(e.data)) } catch { return }
      void this.receive(message)
    }
    ws.onclose = () => {
      if (this.keepalive) clearInterval(this.keepalive)
      this.ws = null
      for (const p of this.pending.values()) p.reject(new Error('connection closed'))
      this.pending.clear()
      if (this.stopped) return
      if (refused) { // a wrong password stays wrong: retrying would only get the address blocked
        this.events.onRegistration('refused')
        return
      }
      // The audio of a call in progress does not go through this socket: keep it.
      this.events.onRegistration('reconnecting')
      this.reconnectTimer = setTimeout(() => this.connect(), RECONNECT_MS[Math.min(this.attempts++, RECONNECT_MS.length - 1)])
    }
  }

  private get login() { return `${this.config.username}@${this.config.domain}` }

  private send(message: object): boolean {
    if (this.ws?.readyState !== 1) return false
    this.ws.send(JSON.stringify({ jsonrpc: '2.0', ...message }))
    return true
  }

  private request(method: string, params: object = {}): Promise<void> {
    const id = this.nextId++
    if (!this.send({ method, id, params: { ...params, sessid: this.sessid } })) return Promise.reject(new Error('not connected'))
    return new Promise((resolve, reject) => this.pending.set(id, { resolve, reject }))
  }

  private dialog(method: string, call: { id: string; number: string }, extra: object = {}): Promise<void> {
    return this.request(method, {
      ...extra,
      dialogParams: {
        callID: call.id, destination_number: call.number, remote_caller_id_number: call.number,
        caller_id_name: this.config.displayName || this.config.username, caller_id_number: this.config.username,
        login: this.login, useVideo: false, useStereo: false, screenShare: false,
      },
    })
  }

  private async receive(m: { id?: number; method?: string; params?: Params; error?: { code: number; message: string } }) {
    if (!m.method) {
      const p = this.pending.get(m.id!)
      this.pending.delete(m.id!)
      if (m.error) p?.reject(Object.assign(new Error(m.error.message), { code: m.error.code }))
      else p?.resolve()
      return
    }
    if (m.id !== undefined) this.send({ id: m.id, result: { method: m.method } })
    const v = m.params || {}
    const callId = v.callID
    if (!callId) return

    if (m.method === 'verto.invite') {
      const number = v.caller_id_number || ''
      // Not replaced by a second invite: whoever listens decides what to do with it (refuse).
      if (!this.call) this.call = { id: callId, number, remoteOffer: v.sdp }
      this.events.onIncoming(callId, number, v.caller_id_name || '')
      return
    }
    const call = this.call
    if (!call || call.id !== callId) return
    switch (m.method) {
      case 'verto.ringing':
        this.events.onRinging(callId)
        break
      case 'verto.media':
      case 'verto.answer':
        try {
          if (v.sdp && call.pc?.signalingState === 'have-local-offer') await call.pc.setRemoteDescription({ type: 'answer', sdp: v.sdp })
        } catch {
          this.hangup('INCOMPATIBLE_DESTINATION')
          return
        }
        if (this.call !== call) return
        if (m.method === 'verto.answer') this.events.onAnswered(callId)
        else this.events.onEarlyMedia(callId)
        break
      case 'verto.attach': // the server hands the call back after a reconnection
        if (v.sdp) {
          call.remoteOffer = v.sdp
          this.sendAnswer(call, 'verto.attach').catch(() => this.hangup('NORMAL_TEMPORARY_FAILURE'))
        }
        break
      case 'verto.bye':
        this.finish(call, v.cause || 'NORMAL_CLEARING')
    }
  }

  has(callId: string): boolean { return this.call?.id === callId }

  /** Starts a call. Rejects when it cannot even start; after that, everything comes as events. */
  async dial(callId: string, number: string): Promise<void> {
    if (this.call) throw new Error('busy')
    const call: Call = this.call = { id: callId, number }
    try {
      const pc = await this.media(call)
      const sdp = await this.localSdp(pc, await pc.createOffer())
      this.assertCurrent(call)
      await this.dialog('verto.invite', call, { sdp })
    } catch (e) {
      this.release(call)
      throw e
    }
  }

  async answer(): Promise<void> {
    const call = this.call
    if (!call?.remoteOffer || call.answering) return
    call.answering = true
    try {
      await this.sendAnswer(call, 'verto.answer')
    } catch (e) {
      if (this.call === call) {
        this.dialog('verto.bye', call, { cause: 'NORMAL_TEMPORARY_FAILURE', causeCode: 41 }).catch(() => {})
        this.release(call)
      }
      throw e
    }
    if (this.call === call) this.events.onAnswered(call.id)
  }

  private async sendAnswer(call: Call, method: string) {
    const pc = await this.media(call)
    await pc.setRemoteDescription({ type: 'offer', sdp: call.remoteOffer })
    const sdp = await this.localSdp(pc, await pc.createAnswer())
    this.assertCurrent(call)
    await this.dialog(method, call, { sdp })
  }

  /** Refuses a second incoming call without touching the current one. */
  refuseBusy(callId: string, number: string) {
    this.dialog('verto.bye', { id: callId, number }, { cause: 'USER_BUSY', causeCode: 17 }).catch(() => {})
    if (this.call?.id === callId) this.release(this.call)
  }

  hangup(cause: string, causeCode = cause === 'CALL_REJECTED' ? 21 : 16) {
    const call = this.call
    if (!call) return
    this.dialog('verto.bye', call, { cause, causeCode }).catch(() => {})
    this.finish(call, cause)
  }

  /** Returns the new state, or false when there is nothing to mute. */
  toggleMute(): boolean {
    const track = this.call?.stream?.getAudioTracks()[0]
    if (!track) return false
    track.enabled = !track.enabled
    return !track.enabled
  }

  private finish(call: Call, cause: string) {
    this.release(call)
    this.events.onEnded(call.id, cause)
  }

  private release(call: Call) {
    call.stream?.getTracks().forEach(t => t.stop())
    call.pc?.close()
    if (this.call === call) {
      this.call = null
      if (this.audio) this.audio.srcObject = null
    }
  }

  private assertCurrent(call: Call) {
    if (this.call !== call) throw new Error('ended')
  }

  private async media(call: Call): Promise<RTCPeerConnection> {
    call.pc?.close()
    const [stream, iceServers] = await Promise.all([
      call.stream ?? navigator.mediaDevices.getUserMedia({ audio: true }),
      this.iceServers(),
    ])
    if (this.call !== call) {
      stream.getTracks().forEach(t => t.stop())
      throw new Error('ended')
    }
    call.stream = stream
    const pc = call.pc = new RTCPeerConnection({ iceServers })
    stream.getTracks().forEach(t => pc.addTrack(t, stream))
    pc.ontrack = (e) => {
      this.audio ??= new Audio()
      this.audio.autoplay = true
      this.audio.srcObject = e.streams[0] ?? new MediaStream([e.track])
      this.audio.play()?.catch((err: Error) => { if (err.name === 'NotAllowedError') this.events.onAudioBlocked() })
    }
    pc.onconnectionstatechange = () => {
      if (pc.connectionState === 'failed' && this.call === call && call.pc === pc) this.hangup('MEDIA_TIMEOUT')
    }
    return pc
  }

  // Verto has no trickle ICE: the SDP leaves with the candidates inside. Waiting for the whole
  // gathering delays the answer by seconds (phase 0), so it goes as soon as the public address
  // is known, or after a cap: longer when a TURN relay may be the only way out.
  private async localSdp(pc: RTCPeerConnection, description: RTCSessionDescriptionInit): Promise<string> {
    const hasTurn = (pc.getConfiguration?.().iceServers ?? []).some(s => [s.urls].flat().some(u => u.startsWith('turn')))
    const ready = new Promise<void>((resolve) => {
      const timer = setTimeout(resolve, hasTurn ? 3000 : 1000)
      const done = () => { clearTimeout(timer); resolve() }
      pc.onicecandidate = (e) => { if (!e.candidate || e.candidate.type === 'srflx') done() }
      pc.onicegatheringstatechange = () => { if (pc.iceGatheringState === 'complete') done() }
    })
    await pc.setLocalDescription(description)
    if (pc.iceGatheringState !== 'complete') await ready
    return pc.localDescription!.sdp
  }
}
