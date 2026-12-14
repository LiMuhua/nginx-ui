<script setup lang="ts">
import { EyeOutlined } from '@antdv-next/icons'
import { TwoFACancelledError } from '@/components/TwoFA'
import { isApiErrorReported, isTwoFactorCancelled } from '@/lib/http'
import { createTransientReveal, watchRevealScope } from './revealState'

// Reveals one stored secret field on demand and shows the plaintext only in
// a transient popover. The value is never bound to the form, a store, a
// router state or a storage API; it is dropped when the popover closes or
// after the auto-hide delay, and a response for a previous target or field is
// discarded.
const props = defineProps<{
  fieldKey: string
  targetId: number
  reveal: (fieldKey: string) => Promise<string>
}>()

const { message } = useGlobalApp()
const { value, visible, loading, begin, show, fail, hide } = createTransientReveal()
const copied = ref(false)
let copiedTimer: ReturnType<typeof setTimeout> | undefined

watchRevealScope(() => `${props.targetId}:${props.fieldKey}`, hide)

// Unmounting disposes the component scope, and the reveal state drops its
// value there; only the copy feedback timer needs explicit cleanup.
onBeforeUnmount(() => {
  clearTimeout(copiedTimer)
})

function onOpenChange(open: boolean) {
  if (!open)
    hide()
}

async function loadSecret() {
  const attempt = begin()
  copied.value = false
  try {
    show(attempt, await props.reveal(props.fieldKey))
  }
  catch (error) {
    fail(attempt)
    visible.value = false
    if (error instanceof TwoFACancelledError || isTwoFactorCancelled(error) || isApiErrorReported(error))
      return
    message.error($gettext('Failed to reveal the stored value'))
  }
}

function toggle() {
  if (visible.value)
    return hide()
  if (loading.value)
    return
  void loadSecret()
}

async function copyValue() {
  try {
    await navigator.clipboard.writeText(value.value)
    copied.value = true
    clearTimeout(copiedTimer)
    copiedTimer = setTimeout(() => {
      copied.value = false
    }, 1500)
  }
  catch {
    message.error($gettext('Failed to copy to clipboard'))
  }
}
</script>

<template>
  <APopover
    :open="visible"
    trigger="click"
    placement="bottomRight"
    @open-change="onOpenChange"
  >
    <span class="inline-flex">
      <AButton
        size="small"
        type="text"
        :loading="loading"
        :aria-label="$gettext('Reveal stored value')"
        :title="$gettext('Reveal stored value')"
        @click="toggle"
      >
        <template #icon>
          <EyeOutlined />
        </template>
      </AButton>
    </span>
    <template #content>
      <div class="flex w-72 flex-col gap-2">
        <div
          v-if="loading"
          class="flex justify-center py-2"
        >
          <ASpin size="small" />
        </div>
        <template v-else>
          <AInput
            readonly
            :value="value"
            class="font-mono"
            autocomplete="off"
            data-lpignore="true"
            data-1p-ignore="true"
          />
          <div class="flex items-center justify-between gap-3">
            <span class="text-xs opacity-70">{{ $gettext('Hides after 30 seconds') }}</span>
            <AButton
              size="small"
              @click="copyValue"
            >
              {{ copied ? $gettext('Copied') : $gettext('Copy') }}
            </AButton>
          </div>
        </template>
      </div>
    </template>
  </APopover>
</template>
