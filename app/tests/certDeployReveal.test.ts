import type { RevealField, RevealSession } from '../src/components/SecretReveal/revealSession'
import type { TransientReveal } from '../src/components/SecretReveal/revealState'
import { describe, expect, mock, test } from 'bun:test'
import { effectScope, ref } from 'vue'
import {
  configurationSecretInputUpdate,
} from '../src/components/PluginConfigForm/configFields'
import {
  createRevealField,
  createRevealSession,
  revealSessionScopeKey,
  watchRevealSessionScope,
} from '../src/components/SecretReveal/revealSession'
import {
  createTransientReveal,
  REVEAL_SECRET_HIDE_MS,
  revealFailureMessage,
  watchRevealScope,
} from '../src/components/SecretReveal/revealState'
import { obtainRevealSecureSession } from '../src/components/SecretReveal/stepUp'

Object.assign(globalThis, {
  $gettext: (text: string) => text,
})

function fakeTimer() {
  const scheduled: { callback: () => void, ms: number }[] = []
  const cleared: unknown[] = []

  return {
    scheduled,
    cleared,
    timer: {
      set(callback: () => void, ms: number) {
        scheduled.push({ callback, ms })
        return scheduled.length
      },
      clear(handle: unknown) {
        cleared.push(handle)
      },
    },
  }
}

describe('createTransientReveal', () => {
  test('shows a value and hides it after 30 seconds', () => {
    const { scheduled, timer } = fakeTimer()
    const reveal = createTransientReveal({ timer })

    const attempt = reveal.begin()
    expect(reveal.loading.value).toBe(true)
    expect(reveal.show(attempt, 'tok_live_abcdef')).toBe(true)
    expect(reveal.value.value).toBe('tok_live_abcdef')
    expect(reveal.visible.value).toBe(true)
    expect(reveal.loading.value).toBe(false)
    expect(scheduled).toHaveLength(1)
    expect(scheduled[0].ms).toBe(REVEAL_SECRET_HIDE_MS)

    scheduled[0].callback()
    expect(reveal.value.value).toBe('')
    expect(reveal.visible.value).toBe(false)
  })

  test('hide drops the value and cancels the expiry', () => {
    const { cleared, timer } = fakeTimer()
    const reveal = createTransientReveal({ timer })

    const attempt = reveal.begin()
    reveal.show(attempt, 'tok_live_abcdef')
    reveal.hide()

    expect(reveal.value.value).toBe('')
    expect(reveal.visible.value).toBe(false)
    expect(cleared).toHaveLength(1)
  })

  test('a response from an earlier attempt cannot show after hide', () => {
    const { timer } = fakeTimer()
    const reveal = createTransientReveal({ timer })

    const attempt = reveal.begin()
    reveal.hide()

    expect(reveal.show(attempt, 'tok_live_abcdef')).toBe(false)
    expect(reveal.value.value).toBe('')
    expect(reveal.visible.value).toBe(false)
  })

  test('a later attempt discards the response of an earlier one', () => {
    const { timer } = fakeTimer()
    const reveal = createTransientReveal({ timer })

    const first = reveal.begin()
    const second = reveal.begin()

    expect(reveal.show(first, 'tok_live_old')).toBe(false)
    expect(reveal.show(second, 'tok_live_new')).toBe(true)
    expect(reveal.value.value).toBe('tok_live_new')
    expect(reveal.visible.value).toBe(true)
  })

  test('a failure of an earlier attempt does not finish the current one', () => {
    const { timer } = fakeTimer()
    const reveal = createTransientReveal({ timer })

    const first = reveal.begin()
    const second = reveal.begin()

    expect(reveal.fail(first)).toBe(false)
    expect(reveal.loading.value).toBe(true)
    expect(reveal.fail(second)).toBe(true)
    expect(reveal.loading.value).toBe(false)
  })

  test('hide clears loading of an in-flight attempt', () => {
    const { timer } = fakeTimer()
    const reveal = createTransientReveal({ timer })

    const attempt = reveal.begin()
    expect(reveal.loading.value).toBe(true)

    reveal.hide()

    expect(reveal.loading.value).toBe(false)
    expect(reveal.show(attempt, 'tok_live_abcdef')).toBe(false)
    expect(reveal.value.value).toBe('')
    expect(reveal.visible.value).toBe(false)
  })

  test('changing target or field clears a displayed value', () => {
    const { timer } = fakeTimer()
    const reveal = createTransientReveal({ timer })
    const scope = ref('1:api_token')

    watchRevealScope(() => scope.value, reveal.hide)
    const attempt = reveal.begin()
    reveal.show(attempt, 'tok_live_abcdef')
    expect(reveal.value.value).toBe('tok_live_abcdef')

    scope.value = '2:api_token'
    expect(reveal.value.value).toBe('')
    expect(reveal.visible.value).toBe(false)
  })

  test('disposing the owning scope drops the value and cancels the expiry', () => {
    const { scheduled, cleared, timer } = fakeTimer()
    const scope = effectScope()
    const reveal = scope.run(() => createTransientReveal({ timer })) as TransientReveal

    const attempt = reveal.begin()
    reveal.show(attempt, 'tok_live_abcdef')
    expect(reveal.value.value).toBe('tok_live_abcdef')
    expect(reveal.visible.value).toBe(true)
    expect(scheduled).toHaveLength(1)

    scope.stop()

    expect(reveal.value.value).toBe('')
    expect(reveal.visible.value).toBe(false)
    expect(cleared).toHaveLength(1)
    expect(cleared[0]).toBe(1)

    // The cancelled expiry cannot bring the value back afterwards.
    scheduled[0].callback()
    expect(reveal.value.value).toBe('')
    expect(reveal.visible.value).toBe(false)
  })
})

