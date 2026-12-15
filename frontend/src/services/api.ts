// API服务模块
import { normalizeChannelPings, type ChannelPingRow } from '../../../shared/channel-ping'
import { normalizeLocale } from '@/i18n/core'
import { translate } from '@/i18n'
import { useAuthStore } from '@/stores/auth'
import { usePreferencesStore } from '@/stores/preferences'
import { API_BASE, ApiError } from './api-helpers'
import type {
  CapabilitySnapshot,
  CapabilityTestJob,
  CapabilityTestJobStartResponse,
  CapabilityTestResult,
  Channel,
  ChannelDashboardResponse,
  ChannelDiscoveryRequest,
  ChannelDiscoveryResponse,
  ChannelKeyMetricsHistoryResponse,
  ChannelKind,
  ChannelLogsResponse,
  ChannelMetrics,
  ChannelModelsRequest,
  ChannelsResponse,
  ChannelStatus,
  CopilotDeviceCodeResponse,
  CopilotTokenResponse,
  CopilotUserResponse,
  GlobalStatsHistoryResponse,
  GroupModelMutationResponse,
  MetricsHistoryResponse,
  ModelStatsHistoryResponse,
  ModelsResponse,
  PingResult,
  ResumeChannelResponse,
  SchedulerStatsResponse,
  SubagentRoutingView,
  TextChannelKind,
  StartCapabilityTestOptions,
  UsageReportChannel,
  CompatDiagnoseResult
} from './api-types'

export * from './api-helpers'
export * from './api-types'

import type { RoutingDistribution, RoutingQuery, RoutingRequestPage } from './routing-types'
import type { KeyOverviewResponse, KeyOperationsPage } from './key-observability-types'
export * from './key-observability-types'
import type { DiagnosticReport } from './diagnostic-types'
export * from './diagnostic-types'

// 标记 401 所属的注销结果，避免迟到的失败更新下一次登录。
export class SessionUnauthorizedError extends ApiError {
  constructor(
    message: string,
    details: unknown,
    readonly signedOutVersion: number
  ) {
    super(message, 401, details)
  }
}

/** 渠道写接口在下标位置的渠道 UID 与调用方确认的不一致时返回的错误码（HTTP 409）。 */
export const CHANNEL_IDENTITY_CONFLICT = 'CHANNEL_IDENTITY_CONFLICT'

/** 判断错误是否为渠道身份冲突：渠道列表已在别处变化，本次写入未执行。 */
export function isChannelIdentityConflict(error: unknown): boolean {
  if (!(error instanceof ApiError) || error.status !== 409) return false
  const details = error.details
  return (
    typeof details === 'object' &&
    details !== null &&
    (details as { code?: unknown }).code === CHANNEL_IDENTITY_CONFLICT
  )
}

/**
 * 为按 :id 下标定位的渠道写接口附加可选的 expectedChannelUid 查询参数。
 * 渠道没有 UID（旧网关）时省略参数，沿用按下标写入。
 */
function withChannelIdentity(path: string, expectedChannelUid?: string): string {
  if (!expectedChannelUid) return path
  const separator = path.includes('?') ? '&' : '?'
  return `${path}${separator}${new URLSearchParams({ expectedChannelUid })}`
}

/** 浏览器所在 IANA 时区，供报表与趋势请求按同一日历日口径分桶。 */
function browserTimeZone(): string {
  return Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
}

export class ApiService {
  async getDiagnostics(): Promise<DiagnosticReport> {
    return this.request('/diagnostics')
  }

  async getKeyOverview(type: string, channelUid: string): Promise<KeyOverviewResponse> {
    return this.request(`/${type}/keys/overview?${new URLSearchParams({ channelUid })}`)
  }

  async getKeyOperations(type: string, channelUid: string, keyId = '', before = 0): Promise<KeyOperationsPage> {
    return this.request(
      `/${type}/keys/operations?${new URLSearchParams({ channelUid, keyId, before: String(before) })}`
    )
  }

  async getModelRouting(type: string, query: RoutingQuery): Promise<RoutingDistribution> {
    return this.request(`/${type}/models/routing?${this.routingQuery(query)}`)
  }

  async getRoutingRequests(type: string, query: RoutingQuery): Promise<RoutingRequestPage> {
    return this.request(`/${type}/models/routing/requests?${this.routingQuery(query)}`)
  }

  async getRoutingHistory(type: string, query: RoutingQuery): Promise<RoutingRequestPage> {
    return this.request(`/${type}/models/routing/history?${this.routingQuery(query)}`)
  }

