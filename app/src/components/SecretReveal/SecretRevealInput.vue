<script setup lang="ts">
import type { InputPasswordProps } from 'antdv-next'
import type { RevealSession } from './revealSession'
import { EyeInvisibleOutlined, EyeOutlined } from '@antdv-next/icons'
import { TwoFACancelledError } from '@/components/TwoFA'
import { isApiErrorReported, isTwoFactorCancelled } from '@/lib/http'
import {
  CONFIGURATION_SECRET_MASK,
  configurationSecretDisplayText,
  configurationSecretInputReadonly,
  configurationSecretInputUpdate,
  configurationSecretMaskVisible,
  configurationSecretPlaceholder,
  configurationSecretToggleMode,
  isConfigurationValueRedacted,
} from '../PluginConfigForm/configFields'
import { createRevealField, createRevealSession } from './revealSession'
import { revealFailureMessage, watchRevealScope } from './revealState'

// Edits one configuration secret through the built-in visibility toggle of the
// masked input. A stored redacted value reveals its plaintext into the same
// input after the caller's step-up. The caller may share a page-scoped
// RevealSession across every field of an editor, so the plaintext is fetched
// once per field: closing the eye, the auto-mask and reopening it only toggle
// the local display. The value never reaches the form model, a store, a router
// state or a storage API; a typed replacement invalidates that field's cache
// and becomes the normal form value.
const props = defineProps<{
  fieldKey: string
  /** The form model value: a typed secret or the redaction placeholder. */
  value?: string
  /** The target the caller reveals from; absent or 0 means reveal is unavailable. */
  targetId?: number
  /** Fetches the stored plaintext after the caller's step-up. */
  reveal?: (fieldKey: string) => Promise<string>
  /** Page-scoped plaintext cache shared by every secret input of the editor. */
  revealSession?: RevealSession
}>()

const emit = defineEmits<{
  'update:value': [value: string | number | undefined]
}>()

const { message } = useGlobalApp()

// A page session is owned by the editor so its cache spans every field and
// lives exactly as long as the editor. A standalone input owns a fallback
// session that drops its cache when the input unmounts.
const session = props.revealSession ?? createRevealSession()
const field = createRevealField(session, () => props.fieldKey)

// The internal visibility of the password control is always driven from here,
// so switching between local and reveal modes can never leave it showing text.
const eyeVisible = ref(false)

// A stored secret renders the fixed mask as an overlay over an empty input.
// Focusing hides the overlay so typing and pasting produce only the typed
// text; blur restores it while the model is still the redaction sentinel.
const isFocused = ref(false)

function onFocus() {
  isFocused.value = true
}

function onBlur() {
  isFocused.value = false
}

const isRedacted = computed(() => isConfigurationValueRedacted(props.value))
const revealAvailable = computed(() => Boolean(props.reveal) && (props.targetId ?? 0) > 0)
const toggleMode = computed(() => configurationSecretToggleMode(isRedacted.value, revealAvailable.value))
const isRevealMode = computed(() => toggleMode.value === 'reveal')

// A stored secret keeps the input empty and shows the fixed mask overlay; the
// placeholder only labels an empty field. While the cached plaintext is on
// screen the input shows that value instead.
const maskVisible = computed(() => configurationSecretMaskVisible(
  props.value,
  isRevealMode.value && field.visible.value,
  isFocused.value,
))

const placeholder = computed(() => configurationSecretPlaceholder(
  props.value,
  isRevealMode.value && field.visible.value,
))

// A pending reveal and a visible plaintext both lock the input, so a native
// edit can neither overwrite the value that is about to arrive nor carry the
// displayed plaintext into the form model. A replacement is typed after the
// eye is closed, when the input shows the fixed mask again.
const revealReadonly = computed(() => configurationSecretInputReadonly(
  toggleMode.value,
  field.visible.value,
  field.loading.value,
))

// The cached plaintext is only a display value. It reaches the input through
// this computed value and is never written to the form model; the model keeps
// the redaction sentinel, so the save payload stays safe and the backend can
// reuse the stored value. Only a typed replacement becomes the form value.
const displayedValue = computed(() => configurationSecretDisplayText(
  props.value,
  isRevealMode.value
    ? session.cached(props.fieldKey)
    : undefined,
  isRevealMode.value && field.visible.value,
))

