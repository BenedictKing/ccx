interface ChannelPing {
  channelUid?: string
  latency: number
  status: string
  success?: boolean
}

export interface PingResult extends ChannelPing {
  success: boolean
  error?: string
}

export interface ChannelPingRow extends ChannelPing {
  id: number
  name: string
}

export type ChannelPingBatch =
  | ChannelPingRow[]
  | {
      channels?: { index: number; name: string; channelUid?: string; latency: number; success: boolean }[] | null
    }

export function normalizeChannelPings(response: ChannelPingBatch): ChannelPingRow[] {
  if (Array.isArray(response)) return response
  return (response.channels ?? []).map(({ index, name, channelUid, latency, success }) => ({
    id: index,
    name,
    channelUid,
    latency,
    status: success ? 'healthy' : 'error'
  }))
}

// 仅记录本地测量的来源，不随渠道配置序列化到管理 API。
export const measuredChannelUid = Symbol('measuredChannelUid')
export interface LocalChannelLatency {
  latency?: number | null
  latencyTestTime?: number
  [measuredChannelUid]?: string
}

export function applyPingResult(channel: LocalChannelLatency, result: ChannelPing, now: number) {
  const passed = result.success !== false && (result.status === 'healthy' || result.status === 'ok')
  channel.latency = passed ? result.latency : null
  channel.latencyTestTime = now
  channel[measuredChannelUid] = result.channelUid
}
