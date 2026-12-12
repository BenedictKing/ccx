import { createApp, defineComponent, h, nextTick, ref, type Ref } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import ChannelManager from './ChannelManager.vue'
import type { ManagedChannelType } from '@/utils/channel-type-api'

const status = ref({ running: true })
const isConsoleChannelsActive = ref(true)
const activeTab = ref('messages')
const channelsByType = ref({
  messages: {
    channels: [
      {
        index: 1,
        channelUid: 'uid-messages',
        name: 'messages-channel',
        serviceType: 'openai',
        baseUrl: 'https://example.test',
        apiKeys: [],
        status: 'active'
      }
    ],
    current: 0
  },
  chat: { channels: [], current: 0 },
  images: { channels: [], current: 0 },
  vectors: { channels: [], current: 0 },
  responses: { channels: [], current: 0 },
  gemini: { channels: [], current: 0 }
})
const regularActivity = [{ channelIndex: 0, segments: {}, totalSegs: 150, rpm: 9, tpm: 0 }]
const subagentActivity = [{ channelIndex: 0, segments: {}, totalSegs: 150, rpm: 1, tpm: 0 }]
const subagentPanelActivity = vi.fn()
const dashboardCache = ref({
  messages: {
    metrics: [],
    stats: { multiChannelMode: false },
    recentActivity: regularActivity,
    subagentRecentActivity: subagentActivity
  },
  chat: { metrics: [], stats: undefined, recentActivity: [] },
  images: { metrics: [], stats: undefined, recentActivity: [] },
  vectors: { metrics: [], stats: undefined, recentActivity: [] },
  responses: { metrics: [], stats: undefined, recentActivity: [] },
  gemini: { metrics: [], stats: undefined, recentActivity: [] }
})
const apiGet = vi.fn()
const deleteChannel = vi.fn().mockResolvedValue(undefined)
const resumeChannel = vi.fn().mockResolvedValue(undefined)
const promoteChannel = vi.fn().mockResolvedValue(undefined)
const refreshChannels = vi.fn().mockResolvedValue(undefined)
const refreshError = ref('')
const listStatusByType = ref<Record<string, { loaded: boolean; error: string }>>({
  messages: { loaded: true, error: '' },
  chat: { loaded: false, error: '' },
  images: { loaded: false, error: '' },
  vectors: { loaded: false, error: '' },
  responses: { loaded: false, error: '' },
  gemini: { loaded: false, error: '' }
})
const chartUpdateData = vi.fn()
const chartSetLoading = vi.fn()

vi.mock('@/composables/useStatus', () => ({
  useStatus: () => ({ status })
}))

vi.mock('@/composables/useDesktopActivity', () => ({
  useDesktopActivity: () => ({ isConsoleChannelsActive })
}))

vi.mock('@/composables/useLanguage', () => ({
  useLanguage: () => ({ t: (key: string) => key })
}))

vi.mock('@/composables/useAdminApi', () => ({
  useAdminApi: () => ({
    get: apiGet,
    put: vi.fn().mockResolvedValue(undefined)
  })
}))

vi.mock('@/composables/useConsoleChannels', () => ({
  useConsoleChannels: () => ({
    activeTab,
    channelsByType,
    dashboardCache,
    refreshError,
    listStatusByType,
    refreshChannels,
    deleteChannel,
    setChannelStatus: vi.fn().mockResolvedValue(undefined),
    resumeChannel,
    promoteChannel,
    reorderChannels: vi.fn().mockResolvedValue(undefined)
  })
}))

vi.mock('@/components/ui/button', () => ({
  Button: defineComponent({
    props: {
      disabled: { type: Boolean, default: false }
    },
    setup(props, { attrs, slots }) {
      return () => h('button', { ...attrs, disabled: props.disabled }, slots.default?.())
    }
  })
}))

vi.mock('@/components/ui/input', () => ({
  Input: defineComponent({
    props: {
      modelValue: { type: String, default: '' },
      placeholder: { type: String, default: '' }
    },
    emits: ['update:modelValue'],
    setup(props, { emit, attrs }) {
      return () =>
        h('input', {
          ...attrs,
          value: props.modelValue,
          placeholder: props.placeholder,
          onInput: (event: Event) => emit('update:modelValue', (event.target as HTMLInputElement).value)
        })
    }
  })
}))

vi.mock('@/components/ui/alert', () => ({
  Alert: defineComponent({
    setup(_props, { slots }) {
      return () => h('div', { role: 'alert' }, [slots.default?.(), slots.action?.()])
    }
  })
}))