  private routingQuery(query: RoutingQuery): string {
    return new URLSearchParams(
      Object.entries(query)
        .filter(([, value]) => value !== undefined && value !== '')
        .map(([key, value]) => [key, String(value)])
    ).toString()
  }

  async getUsageReportChannels(): Promise<UsageReportChannel[]> {
    return this.request('/reports/usage/channels')
  }

  async downloadUsageReport(month: string, channel: string, granularity: 'hour' | 'day'): Promise<Blob> {
    const params = new URLSearchParams({
      month,
      channel,
      granularity,
      timezone: browserTimeZone()
    })
    return this.request(`/reports/usage.csv?${params}`, {}, 'blob')
  }

  private historyQuery(duration: string, interval?: string): string {
    const params = new URLSearchParams({ duration, timezone: browserTimeZone() })
    if (interval) {
      params.set('interval', interval)
    }
    return params.toString()
  }

  private t(key: Parameters<typeof translate>[1], params?: Parameters<typeof translate>[2]): string {
    const preferencesStore = usePreferencesStore()
    return translate(normalizeLocale(preferencesStore.uiLanguage as unknown as string), key, params)
  }

  private async parseResponseBody(response: Response): Promise<unknown> {
    const text = await response.text()
    if (!text) return null
    try {
      return JSON.parse(text)
    } catch {
      return text
    }
  }

  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  private async request(url: string, options: RequestInit = {}, format: 'json' | 'blob' = 'json'): Promise<any> {
    const auth = useAuthStore()
    const session = auth.sessionVersion
    const headers: Record<string, string> = {
      ...(format === 'json' ? { 'Content-Type': 'application/json' } : {}),
      ...(options.headers as Record<string, string>)
    }

    // 从 AuthStore 获取 API 密钥并添加到请求头
    const apiKey = auth.apiKey
    if (apiKey) {
      headers['x-api-key'] = apiKey
    }

    let response: Response
    try {
      response = await fetch(`${API_BASE}${url}`, { ...options, headers })
    } catch (error) {
      auth.assertSession(session)
      throw error
    }

    if (response.status === 401) {
      // 响应头已确定凭证失效；错误体可能迟到或读取失败。
      const signedOutVersion = auth.invalidateSession(session, this.t('toast.authInvalid'))
      const details = await this.parseResponseBody(response).catch(() => null)
      auth.assertSession(signedOutVersion)
      throw new SessionUnauthorizedError(this.t('service.authFailed'), details, signedOutVersion)
    }

    auth.assertSession(session)
    if (response.status === 204 && format === 'json') return null
    let body: unknown
    try {
      body = response.ok && format === 'blob' ? await response.blob() : await this.parseResponseBody(response)
    } finally {
      auth.assertSession(session)
    }

    if (!response.ok) {
      const errorBody = body
      const errorMessage =
        (typeof errorBody === 'object' &&
        errorBody &&
        'error' in errorBody &&
        typeof (errorBody as { error?: unknown }).error === 'string'
          ? (errorBody as { error: string }).error
          : typeof errorBody === 'object' &&
              errorBody &&
              'message' in errorBody &&
              typeof (errorBody as { message?: unknown }).message === 'string'
            ? (errorBody as { message: string }).message
            : typeof errorBody === 'string'
              ? errorBody
              : null) || `Request failed (${response.status})`

      throw new ApiError(errorMessage, response.status, errorBody)
    }

    return body
  }

  async requestCopilotDeviceCode(proxyUrl?: string): Promise<CopilotDeviceCodeResponse> {
    return this.request('/copilot/oauth/device/code', {
      method: 'POST',
      body: JSON.stringify({ proxyUrl: proxyUrl?.trim() || undefined })
    })
  }

  async pollCopilotAccessToken(deviceCode: string, proxyUrl?: string): Promise<CopilotTokenResponse> {
    return this.request('/copilot/oauth/token', {
      method: 'POST',
      body: JSON.stringify({ deviceCode, proxyUrl: proxyUrl?.trim() || undefined })
    })
  }

  async verifyCopilotAccessToken(accessToken: string, proxyUrl?: string): Promise<CopilotUserResponse> {
    return this.request('/copilot/oauth/verify', {
      method: 'POST',
      body: JSON.stringify({ accessToken, proxyUrl: proxyUrl?.trim() || undefined })
    })
  }

  async diagnoseCopilotChannel(channelId: number, accessToken?: string): Promise<Record<string, unknown>> {
    return this.request(`/responses/channels/${channelId}/copilot/diagnose`, {
      method: 'POST',
      body: JSON.stringify({ accessToken })
    })
  }

  async getChannels(type: ChannelKind = 'messages'): Promise<ChannelsResponse> {
    return this.request(`/${type}/channels`)
  }

