import { describe, expect, mock, spyOn, test } from 'bun:test'

interface RevealCall {
  url: string
  data?: unknown
  config?: unknown
}

const calls: RevealCall[] = []

mock.module('@uozi-admin/request', () => ({
  http: {
    post: async (url: string, data?: unknown, config?: unknown) => {
      calls.push({ url, data, config })
      return {
        values: { api_token: 'tok_live_abcdef' },
      }
    },
  },
  useCurdApi: () => ({
    getUrl: () => '/cert_deploy_targets',
  }),
}))

const { revealCertDeploySecret } = await import('../src/api/cert_deploy')

describe('revealCertDeploySecret', () => {
  test('posts exactly the requested field and returns the values map', async () => {
    calls.length = 0

    const values = await revealCertDeploySecret(7, ['api_token'])

    expect(calls).toHaveLength(1)
    expect(calls[0].url).toBe('/cert_deploy_targets/7/reveal')
    expect(calls[0].data).toEqual({
      fields: ['api_token'],
    })
    expect(values).toEqual({ api_token: 'tok_live_abcdef' })
  })

  test('opts out of the shared toast so the caller shows a translated refusal', async () => {
    calls.length = 0

    await revealCertDeploySecret(7, ['api_token'])

    expect(calls[0].config).toMatchObject({
      skipAuthRedirect: true,
      skipErrHandling: true,
    })
  })

  test('never logs the revealed value', async () => {
    const spies = [
      spyOn(console, 'log'),
      spyOn(console, 'info'),
      spyOn(console, 'debug'),
      spyOn(console, 'warn'),
      spyOn(console, 'error'),
    ]

    try {
      await revealCertDeploySecret(7, ['api_token'])
      for (const spy of spies)
        expect(spy).not.toHaveBeenCalled()
    }
    finally {
      for (const spy of spies)
        spy.mockRestore()
    }
  })
})
