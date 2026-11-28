// @vitest-environment jsdom
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { API_BASE, ApiError, api, channelKindFromRoute, type ChannelKind } from './api'

const protocols: ChannelKind[] = ['messages', 'chat', 'responses', 'gemini', 'images', 'vectors']
const fetchMock = vi.fn<typeof fetch>()

describe('渠道编排管理 API', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.stubGlobal('fetch', fetchMock.mockReset())
  })
  afterEach(() => vi.unstubAllGlobals())

  it.each(protocols)('保留 %s 的 URL、方法、请求体和响应', async type => {
    const result = { success: true, message: 'ok', restoredKeys: 2 }
    const metrics = [{ channelIndex: 7 }]
    const stats = { activeChannelCount: 2 }
    for (const response of [metrics, stats, {}, {}, result, {}]) {
      fetchMock.mockResolvedValueOnce(Response.json(response))
    }

    expect(await api.getChannelMetrics(type)).toEqual(metrics)
    expect(await api.getSchedulerStats(type)).toEqual(stats)
    expect(await api.reorderChannels(type, [3, 1, 2])).toBeUndefined()
    expect(await api.setChannelStatus(type, 7, 'active')).toBeUndefined()
    expect(await api.resumeChannel(type, 7)).toEqual(result)
    expect(await api.setChannelPromotion(type, 7, 300)).toBeUndefined()

    const base = `${API_BASE}/${type}/channels`
    const query = type === 'messages' ? '' : `?type=${type}`
    expect(fetchMock.mock.calls.map(([url, init]) => [
      url, init?.method ?? 'GET', init?.body
    ])).toEqual([
      [`${base}/metrics`, 'GET', undefined],
      [`${API_BASE}/messages/channels/scheduler/stats${query}`, 'GET', undefined],
      [`${base}/reorder`, 'POST', '{"order":[3,1,2]}'],
      [`${base}/7/status`, 'PATCH', '{"status":"active"}'],
      [`${base}/7/resume`, 'POST', undefined],
      [`${base}/7/promotion`, 'POST', '{"duration":300}'],
    ])
  })

  it('兼容未知路由的 Messages 回退', async () => {
    fetchMock.mockResolvedValueOnce(Response.json([]))
    await api.getChannelMetrics(channelKindFromRoute('unknown'))
    expect(fetchMock.mock.calls[0][0]).toBe(`${API_BASE}/messages/channels/metrics`)
  })

  it('恢复失败时保留状态码和后端错误', async () => {
    fetchMock.mockResolvedValueOnce(Response.json({ error: 'busy' }, { status: 409 }))
    const response = api.resumeChannel('images', 0)
    await expect(response).rejects.toBeInstanceOf(ApiError)
    await expect(response).rejects.toMatchObject({ status: 409, message: 'busy' })
  })
})
