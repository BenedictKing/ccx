export interface ChannelPingRow {
  id: number
  name: string
  latency: number
  status: string
}

export type ChannelPingBatch = ChannelPingRow[] | {
  channels?: { index: number; name: string; latency: number; success: boolean }[] | null
}

export function normalizeChannelPings(response: ChannelPingBatch): ChannelPingRow[] {
  if (Array.isArray(response)) return response
  return (response.channels ?? []).map(({ index, name, latency, success }) => ({
    id: index, name, latency, status: success ? 'healthy' : 'error',
  }))
}

export function applyPingResult(
  channel: { latency?: number | null; latencyTestTime?: number },
  result: { success?: boolean; status: string; latency: number },
  now: number,
) {
  const passed = result.success !== false && (result.status === 'healthy' || result.status === 'ok')
  channel.latency = passed ? result.latency : null
  channel.latencyTestTime = now
}
