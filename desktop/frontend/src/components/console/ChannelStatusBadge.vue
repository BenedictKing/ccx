<script setup lang="ts">
import { computed } from 'vue'
import { Badge } from '@/components/ui/badge'
import { useLanguage } from '@/composables/useLanguage'
import type { ChannelStatus } from '@/services/admin-api'

interface Props {
  status?: ChannelStatus | 'healthy' | 'error' | 'unknown' | ''
  circuitState?: string
}

const props = defineProps<Props>()
const { t } = useLanguage()

// 与 ChannelCard、Web 徽标同口径：open=熔断，half_open=探测中；closed 或无指标按渠道人工状态显示。
const display = computed(() => {
  const s = props.status || 'active'
  if (s === 'disabled') return { variant: 'destructive' as const, label: t('status.disabled'), dot: 'bg-rose-500' }
  if (props.circuitState === 'open')
    return { variant: 'destructive' as const, label: t('status.tripped'), dot: 'bg-rose-500 animate-pulse' }
  if (props.circuitState === 'half_open')
    return { variant: 'outline' as const, label: t('status.probing'), dot: 'bg-sky-500 animate-pulse' }
  if (s === 'suspended') return { variant: 'secondary' as const, label: t('status.paused'), dot: 'bg-amber-500' }
  if (s === 'error')
    return { variant: 'destructive' as const, label: s.charAt(0).toUpperCase() + s.slice(1), dot: 'bg-rose-500' }
  return { variant: 'default' as const, label: t('status.normal'), dot: 'bg-emerald-500' }
})
</script>

<template>
  <Badge :variant="display.variant" class="gap-1.5 text-[10px]">
    <span class="w-1.5 h-1.5 rounded-full" :class="display.dot" />
    {{ display.label }}
  </Badge>
</template>
