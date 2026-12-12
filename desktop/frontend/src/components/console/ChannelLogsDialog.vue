<script setup lang="ts">
import { ref, watch, computed, onBeforeUnmount } from 'vue'
import { useDocumentVisibility, useIntervalFn } from '@vueuse/core'
import { Button } from '@/components/ui/button'
import { ScrollArea } from '@/components/ui/scroll-area'
import { Skeleton } from '@/components/ui/skeleton'
import { Badge } from '@/components/ui/badge'
import { Check, ChevronDown, Copy, Loader2, X, List } from 'lucide-vue-next'
import { useAdminApi } from '@/composables/useAdminApi'
import { useLanguage } from '@/composables/useLanguage'
import type { ChannelLogEntry, ChannelLogsResponse } from '@/services/admin-api'

interface Props {
  open: boolean
  channelType: string
  channelId: number
  channelName: string
}

const props = defineProps<Props>()
const emit = defineEmits<{ (e: 'close'): void }>()

const { t } = useLanguage()
const api = useAdminApi()
const visibility = useDocumentVisibility()

const logs = ref<ChannelLogEntry[]>([])
const loading = ref(false)
const refreshing = ref(false)
const error = ref('')
const expandedKey = ref<string | null>(null)
const autoRefresh = ref(true)
const copiedLogKey = ref<string | null>(null)
let fetchPromise: Promise<void> | null = null
let copyLogResetTimer: ReturnType<typeof setTimeout> | null = null

const shouldPoll = computed(() => props.open && autoRefresh.value && visibility.value === 'visible')

async function fetchLogs(options: { silent?: boolean } = {}) {
  if (!props.open || props.channelId < 0 || fetchPromise) return fetchPromise

  const silent = options.silent || logs.value.length > 0
  if (silent) refreshing.value = true
  else loading.value = true
  error.value = ''

  fetchPromise = api
    .get<ChannelLogsResponse>(`/api/${props.channelType}/channels/${props.channelId}/logs`)
    .then(data => {
      logs.value = data.logs || []
    })
    .catch(e => {
      error.value = e instanceof Error ? e.message : String(e)
    })
    .finally(() => {
      loading.value = false
      refreshing.value = false
      fetchPromise = null
    })

  return fetchPromise
}

// 展开状态绑定日志的稳定标识：轮询时新日志插入顶部，下标会整体后移
function toggleExpand(log: ChannelLogEntry, index: number) {
  const key = getLogCopyKey(log, index)
  expandedKey.value = expandedKey.value === key ? null : key
}

function getLogCopyKey(log: ChannelLogEntry, index: number) {
  return log.requestId || `${log.timestamp}-${index}`
}

async function writeClipboardText(text: string) {
  if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(text)
      return
    } catch {
      // 继续使用传统复制路径
    }
  }

  if (typeof document === 'undefined') {
    throw new Error('Clipboard API is unavailable')
  }

  const textarea = document.createElement('textarea')
  textarea.value = text
  textarea.setAttribute('readonly', '')
  textarea.style.position = 'fixed'
  textarea.style.top = '-9999px'
  textarea.style.left = '-9999px'
  document.body.appendChild(textarea)
  textarea.select()

  try {
    if (!document.execCommand('copy')) {
      throw new Error('Copy command failed')
    }
  } finally {
    document.body.removeChild(textarea)
  }
}

async function copyLogEntry(log: ChannelLogEntry, index: number) {
  try {
    await writeClipboardText(JSON.stringify(log, null, 2))
    copiedLogKey.value = getLogCopyKey(log, index)
    if (copyLogResetTimer) clearTimeout(copyLogResetTimer)
    copyLogResetTimer = setTimeout(() => {
      copiedLogKey.value = null
      copyLogResetTimer = null
    }, 1600)
  } catch (e) {
    console.error('Failed to copy channel log:', e)
  }
}

function statusColorClass(code: number) {
  if (code >= 200 && code < 300) return 'border-emerald-500 bg-emerald-500 text-white'
  if (code >= 400 && code < 500) return 'border-amber-500 bg-amber-500 text-white'
  return 'border-rose-500 bg-rose-500 text-white'
}

function requestStatusText(status: string) {
  switch (status) {
    case 'pending':
      return t('channelLogs.status.pending')
    case 'connecting':
      return t('channelLogs.status.connecting')
    case 'first_byte':
      return t('channelLogs.status.firstByte')
    case 'streaming':
      return t('channelLogs.status.streaming')
    case 'completed':
      return t('channelLogs.status.completed')
    case 'failed':
      return t('channelLogs.status.failed')
    case 'cancelled':
    case 'canceled':
      return t('channelLogs.status.cancelled')
    default:
      return status || '—'
  }
}

