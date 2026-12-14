<script setup lang="ts">
import type { InputPasswordRef } from 'antdv-next'

// Content of the step-up dialog an account without a second factor confirms
// with its current password. The value stays in this component, is cleared when
// the dialog closes, and is forwarded encrypted by the caller.
const props = defineProps<{
  verify: (password: string) => Promise<boolean>
}>()

const password = ref('')
const loading = ref(false)
const inputRef = useTemplateRef<InputPasswordRef>('inputRef')
const canSubmit = computed(() => password.value.length > 0 && !loading.value)

async function submit() {
  if (!canSubmit.value)
    return
  loading.value = true
  try {
    const accepted = await props.verify(password.value)
    if (!accepted)
      password.value = ''
  }
  finally {
    loading.value = false
  }
}

onMounted(() => {
  nextTick(() => inputRef.value?.focus())
})

onBeforeUnmount(() => {
  password.value = ''
})
</script>

<template>
  <div class="mt-3">
    <p class="mb-3">
      {{ $gettext('This account has no second factor enrolled. Re-enter your current password to reveal the stored value.') }}
    </p>
    <AInputPassword
      ref="inputRef"
      v-model:value="password"
      autocomplete="current-password"
      :placeholder="$gettext('Current password')"
      @press-enter="submit"
    />
    <div class="mt-4 flex justify-end">
      <AButton
        type="primary"
        :loading="loading"
        :disabled="!canSubmit"
        @click="submit"
      >
        {{ $gettext('Continue') }}
      </AButton>
    </div>
  </div>
</template>
