// @vitest-environment jsdom
import { createPinia } from 'pinia'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { API_BASE, ApiError, api, type Channel, type ChannelKind } from '../services/api'
import { useChannelStore } from '../stores/channel'
import { useAppController } from './useAppController'
import i18n from '../i18n/vue-i18n'

vi.mock('vuetify', () => ({ useTheme: () => ({ change() {} }) }))

const row = (name: string, index = 0): Channel => ({
  name, index, channelUid: name, serviceType: 'openai', baseUrl: 'https://example.test',
  apiKeys: [name + '-key'], status: 'active',
})
const stats = { activeChannelCount: 1, multiChannelMode: false, traceAffinityCount: 0,
  traceAffinityTTL: '30m', failureThreshold: 50, windowSize: 10 }
const dashboard = (channels: Channel[]) => ({ channels, metrics: [], stats })
const wire = vi.fn<typeof fetch>()

enableAutoUnmount(afterEach)
beforeEach(() => {
  window.history.replaceState(null, '', '/?ccx_desktop=1')
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }))
  vi.stubGlobal('fetch', wire.mockReset().mockImplementation(() => { throw new Error('未配置的请求') }))
  vi.spyOn(api, 'getChannelDashboard').mockImplementation(async (kind = 'messages') => dashboard([row(kind)]))
  vi.spyOn(api, 'getChannelCapabilitySnapshot').mockRejectedValue(new ApiError('no snapshot', 404))
})
afterEach(() => { vi.restoreAllMocks(); vi.unstubAllGlobals() })

async function openPage(protocol: ChannelKind = 'messages') {
  const pinia = createPinia()
  const router = createRouter({ history: createMemoryHistory(), routes: [
    { path: '/channels/:type', component: {} }, { path: '/site-onboarding', component: {} },
  ] })
  await router.push('/channels/' + protocol)
  let app!: ReturnType<typeof useAppController>
  mount(defineComponent({ setup() { app = useAppController(); return () => h('div') } }),
    { global: { plugins: [pinia, router, i18n] } })
  const store = useChannelStore(pinia)
  await store.refreshChannels()
  return { app, router, store }
}

it.each(['messages', 'responses', 'chat', 'gemini', 'images', 'vectors'] as const)(
  '新增 %s Key 使用通用 API 并固定打开时协议',
  async protocol => {
    const { app, router } = await openPage(protocol)
    const add = vi.spyOn(api, 'addChannelApiKey').mockResolvedValue()
    app.dialogStore.openAddKeyModal(0)
    app.dialogStore.newApiKey = '  sk-new  '
    await app.addApiKey()
    expect(add).toHaveBeenCalledWith(protocol, 0, 'sk-new')
    expect(router.currentRoute.value.params.type).toBe(protocol)
  }
)

it.each(['/channels/chat', '/channels/messages?tab=subagent', '/site-onboarding'])(
  '经 %s 返回后旧编辑、删除确认和能力复制均失效', async destination => {
    const { app, router, store } = await openPage()
    await app.testChannelCapability(0)
    app.editChannel(store.currentChannelsData.channels[0])
    const source = app.dialogStore.editingChannel
    const removal = app.deleteChannel(0, 'messages')
    expect(app.dialogStore.showConfirmDialog).toBe(true)
    expect(app.dialogStore.showEditChannelModal).toBe(true)
    expect(app.showCapabilityTestDialog.value).toBe(true)
    await router.push(destination)
    expect(app.dialogStore.showConfirmDialog).toBe(false)
    expect(app.dialogStore.showEditChannelModal).toBe(false)
    expect(app.showCapabilityTestDialog.value).toBe(false)
    await router.push('/channels/messages')
    await removal
    app.dialogStore.resolveConfirm(true)
    app.openAddChannelModal()
    await app.saveChannel(row('old draft'), { sourceChannel: source })
    await app.handleCopyToTab('responses')
    expect(wire).not.toHaveBeenCalled()
  })