  async getSubagentRouting(type: TextChannelKind): Promise<SubagentRoutingView> {
    return this.request(`/${type}/channels/subagent-routing`)
  }

  async getProtocolChannelModels(
    type: TextChannelKind,
    id: number,
    request: ChannelModelsRequest
  ): Promise<ModelsResponse> {
    return this.request(`/${type}/channels/${id}/models`, {
      method: 'POST',
      body: JSON.stringify(request)
    })
  }

  async updateSubagentRouting(
    type: TextChannelKind,
    revision: string,
    policy: SubagentRoutingView['policy']
  ): Promise<SubagentRoutingView> {
    return this.request(`/${type}/channels/subagent-routing`, {
      method: 'PUT',
      body: JSON.stringify({ revision, policy })
    })
  }

  async addChannel(type: ChannelKind, channel: Omit<Channel, 'index' | 'latency' | 'status'>): Promise<void> {
    await this.request(`/${type}/channels`, {
      method: 'POST',
      body: JSON.stringify(channel)
    })
  }

  async updateChannel(
    type: ChannelKind,
    id: number,
    channel: Partial<Channel>,
    expectedChannelUid?: string
  ): Promise<void> {
    await this.request(withChannelIdentity(`/${type}/channels/${id}`, expectedChannelUid), {
      method: 'PUT',
      body: JSON.stringify(channel)
    })
  }

  async deleteChannel(type: ChannelKind, id: number, expectedChannelUid: string): Promise<void> {
    if (!expectedChannelUid?.trim()) throw new Error(this.t('toast.sourceChannelMissing'))
    const query = new URLSearchParams({ expectedChannelUid })
    await this.request(`/${type}/channels/${id}?${query}`, { method: 'DELETE' })
  }

  async addChannelApiKey(
    type: ChannelKind,
    channelId: number,
    apiKey: string,
    expectedChannelUid?: string
  ): Promise<void> {
    await this.request(withChannelIdentity(`/${type}/channels/${channelId}/keys`, expectedChannelUid), {
      method: 'POST',
      body: JSON.stringify({ apiKey })
    })
  }

  async removeChannelApiKey(
    type: ChannelKind,
    channelId: number,
    apiKey: string,
    expectedChannelUid?: string
  ): Promise<void> {
    await this.request(
      withChannelIdentity(`/${type}/channels/${channelId}/keys/${encodeURIComponent(apiKey)}`, expectedChannelUid),
      {
        method: 'DELETE'
      }
    )
  }

  async restoreChannelApiKey(
    type: ChannelKind,
    channelId: number,
    apiKey: string,
    expectedChannelUid?: string
  ): Promise<void> {
    await this.request(withChannelIdentity(`/${type}/channels/${channelId}/keys/restore`, expectedChannelUid), {
      method: 'POST',
      body: JSON.stringify({ apiKey })
    })
  }

  async restoreChannelApiKeyModel(
    type: ChannelKind,
    channelId: number,
    apiKey: string,
    model: string,
    expectedChannelUid?: string
  ): Promise<void> {
    await this.request(withChannelIdentity(`/${type}/channels/${channelId}/keys/restore-model`, expectedChannelUid), {
      method: 'POST',
      body: JSON.stringify({ apiKey, model })
    })
  }

  async moveChannelApiKey(
    type: ChannelKind,
    channelId: number,
    apiKey: string,
    position: 'top' | 'bottom',
    expectedChannelUid?: string
  ): Promise<void> {
    await this.request(
      withChannelIdentity(
        `/${type}/channels/${channelId}/keys/${encodeURIComponent(apiKey)}/${position}`,
        expectedChannelUid
      ),
      {
        method: 'POST'
      }
    )
  }

  async setApiKeySuspended(
    channelType: 'messages' | 'chat' | 'responses' | 'gemini' | 'images' | 'vectors',
    channelId: number,
    apiKey: string,
    suspended: boolean,
    expectedChannelUid?: string
  ): Promise<void> {
    const action = suspended ? 'suspend' : 'resume'
    await this.request(
      withChannelIdentity(`/${channelType}/channels/${channelId}/keys/${action}`, expectedChannelUid),
      {
        method: 'POST',
        body: JSON.stringify({ apiKey })
      }
    )
  }

  async updateGroupModelRestriction(
    channelType: 'messages' | 'chat' | 'responses' | 'gemini' | 'images' | 'vectors',
    channelId: number,
    apiKey: string,
    quotaGroup: string,
    model: string,
    disabled: boolean,
    expectedChannelUid?: string
  ): Promise<GroupModelMutationResponse> {
    const action = disabled ? 'disable' : 'restore'
    return this.request(
      withChannelIdentity(`/${channelType}/channels/${channelId}/keys/group-model/${action}`, expectedChannelUid),
      {
        method: 'POST',
        body: JSON.stringify({ apiKey, quotaGroup, model })
      }
    )
  }

