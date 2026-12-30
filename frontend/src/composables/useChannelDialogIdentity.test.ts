// @vitest-environment jsdom
import { createPinia } from 'pinia'
import { defineComponent, h, nextTick } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { API_BASE, ApiError, api, type Channel, type ChannelKind } from '../services/api'
import { useChannelStore } from '../stores/channel'
import { useAppController } from './useAppController'
import { useEditChannelModal } from './useEditChannelModal'
import i18n from '../i18n/vue-i18n'

vi.mock('vuetify', () => ({ useTheme: () => ({ change() {} }) }))

const row = (name: string, index = 0): Channel => ({
  name,
  index,
  channelUid: name,
  serviceType: 'openai',
  baseUrl: 'https://example.test',
  apiKeys: [name + '-key'],
  status: 'active'
})
const stats = {
  activeChannelCount: 1,
  multiChannelMode: false,
  traceAffinityCount: 0,
  traceAffinityTTL: '30m',
  failureThreshold: 50,
  windowSize: 10
}
const dashboard = (channels: Channel[]) => ({ channels, metrics: [], stats })
const wire = vi.fn<typeof fetch>()

enableAutoUnmount(afterEach)
beforeEach(() => {
  window.history.replaceState(null, '', '/?ccx_desktop=1')
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }))
  vi.stubGlobal(
    'fetch',
    wire.mockReset().mockImplementation(() => {
      throw new Error('未配置的请求')
    })
  )
  vi.spyOn(api, 'getChannelDashboard').mockImplementation(async (kind = 'messages') => dashboard([row(kind)]))
  vi.spyOn(api, 'getChannelCapabilitySnapshot').mockRejectedValue(new ApiError('no snapshot', 404))
})
afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

async function openPage(protocol: ChannelKind = 'messages') {
  const pinia = createPinia()
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/channels/:type', component: {} },
      { path: '/site-onboarding', component: {} }
    ]
  })
  await router.push('/channels/' + protocol)
  let app!: ReturnType<typeof useAppController>
  mount(
    defineComponent({
      setup() {
        app = useAppController()
        return () => h('div')
      }
    }),
    { global: { plugins: [pinia, router, i18n] } }
  )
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
    expect(add).toHaveBeenCalledWith(protocol, 0, 'sk-new', protocol)
    expect(router.currentRoute.value.params.type).toBe(protocol)
  }
)

it.each(['/channels/chat', '/channels/messages?tab=subagent', '/site-onboarding'])(
  '经 %s 返回后旧编辑、删除确认和能力复制均失效',
  async destination => {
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
  }
)

