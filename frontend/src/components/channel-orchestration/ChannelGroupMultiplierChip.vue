<template>
  <v-tooltip v-if="label" :text="tooltip" location="top" :open-delay="150" content-class="ccx-tooltip">
    <template #activator="{ props: tooltipProps }">
      <v-chip
        v-bind="tooltipProps"
        size="x-small"
        :color="channel.groupMultiplier === 0 ? 'success' : 'secondary'"
        variant="tonal"
        class="ml-2 group-multiplier-chip"
      >
        {{ label }}
      </v-chip>
    </template>
  </v-tooltip>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from '../../i18n'
import type { Channel } from '../../services/api-types'
import { formatGroupMultiplier } from '../../utils/groupMultiplier'

const props = defineProps<{ channel: Pick<Channel, 'groupMultiplier' | 'siteGroup'> }>()
const { t } = useI18n()

const label = computed(() => formatGroupMultiplier(props.channel.groupMultiplier))
const tooltip = computed(() =>
  props.channel.siteGroup
    ? t('orchestration.groupMultiplierWithGroup', { ratio: label.value ?? '', group: props.channel.siteGroup })
    : t('orchestration.groupMultiplier', { ratio: label.value ?? '' })
)
</script>

<style scoped>
.group-multiplier-chip {
  font-variant-numeric: tabular-nums;
  flex-shrink: 0;
  /* 复古主题全局把 .v-chip 转为大写，倍率后缀必须保持小写 x（0.1x）。 */
  text-transform: none;
}
</style>