  async pingChannel(type: ChannelKind, id: number): Promise<PingResult> {
    return this.request(`/${type}/ping/${id}`)
  }

  async pingAllChannels(type: ChannelKind): Promise<ChannelPingRow[]> {
    return normalizeChannelPings(await this.request(`/${type}/ping`))
  }

  async getChannelModels(id: number, request: ChannelModelsRequest): Promise<ModelsResponse> {
    return this.request(`/messages/channels/${id}/models`, {
      method: 'POST',
      body: JSON.stringify(request)
    })
  }

  async updateChannelModelMapping(
    id: number,
    sourcePattern: string,
    targetModel: string,
    reasoning: string,
    expectedChannelUid?: string
  ): Promise<void> {
    await this.request(withChannelIdentity(`/messages/channels/${id}/mappings`, expectedChannelUid), {
      method: 'PUT',
      body: JSON.stringify({ source_pattern: sourcePattern, target_model: targetModel, reasoning })
    })
  }

  // ============== 兼容性诊断 API ==============

  async diagnoseChannelCompat(
    type: 'messages' | 'chat' | 'gemini' | 'responses',
    id: number
  ): Promise<CompatDiagnoseResult> {
    return this.request(`/${type}/channels/${id}/compat-diagnose`, { method: 'POST', body: '{}' })
  }

  async discoverChannelConfig(request: ChannelDiscoveryRequest): Promise<ChannelDiscoveryResponse> {
    return this.request('/channel-discovery', {
      method: 'POST',
      body: JSON.stringify(request)
    })
  }

  // ============== 能力测试 API ==============

  async startChannelCapabilityTest(
    type: 'messages' | 'chat' | 'gemini' | 'responses',
    id: number,
    options: StartCapabilityTestOptions = {}
  ): Promise<CapabilityTestJobStartResponse> {
    const body: {
      targetProtocols: string[]
      timeout: number
      previousJobId?: string
      rpm?: number
      sourceTab?: string
      models?: string[]
      reasoningEffort?: string
      force?: boolean
    } = {
      targetProtocols: options.targetProtocols?.length
        ? options.targetProtocols
        : ['messages', 'responses', 'chat', 'gemini'],
      timeout: 10000,
      rpm: options.rpm
    }
    if (options.previousJobId) {
      body.previousJobId = options.previousJobId
    }
    if (options.sourceTab) {
      body.sourceTab = options.sourceTab
    }
    if (options.models?.length) {
      body.models = options.models
    }
    if (options.reasoningEffort) {
      body.reasoningEffort = options.reasoningEffort
    }
    if (options.force) {
      body.force = true
    }
    return this.request(`/${type}/channels/${id}/capability-test`, {
      method: 'POST',
      body: JSON.stringify(body)
    })
  }

  async getChannelCapabilitySnapshot(
    type: 'messages' | 'chat' | 'gemini' | 'responses',
    id: number,
    sourceTab?: string
  ): Promise<CapabilitySnapshot> {
    const url = sourceTab
      ? `/${type}/channels/${id}/capability-snapshot?sourceTab=${sourceTab}`
      : `/${type}/channels/${id}/capability-snapshot`
    return this.request(url)
  }

  async getChannelCapabilityTestStatus(
    type: 'messages' | 'chat' | 'gemini' | 'responses',
    id: number,
    jobId: string
  ): Promise<CapabilityTestJob> {
    return this.request(`/${type}/channels/${id}/capability-test/${jobId}`)
  }

  async cancelCapabilityTest(
    type: 'messages' | 'chat' | 'gemini' | 'responses',
    id: number,
    jobId: string
  ): Promise<void> {
    await this.request(`/${type}/channels/${id}/capability-test/${jobId}`, {
      method: 'DELETE'
    })
  }

  async retryCapabilityTestModel(
    type: 'messages' | 'chat' | 'gemini' | 'responses',
    id: number,
    jobId: string,
    protocol: string,
    model: string
  ): Promise<void> {
    await this.request(`/${type}/channels/${id}/capability-test/${jobId}/retry`, {
      method: 'POST',
      body: JSON.stringify({ protocol, model })
    })
  }

  async testChannelCapability(
    type: 'messages' | 'chat' | 'gemini' | 'responses',
    id: number
  ): Promise<CapabilityTestResult> {
    return this.request(`/${type}/channels/${id}/capability-test`, {
      method: 'POST',
      body: JSON.stringify({
        targetProtocols: ['messages', 'responses', 'chat', 'gemini'],
        timeout: 10000
      })
    })
  }

