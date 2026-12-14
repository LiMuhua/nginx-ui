<script setup lang="ts">
import type { CertDeployTarget } from '@/api/cert_deploy'
import { ExperimentOutlined } from '@antdv-next/icons'
import { revealCertDeploySecret, testDeployTarget } from '@/api/cert_deploy'
import PluginConfigForm from '@/components/PluginConfigForm'
import { isConfigurationFieldEmpty } from '@/components/PluginConfigForm/configFields'
import { useRevealStepUp } from '@/components/SecretReveal/useRevealStepUp'
import { useSettingsStore } from '@/pinia'
import { translatePluginText } from '@/plugin/text'
import {
  certificateOptions,
  deployKinds,
  findDeployKind,
  loadCertificateOptions,
  loadDeployKinds,
  sanitizeDeployConfig,
} from '../deployTargets'

// The kind, form values and certificate binding of a deploy target, with a
// dry run that checks the target without changing anything.
const target = defineModel<CertDeployTarget>({ required: true })

const { message } = useGlobalApp()
const testing = ref(false)
const revealStepUp = useRevealStepUp()
const settings = useSettingsStore()

onMounted(() => {
  loadDeployKinds(true)
  loadCertificateOptions()
  target.value.cert_id ??= 0
  if (!target.value.config)
    target.value.config = {}
})

const kind = computed(() => findDeployKind(target.value.kind))

// A target whose plugin is gone keeps its stored kind selectable, so it is
// not changed by accident.
const kindOptions = computed(() => {
  const options = deployKinds.value.map(item => ({
    label: translatePluginText(item.name),
    value: item.kind,
  }))
  if (target.value.kind && !options.some(option => option.value === target.value.kind))
    options.push({ label: target.value.kind, value: target.value.kind })
  return options
})

const certOptions = computed(() => [
  {
    label: $gettext('All certificates'),
    value: 0,
  },
  ...certificateOptions.value.map(item => ({ label: item.name, value: item.id })),
])

const config = computed<Record<string, string>>({
  get: () => target.value.config ?? {},
  set: value => {
    target.value.config = value
  },
})

// Keep only the values the selected kind declares.
watch(() => target.value.kind, value => {
  if (findDeployKind(value))
    target.value.config = sanitizeDeployConfig(value, target.value.config)
})

// Reveals exactly one stored secret of a saved target after the step-up. The
// value is returned to the transient viewer and never written to the form.
async function revealStoredSecret(fieldKey: string): Promise<string> {
  await revealStepUp.ensureStepUp()
  const values = await revealCertDeploySecret(target.value.id, [fieldKey])
  return values[fieldKey] ?? ''
}

// Reveal needs a saved target whose form still matches the plugin schema; a
// changed form cannot reveal values until every value is entered again. It is
// local-node only, because the backend refuses a request proxied to a child
// node: only the node that stores the target can reveal it.
const revealSecret = computed(() => target.value.id > 0
  && target.value.schema_current !== false
  && !settings.is_remote
  ? revealStoredSecret
  : undefined)

async function handleDryRun() {
  const missing = kind.value?.fields.find(field => field.required && isConfigurationFieldEmpty(field.type, config.value[field.key]))
  if (missing) {
    message.warning($gettext('Please fill in %{field}', {
      field: translatePluginText(missing.display_name),
    }))
    return
  }

  testing.value = true
  try {
    const res = await testDeployTarget({
      kind: target.value.kind,
      config: config.value,
      cert_id: target.value.cert_id ?? 0,
      target_id: target.value.id ?? 0,
    })
    message.success(res.message || $gettext('Dry run successful'))
  }
  catch {
    // The request layer shows the error.
  }
  finally {
    testing.value = false
  }
}
</script>

<template>
  <div>
    <AAlert
      v-if="!deployKinds.length"
      class="mb-4"
      type="info"
      show-icon
      :message="$gettext('No enabled plugin offers a deploy target. Install and enable a plugin with the cert.deploy capability first.')"
    />
    <AFormItem required :label="$gettext('Target Type')">
      <ASelect
        v-model:value="target.kind"
        :options="kindOptions"
        :placeholder="$gettext('Select a target type')"
      />
    </AFormItem>
    <AAlert
      v-if="target.kind && !kind"
      class="mb-4"
      type="warning"
      show-icon
      :message="$gettext('The plugin that provides this target type is not enabled. Pushes fail until it is enabled again.')"
    />

    <PluginConfigForm
      v-if="kind"
      v-model="config"
      :fields="kind.fields"
      :reveal-secret="revealSecret"
      :reveal-secret-target-id="target.id"
    />

    <AFormItem
      :label="$gettext('Certificate')"
      :extra="$gettext('The certificate pushed to this target after every issuance and renewal.')"
    >
      <ASelect
        v-model:value="target.cert_id"
        :options="certOptions"
        show-search
        option-filter-prop="label"
      />
    </AFormItem>

    <AFormItem v-if="kind">
      <AButton
        type="primary"
        ghost
        :loading="testing"
        @click="handleDryRun"
      >
        <template #icon>
          <ExperimentOutlined />
        </template>
        {{ $gettext('Dry Run') }}
      </AButton>
    </AFormItem>
  </div>
</template>