vi.mock('@/components/ui/skeleton', () => ({
  Skeleton: defineComponent({
    setup() {
      return () => h('div', { 'data-testid': 'skeleton' })
    }
  })
}))

vi.mock('@/components/console/SubagentRoutingPanel.vue', () => ({
  default: defineComponent({
    props: {
      type: { type: String, required: true },
      activity: { type: Array, default: undefined }
    },
    setup(props) {
      return () => {
        subagentPanelActivity(props.activity)
        return h('div', { 'data-testid': 'subagent-panel' })
      }
    }
  })
}))

vi.mock('@/components/console/ChannelCard.vue', () => ({
  default: defineComponent({
    props: {
      channel: { type: Object, required: true },
      expanded: { type: Boolean, default: false }
    },
    emits: ['toggle', 'delete', 'capability', 'promote', 'edit'],
    setup(props, { emit }) {
      return () => {
        const channel = props.channel as { index: number; name: string }
        return h('article', { 'data-testid': 'channel-card' }, [
          h('span', channel.name),
          h('button', { type: 'button', onClick: () => emit('toggle') }, props.expanded ? 'collapse' : 'expand'),
          h('button', { type: 'button', onClick: () => emit('delete') }, 'delete'),
          h('button', { type: 'button', onClick: () => emit('edit') }, 'edit'),
          h('button', { type: 'button', onClick: () => emit('capability') }, 'addChannel.testCapability'),
          h('button', { type: 'button', onClick: () => emit('promote') }, 'orchestration.promotion')
        ])
      }
    }
  })
}))

vi.mock('@/components/console/ChannelEditDialog.vue', () => ({
  default: defineComponent({
    emits: ['channelDeleted'],
    setup(_props, { emit }) {
      return () => h('button', { type: 'button', onClick: () => emit('channelDeleted') }, 'trigger.channelDeleted')
    }
  })
}))

vi.mock('@/components/console/ChannelLogsDialog.vue', () => ({
  default: defineComponent({ setup: () => () => h('div') })
}))

vi.mock('@/components/console/CapabilityTestDialog.vue', () => ({
  default: defineComponent({ setup: () => () => h('div', 'capability.title') })
}))

vi.mock('@/components/console/CircuitBreakerDialog.vue', () => ({
  default: defineComponent({ setup: () => () => h('div') })
}))

vi.mock('@/components/console/charts/KeyTrendChart.vue', () => ({
  default: defineComponent({ setup: () => () => h('div', { 'data-testid': 'key-trend-chart' }) })
}))

vi.mock('@/components/console/charts/GlobalStatsChart.vue', () => ({
  default: defineComponent({
    props: {
      apiType: { type: String, required: true },
      chartInterval: { type: String, default: undefined },
      compact: { type: Boolean, default: false }
    },
    emits: ['refresh'],
    setup(_props, { emit, expose }) {
      expose({
        updateData: chartUpdateData,
        setLoading: chartSetLoading
      })
      return () =>
        h(
          'button',
          { type: 'button', 'data-testid': 'global-stats-chart', onClick: () => emit('refresh', '6h') },
          'chart'
        )
    }
  })
}))

