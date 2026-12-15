// Web 与 Desktop 编排列表共用的 Key 可调度判定，与后端 Dashboard keyStates 契约对齐。

interface KeyConfigLike {
  key: string
  enabled?: boolean
  remoteStatus?: string
  quotaGroup?: string
}

export interface DisabledKeyLike {
  key: string
  reason?: string | null
  recoverAt?: string | null
}

interface DisabledKeyModelLike {
  key: string
  model: string
  recoverAt?: string | null
}

interface DisabledGroupModelLike {
  quotaGroup?: string
  key?: string
  model: string
}

export interface KeyRuntimeStateLike {
  cooldownUntil?: string
  circuitState?: string
  nextRetryAt?: string
}

export interface ChannelKeyState {
  apiKeys?: readonly string[] | null
  disabledApiKeys?: readonly DisabledKeyLike[] | null
  apiKeyConfigs?: readonly KeyConfigLike[] | null
}

export type KeyRuntimeInput = ChannelKeyState & {
  disabledKeyModels?: readonly DisabledKeyModelLike[] | null
  disabledGroupModels?: readonly DisabledGroupModelLike[] | null
  channelCooldownUntil?: string | null
  keyStates?: readonly (KeyRuntimeStateLike | null | undefined)[] | null
}

export type KeyIssueKind =
  'remote' | 'circuit-open' | 'cooldown' | 'channel-cooldown' | 'half-open' | 'model-restricted'

export type KeyIssue = { kind: KeyIssueKind; until?: string; detail?: string }
export type KeyStatusItem = { key: string; issues: KeyIssue[] }

export type KeySchedulability = {
  /** 现用（未拉黑、未暂停）且当前可被调度的 Key 数 */
  schedulable: number
  /** 全部 Key 数（含暂停与已拉黑，按 Key 去重） */
  total: number
  /** 不可调度的 Key 及原因 */
  blocked: KeyStatusItem[]
  /** 可调度但带提示（half-open 探测、部分模型受限）的 Key */
  notes: KeyStatusItem[]
}

function keyConfig(channel: ChannelKeyState, key: string) {
  return channel.apiKeyConfigs?.find(config => config.key === key)
}

function isFuture(value: string | null | undefined, now: number) {
  return !!value && Date.parse(value) > now
}

export function availableChannelApiKeyCount(channel: ChannelKeyState): number {
  const disabled = new Set((channel.disabledApiKeys || []).map(item => item.key))
  return (
    new Set(channel.apiKeys || []).size -
    [...new Set(channel.apiKeys || [])].filter(key => disabled.has(key) || keyConfig(channel, key)?.enabled === false)
      .length
  )
}

export function pausedChannelApiKeyCount(channel: ChannelKeyState): number {
  const disabled = new Set((channel.disabledApiKeys || []).map(item => item.key))
  return [...new Set(channel.apiKeys || [])].filter(
    key => !disabled.has(key) && keyConfig(channel, key)?.enabled === false
  ).length
}

export function disabledChannelApiKeyCount(channel: ChannelKeyState): number {
  return new Set((channel.disabledApiKeys || []).map(item => item.key)).size
}

/** 按 Key 去重的拉黑列表。 */
export function uniqueDisabledApiKeys<T extends DisabledKeyLike>(items: readonly T[] | null | undefined): T[] {
  const seen = new Set<string>()
  return (items || []).filter(item => !seen.has(item.key) && !!seen.add(item.key))
}

function modelRestrictions(channel: KeyRuntimeInput, key: string, quotaGroup: string, now: number): KeyIssue[] {
  const keyModels = (channel.disabledKeyModels || [])
    .filter(item => item.key === key && (!item.recoverAt || isFuture(item.recoverAt, now)))
    .map(item => ({ kind: 'model-restricted' as const, detail: item.model, until: item.recoverAt || undefined }))
  const groupModels = (channel.disabledGroupModels || [])
    .filter(item =>
      quotaGroup ? item.quotaGroup?.trim() === quotaGroup : !item.quotaGroup?.trim() && item.key === key
    )
    .map(item => ({ kind: 'model-restricted' as const, detail: item.model }))
  return [...keyModels, ...groupModels]
}

/**
 * 现用（未拉黑）且未暂停的 Key 当前能否被调度（与后端 keyStates 按 apiKeys 下标对齐）。
 * 暂停与拉黑的 Key 计入总数、不计入可调度数。
 * 不可调度：远端状态异常、单 Key 熔断 open、Key 或 quota group 冷却中；渠道级冷却期间全部不可调度。
 * half-open 探测中与仅部分模型受限的 Key 仍计入可调度数，只作提示。
 */
