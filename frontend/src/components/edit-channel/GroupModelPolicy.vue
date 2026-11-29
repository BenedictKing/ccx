<template>
  <!-- 只按额度组设置限制；遗留的单 Key 限制记录仍可恢复。 -->
  <div v-if="targetOptions.length || disabledGroupModels.length" class="group-model-policy">
    <div class="d-flex align-center ga-2 mb-2">
      <v-icon size="small" color="secondary">mdi-shield-key-outline</v-icon>
      <span class="text-body-2 font-weight-medium">{{ t('channelCard.groupModelPolicy') }}</span>
    </div>
    <div v-if="targetOptions.length" class="d-flex align-start ga-2 flex-wrap">
      <v-select
        v-model="selectedKey"
        :items="targetOptions"
        :label="t('channelCard.groupModelTarget')"
        variant="outlined"
        density="compact"
        hide-details
        class="policy-target"
      />
      <v-text-field
        v-model="modelDraft"
        :label="t('channelCard.groupModelPlaceholder')"
        variant="outlined"
        density="compact"
        hide-details
        class="flex-grow-1"
        @keydown.enter.prevent="disable"
      />
      <v-btn
        color="warning"
        variant="tonal"
        height="40"
        :disabled="!selectedKey || !modelDraft.trim() || !!changingGroupModel"
        :loading="changingGroupModel === (selectedKey + '|' + modelDraft.trim())"
        @click="disable"
      >
        {{ t('channelCard.disableModel') }}
      </v-btn>
    </div>

    <div v-if="disabledGroupModels.length" :class="{ 'mt-3': targetOptions.length }">
      <div class="d-flex align-center ga-2 mb-2">
        <span class="text-body-2 font-weight-medium text-warning">{{ t('channelCard.disabledGroupModels') }}</span>
        <v-chip size="x-small" color="warning" variant="tonal">{{ disabledGroupModels.length }}</v-chip>
      </div>
      <v-list density="compact" class="rounded-lg">
        <v-list-item v-for="record in disabledGroupModels" :key="groupModelPolicyKey(record)" class="px-3">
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
import { computed, ref, watch } from 'vue'
import { useI18n } from '../../i18n'
import type { APIKeyConfig, DisabledGroupModelInfo } from '../../services/api-types'
import { maskApiKey } from '../../utils/apiKeyMask'
import { groupModelPolicyKey, groupModelTargets } from '../../utils/channelApiKeys'

const props = defineProps<{
  apiKeys: string[]
  apiKeyConfigs?: APIKeyConfig[]
  disabledGroupModels: DisabledGroupModelInfo[]
  changingGroupModel?: string
}>()

const emit = defineEmits<{
  'disable-group-model': [string, string]
  'restore-group-model': [DisabledGroupModelInfo]
}>()

const { t } = useI18n()
const selectedKey = ref('')
const modelDraft = ref('')

const targetOptions = computed(() => groupModelTargets(props.apiKeys, props.apiKeyConfigs).map(target => ({
  title: t('channelCard.groupModelTargetGroup', { group: target.quotaGroup, count: String(target.keyCount) }),
  value: target.key,
})))

watch(targetOptions, options => {
  if (!options.some(option => option.value === selectedKey.value)) selectedKey.value = options[0]?.value || ''
}, { immediate: true })

// 禁用成功（列表出现该模型）后清空草稿；失败时保留输入便于重试。
watch(() => props.disabledGroupModels, records => {
  const model = modelDraft.value.trim().toLowerCase()
  if (model && records.some(record => record.model.trim().toLowerCase() === model)) modelDraft.value = ''
})

const disable = () => {
  const model = modelDraft.value.trim()
  if (selectedKey.value && model && !props.changingGroupModel) emit('disable-group-model', selectedKey.value, model)
}
</script>

<style scoped>
.policy-target {
  min-width: 220px;
  max-width: 320px;
}
</style>