function isInProgress(status: string) {
  return ['pending', 'connecting', 'first_byte', 'streaming'].includes(status)
}

function interfaceTypeClass(type: string) {
  switch (type.toLowerCase()) {
    case 'messages':
      return 'border-orange-500/30 bg-orange-500/10 text-orange-700 dark:text-orange-300'
    case 'chat':
      return 'border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300'
    case 'responses':
      return 'border-teal-500/30 bg-teal-500/10 text-teal-700 dark:text-teal-300'
    case 'gemini':
      return 'border-purple-500/30 bg-purple-500/10 text-purple-700 dark:text-purple-300'
    case 'images':
      return 'border-pink-500/30 bg-pink-500/10 text-pink-700 dark:text-pink-300'
    case 'vectors':
      return 'border-sky-500/30 bg-sky-500/10 text-sky-700 dark:text-sky-300'
    default:
      return 'border-border bg-muted/30 text-muted-foreground'
  }
}

function calculateDurations(log: ChannelLogEntry) {
  if (!log.startTime) return null

  const start = new Date(log.startTime).getTime()
  if (!Number.isFinite(start)) return null
  const connected = log.connectedAt ? new Date(log.connectedAt).getTime() : null
  const firstByte = log.firstByteAt ? new Date(log.firstByteAt).getTime() : null
  const completed = log.completedAt ? new Date(log.completedAt).getTime() : null

  return {
    connectMs: connected && Number.isFinite(connected) ? connected - start : null,
    firstByteMs: firstByte && Number.isFinite(firstByte) ? firstByte - start : null,
    totalMs: completed && Number.isFinite(completed) ? completed - start : null
  }
}

function formatDurationSeconds(durationMs: number) {
  const seconds = durationMs / 1000
  return `${Number.parseFloat(seconds.toPrecision(3))}s`
}

function formatTokenCount(value: number) {
  return value.toLocaleString()
}

function formatTokensPerSecond(value: number) {
  return value >= 100 ? value.toFixed(0) : value.toFixed(1)
}

function hasUsage(log: ChannelLogEntry) {
  return (
    (log.inputTokens || 0) > 0 ||
    (log.outputTokens || 0) > 0 ||
    (log.cacheReadTokens || 0) > 0 ||
    (log.cacheCreationTokens || 0) > 0
  )
}

function hasCache(log: ChannelLogEntry) {
  return (log.cacheReadTokens || 0) > 0 || (log.cacheCreationTokens || 0) > 0
}

// 上游给出缓存 TTL 分档时返回“5 分钟 X · 1 小时 Y”，否则返回空串
function cacheWriteTtlSplit(log: ChannelLogEntry) {
  const fiveMinute = log.cacheCreation5mTokens || 0
  const oneHour = log.cacheCreation1hTokens || 0
  if (fiveMinute <= 0 && oneHour <= 0) return ''
  return t('channelLogs.cacheWriteTtlSplit', {
    fiveMinute: formatTokenCount(fiveMinute),
    oneHour: formatTokenCount(oneHour)
  })
}

function cacheWriteTitle(log: ChannelLogEntry) {
  const detail = t('channelLogs.cacheWriteDetail', { tokens: formatTokenCount(log.cacheCreationTokens || 0) })
  const split = cacheWriteTtlSplit(log)
  return split ? `${detail}（${split}）` : detail
}

// 无 usage 的请求才回退显示请求侧估算的上下文
function fallbackContextTokens(log: ChannelLogEntry) {
  if (log.contextTokens || log.inputTokens || log.cacheCreationTokens || log.cacheReadTokens) return 0
  return Math.max(0, log.estimatedContextTokens || 0)
}

function hasTokenDetails(log: ChannelLogEntry) {
  return (log.inputTokens || 0) > 0 || (log.outputTokens || 0) > 0 || Boolean(log.contextTokens)
}

// 小额费用保留更多位数，避免单次请求显示为 $0.00；去掉末尾多余的 0
function formatCost(usd: number) {
  if (usd >= 1) return usd.toFixed(2)
  if (usd >= 0.01) return usd.toFixed(4)
  if (usd < 0.000001) return '<0.000001'
  return usd.toFixed(6).replace(/0+$/, '')
}

// 费用提示附带人民币折算，方便核对按渠道充值汇率换算后的实际支出
function costTitle(log: ChannelLogEntry) {
  const detail = t('channelLogs.costDetail')
  return (log.costCNY || 0) > 0 ? `${detail}\n${t('channelLogs.costCNY')}: ¥${formatCost(log.costCNY!)}` : detail
}

