import { measuredChannelUid, type ChannelPingRow, type LocalChannelLatency, type PingResult } from './channel-ping'

interface MergeableChannel extends LocalChannelLatency {
  index: number
  channelUid?: string
  name: string
  serviceType: string
  baseUrl: string
  baseUrls?: readonly string[]
  apiKeys: readonly string[]
  apiKeyConfigs?: readonly unknown[]
  disabledApiKeys?: readonly unknown[]
  modelMapping?: Readonly<Record<string, string>>
}

export const LATENCY_VALID_DURATION = 5 * 60 * 1000 // 5 分钟有效期

/**
 * 冻结单个 channel 的不可变字段。
 *
 * 风险控制：编辑对话框提交时发送的是全新对象，不会修改这些冻结字段，安全。
 */
export function freezeImmutableFields<T extends MergeableChannel>(ch: T): T {
  if (Array.isArray(ch.apiKeys) && !Object.isFrozen(ch.apiKeys)) {
    Object.freeze(ch.apiKeys)
  }
  if (Array.isArray(ch.apiKeyConfigs) && !Object.isFrozen(ch.apiKeyConfigs)) {
    Object.freeze(ch.apiKeyConfigs)
  }
  if (Array.isArray(ch.disabledApiKeys) && !Object.isFrozen(ch.disabledApiKeys)) {
    Object.freeze(ch.disabledApiKeys)
  }
  if (ch.modelMapping && typeof ch.modelMapping === 'object' && !Object.isFrozen(ch.modelMapping)) {
    Object.freeze(ch.modelMapping)
  }
  return ch
}

function channelIdentity(channel: MergeableChannel): string {
  if (channel.channelUid) return `uid:${channel.channelUid}`
  const urls = channel.baseUrls?.length ? channel.baseUrls : [channel.baseUrl]
  return JSON.stringify([channel.name, channel.serviceType, urls])
}

// 同一个身份在快照中出现多次时，无法把一次测速唯一归给其中一个渠道。
export function uniqueChannelsByIdentity<T extends MergeableChannel>(channels: readonly T[]): Map<string, T | null> {
  const unique = new Map<string, T | null>()
  for (const channel of channels) {
    const id = channelIdentity(channel)
    unique.set(id, unique.has(id) ? null : channel)
  }
  return unique
}

interface ChannelPingTarget {
  identity: string
  name: string
}

// 索引只用于解释本次请求的返回值；保存身份字符串，避免后续刷新改变目标。
export function captureChannelPingTargets<T extends MergeableChannel>(channels: readonly T[]) {
  const targets = new Map<number, ChannelPingTarget>()
  for (const [identity, channel] of uniqueChannelsByIdentity(channels)) {
    if (channel) targets.set(channel.index, { identity, name: channel.name })
  }
  return targets
}

export function resolveChannelPingTarget<T extends MergeableChannel>(
  current: ReadonlyMap<string, T | null>,
  target: ChannelPingTarget,
  requestedIndex: number,
  result: PingResult | ChannelPingRow
): T | undefined {
  const channel = current.get(target.identity)
  if (!channel) return
  if (result.channelUid) return channel.channelUid === result.channelUid ? channel : undefined
  // 旧响应只能在原索引回写；批量测速还可以核对发起时的名称。
  if (channel.index === requestedIndex && (!('id' in result) || result.name === target.name)) return channel
}

export function mergeChannelsWithLocalData<T extends MergeableChannel>(
  newChannels: T[],
  existingChannels: T[] | undefined,
  now: number = Date.now()
): T[] {
  const channels = deduplicateChannelsByIndex(newChannels)

  if (!existingChannels) {
    // 首次加载，直接冻结每个 channel 的不可变字段
    for (let i = 0; i < channels.length; i++) freezeImmutableFields(channels[i])
    return channels
  }

  const existing = uniqueChannelsByIdentity(deduplicateChannelsByIndex(existingChannels))
  const incoming = uniqueChannelsByIdentity(channels)
  const validSince = now - LATENCY_VALID_DURATION

  return channels.map(newCh => {
    const id = channelIdentity(newCh)
    const existingCh = incoming.get(id) ? existing.get(id) : undefined
    if (!existingCh?.latencyTestTime || existingCh.latencyTestTime <= validSince) return freezeImmutableFields(newCh)
    const measuredUid = existingCh[measuredChannelUid]
    if (newCh.index !== existingCh.index && (!measuredUid || measuredUid !== newCh.channelUid))
      return freezeImmutableFields(newCh)
    return freezeImmutableFields({
      ...newCh,
      latency: existingCh.latency,
      latencyTestTime: existingCh.latencyTestTime,
      [measuredChannelUid]: measuredUid
    })
  })
}

function deduplicateChannelsByIndex<T extends MergeableChannel>(channels: T[]): T[] {
  const seen = new Set<number>()
  let result: T[] | undefined

  for (let i = 0; i < channels.length; i++) {
    const channel = channels[i]
    if (!Number.isInteger(channel.index) || channel.index < 0 || seen.has(channel.index)) {
      result ??= channels.slice(0, i)
      continue
    }
    seen.add(channel.index)
    result?.push(channel)
  }

  return result ?? channels
}
