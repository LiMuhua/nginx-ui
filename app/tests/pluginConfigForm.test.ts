import { describe, expect, test } from 'bun:test'
import { PROTECTED_VALUE_PLACEHOLDER } from '@/api/settings'
import {
  configurationFieldControl,
  configurationSecretDisplayValue,
  isConfigurationFieldEmpty,
  isConfigurationValueRedacted,
  parseConfigurationList,
  serializeConfigurationList,
  updateConfigurationSecretValue,
} from '../src/components/PluginConfigForm/configFields'

describe('parseConfigurationList', () => {
  test('keeps string items of a JSON array', () => {
    expect(parseConfigurationList('["a","b"]')).toEqual(['a', 'b'])
    expect(parseConfigurationList('[1,"a",null]')).toEqual(['a'])
  })

  test('renders absent, malformed and non-array values as no rows', () => {
    expect(parseConfigurationList()).toEqual([])
    expect(parseConfigurationList('')).toEqual([])
    expect(parseConfigurationList('abc')).toEqual([])
    expect(parseConfigurationList('{}')).toEqual([])
    expect(parseConfigurationList('null')).toEqual([])
  })
})

describe('serializeConfigurationList', () => {
  test('stores the rows as a JSON array string', () => {
    expect(serializeConfigurationList(['a', 'b'])).toBe('["a","b"]')
    expect(serializeConfigurationList([''])).toBe('[""]')
  })

  test('returns undefined for an empty list so the key is deleted', () => {
    expect(serializeConfigurationList([])).toBeUndefined()
  })
})

describe('isConfigurationFieldEmpty', () => {
  test('treats a blank value as empty whatever the type', () => {
    expect(isConfigurationFieldEmpty('text', '')).toBe(true)
    expect(isConfigurationFieldEmpty('text', ' ')).toBe(true)
    expect(isConfigurationFieldEmpty('list', '')).toBe(true)
    expect(isConfigurationFieldEmpty(undefined, undefined)).toBe(true)
  })

  test('keeps non-blank scalar values', () => {
    expect(isConfigurationFieldEmpty('text', 'a')).toBe(false)
    expect(isConfigurationFieldEmpty('number', '0')).toBe(false)
    expect(isConfigurationFieldEmpty('bool', 'false')).toBe(false)
  })

  test('treats a list without a non-blank string as empty', () => {
    expect(isConfigurationFieldEmpty('list', '[]')).toBe(true)
    expect(isConfigurationFieldEmpty('list', '[""]')).toBe(true)
    expect(isConfigurationFieldEmpty('list', '[" "]')).toBe(true)
    expect(isConfigurationFieldEmpty('list', 'null')).toBe(true)
    expect(isConfigurationFieldEmpty('list', '[1]')).toBe(true)
  })

  test('keeps a list with a non-blank string and leaves malformed values to the plugin', () => {
    expect(isConfigurationFieldEmpty('list', '["a"]')).toBe(false)
    expect(isConfigurationFieldEmpty('list', '["a",""]')).toBe(false)
    expect(isConfigurationFieldEmpty('list', 'abc')).toBe(false)
    expect(isConfigurationFieldEmpty('list', '{}')).toBe(false)
  })
})

describe('configurationFieldControl', () => {
  test('renders a redacted secret as the masked input whatever its declared type', () => {
    const secretList = { type: 'list' as const, secret: true }
    const secretTextarea = { type: 'textarea' as const, secret: true }
    expect(configurationFieldControl(secretList, PROTECTED_VALUE_PLACEHOLDER)).toBe('secret')
    expect(configurationFieldControl(secretTextarea, PROTECTED_VALUE_PLACEHOLDER)).toBe('secret')
  })

  test('keeps the declared control for an untouched non-redacted secret and for non-secrets', () => {
    const secretList = { type: 'list' as const, secret: true }
    expect(configurationFieldControl(secretList, '["a","b"]')).toBe('list')
    expect(configurationFieldControl(secretList)).toBe('list')
    expect(configurationFieldControl({ type: 'list', secret: false }, PROTECTED_VALUE_PLACEHOLDER)).toBe('list')
    expect(configurationFieldControl({ type: 'text', secret: true }, 'abc')).toBe('secret')
    expect(configurationFieldControl({ type: 'number' }, '30')).toBe('number')
    expect(configurationFieldControl({}, 'abc')).toBe('text')
  })
})

describe('isConfigurationValueRedacted', () => {
  test('matches only the redaction placeholder', () => {
    expect(isConfigurationValueRedacted(PROTECTED_VALUE_PLACEHOLDER)).toBe(true)
    expect(isConfigurationValueRedacted('')).toBe(false)
    expect(isConfigurationValueRedacted('["a","b"]')).toBe(false)
    expect(isConfigurationValueRedacted()).toBe(false)
  })
})

describe('configurationSecretDisplayValue', () => {
  test('shows a redacted list as blank and keeps an edited echo', () => {
    expect(configurationSecretDisplayValue(PROTECTED_VALUE_PLACEHOLDER)).toBe('')
    expect(configurationSecretDisplayValue('["a","b"]')).toBe('["a","b"]')
    expect(configurationSecretDisplayValue()).toBeUndefined()
  })
})

describe('updateConfigurationSecretValue', () => {
  test('keeps the placeholder on an untouched blank echo', () => {
    expect(updateConfigurationSecretValue(PROTECTED_VALUE_PLACEHOLDER, '')).toBe(PROTECTED_VALUE_PLACEHOLDER)
    expect(updateConfigurationSecretValue(PROTECTED_VALUE_PLACEHOLDER, undefined)).toBe(PROTECTED_VALUE_PLACEHOLDER)
    expect(updateConfigurationSecretValue(PROTECTED_VALUE_PLACEHOLDER, null)).toBe(PROTECTED_VALUE_PLACEHOLDER)
  })

  test('replaces the placeholder with a typed value, including a list', () => {
    expect(updateConfigurationSecretValue(PROTECTED_VALUE_PLACEHOLDER, '["c"]')).toBe('["c"]')
    expect(updateConfigurationSecretValue(PROTECTED_VALUE_PLACEHOLDER, 30)).toBe('30')
    expect(updateConfigurationSecretValue(undefined, 'abc')).toBe('abc')
  })

  test('clears an ordinary blank input', () => {
    expect(updateConfigurationSecretValue('old', '')).toBeUndefined()
  })
})
