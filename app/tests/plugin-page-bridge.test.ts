import { describe, expect, test } from 'bun:test'
import {
  PAGE_HTTP_MESSAGE,
  parsePageHttpRequest,
  resolvePluginHttpUrl,
} from '../src/plugin/pageBridge'

const BASE = 'https://ui.example.com/app/'

function message(overrides: Record<string, unknown> = {}) {
  return {
    type: PAGE_HTTP_MESSAGE,
    id: 'com.example.demo',
    method: 'GET',
    path: '/status?x=1',
    ...overrides,
  }
}

describe('parsePageHttpRequest', () => {
  test('accepts a GET with a query and the root path', () => {
    expect(parsePageHttpRequest(message())).toStrictEqual({
      id: 'com.example.demo',
      method: 'GET',
      path: '/status?x=1',
      body: undefined,
    })
    expect(parsePageHttpRequest(message({ path: '/' }))?.path).toBe('/')
    expect(parsePageHttpRequest(message({ method: 'DELETE', id: 12 }))).toStrictEqual({
      id: 12,
      method: 'DELETE',
      path: '/status?x=1',
      body: undefined,
    })
  })

  test('accepts every allowed method', () => {
    for (const method of [
      'GET',
      'HEAD',
      'POST',
      'PUT',
      'PATCH',
      'DELETE',
    ])
      expect(parsePageHttpRequest(message({ method }))?.method).toBe(method)
  })

  test('rejects anything but an exact nginx-ui:http message', () => {
    const invalid = [
      undefined,
      null,
      'nginx-ui:http',
      {},
      message({ type: 'nginx-ui:token' }),
      message({ type: 'Nginx-UI:http' }),
      message({ id: '' }),
      message({
        id: 'x'.repeat(65),
      }),
      message({ id: Number.NaN }),
      message({ id: Number.POSITIVE_INFINITY }),
      message({ id: Number.NEGATIVE_INFINITY }),
      message({ method: 'CONNECT' }),
      message({ method: 'TRACE' }),
      message({ method: 'get' }),
      message({ method: 'OPTIONS' }),
      message({ path: 'status' }),
      message({ path: '//evil' }),
      message({ path: '/a//b' }),
      message({ path: 'https://evil' }),
      message({ path: '/a\\b' }),
      message({ path: '/a\nb' }),
      message({ path: '/a\u0000b' }),
      message({ path: `/${'a'.repeat(2048)}` }),
    ]

    for (const data of invalid)
      expect(parsePageHttpRequest(data)).toBeUndefined()
  })
})

describe('resolvePluginHttpUrl', () => {
  test('resolves a path under the plugin HTTP endpoints', () => {
    expect(resolvePluginHttpUrl('com.example.demo', '/status?x=1', BASE))
      .toBe('https://ui.example.com/app/api/plugins/com.example.demo/http/status?x=1')
    expect(resolvePluginHttpUrl('com.example.demo', '/', BASE))
      .toBe('https://ui.example.com/app/api/plugins/com.example.demo/http/')
  })

  test('encodes the plugin id', () => {
    expect(resolvePluginHttpUrl('a b', '/status?x=1', BASE))
      .toBe('https://ui.example.com/app/api/plugins/a%20b/http/status?x=1')
  })

  test('keeps the result inside the plugin endpoints', () => {
    for (const path of [
      '/status',
      '/',
      '/status?x=1',
      '/deep/path',
      '/a/../b',
      '/b',
    ]) {
      const url = resolvePluginHttpUrl('com.example.demo', path, BASE)
      expect(url).toBeDefined()
      expect(url!.startsWith('https://ui.example.com/app/api/plugins/com.example.demo/http/')).toBe(true)
    }
  })

  test('rejects a path that leaves the plugin endpoints', () => {
    for (const path of [
      '/../settings',
      '/a/../../settings',
      '/../../../../etc/passwd',
      '//evil',
      '/a//b',
      'https://evil',
      '/a\\b',
      '/a\u0000b',
      '/a\nb',
      `/${'a'.repeat(2048)}`,
    ]) {
      expect(resolvePluginHttpUrl('com.example.demo', path, BASE)).toBeUndefined()
    }
  })

  test('ignores the hash of the host URL', () => {
    expect(resolvePluginHttpUrl('com.example.demo', '/status', 'https://ui.example.com/app/#/plugins/com.example.demo/pages/status'))
      .toBe('https://ui.example.com/app/api/plugins/com.example.demo/http/status')
  })
})
