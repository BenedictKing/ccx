import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { ManagedChannelType } from '@/utils/channel-type-api'
import type { useConsoleChannels } from './useConsoleChannels'

vi.mock('@/composables/useStatus', () => ({
  useStatus: () => ({ status: { value: { running: true, url: 'http://localhost' } } }),
}))
vi.mock('@bindings/github.com/BenedictKing/ccx/desktop/desktopservice', () => ({
  GetAdminAccessKey: async () => 'test-key',
}))

const protocols: ManagedChannelType[] = ['messages', 'responses', 'chat', 'gemini', 'images', 'vectors']
const fetchMock = vi.fn<typeof fetch>()
let store: ReturnType<typeof useConsoleChannels>
const row = (channelUid: string | undefined, index = 0) => ({ channelUid, index, name: 'same', serviceType: 'openai', baseUrl: '', apiKeys: [] })
const dashboard = (...channels: ReturnType<typeof row>[]) => ({ channels, stats: {}, metrics: [] })
const single = { success: true, latency: 12, status: 'healthy' }
const batch = [{ id: 0, name: 'same', latency: 0, status: 'healthy' }, { id: 3, name: 'same', latency: 15, status: 'error' }]

function reply(data: unknown) {
  fetchMock.mockResolvedValueOnce(Response.json(data))
}
function delayed() {
  let resolve!: (response: Response) => void
  fetchMock.mockReturnValueOnce(new Promise<Response>(done => { resolve = done }))
  return (data: unknown) => resolve(Response.json(data))
}
async function load(...rows: ReturnType<typeof row>[]) {
  reply(dashboard(...rows))
  await store.refreshChannels()
}

beforeEach(async () => {
  vi.resetModules()
  vi.stubGlobal('fetch', fetchMock.mockReset())
  store = (await import('./useConsoleChannels')).useConsoleChannels()
})
afterEach(() => vi.unstubAllGlobals())

