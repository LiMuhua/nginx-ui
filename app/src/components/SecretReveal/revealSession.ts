import type { Ref } from 'vue'
import type { RevealTimer } from './revealState'
import { onScopeDispose, ref, shallowRef, watch } from 'vue'
import { defaultRevealTimer, REVEAL_SECRET_HIDE_MS } from './revealState'

/** One reveal request. A clear, a cancel or a newer request for the field makes it stale. */
export interface RevealToken {
  fieldKey: string
  attempt: number
  epoch: number
}

/**
 * A page-scoped plaintext cache for the secret fields of one editor. The values
 * live in memory only, one entry per field key, and are dropped as a whole
 * when the editor unmounts, its target or kind changes, reveal becomes
 * unavailable or the form model is replaced from outside.
 */
export interface RevealSession {
  /**
   * The cached plaintext of one field, or undefined when none is cached. An
   * empty stored secret caches as an empty string and still counts as a hit.
   */
  cached: (fieldKey: string) => string | undefined
  /** Starts a request and invalidates every earlier request for the same field. */
  begin: (fieldKey: string) => RevealToken
  /** Caches the plaintext of a current request. A stale request is ignored and returns false. */
  accept: (token: RevealToken, plaintext: string) => boolean
  /** Whether a request token is still current, so a late failure can be told apart from a stale one. */
  settle: (token: RevealToken) => boolean
  /** Invalidates pending requests of one field but keeps its cached plaintext. */
  cancel: (fieldKey: string) => void
  /** Drops one field's cached plaintext and invalidates its pending requests. */
  invalidate: (fieldKey: string) => void
  /** Drops every cached plaintext and invalidates every pending request. */
  clear: () => void
  /** Clears the session for good; also runs when the owning scope is disposed. */
  dispose: () => void
  /** Increments on every clear, so a field can react to a dropped session. */
  epoch: Ref<number>
}

/**
 * Creates the in-memory cache one editor shares across its secret fields. A
 * response that arrives after the cache was cleared or after a newer request
 * for the same field is discarded, so no plaintext can land back on screen.
 */
export function createRevealSession(): RevealSession {
  const cache = shallowRef(new Map<string, string>())
  const epoch = ref(0)
  const attempts = new Map<string, number>()

  function cached(fieldKey: string): string | undefined {
    return cache.value.get(fieldKey)
  }

  function begin(fieldKey: string): RevealToken {
    const attempt = (attempts.get(fieldKey) ?? 0) + 1
    attempts.set(fieldKey, attempt)
    return { fieldKey, attempt, epoch: epoch.value }
  }

  function isCurrent(token: RevealToken): boolean {
    return token.epoch === epoch.value && attempts.get(token.fieldKey) === token.attempt
  }

  function accept(token: RevealToken, plaintext: string): boolean {
    if (!isCurrent(token))
      return false
    const next = new Map(cache.value)
    next.set(token.fieldKey, plaintext)
    cache.value = next
    return true
  }

  function settle(token: RevealToken): boolean {
    return isCurrent(token)
  }

  function cancel(fieldKey: string) {
    attempts.set(fieldKey, (attempts.get(fieldKey) ?? 0) + 1)
  }

  function invalidate(fieldKey: string) {
    cancel(fieldKey)
    if (!cache.value.has(fieldKey))
      return
    const next = new Map(cache.value)
    next.delete(fieldKey)
    cache.value = next
  }

  function clear() {
    epoch.value++
    attempts.clear()
    if (cache.value.size > 0)
      cache.value = new Map()
  }

  function dispose() {
    clear()
  }

  // The editor owns the session, so unmounting it drops every cached value.
  // The silent flag keeps a session created outside a scope (tests, one-off
  // usage) from warning.
  onScopeDispose(dispose, true)

  return {
    cached,
    begin,
    accept,
    settle,
    cancel,
    invalidate,
    clear,
    dispose,
    epoch,
  }
}

/** The outcome of opening a secret field: a cache hit, a fresh reveal, a stale response or a failure. */
export type RevealOpenResult
  = | { status: 'cached' }
    | { status: 'revealed' }
    | { status: 'stale' }
    | { status: 'failed', error: unknown }

