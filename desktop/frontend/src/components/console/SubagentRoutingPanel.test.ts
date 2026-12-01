// @vitest-environment jsdom
import { createApp, defineComponent, h, nextTick } from 'vue'
import { afterEach, describe, expect, it, vi } from 'vitest'
import SubagentRoutingPanel from './SubagentRoutingPanel.vue'

const { get, put } = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn() }))
vi.mock('@/composables/useLanguage', () => ({ useLanguage: () => ({ t: (key: string) => key }) }))
vi.mock('@/composables/useAdminApi', () => ({
  AdminApiError: class extends Error { constructor(message: string, public status?: number) { super(message) } },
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
  legacyMixed: false,
  policy: { model: 'sol', channels: [] },
  channels: []
}
function channelView() {
  const channels = ['Match A', 'Hidden', 'Match B'].map((channelName, index) => ({
    channelUid: String(index), channelName, serviceType: 'responses', enabled: true,
    status: index === 0 ? 'suspended' : 'active', modelMapping: { sun: 'sun-target', sol: 'sol-target' }
  }))
  return { ...draft, channels, policy: { model: 'sol-sun', channels: channels.map(channel => ({ channelUid: channel.channelUid, enabled: true })) } }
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
async function renderPanel() {
  const container = document.createElement('div')
  document.body.append(container)
  const app = createApp({ render: () => h(SubagentRoutingPanel, { type: 'responses' }) })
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

  it('未激活草稿可直接启用，启用后按钮消失', async () => {
    get.mockResolvedValue(draft)
    put.mockResolvedValue({ ...draft, activated: true, revision: 'r2' })
    const container = await renderPanel()
    button(container, 'subagentRouting.activate')!.click()
    await flush()
    expect(put).toHaveBeenCalledWith('/api/responses/channels/subagent-routing', { revision: 'r1', policy: draft.policy })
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
      expect.stringContaining('Match A'), expect.stringContaining('Match B')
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
      revision: 'r1', policy: { model: 'sol-sun', channels: [
        { channelUid: '0', enabled: true }, { channelUid: '2', enabled: true }
      ] }
    })
  })

  it('拖拽放下后立即按新序列自动保存', async () => {
    const view = channelView()
    get.mockResolvedValue(view)
    put.mockImplementation((_url, body) => Promise.resolve({ ...view, activated: true, policy: body.policy, channels: body.policy.channels.map((entry: { channelUid: string }) => view.channels.find(channel => channel.channelUid === entry.channelUid)) }))
    const container = await renderPanel()
    const row = (name: string) => rows(container).find(item => item.textContent?.includes(name))!
    row('Match A').dispatchEvent(new Event('dragstart'))
    await nextTick()
    row('Hidden').dispatchEvent(new Event('drop'))
    await flush()
    expect(put).toHaveBeenCalledWith('/api/responses/channels/subagent-routing', {
      revision: 'r1', policy: { model: 'sol-sun', channels: [
        { channelUid: '1', enabled: true }, { channelUid: '0', enabled: true }, { channelUid: '2', enabled: true }
      ] }
    })
    expect(rows(container).map(item => item.textContent)).toEqual([
      expect.stringContaining('Hidden'), expect.stringContaining('Match A'), expect.stringContaining('Match B')
    ])
  })

  it('模型输入提交时自动保存，未变化时不重复保存', async () => {
    const view = { ...channelView(), activated: true }
    get.mockResolvedValue(view)
    put.mockResolvedValue({ ...view, policy: { ...view.policy, model: 'luna' } })
    const container = await renderPanel()
    const input = container.querySelector<HTMLInputElement>('#subagent-model-responses')!
    await setInput(input, 'luna')
    expect(put).not.toHaveBeenCalled()
    input.dispatchEvent(new Event('change', { bubbles: true }))
    await flush()
    expect(put).toHaveBeenCalledTimes(1)
    expect(put.mock.calls[0][1].policy.model).toBe('luna')
    input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }))
    await flush()
    expect(put).toHaveBeenCalledTimes(1)
  })

  it('保存期间锁定模型、拖动和重新加载，失败后回滚并提示', async () => {
    get.mockResolvedValue({ ...channelView(), activated: true })
    let rejectSave!: (error: Error) => void
    put.mockImplementation(() => new Promise((_, reject) => { rejectSave = reject }))
    const container = await renderPanel()
    const input = container.querySelector<HTMLInputElement>('#subagent-model-responses')!
    await setInput(input, 'luna')
    input.dispatchEvent(new Event('change', { bubbles: true }))
    await nextTick()
    expect(input.disabled).toBe(true)
    expect([...container.querySelectorAll('button')].every(item => item.disabled)).toBe(true)
    expect(rows(container).every(row => row.getAttribute('draggable') === 'false')).toBe(true)
    rejectSave(new Error('offline'))
    await flush()
    expect(input.disabled).toBe(false)
    expect(input.value).toBe('sol-sun')
    expect(container.textContent).toContain('offline')
  })

  it('暂停状态复用现有翻译，模糊映射预览不依赖键顺序', async () => {
    get.mockResolvedValue(channelView())
    const container = await renderPanel()
    expect(container.textContent).toContain('status.paused')
    expect(container.textContent).not.toContain('status.suspended')
    expect(container.querySelector('[draggable]')!.textContent).toContain('sol-target')
  })
})
