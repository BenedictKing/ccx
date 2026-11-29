<template>
  <!-- 渠道即分组：禁用模型写入 supportedModels 的 ! 排除规则，随渠道保存；遗留的分组限制记录仍可恢复。 -->
  <div class="group-model-policy">
    <v-combobox
      :model-value="disabledModels"
      :label="t('channelCard.groupModelPolicy')"
      :placeholder="t('channelCard.groupModelPlaceholder')"
      :hint="t('channelCard.groupModelHint')"
      :error-messages="error ? [error] : []"
      prepend-inner-icon="mdi-cancel"
      persistent-hint
      clearable
      multiple
      chips
      closable-chips
      variant="outlined"
      density="comfortable"
      @update:model-value="update"
    />

    <div v-if="legacyRecords.length" class="mt-3">
      <div class="d-flex align-center ga-2 mb-2">
        <span class="text-body-2 font-weight-medium text-warning">{{ t('channelCard.disabledGroupModels') }}</span>
        <v-chip size="x-small" color="warning" variant="tonal">{{ legacyRecords.length }}</v-chip>
      </div>
      <v-list density="compact" class="rounded-lg">
        <v-list-item v-for="record in legacyRecords" :key="groupModelPolicyKey(record)" class="px-3">
          <v-list-item-title class="d-flex align-center ga-2 text-caption">
            <v-chip size="x-small" color="secondary" variant="tonal">
              {{ record.quotaGroup || t('channelCard.independentKey') }}
            </v-chip>
            <code v-if="!record.quotaGroup && record.key">{{ maskApiKey(record.key) }}</code>
            <v-chip size="x-small" color="primary" variant="tonal">{{ record.model }}</v-chip>
          </v-list-item-title>
          <v-list-item-subtitle class="text-caption">
            {{ new Date(record.disabledAt).toLocaleString() }}
          </v-list-item-subtitle>
          <template #append>
            <v-btn
              size="x-small"
              color="success"
              variant="tonal"
              :loading="changingGroupModel === groupModelPolicyKey(record)"
              :disabled="!!changingGroupModel"
              @click="$emit('restore-group-model', record)"
            >
              <v-icon start size="small">mdi-restore</v-icon>
              {{ t('channelCard.restoreKey') }}
            </v-btn>
          </template>
        </v-list-item>
      </v-list>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from '../../i18n'
import type { DisabledGroupModelInfo } from '../../services/api-types'
import { excludedSupportedModels, withExcludedSupportedModels } from '../../utils/add-channel-modal-state'
import { maskApiKey } from '../../utils/apiKeyMask'
import { groupModelPolicyKey } from '../../utils/channelApiKeys'
import { normalizeSelectableString } from '../../utils/channelPayload'

const props = withDefaults(defineProps<{
  supportedModels: string[]
  error?: string
  legacyRecords?: DisabledGroupModelInfo[]
  changingGroupModel?: string
}>(), {
  legacyRecords: () => [],
})

const emit = defineEmits<{
  'update:supportedModels': [string[]]
  'restore-group-model': [DisabledGroupModelInfo]
}>()

const { t } = useI18n()

const disabledModels = computed(() => excludedSupportedModels(props.supportedModels))

const update = (values: Array<string | { title: string; value: string }> | null) => {
  emit('update:supportedModels', withExcludedSupportedModels(props.supportedModels, (values || []).map(normalizeSelectableString)))
}
</script>