export interface RevealField {
  /** Whether the cached plaintext is on screen. */
  visible: Ref<boolean>
  /** Whether a reveal request is in flight. */
  loading: Ref<boolean>
  /** Masks the field, drops a pending request and keeps the cached plaintext. */
  hide: () => void
  /** A typed replacement: masks the field and drops its cached plaintext. */
  edit: () => void
  /**
   * Shows the cached plaintext without calling the loader, or loads it once,
   * caches it and shows it. Expiry only masks the field; the cache remains.
   */
  open: (loader: (fieldKey: string) => Promise<string>) => Promise<RevealOpenResult>
  dispose: () => void
}

/** Timer hooks, injected so the auto-mask can be tested without waiting. */
export interface RevealFieldOptions {
  durationMs?: number
  timer?: RevealTimer
}

/**
 * The local display state of one secret field on top of a page session. The
 * session caches the plaintext; this field only decides whether it is visible,
 * schedules the auto-mask and masks the field after the cache was cleared.
 */
export function createRevealField(
  session: RevealSession,
  fieldKey: () => string,
  options: RevealFieldOptions = {},
): RevealField {
  const durationMs = options.durationMs ?? REVEAL_SECRET_HIDE_MS
  const timer = options.timer ?? defaultRevealTimer

  const visible = ref(false)
  const loading = ref(false)
  let timerHandle: unknown
  let activeToken: RevealToken | undefined

  function cancelTimer() {
    if (timerHandle === undefined)
      return
    timer.clear(timerHandle)
    timerHandle = undefined
  }

  function mask() {
    cancelTimer()
    visible.value = false
  }

  function show() {
    cancelTimer()
    visible.value = true
    timerHandle = timer.set(() => {
      timerHandle = undefined
      // An expiry only masks the field: the cache stays, so reopening the eye
      // shows the plaintext again without a request.
      visible.value = false
    }, durationMs)
  }

  function settleLocally(token: RevealToken) {
    if (activeToken !== token)
      return
    activeToken = undefined
    loading.value = false
  }

  function hide() {
    // Closing the eye drops a pending request, so its response cannot pop up
    // later, but never drops the cache already fetched for the field.
    session.cancel(fieldKey())
    activeToken = undefined
    loading.value = false
    mask()
  }

  function edit() {
    // A typed replacement invalidates this field only; the other fields of the
    // page keep their cached values.
    session.invalidate(fieldKey())
    activeToken = undefined
    loading.value = false
    mask()
  }

  async function open(loader: (fieldKey: string) => Promise<string>): Promise<RevealOpenResult> {
    const key = fieldKey()
    const cachedPlaintext = session.cached(key)
    if (cachedPlaintext !== undefined) {
      show()
      return { status: 'cached' }
    }

    const token = session.begin(key)
    activeToken = token
    loading.value = true
    try {
      const plaintext = await loader(key)
      if (!session.accept(token, plaintext))
        return { status: 'stale' }
      show()
      return { status: 'revealed' }
    }
    catch (error) {
      return session.settle(token)
        ? { status: 'failed', error }
        : { status: 'stale' }
    }

    finally {
      settleLocally(token)
    }
  }

  // A cleared page session drops the plaintext of every field; a field still
  // on screen must mask at once and ignore its pending response.
  watch(session.epoch, () => {
    activeToken = undefined
    loading.value = false
    mask()
  }, { flush: 'sync' })

  function dispose() {
    session.cancel(fieldKey())
    activeToken = undefined
    loading.value = false
    mask()
  }

  onScopeDispose(dispose, true)

  return {
    visible,
    loading,
    hide,
    edit,
    open,
    dispose,
  }
}

/**
 * A cache scope is one saved target of one kind whose reveal is available.
 * Any part of it changing makes the cached plaintext stale.
 */
export function revealSessionScopeKey(
  targetId: number | undefined,
  kind: string | undefined,
  isAvailable: boolean,
): string {
  return `${targetId ?? 0}:${kind ?? ''}:${isAvailable ? '1' : '0'}`
}

/** Clears the page session whenever the reveal scope key changes. */
export function watchRevealSessionScope(session: RevealSession, scope: () => unknown): void {
  watch(scope, () => session.clear(), { flush: 'sync' })
}