  // ============== Responses 渠道管理 API ==============

  async getResponsesChannelModels(id: number, request: ChannelModelsRequest): Promise<ModelsResponse> {
    return this.request(`/responses/channels/${id}/models`, {
      method: 'POST',
      body: JSON.stringify(request)
    })
  }

  async updateResponsesChannelModelMapping(
    id: number,
    sourcePattern: string,
    targetModel: string,
    reasoning: string,
    expectedChannelUid?: string
  ): Promise<void> {
    await this.request(withChannelIdentity(`/responses/channels/${id}/mappings`, expectedChannelUid), {
      method: 'PUT',
      body: JSON.stringify({ source_pattern: sourcePattern, target_model: targetModel, reasoning })
    })
  }

  // ============== 多渠道调度 API ==============

  // 重新排序渠道优先级；channelUids 与 order 逐项对应，任一渠道缺 UID 时整体省略（旧网关按下标排序）
  async reorderChannels(type: ChannelKind, order: number[], channelUids?: Array<string | undefined>): Promise<void> {
    const uids =
      channelUids && channelUids.length === order.length && channelUids.every(uid => !!uid)
        ? (channelUids as string[])
        : undefined
    await this.request(`/${type}/channels/reorder`, {
      method: 'POST',
      body: JSON.stringify(uids ? { order, channelUids: uids } : { order })
    })
  }

  // 设置渠道状态
  async setChannelStatus(
    type: ChannelKind,
    channelId: number,
    status: ChannelStatus,
    expectedChannelUid?: string
  ): Promise<void> {
    await this.request(withChannelIdentity(`/${type}/channels/${channelId}/status`, expectedChannelUid), {
      method: 'PATCH',
      body: JSON.stringify({ status })
    })
  }

  // 恢复渠道：重置熔断指标，恢复余额/配额等可自动恢复原因及 authentication_error 被拉黑的 Key
  async resumeChannel(
    type: ChannelKind,
    channelId: number,
    expectedChannelUid?: string
  ): Promise<ResumeChannelResponse> {
    return this.request(withChannelIdentity(`/${type}/channels/${channelId}/resume`, expectedChannelUid), {
      method: 'POST'
    })
  }

  // 获取渠道指标
  async getChannelMetrics(type: ChannelKind): Promise<ChannelMetrics[]> {
    return this.request(`/${type}/channels/metrics`)
  }

  // 获取调度器统计信息
  async getSchedulerStats(type: ChannelKind = 'messages'): Promise<SchedulerStatsResponse> {
    // All managed channel groups share the scheduler stats endpoint via ?type=.
    const query = type !== 'messages' ? `?type=${type}` : ''
    return this.request(`/messages/channels/scheduler/stats${query}`)
  }

  // 获取渠道仪表盘数据（合并 channels + metrics + stats）
  async getChannelDashboard(type: ChannelKind = 'messages'): Promise<ChannelDashboardResponse> {
    const query = type !== 'messages' ? `?type=${type}` : ''
    return this.request(`/messages/channels/dashboard${query}`)
  }

  // 设置渠道促销期
  async setChannelPromotion(
    type: ChannelKind,
    channelId: number,
    durationSeconds: number,
    expectedChannelUid?: string
  ): Promise<void> {
    await this.request(withChannelIdentity(`/${type}/channels/${channelId}/promotion`, expectedChannelUid), {
      method: 'POST',
      body: JSON.stringify({ duration: durationSeconds })
    })
  }

  // ============== Fuzzy 模式 API ==============

  // 获取 Fuzzy 模式状态
  async getFuzzyMode(): Promise<{ fuzzyModeEnabled: boolean }> {
    return this.request('/settings/fuzzy-mode')
  }

  // 设置 Fuzzy 模式状态
  async setFuzzyMode(enabled: boolean): Promise<void> {
    await this.request('/settings/fuzzy-mode', {
      method: 'PUT',
      body: JSON.stringify({ enabled })
    })
  }

  // ============== 熔断器配置 API ==============

  // 获取熔断器运行时配置
  async getCircuitBreaker(): Promise<{
    windowSize: number
    failureThreshold: number
    consecutiveFailuresThreshold: number
    requestTimeoutMs: number
    responseHeaderTimeoutMs: number
    streamFirstContentTimeoutMs: number
    streamInactivityTimeoutMs: number
    streamToolCallIdleTimeoutMs: number
  }> {
    return this.request('/settings/circuit-breaker')
  }