describe('createRevealSession', () => {
  test('caches plaintext per field and keeps an empty stored secret as a hit', () => {
    const session = createRevealSession()
    const token = session.begin('api_token')

    expect(session.cached('api_token')).toBeUndefined()
    expect(session.accept(token, 'tok_live_abcdef')).toBe(true)
    expect(session.cached('api_token')).toBe('tok_live_abcdef')
    expect(session.cached('password')).toBeUndefined()

    const emptyToken = session.begin('password')
    expect(session.accept(emptyToken, '')).toBe(true)
    expect(session.cached('password')).toBe('')
  })

  test('a response after a clear is ignored and never cached', () => {
    const session = createRevealSession()
    const token = session.begin('api_token')

    session.clear()

    expect(session.settle(token)).toBe(false)
    expect(session.accept(token, 'tok_live_abcdef')).toBe(false)
    expect(session.cached('api_token')).toBeUndefined()
  })

  test('invalidate drops one field and leaves the others cached', () => {
    const session = createRevealSession()
    const first = session.begin('api_token')
    session.accept(first, 'tok_live_abcdef')
    const second = session.begin('password')
    session.accept(second, 'pw_live_abcdef')

    session.invalidate('api_token')

    expect(session.cached('api_token')).toBeUndefined()
    expect(session.cached('password')).toBe('pw_live_abcdef')
  })

  test('a newer request for the same field makes the earlier response stale', () => {
    const session = createRevealSession()
    const first = session.begin('api_token')
    const second = session.begin('api_token')

    expect(session.accept(first, 'tok_live_old')).toBe(false)
    expect(session.accept(second, 'tok_live_new')).toBe(true)
    expect(session.cached('api_token')).toBe('tok_live_new')
  })

  test('cancel invalidates a pending response but keeps the cached plaintext', () => {
    const session = createRevealSession()
    const seeded = session.begin('api_token')
    session.accept(seeded, 'tok_live_abcdef')
    const pending = session.begin('api_token')

    session.cancel('api_token')

    expect(session.accept(pending, 'tok_live_new')).toBe(false)
    expect(session.cached('api_token')).toBe('tok_live_abcdef')
  })

  test('disposing the owning scope drops the cache and invalidates pending requests', () => {
    const scope = effectScope()
    const session = scope.run(() => createRevealSession()) as RevealSession
    const token = session.begin('api_token')
    expect(session.accept(token, 'tok_live_abcdef')).toBe(true)
    const pending = session.begin('password')

    scope.stop()

    expect(session.cached('api_token')).toBeUndefined()
    expect(session.accept(pending, 'pw_live_abcdef')).toBe(false)
  })
})

