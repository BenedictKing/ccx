// @vitest-environment jsdom
import { createPinia } from 'pinia'
import { defineComponent, h, nextTick } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { API_BASE, ApiError, api, type Channel, type ChannelKind } from '../services/api'
import { useChannelStore } from '../stores/channel'
import { useAppController } from './useAppController'
import { useEditChannelModal } from './useEditChannelModal'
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
  return { app, router, store, pinia }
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

it('会话失效立即清空能力测试，迟到的启动结果和旧弹窗动作均失效', async () => {
  const { app, store } = await openPage()
  app.authStore.setApiKey('first')
  await store.refreshChannels()
  await app.testChannelCapability(0)
  let finish!: () => void
  vi.spyOn(api, 'startChannelCapabilityTest').mockImplementationOnce(() =>
    new Promise(resolve => { finish = () => resolve({ jobId: 'old-job' }) }))
  const starting = app.handleTestCapabilityProtocol('messages')
  app.startCapabilityPolling('messages', 0, 'old-poller')
  wire.mockResolvedValueOnce(Response.json({}, { status: 401 }))
  await expect(api.getChannels()).rejects.toMatchObject({ status: 401 })
  expect(app.showCapabilityTestDialog.value).toBe(false)
  expect(app.capabilityTestChannel.value).toBeNull()
  expect(app.capabilityTestChannelName.value).toBe('')
  expect(app.capabilityTestJob.value).toBeNull()
  expect(app.capabilityPollers.value).toEqual({})
  app.authStore.setApiKey('second')
  await app.handleCopyToTab('responses')
  await app.handleTestCapabilityProtocol('messages')
  await app.handleCancelCapabilityTest()
  await app.handleRetryCapabilityModel('messages', 'fixture')
  expect(wire).toHaveBeenCalledTimes(1)
  expect(api.startChannelCapabilityTest).toHaveBeenCalledOnce()
  await store.refreshChannels()
  await app.testChannelCapability(0)
  finish()
  await starting
  expect(app.capabilityTestJobId.value).toBe('')
  expect(app.capabilityPollers.value).toEqual({})
})

it('同 UID 的绑定和解绑读回只更新已提交字段，保留编辑草稿和提交来源', async () => {
  const { app, store, pinia, router } = await openPage()
  const save = vi.fn()
  let editor!: ReturnType<typeof useEditChannelModal>
  mount(defineComponent({ setup() {
    editor = useEditChannelModal({
      get show() { return app.dialogStore.showEditChannelModal },
      get channel() { return app.dialogStore.editingChannel },
      channelType: 'messages',
    }, save)
    return () => h('div')
  } }), { global: { plugins: [pinia, router, i18n] } })
  app.editChannel(store.currentChannelsData.channels[0])
  await nextTick()
  const source = app.dialogStore.editingChannel
  const key = 'messages-key'
  editor.form.name = '草稿名'
  editor.form.apiKeys.push('draft-key')
  editor.form.apiKeyConfigs = [{ key, weight: 4 }]
  editor.form.groupMultiplier = 7
  await app.refreshChannels()
  expect(editor.form.groupMultiplier).toBe(7)
  const binding = { key, quotaGroup: 'site/vip', sourceAccountUid: 'site', sourceRemoteTokenId: 10 }
  vi.mocked(api.getChannelDashboard).mockResolvedValueOnce(dashboard([
    row('replacement'),
    { ...row('messages', 1), siteAccountUid: 'site', siteGroup: 'vip', groupMultiplier: 2, apiKeyConfigs: [binding] },
  ]))
  await app.refreshChannels()
  expect(app.dialogStore.editingChannel).toBe(source)
  expect(app.editingBindingChannel.value?.index).toBe(1)
  expect(source).toMatchObject({ siteGroup: 'vip', siteAccountUid: 'site', apiKeyConfigs: [binding] })
  expect(editor.managedMultiplier.value).toBe(true)
  expect(editor.form.groupMultiplier).toBe(2)
  expect(editor.form.apiKeyConfigs).toEqual([{ ...binding, weight: 4 }])
  editor.formRef.value = { validate: async () => ({ valid: true }) }
  await editor.handleSubmit()
  expect(save).toHaveBeenLastCalledWith('save', expect.objectContaining({
    name: '草稿名', apiKeys: [key, 'draft-key'], apiKeyConfigs: [expect.objectContaining(binding)],
  }), { sourceChannel: source })
  await app.refreshChannels()
  expect(source.siteAccountUid).toBeUndefined()
  expect(source.siteGroup).toBeUndefined()
  expect(editor.managedMultiplier.value).toBe(false)
  expect(editor.form.apiKeyConfigs?.[0].sourceAccountUid).toBeUndefined()
  expect(editor.form.apiKeyConfigs?.[0].weight).toBe(4)
  expect(editor.form.name).toBe('草稿名')
  vi.mocked(api.getChannelDashboard).mockResolvedValueOnce(dashboard([{ ...row('replacement'), siteGroup: 'other' }]))
  await app.refreshChannels()
  expect(app.editingBindingChannel.value).toBeUndefined()
  expect(source.siteGroup).toBeUndefined()
})