it('确认期间插入同名新渠道，旧删除和编辑都不写入', async () => {
  const { app, store } = await openPage()
  app.editChannel(store.currentChannelsData.channels[0])
  const removal = app.deleteChannel(0, 'messages')
  expect(app.dialogStore.confirmChannelUid).toBe('messages')
  expect(app.dialogStore.confirmDialogMessage).toContain('messages')
  vi.mocked(api.getChannelDashboard).mockResolvedValueOnce(dashboard([
    { ...row('messages'), channelUid: 'replacement' }, row('messages', 1),
  ]))
  await store.refreshChannels()
  app.dialogStore.resolveConfirm(true)
  await removal
  await app.saveChannel(row('draft'))
  expect(wire).not.toHaveBeenCalled()
})

it('确认前已换源、缺 UID 或用户取消时均不发删除请求', async () => {
  const { app, store } = await openPage()
  await app.deleteChannel(0, 'old-uid')
  expect(app.dialogStore.showConfirmDialog).toBe(false)
  const removal = app.deleteChannel(0, 'messages')
  app.dialogStore.resolveConfirm(false)
  await removal
  vi.mocked(api.getChannelDashboard).mockResolvedValueOnce(dashboard([{ ...row('legacy'), channelUid: undefined }]))
  await store.refreshChannels()
  await app.deleteChannel(0)
  expect(app.dialogStore.showConfirmDialog).toBe(false)
  expect(wire).not.toHaveBeenCalled()
})

it.each(['messages','chat','responses','gemini','images','vectors'] as const)(
  '%s 删除在线路上携带确认时的 UID', async kind => {
    const { app, store } = await openPage(kind)
    const uid = 'channel/+?&='
    vi.mocked(api.getChannelDashboard).mockResolvedValueOnce(dashboard([{ ...row('source'), channelUid: uid }]))
    await store.refreshChannels()
    wire.mockResolvedValueOnce(Response.json({}))
    const removal = app.deleteChannel(0, uid)
    app.dialogStore.resolveConfirm(true)
    await removal
    expect(wire).toHaveBeenCalledTimes(1)
    const [[url, init]] = wire.mock.calls
    const target = new URL(String(url), location.origin)
    expect(target.pathname).toBe(new URL(API_BASE + '/' + kind + '/channels/0', location.origin).pathname)
    expect(target.searchParams.get('expectedChannelUid')).toBe(uid)
    expect(init?.method).toBe('DELETE')
  })

it('同页刷新保留同 UID 的正常编辑，替换索引后复制仍使用原配置', async () => {
  const { app, store } = await openPage()
  const update = vi.spyOn(api, 'updateChannel').mockResolvedValue()
  const copy = vi.spyOn(api, 'addChannel').mockResolvedValue()
  app.editChannel(store.currentChannelsData.channels[0])
  await store.refreshChannels()
  await app.saveChannel(row('edited'))
  expect(update).toHaveBeenCalledWith('messages', 0, expect.objectContaining({ name: 'edited' }))
  await app.testChannelCapability(0)
  vi.mocked(api.getChannelDashboard).mockResolvedValueOnce(dashboard([row('replacement')]))
  await store.refreshChannels()
  await app.handleCopyToTab('responses')
  expect(copy).toHaveBeenCalledWith('responses', expect.objectContaining({ name: 'messages', apiKeys: ['messages-key'] }))
})

it('切回同页重开后，旧能力快照失败不会关闭新弹窗', async () => {
  const { app, router, store } = await openPage()
  let reject!: (error: Error) => void
  vi.mocked(api.getChannelCapabilitySnapshot).mockImplementationOnce(() => new Promise((_resolve, fail) => { reject = fail }))
  const old = app.testChannelCapability(0)
  await router.push('/channels/chat')
  await router.push('/channels/messages')
  await store.refreshChannels()
  await app.testChannelCapability(0)
  reject(new ApiError('old snapshot', 401))
  await old
  await flushPromises()
  expect(app.showCapabilityTestDialog.value).toBe(true)
  expect(app.capabilityTestChannel.value?.channelUid).toBe('messages')
})
