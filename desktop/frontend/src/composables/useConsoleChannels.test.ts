import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { ManagedChannelType } from '@/utils/channel-type-api'
import type { useConsoleChannels } from './useConsoleChannels'

vi.mock('@/composables/useStatus', () => ({
  useStatus: () => ({ status: { value: { running: true, url: 'http://localhost' } } })
}))
vi.mock('@bindings/github.com/BenedictKing/ccx/desktop/desktopservice', () => ({
  GetAdminAccessKey: async () => 'test-key'
}))

const protocols: ManagedChannelType[] = ['messages', 'responses', 'chat', 'gemini', 'images', 'vectors']
const fetchMock = vi.fn<typeof fetch>()
let store: ReturnType<typeof useConsoleChannels>
const row = (channelUid: string | undefined, index = 0) => ({
  channelUid,
  index,
  name: 'same',
  serviceType: 'openai',
  baseUrl: '',
  apiKeys: []
})
const dashboard = (...channels: ReturnType<typeof row>[]) => ({ channels, stats: {}, metrics: [] })
const single = { success: true, latency: 12, status: 'healthy' }
const batch = [
  { id: 0, name: 'same', latency: 0, status: 'healthy' },
  { id: 3, name: 'same', latency: 15, status: 'error' }
]

function reply(data: unknown) {
  fetchMock.mockResolvedValueOnce(Response.json(data))
}
function delayed() {
  let resolve!: (response: Response) => void
  fetchMock.mockReturnValueOnce(
    new Promise<Response>(done => {
      resolve = done
    })
  )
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

describe('Desktop 渠道写后刷新', () => {
  const draft = { name: 'created', serviceType: 'openai' as const, baseUrl: '', apiKeys: [] }
  const created = { ...row('new', 0), name: draft.name }
  const existing = { ...row('old', 1), name: 'existing' }

  it.each(['top', 'bottom'] as const)('快速添加以写后的列表和提交时的 %s 偏好放置渠道', async placement => {
    const { newChannelPlacement } = (await import('./useChannelPlacementPreference')).useChannelPlacementPreference()
    newChannelPlacement.value = placement
    const finishPoll = delayed()
    const poll = store.readDashboard('messages')
    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1))

    reply({})
    const save = store.saveChannel(draft, null, { isQuickAdd: true })
    newChannelPlacement.value = placement === 'top' ? 'bottom' : 'top'
    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2))
    reply(dashboard(created, existing))
    reply({})
    if (placement === 'top') reply({})
    reply(dashboard(created, existing))
    finishPoll(dashboard(existing))
    await Promise.all([poll, save])

    const writes = fetchMock.mock.calls.filter(([, init]) => init?.method === 'POST').slice(1)
    // 排序与促销都带渠道身份：新渠道刚创建，下标可能被并发写入挪动。
    expect(
      writes.map(([url, init]) => [
        new URL(String(url)).pathname + new URL(String(url)).search,
        JSON.parse(String(init?.body))
      ])
    ).toEqual(
      placement === 'top'
        ? [
            ['/api/messages/channels/reorder', { order: [0, 1], channelUids: ['new', 'old'] }],
            ['/api/messages/channels/0/promotion?expectedChannelUid=new', { duration: 300 }]
          ]
        : [['/api/messages/channels/reorder', { order: [1, 0], channelUids: ['old', 'new'] }]]
    )
    expect(store.currentChannelsData.value.channels.map(ch => ch.name)).toEqual(['created', 'existing'])
  })

  it.each(['delete', 'key'] as const)('%s 写入期间切页时，仅更新原协议缓存', async operation => {
    await load(row('old'))
    const finishWrite = delayed()
    const write = operation === 'delete' ? store.deleteChannel(0, 'old', 'messages') : store.addApiKey(0, 'new-key')
    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2))
    store.activeTab.value = 'chat'
    reply(dashboard(row('chat')))
    await store.readDashboard('chat')
    reply(dashboard())
    finishWrite({})
    await write

    expect(fetchMock.mock.calls.at(-1)?.[0]).toMatch(/type=messages$/)
    expect(store.activeTab.value).toBe('chat')
    expect(store.channelsByType.value.messages.channels).toEqual([])
    expect(store.currentChannelsData.value.channels[0].channelUid).toBe('chat')
  })

  it.each(['dashboard', 'duplicate', 'reorder', 'promotion'] as const)(
    '快速添加的 %s 阶段失败时保留已创建的结果并提示',
    async failure => {
      await load(created)
      const failedResponse = () => fetchMock.mockResolvedValueOnce(Response.json({ error: 'offline' }, { status: 503 }))
      reply({})
      if (failure === 'dashboard') failedResponse()
      else if (failure === 'duplicate') reply(dashboard(created, { ...created, index: 1, channelUid: 'another' }))
      else {
        reply(dashboard(created))
        if (failure === 'promotion') reply({})
        failedResponse()
        reply(dashboard(created))
      }
      const result = await store.saveChannel(draft, null, { isQuickAdd: true })
      expect(result.success).toBe(true)
      expect(store.incompletePlacement.value.messages).toBe('created')
      const writes = fetchMock.mock.calls.filter(([, init]) => init?.method === 'POST')
      expect(writes).toHaveLength(failure === 'promotion' ? 3 : failure === 'reorder' ? 2 : 1)
    }
  )
})

