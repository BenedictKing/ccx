import { createApp, defineComponent, h, nextTick } from 'vue'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Channel } from '@/services/admin-api'

const saveChannel = vi.fn()
const getAdmin = vi.fn().mockResolvedValue({})

vi.mock('@/composables/useConsoleChannels', () => ({
  useConsoleChannels: () => ({
    saveChannel,
    restoreApiKey: vi.fn(),
    removeApiKey: vi.fn(),
    channelsByType: { value: {} }
  })
}))
vi.mock('@/composables/useLanguage', () => ({
  useLanguage: () => ({ t: (key: string) => key })
}))
vi.mock('@/composables/useAdminApi', () => ({
  useAdminApi: () => ({ get: getAdmin, post: vi.fn().mockResolvedValue({}) })
}))
vi.mock('@bindings/github.com/BenedictKing/ccx/desktop/desktopservice', () => ({
  GetAdminAccessKey: async () => 'test-key'
}))

const { useChannelEditDialog } = await import('./useChannelEditDialog')

const channel: Channel = {
  index: 2,
  channelUid: 'uid-opened',
  name: 'edit-channel',
  serviceType: 'openai',
  baseUrl: 'https://example.test',
  apiKeys: ['sk-a'],
  defaultCapability: { contextWindowTokens: 200000 },
  allowUnknownContext: true
} as Channel

function mountDialog(props: { channel: Channel | null }) {
  let dialog!: ReturnType<typeof useChannelEditDialog>
  const emit = vi.fn()
  const root = document.createElement('div')
  const app = createApp(
    defineComponent({
      setup() {
        dialog = useChannelEditDialog({ channel: props.channel, channelType: 'messages' }, emit)
        return () => h('div')
      }
    })
  )
  app.mount(root)
  return { dialog, emit, unmount: () => app.unmount() }
}

describe('useChannelEditDialog 提交', () => {
  let cleanup: (() => void) | undefined
  afterEach(() => {
    cleanup?.()
    saveChannel.mockReset()
  })

  it('保存在途时重复触发只发出一次保存，失败后可重试', async () => {
    let fail!: (error: Error) => void
    saveChannel.mockReturnValueOnce(
      new Promise((_resolve, reject) => {
        fail = reject
      })
    )
    const { dialog, unmount } = mountDialog({ channel })
    cleanup = unmount
    await nextTick()

    const first = dialog.handleSubmit()
    const second = dialog.handleSubmit()
    await second
    expect(saveChannel).toHaveBeenCalledTimes(1)
    expect(dialog.saving.value).toBe(true)

    fail(new Error('offline'))
    await first
    expect(dialog.saving.value).toBe(false)

    saveChannel.mockResolvedValueOnce({ success: true })
    await dialog.handleSubmit()
    expect(saveChannel).toHaveBeenCalledTimes(2)
  })

  it('账号读回将旧渠道识别为托管时，不污染草稿或写回旧倍率', async () => {
    let resolveAccounts!: (value: unknown) => void
    getAdmin.mockReturnValueOnce(
      new Promise(resolve => {
        resolveAccounts = resolve
      })
    )
    const { dialog, emit, unmount } = mountDialog({
      channel: {
        ...channel,
        siteAccountUid: 'account-a',
        siteGroup: 'vip',
        groupMultiplier: 1
      }
    })
    cleanup = unmount
    await nextTick()
    expect(dialog.managedMultiplier.value).toBe(false)
    resolveAccounts({
      accounts: [
        {
          uid: 'account-a',
          linkedChannels: [
            {
              uid: channel.channelUid,
              protocol: 'messages',
              primary: true,
              multiplierManaged: true,
              groupMultiplier: 2
            }
          ]
        }
      ]
    })
    await vi.waitFor(() => expect(dialog.managedMultiplier.value).toBe(true))
    const confirm = vi.spyOn(window, 'confirm')
    try {
      dialog.requestClose()
      expect(confirm).not.toHaveBeenCalled()
      expect(emit).toHaveBeenCalledWith('close')
      dialog.form.groupMultiplier = 3
      saveChannel.mockResolvedValueOnce({ success: true })
      await dialog.handleSubmit()
      expect(saveChannel.mock.calls[0][0]).not.toHaveProperty('groupMultiplier')
      expect(saveChannel.mock.calls[0][2].editPatch).not.toHaveProperty('groupMultiplier')
    } finally {
      confirm.mockRestore()
    }
  })

  it('编辑保存带打开时的渠道 UID 与 Key 基线，未改动的默认能力不提交', async () => {
    saveChannel.mockResolvedValueOnce({ success: true })
    const { dialog, unmount } = mountDialog({ channel })
    cleanup = unmount
    await nextTick()

    await dialog.handleSubmit()
    const [payload, editingIndex, options] = saveChannel.mock.calls[0]
    expect(editingIndex).toBe(2)
    expect(options).toMatchObject({ expectedChannelUid: 'uid-opened' })
    expect(payload.baseApiKeys).toEqual(['sk-a'])
    expect(payload).not.toHaveProperty('defaultCapability')
    expect(payload).not.toHaveProperty('allowUnknownContext')
  })
})

