<script setup lang="ts">
import type { ConfigurationField } from '@/api/plugin'
import { PROTECTED_VALUE_PLACEHOLDER } from '@/api/settings'
import ListFieldInput from '@/components/ListFieldInput'
import SecretRevealButton from '@/components/SecretReveal/SecretRevealButton.vue'
import { translatePluginText } from '@/plugin/text'
import {
  configurationFieldControl,
  configurationSecretDisplayValue,
  isConfigurationValueRedacted,
  parseConfigurationList,
  serializeConfigurationList,
  updateConfigurationSecretValue,
} from './configFields'

// Renders the form a plugin declares for a notify channel, a probe kind, a
// storage backend or a deploy target.
// It only renders form items, so it must sit inside an AForm of the caller.
// Every value is a string, as on the wire: numbers in decimal, booleans as
// "true" or "false".
const props = defineProps<{
  fields: ConfigurationField[]
  /**
   * Fetches one stored secret of a saved target after a step-up. Present only
   * when the caller may reveal values; the plaintext never reaches the form.
   */
  revealSecret?: (fieldKey: string) => Promise<string>
  /** The target the reveal handler reads, used to drop a value when the edited target changes. */
  revealSecretTargetId?: number
}>()

const values = defineModel<Record<string, string>>({
  default: () => ({}),
})

function update(key: string, value: string | number | null | undefined) {
  const next = { ...values.value }
  if (value === undefined || value === null || value === '')
    delete next[key]
  else
    next[key] = String(value)
  values.value = next
}

// A redacted secret renders as a masked input whatever its declared type, so
// the placeholder never reaches a typed control that cannot parse it.
function controlOf(field: ConfigurationField) {
  return configurationFieldControl(field, values.value[field.key])
}

// A schema-drifted target reads every value as the redaction placeholder. A
// non-secret field shows it as empty and keeps it in the model, so an
// untouched field still blocks the save until a value is typed.
function displayValue(key: string): string | undefined {
  const value = values.value[key]
  if (value === PROTECTED_VALUE_PLACEHOLDER)
    return undefined
  return value
}

// A blank echo keeps the stored placeholder; typing replaces it.
function onSecret(key: string, value: string | number | null | undefined) {
  update(key, updateConfigurationSecretValue(values.value[key], value))
}

function numberValue(key: string): number | undefined {
  const raw = displayValue(key)
  if (raw === undefined || raw === '')
    return undefined
  const parsed = Number(raw)
  return Number.isNaN(parsed)
    ? undefined
    : parsed
}

function onNumber(key: string, value: number | string | null) {
  update(key, value)
}

function onBool(key: string, checked: boolean | string | number) {
  update(key, checked === true
    ? 'true'
    : 'false')
}

// A list field is one config string holding a JSON array of strings. An empty
// list deletes the key, since an absent value is an empty field.
function onList(key: string, list: string[]) {
  const next = { ...values.value }
  const serialized = serializeConfigurationList(list)
  if (serialized === undefined)
    delete next[key]
  else
    next[key] = serialized
  values.value = next
}
</script>

<template>
  <AFormItem
    v-for="field in props.fields"
    :key="field.key"
    :label="translatePluginText(field.display_name)"
    :extra="translatePluginText(field.help_text) || undefined"
    :required="field.required"
  >
    <ASwitch
      v-if="controlOf(field) === 'bool'"
      :checked="displayValue(field.key) === 'true'"
      @change="(checked: boolean | string | number) => onBool(field.key, checked)"
    />
    <AInputNumber
      v-else-if="controlOf(field) === 'number'"
      :value="numberValue(field.key)"
      class="w-full"
      @change="(value: number | string | null) => onNumber(field.key, value)"
    />
    <ATextarea
      v-else-if="controlOf(field) === 'textarea'"
      :value="displayValue(field.key)"
      :rows="4"
      @update:value="(value?: string | number) => update(field.key, value)"
    />
    <ListFieldInput
      v-else-if="controlOf(field) === 'list'"
      :value="parseConfigurationList(displayValue(field.key))"
      :secret="field.secret"
      @update:value="(list: string[]) => onList(field.key, list)"
    />
    <div
      v-else-if="controlOf(field) === 'secret'"
      class="flex items-center gap-2"
    >
      <AInputPassword
        :value="configurationSecretDisplayValue(values[field.key])"
        :placeholder="isConfigurationValueRedacted(values[field.key]) ? $gettext('Leave blank will not change anything') : undefined"
        autocomplete="new-password"
        class="flex-1"
        @update:value="(value?: string | number) => onSecret(field.key, value)"
      />
      <SecretRevealButton
        v-if="field.secret && props.revealSecret && props.revealSecretTargetId && isConfigurationValueRedacted(values[field.key])"
        :field-key="field.key"
        :target-id="props.revealSecretTargetId"
        :reveal="props.revealSecret"
      />
    </div>
    <AInput
      v-else
      :value="displayValue(field.key)"
      @update:value="(value?: string | number) => update(field.key, value)"
    />
  </AFormItem>
</template>