export function channelKeySchedulability(channel: KeyRuntimeInput, now = Date.now()): KeySchedulability {
  const result: KeySchedulability = { schedulable: 0, total: 0, blocked: [], notes: [] }
  const channelCooling = isFuture(channel.channelCooldownUntil, now)
  const disabled = new Set((channel.disabledApiKeys || []).map(item => item.key))
  result.total = disabled.size
  const seen = new Set<string>()
  ;(channel.apiKeys || []).forEach((key, index) => {
    const config = keyConfig(channel, key)
    if (seen.has(key) || disabled.has(key)) return
    seen.add(key)
    result.total++
    if (config?.enabled === false) return
    const runtime = channel.keyStates?.[index] || {}
    const blocked: KeyIssue[] = []
    if (channelCooling) blocked.push({ kind: 'channel-cooldown', until: channel.channelCooldownUntil || undefined })
    if (config?.remoteStatus) blocked.push({ kind: 'remote', detail: config.remoteStatus })
    if (runtime.circuitState === 'open') blocked.push({ kind: 'circuit-open', until: runtime.nextRetryAt })
    if (isFuture(runtime.cooldownUntil, now)) blocked.push({ kind: 'cooldown', until: runtime.cooldownUntil })
    if (blocked.length) {
      result.blocked.push({ key, issues: blocked })
      return
    }
    result.schedulable++
    const notes: KeyIssue[] = []
    if (runtime.circuitState === 'half_open') notes.push({ kind: 'half-open' })
    notes.push(...modelRestrictions(channel, key, config?.quotaGroup?.trim() || '', now))
    if (notes.length) result.notes.push({ key, issues: notes })
  })
  return result
}

const disabledKeyReasonLabels: Record<string, string> = {
  insufficient_balance: 'channelCard.blacklistReason.insufficient_balance',
  usage_limit: 'channelCard.blacklistReason.usage_limit',
  unavailable: 'channelCard.blacklistReason.unavailable',
  rate_limited: 'channelCard.blacklistReason.rate_limited',
  invalid: 'channelCard.blacklistReason.invalid',
  unauthorized: 'channelCard.blacklistReason.authentication_error',
  authentication_error: 'channelCard.blacklistReason.authentication_error',
  permission_error: 'channelCard.blacklistReason.permission_error',
  remote_token_deleted: 'channelCard.blacklistReason.remote_token_deleted'
}

/** 拉黑原因对应的 i18n key；未知原因回退 unknown。 */
export function disabledKeyReasonLabelKey(reason?: string | null): string {
  return disabledKeyReasonLabels[reason || ''] || 'channelCard.blacklistReason.unknown'
}

/** 与后端 IsAutoRecoverableDisabledReason 一致：这些原因由定时任务或 recoverAt 自动恢复。 */
export function isAutoRecoverableDisabledReason(reason?: string | null): boolean {
  return ['insufficient_balance', 'insufficient_quota', 'billing_error', 'quota', 'usage_limit'].includes(
    (reason || '').trim().toLowerCase()
  )
}

/** 状态提示里的时间：当天只显示 HH:mm，跨天加 MM-DD。 */
export function formatKeyStatusTime(value: string | undefined, now: number): string {
  if (!value) return ''
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  const pad = (n: number) => String(n).padStart(2, '0')
  const time = `${pad(date.getHours())}:${pad(date.getMinutes())}`
  return date.toDateString() === new Date(now).toDateString()
    ? time
    : `${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${time}`
}

export type I18nMessage = [key: string, params?: Record<string, string>]

/** 受限/提示原因对应的 i18n 消息。 */
export function keyIssueMessage(issue: KeyIssue, now: number): I18nMessage {
  const time = formatKeyStatusTime(issue.until, now)
  switch (issue.kind) {
    case 'cooldown':
      return ['orchestration.keyStatus.issue.cooldown', { time }]
    case 'channel-cooldown':
      return ['orchestration.keyStatus.issue.channelCooldown', { time }]
    case 'circuit-open':
      return time
        ? ['orchestration.keyStatus.issue.circuitOpenUntil', { time }]
        : ['orchestration.keyStatus.issue.circuitOpen']
    case 'remote':
      return ['orchestration.keyStatus.issue.remote', { status: issue.detail || '' }]
    case 'half-open':
      return ['orchestration.keyStatus.issue.halfOpen']
    case 'model-restricted':
      return ['orchestration.keyStatus.issue.modelRestricted', { model: issue.detail || '' }]
  }
}

/** 拉黑 Key 的恢复方式文案。 */
export function disabledKeyRecoverMessage(item: DisabledKeyLike, now: number): I18nMessage {
  if (!isAutoRecoverableDisabledReason(item.reason)) return ['orchestration.keyStatus.recoverManual']
  // 只有周期用量上限按上游重置时间精确恢复；其余可恢复原因在 recoverAt 之后的定时槽位恢复。
  if (item.reason === 'usage_limit' && isFuture(item.recoverAt, now)) {
    return ['orchestration.keyStatus.recoverAt', { time: formatKeyStatusTime(item.recoverAt || undefined, now) }]
  }
  return ['orchestration.keyStatus.recoverBySlot']
}
