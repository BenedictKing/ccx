<template>
  <!-- 提示只在悬停/聚焦时挂载，避免大量渠道常驻 overlay 实例。 -->
  <div class="channel-keys d-flex align-center ga-1" @click.stop>
    <span v-bind="hoverProps('main')">
      <v-chip
        size="x-small"
        variant="outlined"
        :color="mainColor"
        class="keys-chip"
        @click="emit('edit')"
      >
        <v-icon start size="x-small">mdi-key</v-icon>
        {{ mainLabel }}
      </v-chip>
      <v-tooltip v-if="hovered === 'main' && mainLines.length" :model-value="true" activator="parent" location="top" content-class="ccx-tooltip">
        <div v-for="(line, index) in mainLines" :key="index" :class="index === 0 ? 'font-weight-bold' : 'text-caption'">{{ line }}</div>
      </v-tooltip>
    </span>

    <span v-if="pausedCount" v-bind="hoverProps('paused')">
      <v-chip size="x-small" color="warning" variant="tonal" @click="emit('edit')">
        <v-icon start size="x-small">mdi-pause</v-icon>
        {{ pausedCount }}
      </v-chip>
      <v-tooltip v-if="hovered === 'paused'" :model-value="true" activator="parent" location="top" color="warning" content-class="ccx-tooltip">
        {{ t('orchestration.pausedKeys', { count: pausedCount }) }}
      </v-tooltip>
    </span>

    <span v-if="summary.blocked.length" v-bind="hoverProps('limited')">
      <v-chip size="x-small" color="warning" variant="tonal" data-testid="limited-keys-chip" @click="emit('edit')">
        <v-icon start size="x-small">mdi-timer-sand</v-icon>
        {{ summary.blocked.length }}
      </v-chip>
      <v-tooltip v-if="hovered === 'limited'" :model-value="true" activator="parent" location="top" content-class="ccx-tooltip">
        <div class="font-weight-bold">{{ t('orchestration.keyStatus.limitedKeys', { count: summary.blocked.length }) }}</div>
        <div v-for="item in summary.blocked" :key="item.key" class="text-caption">
          {{ maskApiKey(item.key) }}：{{ item.issues.map(issueText).join('；') }}
        </div>
      </v-tooltip>
    </span>

    <span v-if="blacklisted.length" v-bind="hoverProps('blacklisted')">
      <v-chip size="x-small" color="error" variant="tonal" data-testid="blacklisted-keys-chip" @click="emit('edit')">
        {{ blacklisted.length }}
      </v-chip>
      <v-tooltip v-if="hovered === 'blacklisted'" :model-value="true" activator="parent" location="top" content-class="ccx-tooltip">
        <div class="font-weight-bold">{{ t('orchestration.blacklistedKeys', { count: blacklisted.length }) }}</div>
        <div v-for="item in blacklisted" :key="item.key" class="text-caption">
          {{ maskApiKey(item.key) }}：{{ t(disabledKeyReasonLabelKey(item.reason)) }} · {{ recoverText(item) }}
        </div>
      </v-tooltip>
    </span>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import type { Channel, ChannelMetrics, DisabledKeyInfo } from '../../services/api'
import { useI18n } from '../../i18n'
import { maskApiKey } from '../../utils/apiKeyMask'
import {
  channelKeySchedulability,
  disabledKeyReasonLabelKey,
  disabledKeyRecoverMessage,
  keyIssueMessage,
  pausedChannelApiKeyCount,
  uniqueDisabledApiKeys,
  type KeyIssue,
} from '../../utils/channelApiKeys'

const props = defineProps<{
  channel: Channel
  metrics?: ChannelMetrics
  /** 由父组件的全局 tick 驱动，冷却到期后自动刷新显示 */
  now: number
  /** 停用渠道池中沿用灰色主徽标 */
  muted?: boolean
}>()

const emit = defineEmits<{ edit: [] }>()
const { t } = useI18n()

const hovered = ref('')
const hoverProps = (name: string) => ({
  class: 'd-inline-flex',
  onMouseenter: () => { hovered.value = name },
  onMouseleave: () => { if (hovered.value === name) hovered.value = '' },
  onFocusin: () => { hovered.value = name },
  onFocusout: () => { if (hovered.value === name) hovered.value = '' },
})

const summary = computed(() => channelKeySchedulability({
  ...props.channel,
  channelCooldownUntil: props.metrics?.cooldownUntil,
  keyStates: props.metrics?.keyStates,
}, props.now))

const pausedCount = computed(() => pausedChannelApiKeyCount(props.channel))

const blacklisted = computed<DisabledKeyInfo[]>(() => uniqueDisabledApiKeys(props.channel.disabledApiKeys))

const mainLabel = computed(() => {
  const { schedulable, total } = summary.value
  return schedulable === total ? String(total) : `${schedulable}/${total}`
})

const mainColor = computed(() => {
  const { schedulable, total } = summary.value
  if (total > 0 && schedulable === 0) return 'error'
  if (schedulable < total) return 'warning'
  return props.muted ? 'grey' : undefined
})

const mainLines = computed(() => {
  const { schedulable, total, notes } = summary.value
  if (schedulable === total && notes.length === 0) return []
  return [
    t('orchestration.keyStatus.schedulable', { schedulable, total }),
    ...notes.map(item => `${maskApiKey(item.key)}：${item.issues.map(issueText).join('；')}`),
  ]
})

function issueText(issue: KeyIssue): string {
  return t(...keyIssueMessage(issue, props.now))
}

function recoverText(item: DisabledKeyInfo): string {
  return t(...disabledKeyRecoverMessage(item, props.now))
}
</script>
