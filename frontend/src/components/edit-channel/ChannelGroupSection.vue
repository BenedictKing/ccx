<template>
  <div class="channel-group-section">
    <v-card variant="outlined" rounded="lg">
      <v-card-title class="d-flex align-center ga-2 pa-4 pb-2">
        <v-icon color="primary">mdi-tag</v-icon>
        <span class="section-title">{{ t('channelEditor.group.title') }}</span>
        <v-chip v-if="siteGroup" size="small" color="secondary" variant="tonal">
          {{ t('channelEditor.group.siteGroup') }}: {{ siteGroup }}
        </v-chip>
      </v-card-title>

      <v-card-text class="pt-2">
        <v-text-field
          :model-value="groupMultiplier"
          :label="t('channelEditor.auth.groupMultiplier')"
          :hint="managedMultiplier ? t('channelEditor.group.managedHint') : t('channelEditor.auth.groupMultiplierHint')"
          persistent-hint
          :clearable="!managedMultiplier"
          :readonly="managedMultiplier"
          type="number"
          min="0"
          step="any"
          prefix="×"
          variant="outlined"
          density="compact"
          class="group-multiplier-field mb-3"
          :rules="[validMultiplier]"
          @update:model-value="updateMultiplier"
        />

        <v-alert variant="tonal" color="info" density="compact" class="text-body-2 mb-4">
          <div class="d-flex align-center justify-space-between ga-3 flex-wrap">
            <span>{{ t('channelEditor.group.splitHint') }}</span>
            <v-btn
              v-if="canCopyGroup"
              size="small"
              color="primary"
              variant="tonal"
              @click="$emit('copy-group')"
            >
              <v-icon start size="small">mdi-source-branch</v-icon>
              {{ t('channelEditor.group.copyToGroup') }}
            </v-btn>
          </div>
        </v-alert>

        <GroupModelPolicy
          v-if="showGroupModelPolicy"
          :api-keys="apiKeys"
          :api-key-configs="apiKeyConfigs"
          :disabled-group-models="disabledGroupModels"
          :changing-group-model="changingGroupModel"
          @disable-group-model="(key, model) => $emit('disable-group-model', key, model)"
          @restore-group-model="$emit('restore-group-model', $event)"
        />
      </v-card-text>
    </v-card>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from '../../i18n'
import type { APIKeyConfig, DisabledGroupModelInfo } from '../../services/api-types'
import GroupModelPolicy from './GroupModelPolicy.vue'

const props = withDefaults(defineProps<{
  groupMultiplier?: number | null
  managedMultiplier?: boolean
  siteGroup?: string
  canCopyGroup?: boolean
  canEditGroupModels?: boolean
  apiKeys?: string[]
  apiKeyConfigs?: APIKeyConfig[]
  disabledGroupModels?: DisabledGroupModelInfo[]
  changingGroupModel?: string
}>(), {
  apiKeys: () => [],
  disabledGroupModels: () => [],
})

const emit = defineEmits<{
  'update:groupMultiplier': [number | null]
  'copy-group': []
  'disable-group-model': [string, string]
  'restore-group-model': [DisabledGroupModelInfo]
}>()

// 已有限制记录始终可恢复；新增限制需要已保存渠道和至少一个 Key。
const showGroupModelPolicy = computed(() => !!props.canEditGroupModels && (props.apiKeys.length > 0 || props.disabledGroupModels.length > 0))

const { t } = useI18n()

const validMultiplier = (value: unknown) => value == null || value === '' || (Number.isFinite(Number(value)) && Number(value) >= 0) || t('channelEditor.auth.multiplierInvalid')
const updateMultiplier = (value: unknown) => {
  emit('update:groupMultiplier', value == null || value === '' ? null : Number(value))
}
</script>

<style scoped>
.section-title {
  font-size: 1.125rem;
  font-weight: 600;
}

.group-multiplier-field {
  max-width: 280px;
}
</style>
