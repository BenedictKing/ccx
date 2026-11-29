<template>
  <!-- 旧版分组模型限制：界面不再新建，禁用模型改用"支持的模型"的 ! 排除规则；遗留记录仅展示并可恢复。 -->
  <div v-if="records.length" class="mt-4">
    <div class="d-flex align-center ga-2 mb-2">
      <v-icon size="small" color="warning">mdi-alert-circle-outline</v-icon>
      <span class="text-body-2 font-weight-medium text-warning">{{ t('channelCard.disabledGroupModels') }}</span>
      <v-chip size="x-small" color="warning" variant="tonal">{{ records.length }}</v-chip>
    </div>
    <v-list density="compact" class="rounded-lg">
      <v-list-item v-for="record in records" :key="groupModelPolicyKey(record)" class="px-3">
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
            @click="$emit('restore', record)"
          >
            <v-icon start size="small">mdi-restore</v-icon>
            {{ t('channelCard.restoreKey') }}
          </v-btn>
        </template>
      </v-list-item>
    </v-list>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from '../../i18n'
import type { DisabledGroupModelInfo } from '../../services/api-types'
import { maskApiKey } from '../../utils/apiKeyMask'
import { groupModelPolicyKey } from '../../utils/channelApiKeys'

defineProps<{
  records: DisabledGroupModelInfo[]
  changingGroupModel?: string
}>()

defineEmits<{
  restore: [DisabledGroupModelInfo]
}>()

const { t } = useI18n()
</script>
