<script setup lang="ts">
import { computed } from 'vue'
import { Hourglass, Key, Pause } from 'lucide-vue-next'
import { useLanguage } from '@/composables/useLanguage'
import { maskApiKey } from '@/utils/api-key-mask'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import type { Channel, ChannelMetrics, DisabledKeyInfo } from '@/services/admin-api'
import {
  channelKeySchedulability,
  disabledKeyReasonLabelKey,
  disabledKeyRecoverMessage,
  keyIssueMessage,
  pausedChannelApiKeyCount,
  uniqueDisabledApiKeys,
  type I18nMessage,
  type KeyIssue,
} from '@/utils/channelKeyStatus'

const props = defineProps<{
  channel: Channel
  metrics?: ChannelMetrics
}>()

const emit = defineEmits<{ edit: [] }>()
const { t } = useLanguage()

// 可调度数依赖 dashboard 下发的 keyStates（每 5 秒轮询），到期限制由后端停止下发后自然刷新。
const summary = computed(() => channelKeySchedulability({
  ...props.channel,
  channelCooldownUntil: props.metrics?.cooldownUntil,
  keyStates: props.metrics?.keyStates,
}))

const pausedCount = computed(() => pausedChannelApiKeyCount(props.channel))

const blacklisted = computed<DisabledKeyInfo[]>(() => uniqueDisabledApiKeys(props.channel.disabledApiKeys))

const mainLabel = computed(() => {
  const { schedulable, total } = summary.value
  return schedulable === total ? String(total) : `${schedulable}/${total}`
})

const mainClass = computed(() => {
  const { schedulable, total } = summary.value
  if (total > 0 && schedulable === 0) {
    return 'border-rose-500/40 bg-rose-500/10 text-rose-700 dark:text-rose-300 hover:border-rose-500/60 hover:text-rose-700 dark:hover:text-rose-300'
  }
  if (schedulable < total) {
    return 'border-amber-500/40 bg-amber-500/10 text-amber-700 dark:text-amber-300 hover:border-amber-500/60 hover:text-amber-700 dark:hover:text-amber-300'
  }
  return 'border-border bg-secondary/50 text-muted-foreground hover:border-primary/30 hover:text-primary'
})

const mainLabelAria = computed(() => {
  const { schedulable, total } = summary.value
  return schedulable === total ? undefined : t('orchestration.keyStatus.schedulable', { schedulable: String(schedulable), total: String(total) })
})

const mainLines = computed(() => {
  const { schedulable, total, notes } = summary.value
  if (schedulable === total && notes.length === 0) return []
  return [
    t('orchestration.keyStatus.schedulable', { schedulable: String(schedulable), total: String(total) }),
    ...notes.map(item => `${maskApiKey(item.key)}：${item.issues.map(issueText).join('；')}`),
  ]
})

const limitedTitle = computed(() => t('orchestration.keyStatus.limitedKeys', { count: String(summary.value.blocked.length) }))
const pausedTitle = computed(() => t('orchestration.pausedKeys', { count: String(pausedCount.value) }))
const blacklistedTitle = computed(() => t('orchestration.blacklistedKeys', { count: String(blacklisted.value.length) }))

function text([key, params]: I18nMessage) {
  return params ? t(key, params) : t(key)
}

function issueText(issue: KeyIssue) {
  return text(keyIssueMessage(issue, Date.now()))
}

function recoverText(item: DisabledKeyInfo) {
  return text(disabledKeyRecoverMessage(item, Date.now()))
}
</script>

<template>
  <div class="inline-flex shrink-0 items-center gap-1">
    <!-- 可调度数：全部可用时只显示数量 -->
    <Tooltip :delay-duration="300">
      <TooltipTrigger as-child>
        <button
          type="button"
          data-testid="main-keys-badge"
          class="inline-flex items-center gap-1 border px-1.5 py-0.5 text-[10px] font-semibold transition-colors"
          :class="mainClass"
          :aria-label="mainLabelAria"
          @click.stop="emit('edit')"
        >
          <Key class="h-3 w-3" />
          {{ mainLabel }} keys
        </button>
      </TooltipTrigger>
      <TooltipContent v-if="mainLines.length" side="top" class="max-w-[360px] text-xs">
        <div v-for="(line, index) in mainLines" :key="index" :class="index > 0 && 'text-muted-foreground'">{{ line }}</div>
      </TooltipContent>
    </Tooltip>

    <!-- 手动暂停的 Key -->
    <Tooltip v-if="pausedCount" :delay-duration="300">
      <TooltipTrigger as-child>
        <button
          type="button"
          data-testid="paused-keys-chip"
          class="inline-flex items-center gap-0.5 border border-amber-500/30 bg-amber-500/10 px-1.5 py-0.5 text-[10px] font-bold text-amber-700 dark:text-amber-300"
          :aria-label="pausedTitle"
          @click.stop="emit('edit')"
        >
          <Pause class="h-3 w-3" />
          {{ pausedCount }}
        </button>
      </TooltipTrigger>
      <TooltipContent side="top" class="text-xs">{{ pausedTitle }}</TooltipContent>
    </Tooltip>

    <!-- 暂不可调度：冷却、单 Key 熔断、远端状态异常 -->
    <Tooltip v-if="summary.blocked.length" :delay-duration="300">
      <TooltipTrigger as-child>
        <button
          type="button"
          data-testid="limited-keys-chip"
          class="inline-flex items-center gap-0.5 border border-amber-500/30 bg-amber-500/10 px-1.5 py-0.5 text-[10px] font-bold text-amber-700 dark:text-amber-300"
          :aria-label="limitedTitle"
          @click.stop="emit('edit')"
        >
          <Hourglass class="h-3 w-3" />
          {{ summary.blocked.length }}
        </button>
      </TooltipTrigger>
      <TooltipContent side="top" class="max-w-[360px] text-xs">
        <div class="font-semibold">{{ limitedTitle }}</div>
        <div v-for="item in summary.blocked" :key="item.key" class="text-muted-foreground">
          {{ maskApiKey(item.key) }}：{{ item.issues.map(issueText).join('；') }}
        </div>
      </TooltipContent>
    </Tooltip>

    <!-- 已拉黑的 Key：原因与恢复方式 -->
    <Tooltip v-if="blacklisted.length" :delay-duration="300">
      <TooltipTrigger as-child>
        <button
          type="button"
          data-testid="blacklisted-keys-chip"
          class="inline-flex items-center border border-rose-500/30 bg-rose-500/10 px-1.5 py-0.5 text-[10px] font-bold text-rose-700 dark:text-rose-300"
          :aria-label="blacklistedTitle"
          @click.stop="emit('edit')"
        >
          {{ blacklisted.length }}
        </button>
      </TooltipTrigger>
      <TooltipContent side="top" class="max-w-[360px] text-xs">
        <div class="font-semibold">{{ blacklistedTitle }}</div>
        <div v-for="item in blacklisted" :key="item.key" class="text-muted-foreground">
          {{ maskApiKey(item.key) }}：{{ t(disabledKeyReasonLabelKey(item.reason)) }} · {{ recoverText(item) }}
        </div>
      </TooltipContent>
    </Tooltip>
  </div>
</template>
