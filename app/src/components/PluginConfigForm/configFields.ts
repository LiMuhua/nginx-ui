import type { ConfigurationField, ConfigurationFieldType } from '@/api/plugin'
import { PROTECTED_VALUE_PLACEHOLDER } from '@/api/settings'

/** Turns the stored JSON array string of a list field into the rows the form edits. Absent, malformed and non-array values render as no rows; the plugin owns the shape errors. */
export function parseConfigurationList(value?: string): string[] {
  if (!value)
    return []
  try {
    const parsed = JSON.parse(value)
    return Array.isArray(parsed)
      ? parsed.filter((item): item is string => typeof item === 'string')
      : []
  }
  catch {
    return []
  }
}

/** Stores the rows as one config string. An empty list returns undefined so the caller deletes the key. */
export function serializeConfigurationList(list: string[]): string | undefined {
  return list.length === 0
    ? undefined
    : JSON.stringify(list)
}

/** Mirrors plugin.ConfigurationValueMissing: a blank value is empty whatever the type, and a list is empty when it holds no non-blank string. Malformed values are left to the plugin. */
export function isConfigurationFieldEmpty(fieldType: ConfigurationFieldType | undefined, value?: string): boolean {
  if (!value || !value.trim())
    return true
  if (fieldType !== 'list')
    return false
  try {
    const parsed = JSON.parse(value)
    if (parsed === null)
      return true
    return Array.isArray(parsed) && !parsed.some(item => typeof item === 'string' && item.trim() !== '')
  }
  catch {
    return false
  }
}

/** The form control that edits one field. A secret reads as a masked input. */
export type ConfigurationFieldControl = 'text' | 'textarea' | 'number' | 'bool' | 'list' | 'secret'

/** A stored secret reads back as the redaction placeholder instead of its plaintext. */
export function isConfigurationValueRedacted(value?: string): boolean {
  return value === PROTECTED_VALUE_PLACEHOLDER
}

/**
 * Picks the control for a field. A redacted secret renders as the masked
 * secret input whatever its declared type: the placeholder must not reach a
 * typed control such as the list editor, which cannot parse it and would
 * replace the stored value from an unrelated edit.
 */
export function configurationFieldControl(
  field: Pick<ConfigurationField, 'type' | 'secret'>,
  value?: string,
): ConfigurationFieldControl {
  if (field.secret && isConfigurationValueRedacted(value))
    return 'secret'
  if (field.type === 'bool')
    return 'bool'
  if (field.type === 'number')
    return 'number'
  if (field.type === 'textarea')
    return 'textarea'
  if (field.type === 'list')
    return 'list'
  if (field.secret)
    return 'secret'
  return 'text'
}

/** A redacted value displays as an empty masked input so typing starts clean; the model keeps the placeholder. */
export function configurationSecretDisplayValue(value?: string): string | undefined {
  if (isConfigurationValueRedacted(value))
    return ''
  return value
}

/** Applies a masked input edit. A blank value keeps a stored placeholder, so an untouched echo does not clear the stored credential. */
export function updateConfigurationSecretValue(
  current: string | undefined,
  value: string | number | null | undefined,
): string | undefined {
  if (value === undefined || value === null || value === '') {
    if (isConfigurationValueRedacted(current))
      return current
    return undefined
  }
  return String(value)
}