describe('useChannelEditDialog 保存冲突', () => {
  let cleanup: (() => void) | undefined
  afterEach(() => {
    cleanup?.()
    saveChannel.mockReset()
  })

  it('409 刷新后下标变化：弹窗保持打开并保留表单，再次保存写入同一 UID 的新下标', async () => {
    saveChannel.mockResolvedValueOnce({ success: false, conflict: 'relocated', editingIndex: 5 })
    const { dialog, emit, unmount } = mountDialog({ channel })
    cleanup = unmount
    await nextTick()
    dialog.form.name = 'renamed'

    await dialog.handleSubmit()
    expect(emit).not.toHaveBeenCalled()
    expect(dialog.error.value).toBe('toast.channelListChanged')

    saveChannel.mockResolvedValueOnce({ success: true, messageKey: 'channelEditor.toast.updated' })
    await dialog.handleSubmit()
    const [payload, editingIndex, options] = saveChannel.mock.calls[1]
    // 下标按刷新后的列表更新，身份仍是打开时的 UID，表单与 Key 基线保持打开时的快照。
    expect(editingIndex).toBe(5)
    expect(options).toMatchObject({ expectedChannelUid: 'uid-opened' })
    expect(payload.name).toBe('renamed')
    expect(payload.baseApiKeys).toEqual(['sk-a'])
    expect(emit).toHaveBeenCalledWith('saved')
    expect(emit).toHaveBeenCalledWith('close')
  })

  it('打开的渠道已被删除：关闭弹窗并通知父级提示渠道已被删除', async () => {
    saveChannel.mockResolvedValueOnce({ success: false, conflict: 'deleted' })
    const { dialog, emit, unmount } = mountDialog({ channel })
    cleanup = unmount
    await nextTick()

    await dialog.handleSubmit()
    expect(emit).toHaveBeenCalledWith('channelDeleted')
    expect(emit).toHaveBeenCalledWith('close')
    expect(emit).not.toHaveBeenCalledWith('saved')
  })
})

describe('useChannelEditDialog 未保存改动', () => {
  let cleanup: (() => void) | undefined
  let confirmSpy: ReturnType<typeof vi.spyOn>

  afterEach(() => {
    cleanup?.()
    confirmSpy?.mockRestore()
  })

  // 打开弹窗时不改动任何字段，确认未保存检查没有把初始化差异（如派生的 baseUrl）当成改动。
  it('没有未保存改动时直接关闭，不弹确认', async () => {
    confirmSpy = vi.spyOn(window, 'confirm').mockReturnValue(false)
    const { dialog, emit, unmount } = mountDialog({ channel })
    cleanup = unmount
    await nextTick()
    expect(dialog.hasUnsavedChanges()).toBe(false)

    dialog.requestClose()
    expect(confirmSpy).not.toHaveBeenCalled()
    expect(emit).toHaveBeenCalledWith('close')
  })

  it('编辑弹窗有未保存改动时关闭被拦截，确认放弃后才关闭', async () => {
    confirmSpy = vi.spyOn(window, 'confirm').mockReturnValue(false)
    const { dialog, emit, unmount } = mountDialog({ channel })
    cleanup = unmount
    await nextTick()
    dialog.form.name = 'renamed'
    expect(dialog.hasUnsavedChanges()).toBe(true)

    dialog.requestClose()
    expect(confirmSpy).toHaveBeenCalledWith('toast.discardChannelDraft')
    expect(emit).not.toHaveBeenCalled()

    confirmSpy.mockReturnValue(true)
    dialog.requestClose()
    expect(emit).toHaveBeenCalledTimes(1)
    expect(emit).toHaveBeenCalledWith('close')
  })

  it('Esc 关闭同样先确认未保存改动', async () => {
    confirmSpy = vi.spyOn(window, 'confirm').mockReturnValue(false)
    const { dialog, emit, unmount } = mountDialog({ channel })
    cleanup = unmount
    await nextTick()
    dialog.form.description = 'changed'

    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await nextTick()
    expect(confirmSpy).toHaveBeenCalledTimes(1)
    expect(emit).not.toHaveBeenCalled()
  })

  it('保存成功后内容成为新基线，随后关闭不再提示', async () => {
    confirmSpy = vi.spyOn(window, 'confirm').mockReturnValue(false)
    saveChannel.mockResolvedValue({ success: true })
    const { dialog, unmount } = mountDialog({ channel })
    cleanup = unmount
    await nextTick()
    dialog.form.name = 'renamed'

    await dialog.handleSubmit()
    expect(confirmSpy).not.toHaveBeenCalled()
    expect(dialog.hasUnsavedChanges()).toBe(false)
  })

  it('新建渠道弹窗不做未保存检查', async () => {
    confirmSpy = vi.spyOn(window, 'confirm').mockReturnValue(false)
    const { dialog, emit, unmount } = mountDialog({ channel: null })
    cleanup = unmount
    await nextTick()
    dialog.form.description = 'changed'

    dialog.requestClose()
    expect(confirmSpy).not.toHaveBeenCalled()
    expect(emit).toHaveBeenCalledWith('close')
  })
})
