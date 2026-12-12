<template>
  <v-chip
    v-if="
      channel.latency !== undefined && channel.latencyTestTime && now - channel.latencyTestTime < LATENCY_VALID_DURATION
    "
    size="x-small"
    :color="color"
    variant="tonal"
    :title="t('orchestration.probeLatency')"
  >
    {{ channel.latency === null ? t('orchestration.probeFailed') : `${channel.latency}ms` }}
  </v-chip>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { LATENCY_VALID_DURATION } from '../../../../shared/channel-merge'
import { useI18n } from '@/i18n'
import type { Channel } from '@/services/api'

const props = defineProps<{ channel: Pick<Channel, 'latency' | 'latencyTestTime'>; now: number }>()
const { t } = useI18n()
const color = computed(() => {
  const latency = props.channel.latency
  if (latency == null) return 'error'
  if (latency < 500) return 'success'
  if (latency < 1000) return 'warning'
  return 'error'
})
</script>
