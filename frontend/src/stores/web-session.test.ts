// @vitest-environment jsdom
import { createPinia, setActivePinia } from 'pinia'
import { defineComponent, h, nextTick } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api, type Channel } from '../services/api'
import { useAppController } from '../composables/useAppController'
import ChannelOrchestration from '../components/ChannelOrchestration.vue'
import { useAuthStore } from './auth'
import { useChannelStore } from './channel'
import { usePreferencesStore } from './preferences'

vi.mock('vuetify', () => ({ useTheme: () => ({ change() {} }) }))
vi.mock('../i18n', async original => ({
  ...(await original<typeof import('../i18n')>()),
  useI18n: () => ({ t: (key: string) => key })
}))

function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>(done => {
    resolve = done
  })
  return { promise, resolve }
}

const channel = (name: string): Channel => ({
  index: 0,
  name,
  channelUid: name,
  status: 'suspended',
  serviceType: 'openai',
  baseUrl: '',
  apiKeys: []
})
const stats = {
  activeChannelCount: 1,
  multiChannelMode: false,
  traceAffinityCount: 0,
  traceAffinityTTL: '30m',
  failureThreshold: 50,
  windowSize: 10
}
const dashboard = (name: string) => ({ channels: [channel(name)], metrics: [], stats })
const wire = vi.fn<typeof fetch>()

enableAutoUnmount(afterEach)
beforeEach(() => {
  setActivePinia(createPinia())
  window.history.replaceState(null, '', '/?ccx_desktop=1')
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }))
  vi.stubGlobal(
    'fetch',
    wire.mockReset().mockImplementation(() => {
      throw new Error('未配置的模拟请求')
    })
  )
})
afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

async function openClient(savedKey?: string) {
  const pinia = createPinia()
  if (savedKey) useAuthStore(pinia).setApiKey(savedKey)
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/channels/:type', component: {} }] })
  await router.push('/channels/images')
  let controller!: ReturnType<typeof useAppController>
  mount(
    defineComponent({
      setup() {
        controller = useAppController()
        return () => h('div')
      }
    }),
    {
      global: { plugins: [pinia, router] }
    }
  )
  await flushPromises()
  return { controller, auth: useAuthStore(pinia), store: useChannelStore(pinia), pinia }
}