// 进行中请求按当前时间计算已耗时，结束后使用完成时间
function displayTotalMs(log: ChannelLogEntry) {
  const total = calculateDurations(log)?.totalMs
  if (total != null) return total
  if (isInProgress(log.status) && log.startTime) {
    return Math.max(0, Date.now() - new Date(log.startTime).getTime())
  }
  return log.durationMs
}

// 按首字延迟着色：首字是用户感知等待的主要来源，总耗时随输出长度变化不宜直接评判
function latencyClass(log: ChannelLogEntry) {
  const firstByteMs = calculateDurations(log)?.firstByteMs
  if (log.status === 'failed') return 'text-rose-600 dark:text-rose-400'
  if (isInProgress(log.status) || firstByteMs == null) return 'text-muted-foreground'
  if (firstByteMs <= 5000) return 'text-emerald-600 dark:text-emerald-400'
  if (firstByteMs <= 15000) return 'text-amber-600 dark:text-amber-400'
  return 'text-rose-600 dark:text-rose-400'
}

function requestStatusDotClass(status: string) {
  switch (status) {
    case 'completed':
      return 'bg-emerald-500'
    case 'failed':
      return 'bg-rose-500'
    case 'cancelled':
    case 'canceled':
    case 'connecting':
      return 'bg-amber-500'
    case 'streaming':
      return 'bg-cyan-500'
    case 'first_byte':
      return 'bg-primary'
    default:
      return 'bg-muted-foreground'
  }
}

function formatReasoningEffort(effort: string) {
  const value = effort.trim()
  if (value.length <= 24) return value
  // 按码点截断，避免切断 emoji 等代理对字符
  const chars = Array.from(value)
  return chars.length > 24 ? `${chars.slice(0, 21).join('')}...` : value
}

function normalizedReasoningEffort(effort?: string) {
  return effort?.trim() || ''
}

function singleReasoningEffort(log: ChannelLogEntry) {
  const original = normalizedReasoningEffort(log.originalReasoningEffort)
  const actual = normalizedReasoningEffort(log.actualReasoningEffort)
  if (!original) return actual
  if (!actual) return original
  return original.toLowerCase() === actual.toLowerCase() ? actual : ''
}

// 列表标签：一致时显示单值，被重定向时显示 "none → high"
function reasoningEffortLabel(log: ChannelLogEntry) {
  const single = singleReasoningEffort(log)
  if (single) return formatReasoningEffort(single)
  const original = normalizedReasoningEffort(log.originalReasoningEffort)
  const actual = normalizedReasoningEffort(log.actualReasoningEffort)
  if (!original || !actual) return ''
  return `${formatReasoningEffort(original)} → ${formatReasoningEffort(actual)}`
}

// 标签配色以实际发往上游的推理强度为准
function displayedReasoningEffort(log: ChannelLogEntry) {
  return singleReasoningEffort(log) || normalizedReasoningEffort(log.actualReasoningEffort)
}

function reasoningEffortClass(effort: string) {
  const value = effort.toLowerCase()
  if (value === 'none' || value === 'disabled' || value === 'false')
    return 'border-border bg-muted/30 text-muted-foreground'
  if (value === 'minimal' || value === 'low')
    return 'border-cyan-500/30 bg-cyan-500/10 text-cyan-700 dark:text-cyan-300'
  if (value === 'high' || value === 'xhigh' || value === 'max')
    return 'border-amber-500/30 bg-amber-500/10 text-amber-700 dark:text-amber-300'
  if (value.startsWith('budget=')) return 'border-violet-500/30 bg-violet-500/10 text-violet-700 dark:text-violet-300'
  return 'border-primary/30 bg-primary/10 text-primary'
}

function formatTime(ts: string) {
  try {
    return new Date(ts).toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit', second: '2-digit' })
  } catch {
    return ts
  }
}

const { pause, resume } = useIntervalFn(
  () => {
    if (shouldPoll.value) fetchLogs({ silent: true })
  },
  3000,
  { immediate: false }
)

watch(
  () => props.open,
  isOpen => {
    if (isOpen) {
      logs.value = []
      expandedKey.value = null
      resume()
      window.addEventListener('keydown', onKeyDown)
      void fetchLogs()
    } else {
      pause()
      window.removeEventListener('keydown', onKeyDown)
    }
  }
)

watch([() => props.channelId, () => props.channelType], () => {
  if (!props.open) return
  logs.value = []
  expandedKey.value = null
  void fetchLogs()
})

watch(shouldPoll, polling => {
  if (polling) resume()
  else pause()
})

function onKeyDown(e: KeyboardEvent) {
  if (!props.open || e.key !== 'Escape') return
  e.preventDefault()
  emit('close')
}

