import { beforeEach, describe, expect, mock, test } from 'bun:test'

const messageError = mock(() => {})

// Mock the static antdv-next message singleton that @uozi-admin/curd also
// imports, before the error module resolves it.
mock.module('antdv-next', () => ({
  message: {
    error: messageError,
  },
}))

Object.assign(globalThis, {
  $gettext: (value: string) => value,
})

const { useMessageDedupe } = await import('../src/lib/http/error')

describe('HTTP error message holder', () => {
  beforeEach(() => {
    messageError.mockClear()
  })

  test('reports API errors through the static antdv-next message holder', async () => {
    await useMessageDedupe().error('deploy target config field zone_id is invalid')
    expect(messageError).toHaveBeenCalledTimes(1)
    expect(messageError).toHaveBeenCalledWith('deploy target config field zone_id is invalid', 5)
  })

  test('suppresses the same content within the dedupe interval', async () => {
    const dedupe = useMessageDedupe(60_000)
    const content = 'deploy target config field zone_id is invalid'
    await dedupe.error(content)
    await dedupe.error(content)
    expect(messageError).toHaveBeenCalledTimes(1)
  })
})