describe('Web 登录会话', () => {
  it.each(['json', 'csv'] as const)('%s 的旧 401 在相同密钥重新登录后不能清除新会话', async format => {
    const auth = useAuthStore()
    auth.setApiKey('fixture')
    const paused = deferred<Response>()
    wire.mockReturnValueOnce(paused.promise)
    const read = format === 'json' ? api.getChannels() : api.downloadUsageReport('2026-01', '', 'day')
    auth.clearAuth()
    auth.setApiKey('fixture')
    const version = auth.sessionVersion
    paused.resolve(Response.json({ error: 'expired' }, { status: 401 }))
    await expect(read).rejects.toMatchObject({ name: 'AbortError' })
    expect(auth.apiKey).toBe('fixture')
    expect(auth.sessionVersion).toBe(version)
  })

  it.each(['json', 'csv'] as const)('%s 已收到响应头，旧响应体仍随会话失效', async format => {
    const auth = useAuthStore()
    auth.setApiKey('fixture')
    const paused = deferred<void>()
    const response = new Response()
    const body =
      format === 'json'
        ? vi.spyOn(response, 'text').mockImplementation(async () => {
            await paused.promise
            return '{}'
          })
        : vi.spyOn(response, 'blob').mockImplementation(async () => {
            await paused.promise
            return new Blob()
          })
    wire.mockResolvedValueOnce(response)
    const read = format === 'json' ? api.getChannels() : api.downloadUsageReport('2026-01', '', 'day')
    await flushPromises()
    expect(body).toHaveBeenCalledOnce()
    auth.clearAuth()
    paused.resolve()
    await expect(read).rejects.toMatchObject({ name: 'AbortError' })
  })

  it('401 响应头立即注销，迟到的错误体不会关闭后续登录', async () => {
    const auth = useAuthStore()
    auth.setApiKey('fixture')
    const paused = deferred<string>()
    const response = new Response(null, { status: 401 })
    vi.spyOn(response, 'text').mockReturnValueOnce(paused.promise)
    wire.mockResolvedValueOnce(response)
    const read = api.getChannels()
    await flushPromises()
    expect(auth.isAuthenticated).toBe(false)
    auth.setApiKey('fixture')
    paused.resolve('expired')
    await expect(read).rejects.toMatchObject({ name: 'AbortError' })
    expect(auth.isAuthenticated).toBe(true)
  })

  it.each(['注销', 'JSON 401', 'CSV 401'] as const)('%s 清空缓存并让新会话独立调度刷新', async cause => {
    const { auth, store, controller } = await openClient()
    auth.setApiKey('first')
    const old = deferred<ReturnType<typeof dashboard>>()
    const fresh = deferred<ReturnType<typeof dashboard>>()
    const reads = vi
      .spyOn(api, 'getChannelDashboard')
      .mockResolvedValueOnce(dashboard('old'))
      .mockReturnValueOnce(old.promise)
      .mockReturnValueOnce(fresh.promise)
      .mockResolvedValueOnce(dashboard('final'))
    await store.refreshChannels()
    const previous = [store.refreshChannels(), store.refreshChannels()]
    if (cause === '注销') controller.handleLogout()
    else {
      wire.mockResolvedValueOnce(Response.json({}, { status: 401 }))
      const read = cause === 'JSON 401' ? api.getChannels() : api.downloadUsageReport('2026-01', '', 'day')
      await expect(read).rejects.toMatchObject({ status: 401 })
    }
    expect(auth.isAuthenticated).toBe(false)
    expect(store.currentChannelsData.channels).toEqual([])
    auth.setApiKey('second')
    const current = store.refreshChannels()
    expect(reads).toHaveBeenCalledTimes(3)
    old.resolve(dashboard('late'))
    await Promise.all(previous)
    const queued = store.refreshChannels()
    expect(reads).toHaveBeenCalledTimes(3)
    expect(store.currentChannelsData.channels).toEqual([])
    fresh.resolve(dashboard('new'))
    await Promise.all([current, queued])
    expect(reads).toHaveBeenCalledTimes(4)
    expect(store.currentChannelsData.channels[0].name).toBe('final')
  })

  it('旧登录失败不能结束新登录；当前 401 正常计入尝试次数', async () => {
    const { auth, controller } = await openClient()
    const old = deferred<Response>()
    const fresh = deferred<Response>()
    wire.mockReturnValueOnce(old.promise).mockReturnValueOnce(fresh.promise)
    auth.setAuthKeyInput('fixture')
    const first = controller.handleAuthSubmit()
    controller.handleLogout()
    auth.setAuthKeyInput('fixture')
    const second = controller.handleAuthSubmit()
    old.resolve(Response.json({}, { status: 401 }))
    await first
    expect(auth.authLoading).toBe(true)
    expect(auth.isAuthenticated).toBe(true)
    expect(auth.authAttempts).toBe(0)
    fresh.resolve(Response.json({}, { status: 401 }))
    await second
    expect(auth.isAuthenticated).toBe(false)
    expect(auth.authAttempts).toBe(1)
    expect(auth.authLoading).toBe(false)
  })

  it.each(['登录先返回', '面板先返回'])('并发 401 在%s时只记录一次登录失败', async order => {
    const { auth, controller } = await openClient()
    const verify = deferred<Response>()
    const panel = deferred<Response>()
    wire.mockReturnValueOnce(verify.promise).mockReturnValueOnce(panel.promise)
    auth.setAuthKeyInput('fixture')
    const login = controller.handleAuthSubmit()
    const refresh = controller.refreshChannels()
    const unauthorized = () => Response.json({}, { status: 401 })
    if (order === '登录先返回') {
      verify.resolve(unauthorized())
      await login
      panel.resolve(unauthorized())
    } else {
      panel.resolve(unauthorized())
      await refresh
      verify.resolve(unauthorized())
    }
    await Promise.all([login, refresh])
    expect(auth.isAuthenticated).toBe(false)
    expect(auth.authAttempts).toBe(1)
    expect(auth.authError).toBe('toast.accessKeyInvalidRemaining')
  })

  it('手动刷新收到当前会话的 401 时，登录框显示凭证失效且不计入尝试', async () => {
    const { auth, controller } = await openClient()
    auth.setApiKey('fixture')
    auth.setAuthError('')
    wire.mockResolvedValueOnce(Response.json({}, { status: 401 }))
    await controller.refreshChannels()
    expect(controller.showAuthDialog.value).toBe(true)
    expect(auth.authError).toBeTruthy()
    expect(auth.authAttempts).toBe(0)
  })

  it('注销后完成的删除不会触发新会话刷新', async () => {
    const { auth, store, controller } = await openClient()
    auth.setApiKey('fixture')
    const paused = deferred<void>()
    const remove = vi.spyOn(api, 'deleteChannel').mockReturnValueOnce(paused.promise)
    const read = vi.spyOn(api, 'getChannelDashboard').mockResolvedValueOnce(dashboard('source'))
    await store.refreshChannels()
    read.mockClear()
    const work = controller.deleteChannel(0)
    controller.dialogStore.resolveConfirm(true)
    await flushPromises()
    expect(remove).toHaveBeenCalledOnce()
    controller.handleLogout()
    auth.setApiKey('fixture')
    paused.resolve()
    await work
    expect(read).not.toHaveBeenCalled()
  })

  it('自动登录的旧 dashboard 返回后不会继续初始化或重启轮询', async () => {
    wire.mockResolvedValueOnce(Response.json({ current: -1, channels: [] }))
    const paused = deferred<ReturnType<typeof dashboard>>()
    const read = vi.spyOn(api, 'getChannelDashboard').mockReturnValueOnce(paused.promise)
    const fuzzy = vi.spyOn(api, 'getFuzzyMode')
    const { auth, store, controller } = await openClient('fixture')
    await vi.waitFor(() => expect(read).toHaveBeenCalledOnce())
    controller.handleLogout()
    auth.setApiKey('fixture')
    const start = vi.spyOn(store, 'startAutoRefresh')
    paused.resolve(dashboard('old'))
    await flushPromises()
    expect(fuzzy).not.toHaveBeenCalled()
    expect(start).not.toHaveBeenCalled()
    expect(store.currentChannelsData.channels).toEqual([])
  })

  it.each(['添加', '读回', '排序'] as const)('快速添加在%s途中注销后停止续写', async stage => {
    const { auth, store, controller, pinia } = await openClient()
    auth.setApiKey('fixture')
    usePreferencesStore(pinia).setNewChannelPlacement('top')
    const paused = deferred<void>()
    vi.spyOn(api, 'addChannel').mockImplementation(async () => {
      if (stage === '添加') await paused.promise
    })
    const read = vi.spyOn(api, 'getChannelDashboard').mockImplementation(async () => {
      if (stage === '读回') await paused.promise
      return dashboard('created')
    })
    const order = vi.spyOn(api, 'reorderChannels').mockImplementation(async () => {
      if (stage === '排序') await paused.promise
    })
    const promote = vi.spyOn(api, 'setChannelPromotion').mockResolvedValue()
    const work = store.saveChannel(channel('created'), null, { isQuickAdd: true })
    await flushPromises()
    controller.handleLogout()
    auth.setApiKey('fixture')
    paused.resolve()
    await expect(work).rejects.toMatchObject({ name: 'AbortError' })
    expect(read).toHaveBeenCalledTimes(stage === '添加' ? 0 : 1)
    expect(order).toHaveBeenCalledTimes(stage === '排序' ? 1 : 0)
    expect(promote).not.toHaveBeenCalled()
  })
})

