// @vitest-environment jsdom
import { createApp, defineComponent, h, nextTick, ref } from 'vue'
import { afterEach, describe, expect, it, vi } from 'vitest'
import SubagentRoutingPanel from './SubagentRoutingPanel.vue'
import type { Channel, ChannelRecentActivity } from '@/services/admin-api'

const { get, put } = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn() }))
vi.mock('@/composables/useLanguage', () => ({ useLanguage: () => ({ t: (key: string) => key }) }))
vi.mock('@/composables/useAdminApi', async importOriginal => ({
  // 保留真实的错误类型与冲突判定，只替换 HTTP 调用。
  ...(await importOriginal<typeof import('@/composables/useAdminApi')>()),
  useAdminApi: () => ({ get, put })
}))
vi.mock('@/components/ui/button', () => ({
  Button: defineComponent({
    props: ['disabled'],
    setup:
      (props, { slots }) =>
      () =>
        h('button', { disabled: props.disabled }, slots.default?.())
  })
}))

const draft = {
  activated: false,
  revision: 'r1',
  policy: { channels: [] },
  channels: []
}
function channelView() {
  const channels = ['Match A', 'Hidden', 'Match B'].map((channelName, index) => ({
    channelUid: String(index),
    channelIndex: index,
    channelName,
    serviceType: 'responses',
    enabled: true,
    status: index === 0 ? 'suspended' : 'active'
  }))
  return {
    ...draft,
    channels,
    policy: { channels: channels.map(channel => ({ channelUid: channel.channelUid, enabled: true })) }
  }
}

async function setInput(input: HTMLInputElement, value: string) {
  input.value = value
  input.dispatchEvent(new Event('input', { bubbles: true }))
  await nextTick()
}
async function flush() {
  for (let i = 0; i < 4; i++) await Promise.resolve()
  await nextTick()
}

