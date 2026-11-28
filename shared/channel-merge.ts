interface MergeableChannel {
  index: number
  channelUid?: string
  name: string
  serviceType: string
  baseUrl: string
  baseUrls?: readonly string[]
  latency?: number | null
  latencyTestTime?: number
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

// 索引只用于解释本次请求的返回值；保存身份字符串，避免后续刷新改变目标。
export function captureChannelPingTargets<T extends MergeableChannel>(channels: readonly T[]) {
  const targets = new Map<number, { identity: string; name: string }>()
  for (const [identity, channel] of uniqueChannelsByIdentity(channels)) {
    if (channel) targets.set(channel.index, { identity, name: channel.name })
  }
  return targets
}

// 当前 ping 回包不含 UID，原索引换人时不能确认服务端实际测了哪个渠道。
export function resolveChannelPingTarget<T extends MergeableChannel>(
  current: ReadonlyMap<string, T | null>,
  identity: string,
  requestedIndex: number,
): T | undefined {
  const channel = current.get(identity)
  return channel?.index === requestedIndex ? channel : undefined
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
    // 只有在 5 分钟有效期内才保留本地延迟测试结果
    if (existingCh?.latencyTestTime && existingCh.latencyTestTime > validSince) {
      const merged = {
        ...newCh,
        latency: existingCh.latency,
        latencyTestTime: existingCh.latencyTestTime
      }
      return freezeImmutableFields(merged)
    }
    return freezeImmutableFields(newCh)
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
