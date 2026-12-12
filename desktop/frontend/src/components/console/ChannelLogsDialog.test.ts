// @vitest-environment jsdom
import { createApp, defineComponent, h, nextTick } from 'vue'
import { afterEach, describe, expect, it, vi } from 'vitest'
import ChannelLogsDialog from './ChannelLogsDialog.vue'

const { get } = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('@/composables/useLanguage', () => ({ useLanguage: () => ({ t: (key: string) => key }) }))
vi.mock('@/composables/useAdminApi', () => ({ useAdminApi: () => ({ get }) }))
// 透传属性与插槽，保留 aria-label / class 便于断言
const { passthrough } = await vi.hoisted(async () => {
  const vue = await import('vue')
  return {
    passthrough: (tag: string) =>
      vue.defineComponent({
        inheritAttrs: false,
        setup:
          (_, { slots, attrs }) =>
          () =>
            vue.h(tag, attrs, slots.default?.())
      })
  }
})
vi.mock('@/components/ui/button', () => ({ Button: passthrough('button') }))
vi.mock('@/components/ui/scroll-area', () => ({ ScrollArea: passthrough('div') }))
vi.mock('@/components/ui/badge', () => ({ Badge: passthrough('span') }))
vi.mock('@/components/ui/skeleton', () => ({ Skeleton: passthrough('div') }))

const log = {
  requestId: 'req-1',
  timestamp: '2026-12-01T10:00:00Z',
  model: 'sonnet',
  statusCode: 200,
  durationMs: 3200,
  inputTokens: 1200,
  outputTokens: 340,
  cacheReadTokens: 800,
  cacheCreationTokens: 50,
  tokensPerSecond: 42.5,
  isStream: true,
  costUSD: 0.0123,
  costCNY: 0.09,
  success: true,
  keyMask: 'sk-***1',
  baseUrl: 'https://upstream.test',
  errorInfo: '',
  isRetry: false,
  status: 'completed',
  selectionReason: 'priority',
  selectionTraceSummary: 'highest priority',
  startTime: '2026-12-01T10:00:00Z',
  firstByteAt: '2026-12-01T10:00:01.5Z',
  completedAt: '2026-12-01T10:00:03.2Z'
}

const cleanups: (() => void)[] = []
afterEach(() => {
  cleanups.splice(0).forEach(cleanup => cleanup())
  vi.clearAllMocks()
})

async function openDialog(logs: Array<typeof log & Record<string, unknown>> = [log]) {
  const open = { value: false }
  const Root = defineComponent({
    data: () => open,
    render() {
      return h(ChannelLogsDialog, { open: this.value, channelType: 'messages', channelId: 0, channelName: 'A' })
    }
  })
  get.mockResolvedValue({ channelIndex: 0, logs })
  const container = document.createElement('div')
  document.body.append(container)
  const app = createApp(Root)
  const vm = app.mount(container) as unknown as { value: boolean }
  cleanups.push(() => {
    app.unmount()
    container.remove()
    document.body.innerHTML = ''
  })
  vm.value = true
  await nextTick()
  await Promise.resolve()
  await nextTick()
  return document.body
}

describe('Desktop 渠道日志', () => {
  it('列表按五栏摘要展示流式、Token、缓存读写、费用与耗时', async () => {
    const body = await openDialog()
    const text = body.textContent || ''
    expect(text).toContain('channelLogs.col.cost')
    expect(text).toContain('channelLogs.stream.yes')
    expect(text).toContain('42.5 t/s')
    expect(text).toContain('1,200 / 340')
    expect(text).toMatch(/R\s*800/)
    expect(text).toMatch(/W\s*50/)
    expect(text).toContain('$0.0123')
    expect(text).toContain('1.5s')
    // 上游地址与 Key 收进详情，折叠时不展示
    expect(text).not.toContain('https://upstream.test')
  })

  it('reasoning effort 超长时按码点截断，不切断 emoji', async () => {
    const effort = `${'a'.repeat(20)}😀${'b'.repeat(10)}`
    const body = await openDialog([{ ...log, originalReasoningEffort: effort, actualReasoningEffort: effort }])
    expect(body.textContent).toContain(`${'a'.repeat(20)}😀...`)
  })

  it('展开后显示请求、耗时、Token 详情，调度轨迹只随复制导出', async () => {
    const body = await openDialog()
    const row = body.querySelector<HTMLElement>('[data-log-key="req-1"]')!
    row.click()
    await nextTick()
    const details = body.querySelector('#channel-log-details-0')!.textContent || ''
    expect(details).toContain('https://upstream.test')
    expect(details).toContain('priority')
    expect(details).toContain('¥0.09')
    expect(details).not.toContain('highest priority')

    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })
    body.querySelector<HTMLButtonElement>('button[aria-label="channelLogs.copyEntry"]')!.click()
    await Promise.resolve()
    expect(JSON.parse(writeText.mock.calls[0]![0]!)).toMatchObject({
      requestId: 'req-1',
      selectionTraceSummary: 'highest priority'
    })
  })
})
