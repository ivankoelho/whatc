import { ref } from 'vue'

// One call at a time per agent, across tabs and across channels (phone and WhatsApp).
// Limit: the lock lives in one browser; another browser or device is out of its reach.

const LOCK = 'whatc-agent-call'

/** True while a call of THIS tab holds the reservation. */
export const agentCallHeld = ref(false)

/** The Web Locks API; without it the softphone stays off (WhatsApp calls keep working per tab). */
export const locksSupported = () => typeof navigator !== 'undefined' && !!navigator.locks

/**
 * Reserves the agent for one call. Resolves to the function that frees it, or to null when
 * another call has it. It never waits: a blocked click must not dial later.
 * The returned function only frees its own reservation, so a late event is harmless.
 */
export async function reserveAgentCall(): Promise<(() => void) | null> {
  if (agentCallHeld.value) return null
  agentCallHeld.value = true
  let unlock = () => {}
  if (locksSupported()) {
    const granted = await new Promise<boolean>((resolve) => {
      navigator.locks.request(LOCK, { ifAvailable: true }, (lock) => {
        resolve(!!lock)
        // Held until the call ends.
        return lock ? new Promise<void>((done) => { unlock = done }) : undefined
      }).catch(() => resolve(false))
    })
    if (!granted) {
      agentCallHeld.value = false
      return null
    }
  }
  let released = false
  return () => {
    if (released) return
    released = true
    agentCallHeld.value = false
    unlock()
  }
}
