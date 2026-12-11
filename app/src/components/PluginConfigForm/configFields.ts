import type { ConfigurationFieldType } from '@/api/plugin'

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
