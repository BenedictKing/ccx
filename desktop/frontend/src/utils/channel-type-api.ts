import { normalizeChannelPings, type ChannelPingBatch, type ChannelPingRow } from '../../../../shared/channel-ping'
import type {
  ChannelDashboardResponse,
  ChannelMetrics,
  ChannelStatus,
  ChannelsResponse,
  PingResult,
  ResumeChannelResponse,
  SchedulerStatsResponse,
} from '@/services/admin-api'
import { useAdminApi } from '@/composables/useAdminApi'

export type ManagedChannelType = 'messages' | 'chat' | 'responses' | 'gemini' | 'images' | 'vectors'

export interface ChannelTypeApi {
  getMetrics: () => Promise<ChannelMetrics[]>
  getSchedulerStats: () => Promise<SchedulerStatsResponse>
  reorder: (order: number[], channelUids?: Array<string | undefined>) => Promise<void>
  setStatus: (channelId: number, status: ChannelStatus, expectedChannelUid?: string) => Promise<void>
  resume: (channelId: number, expectedChannelUid?: string) => Promise<ResumeChannelResponse>
  promote: (channelId: number, durationSeconds: number, expectedChannelUid?: string) => Promise<void>
  getDashboard: () => Promise<ChannelDashboardResponse>
  getChannels: () => Promise<ChannelsResponse>
  addChannel: (channel: any) => Promise<any>
  updateChannel: (channelId: number, channel: any, expectedChannelUid?: string) => Promise<any>
  deleteChannel: (channelId: number, expectedChannelUid: string) => Promise<void>
  pingChannel: (channelId: number) => Promise<PingResult>
  pingAll: () => Promise<ChannelPingRow[]>
  addApiKey: (channelId: number, key: string, expectedChannelUid?: string) => Promise<any>
  removeApiKey: (channelId: number, key: string, expectedChannelUid?: string) => Promise<any>
  restoreApiKey: (channelId: number, key: string, expectedChannelUid?: string) => Promise<any>
  moveApiKeyToTop: (channelId: number, key: string, expectedChannelUid?: string) => Promise<any>
  moveApiKeyToBottom: (channelId: number, key: string, expectedChannelUid?: string) => Promise<any>
  getChannelLogs: (channelId: number) => Promise<any>
  getChannelModels: (channelId: number, body: any) => Promise<any>
  getMetricsHistory: (channelId?: number, duration?: string) => Promise<any>
  getKeyMetricsHistory: (channelId: number, duration?: string) => Promise<any>
  getGlobalStats: (duration?: string) => Promise<any>
  getModelStats: (duration?: string) => Promise<any>
}

/**
 * 为按 :id 下标定位的渠道写接口附加可选的 expectedChannelUid 查询参数。
 * 渠道没有 UID（旧网关）时省略参数，沿用按下标写入；不一致时后端返回 409 CHANNEL_IDENTITY_CONFLICT。
 */
export function withChannelIdentity(path: string, expectedChannelUid?: string): string {
  if (!expectedChannelUid) return path
  const separator = path.includes('?') ? '&' : '?'
  return `${path}${separator}${new URLSearchParams({ expectedChannelUid })}`
}

/** 排序请求的渠道身份与 order 逐项对应；长度不符或任一渠道缺 UID 时整体省略（旧网关按下标排序）。 */
export function reorderBody(order: number[], channelUids?: Array<string | undefined>) {
  const complete = channelUids && channelUids.length === order.length && channelUids.every(uid => !!uid)
  return complete ? { order, channelUids: channelUids as string[] } : { order }
}

/**
 * 根据频道类型返回对应的 API 调用方法。
 * 所有方法直接通过 HTTP 调用本地后端 /api/* 端点。
 */
export function getChannelTypeApi(channelType: ManagedChannelType): ChannelTypeApi {
  const api = useAdminApi()
  const prefix = `/api/${channelType}`

  return {
    getMetrics: () => api.get(`${prefix}/channels/metrics`),
    getSchedulerStats: () => api.get(`/api/messages/channels/scheduler/stats?type=${channelType}`),
    reorder: (order, channelUids) => api.post(`${prefix}/channels/reorder`, reorderBody(order, channelUids)),
    setStatus: (channelId, status, uid) => api.patch(withChannelIdentity(`${prefix}/channels/${channelId}/status`, uid), { status }),
    resume: (channelId, uid) => api.post(withChannelIdentity(`${prefix}/channels/${channelId}/resume`, uid)),
    promote: (channelId, durationSeconds, uid) => api.post(withChannelIdentity(`${prefix}/channels/${channelId}/promotion`, uid), { duration: durationSeconds }),
    getDashboard: () => api.get<ChannelDashboardResponse>(`/api/messages/channels/dashboard?type=${channelType}`),
    getChannels: () => api.get<ChannelsResponse>(`${prefix}/channels`),
    addChannel: (channel) => api.post(`${prefix}/channels`, channel),
    updateChannel: (channelId, channel, uid) => api.put(withChannelIdentity(`${prefix}/channels/${channelId}`, uid), channel),
    deleteChannel: (channelId, expectedChannelUid) => api.del(`${prefix}/channels/${channelId}?${new URLSearchParams({ expectedChannelUid })}`),
    pingChannel: (channelId) => api.get<PingResult>(`${prefix}/ping/${channelId}`),
    pingAll: async () => normalizeChannelPings(await api.get<ChannelPingBatch>(`${prefix}/ping`)),
    addApiKey: (channelId, key, uid) => api.post(withChannelIdentity(`${prefix}/channels/${channelId}/keys`, uid), { apiKey: key }),
    removeApiKey: (channelId, key, uid) => api.del(withChannelIdentity(`${prefix}/channels/${channelId}/keys/${encodeURIComponent(key)}`, uid)),
    restoreApiKey: (channelId, key, uid) => api.post(withChannelIdentity(`${prefix}/channels/${channelId}/keys/restore`, uid), { apiKey: key }),
    moveApiKeyToTop: (channelId, key, uid) => api.post(withChannelIdentity(`${prefix}/channels/${channelId}/keys/${encodeURIComponent(key)}/top`, uid)),
    moveApiKeyToBottom: (channelId, key, uid) => api.post(withChannelIdentity(`${prefix}/channels/${channelId}/keys/${encodeURIComponent(key)}/bottom`, uid)),
    getChannelLogs: (channelId) => api.get(`${prefix}/channels/${channelId}/logs`),
    getChannelModels: (channelId, body) => api.post(`${prefix}/channels/${channelId}/models`, body),
    getMetricsHistory: (channelId, duration = '1h') => {
      if (channelId !== undefined) {
        return api.get(`${prefix}/channels/metrics/history?duration=${duration}`)
      }
      return api.get(`${prefix}/channels/metrics/history?duration=${duration}`)
    },
    getKeyMetricsHistory: (channelId, duration = '1h') => api.get(`${prefix}/channels/${channelId}/keys/metrics/history?duration=${duration}`),
    getGlobalStats: (duration = '1h') => api.get(`${prefix}/global/stats/history?duration=${duration}`),
    getModelStats: (duration = '1h') => api.get(`${prefix}/models/stats/history?duration=${duration}`),
  }
}
