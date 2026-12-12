// @vitest-environment jsdom
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api } from './api'

type HistoryCall = () => Promise<unknown>

const historyCalls: Array<[string, HistoryCall, string]> = [
  ['messages 全局统计', () => api.getMessagesGlobalStats('24h', '1h'), '/api/messages/global/stats/history'],
  ['messages 渠道指标', () => api.getChannelMetricsHistory('24h', '1h'), '/api/messages/channels/metrics/history'],
  [
    'messages Key 指标',
    () => api.getChannelKeyMetricsHistory(3, '24h', '1h'),
    '/api/messages/channels/3/keys/metrics/history'
  ],
  ['responses 全局统计', () => api.getResponsesGlobalStats('24h', '1h'), '/api/responses/global/stats/history'],
  [
    'responses 渠道指标',
    () => api.getResponsesChannelMetricsHistory('24h', '1h'),
    '/api/responses/channels/metrics/history'
  ],
  [
    'responses Key 指标',
    () => api.getResponsesChannelKeyMetricsHistory(3, '24h', '1h'),
    '/api/responses/channels/3/keys/metrics/history'
  ],
  ['chat 全局统计', () => api.getChatGlobalStats('24h', '1h'), '/api/chat/global/stats/history'],
  ['chat 渠道指标', () => api.getChatChannelMetricsHistory('24h', '1h'), '/api/chat/channels/metrics/history'],
  [
    'chat Key 指标',
    () => api.getChatChannelKeyMetricsHistory(3, '24h', '1h'),
    '/api/chat/channels/3/keys/metrics/history'
  ],
  ['images 全局统计', () => api.getImagesGlobalStats('24h', '1h'), '/api/images/global/stats/history'],
  ['images 渠道指标', () => api.getImagesChannelMetricsHistory('24h', '1h'), '/api/images/channels/metrics/history'],
  [
    'images Key 指标',
    () => api.getImagesChannelKeyMetricsHistory(3, '24h', '1h'),
    '/api/images/channels/3/keys/metrics/history'
  ],
  ['vectors 全局统计', () => api.getVectorsGlobalStats('24h', '1h'), '/api/vectors/global/stats/history'],
  ['vectors 渠道指标', () => api.getVectorsChannelMetricsHistory('24h', '1h'), '/api/vectors/channels/metrics/history'],
  [
    'vectors Key 指标',
    () => api.getVectorsChannelKeyMetricsHistory(3, '24h', '1h'),
    '/api/vectors/channels/3/keys/metrics/history'
  ],
  ['gemini 全局统计', () => api.getGeminiGlobalStats('24h', '1h'), '/api/gemini/global/stats/history'],
  ['gemini 渠道指标', () => api.getGeminiChannelMetricsHistory('24h', '1h'), '/api/gemini/channels/metrics/history'],
  [
    'gemini Key 指标',
    () => api.getGeminiChannelKeyMetricsHistory(3, '24h', '1h'),
    '/api/gemini/channels/3/keys/metrics/history'
  ]
]

const wire = vi.fn<typeof fetch>()

beforeEach(() => {
  setActivePinia(createPinia())
  vi.stubGlobal('fetch', wire.mockReset().mockResolvedValue(Response.json({ dataPoints: [] })))
})

afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

describe('趋势请求时区', () => {
  it.each(historyCalls)('%s 携带浏览器时区', async (_name, call, path) => {
    vi.spyOn(Intl.DateTimeFormat.prototype, 'resolvedOptions').mockReturnValue({
      ...new Intl.DateTimeFormat().resolvedOptions(),
      timeZone: 'Asia/Shanghai'
    })

    await call()

    const target = new URL(String(wire.mock.calls[0][0]), window.location.origin)
    expect(target.pathname).toBe(path)
    expect(target.search).toBe('?duration=24h&timezone=Asia%2FShanghai&interval=1h')
  })

  it('浏览器未提供时区时使用 UTC，并与用量报表口径一致', async () => {
    vi.spyOn(Intl.DateTimeFormat.prototype, 'resolvedOptions').mockReturnValue({
      ...new Intl.DateTimeFormat().resolvedOptions(),
      timeZone: ''
    })
    wire.mockResolvedValueOnce(Response.json({ dataPoints: [] })).mockResolvedValueOnce(new Response(new Blob(['csv'])))

    await api.getMessagesGlobalStats('24h')
    await api.downloadUsageReport('2026-12', 'messages:0', 'day')

    const history = new URL(String(wire.mock.calls[0][0]), window.location.origin)
    const report = new URL(String(wire.mock.calls[1][0]), window.location.origin)
    expect(history.searchParams.get('timezone')).toBe('UTC')
    expect(report.searchParams.get('timezone')).toBe('UTC')
  })
})