describe('Desktop 渠道测速', () => {
  it.each(protocols)('%s 的单项和批量使用 GET，保留两种服务端格式的语义', async type => {
    store.activeTab.value = type
    await load(row('a'), row('b', 3))
    reply(single)
    expect(await store.pingChannel(0)).toEqual(single)
    reply(type === 'messages' || type === 'responses' ? batch : {
      channels: batch.map(({ id, name, latency, status }) => ({ index: id, name, latency, success: status === 'healthy' })),
    })
    await store.pingAllChannels()
    expect(fetchMock.mock.calls.slice(1).map(([url, init]) => [url, init?.method, init?.body])).toEqual([
      [`http://localhost/api/${type}/ping/0`, 'GET', undefined],
      [`http://localhost/api/${type}/ping`, 'GET', undefined],
    ])
    expect(store.currentChannelsData.value.channels.map(channel => channel.latency)).toEqual([0, null])
  })

  it('批量转换从 success 取状态，保留零延迟和空列表', async () => {
    const { getChannelTypeApi } = await import('@/utils/channel-type-api')
    const api = getChannelTypeApi('images')
    reply({ channels: batch.map(({ id, name, latency, status }) => ({ index: id, name, latency, success: status === 'healthy' })) })
    expect(await api.pingAll()).toEqual(batch)
    reply({ channels: [] })
    expect(await api.pingAll()).toEqual([])
  })

  it('首次测速共用正在读取的 dashboard，在渠道身份可用后发起请求', async () => {
    const finishDashboard = delayed()
    const refresh = store.readDashboard('messages')
    const nextPoll = store.readDashboard('messages')
    const ping = store.pingAllChannels()
    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1))
    reply(batch)
    finishDashboard(dashboard(row('a')))
    await Promise.all([refresh, nextPoll, ping])
    expect(fetchMock).toHaveBeenCalledTimes(2)
    expect(store.currentChannelsData.value.channels[0].latency).toBe(0)
  })

  it('新协议可先使用自己的首个 dashboard，离开前排队的测速失效', async () => {
    const finishOld = delayed()
    const old = store.pingAllChannels()
    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1))
    store.activeTab.value = 'chat'
    reply(dashboard(row('chat')))
    reply({ channels: [{ index: 0, name: 'same', latency: 44, success: true }] })
    await store.pingAllChannels()
    finishOld(dashboard(row('messages')))
    await old
    expect(fetchMock.mock.calls.map(([url]) => String(url).replace('http://localhost', ''))).toEqual([
      '/api/messages/channels/dashboard?type=messages', '/api/messages/channels/dashboard?type=chat', '/api/chat/ping',
    ])
    expect(store.currentChannelsData.value.channels[0].latency).toBe(44)
  })

  it('首次 dashboard 失败释放批量状态，成功重试后空列表也已就绪', async () => {
    fetchMock.mockResolvedValueOnce(Response.json({ error: 'offline' }, { status: 503 }))
    await expect(store.pingAllChannels()).rejects.toThrow('offline')
    expect(store.isPingingAll.value).toBe(false)
    reply(dashboard())
    await store.pingAllChannels()
    await store.pingAllChannels()
    expect(fetchMock).toHaveBeenCalledTimes(2)
  })

  it('离开控制台再返回同协议时丢弃旧的单渠道响应', async () => {
    const { setDesktopActiveTab } = await import('./useDesktopActivity')
    setDesktopActiveTab('dashboard')
    await load(row('a'))
    const finish = delayed()
    const work = store.pingChannel(0)
    setDesktopActiveTab('status')
    setDesktopActiveTab('dashboard')
    finish(single)
    expect(await work).toBeUndefined()
    expect(store.currentChannelsData.value.channels[0].latencyTestTime).toBeUndefined()
  })

  it.each(['single', 'batch'])('同页刷新替换同名同索引的 UID 时忽略迟到的 %s，保留可确认的渠道', async kind => {
    await load(row('a'), row('b', 3))
    const finishPing = delayed()
    const ping = kind === 'single' ? store.pingChannel(0) : store.pingAllChannels()
    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2))
    await load(row('replacement'), row('b', 3), { ...row('a', 4), name: 'renamed' })
    finishPing(kind === 'single' ? single : batch)
    await ping
    const [replacement, same, moved] = store.currentChannelsData.value.channels
    expect(moved.latencyTestTime).toBeUndefined()
    expect(replacement.latencyTestTime).toBeUndefined()
    if (kind === 'batch') expect(same.latency).toBeNull()
  })

  it('两次快照均唯一才回写，旧数据可按名称、服务类型和测速地址匹配', async () => {
    const legacy = { ...row(undefined, 5), name: 'legacy' }
    await load(row('duplicate', 0), row('duplicate', 1), row('collision', 2), row('gone', 3), row('conflict', 4), legacy)
    expect(await store.pingChannel(0)).toBeUndefined()
    expect(fetchMock).toHaveBeenCalledTimes(1)
    const finish = delayed()
    const work = store.pingAllChannels()
    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2))
    await load(row('duplicate', 0), row('new', 1), row('collision', 2), row('collision', 3), row('conflict', 4), { ...legacy })
    finish(['same', 'same', 'same', 'same', 'wrong', 'legacy'].map((name, id) => ({ id, name, latency: 7, status: 'ok' })))
    await work
    expect(store.currentChannelsData.value.channels.map(ch => ch.latency)).toEqual([undefined, undefined, undefined, undefined, undefined, 7])
  })

  it('单测业务失败和成功零毫秒分别记为 null 和 0，传输错误不产生测速记录', async () => {
    await load(row('a'))
    const channel = store.currentChannelsData.value.channels[0]
    fetchMock.mockRejectedValueOnce(new Error('offline'))
    await expect(store.pingChannel(0)).rejects.toMatchObject({ name: 'AdminApiError', status: 0 })
    expect(channel.latencyTestTime).toBeUndefined()
    reply({ success: false, status: 'error', latency: 0 })
    await store.pingChannel(0)
    expect(channel.latency).toBeNull()
    expect(channel.latencyTestTime).toEqual(expect.any(Number))
    reply({ success: true, status: 'healthy', latency: 0 })
    await store.pingChannel(0)
    expect(channel.latency).toBe(0)
  })

  it('切换协议后可立即批量测速，返回原协议也不接受上一次访问的结果', async () => {
    await load(row('a'))
    const finishOld = delayed()
    const old = store.pingAllChannels()
    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2))
    store.activeTab.value = 'images'
    await load(row('image'))
    expect(store.isPingingAll.value).toBe(false)
    store.activeTab.value = 'messages'
    const finishNew = delayed()
    const current = store.pingAllChannels()
    await store.pingAllChannels()
    finishOld(batch)
    await old
    expect(store.currentChannelsData.value.channels[0].latency).toBeUndefined()
    expect(store.isPingingAll.value).toBe(true)
    finishNew([{ ...batch[0], latency: 48 }])
    await current
    expect(store.currentChannelsData.value.channels[0].latency).toBe(48)
    expect(store.isPingingAll.value).toBe(false)
  })
})