it('确认期间插入同名新渠道，旧删除和编辑都不写入', async () => {
  const { app, store } = await openPage()
  app.editChannel(store.currentChannelsData.channels[0])
  const removal = app.deleteChannel(0, 'messages')
  expect(app.dialogStore.confirmChannelUid).toBe('messages')
  expect(app.dialogStore.confirmDialogMessage).toContain('messages')
  vi.mocked(api.getChannelDashboard).mockResolvedValueOnce(
    dashboard([{ ...row('messages'), channelUid: 'replacement' }, row('messages', 1)])
  )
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

it.each(['messages', 'chat', 'responses', 'gemini', 'images', 'vectors'] as const)(
  '%s 删除在线路上携带确认时的 UID',
  async kind => {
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
    const target = new URL(String(url), window.location.origin)
    expect(target.pathname).toBe(new URL(API_BASE + '/' + kind + '/channels/0', window.location.origin).pathname)
    expect(target.searchParams.get('expectedChannelUid')).toBe(uid)
    expect(init?.method).toBe('DELETE')
  }
)

it('同页刷新保留同 UID 的正常编辑，替换索引后复制仍使用原配置', async () => {
  const { app, store } = await openPage()
  const update = vi.spyOn(api, 'updateChannel').mockResolvedValue()
  const copy = vi.spyOn(api, 'addChannel').mockResolvedValue()
  app.editChannel(store.currentChannelsData.channels[0])
  await store.refreshChannels()
  await app.saveChannel(row('edited'))
  expect(update).toHaveBeenCalledWith('messages', 0, expect.objectContaining({ name: 'edited' }), 'messages')
  await app.testChannelCapability(0)
  vi.mocked(api.getChannelDashboard).mockResolvedValueOnce(dashboard([row('replacement')]))
  await store.refreshChannels()
  await app.handleCopyToTab('responses')
  expect(copy).toHaveBeenCalledWith(
    'responses',
    expect.objectContaining({ name: 'messages', apiKeys: ['messages-key'] })
  )
})

it('切回同页重开后，旧能力快照失败不会关闭新弹窗', async () => {
  const { app, router, store } = await openPage()
  let reject!: (error: Error) => void
  vi.mocked(api.getChannelCapabilitySnapshot).mockImplementationOnce(
    () =>
      new Promise((_resolve, fail) => {
        reject = fail
      })
  )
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
  vi.spyOn(api, 'startChannelCapabilityTest').mockImplementationOnce(
    () =>
      new Promise(resolve => {
        finish = () => resolve({ jobId: 'old-job' })
      })
  )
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
  mount(
    defineComponent({
      setup() {
        editor = useEditChannelModal(
          {
            get show() {
              return app.dialogStore.showEditChannelModal
            },
            get channel() {
              return app.dialogStore.editingChannel
            },
            channelType: 'messages'
          },
          save
        )
        return () => h('div')
      }
    }),
    { global: { plugins: [pinia, router, i18n] } }
  )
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
  vi.mocked(api.getChannelDashboard).mockResolvedValueOnce(
    dashboard([
      row('replacement'),
      { ...row('messages', 1), siteAccountUid: 'site', siteGroup: 'vip', groupMultiplier: 2, apiKeyConfigs: [binding] }
    ])
  )
  await app.refreshChannels()
  expect(app.dialogStore.editingChannel).toBe(source)
  expect(app.editingBindingChannel.value?.index).toBe(1)
  expect(source).toMatchObject({ siteGroup: 'vip', siteAccountUid: 'site', apiKeyConfigs: [binding] })
  expect(editor.managedMultiplier.value).toBe(true)
  expect(editor.form.groupMultiplier).toBe(2)
  expect(editor.form.apiKeyConfigs).toEqual([{ ...binding, weight: 4 }])
  editor.formRef.value = { validate: async () => ({ valid: true }) }
  await editor.handleSubmit()
  expect(save).toHaveBeenLastCalledWith(
    'save',
    expect.objectContaining({
      name: '草稿名',
      apiKeys: [key, 'draft-key'],
      apiKeyConfigs: [expect.objectContaining(binding)]
    }),
    {
      sourceChannel: source,
      editPatch: expect.objectContaining({
        name: '草稿名',
        apiKeys: [key, 'draft-key'],
        apiKeyConfigs: [expect.objectContaining({ key, weight: 4 })]
      })
    }
  )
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

// 渠道写接口身份冲突（409 CHANNEL_IDENTITY_CONFLICT）与新增防重复提交。
describe('渠道写接口冲突与防重复提交', () => {
  const conflict = () => new ApiError('渠道身份冲突', 409, { error: '渠道身份冲突', code: 'CHANNEL_IDENTITY_CONFLICT' })
  const conflictMessage = i18n.global.t('toast.channelListChanged')

  it('编辑保存遇到渠道身份冲突时按 UID 重定位，保留草稿与 Key 基线并写回同一渠道', async () => {
    const { app, store, pinia, router } = await openPage()
    const emit = vi.fn((event: string, ...args: unknown[]) => {
      if (event === 'update:show') app.dialogStore.showEditChannelModal = args[0] as boolean
      if (event === 'save') void app.saveChannel(args[0] as Channel, args[1] as { sourceChannel: Channel })
    })
    let editor!: ReturnType<typeof useEditChannelModal>
    mount(
      defineComponent({
        setup() {
          editor = useEditChannelModal(
            {
              get show() {
                return app.dialogStore.showEditChannelModal
              },
              get channel() {
                return app.dialogStore.editingChannel
              },
              get saving() {
                return app.isSavingChannel.value
              },
              channelType: 'messages'
            },
            emit
          )
          return () => h('div')
        }
      }),
      { global: { plugins: [pinia, router, i18n] } }
    )
    app.editChannel(store.currentChannelsData.channels[0])
    await nextTick()
    await flushPromises()
    const source = app.dialogStore.editingChannel
    editor.form.name = 'draft'
    editor.form.apiKeys = ['messages-key', 'draft-key']
    editor.formRef.value = { validate: async () => ({ valid: true }) }

    const update = vi.spyOn(api, 'updateChannel').mockRejectedValueOnce(conflict()).mockResolvedValue()
    vi.mocked(api.getChannelDashboard).mockResolvedValueOnce(
      dashboard([row('replacement'), { ...row('messages', 1), apiKeys: ['server-key'] }])
    )
    await editor.handleSubmit()
    await flushPromises()

    expect(app.dialogStore.showEditChannelModal).toBe(true)
    expect(app.dialogStore.editingChannel).toBe(source)
    expect(source?.index).toBe(1)
    expect(editor.form.name).toBe('draft')
    expect(editor.form.apiKeys).toEqual(['messages-key', 'draft-key'])
    expect(app.toasts.value.map(item => item.message)).toEqual([conflictMessage])
    expect(api.getChannelDashboard).toHaveBeenCalledTimes(2)
    expect(update).toHaveBeenNthCalledWith(
      1,
      'messages',
      0,
      expect.objectContaining({
        name: 'draft',
        apiKeys: ['messages-key', 'draft-key'],
        baseApiKeys: ['messages-key']
      }),
      'messages'
    )

    await editor.handleSubmit()
    await flushPromises()
    expect(update).toHaveBeenNthCalledWith(
      2,
      'messages',
      1,
      expect.objectContaining({
        name: 'draft',
        apiKeys: ['messages-key', 'draft-key'],
        baseApiKeys: ['messages-key']
      }),
      'messages'
    )
    expect(app.dialogStore.showEditChannelModal).toBe(false)
  })

  it('编辑冲突刷新后原 UID 已删除时关闭弹窗并提示渠道已被删除', async () => {
    const { app, store } = await openPage()
    vi.spyOn(api, 'updateChannel').mockRejectedValue(conflict())
    app.editChannel(store.currentChannelsData.channels[0])
    vi.mocked(api.getChannelDashboard).mockResolvedValueOnce(dashboard([row('replacement')]))
    await app.saveChannel(row('draft'))

    expect(app.dialogStore.showEditChannelModal).toBe(false)
    expect(app.dialogStore.editingChannel).toBeNull()
    expect(app.toasts.value.map(item => item.message)).toEqual([i18n.global.t('toast.channelDeleted')])
  })

  it('删除与新增 Key 的渠道身份冲突同样走刷新提示', async () => {
    const { app } = await openPage()
    vi.spyOn(api, 'deleteChannel').mockRejectedValue(conflict())
    const removal = app.deleteChannel(0, 'messages')
    app.dialogStore.resolveConfirm(true)
    await removal
    expect(app.toasts.value.map(item => item.message)).toEqual([conflictMessage])

    app.toasts.value.splice(0)
    vi.spyOn(api, 'addChannelApiKey').mockRejectedValue(conflict())
    app.dialogStore.openAddKeyModal(0)
    app.dialogStore.newApiKey = 'sk-new'
    await app.addApiKey()
    expect(api.addChannelApiKey).toHaveBeenCalledWith('messages', 0, 'sk-new', 'messages')
    expect(app.dialogStore.showAddKeyModal).toBe(true)
    expect(app.toasts.value.map(item => item.message)).toEqual([conflictMessage])
  })

  it('非冲突的保存失败仍走通用失败提示，不复位草稿', async () => {
    const { app, store } = await openPage()
    vi.spyOn(api, 'updateChannel').mockRejectedValue(new ApiError('写入失败', 500))
    app.editChannel(store.currentChannelsData.channels[0])
    await app.saveChannel(row('draft'))
    expect(app.toasts.value[0].message).toContain('写入失败')
    expect(app.dialogStore.showEditChannelModal).toBe(true)
  })

  it('新增渠道提交期间重复触发被忽略，按钮 loading，失败后复位', async () => {
    const { app } = await openPage()
    let finish!: () => void
    const add = vi.spyOn(api, 'addChannel').mockImplementation(
      () =>
        new Promise<void>(resolve => {
          finish = resolve
        })
    )
    app.openAddChannelModal()
    const first = app.saveChannel(row('created'), { isQuickAdd: false })
    expect(app.isSavingChannel.value).toBe(true)
    // 重复点击、快捷键再次触发都被忽略。
    await Promise.all([app.saveChannel(row('created')), app.saveChannel(row('created'))])
    finish()
    await first
    expect(add).toHaveBeenCalledTimes(1)
    expect(app.isSavingChannel.value).toBe(false)
    expect(app.dialogStore.showAddChannelModal).toBe(false)

    add.mockRejectedValue(new Error('offline'))
    app.openAddChannelModal()
    await app.saveChannel(row('created'))
    expect(app.isSavingChannel.value).toBe(false)
    expect(app.dialogStore.showAddChannelModal).toBe(true)
    expect(app.toasts.value.at(-1)?.message).toContain('offline')
    // 复位后可以再次提交。
    add.mockResolvedValue()
    await app.saveChannel(row('created'))
    expect(add).toHaveBeenCalledTimes(3)
    expect(app.dialogStore.showAddChannelModal).toBe(false)
  })

  it('编辑提交携带打开时的 Key 基线，不改默认能力时不提交这两项，重复提交被拦截', async () => {
    const { app, store, pinia, router } = await openPage()
    const original: Channel = {
      ...row('messages'),
      defaultCapability: { contextWindowTokens: 200000 },
      allowUnknownContext: true
    }
    vi.mocked(api.getChannelDashboard).mockResolvedValueOnce(dashboard([original]))
    await store.refreshChannels()
    const save = vi.fn()
    let editor!: ReturnType<typeof useEditChannelModal>
    mount(
      defineComponent({
        setup() {
          editor = useEditChannelModal(
            {
              get show() {
                return app.dialogStore.showEditChannelModal
              },
              get channel() {
                return app.dialogStore.editingChannel
              },
              get saving() {
                return app.isSavingChannel.value
              },
              channelType: 'messages'
            },
            save
          )
          return () => h('div')
        }
      }),
      { global: { plugins: [pinia, router, i18n] } }
    )
    app.editChannel(store.currentChannelsData.channels[0])
    await nextTick()
    editor.formRef.value = { validate: async () => ({ valid: true }) }
    editor.form.apiKeys = ['messages-key', 'added-key']
    await editor.handleSubmit()
    const payload = save.mock.calls[0][1]
    expect(payload.baseApiKeys).toEqual(['messages-key'])
    expect(payload.apiKeys).toEqual(['messages-key', 'added-key'])
    // 默认能力和未知上下文未改动，不得被空值覆盖。
    expect('defaultCapability' in payload).toBe(false)
    expect('allowUnknownContext' in payload).toBe(false)

    // 表单校验在途时再次提交被忽略；父级保存在途时同样忽略。
    let release!: () => void
    editor.formRef.value = {
      validate: () =>
        new Promise<{ valid: boolean }>(resolve => {
          release = () => resolve({ valid: true })
        })
    }
    const pending = editor.handleSubmit()
    expect(editor.submitting.value).toBe(true)
    await editor.handleSubmit()
    release()
    await pending
    expect(save.mock.calls.length).toBe(2)
    expect(editor.submitting.value).toBe(false)

    editor.formRef.value = { validate: async () => ({ valid: true }) }
    editor.form.defaultContextWindowTokens = 128000
    editor.form.allowUnknownContext = false
    await editor.handleSubmit()
    expect(save.mock.calls[2][1]).toMatchObject({
      defaultCapability: { contextWindowTokens: 128000 },
      allowUnknownContext: false
    })
  })
})

describe('其他管理页面的 409', () => {
  async function openCapabilityDialog() {
    const page = await openPage()
    const source = page.store.currentChannelsData.channels[0]
    page.app.capabilityTestChannel.value = { ...source }
    page.app.capabilityTestChannelId.value = source.index
    page.app.capabilityTestChannelType.value = 'messages'
    page.app.showCapabilityTestDialog.value = true
    const setError = vi.fn()
    page.app.capabilityTestDialogRef.value = { setError }
    const terminal = page.app.buildCapabilityProtocolResult('messages', 'failed')
    terminal.lifecycle = 'done'
    terminal.outcome = 'failed'
    terminal.modelResults = []
    const snapshot = {
      identityKey: 'messages',
      sourceType: 'openai',
      tests: [terminal],
      compatibleProtocols: [],
      totalDuration: 0,
      progress: page.app.buildCapabilityProgress([terminal]),
      lifecycle: 'done' as const,
      outcome: 'cancelled' as const,
      updatedAt: '2026-01-01T00:00:00Z'
    }
    vi.mocked(api.getChannelCapabilitySnapshot).mockResolvedValue(snapshot)
    return { ...page, setError, snapshot }
  }

  function prepareJob(app: ReturnType<typeof useAppController>, running: boolean) {
    const job = app.buildCapabilityIdleJob(0, 'messages', 'messages')
    job.jobId = 'job'
    job.protocolJobIds = { messages: 'job' }
    const test = job.tests.find(item => item.protocol === 'messages')!
    if (running) {
      job.status = 'running'
      job.lifecycle = 'active'
      test.status = 'running'
      test.lifecycle = 'active'
    } else {
      job.status = 'failed'
      job.lifecycle = 'done'
      test.status = 'failed'
      test.lifecycle = 'done'
      test.outcome = 'failed'
      test.modelResults = (test.modelResults ?? []).map(result => ({
        ...result,
        status: 'failed',
        lifecycle: 'done',
        outcome: 'failed'
      }))
    }
    app.capabilityTestJob.value = job
    return job
  }

  it('取消能力测试遇到任务未运行的 409 时提示并刷新任务状态', async () => {
    const { app, setError } = await openCapabilityDialog()
    prepareJob(app, true)
    vi.spyOn(api, 'cancelCapabilityTest').mockRejectedValue(new ApiError('Job is not running', 409))

    await app.handleCancelCapabilityTest()

    expect(api.cancelCapabilityTest).toHaveBeenCalledWith('messages', 0, 'job')
    expect(api.getChannelCapabilitySnapshot).toHaveBeenLastCalledWith('messages', 0, 'messages')
    expect(setError).toHaveBeenCalledWith(i18n.global.t('capability.cancelNotRunning'))
    expect(app.capabilityTestJob.value?.lifecycle).toBe('done')
    expect(api.getChannelDashboard).toHaveBeenCalledTimes(1)
  })

  it.each([
    ['Capability test job is still running', 'capability.retryStillRunning'],
    ['Model is not retryable', 'capability.modelNotRetryable']
  ] as const)('单模型重测遇到 %s 时提示并刷新任务状态', async (message, translationKey) => {
    const { app, setError } = await openCapabilityDialog()
    const job = prepareJob(app, false)
    const model = job.tests.find(item => item.protocol === 'messages')!.modelResults![0].model
    vi.spyOn(api, 'retryCapabilityTestModel').mockRejectedValue(new ApiError(message, 409))

    await app.handleRetryCapabilityModel('messages', model)

    expect(api.retryCapabilityTestModel).toHaveBeenCalledWith('messages', 0, 'job', 'messages', model)
    expect(api.getChannelCapabilitySnapshot).toHaveBeenLastCalledWith('messages', 0, 'messages')
    expect(setError).toHaveBeenCalledWith(i18n.global.t(translationKey))
    expect(app.capabilityTestJob.value?.lifecycle).toBe('done')
  })

  it('同一模型的重测请求在前一次返回前只发送一次', async () => {
    const { app } = await openCapabilityDialog()
    const job = prepareJob(app, false)
    const model = job.tests.find(item => item.protocol === 'messages')!.modelResults![0].model
    let release!: () => void
    vi.spyOn(api, 'retryCapabilityTestModel').mockImplementation(
      () =>
        new Promise<void>(resolve => {
          release = resolve
        })
    )

    const first = app.handleRetryCapabilityModel('messages', model)
    await nextTick()
    await app.handleRetryCapabilityModel('messages', model)

    expect(api.retryCapabilityTestModel).toHaveBeenCalledTimes(1)
    release()
    await first
    app.stopAllCapabilityPolling()
  })

  it('单模型重测遇到未知错误码的 409 时走通用失败且不刷新', async () => {
    const { app, setError } = await openCapabilityDialog()
    const job = prepareJob(app, false)
    const model = job.tests.find(item => item.protocol === 'messages')!.modelResults![0].model
    vi.spyOn(api, 'retryCapabilityTestModel').mockRejectedValue(
      new ApiError('unknown conflict', 409, { code: 'UNKNOWN' })
    )
    vi.mocked(api.getChannelCapabilitySnapshot).mockClear()

    await app.handleRetryCapabilityModel('messages', model)

    expect(api.getChannelCapabilitySnapshot).not.toHaveBeenCalled()
    expect(setError).toHaveBeenCalledWith(i18n.global.t('toast.capabilityFailed', { message: 'unknown conflict' }))
  })
})