  // 更新熔断器运行时配置（partial update）
  async setCircuitBreaker(params: {
    windowSize?: number
    failureThreshold?: number
    consecutiveFailuresThreshold?: number
    requestTimeoutMs?: number
    responseHeaderTimeoutMs?: number
    streamFirstContentTimeoutMs?: number
    streamInactivityTimeoutMs?: number
    streamToolCallIdleTimeoutMs?: number
  }): Promise<unknown> {
    return this.request('/settings/circuit-breaker', {
      method: 'PUT',
      body: JSON.stringify(params)
    })
  }

  // ============== 历史指标 API ==============

  // 获取 Messages 渠道历史指标（用于时间序列图表）
  async getChannelMetricsHistory(duration: string = '24h', interval?: string): Promise<MetricsHistoryResponse[]> {
    return this.request(`/messages/channels/metrics/history?${this.historyQuery(duration, interval)}`)
  }

  // 获取 Responses 渠道历史指标
  async getResponsesChannelMetricsHistory(
    duration: string = '24h',
    interval?: string
  ): Promise<MetricsHistoryResponse[]> {
    return this.request(`/responses/channels/metrics/history?${this.historyQuery(duration, interval)}`)
  }

  // ============== Key 级别历史指标 API ==============

  // 获取 Messages 渠道 Key 级别历史指标（用于 Key 趋势图表）
  async getChannelKeyMetricsHistory(
    channelId: number,
    duration: string = '6h',
    interval?: string
  ): Promise<ChannelKeyMetricsHistoryResponse> {
    return this.request(`/messages/channels/${channelId}/keys/metrics/history?${this.historyQuery(duration, interval)}`)
  }

  // 获取 Responses 渠道 Key 级别历史指标
  async getResponsesChannelKeyMetricsHistory(
    channelId: number,
    duration: string = '6h',
    interval?: string
  ): Promise<ChannelKeyMetricsHistoryResponse> {
    return this.request(
      `/responses/channels/${channelId}/keys/metrics/history?${this.historyQuery(duration, interval)}`
    )
  }

  // ============== 全局统计 API ==============

  // 获取 Messages 全局统计历史
  async getMessagesGlobalStats(duration: string = '24h', interval?: string): Promise<GlobalStatsHistoryResponse> {
    return this.request(`/messages/global/stats/history?${this.historyQuery(duration, interval)}`)
  }

  // 获取 Responses 全局统计历史
  async getResponsesGlobalStats(duration: string = '24h', interval?: string): Promise<GlobalStatsHistoryResponse> {
    return this.request(`/responses/global/stats/history?${this.historyQuery(duration, interval)}`)
  }
  // ============== 模型统计 API ==============

  async getModelStatsHistory(
    type: 'messages' | 'responses' | 'gemini' | 'chat' | 'images' | 'vectors',
    duration: string = '24h'
  ): Promise<ModelStatsHistoryResponse> {
    return this.request(`/${type}/models/stats/history?duration=${duration}`)
  }

  // ============== 渠道日志 API ==============

  async getChannelLogs(
    type: 'messages' | 'responses' | 'gemini' | 'chat' | 'images' | 'vectors',
    channelId: number
  ): Promise<ChannelLogsResponse> {
    return this.request(`/${type}/channels/${channelId}/logs`)
  }

  // ============== Chat 渠道管理 API ==============

  // ============== Chat 历史指标 API ==============

  async getChatChannelMetricsHistory(duration: string = '24h', interval?: string): Promise<MetricsHistoryResponse[]> {
    return this.request(`/chat/channels/metrics/history?${this.historyQuery(duration, interval)}`)
  }

  async getChatChannelKeyMetricsHistory(
    channelId: number,
    duration: string = '6h',
    interval?: string
  ): Promise<ChannelKeyMetricsHistoryResponse> {
    return this.request(`/chat/channels/${channelId}/keys/metrics/history?${this.historyQuery(duration, interval)}`)
  }

  async getChatGlobalStats(duration: string = '24h', interval?: string): Promise<GlobalStatsHistoryResponse> {
    return this.request(`/chat/global/stats/history?${this.historyQuery(duration, interval)}`)
  }

  async getChatChannelModels(id: number, request: ChannelModelsRequest): Promise<ModelsResponse> {
    return this.request(`/chat/channels/${id}/models`, {
      method: 'POST',
      body: JSON.stringify(request)
    })
  }

  async updateChatChannelModelMapping(
    id: number,
    sourcePattern: string,
    targetModel: string,
    reasoning: string
  ): Promise<void> {
    await this.request(`/chat/channels/${id}/mappings`, {
      method: 'PUT',
      body: JSON.stringify({ source_pattern: sourcePattern, target_model: targetModel, reasoning })
    })
  }

