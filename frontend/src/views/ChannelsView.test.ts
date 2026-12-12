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

async function mountView() {
  const pinia = createPinia()
  setActivePinia(pinia)
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/channels/:type', component: ChannelsView }]
  })
  await router.push('/channels/images')
  const wrapper = mount(ChannelsView, {
    props: { type: 'images' },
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
  return { wrapper, store: useChannelStore(pinia) }
}

describe('ChannelsView 渠道加载状态', () => {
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