describe('促销续写', () => {
  it.each(['切协议', '恢复中注销'] as const)('%s 时仅原会话可以继续', async step => {
    const pinia = createPinia()
    const auth = useAuthStore(pinia)
    auth.setApiKey('fixture')
    const paused = deferred<void>()
    const resume = vi.spyOn(api, 'resumeChannel').mockImplementation(async () => {
      await paused.promise
      return { success: true, message: 'ok' }
    })
    // 促销不再改写渠道状态：熔断渠道恢复后仍按原 status 保存。
    const status = vi.spyOn(api, 'setChannelStatus').mockResolvedValue()
    const promotion = vi.spyOn(api, 'setChannelPromotion').mockResolvedValue()
    const box = { template: '<div><slot /></div>' }
    const metric = {
      channelIndex: 0,
      requestCount: 1,
      successCount: 1,
      failureCount: 0,
      successRate: 100,
      errorRate: 0,
      consecutiveFailures: 0,
      latency: 0,
      circuitState: 'open' as const
    }
    const wrapper = mount(ChannelOrchestration, {
      props: {
        channels: [{ ...channel('source'), status: 'active' }],
        currentChannelIndex: -1,
        channelType: 'images',
        dashboardMetrics: [metric],
        dashboardStats: stats
      },
      global: {
        plugins: [pinia],
        stubs: {
          VCard: box,
          VCardTitle: box,
          VAvatar: box,
          VChip: box,
          VIcon: box,
          VList: box,
          VListItemTitle: box,
          VExpandTransition: box,
          VDivider: true,
          VBtn: box,
          VTextField: true,
          VTooltip: true,
          VMenu: box,
          VProgressCircular: true,
          VListItem: { template: '<button><slot /></button>' },
          ChannelStatusBadge: true,
          ChannelLogsDialog: true,
          draggable: {
            props: ['modelValue'],
            template:
              '<div><slot v-for="(element,index) in modelValue" name="item" :element="element" :index="index" /></div>'
          }
        }
      }
    })
    await wrapper
      .findAll('button')
      .find(button => button.text() === 'orchestration.promotion')!
      .trigger('click')
    expect(resume.mock.calls).toEqual([['images', 0, 'source']])
    await wrapper.setProps({ channelType: 'vectors' })
    if (step !== '切协议') {
      auth.clearAuth()
      auth.setApiKey('fixture')
    }
    await nextTick()
    paused.resolve()
    await flushPromises()
    expect(status).not.toHaveBeenCalled()
    expect(promotion.mock.calls).toEqual(step === '切协议' ? [['images', 0, 300, 'source']] : [])
    expect(wrapper.emitted('success')).toBeUndefined()
    expect(wrapper.emitted('error')).toBeUndefined()
  })
})
