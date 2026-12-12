// @vitest-environment jsdom
import { createPinia } from 'pinia'
import { defineComponent, h, nextTick } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api, ApiError, type Channel } from '../services/api'
import { useChannelStore } from '../stores/channel'
import { useAppController } from './useAppController'
import { useEditChannelModal } from './useEditChannelModal'
import i18n from '../i18n/vue-i18n'

vi.mock('vuetify', () => ({ useTheme: () => ({ change() {} }) }))

const row = (name = 'messages'): Channel => ({
  name,
  index: 0,
  channelUid: name,
  serviceType: 'openai',
  baseUrl: 'https://example.test',
  apiKeys: ['key'],
  status: 'active'
})
const dashboard = (channels: Channel[]) => ({
  channels,
  metrics: [],
  stats: {
    activeChannelCount: 1,
    multiChannelMode: false,
    traceAffinityCount: 0,
    traceAffinityTTL: '30m',
    failureThreshold: 50,
    windowSize: 10
  }
})

enableAutoUnmount(afterEach)
beforeEach(() => {
  window.history.replaceState(null, '', '/?ccx_desktop=1')
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }))
  vi.spyOn(api, 'getChannelDashboard').mockImplementation(async () => dashboard([row()]))
  vi.spyOn(api, 'getChannelCapabilitySnapshot').mockRejectedValue(new ApiError('no snapshot', 404))
})
afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

async function openEditor() {
  const pinia = createPinia()
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/channels/:type', component: {} },
      { path: '/site-onboarding', component: {} }
    ]
  })
  await router.push('/channels/messages')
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
  return { app, editor, router, store }
}

describe('渠道编辑未保存确认', () => {
  it('关闭弹窗时有改动需确认，取消保留草稿，确认后才关闭', async () => {
    const { app, editor } = await openEditor()
    expect(editor.hasUnsavedChanges.value).toBe(false)
    editor.form.name = 'draft'
    expect(editor.hasUnsavedChanges.value).toBe(true)

    const cancelled = editor.handleCancel()
    await nextTick()
    expect(app.dialogStore.showConfirmDialog).toBe(true)
    expect(app.dialogStore.confirmDialogMessage).toBe(i18n.global.t('toast.discardChannelDraft'))
    expect(app.dialogStore.showEditChannelModal).toBe(true)
    app.dialogStore.resolveConfirm(false)
    await expect(cancelled).resolves.toBe(false)
    expect(editor.form.name).toBe('draft')

    const accepted = editor.handleCancel()
    await nextTick()
    app.dialogStore.resolveConfirm(true)
    await expect(accepted).resolves.toBe(true)
    expect(app.dialogStore.showEditChannelModal).toBe(false)
  })

  it('切换路由时有改动先拦截，取消留在原页，确认后离开', async () => {
    const { app, editor, router } = await openEditor()
    editor.form.name = 'draft'

    const cancelled = router.push('/channels/chat')
    await vi.waitFor(() => expect(app.dialogStore.showConfirmDialog).toBe(true))
    expect(router.currentRoute.value.fullPath).toBe('/channels/messages')
    expect(app.dialogStore.showEditChannelModal).toBe(true)
    app.dialogStore.resolveConfirm(false)
    await cancelled
    expect(router.currentRoute.value.fullPath).toBe('/channels/messages')
    expect(editor.form.name).toBe('draft')

    const accepted = router.push('/channels/chat')
    await vi.waitFor(() => expect(app.dialogStore.showConfirmDialog).toBe(true))
    app.dialogStore.resolveConfirm(true)
    await accepted
    expect(router.currentRoute.value.fullPath).toBe('/channels/chat')
    expect(app.dialogStore.showEditChannelModal).toBe(false)
  })

  it('无改动或保存成功后直接离开，不弹未保存确认', async () => {
    const { app, editor, router, store } = await openEditor()
    await router.push('/channels/chat')
    expect(app.dialogStore.showConfirmDialog).toBe(false)
    expect(app.dialogStore.showEditChannelModal).toBe(false)

    await router.push('/channels/messages')
    await store.refreshChannels()
    app.editChannel(store.currentChannelsData.channels[0])
    await nextTick()
    await flushPromises()
    vi.spyOn(api, 'updateChannel').mockResolvedValue()
    editor.form.name = 'saved'
    editor.formRef.value = { validate: async () => ({ valid: true }) }
    await editor.handleSubmit()
    await flushPromises()
    expect(app.dialogStore.showEditChannelModal).toBe(false)

    await router.push('/channels/chat')
    expect(app.dialogStore.showConfirmDialog).toBe(false)
    expect(router.currentRoute.value.fullPath).toBe('/channels/chat')
  })
})
