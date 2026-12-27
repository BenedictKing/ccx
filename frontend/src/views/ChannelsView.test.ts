// @vitest-environment jsdom
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api, type Channel } from '../services/api'
import { useChannelStore } from '../stores/channel'
import ChannelsView from './ChannelsView.vue'

vi.mock('../i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const channel = (name: string): Channel => ({
  index: 0,
  name,
  channelUid: name,
  status: 'active',
  serviceType: 'openai',
  baseUrl: '',
  apiKeys: []
})
const dashboard = (channels: Channel[]) => ({
  channels,
  metrics: [],
  stats: {
    activeChannelCount: channels.length,
    multiChannelMode: false,
    traceAffinityCount: 0,
    traceAffinityTTL: '30m',
    failureThreshold: 50,
    windowSize: 10
  }
})

enableAutoUnmount(afterEach)
beforeEach(() => {
  setActivePinia(createPinia())
  vi.spyOn(api, 'getChannelDashboard').mockReset()
})
afterEach(() => vi.restoreAllMocks())

async function mountView(navigated = true) {
  const pinia = createPinia()
  setActivePinia(pinia)
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/channels/:type', component: ChannelsView }]
  })
  if (navigated) await router.push('/channels/images')
  const wrapper = mount(ChannelsView, {
    props: { type: navigated ? 'images' : 'messages' },
    global: {
      plugins: [pinia, router],
      stubs: {
        ChannelOrchestration: {
          props: ['channels'],
          template: '<div class="channel-list">{{ channels.map(channel => channel.name).join(",") }}</div>'
        },
        SubagentRoutingPanel: true,
        RoutingModeToggle: true,
        VSkeletonLoader: { template: '<div class="loading-stub" />' },
        VAlert: { template: '<div class="refresh-alert"><slot /></div>' },
        VCard: { template: '<div><slot /></div>' },
        VIcon: true,
        VAvatar: true,
        VBtn: { emits: ['click'], template: '<button @click="$emit(\'click\')"><slot /></button>' }
      }
    }
  })
  return { wrapper, router, store: useChannelStore(pinia) }
}

describe('ChannelsView 渠道加载状态', () => {
  // 路由就绪前 params.type 为空，activeTab 已回落到 messages：协议不变，只有页面版本变化。
  it.each(['成功', '失败'] as const)('首次路由就绪前的读取%s返回后立即补读，不等下一轮轮询', async outcome => {
    let settle!: () => void
    const early = new Promise<ReturnType<typeof dashboard>>((resolve, reject) => {
      settle = () => (outcome === '成功' ? resolve(dashboard([channel('early')])) : reject(new Error('early')))
    })
    const read = vi
      .mocked(api.getChannelDashboard)
      .mockReturnValueOnce(early)
      .mockResolvedValueOnce(dashboard([channel('current')]))
    const { wrapper, router, store } = await mountView(false)
    const refresh = store.refreshChannels()
    await router.push('/channels/messages')
    settle()
    await refresh
    await flushPromises()

    expect(read.mock.calls).toEqual([['messages'], ['messages']])
    expect(store.currentLoadState).toBe('ready')
    expect(wrapper.find('.channel-list').text()).toBe('current')
  })

  it('首次加载失败显示错误与重试而非空态，重试成功后显示列表', async () => {
    const read = vi.mocked(api.getChannelDashboard).mockRejectedValueOnce(new Error('network down'))
    const { wrapper, store } = await mountView()
    expect(wrapper.find('.loading-stub').exists()).toBe(true)
    expect(wrapper.text()).not.toContain('channels.empty.title')

    await expect(store.refreshChannels()).rejects.toThrow('network down')
    expect(store.currentLoadState).toBe('error')
    expect(wrapper.text()).toContain('channels.load.failed')
    expect(wrapper.text()).toContain('network down')
    expect(wrapper.text()).toContain('channels.load.retry')
    expect(wrapper.text()).not.toContain('channels.empty.title')

    read.mockResolvedValueOnce(dashboard([channel('A')]))
    await wrapper
      .findAll('button')
      .find(button => button.text() === 'channels.load.retry')!
      .trigger('click')
    await flushPromises()
    expect(read).toHaveBeenCalledTimes(2)
    expect(store.currentLoadState).toBe('ready')
    expect(wrapper.find('.channel-list').text()).toBe('A')
    expect(wrapper.text()).not.toContain('channels.load.failed')
    expect(wrapper.text()).not.toContain('channels.empty.title')
  })

  it('已有列表时后台刷新失败保留列表并提示刷新失败', async () => {
    const read = vi.mocked(api.getChannelDashboard).mockResolvedValueOnce(dashboard([channel('A')]))
    const { wrapper, store } = await mountView()
    await store.refreshChannels()
    read.mockRejectedValueOnce(new Error('offline'))
    await expect(store.refreshChannels()).rejects.toThrow('offline')

    expect(store.currentLoadState).toBe('ready')
    expect(wrapper.find('.channel-list').text()).toBe('A')
    expect(wrapper.text()).toContain('channels.load.refreshFailed')
    expect(wrapper.text()).not.toContain('channels.load.failed')
    expect(wrapper.text()).not.toContain('channels.empty.title')
  })

  it('已有空态时后台刷新失败仍保留空态而非错误页', async () => {
    const read = vi.mocked(api.getChannelDashboard).mockResolvedValueOnce(dashboard([]))
    const { wrapper, store } = await mountView()
    await store.refreshChannels()
    read.mockRejectedValueOnce(new Error('offline'))
    await expect(store.refreshChannels()).rejects.toThrow('offline')

    expect(store.currentLoadState).toBe('empty')
    expect(wrapper.text()).toContain('channels.empty.title')
    expect(wrapper.text()).toContain('channels.load.refreshFailed')
    expect(wrapper.text()).not.toContain('channels.load.failed')
    expect(wrapper.text()).not.toContain('channels.load.retry')
  })
})