const cleanups: (() => void)[] = []
afterEach(() => {
  cleanups.splice(0).forEach(cleanup => cleanup())
  vi.clearAllMocks()
})
async function renderPanel(activity: ChannelRecentActivity[] = []) {
  const container = document.createElement('div')
  document.body.append(container)
  const app = createApp({ render: () => h(SubagentRoutingPanel, { type: 'responses', activity }) })
  app.mount(container)
  cleanups.push(() => {
    app.unmount()
    container.remove()
  })
  await flush()
  return container
}
describe('SubagentRoutingPanel', () => {
  const button = (container: HTMLElement, text: string) =>
    [...container.querySelectorAll('button')].find(item => item.textContent?.includes(text))
  const rows = (container: HTMLElement) => [...container.querySelectorAll<HTMLElement>('[draggable]')]
  const switches = (container: HTMLElement) => [
    ...container.querySelectorAll<HTMLButtonElement>('button[role="switch"]')
  ]

  it('未激活草稿可直接启用，启用后按钮消失', async () => {
    get.mockResolvedValue(draft)
    put.mockResolvedValue({ ...draft, activated: true, revision: 'r2' })
    const container = await renderPanel()
    button(container, 'subagentRouting.activate')!.click()
    await flush()
    expect(put).toHaveBeenCalledWith('/api/responses/channels/subagent-routing', {
      revision: 'r1',
      policy: draft.policy
    })
    expect(button(container, 'subagentRouting.activate')).toBeUndefined()
  })

  it('加载失败时不允许提交空策略', async () => {
    get.mockRejectedValue(new Error('offline'))
    const container = await renderPanel()
    expect(button(container, 'subagentRouting.activate')?.disabled ?? true).toBe(true)
    expect(put).not.toHaveBeenCalled()
  })

  it('搜索时只显示匹配项并禁止拖动', async () => {
    get.mockResolvedValue(channelView())
    const container = await renderPanel()
    const search = container.querySelector<HTMLInputElement>('input[placeholder="orchestration.searchPlaceholder"]')!
    await setInput(search, 'Match')
    expect(rows(container).map(row => row.textContent)).toEqual([
      expect.stringContaining('Match A'),
      expect.stringContaining('Match B')
    ])
    expect(rows(container).every(row => row.getAttribute('draggable') === 'false')).toBe(true)
    expect(put).not.toHaveBeenCalled()
  })

  it('备用池渠道不展示，也不会随自动保存写回策略', async () => {
    const view = channelView()
    view.channels[1].status = 'disabled'
    get.mockResolvedValue(view)
    put.mockResolvedValue({ ...view, activated: true })
    const container = await renderPanel()
    expect(container.textContent).not.toContain('Hidden')
    button(container, 'subagentRouting.activate')!.click()
    await flush()
    expect(put).toHaveBeenCalledWith('/api/responses/channels/subagent-routing', {
      revision: 'r1',
      policy: {
        channels: [
          { channelUid: '0', enabled: true },
          { channelUid: '2', enabled: true }
        ]
      }
    })
  })

  it('拖拽放下后立即按新序列自动保存', async () => {
    const view = channelView()
    get.mockResolvedValue(view)
    put.mockImplementation((_url, body) =>
      Promise.resolve({
        ...view,
        activated: true,
        policy: body.policy,
        channels: body.policy.channels.map((entry: { channelUid: string }) =>
          view.channels.find(channel => channel.channelUid === entry.channelUid)
        )
      })
    )
    const container = await renderPanel()
    const row = (name: string) => rows(container).find(item => item.textContent?.includes(name))!
    row('Match A').dispatchEvent(new Event('dragstart'))
    await nextTick()
    row('Hidden').dispatchEvent(new Event('drop'))
    await flush()
    expect(put).toHaveBeenCalledWith('/api/responses/channels/subagent-routing', {
      revision: 'r1',
      policy: {
        channels: [
          { channelUid: '1', enabled: true },
          { channelUid: '0', enabled: true },
          { channelUid: '2', enabled: true }
        ]
      }
    })
    expect(rows(container).map(item => item.textContent)).toEqual([
      expect.stringContaining('Hidden'),
      expect.stringContaining('Match A'),
      expect.stringContaining('Match B')
    ])
  })

  it('切换参与开关后立即自动保存', async () => {
    const view = { ...channelView(), activated: true }
    get.mockResolvedValue(view)
    put.mockImplementation((_url, body) => Promise.resolve({ ...view, revision: 'r2', policy: body.policy }))
    const container = await renderPanel()
    switches(container)[0].click()
    await flush()
    expect(put).toHaveBeenCalledTimes(1)
    expect(put.mock.calls[0][1].policy.channels[0]).toEqual({ channelUid: '0', enabled: false })
  })

  it('保存期间锁定开关、拖动和重新加载，失败后回滚并提示', async () => {
    get.mockResolvedValue({ ...channelView(), activated: true })
    let rejectSave!: (error: Error) => void
    put.mockImplementation(
      () =>
        new Promise((_, reject) => {
          rejectSave = reject
        })
    )
    const container = await renderPanel()
    switches(container)[0].click()
    await nextTick()
    expect([...container.querySelectorAll('button')].every(item => item.disabled)).toBe(true)
    expect(rows(container).every(row => row.getAttribute('draggable') === 'false')).toBe(true)
    rejectSave(new Error('offline'))
    await flush()
    expect(switches(container)[0].disabled).toBe(false)
    expect(switches(container)[0].getAttribute('aria-checked')).toBe('true')
    expect(container.textContent).toContain('offline')
  })

  it('保存遇到 SUBAGENT_ROUTING_CONFLICT（409）时重新读取配置并提示已重新加载', async () => {
    const { AdminApiError } = await import('@/composables/useAdminApi')
    const view = { ...channelView(), activated: true }
    const latest = { ...view, revision: 'r9' }
    get.mockResolvedValueOnce(view).mockResolvedValueOnce(latest)
    put.mockRejectedValueOnce(new AdminApiError('revision mismatch', 409, { code: 'SUBAGENT_ROUTING_CONFLICT' }))
    const container = await renderPanel()
    switches(container)[0].click()
    await flush()

    // 冲突后重新读取一次，并以服务端最新配置为准，开关回到服务端状态。
    expect(get).toHaveBeenCalledTimes(2)
    expect(container.textContent).toContain('subagentRouting.conflictHint')
    expect(switches(container)[0].getAttribute('aria-checked')).toBe('true')
  })

  it('未知错误码的 409 不重新读取，按通用失败回滚并提示', async () => {
    const { AdminApiError } = await import('@/composables/useAdminApi')
    get.mockResolvedValue({ ...channelView(), activated: true })
    put.mockRejectedValueOnce(new AdminApiError('other conflict', 409, { code: 'SOMETHING_ELSE' }))
    const container = await renderPanel()
    switches(container)[0].click()
    await flush()

    expect(get).toHaveBeenCalledTimes(1)
    expect(container.textContent).toContain('other conflict')
    expect(container.textContent).not.toContain('subagentRouting.conflictHint')
    expect(switches(container)[0].getAttribute('aria-checked')).toBe('true')
  })

  it('非 409 的保存失败不重新读取，只走通用失败提示', async () => {
    get.mockResolvedValue({ ...channelView(), activated: true })
    put.mockRejectedValueOnce(new Error('offline'))
    const container = await renderPanel()
    switches(container)[0].click()
    await flush()

    expect(get).toHaveBeenCalledTimes(1)
    expect(container.textContent).toContain('offline')
    expect(container.textContent).not.toContain('subagentRouting.conflictHint')
  })

  it('暂停状态复用现有翻译', async () => {
    get.mockResolvedValue(channelView())
    const container = await renderPanel()
    expect(container.textContent).toContain('status.paused')
    expect(container.textContent).not.toContain('status.suspended')
  })

  it('按 channelIndex 显示各渠道的实时请求柱状图', async () => {
    const makeActivity = (channelIndex: number, failureCount = 0): ChannelRecentActivity => ({
      channelIndex,
      segments: {
        149: {
          requestCount: 2,
          successCount: 2 - failureCount,
          failureCount,
          inputTokens: 0,
          outputTokens: 0
        }
      },
      totalSegs: 150,
      rpm: 2,
      tpm: 0
    })
    get.mockResolvedValue(channelView())
    const container = await renderPanel([makeActivity(0), makeActivity(2, 2)])
    const channelRows = rows(container)

    expect(channelRows.map(row => row.querySelectorAll('.activity-bar').length)).toEqual([1, 0, 1])
    expect(channelRows[0].querySelector('.activity-bar')?.getAttribute('fill')).toBe('url(#ccx-act-g0)')
    expect(channelRows[2].querySelector('.activity-bar')?.getAttribute('fill')).toBe('url(#ccx-act-g6)')
  })
  it('仅在视图相关渠道字段变化时后台刷新，错误提示可关闭', async () => {
    get.mockResolvedValue(channelView())
    const makeChannel = (status: string) =>
      ({ channelUid: '1', index: 1, name: 'Hidden', serviceType: 'responses', status }) as unknown as Channel
    const channels = ref<Channel[]>([makeChannel('active')])
    const container = document.createElement('div')
    document.body.append(container)
    const app = createApp({ render: () => h(SubagentRoutingPanel, { type: 'responses', channels: channels.value }) })
    app.mount(container)
    cleanups.push(() => {
      app.unmount()
      container.remove()
    })
    await flush()
    expect(get).toHaveBeenCalledTimes(1)
    channels.value = [makeChannel('active')]
    await flush()
    expect(get).toHaveBeenCalledTimes(1)
    get.mockRejectedValueOnce(new Error('boom'))
    channels.value = [makeChannel('suspended')]
    await flush()
    expect(get).toHaveBeenCalledTimes(2)
    // 后台刷新失败保留当前视图，不弹出错误。
    expect(container.textContent).not.toContain('boom')
    expect(container.textContent).toContain('Hidden')

    get.mockRejectedValueOnce(new Error('manual boom'))
    container.querySelector<HTMLButtonElement>('button[aria-label="subagentRouting.reload"]')!.click()
    await flush()
    expect(container.textContent).toContain('manual boom')
    container.querySelector<HTMLButtonElement>('button[aria-label="common.dismiss"]')!.click()
    await flush()
    expect(container.textContent).not.toContain('manual boom')
  })
})