  // ============== Images 渠道管理 API ==============

  async getImagesChannelMetricsHistory(duration: string = '24h', interval?: string): Promise<MetricsHistoryResponse[]> {
    return this.request(`/images/channels/metrics/history?${this.historyQuery(duration, interval)}`)
  }

  async getImagesChannelKeyMetricsHistory(
    channelId: number,
    duration: string = '6h',
    interval?: string
  ): Promise<ChannelKeyMetricsHistoryResponse> {
    return this.request(`/images/channels/${channelId}/keys/metrics/history?${this.historyQuery(duration, interval)}`)
  }

  async getImagesGlobalStats(duration: string = '24h', interval?: string): Promise<GlobalStatsHistoryResponse> {
    return this.request(`/images/global/stats/history?${this.historyQuery(duration, interval)}`)
  }

  async getImagesChannelModels(id: number, request: ChannelModelsRequest): Promise<ModelsResponse> {
    return this.request(`/images/channels/${id}/models`, {
      method: 'POST',
      body: JSON.stringify(request)
    })
  }

  async updateImagesChannelModelMapping(
    id: number,
    sourcePattern: string,
    targetModel: string,
    reasoning: string
  ): Promise<void> {
    await this.request(`/images/channels/${id}/mappings`, {
      method: 'PUT',
      body: JSON.stringify({ source_pattern: sourcePattern, target_model: targetModel, reasoning })
    })
  }

  // ============== Vectors 渠道管理 API ==============

  async getVectorsChannelMetricsHistory(
    duration: string = '24h',
    interval?: string
  ): Promise<MetricsHistoryResponse[]> {
    return this.request(`/vectors/channels/metrics/history?${this.historyQuery(duration, interval)}`)
  }

  async getVectorsChannelKeyMetricsHistory(
    channelId: number,
    duration: string = '6h',
    interval?: string
  ): Promise<ChannelKeyMetricsHistoryResponse> {
    return this.request(`/vectors/channels/${channelId}/keys/metrics/history?${this.historyQuery(duration, interval)}`)
  }

  async getVectorsGlobalStats(duration: string = '24h', interval?: string): Promise<GlobalStatsHistoryResponse> {
    return this.request(`/vectors/global/stats/history?${this.historyQuery(duration, interval)}`)
  }

  async getVectorsChannelModels(id: number, request: ChannelModelsRequest): Promise<ModelsResponse> {
    return this.request(`/vectors/channels/${id}/models`, {
      method: 'POST',
      body: JSON.stringify(request)
    })
  }

  async updateVectorsChannelModelMapping(
    id: number,
    sourcePattern: string,
    targetModel: string,
    reasoning: string
  ): Promise<void> {
    await this.request(`/vectors/channels/${id}/mappings`, {
      method: 'PUT',
      body: JSON.stringify({ source_pattern: sourcePattern, target_model: targetModel, reasoning })
    })
  }

  // ============== Gemini 渠道管理 API ==============

  // ============== Gemini 历史指标 API ==============

  // 获取 Gemini 渠道历史指标
  async getGeminiChannelMetricsHistory(duration: string = '24h', interval?: string): Promise<MetricsHistoryResponse[]> {
    return this.request(`/gemini/channels/metrics/history?${this.historyQuery(duration, interval)}`)
  }

  // 获取 Gemini 渠道 Key 级别历史指标
  async getGeminiChannelKeyMetricsHistory(
    channelId: number,
    duration: string = '6h',
    interval?: string
  ): Promise<ChannelKeyMetricsHistoryResponse> {
    return this.request(`/gemini/channels/${channelId}/keys/metrics/history?${this.historyQuery(duration, interval)}`)
  }

  // 获取 Gemini 全局统计历史
  async getGeminiGlobalStats(duration: string = '24h', interval?: string): Promise<GlobalStatsHistoryResponse> {
    return this.request(`/gemini/global/stats/history?${this.historyQuery(duration, interval)}`)
  }

  async getGeminiChannelModels(id: number, request: ChannelModelsRequest): Promise<ModelsResponse> {
    return this.request(`/gemini/channels/${id}/models`, {
      method: 'POST',
      body: JSON.stringify(request)
    })
  }

  async updateGeminiChannelModelMapping(
    id: number,
    sourcePattern: string,
    targetModel: string,
    reasoning: string
  ): Promise<void> {
    await this.request(`/gemini/channels/${id}/mappings`, {
      method: 'PUT',
      body: JSON.stringify({ source_pattern: sourcePattern, target_model: targetModel, reasoning })
    })
  }