describe('Desktop 渠道写接口身份校验', () => {
  const lastWriteUrl = () => {
    const call = fetchMock.mock.calls.find(([, init]) => init?.method && init.method !== 'GET')
    return new URL(String(call?.[0]))
  }

  it.each([
    ['status', () => store.setChannelStatus(3, 'suspended'), '/api/messages/channels/3/status'],
    ['promotion', () => store.promoteChannel(3, 300), '/api/messages/channels/3/promotion'],
    ['add key', () => store.addApiKey(3, 'sk-new'), '/api/messages/channels/3/keys'],
    ['remove key', () => store.removeApiKey(3, 'sk-a'), '/api/messages/channels/3/keys/sk-a'],
    ['restore key', () => store.restoreApiKey(3, 'sk-a'), '/api/messages/channels/3/keys/restore'],
    ['key top', () => store.moveApiKeyToTop(3, 'sk-a'), '/api/messages/channels/3/keys/sk-a/top']
  ] as const)('%s 按下标附带当前列表中的渠道 UID', async (_name, write, path) => {
    await load(row('uid-0', 0), row('uid-3', 3))
    reply({})
    reply(dashboard(row('uid-0', 0), row('uid-3', 3)))
    await write()
    const url = lastWriteUrl()
    expect(url.pathname).toBe(path)
    expect(url.searchParams.get('expectedChannelUid')).toBe('uid-3')
  })

  it('旧网关渠道没有 UID 时省略身份参数，沿用按下标写入', async () => {
    await load(row(undefined, 0))
    reply({})
    reply(dashboard(row(undefined, 0)))
    await store.setChannelStatus(0, 'active')
    expect(lastWriteUrl().search).toBe('')
  })

  it('编辑保存使用打开时的渠道 UID，而不是保存时同下标的渠道', async () => {
    await load(row('replacement', 0))
    reply({})
    reply(dashboard(row('replacement', 0)))
    await store.saveChannel({ name: 'same', serviceType: 'openai', baseUrl: '', apiKeys: [] }, 0, {
      expectedChannelUid: 'original'
    })
    const url = lastWriteUrl()
    expect(url.pathname).toBe('/api/messages/channels/0')
    expect(url.searchParams.get('expectedChannelUid')).toBe('original')
  })

  it('编辑保存遇到身份冲突时刷新列表，按打开时的 UID 返回新下标', async () => {
    await load(row('original', 0))
    fetchMock.mockResolvedValueOnce(
      Response.json({ error: '渠道身份冲突', code: 'CHANNEL_IDENTITY_CONFLICT' }, { status: 409 })
    )
    reply(dashboard(row('other', 0), row('original', 1)))
    const result = await store.saveChannel({ name: 'same', serviceType: 'openai', baseUrl: '', apiKeys: [] }, 0, {
      expectedChannelUid: 'original'
    })

    expect(result).toEqual({ success: false, conflict: 'relocated', editingIndex: 1 })
    expect(store.currentChannelsData.value.channels.map(ch => ch.channelUid)).toEqual(['other', 'original'])
  })

  it('刷新后打开的渠道 UID 已不存在时返回已删除，由弹窗关闭并提示', async () => {
    await load(row('original', 0))
    fetchMock.mockResolvedValueOnce(
      Response.json({ error: '渠道身份冲突', code: 'CHANNEL_IDENTITY_CONFLICT' }, { status: 409 })
    )
    reply(dashboard(row('other', 0)))
    const result = await store.saveChannel({ name: 'same', serviceType: 'openai', baseUrl: '', apiKeys: [] }, 0, {
      expectedChannelUid: 'original'
    })

    expect(result).toEqual({ success: false, conflict: 'deleted' })
  })

  it('编辑保存遇到身份冲突且刷新失败时不使用旧列表重定位', async () => {
    await load(row('original', 0))
    fetchMock.mockResolvedValueOnce(
      Response.json({ error: '渠道身份冲突', code: 'CHANNEL_IDENTITY_CONFLICT' }, { status: 409 })
    )
    fetchMock.mockRejectedValueOnce(new Error('dashboard unavailable'))

    await expect(
      store.saveChannel({ name: 'same', serviceType: 'openai', baseUrl: '', apiKeys: [] }, 0, {
        expectedChannelUid: 'original'
      })
    ).rejects.toThrow('服务未运行或网络不可达，请检查后端是否已启动')
    expect(store.currentChannelsData.value.channels[0].channelUid).toBe('original')
  })

  it('没有打开时 UID 的身份冲突不做定位，避免把同为空的渠道当成原渠道', async () => {
    await load(row('original', 0))
    fetchMock.mockResolvedValueOnce(
      Response.json({ error: '渠道身份冲突', code: 'CHANNEL_IDENTITY_CONFLICT' }, { status: 409 })
    )
    reply(dashboard(row(undefined, 0)))
    const result = await store.saveChannel({ name: 'same', serviceType: 'openai', baseUrl: '', apiKeys: [] }, 0)
    expect(result).toEqual({ success: false, conflict: 'deleted' })
  })

  it('排序请求附带与 order 逐项对应的渠道 UID', async () => {
    await load(row('uid-0', 0), row('uid-1', 1))
    reply({})
    reply(dashboard(row('uid-0', 0), row('uid-1', 1)))
    await store.reorderChannels([1, 0])
    const call = fetchMock.mock.calls.find(([, init]) => init?.method === 'POST')
    expect(JSON.parse(String(call?.[1]?.body))).toEqual({ order: [1, 0], channelUids: ['uid-1', 'uid-0'] })
  })

  it('身份冲突时刷新列表并提示渠道列表已变化，不显示通用失败', async () => {
    await load(row('uid-0', 0))
    fetchMock.mockResolvedValueOnce(
      Response.json({ error: '渠道身份冲突', code: 'CHANNEL_IDENTITY_CONFLICT' }, { status: 409 })
    )
    reply(dashboard(row('uid-new', 0)))
    await expect(store.setChannelStatus(0, 'suspended')).rejects.toThrow('渠道列表已变化，已刷新，请重试')
    expect(store.currentChannelsData.value.channels[0].channelUid).toBe('uid-new')
  })

  it('非身份冲突的 409 原样抛出', async () => {
    await load(row('uid-0', 0))
    fetchMock.mockResolvedValueOnce(Response.json({ error: 'other conflict', code: 'OTHER' }, { status: 409 }))
    await expect(store.setChannelStatus(0, 'suspended')).rejects.not.toThrow('渠道列表已变化')
    expect(fetchMock).toHaveBeenCalledTimes(2)
  })
})

