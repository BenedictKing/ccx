// @vitest-environment jsdom
import { createPinia } from 'pinia'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter, RouterView, type RouteRecordRaw } from 'vue-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  ApiError,
  api,
  channelKindFromRoute,
  type Channel,
  type ChannelKind,
  type ChannelMetrics
} from '../services/api'
import { useChannelStore } from '../stores/channel'
import { usePreferencesStore } from '../stores/preferences'
import ChannelsView from '../views/ChannelsView.vue'
import ChannelOrchestration from './ChannelOrchestration.vue'
import ChannelStatusBadge from './ChannelStatusBadge.vue'
import { LATENCY_VALID_DURATION } from '../../../shared/channel-merge'

vi.mock('../i18n', async original => ({
  ...(await original<typeof import('../i18n')>()),
  useI18n: () => ({ t: (key: string) => key })
}))

function deferred<T>() {
  let resolve!: (_value: T) => void
  const promise = new Promise<T>(done => {
    resolve = done
  })
  return { promise, resolve }
}

const channel = (name: string, index = 0): Channel => ({
  name,
  index,
  baseUrl: 'https://example.test',
  serviceType: 'openai',
  apiKeys: [],
  status: 'suspended'
})
const metric = (count: number): ChannelMetrics => ({
  channelIndex: 0,
  requestCount: count,
  successCount: count,
  failureCount: 0,
  successRate: 100,
  errorRate: 0,
  consecutiveFailures: 0,
  latency: 0
})
const stats = {
  activeChannelCount: 1,
  multiChannelMode: false,
  traceAffinityCount: 0,
  traceAffinityTTL: '30m',
  failureThreshold: 50,
  windowSize: 10
}
const dashboard = (type: ChannelKind = 'messages') => ({
  channels: [channel(type)],
  metrics: [metric(type === 'vectors' ? 22 : 11)],
  stats
})

enableAutoUnmount(afterEach)
beforeEach(() => {
  vi.spyOn(api, 'getChannelDashboard').mockImplementation(async type => dashboard(type))
  vi.spyOn(api, 'getChannelMetrics').mockResolvedValue([])
  vi.spyOn(api, 'getSchedulerStats').mockResolvedValue(stats)
})
afterEach(() => vi.restoreAllMocks())

async function openChannels(route: RouteRecordRaw = { path: '/channels/:type', component: ChannelsView, props: true }) {
  const router = createRouter({ history: createMemoryHistory(), routes: [route] })
  const pinia = createPinia()
  await router.push('/channels/vectors')
  const slot = { template: '<div><slot /></div>' }
  const wrapper = mount(RouterView, {
    global: {
      plugins: [pinia, router],
      stubs: {
        VCard: slot,
        VCardTitle: slot,
        VAvatar: slot,
        VChip: slot,
        VIcon: slot,
        VList: slot,
        VListItemTitle: slot,
        VDivider: true,
        VExpandTransition: slot,
        VProgressCircular: true,
        VBtn: { template: '<button><slot /></button>' },
        VListItem: { template: '<button><slot /></button>' },
        VTextField: true,
        VTooltip: true,
        VMenu: slot,
        ChannelStatusBadge: true,
        VTabs: true,
        VTab: true,
        ChannelLogsDialog: true,
        draggable: {
          props: ['modelValue'],
          template:
            '<div><slot v-for="(element,index) in modelValue" name="item" :element="element" :index="index" /></div>'
        }
      }
    }
  })
  const store = useChannelStore(pinia)
  await store.refreshChannels()
  await router.push('/channels/images')
  await store.refreshChannels()
  await flushPromises()
  return { router, wrapper, store, pinia }
}

