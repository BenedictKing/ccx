import type { APIKeyConfig, DisabledGroupModelInfo, DisabledKeyInfo, DisabledKeyModelInfo, KeyRuntimeState } from '../services/api-types'

export function groupModelPolicyKey(record: Pick<DisabledGroupModelInfo, 'quotaGroup' | 'key' | 'model'>): string {
  const group = record.quotaGroup?.trim() || ''
  return JSON.stringify([
    group ? 'group' : 'key',
    group || record.key?.trim() || '',
    record.model.trim().toLowerCase(),
  ])
}

type ChannelKeyState = {
  apiKeys?: string[] | null
  disabledApiKeys?: DisabledKeyInfo[] | null
  apiKeyConfigs?: APIKeyConfig[] | null
}

function keyConfig(channel: ChannelKeyState, key: string) {
  return channel.apiKeyConfigs?.find(config => config.key === key)
}

export function availableChannelApiKeyCount(channel: ChannelKeyState): number {
  const disabled = new Set((channel.disabledApiKeys || []).map(item => item.key))
  return new Set(channel.apiKeys || []).size - [...new Set(channel.apiKeys || [])]
    .filter(key => disabled.has(key) || keyConfig(channel, key)?.enabled === false)
    .length
}

export function pausedChannelApiKeyCount(channel: ChannelKeyState): number {
  const disabled = new Set((channel.disabledApiKeys || []).map(item => item.key))
  return [...new Set(channel.apiKeys || [])]
    .filter(key => !disabled.has(key) && keyConfig(channel, key)?.enabled === false)
    .length
}

export function disabledChannelApiKeyCount(channel: ChannelKeyState): number {
  return new Set((channel.disabledApiKeys || []).map(item => item.key)).size
}

export type KeyIssueKind =
  | 'remote'
  | 'circuit-open'
  | 'cooldown'
  | 'channel-cooldown'
  | 'half-open'
  | 'model-restricted'

export type KeyIssue = { kind: KeyIssueKind; until?: string; detail?: string }
export type KeyStatusItem = { key: string; issues: KeyIssue[] }

export type KeySchedulability = {
  /** 现用且未暂停、当前可被调度的 Key 数 */
  schedulable: number
  /** 现用且未暂停的 Key 数 */
  total: number
  /** 不可调度的 Key 及原因 */
  blocked: KeyStatusItem[]
  /** 可调度但带提示（half-open 探测、部分模型受限）的 Key */
  notes: KeyStatusItem[]
}

export type KeyRuntimeInput = ChannelKeyState & {
  disabledKeyModels?: DisabledKeyModelInfo[] | null
  disabledGroupModels?: DisabledGroupModelInfo[] | null
  channelCooldownUntil?: string | null
  keyStates?: (KeyRuntimeState | null | undefined)[] | null
}

function isFuture(value: string | undefined, now: number) {
  return !!value && Date.parse(value) > now
}

function modelRestrictions(channel: KeyRuntimeInput, key: string, quotaGroup: string, now: number): KeyIssue[] {
  const keyModels = (channel.disabledKeyModels || [])
    .filter(item => item.key === key && (!item.recoverAt || isFuture(item.recoverAt, now)))
    .map(item => ({ kind: 'model-restricted' as const, detail: item.model, until: item.recoverAt || undefined }))
  const groupModels = (channel.disabledGroupModels || [])
    .filter(item => (quotaGroup ? item.quotaGroup?.trim() === quotaGroup : !item.quotaGroup?.trim() && item.key === key))
    .map(item => ({ kind: 'model-restricted' as const, detail: item.model }))
  return [...keyModels, ...groupModels]
}

/**
 * 现用且未暂停的 Key 当前能否被调度（与后端 keyStates 按 apiKeys 下标对齐）。
 * 不可调度：远端状态异常、单 Key 熔断 open、Key 或 quota group 冷却中；渠道级冷却期间全部不可调度。
 * half-open 探测中与仅部分模型受限的 Key 仍计入可调度数，只作提示。
 */
export function channelKeySchedulability(channel: KeyRuntimeInput, now = Date.now()): KeySchedulability {
  const result: KeySchedulability = { schedulable: 0, total: 0, blocked: [], notes: [] }
  const channelCooling = isFuture(channel.channelCooldownUntil || undefined, now)
  const seen = new Set<string>()
  ;(channel.apiKeys || []).forEach((key, index) => {
    const config = keyConfig(channel, key)
    if (seen.has(key) || config?.enabled === false) return
    seen.add(key)
    result.total++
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
  remote_token_deleted: 'channelCard.blacklistReason.remote_token_deleted',
}

/** 拉黑原因对应的 i18n key；未知原因回退 unknown。 */
export function disabledKeyReasonLabelKey(reason?: string | null): string {
  return disabledKeyReasonLabels[reason || ''] || 'channelCard.blacklistReason.unknown'
}

/** 与后端 IsAutoRecoverableDisabledReason 一致：这些原因由定时任务或 recoverAt 自动恢复。 */
export function isAutoRecoverableDisabledReason(reason?: string | null): boolean {
  return ['insufficient_balance', 'insufficient_quota', 'billing_error', 'quota', 'usage_limit'].includes((reason || '').trim().toLowerCase())
}