describe('Desktop 渠道测速', () => {
  it.each(protocols)('%s 的单项和批量使用 GET，保留两种服务端格式的语义', async type => {
    store.activeTab.value = type
    await load(row('a'), row('b', 3))
    reply(single)
    expect(await store.pingChannel(0)).toEqual(single)
    reply(
      type === 'messages' || type === 'responses'
        ? batch
        : {
            channels: batch.map(({ id, name, latency, status }) => ({
              index: id,
              name,
              latency,
              success: status === 'healthy'
            }))
          }
    )
    await store.pingAllChannels()
    expect(fetchMock.mock.calls.slice(1).map(([url, init]) => [url, init?.method, init?.body])).toEqual([
      [`http://localhost/api/${type}/ping/0`, 'GET', undefined],
      [`http://localhost/api/${type}/ping`, 'GET', undefined]
    ])
    expect(store.currentChannelsData.value.channels.map(channel => channel.latency)).toEqual([0, null])
  })

  it('批量转换从 success 取状态，保留零延迟和空列表', async () => {
    const { getChannelTypeApi } = await import('@/utils/channel-type-api')
    const api = getChannelTypeApi('images')
    reply({
      channels: batch.map(({ id, name, latency, status }) => ({
        index: id,
        name,
        latency,
        success: status === 'healthy'
      }))
    })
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
      '/api/messages/channels/dashboard?type=messages',
      '/api/messages/channels/dashboard?type=chat',
      '/api/chat/ping'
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
    await load(
      row('duplicate', 0),
      row('duplicate', 1),
      row('collision', 2),
      row('gone', 3),
      row('conflict', 4),
      legacy
    )
    expect(await store.pingChannel(0)).toBeUndefined()
    expect(fetchMock).toHaveBeenCalledTimes(1)
    const finish = delayed()
    const work = store.pingAllChannels()
    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2))
    await load(row('duplicate', 0), row('new', 1), row('collision', 2), row('collision', 3), row('conflict', 4), {
      ...legacy
    })
    finish(
      ['same', 'same', 'same', 'same', 'wrong', 'legacy'].map((name, id) => ({ id, name, latency: 7, status: 'ok' }))
    )
    await work
    expect(store.currentChannelsData.value.channels.map(ch => ch.latency)).toEqual([
      undefined,
      undefined,
      undefined,
      undefined,
      undefined,
      7
    ])
  })

  it.each(['single', 'batch'])('%s 以服务端 UID 核对目标，旧响应不得跨索引继承', async kind => {
    store.activeTab.value = 'images'
    const measure = () => (kind === 'single' ? store.pingChannel(0) : store.pingAllChannels())
    const payload = (channelUid?: string, name = 'same') =>
      kind === 'single'
        ? { ...single, channelUid }
        : {
            channels: [{ index: 0, name, latency: single.latency, success: true, channelUid }]
          }
    const latencies = () => store.currentChannelsData.value.channels.map(ch => ch.latency)
    await load(row('a'))
    reply(payload('b'))
    await measure()
    expect(latencies()).toEqual([undefined])

    const finish = delayed()
    const work = measure()
    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(3))
    await load(row('b'), { ...row('a', 1), name: '改名' })
    finish(payload('a', '改名'))
    await work
    expect(latencies()).toEqual([undefined, 12])
    await load(row('a'), row('b', 1))
    expect(latencies()).toEqual([12, undefined])

    reply(payload())
    await measure()
    await load(row('a'), row('b', 1))
    expect(latencies()).toEqual([12, undefined])
    await load(row('b'), row('a', 1))
    expect(latencies()).toEqual([undefined, undefined])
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

describe('Desktop 渠道列表加载状态', () => {
  it('首次加载失败记录错误，重试成功后进入就绪', async () => {
    fetchMock.mockResolvedValueOnce(Response.json({ error: 'offline' }, { status: 503 }))
    await store.refreshChannels()
    expect(store.listStatusByType.value.messages).toEqual({ loaded: false, error: 'offline' })

    await load(row('a'))
    expect(store.listStatusByType.value.messages).toEqual({ loaded: true, error: '' })
    expect(store.refreshError.value).toBe('')
  })

  it('后台刷新失败保留已加载的列表，只记录刷新错误', async () => {
    await load(row('a'))
    fetchMock.mockResolvedValueOnce(Response.json({ error: 'offline' }, { status: 503 }))
    await store.refreshChannels()

    expect(store.listStatusByType.value.messages).toEqual({ loaded: true, error: '' })
    expect(store.refreshError.value).toBe('offline')
    expect(store.currentChannelsData.value.channels.map(ch => ch.channelUid)).toEqual(['a'])
  })

  it('已加载的空列表在刷新失败后仍是空态，不退回错误页', async () => {
    await load()
    fetchMock.mockResolvedValueOnce(Response.json({ error: 'offline' }, { status: 503 }))
    await store.refreshChannels()

    expect(store.listStatusByType.value.messages).toEqual({ loaded: true, error: '' })
    expect(store.currentChannelsData.value.channels).toEqual([])
  })
})