  // ── 站点账号接入（new-api 家族）──────────────────────────────────────────

  async listSiteAccounts(): Promise<{ accounts: import('./api-types').SiteAccount[] }> {
    return this.request('/siteaccess/accounts')
  }

  async upsertSiteAccount(
    req: import('./api-types').SiteAccountUpsertRequest
  ): Promise<{ account: import('./api-types').SiteAccount }> {
    return this.request('/siteaccess/accounts', { method: 'POST', body: JSON.stringify(req) })
  }

  async inspectSiteAccount(
    req: import('./api-types').SiteAccountUpsertRequest
  ): Promise<import('./api-types').SiteAccountInspection> {
    return this.request('/siteaccess/accounts/inspect', { method: 'POST', body: JSON.stringify(req) })
  }

  async previewSiteProvision(
    account: import('./api-types').SiteAccountUpsertRequest,
    provision: import('./api-types').SiteProvisionRequest
  ): Promise<import('./api-types').SiteProvisionPreview> {
    return this.request('/siteaccess/accounts/provision-preview', {
      method: 'POST',
      body: JSON.stringify({ account, provision })
    })
  }

  async deleteSiteAccount(uid: string): Promise<void> {
    await this.request(`/siteaccess/accounts/${uid}`, { method: 'DELETE' })
  }

  async verifySiteAccount(uid: string): Promise<import('./api-types').SiteVerifyResponse> {
    return this.request(`/siteaccess/accounts/${uid}/verify`, { method: 'POST' })
  }

  async getSiteAccountGroups(uid: string): Promise<import('./api-types').SiteGroupsPreviewResponse> {
    return this.request(`/siteaccess/accounts/${uid}/groups`)
  }

  async getSiteAccountKeys(uid: string): Promise<{ keys: import('./api-types').SiteRemoteKey[] }> {
    return this.request(`/siteaccess/accounts/${uid}/keys`)
  }

  async provisionSiteAccount(
    uid: string,
    req: import('./api-types').SiteProvisionRequest,
    expectedPreview?: import('./api-types').SiteProvisionPreview
  ): Promise<import('./api-types').SiteProvisionResult> {
    return this.request(`/siteaccess/accounts/${uid}/provision`, {
      method: 'POST',
      body: JSON.stringify({ ...req, expectedPreview })
    })
  }

  async verifySiteRealRequest(
    uid: string,
    req: { protocol: string; group: string; model: string }
  ): Promise<import('./api-types').SiteVerifyRequestResponse> {
    return this.request(`/siteaccess/accounts/${uid}/verify-request`, { method: 'POST', body: JSON.stringify(req) })
  }

  async reconcileSiteAccount(uid: string): Promise<{ actions: import('./api-types').SiteReconcileAction[] }> {
    return this.request(`/siteaccess/accounts/${uid}/reconcile`, { method: 'POST' })
  }

  async getSiteAccountBalance(uid: string): Promise<import('./api-types').SiteBalanceResponse> {
    return this.request(`/siteaccess/accounts/${uid}/balance`)
  }

  async runSiteUsageAudit(
    uid: string,
    hours = 24
  ): Promise<{ report?: import('./api-types').SiteUsageAuditReport; error?: string }> {
    return this.request(`/siteaccess/accounts/${uid}/usage-audit?hours=${hours}`, { method: 'POST' })
  }

  async bindSiteKey(
    protocol: string,
    index: number,
    req: { accountUid: string; apiKey: string; group: string; remoteTokenId: number },
    expectedChannelUid?: string
  ): Promise<void> {
    await this.request(
      withChannelIdentity(`/siteaccess/channels/${protocol}/${index}/key-binding`, expectedChannelUid),
      { method: 'PUT', body: JSON.stringify(req) }
    )
  }

  async unbindSiteKey(protocol: string, index: number, apiKey: string, expectedChannelUid?: string): Promise<void> {
    await this.request(
      withChannelIdentity(`/siteaccess/channels/${protocol}/${index}/key-unbinding`, expectedChannelUid),
      { method: 'POST', body: JSON.stringify({ apiKey }) }
    )
  }

  async copySiteChannelGroup(
    protocol: string,
    index: number,
    req: { accountUid: string; apiKey: string; group: string; remoteTokenId: number },
    expectedChannelUid?: string
  ): Promise<import('./api-types').SiteChannelGroupCopyResult> {
    return this.request(
      withChannelIdentity(`/siteaccess/channels/${protocol}/${index}/group-copy`, expectedChannelUid),
      { method: 'POST', body: JSON.stringify(req) }
    )
  }
}

export const api = new ApiService()
export default api
