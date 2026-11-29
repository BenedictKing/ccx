<template>
  <!-- 渠道级分组倍率：一个渠道对应一个分组和倍率，不同分组拆分为独立渠道。 -->
  <div class="group-multiplier-field">
    <div class="d-flex align-start ga-3 flex-wrap">
      <v-text-field
        :model-value="groupMultiplier"
        :label="t('channelEditor.auth.groupMultiplier')"
        hide-details="auto"
        :clearable="!managedMultiplier"
        :readonly="managedMultiplier"
        type="number"
        min="0"
        step="any"
        suffix="x"
        variant="outlined"
        density="comfortable"
        class="multiplier-input"
        :rules="[validMultiplier]"
        @update:model-value="updateMultiplier"
      />
      <v-chip v-if="siteGroup" color="secondary" variant="tonal" class="mt-3">
        {{ t('channelEditor.group.siteGroup') }}: {{ siteGroup }}
      </v-chip>
      <v-btn v-if="canCopyGroup" color="primary" variant="tonal" class="mt-2" @click="$emit('copy-group')">
        <v-icon start size="small">mdi-source-branch</v-icon>
        {{ t('channelEditor.group.copyToGroup') }}
      </v-btn>
    </div>
    <div class="text-caption text-medium-emphasis mt-1">
      {{ managedMultiplier ? t('channelEditor.group.managedHint') : t('channelEditor.auth.groupMultiplierHint') }}
      {{ t('channelEditor.group.splitHint') }}
    </div>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from '../../i18n'

defineProps<{
  groupMultiplier?: number | null
  managedMultiplier?: boolean
  siteGroup?: string
  canCopyGroup?: boolean
}>()

const emit = defineEmits<{
  'update:groupMultiplier': [number | null]
  'copy-group': []
}>()

const { t } = useI18n()

const validMultiplier = (value: unknown) => value == null || value === '' || (Number.isFinite(Number(value)) && Number(value) >= 0) || t('channelEditor.auth.multiplierInvalid')
const updateMultiplier = (value: unknown) => {
  emit('update:groupMultiplier', value == null || value === '' ? null : Number(value))
}
</script>

<style scoped>
.multiplier-input {
  max-width: 280px;
  min-width: 200px;
}
</style>
