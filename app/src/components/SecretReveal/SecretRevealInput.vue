<script setup lang="ts">
import type { InputPasswordProps } from 'antdv-next'
import { EyeInvisibleOutlined, EyeOutlined } from '@antdv-next/icons'
import { TwoFACancelledError } from '@/components/TwoFA'
import { isApiErrorReported, isTwoFactorCancelled } from '@/lib/http'
import {
  CONFIGURATION_SECRET_MASKED_PLACEHOLDER,
  configurationSecretDisplayText,
  configurationSecretInputReadonly,
  configurationSecretPlaceholderKind,
  configurationSecretToggleMode,
  isConfigurationValueRedacted,
} from '../PluginConfigForm/configFields'
import { createTransientReveal, watchRevealScope } from './revealState'

// Edits one configuration secret through the built-in visibility toggle of the
// masked input. A stored redacted value reveals its plaintext into the same
// input after the caller's step-up; the value never reaches the form model,
// a store, a router state or a storage API. It is dropped when the eye closes
// it, after the auto-hide delay, when the target or field changes, or on
// unmount, and a typed replacement becomes the normal form value.
const props = defineProps<{
  fieldKey: string
  /** The form model value: a typed secret or the redaction placeholder. */
  value?: string
  /** The target the caller reveals from; absent or 0 means reveal is unavailable. */
  targetId?: number
  /** Fetches the stored plaintext after the caller's step-up. */
  reveal?: (fieldKey: string) => Promise<string>
}>()

const emit = defineEmits<{
  'update:value': [value: string | number | undefined]
}>()

const { message } = useGlobalApp()
const {
  value: revealedValue,
  visible: revealVisible,
  loading: revealLoading,
  begin,
  show,
  fail,
  hide,
} = createTransientReveal()

// The internal visibility of the password control is always driven from here,
// so switching between local and reveal modes can never leave it showing text.
const eyeVisible = ref(false)

const isRedacted = computed(() => isConfigurationValueRedacted(props.value))
const revealAvailable = computed(() => Boolean(props.reveal) && (props.targetId ?? 0) > 0)
const toggleMode = computed(() => configurationSecretToggleMode(isRedacted.value, revealAvailable.value))

const placeholder = computed(() =>
  configurationSecretPlaceholderKind(props.value) === 'masked'
    ? CONFIGURATION_SECRET_MASKED_PLACEHOLDER
    : undefined,
)

// A revealed plaintext and a pending reveal are read-only: the input cannot
// emit its native text, so the plaintext cannot reach the form model from an
// edit. Close the eye first to type a replacement.
const revealReadonly = computed(() => configurationSecretInputReadonly(
  toggleMode.value,
  revealVisible.value,
  revealLoading.value,
))

// The revealed plaintext is only a transient display: it reaches the input
// through this computed value and is never written to the form model. Only a
// replacement typed after closing the eye becomes the form value.
const displayedValue = computed(() => configurationSecretDisplayText(
  props.value,
  revealedValue.value,
  revealVisible.value && toggleMode.value === 'reveal',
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

// Drops the transient value and masks the input again.
function closeReveal() {
  eyeVisible.value = false
  hide()
}

// The eye follows the reveal state, including an expiry that hides it from
// a timer rather than a click.
watch(revealVisible, visible => {
  eyeVisible.value = visible
})

// A value fetched for one target or field never survives into the next one.
watchRevealScope(() => `${props.targetId ?? 0}:${props.fieldKey}`, closeReveal)

// Leaving the reveal flow drops any value it still shows or fetches, and
// always masks the input.
watch(toggleMode, mode => {
  if (mode !== 'reveal')
    closeReveal()
})

// An external model change while revealed also drops the value; an edit made
// in this input already closes the reveal before the model update.
watch(() => props.value, (next, previous) => {
  if (next !== previous && toggleMode.value === 'reveal' && (revealVisible.value || revealLoading.value))
    closeReveal()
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
    closeReveal()
    return
  }
  if (revealVisible.value || revealLoading.value)
    return
  void loadSecret()
}

async function loadSecret() {
  const reveal = props.reveal
  if (!reveal)
    return
  const attempt = begin()
  try {
    show(attempt, await reveal(props.fieldKey))
  }
  catch (error) {
    // A failure that belongs to a discarded attempt shows nothing.
    if (!fail(attempt))
      return
    if (error instanceof TwoFACancelledError || isTwoFactorCancelled(error) || isApiErrorReported(error))
      return
    message.error($gettext('Failed to reveal the stored value'))
  }
}

function onInput(value: string | number | undefined) {
  if (revealVisible.value || revealLoading.value) {
    // The native text contains the revealed plaintext: drop it and keep the
    // stored placeholder instead of writing it to the form model.
    closeReveal()
    emit('update:value', undefined)
    return
  }
  // A typed replacement becomes the normal form value through the caller's
  // sentinel-aware handler.
  emit('update:value', value)
}
</script>

<template>
  <AInputPassword
    :value="displayedValue"
    :placeholder="placeholder"
    :icon-visible="eyeVisible"
    :visibility-toggle="visibilityToggle"
    :readonly="revealReadonly"
    autocomplete="new-password"
    @update:value="onInput"
  >
    <template #iconRender="{ visible: passwordVisible }">
      <ASpin
        v-if="toggleMode === 'reveal' && revealLoading"
        size="small"
      />
      <EyeOutlined v-else-if="passwordVisible" />
      <EyeInvisibleOutlined v-else />
    </template>
  </AInputPassword>
</template>
