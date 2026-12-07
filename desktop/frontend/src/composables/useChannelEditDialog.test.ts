import { createApp, defineComponent, h, nextTick } from 'vue'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Channel } from '@/services/admin-api'

const saveChannel = vi.fn()

vi.mock('@/composables/useConsoleChannels', () => ({
  useConsoleChannels: () => ({
    saveChannel,
    restoreApiKey: vi.fn(),
    removeApiKey: vi.fn(),
    channelsByType: { value: {} },
  }),
}))
vi.mock('@/composables/useLanguage', () => ({
  useLanguage: () => ({ t: (key: string) => key }),
}))
vi.mock('@/composables/useAdminApi', () => ({
  useAdminApi: () => ({ get: vi.fn().mockResolvedValue({}), post: vi.fn().mockResolvedValue({}) }),
}))
vi.mock('@bindings/github.com/BenedictKing/ccx/desktop/desktopservice', () => ({
  GetAdminAccessKey: async () => 'test-key',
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
  allowUnknownContext: true,
} as Channel

function mountDialog(props: { channel: Channel | null }) {
  let dialog!: ReturnType<typeof useChannelEditDialog>
  const root = document.createElement('div')
  const app = createApp(defineComponent({
    setup() {
      dialog = useChannelEditDialog({ channel: props.channel, channelType: 'messages' }, () => {})
      return () => h('div')
    },
  }))
  app.mount(root)
  return { dialog, unmount: () => app.unmount() }
}

describe('useChannelEditDialog 提交', () => {
  let cleanup: (() => void) | undefined
  afterEach(() => {
    cleanup?.()
    saveChannel.mockReset()
  })

  it('保存在途时重复触发只发出一次保存，失败后可重试', async () => {
    let fail!: (error: Error) => void
    saveChannel.mockReturnValueOnce(new Promise((_resolve, reject) => { fail = reject }))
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