// A redacted value uses the built-in eye for the reveal flow; a typed value
// keeps the normal local show and mask toggle, and an unavailable reveal hides
// the eye instead of rendering one that cannot work.
const visibilityToggle = computed<NonNullable<InputPasswordProps['visibilityToggle']>>(() => {
  if (toggleMode.value === 'hidden')
    return false
  return {
    visible: eyeVisible.value,
    onVisibleChange,
  }
})

// The eye follows the display state, including an expiry that masks it from a
// timer rather than a click. Sync flushing keeps a controlled toggle from
// briefly leaving the input in the wrong mode.
watch(field.visible, visible => {
  eyeVisible.value = visible
}, { flush: 'sync' })

// A value fetched for one target or field never survives into the next one.
watchRevealScope(() => `${props.targetId ?? 0}:${props.fieldKey}`, () => field.edit())

// Leaving the reveal flow drops this field's cached plaintext and always
// masks the input; an unavailable reveal must not keep a stale cache either.
watch(toggleMode, mode => {
  if (mode !== 'reveal')
    field.edit()
})

// A model change made outside this input no longer describes the cached
// plaintext, and a pending reveal must not land on the new value. The caller
// maps a blank edit back to the placeholder, so this also covers resets.
watch(() => props.value, (next, previous) => {
  if (next === previous)
    return
  if (toggleMode.value !== 'reveal')
    return
  field.edit()
})

onBeforeUnmount(() => {
  eyeVisible.value = false
})

function onVisibleChange(next: boolean) {
  if (toggleMode.value === 'hidden')
    return
  if (toggleMode.value === 'builtin') {
    eyeVisible.value = next
    return
  }
  if (!next) {
    field.hide()
    return
  }
  if (field.visible.value || field.loading.value)
    return
  void loadSecret()
}

async function loadSecret() {
  const reveal = props.reveal
  if (!reveal)
    return
  const result = await field.open(reveal)
  // A response that was superseded or cleared shows nothing and says nothing.
  if (result.status !== 'failed')
    return
  if (result.error instanceof TwoFACancelledError || isTwoFactorCancelled(result.error) || isApiErrorReported(result.error))
    return
  // The reveal request opts out of the shared toast, so this caller shows the
  // localized refusal reason instead of the endpoint's English text.
  message.error(revealFailureMessage(result.error))
}

function onInput(value: string | number | undefined) {
  // The input is read-only while a reveal loads or its plaintext is visible.
  // The guard keeps a native update from carrying the displayed plaintext
  // into the form model even if the control forwards one.
  const update = configurationSecretInputUpdate(
    toggleMode.value,
    field.visible.value,
    field.loading.value,
  )
  if (update === 'ignore')
    return
  if (update === 'replace') {
    // Typing over a redacted value (reveal available or not) replaces the mask
    // end to end: drop this field's cached plaintext and mask it, then write
    // the typed value through the caller's sentinel-aware handler.
    field.edit()
  }
  emit('update:value', value)
}
</script>

<template>
  <div class="relative">
    <AInputPassword
      :value="displayedValue"
      :placeholder="placeholder"
      :icon-visible="eyeVisible"
      :visibility-toggle="visibilityToggle"
      :readonly="revealReadonly"
      autocomplete="new-password"
      @focus="onFocus"
      @blur="onBlur"
      @update:value="onInput"
    >
      <template #iconRender="{ visible: passwordVisible }">
        <ASpin
          v-if="toggleMode === 'reveal' && field.loading.value"
          size="small"
        />
        <EyeOutlined v-else-if="passwordVisible" />
        <EyeInvisibleOutlined v-else />
      </template>
    </AInputPassword>
    <span
      v-if="maskVisible"
      class="secret-mask-overlay"
      aria-hidden="true"
    >{{ CONFIGURATION_SECRET_MASK }}</span>
  </div>
</template>

<style scoped>
/* Aligned with the input's text start; pointer events stay with the input. */
.secret-mask-overlay {
  position: absolute;
  inset-block: 0;
  left: 11px;
  display: flex;
  align-items: center;
  pointer-events: none;
  user-select: none;
  color: var(--ant-color-text);
}
</style>