onBeforeUnmount(() => {
  if (copyLogResetTimer) clearTimeout(copyLogResetTimer)
  window.removeEventListener('keydown', onKeyDown)
})
</script>

<template>
  <Teleport to="body">
    <Transition name="fade">
      <div v-if="open" class="fixed inset-0 z-50 flex items-center justify-center">
        <div class="absolute inset-0 bg-black/60 backdrop-blur-sm" @click="emit('close')" />

        <div
          class="relative z-10 flex h-[85vh] max-h-[85vh] w-[90vw] max-w-4xl flex-col overflow-hidden rounded-2xl border border-border bg-card shadow-2xl"
        >
          <div class="flex shrink-0 items-center justify-between border-b border-border p-4">
            <div class="flex min-w-0 items-center gap-2">
              <h3 class="truncate text-sm font-semibold">{{ t('channelLogs.title') }}: {{ channelName }}</h3>
              <Badge variant="secondary" class="text-[10px]"> {{ logs.length }} {{ t('console.logs.entries') }} </Badge>
              <Badge v-if="refreshing" variant="outline" class="text-[10px]">
                <Loader2 class="h-3 w-3 animate-spin" />
                {{ t('common.refreshing') }}
              </Badge>
            </div>
            <div class="flex items-center gap-2">
              <Button variant="ghost" size="icon-sm" @click="emit('close')" class="relative group">
                <X class="h-4 w-4" />
                <span
                  class="absolute -bottom-6 right-0 text-[10px] text-muted-foreground opacity-0 group-hover:opacity-100 transition-opacity pointer-events-none whitespace-nowrap"
                  >Esc</span
                >
              </Button>
            </div>
          </div>

          <div class="min-h-0 flex-1 overflow-hidden">
            <div v-if="loading && logs.length === 0" class="space-y-2 p-4">
              <Skeleton v-for="i in 5" :key="i" class="h-14 w-full" />
            </div>

            <div v-else-if="error" class="p-4 text-sm text-destructive">
              {{ error }}
            </div>

            <div
              v-else-if="logs.length === 0"
              class="flex flex-col items-center gap-2 p-8 text-center text-sm text-muted-foreground"
            >
              <List class="h-10 w-10" />
              {{ t('channelLogs.empty') }}
            </div>

            <ScrollArea v-else type="auto" class="h-full min-h-0 w-full">
              <div
                class="log-columns sticky top-0 z-10 grid grid-cols-[48px_minmax(0,1fr)_56px] gap-3 border-b border-border bg-card/95 px-4 py-1.5 text-[10px] font-bold uppercase tracking-wide text-muted-foreground backdrop-blur"
                aria-hidden="true"
              >
                <span />
                <div class="log-summary-grid">
                  <span>{{ t('channelLogs.col.time') }}</span>
                  <span>{{ t('channelLogs.col.stream') }}</span>
                  <span>{{ t('channelLogs.col.tokens') }}</span>
                  <span>{{ t('channelLogs.col.cost') }}</span>
                  <span>{{ t('channelLogs.col.latency') }}</span>
                </div>
                <span />
              </div>
              <div class="divide-y divide-border">
                <div
                  v-for="(log, index) in logs"
                  :key="getLogCopyKey(log, index)"
                  :class="{ 'bg-destructive/5': log.status === 'failed' }"
                >
                  <div
                    role="button"
                    tabindex="0"
                    class="group grid cursor-pointer grid-cols-[48px_minmax(0,1fr)_56px] items-start gap-3 px-4 py-3 transition-colors hover:bg-accent/40 focus-visible:bg-accent/40 focus-visible:outline-none"
                    :data-log-key="getLogCopyKey(log, index)"
                    :aria-expanded="expandedKey === getLogCopyKey(log, index)"
                    :aria-controls="`channel-log-details-${index}`"
                    @click="toggleExpand(log, index)"
                    @keydown.enter.self.prevent="toggleExpand(log, index)"
                    @keydown.space.self.prevent="toggleExpand(log, index)"
                  >
                    <span
                      v-if="log.statusCode > 0"
                      class="inline-flex justify-center border px-1.5 py-0.5 font-mono text-xs font-bold text-white"
                      :class="statusColorClass(log.statusCode)"
                    >
                      {{ log.statusCode }}
                    </span>
                    <span
                      v-else-if="isInProgress(log.status)"
                      class="inline-flex justify-center border border-primary/30 bg-primary/10 px-1.5 py-0.5 font-mono text-xs font-bold text-primary"
                    >
                      000
                    </span>
                    <span
                      v-else
                      class="inline-flex justify-center border border-border bg-muted/30 px-1.5 py-0.5 font-mono text-xs font-bold text-muted-foreground"
                      >-</span
                    >

                    <div class="min-w-0 space-y-2">
                      <div class="flex min-w-0 flex-wrap items-center gap-1.5 text-xs">
                        <span v-if="log.originalModel && log.originalModel !== log.model" class="text-muted-foreground"
                          >{{ log.originalModel }} →</span
                        >
                        <span class="truncate font-semibold">{{ log.model }}</span>
                        <span
                          v-if="log.interfaceType"
                          class="inline-flex border px-1.5 py-0.5 text-[10px] font-bold uppercase"
                          :class="interfaceTypeClass(log.interfaceType)"
                        >
                          {{ log.interfaceType }}
                        </span>
                        <span
                          v-if="reasoningEffortLabel(log)"
                          class="inline-flex border px-1.5 py-0.5 text-[10px] font-bold"
                          :class="reasoningEffortClass(displayedReasoningEffort(log))"
                          :title="reasoningEffortLabel(log)"
                        >
                          {{ reasoningEffortLabel(log) }}
                        </span>
                        <span
                          v-if="log.agentRole === 'subagent'"
                          class="inline-flex border border-amber-500/30 bg-amber-500/10 px-1.5 py-0.5 text-[10px] font-bold uppercase text-amber-700 dark:text-amber-300"
                        >
                          SUBAGENT
                        </span>
                        <span
                          v-else-if="log.agentRole === 'main'"
                          class="inline-flex border border-emerald-500/30 bg-emerald-500/10 px-1.5 py-0.5 text-[10px] font-bold uppercase text-emerald-700 dark:text-emerald-300"
                        >
                          MAIN
                        </span>
                        <span
                          v-if="log.requestSource === 'capability_test'"
                          class="inline-flex border border-amber-500/30 bg-amber-500/10 px-1.5 py-0.5 text-[10px] font-bold text-amber-700 dark:text-amber-300"
                        >
                          {{ t('channelLogs.sourceCapabilityTest') }}
                        </span>
                        <span
                          v-if="log.isRetry"
                          class="inline-flex border border-amber-500/30 bg-amber-500/10 px-1.5 py-0.5 text-[10px] font-bold text-amber-700 dark:text-amber-300"
                        >
                          {{ t('channelLogs.retry') }}
                        </span>
                      </div>

                      <div class="log-summary-grid text-xs">
                        <div class="log-cell">
                          <span class="log-cell__label">{{ t('channelLogs.col.time') }}</span>
                          <span class="font-mono tabular-nums">{{ formatTime(log.timestamp) }}</span>
                          <span
                            v-if="log.status"
                            class="inline-flex items-center gap-1 text-[11px] text-muted-foreground"
                          >
                            <span class="h-1.5 w-1.5 rounded-full" :class="requestStatusDotClass(log.status)" />{{
                              requestStatusText(log.status)
                            }}
                          </span>
                        </div>

                        <div class="log-cell">
                          <span class="log-cell__label">{{ t('channelLogs.col.stream') }}</span>
                          <span v-if="log.isStream === undefined" class="text-muted-foreground">—</span>
                          <span v-else :class="log.isStream ? 'font-semibold text-cyan-700 dark:text-cyan-300' : ''">
                            {{ log.isStream ? t('channelLogs.stream.yes') : t('channelLogs.stream.no') }}
                          </span>
                          <span
                            v-if="log.tokensPerSecond"
                            class="font-mono text-[11px] tabular-nums text-muted-foreground"
                            :title="t('channelLogs.tpsDetail', { output: formatTokenCount(log.outputTokens || 0) })"
                          >
                            {{ formatTokensPerSecond(log.tokensPerSecond) }} t/s
                          </span>
                        </div>

                        <div class="log-cell">
                          <span class="log-cell__label">{{ t('channelLogs.col.tokens') }}</span>
                          <template v-if="hasUsage(log)">
                            <span
                              class="font-mono tabular-nums"
                              :title="
                                t('channelLogs.tokensDetail', {
                                  input: formatTokenCount(log.inputTokens || 0),
                                  output: formatTokenCount(log.outputTokens || 0)
                                })
                              "
                            >
                              {{ formatTokenCount(log.inputTokens || 0) }} <span class="text-muted-foreground">/</span>
                              {{ formatTokenCount(log.outputTokens || 0) }}
                            </span>
                            <span
                              v-if="hasCache(log)"
                              class="flex flex-wrap items-center gap-1.5 font-mono text-[11px] tabular-nums text-muted-foreground"
                            >
                              <span>{{ t('channelLogs.cache') }}</span>
                              <span
                                v-if="(log.cacheReadTokens || 0) > 0"
                                class="inline-flex items-center gap-0.5"
                                :title="
                                  t('channelLogs.cacheReadDetail', { tokens: formatTokenCount(log.cacheReadTokens!) })
                                "
                              >
                                <span
                                  class="border border-cyan-500/30 bg-cyan-500/10 px-0.5 text-[9px] font-bold text-cyan-700 dark:text-cyan-300"
                                  >R</span
                                >{{ formatTokenCount(log.cacheReadTokens!) }}
                              </span>
                              <span
                                v-if="(log.cacheCreationTokens || 0) > 0"
                                class="inline-flex items-center gap-0.5"
                                :title="cacheWriteTitle(log)"
                              >
                                <span
                                  class="border border-violet-500/30 bg-violet-500/10 px-0.5 text-[9px] font-bold text-violet-700 dark:text-violet-300"
                                  >W</span
                                >{{ formatTokenCount(log.cacheCreationTokens!) }}
                              </span>
                            </span>
                          </template>
                          <template v-else-if="fallbackContextTokens(log) > 0">
                            <span class="font-mono tabular-nums" :title="t('channelLogs.estimatedContextTokensDetail')"
                              >≈ {{ formatTokenCount(fallbackContextTokens(log)) }}</span
                            >
                            <span class="text-[11px] text-muted-foreground">{{
                              t('channelLogs.estimatedContextTokens')
                            }}</span>
                          </template>
                          <span v-else class="text-muted-foreground">—</span>
                        </div>

                        <div class="log-cell">
                          <span class="log-cell__label">{{ t('channelLogs.col.cost') }}</span>
                          <span
                            v-if="(log.costUSD || 0) > 0"
                            class="font-mono font-semibold tabular-nums"
                            :title="costTitle(log)"
                            >${{ formatCost(log.costUSD!) }}</span
                          >
                          <span
                            v-else
                            class="text-muted-foreground"
                            :title="hasUsage(log) ? t('channelLogs.costUnpriced') : undefined"
                            >—</span
                          >
                        </div>

                        <div class="log-cell" :class="latencyClass(log)">
                          <span class="log-cell__label">{{ t('channelLogs.col.latency') }}</span>
                          <span v-if="calculateDurations(log)?.firstByteMs != null" class="flex gap-1.5">
                            <span class="text-[11px] text-muted-foreground">{{
                              t('channelLogs.duration.firstByte')
                            }}</span>
                            <span class="font-mono font-semibold tabular-nums">{{
                              formatDurationSeconds(calculateDurations(log)!.firstByteMs!)
                            }}</span>
                          </span>
                          <span class="flex gap-1.5">
                            <span class="text-[11px] text-muted-foreground">{{ t('channelLogs.duration.total') }}</span>
                            <span class="font-mono tabular-nums">{{ formatDurationSeconds(displayTotalMs(log)) }}</span>
                          </span>
                        </div>
                      </div>

                      <div
                        v-if="log.errorInfo?.trim() && expandedKey !== getLogCopyKey(log, index)"
                        class="truncate text-[11px] text-destructive"
                      >
                        {{ log.errorInfo }}
                      </div>
                    </div>

                    <div class="flex items-center justify-end gap-1">
                      <Button
                        variant="ghost"
                        size="icon-sm"
                        class="h-7 w-7 opacity-0 transition-opacity group-hover:opacity-100 focus-visible:opacity-100"
                        :class="{
                          'text-emerald-600 opacity-100 dark:text-emerald-300':
                            copiedLogKey === getLogCopyKey(log, index)
                        }"
                        :title="
                          copiedLogKey === getLogCopyKey(log, index)
                            ? t('channelLogs.copiedEntry')
                            : t('channelLogs.copyEntry')
                        "
                        :aria-label="t('channelLogs.copyEntry')"
                        @click.stop="copyLogEntry(log, index)"
                      >
                        <Check v-if="copiedLogKey === getLogCopyKey(log, index)" class="h-3.5 w-3.5" />
                        <Copy v-else class="h-3.5 w-3.5" />
                      </Button>
                      <ChevronDown
                        class="h-4 w-4 text-muted-foreground transition-transform"
                        :class="{ 'rotate-180': expandedKey === getLogCopyKey(log, index) }"
                      />
                    </div>
                  </div>

                  <div
                    v-if="expandedKey === getLogCopyKey(log, index)"
                    :id="`channel-log-details-${index}`"
                    class="log-details bg-primary/[0.035]"
                  >
                    <div
                      v-if="log.errorInfo?.trim()"
                      class="mb-3 whitespace-pre-wrap break-all border-l-2 border-destructive bg-destructive/5 px-3 py-2 text-xs text-destructive"
                    >
                      {{ log.errorInfo }}
                    </div>
                    <div class="log-detail-grid">
                      <section class="log-detail-section">
                        <div class="log-detail-title">{{ t('channelLogs.details.request') }}</div>
                        <dl class="log-detail-list">
                          <div v-if="log.requestId" class="log-detail-row">
                            <dt>{{ t('channelLogs.requestId') }}</dt>
                            <dd class="font-mono">{{ log.requestId }}</dd>
                          </div>
                          <div v-if="log.operation" class="log-detail-row">
                            <dt>{{ t('channelLogs.operation') }}</dt>
                            <dd>{{ log.operation }}</dd>
                          </div>
                          <div v-if="log.keyMask" class="log-detail-row">
                            <dt>{{ t('channelLogs.key') }}</dt>
                            <dd class="font-mono">{{ log.keyMask }}</dd>
                          </div>
                          <div v-if="log.baseUrl" class="log-detail-row">
                            <dt>{{ t('channelLogs.baseUrl') }}</dt>
                            <dd class="font-mono">{{ log.baseUrl }}</dd>
                          </div>
                          <div v-if="log.subagentPolicyApplied" class="log-detail-row">
                            <dt>{{ t('channelLogs.subagentPolicy') }}</dt>
                            <dd>{{ t('channelLogs.subagentPoolApplied') }}</dd>
                          </div>
                          <div v-if="log.selectionReason" class="log-detail-row">
                            <dt>{{ t('channelLogs.selectionReason') }}</dt>
                            <dd>{{ log.selectionReason }}</dd>
                          </div>
                        </dl>
                      </section>

                      <section class="log-detail-section">
                        <div class="log-detail-title">{{ t('channelLogs.details.timing') }}</div>
                        <dl class="log-detail-list">
                          <div v-if="calculateDurations(log)?.connectMs != null" class="log-detail-row">
                            <dt>{{ t('channelLogs.duration.connect') }}</dt>
                            <dd>{{ formatDurationSeconds(calculateDurations(log)!.connectMs!) }}</dd>
                          </div>
                          <div v-if="calculateDurations(log)?.firstByteMs != null" class="log-detail-row">
                            <dt>{{ t('channelLogs.duration.firstByte') }}</dt>
                            <dd>{{ formatDurationSeconds(calculateDurations(log)!.firstByteMs!) }}</dd>
                          </div>
                          <div class="log-detail-row">
                            <dt>{{ t('channelLogs.duration.total') }}</dt>
                            <dd>{{ formatDurationSeconds(calculateDurations(log)?.totalMs ?? log.durationMs) }}</dd>
                          </div>
                          <div v-if="log.firstContentLatencyMs" class="log-detail-row">
                            <dt>{{ t('channelLogs.duration.firstContent') }}</dt>
                            <dd>{{ formatDurationSeconds(log.firstContentLatencyMs) }}</dd>
                          </div>
                          <div v-if="log.maxStreamIdleMs" class="log-detail-row">
                            <dt>{{ t('channelLogs.duration.maxStreamIdle') }}</dt>
                            <dd>{{ formatDurationSeconds(log.maxStreamIdleMs) }}</dd>
                          </div>
                          <div v-if="log.maxToolCallIdleMs" class="log-detail-row">
                            <dt>{{ t('channelLogs.duration.maxToolCallIdle') }}</dt>
                            <dd>{{ formatDurationSeconds(log.maxToolCallIdleMs) }}</dd>
                          </div>
                        </dl>
                      </section>

                      <section v-if="hasTokenDetails(log) || fallbackContextTokens(log) > 0" class="log-detail-section">
                        <div class="log-detail-title">{{ t('channelLogs.details.tokens') }}</div>
                        <dl class="log-detail-list">
                          <template v-if="hasTokenDetails(log)">
                            <div class="log-detail-row">
                              <dt>{{ t('channelLogs.input') }}</dt>
                              <dd>{{ formatTokenCount(log.inputTokens || 0) }}</dd>
                            </div>
                            <div class="log-detail-row">
                              <dt>{{ t('channelLogs.output') }}</dt>
                              <dd>{{ formatTokenCount(log.outputTokens || 0) }}</dd>
                            </div>
                          </template>
                          <div
                            v-if="fallbackContextTokens(log) > 0"
                            class="log-detail-row"
                            :title="t('channelLogs.estimatedContextTokensDetail')"
                          >
                            <dt>{{ t('channelLogs.estimatedContextTokens') }}</dt>
                            <dd>{{ formatTokenCount(fallbackContextTokens(log)) }}</dd>
                          </div>
                          <div
                            v-if="log.contextTokens && log.contextTokens !== (log.inputTokens || 0)"
                            class="log-detail-row"
                            :title="
                              t('channelLogs.contextTokensDetail', {
                                input: formatTokenCount(log.inputTokens || 0),
                                cacheCreation: formatTokenCount(log.cacheCreationTokens || 0),
                                cacheRead: formatTokenCount(log.cacheReadTokens || 0)
                              })
                            "
                          >
                            <dt>{{ t('channelLogs.contextTokens') }}</dt>
                            <dd>{{ formatTokenCount(log.contextTokens) }}</dd>
                          </div>
                          <div v-if="(log.cacheReadTokens || 0) > 0" class="log-detail-row">
                            <dt>{{ t('channelLogs.cacheRead') }}</dt>
                            <dd>{{ formatTokenCount(log.cacheReadTokens!) }}</dd>
                          </div>
                          <div v-if="(log.cacheCreationTokens || 0) > 0" class="log-detail-row">
                            <dt>{{ t('channelLogs.cacheWrite') }}</dt>
                            <dd>
                              {{ formatTokenCount(log.cacheCreationTokens!)
                              }}<template v-if="cacheWriteTtlSplit(log)">（{{ cacheWriteTtlSplit(log) }}）</template>
                            </dd>
                          </div>
                          <div v-if="log.tokensPerSecond" class="log-detail-row">
                            <dt>TPS</dt>
                            <dd>{{ formatTokensPerSecond(log.tokensPerSecond) }}</dd>
                          </div>
                          <div
                            v-if="(log.costUSD || 0) > 0"
                            class="log-detail-row"
                            :title="t('channelLogs.costDetail')"
                          >
                            <dt>{{ t('channelLogs.col.cost') }}</dt>
                            <dd>${{ formatCost(log.costUSD!) }}</dd>
                          </div>
                          <div v-if="(log.costCNY || 0) > 0" class="log-detail-row">
                            <dt>{{ t('channelLogs.costCNY') }}</dt>
                            <dd>¥{{ formatCost(log.costCNY!) }}</dd>
                          </div>
                        </dl>
                      </section>
                    </div>
                  </div>
                </div>
              </div>
            </ScrollArea>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>