describe('createRevealField', () => {
  function setup() {
    const { scheduled, timer } = fakeTimer()
    const scope = effectScope()
    const session = scope.run(() => createRevealSession()) as RevealSession
    const field = scope.run(() => createRevealField(session, () => 'api_token', { timer })) as RevealField
    return { scheduled, scope, session, field }
  }

  test('loads once and reopens from the cache after hiding', async () => {
    const { scheduled, scope, session, field } = setup()
    const loader = mock(() => Promise.resolve('tok_live_abcdef'))

    expect(await field.open(loader)).toEqual({ status: 'revealed' })
    expect(field.visible.value).toBe(true)
    expect(loader).toHaveBeenCalledTimes(1)
    expect(scheduled).toHaveLength(1)

    field.hide()
    expect(field.visible.value).toBe(false)
    expect(session.cached('api_token')).toBe('tok_live_abcdef')

    expect(await field.open(loader)).toEqual({ status: 'cached' })
    expect(field.visible.value).toBe(true)
    expect(loader).toHaveBeenCalledTimes(1)

    scope.stop()
  })

  test('an expiry only masks the field and keeps the cache', async () => {
    const { scheduled, scope, session, field } = setup()
    const loader = mock(() => Promise.resolve('tok_live_abcdef'))

    expect(await field.open(loader)).toEqual({ status: 'revealed' })
    expect(scheduled[0].ms).toBe(REVEAL_SECRET_HIDE_MS)

    scheduled[0].callback()

    expect(field.visible.value).toBe(false)
    expect(session.cached('api_token')).toBe('tok_live_abcdef')

    expect(await field.open(loader)).toEqual({ status: 'cached' })
    expect(loader).toHaveBeenCalledTimes(1)

    scope.stop()
  })

  test('an empty stored secret is a cache hit on the next open', async () => {
    const { scope, session, field } = setup()
    const loader = mock(() => Promise.resolve(''))

    expect(await field.open(loader)).toEqual({ status: 'revealed' })
    expect(session.cached('api_token')).toBe('')
    expect(field.visible.value).toBe(true)

    field.hide()

    expect(await field.open(loader)).toEqual({ status: 'cached' })
    expect(loader).toHaveBeenCalledTimes(1)

    scope.stop()
  })

  test('a response after a cleared page session is ignored', async () => {
    const { scope, session, field } = setup()
    let resolveLoader: (value: string) => void = () => {}
    const loader = mock(() => new Promise<string>(resolve => {
      resolveLoader = resolve
    }))

    const pending = field.open(loader)
    expect(field.loading.value).toBe(true)

    session.clear()
    resolveLoader('tok_live_abcdef')

    expect(await pending).toEqual({ status: 'stale' })
    expect(field.visible.value).toBe(false)
    expect(field.loading.value).toBe(false)
    expect(session.cached('api_token')).toBeUndefined()

    scope.stop()
  })

  test('closing the eye while loading discards the pending response', async () => {
    const { scope, session, field } = setup()
    let resolveLoader: (value: string) => void = () => {}
    const loader = mock(() => new Promise<string>(resolve => {
      resolveLoader = resolve
    }))

    const pending = field.open(loader)
    field.hide()
    resolveLoader('tok_live_abcdef')

    expect(await pending).toEqual({ status: 'stale' })
    expect(field.visible.value).toBe(false)
    expect(session.cached('api_token')).toBeUndefined()

    scope.stop()
  })

  test('a typed replacement invalidates only its field and masks it', async () => {
    const { scope, session, field } = setup()
    const loader = mock(() => Promise.resolve('tok_live_abcdef'))
    const other = session.begin('password')
    session.accept(other, 'pw_live_abcdef')

    expect(await field.open(loader)).toEqual({ status: 'revealed' })

    field.edit()

    expect(field.visible.value).toBe(false)
    expect(session.cached('api_token')).toBeUndefined()
    expect(session.cached('password')).toBe('pw_live_abcdef')

    scope.stop()
  })

  test('a current failure reports failed; a stale one reports stale', async () => {
    const { scope, field } = setup()
    const current = mock(() => Promise.reject(new Error('offline')))

    expect(await field.open(current)).toMatchObject({ status: 'failed' })
    expect(field.loading.value).toBe(false)

    let rejectLoader: (error: Error) => void = () => {}
    const pendingLoader = mock(() => new Promise<string>((_, reject) => {
      rejectLoader = reject
    }))
    const pending = field.open(pendingLoader)
    field.hide()
    rejectLoader(new Error('offline'))

    expect(await pending).toEqual({ status: 'stale' })

    scope.stop()
  })

  test('a revealed plaintext is read-only and stays out of the form model', async () => {
    const { scope, session, field } = setup()
    const loader = mock(() => Promise.resolve('tok_live_abcdef'))

    expect(await field.open(loader)).toEqual({ status: 'revealed' })
    expect(session.cached('api_token')).toBe('tok_live_abcdef')

    // A native edit while the plaintext is visible forwards the whole input
    // value; the secret input drops it instead of emitting the plaintext.
    expect(configurationSecretInputUpdate('reveal', field.visible.value, field.loading.value)).toBe('ignore')

    field.hide()
    expect(configurationSecretInputUpdate('reveal', field.visible.value, field.loading.value)).toBe('replace')

    scope.stop()
  })
})

