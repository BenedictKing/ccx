// @vitest-environment jsdom
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  API_BASE,
  ApiError,
  api,
  channelKindFromRoute,
  isChannelIdentityConflict,
  type Channel,
  type ChannelKind
} from './api'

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
    expect(fetchMock.mock.calls.map(([url, init]) => [url, init?.method ?? 'GET', init?.body])).toEqual([
      [`${base}/metrics`, 'GET', undefined],
      [`${API_BASE}/messages/channels/scheduler/stats${query}`, 'GET', undefined],
      [`${base}/reorder`, 'POST', '{"order":[3,1,2]}'],
      [`${base}/7/status`, 'PATCH', '{"status":"active"}'],
      [`${base}/7/resume`, 'POST', undefined],
      [`${base}/7/promotion`, 'POST', '{"duration":300}']
    ])
  })

  it.each(protocols)('%s Key 管理调用保留 URL、HTTP 方法、编码和请求体', async type => {
    const apiKey = 'sk/a+b?c%'
    for (let i = 0; i < 6; i++) fetchMock.mockResolvedValueOnce(Response.json({}))
    await api.addChannelApiKey(type, 7, apiKey)
    await api.removeChannelApiKey(type, 7, apiKey)
    await api.restoreChannelApiKey(type, 7, apiKey)
    await api.restoreChannelApiKeyModel(type, 7, apiKey, 'model/A')
    await api.moveChannelApiKey(type, 7, apiKey, 'top')
    await api.moveChannelApiKey(type, 7, apiKey, 'bottom')

    const base = `${API_BASE}/${type}/channels/7/keys`
    const encodedKey = encodeURIComponent(apiKey)
    expect(fetchMock.mock.calls.map(([url, init]) => [url, init?.method ?? 'GET', init?.body])).toEqual([
      [base, 'POST', JSON.stringify({ apiKey })],
      [`${base}/${encodedKey}`, 'DELETE', undefined],
      [`${base}/restore`, 'POST', JSON.stringify({ apiKey })],
      [`${base}/restore-model`, 'POST', JSON.stringify({ apiKey, model: 'model/A' })],
      [`${base}/${encodedKey}/top`, 'POST', undefined],
      [`${base}/${encodedKey}/bottom`, 'POST', undefined]
    ])
  })

  it.each(protocols)('单渠道与批量延迟请求使用 %s 路由', async type => {
    const single = { channelUid: 'measured', success: true, latency: 1, status: 'ok' }
    const batch = [{ id: 7, name: 'channel', channelUid: 'measured', latency: 2, status: 'error' }]
    const payload =
      type === 'messages' || type === 'responses'
        ? batch
        : {
            channels: [{ index: 7, name: 'channel', channelUid: 'measured', latency: 2, success: false }]
          }
    fetchMock.mockResolvedValueOnce(Response.json(single)).mockResolvedValueOnce(Response.json(payload))
    expect(await api.pingChannel(type, 7)).toEqual(single)
    expect(await api.pingAllChannels(type)).toEqual(batch)
    expect(fetchMock.mock.calls.map(([url, init]) => [url, init?.method ?? 'GET'])).toEqual([
      [`${API_BASE}/${type}/ping/7`, 'GET'],
      [`${API_BASE}/${type}/ping`, 'GET']
    ])
  })

  it.each(protocols)('%s 共用渠道 CRUD 请求且保留 UID 守卫', async type => {
    const channels = [{ index: 4, name: 'existing', channelUid: 'source' }]
    for (const response of [{ channels }, {}, {}, {}]) fetchMock.mockResolvedValueOnce(Response.json(response))
    const channel = {
      name: 'created',
      serviceType: 'openai',
      baseUrl: 'https://example.test',
      apiKeys: ['secret']
    } satisfies Omit<Channel, 'index' | 'latency' | 'status'>
    const update = { name: 'updated', requestTimeoutMs: 12000 }
    const uid = 'channel /?&='

    expect(await api.getChannels(type)).toEqual({ channels })
    expect(await api.addChannel(type, channel)).toBeUndefined()
    expect(await api.updateChannel(type, 4, update)).toBeUndefined()
    expect(await api.deleteChannel(type, 4, uid)).toBeUndefined()

    expect(fetchMock.mock.calls.map(([url, init]) => [String(url), init?.method ?? 'GET', init?.body])).toEqual([
      [`${API_BASE}/${type}/channels`, 'GET', undefined],
      [`${API_BASE}/${type}/channels`, 'POST', JSON.stringify(channel)],
      [`${API_BASE}/${type}/channels/4`, 'PUT', JSON.stringify(update)],
      [`${API_BASE}/${type}/channels/4?${new URLSearchParams({ expectedChannelUid: uid })}`, 'DELETE', undefined]
    ])
  })

  it.each(protocols)('%s 的按下标写接口都携带 expectedChannelUid，且带在原有查询参数之后', async type => {
    const uid = 'uid /?&='
    const query = new URLSearchParams({ expectedChannelUid: uid }).toString()
    for (let i = 0; i < 10; i++) fetchMock.mockResolvedValueOnce(Response.json({}))
    await api.updateChannel(type, 7, { name: 'renamed', baseApiKeys: ['a'] }, uid)
    await api.setChannelStatus(type, 7, 'active', uid)
    await api.setChannelPromotion(type, 7, 300, uid)
    await api.resumeChannel(type, 7, uid)
    await api.addChannelApiKey(type, 7, 'sk', uid)
    await api.removeChannelApiKey(type, 7, 'sk', uid)
    await api.setApiKeySuspended(type, 7, 'sk', true, uid)
    await api.setApiKeySuspended(type, 7, 'sk', false, uid)
    await api.restoreChannelApiKey(type, 7, 'sk', uid)
    await api.updateGroupModelRestriction(type, 7, 'sk', 'vip', 'm', true, uid)

    const base = `${API_BASE}/${type}/channels/7`
    expect(fetchMock.mock.calls.map(([url, init]) => [String(url), init?.method ?? 'GET'])).toEqual([
      [`${base}?${query}`, 'PUT'],
      [`${base}/status?${query}`, 'PATCH'],
      [`${base}/promotion?${query}`, 'POST'],
      [`${base}/resume?${query}`, 'POST'],
      [`${base}/keys?${query}`, 'POST'],
      [`${base}/keys/sk?${query}`, 'DELETE'],
      [`${base}/keys/suspend?${query}`, 'POST'],
      [`${base}/keys/resume?${query}`, 'POST'],
      [`${base}/keys/restore?${query}`, 'POST'],
      [`${base}/keys/group-model/disable?${query}`, 'POST']
    ])
    // 渠道更新请求体携带 Key 基线，UID 只出现在查询参数中。
    expect(fetchMock.mock.calls[0][1]?.body).toBe('{"name":"renamed","baseApiKeys":["a"]}')
  })

  it('省略 UID 时不附加身份参数（旧网关兼容）', async () => {
    for (let i = 0; i < 3; i++) fetchMock.mockResolvedValueOnce(Response.json({}))
    await api.updateChannel('messages', 7, { name: 'x' })
    await api.setChannelStatus('messages', 7, 'active')
    await api.restoreChannelApiKey('messages', 7, 'sk', '')
    expect(fetchMock.mock.calls.map(([url]) => String(url))).toEqual([
      `${API_BASE}/messages/channels/7`,
      `${API_BASE}/messages/channels/7/status`,
      `${API_BASE}/messages/channels/7/keys/restore`
    ])
  })

  it('排序身份与 order 逐项对应；长度不符或缺 UID 时整体省略', async () => {
    for (let i = 0; i < 3; i++) fetchMock.mockResolvedValueOnce(Response.json({}))
    await api.reorderChannels('messages', [1, 0], ['b', 'a'])
    await api.reorderChannels('messages', [1, 0], ['b'])
    await api.reorderChannels('messages', [1, 0], ['b', undefined])
    expect(fetchMock.mock.calls.map(([, init]) => init?.body)).toEqual([
      '{"order":[1,0],"channelUids":["b","a"]}',
      '{"order":[1,0]}',
      '{"order":[1,0]}'
    ])
  })

  it('只有 409 + CHANNEL_IDENTITY_CONFLICT 才识别为渠道身份冲突', async () => {
    fetchMock.mockResolvedValueOnce(
      Response.json({ error: '冲突', code: 'CHANNEL_IDENTITY_CONFLICT' }, { status: 409 })
    )
    const conflict = api.setChannelStatus('messages', 0, 'active')
    await expect(conflict).rejects.toMatchObject({ status: 409 })
    const conflictError = await conflict.catch((error: unknown) => error)
    expect(isChannelIdentityConflict(conflictError)).toBe(true)
    expect(isChannelIdentityConflict(new ApiError('其他', 409, { code: 'OTHER' }))).toBe(false)
    expect(isChannelIdentityConflict(new ApiError('其他', 500, { code: 'CHANNEL_IDENTITY_CONFLICT' }))).toBe(false)
    expect(isChannelIdentityConflict(new Error('network'))).toBe(false)
  })

  it('无参数 getChannels 保持 Messages 启动认证路径', async () => {
    fetchMock.mockResolvedValueOnce(Response.json({ channels: [] }))
    expect(await api.getChannels()).toEqual({ channels: [] })
    expect(fetchMock.mock.calls[0][0]).toBe(`${API_BASE}/messages/channels`)
  })

  it('不允许删除请求省略或传入空 UID', async () => {
    await expect(api.deleteChannel('messages', 4, '')).rejects.toThrow()
    expect(fetchMock).not.toHaveBeenCalled()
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
