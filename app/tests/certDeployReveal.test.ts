import type { TransientReveal } from '../src/components/SecretReveal/revealState'
import { describe, expect, mock, test } from 'bun:test'
import { effectScope, ref } from 'vue'
import {
  createTransientReveal,
  REVEAL_SECRET_HIDE_MS,
  watchRevealScope,
} from '../src/components/SecretReveal/revealState'
import { obtainRevealSecureSession } from '../src/components/SecretReveal/stepUp'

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