<style scoped>
.log-summary-grid {
  display: grid;
  grid-template-columns: minmax(84px, 0.9fr) minmax(72px, 0.75fr) minmax(150px, 1.5fr) minmax(96px, 1fr) minmax(
      104px,
      1fr
    );
  gap: 12px;
}
.log-cell {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: 2px;
}
/* 宽屏由表头展示列名，窄屏表头隐藏后在单元格内显示 */
.log-cell__label {
  display: none;
  font-size: 10px;
  font-weight: 700;
  text-transform: uppercase;
  color: var(--color-muted-foreground);
}
.log-details {
  padding: 4px 72px 18px 76px;
}
.log-detail-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 16px 28px;
}
/* 请求信息占满整行，内部两列；耗时与 Token 并排 */
.log-detail-section:first-child {
  grid-column: 1 / -1;
}
.log-detail-section:first-child .log-detail-list {
  grid-template-columns: repeat(2, minmax(0, 1fr));
  column-gap: 28px;
}
.log-detail-title {
  margin-bottom: 6px;
  font-size: 12px;
  font-weight: 600;
  letter-spacing: 0.04em;
}
.log-detail-list {
  display: grid;
  gap: 5px;
}
.log-detail-row {
  display: flex;
  min-width: 0;
  align-items: baseline;
  gap: 12px;
  font-size: 12px;
  line-height: 1.55;
}
.log-detail-row dt {
  min-width: 64px;
  flex-shrink: 0;
  color: var(--color-muted-foreground);
}
.log-detail-row dd {
  min-width: 0;
  margin: 0;
  overflow-wrap: anywhere;
}
@media (max-width: 760px) {
  .log-summary-grid {
    grid-template-columns: repeat(3, minmax(0, 1fr));
  }
  .log-columns {
    display: none;
  }
  .log-cell__label {
    display: block;
  }
  .log-details {
    padding: 12px 16px;
  }
  .log-detail-grid,
  .log-detail-section:first-child .log-detail-list {
    grid-template-columns: minmax(0, 1fr);
  }
  .log-detail-section:first-child {
    grid-column: auto;
  }
}
@media (max-width: 480px) {
  .log-summary-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}
.fade-enter-active,
.fade-leave-active {
  transition: opacity 0.15s ease;
}
.fade-enter-from,
.fade-leave-to {
  opacity: 0;
}
</style>