describe('revealFailureMessage', () => {
  test('maps the reveal refusal codes to translated text', () => {
    const failure = (code: string) => ({
      response: {
        data: { code },
      },
    })

    expect(revealFailureMessage(failure('schema_changed')))
      .toBe('Deploy target form changed, enter every value again')
    expect(revealFailureMessage(failure('insecure_transport')))
      .toBe('Revealing stored credentials requires HTTPS unless the direct peer is loopback')
    expect(revealFailureMessage(failure('rate_limited')))
      .toBe('Too many reveal requests, please try again later')
    expect(revealFailureMessage(failure('not_found'))).toBe('Deploy target not found')
    expect(revealFailureMessage(failure('value_too_large')))
      .toBe('The stored value exceeds the reveal size limit')
    expect(revealFailureMessage(failure('invalid_reveal_fields')))
      .toBe('The reveal request named invalid fields')
  })

  test('falls back to the generic message for an unknown failure', () => {
    expect(revealFailureMessage(new Error('offline'))).toBe('Failed to reveal the stored value')
  })
})

describe('revealSessionScopeKey', () => {
  test('changes on target, kind and availability changes', () => {
    const base = revealSessionScopeKey(1, 'plugin:a', true)
    expect(base).not.toBe(revealSessionScopeKey(2, 'plugin:a', true))
    expect(base).not.toBe(revealSessionScopeKey(1, 'plugin:b', true))
    expect(base).not.toBe(revealSessionScopeKey(1, 'plugin:a', false))
    expect(revealSessionScopeKey(undefined, undefined, false)).toBe('0::0')
  })

  test('clearing the page session on every scope change drops all cached values', () => {
    const scope = effectScope()
    const session = scope.run(() => createRevealSession()) as RevealSession
    const targetId = ref(1)
    const kind = ref('plugin:a')
    const available = ref(true)

    scope.run(() => {
      watchRevealSessionScope(session, () => revealSessionScopeKey(targetId.value, kind.value, available.value))
    })

    function seed() {
      const token = session.begin('api_token')
      expect(session.accept(token, 'tok_live_abcdef')).toBe(true)
    }

    seed()
    targetId.value = 2
    expect(session.cached('api_token')).toBeUndefined()

    seed()
    kind.value = 'plugin:b'
    expect(session.cached('api_token')).toBeUndefined()

    seed()
    available.value = false
    expect(session.cached('api_token')).toBeUndefined()

    scope.stop()
  })
})

describe('obtainRevealSecureSession', () => {
  test('uses a second-factor session without asking for the password', async () => {
    const openPassword = mock(() => Promise.resolve('password-session'))

    await expect(obtainRevealSecureSession(() => Promise.resolve('2fa-session'), openPassword))
      .resolves
      .toBe('2fa-session')
    expect(openPassword).not.toHaveBeenCalled()
  })

  test('asks for the password only when no second factor is available', async () => {
    const openSecondFactor = mock(() => Promise.resolve(''))

    await expect(obtainRevealSecureSession(openSecondFactor, () => Promise.resolve('password-session')))
      .resolves
      .toBe('password-session')
    expect(openSecondFactor).toHaveBeenCalledTimes(1)
  })

  test('a dismissed second-factor prompt aborts before the password prompt', async () => {
    const openPassword = mock(() => Promise.resolve('password-session'))
    const cancelled = new Error('cancelled')

    await expect(obtainRevealSecureSession(() => Promise.reject(cancelled), openPassword))
      .rejects
      .toBe(cancelled)
    expect(openPassword).not.toHaveBeenCalled()
  })
})