describe('切换协议时的渠道编排', () => {
  it.each(['messages', 'chat', 'responses', 'gemini', 'images', 'vectors'] as const)(
    '%s store writes use shared CRUD methods',
    async type => {
      const { router, store } = await openChannels()
      await router.push('/channels/' + type)
      const add = vi.spyOn(api, 'addChannel').mockResolvedValue()
      const update = vi.spyOn(api, 'updateChannel').mockResolvedValue()
      const remove = vi.spyOn(api, 'deleteChannel').mockResolvedValue()

      await store.saveChannel(channel('created'), null)
      await store.saveChannel(channel('updated'), 4, { expectedChannelUid: 'expected-channel' })
      await store.deleteChannel(4, 'expected-channel')

      expect(add).toHaveBeenCalledWith(type, expect.objectContaining({ name: 'created' }))
      expect(update).toHaveBeenCalledWith(type, 4, expect.objectContaining({ name: 'updated' }), 'expected-channel')
      expect(remove).toHaveBeenCalledWith(type, 4, 'expected-channel')
    }
  )

  it('普通行和停用行的删除菜单传递点击时的 UID，能力菜单传递源渠道', async () => {
    const { router, store, wrapper } = await openChannels()
    await router.push('/channels/messages')
    const rows: Channel[] = [
      { ...channel('same'), channelUid: 'first' },
      { ...channel('same', 1), channelUid: 'second', status: 'disabled' }
    ]
    vi.mocked(api.getChannelDashboard).mockResolvedValueOnce({ ...dashboard(), channels: rows })
    await store.refreshChannels()
    await flushPromises()
    const component = wrapper.getComponent(ChannelOrchestration)
    for (const button of component.findAll('button')) {
      if (['orchestration.delete', 'addChannel.testCapability'].includes(button.text())) await button.trigger('click')
    }
    expect(component.emitted('delete')).toEqual([
      [0, 'first'],
      [1, 'second']
    ])
    expect(component.emitted('testCapability')).toEqual([
      [0, rows[0]],
      [1, rows[1]]
    ])
  })

  it.each(['resume', 'promotion'] as const)('%s 的后续写入绑定到点击的渠道并携带其 UID', async action => {
    const pending = deferred<Awaited<ReturnType<typeof api.resumeChannel>>>()
    const resume = vi.spyOn(api, 'resumeChannel').mockReturnValue(pending.promise)
    const status = vi.spyOn(api, 'setChannelStatus').mockResolvedValue()
    const promotion = vi.spyOn(api, 'setChannelPromotion').mockResolvedValue()
    const { router, wrapper, store } = await openChannels()
    // 真正熔断（circuitState=open）：促销前先恢复；人工暂停见下方用例。
    const tripped: Channel = {
      ...channel('images'),
      channelUid: 'source',
      status: action === 'promotion' ? 'active' : 'suspended'
    }
    vi.mocked(api.getChannelDashboard).mockResolvedValueOnce({
      ...dashboard(),
      channels: [tripped],
      metrics: [{ ...metric(11), circuitState: 'open' }]
    })
    await store.refreshChannels()
    await flushPromises()
    const component = wrapper.getComponent(ChannelOrchestration)
    const button =
      action === 'resume'
        ? component.get('button[title="orchestration.resume"]')
        : component.findAll('button').find(item => item.text() === 'orchestration.promotion')!
    await button.trigger('click')
    expect(resume.mock.calls).toEqual([['images', 0, 'source']])
    await router.push('/channels/vectors')
    pending.resolve({ success: true, message: 'ok', restoredKeys: 1 })
    await flushPromises()
    // 促销只恢复熔断，不改写渠道状态；恢复按钮仍恢复并启用。
    expect(status.mock.calls).toEqual(action === 'resume' ? [['images', 0, 'active', 'source']] : [])
    expect(promotion.mock.calls).toEqual(action === 'promotion' ? [['images', 0, 300, 'source']] : [])
    expect(component.emitted('refresh')).toBeUndefined()
    expect(component.emitted('success')).toBeUndefined()
  })

  it('人工暂停的渠道点促销不恢复 Key、不改状态、不设促销，并提示先启用', async () => {
    const resume = vi.spyOn(api, 'resumeChannel').mockResolvedValue({ success: true, message: 'ok', restoredKeys: 0 })
    const status = vi.spyOn(api, 'setChannelStatus').mockResolvedValue()
    const promotion = vi.spyOn(api, 'setChannelPromotion').mockResolvedValue()
    const { wrapper, store } = await openChannels()
    vi.mocked(api.getChannelDashboard).mockResolvedValueOnce({
      ...dashboard(),
      channels: [{ ...channel('images'), channelUid: 'paused', status: 'suspended' }],
      metrics: [{ ...metric(11), circuitState: 'open' }]
    })
    await store.refreshChannels()
    await flushPromises()
    const component = wrapper.getComponent(ChannelOrchestration)
    await component
      .findAll('button')
      .find(item => item.text() === 'orchestration.promotion')!
      .trigger('click')
    await flushPromises()
    expect(resume).not.toHaveBeenCalled()
    expect(status).not.toHaveBeenCalled()
    expect(promotion).not.toHaveBeenCalled()
    expect(component.emitted('error')).toEqual([['orchestration.promotionPaused']])
    expect(component.emitted('success')).toBeUndefined()
  })

  it.each([
    ['达到阈值', 5, 100_000, true],
    ['写入量不足', 5, 99_999, false],
    ['请求数不足', 4, 100_000, false]
  ])('缓存写入%s时，感叹号在缓存率标签内的显示符合预期', async (_name, requestCount, cacheCreationTokens, shown) => {
    const { wrapper, store } = await openChannels()
    vi.mocked(api.getChannelDashboard).mockResolvedValueOnce({
      ...dashboard(),
      channels: [{ ...channel('images'), status: 'active' }],
      metrics: [
        {
          ...metric(requestCount),
          timeWindows: {
            '15m': {
              requestCount,
              successCount: requestCount,
              failureCount: 0,
              successRate: 100,
              inputTokens: 0,
              cacheReadTokens: 500_000,
              cacheCreationTokens,
              cacheHitRate: 100
            }
          } as ChannelMetrics['timeWindows']
        }
      ]
    })
    await store.refreshChannels()
    await flushPromises()
    const chips = wrapper.findAll('.cache-chip')
    expect(chips).toHaveLength(1)
    expect(chips[0].text()).toContain('100%')
    const icon = chips[0].find('[data-testid="cache-write-warning"]')
    expect(icon.exists()).toBe(shown)
    if (shown) expect(icon.attributes('aria-label')).toBe('orchestration.cacheWriteHigh')
    expect(wrapper.text()).not.toContain('orchestration.cacheWriteHigh')
  })

  it('熔断未 open 的 active 渠道点促销直接设置，不先恢复', async () => {
    const resume = vi.spyOn(api, 'resumeChannel').mockResolvedValue({ success: true, message: 'ok', restoredKeys: 0 })
    const promotion = vi.spyOn(api, 'setChannelPromotion').mockResolvedValue()
    const { wrapper, store } = await openChannels()
    vi.mocked(api.getChannelDashboard).mockResolvedValueOnce({
      ...dashboard(),
      channels: [{ ...channel('images'), channelUid: 'healthy', status: 'active' }],
      metrics: [{ ...metric(11), circuitState: 'closed' }]
    })
    await store.refreshChannels()
    await flushPromises()
    const component = wrapper.getComponent(ChannelOrchestration)
    await component
      .findAll('button')
      .find(item => item.text() === 'orchestration.promotion')!
      .trigger('click')
    await flushPromises()
    expect(resume).not.toHaveBeenCalled()
    expect(promotion.mock.calls).toEqual([['images', 0, 300, 'healthy']])
    expect(component.emitted('success')).toEqual([['orchestration.promotionSuccess']])
  })

  // 暂停按钮只出现在 active 渠道，恢复按钮只出现在 suspended 渠道。
  const loadChannel = async (
    store: ReturnType<typeof useChannelStore>,
    status: Channel['status'],
    circuitState: 'open' | 'closed' = 'open'
  ) => {
    vi.mocked(api.getChannelDashboard).mockResolvedValueOnce({
      ...dashboard(),
      channels: [{ ...channel('images'), channelUid: 'source', status }],
      metrics: [{ ...metric(11), circuitState }]
    })
    await store.refreshChannels()
    await flushPromises()
  }
  // 结构化最小接口：避免 VueWrapper 泛型 Omit 类型在不同组件间不兼容。
  const actionButton = (
    component: {
      get: (selector: string) => { trigger: (event: string) => Promise<void> }
      findAll: (selector: string) => Array<{ text: () => string; trigger: (event: string) => Promise<void> }>
    },
    action: 'pause' | 'resume' | 'promotion'
  ) =>
    action === 'pause'
      ? component.get('button[title="orchestration.pause"]')
      : action === 'resume'
        ? component.get('button[title="orchestration.resume"]')
        : component.findAll('button').find(item => item.text() === 'orchestration.promotion')!

  it.each(['pause', 'resume', 'promotion'] as const)(
    '%s 遇到渠道身份冲突时提示列表已刷新而不是通用失败',
    async action => {
      const conflict = new ApiError('渠道身份冲突', 409, { error: '渠道身份冲突', code: 'CHANNEL_IDENTITY_CONFLICT' })
      vi.spyOn(api, 'setChannelStatus').mockRejectedValue(conflict)
      vi.spyOn(api, 'resumeChannel').mockRejectedValue(conflict)
      vi.spyOn(api, 'setChannelPromotion').mockRejectedValue(conflict)
      const { wrapper, store } = await openChannels()
      // 暂停：active 且未熔断；恢复：人工暂停；促销：active 但熔断 open，先恢复时遇到冲突。
      await loadChannel(
        store,
        action === 'pause' ? 'active' : action === 'promotion' ? 'active' : 'suspended',
        action === 'pause' ? 'closed' : 'open'
      )
      const component = wrapper.getComponent(ChannelOrchestration)
      await actionButton(component, action).trigger('click')
      await flushPromises()
      const errors = (component.emitted('error') ?? []).map(([message]) => message)
      expect(errors).toEqual(['toast.channelListChanged'])
      expect(component.emitted('refresh')?.length ?? 0).toBeGreaterThanOrEqual(1)
      expect(component.emitted('success')).toBeUndefined()
    }
  )

  it.each(['pause', 'promotion'] as const)('%s 的其他失败仍显示通用失败提示', async action => {
    vi.spyOn(api, 'setChannelStatus').mockRejectedValue(new Error('disk full'))
    vi.spyOn(api, 'resumeChannel').mockResolvedValue({ success: true, message: 'ok', restoredKeys: 0 })
    // 同为 409 但错误码不同，不按渠道身份冲突处理。
    vi.spyOn(api, 'setChannelPromotion').mockRejectedValue(new ApiError('其他冲突', 409, { code: 'OTHER' }))
    const { wrapper, store } = await openChannels()
    await loadChannel(store, 'active', action === 'pause' ? 'closed' : 'open')
    const component = wrapper.getComponent(ChannelOrchestration)
    await actionButton(component, action).trigger('click')
    await flushPromises()
    const errors = (component.emitted('error') ?? []).map(([message]) => message)
    expect(errors).toEqual(['toast.operationFailed'])
  })

  it('排序携带逐项对应的渠道 UID，冲突时刷新列表并恢复原顺序', async () => {
    const rows: Channel[] = [
      { ...channel('a'), channelUid: 'uid-a' },
      { ...channel('b', 1), channelUid: 'uid-b', status: 'active' }
    ]
    const { wrapper, store } = await openChannels()
    const read = vi.mocked(api.getChannelDashboard)
    read.mockResolvedValueOnce({ ...dashboard(), channels: rows })
    await store.refreshChannels()
    await flushPromises()
    const reorder = vi
      .spyOn(api, 'reorderChannels')
      .mockRejectedValue(new ApiError('渠道身份冲突', 409, { code: 'CHANNEL_IDENTITY_CONFLICT' }))
    const component = wrapper.getComponent(ChannelOrchestration)
    const orderBefore = component.props('channels').map((ch: Channel) => ch.index)
    await component
      .findAll('button')
      .find(item => item.text() === 'orchestration.moveTop')!
      .trigger('click')
    await flushPromises()
    expect(reorder.mock.calls).toEqual([['images', [1, 0], ['uid-b', 'uid-a']]])
    expect(component.emitted('error')).toEqual([['toast.channelListChanged']])
    expect(component.emitted('refresh')?.length).toBe(1)
    // 冲突后用刷新前props重建本地顺序，等待父级刷新带回最新列表。
    expect(component.props('channels').map((ch: Channel) => ch.index)).toEqual(orderBefore)
  })

  it('独立指标返回后保留新协议的 dashboard 数据', async () => {
    const late = deferred<ChannelMetrics[]>()
    vi.mocked(api.getChannelMetrics).mockImplementation(type =>
      type === 'images' ? late.promise : Promise.resolve([metric(22)])
    )
    // 独立编排组件允许省略 dashboard；切到已缓存的协议后由父页提供指标。
    const { router, wrapper } = await openChannels({
      path: '/channels/:type',
      component: ChannelOrchestration,
      props: route => {
        const type = channelKindFromRoute(route.params.type)
        return {
          channelType: type,
          currentChannelIndex: 0,
          channels: [channel(type)],
          dashboardMetrics: type === 'vectors' ? [metric(22)] : undefined,
          dashboardStats: stats
        }
      }
    })
    expect(api.getChannelMetrics).toHaveBeenCalledWith('images')
    await router.push('/channels/vectors')
    await flushPromises()
    expect(wrapper.getComponent(ChannelStatusBadge).props('metrics')?.requestCount).toBe(22)
    late.resolve([metric(11)])
    await flushPromises()
    expect(wrapper.getComponent(ChannelStatusBadge).props('metrics')?.requestCount).toBe(22)
  })

  it('切回同一协议时旧请求不能写回或结束本次加载', async () => {
    const first = deferred<ChannelMetrics[]>()
    const second = deferred<ChannelMetrics[]>()
    vi.mocked(api.getChannelMetrics)
      .mockResolvedValueOnce([metric(22)])
      .mockReturnValueOnce(first.promise)
      .mockResolvedValueOnce([metric(22)])
      .mockReturnValueOnce(second.promise)
    const { router, wrapper } = await openChannels({
      path: '/channels/:type',
      component: ChannelOrchestration,
      props: route => ({
        channelType: channelKindFromRoute(route.params.type),
        currentChannelIndex: 0,
        channels: [channel('test')]
      })
    })
    await router.push('/channels/vectors')
    await router.push('/channels/images')
    await flushPromises()
    first.resolve([metric(11)])
    await flushPromises()
    expect(wrapper.find('v-progress-circular-stub').exists()).toBe(true)
    expect(wrapper.getComponent(ChannelStatusBadge).props('metrics')).toBeUndefined()
    second.resolve([metric(33)])
    await flushPromises()
    expect(wrapper.find('v-progress-circular-stub').exists()).toBe(false)
    expect(wrapper.getComponent(ChannelStatusBadge).props('metrics')?.requestCount).toBe(33)
  })

  it('切走再切回时丢弃队列中旧 dashboard 的返回', async () => {
    const { router, wrapper, store } = await openChannels()
    const oldRead = deferred<ReturnType<typeof dashboard>>()
    const newRead = deferred<ReturnType<typeof dashboard>>()
    const read = vi
      .mocked(api.getChannelDashboard)
      .mockClear()
      .mockReturnValueOnce(oldRead.promise)
      .mockReturnValueOnce(newRead.promise)
    const firstRefresh = store.refreshChannels()
    await router.push('/channels/vectors')
    await router.push('/channels/images')
    const reenteredRefresh = store.refreshChannels()
    oldRead.resolve({ ...dashboard('images'), metrics: [metric(99)] })
    await flushPromises()
    expect(read.mock.calls).toEqual([['images'], ['images']])
    expect(wrapper.getComponent(ChannelStatusBadge).props('metrics')?.requestCount).toBe(11)
    newRead.resolve({ ...dashboard('images'), metrics: [metric(33)] })
    await Promise.all([firstRefresh, reenteredRefresh])
    await flushPromises()
    expect(wrapper.getComponent(ChannelStatusBadge).props('metrics')?.requestCount).toBe(33)
  })

  it('两个协议使用相同索引时各自保留渠道对象，刷新后显示本页延迟', async () => {
    const { router, store, wrapper } = await openChannels()
    const image = store.currentChannelsData.channels[0]
    await router.push('/channels/vectors')
    await flushPromises()
    expect(image.name).toBe('images')
    await router.push('/channels/images')
    await store.refreshChannels()
    await flushPromises()
    vi.spyOn(api, 'pingChannel').mockResolvedValue({ success: true, latency: 123, status: 'healthy' })
    await store.pingChannel(0)
    await flushPromises()
    expect(wrapper.get('.channel-latency').text()).toContain('123')
  })

  it.each(['uid', 'legacy'])('同页插入后，%s 目标已换索引时丢弃单测和批测，只更新原位渠道', async kind => {
    const { store } = await openChannels()
    const a = { ...channel('A'), channelUid: kind === 'uid' ? 'uid-a' : undefined }
    const b = channel('B', 1)
    const read = vi.mocked(api.getChannelDashboard)
    read.mockResolvedValueOnce({ ...dashboard(), channels: [a, b] })
    await store.refreshChannels()
    const single = deferred<Awaited<ReturnType<typeof api.pingChannel>>>()
    const batch = deferred<Awaited<ReturnType<typeof api.pingAllChannels>>>()
    vi.spyOn(api, 'pingChannel').mockReturnValueOnce(single.promise)
    vi.spyOn(api, 'pingAllChannels').mockReturnValueOnce(batch.promise)
    const one = store.pingChannel(0)
    const all = store.pingAllChannels()
    const inserted = kind === 'uid' ? { ...channel('A'), channelUid: 'new' } : channel('new')
    read.mockResolvedValueOnce({
      ...dashboard(),
      channels: [
        inserted,
        { ...b, index: 1 },
        {
          ...a,
          index: 2,
          name: kind === 'uid' ? 'renamed' : a.name
        }
      ]
    })
    await store.refreshChannels()
    batch.resolve([
      { id: 1, name: 'B', latency: 22, status: 'healthy' },
      { id: 0, name: 'A', latency: 0, status: 'error' },
      { id: 2, name: 'new', latency: 99, status: 'healthy' }
    ])
    await all
    const latencies = () => store.currentChannelsData.channels.map(ch => ch.latency)
    expect(latencies()).toEqual([undefined, 22, undefined])
    single.resolve({ success: false, latency: 0, status: 'error' })
    await one
    expect(latencies()).toEqual([undefined, 22, undefined])
    expect(store.currentChannelsData.channels.filter(ch => ch.latencyTestTime).map(ch => ch.index)).toEqual([1])
  })

  it('任一快照身份重复、目标被替换或批测返回名称冲突时丢弃结果', async () => {
    const { store } = await openChannels()
    const rows = (names: string[]) => names.map(channel)
    const read = vi.mocked(api.getChannelDashboard)
    read.mockResolvedValueOnce({ ...dashboard(), channels: rows(['dup', 'dup', 'A', 'gone', 'B']) })
    await store.refreshChannels()
    const batch = deferred<Awaited<ReturnType<typeof api.pingAllChannels>>>()
    vi.spyOn(api, 'pingAllChannels').mockReturnValueOnce(batch.promise)
    const all = store.pingAllChannels()
    read.mockResolvedValueOnce({ ...dashboard(), channels: rows(['dup', 'A', 'A', 'new', 'B']) })
    await store.refreshChannels()
    batch.resolve(['dup', 'dup', 'A', 'gone', 'new'].map((name, id) => ({ id, name, latency: 42, status: 'ok' })))
    await all
    expect(store.currentChannelsData.channels.every(ch => ch.latencyTestTime === undefined)).toBe(true)
  })

  it.each(['single', 'batch'])('%s 只接受实际测速的 UID，回包前后重排都只保留已确认的测量', async kind => {
    const { store } = await openChannels()
    const a = { ...channel('同名'), channelUid: 'a' }
    const b = { ...a, channelUid: 'b' }
    const load = async (...channels: Channel[]) => {
      vi.mocked(api.getChannelDashboard).mockResolvedValueOnce({ ...dashboard(), channels })
      await store.refreshChannels()
    }
    const measure = (channelUid?: string) => {
      const result = { channelUid, success: true, latency: 77, status: 'healthy' }
      if (kind === 'single') {
        const reply = deferred<typeof result>()
        vi.spyOn(api, 'pingChannel').mockReturnValueOnce(reply.promise)
        return { done: store.pingChannel(0), finish: () => reply.resolve(result) }
      }
      const rows = [{ ...result, id: 0, name: a.name }]
      const reply = deferred<typeof rows>()
      vi.spyOn(api, 'pingAllChannels').mockReturnValueOnce(reply.promise)
      return { done: store.pingAllChannels(), finish: () => reply.resolve(rows) }
    }
    const latencies = () => store.currentChannelsData.channels.map(ch => ch.latency)

    // 服务端已经在首位插入同名 B，页面仍显示 A。
    await load({ ...a })
    const mismatch = measure('b')
    mismatch.finish()
    await mismatch.done
    expect(latencies()).toEqual([undefined])
    await load({ ...b }, { ...a, index: 1 })
    expect(latencies()).toEqual([undefined, undefined])

    const confirmed = measure('b')
    await load({ ...a }, { ...b, index: 1, name: '改名' })
    confirmed.finish()
    await confirmed.done
    expect(latencies()).toEqual([undefined, 77])
    await load({ ...b }, { ...a, index: 1 })
    expect(latencies()).toEqual([77, undefined])

    // 新的旧版响应覆盖已确认记录，其结果只能在原索引内继续显示。
    const legacy = measure()
    legacy.finish()
    await legacy.done
    await load({ ...b }, { ...a, index: 1 })
    expect(latencies()).toEqual([77, undefined])
    await load({ ...a }, { ...b, index: 1 })
    expect(latencies()).toEqual([undefined, undefined])
  })

  it.each([true, false])('首次 dashboard 完成前等待，共用读取=%s', async pending => {
    const { router, store } = await openChannels()
    await router.push('/channels/chat')
    const first = deferred<ReturnType<typeof dashboard>>()
    const read = vi.mocked(api.getChannelDashboard).mockClear().mockReturnValueOnce(first.promise)
    const batch = vi
      .spyOn(api, 'pingAllChannels')
      .mockResolvedValue([{ id: 0, name: 'chat', latency: 18, status: 'ok' }])
    const refresh = pending ? store.refreshChannels() : undefined
    const all = store.pingAllChannels()
    expect(store.isPingingAll).toBe(true)
    expect(read.mock.calls).toEqual([['chat']])
    expect(batch).not.toHaveBeenCalled()
    first.resolve(dashboard('chat'))
    await Promise.all([all, refresh])
    expect(read).toHaveBeenCalledTimes(1)
    expect(batch.mock.calls).toEqual([['chat']])
    expect(store.currentChannelsData.channels[0].latency).toBe(18)
  })

  it('首次载入失败后可重试，等待期间切页不发出旧页测速', async () => {
    const { router, store } = await openChannels()
    await router.push('/channels/chat')
    vi.mocked(api.getChannelDashboard).mockRejectedValueOnce(new Error('offline'))
    const ping = vi.spyOn(api, 'pingAllChannels').mockResolvedValue([])
    await expect(store.pingAllChannels()).rejects.toThrow('offline')
    expect(store.isPingingAll).toBe(false)
    const first = deferred<ReturnType<typeof dashboard>>()
    vi.mocked(api.getChannelDashboard).mockReturnValueOnce(first.promise)
    const work = store.pingAllChannels()
    await router.push('/channels/images')
    first.resolve(dashboard('chat'))
    await work
    expect(ping).not.toHaveBeenCalled()
  })

  it('业务失败显示错误标记，成功的 0ms 显示绿色，两者刷新保留且满五分钟失效', async () => {
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] })
    try {
      const { store, wrapper } = await openChannels()
      const rows = [channel('A'), channel('B', 1), { ...channel('C', 2), status: 'disabled' as const }]
      vi.mocked(api.getChannelDashboard).mockImplementation(async () => ({
        ...dashboard(),
        channels: rows.map(ch => ({ ...ch }))
      }))
      await store.refreshChannels()
      vi.spyOn(api, 'pingChannel').mockResolvedValue({ success: false, latency: 0, status: 'error' })
      await store.pingChannel(0)
      await flushPromises()
      const badges = () => wrapper.findAll('[title="orchestration.probeLatency"]')
      expect(badges().map(el => [el.text(), el.attributes('color')])).toEqual([['orchestration.probeFailed', 'error']])
      vi.spyOn(api, 'pingAllChannels').mockResolvedValue([
        { id: 0, name: 'A', latency: 0, status: 'healthy' },
        { id: 1, name: 'B', latency: 0, status: 'error' },
        { id: 2, name: 'C', latency: 90, status: 'error' }
      ])
      await store.pingAllChannels()
      await store.refreshChannels()
      await vi.advanceTimersByTimeAsync(LATENCY_VALID_DURATION - 1)
      expect(badges().map(el => [el.text(), el.attributes('color')])).toEqual([
        ['0ms', 'success'],
        ['orchestration.probeFailed', 'error'],
        ['orchestration.probeFailed', 'error']
      ])
      await vi.advanceTimersByTimeAsync(1)
      expect(badges()).toHaveLength(0)
    } finally {
      vi.useRealTimers()
    }
  })

  it('切换协议后不回写旧的单渠道延迟', async () => {
    const { router, store } = await openChannels()
    const late = deferred<Awaited<ReturnType<typeof api.pingChannel>>>()
    vi.spyOn(api, 'pingChannel').mockReturnValueOnce(late.promise)
    const work = store.pingChannel(0)
    await router.push('/channels/vectors')
    late.resolve({ success: true, latency: 123, status: 'ok' })
    await work
    expect(store.currentChannelsData.channels[0].latency).toBeUndefined()
  })

  it('新页面可立即批量测延迟，旧请求不能结束新请求的加载状态', async () => {
    const { router, store } = await openChannels()
    const oldRead = deferred<Awaited<ReturnType<typeof api.pingAllChannels>>>()
    const newRead = deferred<Awaited<ReturnType<typeof api.pingAllChannels>>>()
    const ping = vi
      .spyOn(api, 'pingAllChannels')
      .mockReturnValueOnce(oldRead.promise)
      .mockReturnValueOnce(newRead.promise)
    const first = store.pingAllChannels()
    await router.push('/channels/vectors')
    const second = store.pingAllChannels()
    oldRead.resolve([{ id: 0, name: 'images', latency: 111, status: 'ok' }])
    await first
    expect(ping.mock.calls).toEqual([['images'], ['vectors']])
    expect(store.currentChannelsData.channels[0].latency).toBeUndefined()
    expect(store.isPingingAll).toBe(true)
    newRead.resolve([{ id: 0, name: 'vectors', latency: 222, status: 'ok' }])
    await second
    expect(store.isPingingAll).toBe(false)
    expect(store.currentChannelsData.channels[0].latency).toBe(222)
  })

  it('注销后在途 dashboard 不能恢复数据或触发排队的刷新', async () => {
    const { store } = await openChannels()
    const late = deferred<ReturnType<typeof dashboard>>()
    const read = vi.mocked(api.getChannelDashboard).mockClear().mockReturnValueOnce(late.promise)
    const first = store.refreshChannels()
    const second = store.refreshChannels()
    store.clearChannels()
    late.resolve(dashboard('images'))
    await Promise.all([first, second])
    expect(read).toHaveBeenCalledTimes(1)
    expect(store.currentChannelsData.channels).toEqual([])
    expect(store.currentDashboardMetrics).toEqual([])
  })

  it.each(['read', 'duplicate', 'reorder', 'promotion'])('创建已成功时单独报告放置失败 %s', async failure => {
    const { store } = await openChannels()
    const add = vi.spyOn(api, 'addChannel').mockResolvedValue()
    const read = vi.mocked(api.getChannelDashboard)
    const promote = vi.spyOn(api, 'setChannelPromotion').mockResolvedValue()
    const reorder = vi.spyOn(api, 'reorderChannels').mockResolvedValue()
    if (failure === 'read') read.mockRejectedValueOnce(new Error('offline'))
    else
      read.mockResolvedValueOnce({
        ...dashboard(),
        channels: failure === 'duplicate' ? [channel('new'), channel('new', 1)] : [channel('new')]
      })
    if (failure === 'reorder') reorder.mockRejectedValueOnce(new Error('order'))
    if (failure === 'promotion') promote.mockRejectedValueOnce(new Error('promotion'))
    const result = await store.saveChannel(channel('new'), null, { isQuickAdd: true })
    expect(result.success).toBe(true)
    expect(result.quickAddMessage).toBeTruthy()
    expect(add).toHaveBeenCalledTimes(1)
    expect(reorder).toHaveBeenCalledTimes(failure === 'read' || failure === 'duplicate' ? 0 : 1)
    expect(promote).toHaveBeenCalledTimes(failure === 'promotion' ? 1 : 0)
  })

  it.each(['top', 'bottom'] as const)('快速添加在原协议读回并完成 %s 放置', async placement => {
    const { router, store, pinia } = await openChannels()
    const preferences = usePreferencesStore(pinia)
    preferences.setNewChannelPlacement(placement)
    const adding = deferred<void>()
    vi.spyOn(api, 'addChannel').mockReturnValueOnce(adding.promise)
    const reorder = vi.spyOn(api, 'reorderChannels').mockResolvedValue()
    const promote = vi.spyOn(api, 'setChannelPromotion').mockResolvedValue()
    const read = vi
      .mocked(api.getChannelDashboard)
      .mockClear()
      .mockImplementation(async type =>
        type === 'images'
          ? {
              ...dashboard(type),
              channels: [
                { ...channel('new'), channelUid: 'uid-new' },
                { ...channel('older', 1), channelUid: 'uid-older' }
              ]
            }
          : dashboard(type)
      )
    const work = store.saveChannel(channel('new'), null, { isQuickAdd: true })
    await router.push('/channels/vectors')
    await store.refreshChannels()
    preferences.setNewChannelPlacement(placement === 'top' ? 'bottom' : 'top')
    adding.resolve()
    const result = await work
    expect(result.success).toBe(true)
    expect(read.mock.calls).toEqual([['vectors'], ['images']])
    // 排序身份与 order 逐项对应，促销绑定新渠道的 UID。
    expect(reorder.mock.calls).toEqual([
      [
        'images',
        placement === 'top' ? [0, 1] : [1, 0],
        placement === 'top' ? ['uid-new', 'uid-older'] : ['uid-older', 'uid-new']
      ]
    ])
    expect(promote.mock.calls).toEqual(placement === 'top' ? [['images', 0, 300, 'uid-new']] : [])
  })
})
