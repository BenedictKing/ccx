import { createApp, defineComponent, h, nextTick, ref } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import ConsoleTab from './ConsoleTab.vue'

const status = ref({ running: true })
const activeTab = ref('messages')
const refreshError = ref('')
const incompletePlacement = ref<Record<string, string | undefined>>({})

vi.mock('@/composables/useStatus', () => ({
  useStatus: () => ({ status }),
}))

vi.mock('@/composables/useLanguage', () => ({
  useLanguage: () => ({ t: (key: string, params?: { name: string }) => params ? `${key} ${params.name}` : key }),
}))

vi.mock('@/composables/useConsoleChannels', () => ({
  useConsoleChannels: () => ({ activeTab, refreshError, incompletePlacement }),
}))

vi.mock('@bindings/github.com/BenedictKing/ccx/desktop/desktopservice', () => ({
  OpenWebUIInBrowser: vi.fn().mockResolvedValue(undefined),
}))

vi.mock('@/components/console/ChannelManager.vue', () => ({
  default: defineComponent({
    props: { type: { type: String, required: true } },
    setup(props) {
      return () => h('button', { type: 'button', 'data-testid': 'channel-manager' }, `channel:${props.type}`)
    },
  }),
}))

describe('ConsoleTab', () => {
  let root: HTMLDivElement
  let errors: unknown[]

  beforeEach(() => {
    status.value = { running: true }
    activeTab.value = 'messages'
    refreshError.value = ''
    incompletePlacement.value = {}
    root = document.createElement('div')
    document.body.append(root)
    errors = []
    window.addEventListener('unhandledrejection', captureUnhandledRejection)
  })

  afterEach(() => {
    window.removeEventListener('unhandledrejection', captureUnhandledRejection)
    document.body.innerHTML = ''
    vi.clearAllMocks()
  })

  function captureUnhandledRejection(event: PromiseRejectionEvent) {
    errors.push(event.reason)
  }

  it('只在对应协议显示创建后放置失败的渠道，并允许关闭提示', async () => {
    incompletePlacement.value = { messages: 'created' }
    const app = createApp(ConsoleTab)
    app.mount(root)
    try {
      expect(root.textContent).toContain('channelEditor.toast.placementIncomplete created')
      findButton('OpenAI Chat').click()
      await nextTick()
      expect(root.textContent).not.toContain('channelEditor.toast.placementIncomplete')
      findButton('Claude').click()
      await nextTick()
      refreshError.value = 'offline'
      await nextTick()
      expect(root.textContent).toContain('channelEditor.toast.placementIncomplete created')
      findButton('common.dismiss').click()
      await nextTick()
      expect(root.textContent).not.toContain('channelEditor.toast.placementIncomplete')
    } finally {
      app.unmount()
    }
  })

  it('刷新失败提示不卸载渠道管理面板，已加载的渠道列表保持可见', async () => {
    const app = createApp(ConsoleTab)
    app.mount(root)
    try {
      refreshError.value = 'offline'
      await nextTick()
      // 加载状态与刷新失败由 ChannelManager 自己呈现，这里不得用提示替换整个面板。
      expect(root.querySelector('[data-testid="channel-manager"]')?.textContent).toBe('channel:messages')
    } finally {
      app.unmount()
    }
  })

  it('keeps management dashboard scoped to channel protocol tabs', async () => {
    const updates: string[] = []
    const app = createApp(ConsoleTab, {
      selection: '/channels/messages',
      'onUpdate:selection': (selection: string) => updates.push(selection),
    })
    const vueErrors: unknown[] = []
    app.config.errorHandler = error => vueErrors.push(error)

    app.mount(root)
    await nextTick()

    expect(root.querySelector('[data-testid="channel-manager"]')?.textContent).toBe('channel:messages')
    expect(findButton('app.tabs.conversations', false)).toBeNull()

    const chatButton = findButton('OpenAI Chat')
    chatButton.click()
    await nextTick()

    expect(activeTab.value).toBe('chat')
    expect(updates.at(-1)).toBe('/channels/chat')
    expect(root.querySelector('[data-testid="channel-manager"]')?.textContent).toBe('channel:chat')
    expect(vueErrors).toEqual([])
    expect(errors).toEqual([])

    const vectorsButton = findButton('Vectors')
    vectorsButton.click()
    await nextTick()

    expect(activeTab.value).toBe('vectors')
    expect(updates.at(-1)).toBe('/channels/vectors')
    expect(root.querySelector('[data-testid="channel-manager"]')?.textContent).toBe('channel:vectors')

    app.unmount()
  })

  function findButton(text: string): HTMLButtonElement
  function findButton(text: string, required: false): HTMLButtonElement | null
  function findButton(text: string, required = true): HTMLButtonElement | null {
    const button = [...root.querySelectorAll('button')]
      .find(item => item.textContent?.trim() === text)
    if (required) expect(button).toBeTruthy()
    return (button ?? null) as HTMLButtonElement | null
  }
})
