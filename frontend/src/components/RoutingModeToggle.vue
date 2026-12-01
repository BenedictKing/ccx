<template>
  <v-btn-toggle
    :model-value="modelValue"
    mandatory
    divided
    density="compact"
    variant="outlined"
    color="primary"
    class="routing-mode-toggle"
    @update:model-value="emit('update:modelValue', $event)"
  >
    <v-btn value="regular" class="routing-mode-toggle__btn">
      <v-icon size="small" class="routing-mode-toggle__icon">mdi-swap-vertical-bold</v-icon>
      {{ t('subagentRouting.regularTab') }}
    </v-btn>
    <v-btn value="subagent" class="routing-mode-toggle__btn">
      <v-icon size="small" class="routing-mode-toggle__icon">mdi-account-multiple-outline</v-icon>
      {{ t('subagentRouting.subagentTab') }}
    </v-btn>
  </v-btn-toggle>
</template>

<script setup lang="ts">
import { useI18n } from '../i18n'

export type RoutingMode = 'regular' | 'subagent'

defineProps<{ modelValue: RoutingMode }>()
const emit = defineEmits<{ 'update:modelValue': [value: RoutingMode] }>()
const { t } = useI18n()
</script>

<style scoped>
.routing-mode-toggle {
  flex: 0 0 auto;
  height: 40px;
}

.routing-mode-toggle__btn.v-btn {
  letter-spacing: 0;
  text-transform: none;
}

.routing-mode-toggle__icon {
  margin-right: 6px;
}

/* 窄屏只保留文字，给搜索框和模型选择让出宽度 */
@media (max-width: 600px) {
  .routing-mode-toggle__btn.v-btn {
    padding-inline: 10px;
  }

  .routing-mode-toggle__icon {
    display: none;
  }
}
</style>