describe('ChannelManager', () => {
  let root: HTMLDivElement
  let app: ReturnType<typeof createApp> | undefined
  let currentType: Ref<ManagedChannelType>

  beforeEach(() => {
    status.value = { running: true }
    isConsoleChannelsActive.value = true
    activeTab.value = 'messages'
    apiGet.mockReset()
    chartUpdateData.mockReset()
    chartSetLoading.mockReset()
    refreshChannels.mockReset().mockResolvedValue(undefined)
    refreshError.value = ''
    for (const type of Object.keys(listStatusByType.value)) {
      listStatusByType.value[type] = { loaded: type === 'messages', error: '' }
    }
    channelsByType.value.chat.channels = []
    root = document.createElement('div')
    document.body.append(root)
  })

  afterEach(() => {
    app?.unmount()
    app = undefined
    document.body.innerHTML = ''
    vi.clearAllMocks()
  })

  it('does not load global stats while the chart is collapsed', async () => {
    apiGet.mockResolvedValue(createStatsResponse())
    mountChannelManager()
    await nextTick()
    await Promise.resolve()

    expect(apiGet).not.toHaveBeenCalledWith(expect.stringContaining('/global/stats/history'))
    expect(chartUpdateData).not.toHaveBeenCalled()
  })

  it('opens the capability test dialog from a channel', async () => {
    apiGet.mockResolvedValue(createStatsResponse())
    mountChannelManager()
    await nextTick()
    await Promise.resolve()

    expect(root.textContent).toContain('addChannel.testCapability')
    expect(root.textContent).not.toContain('capability.title')
    clickButton('addChannel.testCapability')
    await nextTick()
    expect(root.textContent).toContain('capability.title')
  })

  describe('promotion', () => {
    const channel = channelsByType.value.messages.channels[0]
    afterEach(() => {
      channel.status = 'active'
      dashboardCache.value.messages.metrics = []
    })

    async function promote() {
      apiGet.mockResolvedValue(createStatsResponse())
      mountChannelManager()
      await nextTick()
      clickButton('orchestration.promotion')
      await nextTick()
      await Promise.resolve()
      await Promise.resolve()
    }

    it('人工暂停的渠道不恢复、不促销，提示先手动启用', async () => {
      channel.status = 'suspended'
      await promote()
      expect(resumeChannel).not.toHaveBeenCalled()
      expect(promoteChannel).not.toHaveBeenCalled()
      expect(root.textContent).toContain('orchestration.promotionPaused')
    })

    it('熔断中的渠道先恢复再促销', async () => {
      dashboardCache.value.messages.metrics = [{ channelIndex: 1, circuitState: 'open' }] as never
      await promote()
      expect(resumeChannel).toHaveBeenCalledWith(1, 'messages')
      expect(promoteChannel).toHaveBeenCalledWith(1, 300, 'messages')
      expect(resumeChannel.mock.invocationCallOrder[0]).toBeLessThan(promoteChannel.mock.invocationCallOrder[0])
    })

    it('健康渠道直接促销，不恢复 Key', async () => {
      await promote()
      expect(resumeChannel).not.toHaveBeenCalled()
      expect(promoteChannel).toHaveBeenCalledWith(1, 300, 'messages')
    })
  })

  it('deletes the last active channel', async () => {
    apiGet.mockResolvedValue(createStatsResponse())
    mountChannelManager()
    await nextTick()

    clickButton('delete')
    await nextTick()
    await Promise.resolve()

    expect(deleteChannel).toHaveBeenCalledWith(1, 'uid-messages', 'messages')
  })

  it('ignores stale global stats responses after switching protocol', async () => {
    const firstRequest = deferred<ReturnType<typeof createStatsResponse>>()
    let statsRequests = 0
    apiGet.mockImplementation((path: string) => {
      if (!path.includes('/global/stats/history')) {
        return Promise.resolve({ fuzzyModeEnabled: false })
      }
      statsRequests += 1
      return statsRequests === 1 ? firstRequest.promise : Promise.resolve(createStatsResponse())
    })

    mountChannelManager()
    await nextTick()

    clickButton('chart.globalStats')
    await nextTick()
    expect(apiGet).toHaveBeenCalledWith(`/api/messages/global/stats/history?duration=6h&timezone=${encodedTimeZone()}`)

    await updateProps({ type: 'chat' })
    expect(apiGet).toHaveBeenCalledWith(`/api/chat/global/stats/history?duration=6h&timezone=${encodedTimeZone()}`)

    firstRequest.resolve(createStatsResponse([{ timestamp: '2026-06-25T00:00:00.000Z', requestCount: 7 }]))
    await nextTick()
    await Promise.resolve()

    expect(chartUpdateData).toHaveBeenCalledTimes(1)
    expect(chartUpdateData).toHaveBeenCalledWith([], expect.any(Object), undefined)
  })

  it('Key 趋势请求带浏览器时区', async () => {
    apiGet.mockImplementation((path: string) =>
      Promise.resolve(path.includes('/keys/metrics/history') ? { keys: [] } : { fuzzyModeEnabled: false })
    )
    mountChannelManager()
    await nextTick()

    clickButton('expand')
    await nextTick()
    const url = apiGet.mock.calls.map(([path]) => String(path)).find(path => path.includes('/keys/metrics/history'))
    expect(url).toBeTruthy()
    const params = new URLSearchParams(url!.split('?')[1])
    expect(url!.startsWith('/api/messages/channels/1/keys/metrics/history?')).toBe(true)
    expect(params.get('duration')).toBe('1h')
    expect(params.get('timezone')).toBe(Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC')
  })

  it('passes subagent-only activity to the subagent panel', async () => {
    apiGet.mockResolvedValue(createStatsResponse())
    mountChannelManager()
    await nextTick()

    clickButton('subagentRouting.subagentTab')
    await nextTick()

    expect(root.querySelector('[data-testid="subagent-panel"]')).toBeTruthy()
    expect(subagentPanelActivity).toHaveBeenLastCalledWith(subagentActivity)
  })

  it('编辑的渠道已被删除时关闭编辑弹窗，并在操作错误区提示', async () => {
    apiGet.mockResolvedValue(createStatsResponse())
    mountChannelManager()
    await nextTick()

    clickButton('edit')
    await nextTick()
    expect(root.textContent).toContain('trigger.channelDeleted')

    clickButton('trigger.channelDeleted')
    await nextTick()
    expect(root.textContent).toContain('toast.channelDeleted')
    expect(root.textContent).not.toContain('trigger.channelDeleted')
  })

  describe('渠道列表加载状态', () => {
    it('首次加载失败显示错误与重试，不显示空态引导', async () => {
      listStatusByType.value.chat = { loaded: false, error: 'offline' }
      mountChannelManager('chat')
      await nextTick()

      expect(root.textContent).toContain('orchestration.loadChannelsFailed')
      expect(root.textContent).not.toContain('orchestration.noActiveChannels')
      expect(root.querySelector('[data-testid="skeleton"]')).toBeNull()

      clickButton('common.retry')
      await nextTick()
      expect(refreshChannels).toHaveBeenCalledWith('chat')
    })

    it('重试成功后显示渠道列表', async () => {
      listStatusByType.value.chat = { loaded: false, error: 'offline' }
      refreshChannels.mockImplementation(async () => {
        listStatusByType.value.chat = { loaded: true, error: '' }
        channelsByType.value.chat.channels = [
          {
            index: 0,
            channelUid: 'uid-chat',
            name: 'chat-channel',
            serviceType: 'openai',
            baseUrl: 'https://example.test',
            apiKeys: [],
            status: 'active'
          }
        ] as never
      })
      mountChannelManager('chat')
      await nextTick()

      clickButton('common.retry')
      await nextTick()
      await Promise.resolve()

      expect(root.textContent).toContain('chat-channel')
      expect(root.textContent).not.toContain('orchestration.loadChannelsFailed')
    })

    it('后台刷新失败保留已加载的列表，只提示刷新失败', async () => {
      refreshError.value = 'offline'
      mountChannelManager()
      await nextTick()

      expect(root.querySelector('[data-testid="channel-card"]')).toBeTruthy()
      expect(root.textContent).toContain('orchestration.refreshChannelsFailed')
      expect(root.textContent).not.toContain('orchestration.loadChannelsFailed')
      expect(root.textContent).not.toContain('common.retry')
    })

    it('加载成功但无渠道时显示空态，加载中显示骨架', async () => {
      listStatusByType.value.chat = { loaded: false, error: '' }
      mountChannelManager('chat')
      await nextTick()
      expect(root.querySelector('[data-testid="skeleton"]')).toBeTruthy()
      expect(root.textContent).not.toContain('orchestration.noActiveChannels')

      listStatusByType.value.chat = { loaded: true, error: '' }
      await nextTick()
      expect(root.querySelector('[data-testid="skeleton"]')).toBeNull()
      expect(root.textContent).toContain('orchestration.noActiveChannels')
    })
  })

  function mountChannelManager(type: ManagedChannelType = 'messages') {
    currentType = ref(type)
    app = createApp(
      defineComponent({
        setup() {
          return () => h(ChannelManager, { type: currentType.value })
        }
      })
    )
    app.mount(root)
  }

  async function updateProps(props: { type: ManagedChannelType }) {
    currentType.value = props.type
    await nextTick()
    await Promise.resolve()
  }

  function clickButton(text: string) {
    const button = [...root.querySelectorAll('button')].find(item => item.textContent?.trim() === text)
    expect(button).toBeTruthy()
    button!.click()
  }
})

function encodedTimeZone() {
  return encodeURIComponent(Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC')
}

function createStatsResponse(dataPoints: Array<Record<string, unknown>> = []) {
  return {
    dataPoints,
    modelDataPoints: undefined,
    summary: {
      totalRequests: 0,
      avgSuccessRate: 100,
      totalInputTokens: 0,
      totalOutputTokens: 0,
      totalCacheReadTokens: 0,
      totalCacheCreationTokens: 0,
      intervalSeconds: 300
    }
  }
}

function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>(res => {
    resolve = res
  })
  return { promise, resolve }
}
