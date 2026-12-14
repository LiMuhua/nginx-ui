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

/** The mask a stored secret shows while its plaintext is hidden, so the input never looks empty. */
export const CONFIGURATION_SECRET_MASKED_PLACEHOLDER = '••••••••'

/** What an empty secret input tells the user: only a stored redacted value shows a mask. */
export type ConfigurationSecretPlaceholderKind = 'masked' | undefined

/**
 * Picks the placeholder kind for a secret input. An empty or typed field shows
 * no hint: "leave blank" would mislead an unsaved required field, where nothing
 * is stored yet.
 */
export function configurationSecretPlaceholderKind(value?: string): ConfigurationSecretPlaceholderKind {
  if (isConfigurationValueRedacted(value))
    return 'masked'
  return undefined
}

/**
 * Inline value of a secret input. A revealed plaintext replaces the masked
 * echo in the same input; the form model keeps the placeholder until the user
 * edits the field. An empty or dropped plaintext renders an empty input, which
 * is why an empty stored secret still shows nothing while revealed.
 */
export function configurationSecretDisplayText(
  stored: string | undefined,
  plaintext: string | undefined,
  isRevealed: boolean,
): string | undefined {
  return isRevealed
    ? plaintext ?? ''
    : configurationSecretDisplayValue(stored)
}

/**
 * The placeholder of a secret input. A hidden redacted value keeps its mask so
 * an untouched field never looks empty; a revealed value shows no mask, since
 * the input already holds the plaintext.
 */
export function configurationSecretPlaceholder(
  value: string | undefined,
  isRevealed: boolean,
): string | undefined {
  if (isRevealed)
    return undefined
  return configurationSecretPlaceholderKind(value) === 'masked'
    ? CONFIGURATION_SECRET_MASKED_PLACEHOLDER
    : undefined
}

/**
 * How the built-in visibility toggle of a secret input behaves. A redacted
 * value uses the reveal flow only when it is available; without it the eye is
 * hidden, so the control never shows an eye that cannot work. A value the user
 * typed toggles locally as usual.
 */
export type ConfigurationSecretToggleMode = 'builtin' | 'reveal' | 'hidden'

/** Picks the visibility toggle mode of a secret input from its redaction and reveal availability. */
export function configurationSecretToggleMode(
  redacted: boolean,
  revealAvailable: boolean,
): ConfigurationSecretToggleMode {
  if (!redacted)
    return 'builtin'
  return revealAvailable
    ? 'reveal'
    : 'hidden'
}

/**
 * Whether a secret input must stay read-only. A pending reveal and a visible
 * plaintext both lock the input, so a native edit can neither overwrite the
 * value that is about to arrive nor carry the displayed plaintext into the
 * form model. A replacement can be typed after the eye is closed, when the
 * masked input renders empty.
 */
export function configurationSecretInputReadonly(
  mode: ConfigurationSecretToggleMode,
  isVisible: boolean,
  isLoading: boolean,
): boolean {
  return mode === 'reveal' && (isVisible || isLoading)
}

/** What a native update of a secret input does with the submitted text. */
export type ConfigurationSecretInputUpdate = 'ignore' | 'replace' | 'emit'

/**
 * Decides what a secret input does with a native update. A pending reveal and
 * a visible plaintext ignore it: the control forwards the whole input value,
 * so the displayed plaintext must never reach the form model. A hidden reveal
 * flow treats the text as a typed replacement that invalidates the cache; any
 * other edit becomes the normal form value.
 */
export function configurationSecretInputUpdate(
  mode: ConfigurationSecretToggleMode,
  isVisible: boolean,
  isLoading: boolean,
): ConfigurationSecretInputUpdate {
  if (isVisible || isLoading)
    return 'ignore'
  return mode === 'reveal'
    ? 'replace'
    : 'emit'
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
