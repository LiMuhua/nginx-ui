import type { Ref, ShallowRef } from 'vue'
import { onScopeDispose, ref, shallowRef, watch } from 'vue'

/** How long a revealed secret stays on screen before it is dropped from memory. */
export const REVEAL_SECRET_HIDE_MS = 30_000

/** Timer hooks, injected so the expiry can be tested without waiting. */
export interface RevealTimer {
  set: (callback: () => void, ms: number) => unknown
  clear: (handle: unknown) => void
}

/** The browser timer used by the reveal timers. Exported so other reveal helpers share one default. */
export const defaultRevealTimer: RevealTimer = {
  set: (callback, ms) => setTimeout(callback, ms),
  clear: handle => clearTimeout(handle as ReturnType<typeof setTimeout>),
}

export interface TransientReveal {
  /** The revealed plaintext; empty while it is hidden. */
  value: ShallowRef<string>
  visible: Ref<boolean>
  loading: Ref<boolean>
  /** Starts a reveal attempt and invalidates every earlier one. */
  begin: () => number
  /** Shows the value of the current attempt and schedules its expiry. */
  show: (attempt: number, next: string) => boolean
  /** Marks the current attempt as finished without a value; a stale attempt is ignored. Returns whether the attempt was current. */
  fail: (attempt: number) => boolean
  /** Drops the value, cancels the expiry and hides it in the input. */
  hide: () => void
  /** Hides the value for good; also runs when the owning scope is disposed. */
  dispose: () => void
}

/**
 * Keeps one revealed secret only while it is displayed in the input. The value
 * lives in a shallow ref for the shortest practical time: hiding, expiring,
 * changing target or field, or unmounting clears it and cancels the expiry
 * timer. A response that arrives after a later attempt or a hide is discarded.
 */
export function createTransientReveal(options: { durationMs?: number, timer?: RevealTimer } = {}): TransientReveal {
  const durationMs = options.durationMs ?? REVEAL_SECRET_HIDE_MS
  const timer = options.timer ?? defaultRevealTimer

  const value = shallowRef('')
  const visible = ref(false)
  const loading = ref(false)
  let attempt = 0
  let timerHandle: unknown

  function cancelTimer() {
    if (timerHandle === undefined)
      return
    timer.clear(timerHandle)
    timerHandle = undefined
  }

  function hide() {
    attempt++
    loading.value = false
    cancelTimer()
    value.value = ''
    visible.value = false
  }

  function begin() {
    attempt++
    loading.value = true
    cancelTimer()
    value.value = ''
    return attempt
  }

  function show(current: number, next: string) {
    if (current !== attempt)
      return false
    loading.value = false
    cancelTimer()
    value.value = next
    visible.value = true
    timerHandle = timer.set(() => {
      timerHandle = undefined
      hide()
    }, durationMs)
    return true
  }

  function fail(current: number) {
    if (current !== attempt)
      return false
    loading.value = false
    return true
  }

  function dispose() {
    hide()
  }

  // A component's scope is disposed on unmount, so the value never outlives
  // it. The silent flag keeps a call made outside a scope (tests, one-off
  // usage) from warning.
  onScopeDispose(dispose, true)

  return {
    value,
    visible,
    loading,
    begin,
    show,
    fail,
    hide,
    dispose,
  }
}

/**
 * Calls `clear` whenever the reveal scope changes, so a value fetched for one
 * target or field never survives into the next one.
 */
export function watchRevealScope(scope: () => unknown, clear: () => void) {
  watch(scope, () => clear(), { flush: 'sync' })
}

/** The reveal refusal codes the endpoint explains instead of returning a numeric catalog code. */
function revealFailureCode(error: unknown): string | undefined {
  if (!error || typeof error !== 'object')
    return undefined
  const failure = error as {
    code?: unknown
    response?: { data?: { code?: unknown } }
  }
  const code = failure.response?.data?.code ?? failure.code
  return typeof code === 'string'
    ? code
    : undefined
}

/**
 * The localized message of a failed reveal. The reveal endpoint answers
 * refusals with stable string codes and English text, and the reveal request
 * opts out of the shared toast, so the caller shows the translated reason.
 * An unknown failure keeps the generic message.
 */
export function revealFailureMessage(error: unknown): string {
  switch (revealFailureCode(error)) {
    case 'schema_changed':
      return $gettext('Deploy target form changed, enter every value again')
    case 'insecure_transport':
      return $gettext('Revealing stored credentials requires HTTPS unless the direct peer is loopback')
    case 'rate_limited':
      return $gettext('Too many reveal requests, please try again later')
    case 'not_found':
      return $gettext('Deploy target not found')
    case 'value_too_large':
      return $gettext('The stored value exceeds the reveal size limit')
    case 'invalid_reveal_fields':
      return $gettext('The reveal request named invalid fields')
    default:
      return $gettext('Failed to reveal the stored value')
  }
}
