// @vitest-environment jsdom

import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError, type Channel, type ChannelRecentActivity, type SubagentRoutingView } from '../services/api'
import SubagentRoutingPanel from './SubagentRoutingPanel.vue'

vi.mock('../i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('../services/api', async importOriginal => {
  const actual = await importOriginal<typeof import('../services/api')>()
  return { ...actual, api: { getSubagentRouting: vi.fn(), updateSubagentRouting: vi.fn() } }
})
const { api } = await import('../services/api')
const cloneView = () => JSON.parse(JSON.stringify(view)) as SubagentRoutingView

const view: SubagentRoutingView = {
  protocol: 'responses',
  activated: true,
  revision: 'r1',
  policy: {
    channels: [
      { channelUid: 'a', enabled: true },
      { channelUid: 'b', enabled: true }
    ]
  },
  channels: [
    {
      channelUid: 'a',
      channelIndex: 0,
      channelName: 'A',
      serviceType: 'responses',
      status: 'active',
      effectiveState: 'active',
      enabled: true
    },
    {
      channelUid: 'b',
      channelIndex: 1,
      channelName: 'B',
      serviceType: 'responses',
      status: 'active',
      effectiveState: 'active',
      enabled: true
    }
  ]
}

const makeChannel = (name: string) =>
  ({ channelUid: 'a', index: 0, name, serviceType: 'responses', status: 'active' }) as unknown as Channel

const wrappers: ReturnType<typeof mount>[] = []
function mountPanel(availableChannels: Channel[] = [], dashboardRecentActivity: ChannelRecentActivity[] = []) {
  const wrapper = mount(SubagentRoutingPanel, {
    props: { channelType: 'responses', availableChannels, dashboardRecentActivity },
    attachTo: document.body,
    global: {
      stubs: {
        draggable: {
          props: ['modelValue', 'disabled'],
          emits: ['update:modelValue', 'change'],
          template:
            '<div><button class="drag-reverse" :disabled="disabled" @click="$emit(\'update:modelValue\', [...modelValue].reverse()); $emit(\'change\', {})">reverse</button><template v-for="(element, index) in modelValue" :key="element.channelUid"><slot name="item" :element="element" :index="index" /></template></div>'
        },
        'v-switch': {
          props: ['modelValue', 'disabled'],
          emits: ['update:modelValue'],
          template:
            '<input type="checkbox" class="policy-switch" :checked="modelValue" :disabled="disabled" @change="$emit(\'update:modelValue\', $event.target.checked)">'
        },
        'v-btn': {
          props: ['disabled'],
          emits: ['click'],
          template: '<button :disabled="disabled" @click="$emit(\'click\')"><slot /></button>'
        },
        'v-text-field': true,
        'v-icon': true,
        'v-chip': { template: '<div><slot /></div>' },
        'v-alert': { template: '<div><slot /></div>' },
        'v-card': { template: '<div><slot /></div>' },
        'v-spacer': true,
        'v-divider': true,
        'v-skeleton-loader': true,
        'v-progress-circular': true
      }
    }
  })
  wrappers.push(wrapper)
  return wrapper
}

describe('SubagentRoutingPanel', () => {
  afterEach(() => {
    wrappers.splice(0).forEach(wrapper => wrapper.unmount())
    vi.unstubAllGlobals()
  })
  beforeEach(() => {
    vi.mocked(api.getSubagentRouting).mockReset().mockResolvedValue(cloneView())
    vi.mocked(api.updateSubagentRouting).mockReset()
  })

  const activateButton = (wrapper: ReturnType<typeof mountPanel>) =>
    wrapper.findAll('button').find(button => button.text().includes('subagentRouting.activate'))
  const checked = (wrapper: ReturnType<typeof mountPanel>, index: number) =>
    (wrapper.findAll('.policy-switch')[index].element as unknown as { checked: boolean }).checked

  it('未激活的迁移草稿可不做调整直接启用', async () => {
    const draft = { ...cloneView(), activated: false }
    vi.mocked(api.getSubagentRouting).mockResolvedValue(draft)
    vi.mocked(api.updateSubagentRouting).mockResolvedValue(cloneView())
    const wrapper = mountPanel()
    await flushPromises()
    await activateButton(wrapper)!.trigger('click')
    await flushPromises()
    expect(api.updateSubagentRouting).toHaveBeenCalledWith('responses', 'r1', draft.policy)
    expect(wrapper.emitted('success')).toHaveLength(1)
    expect(activateButton(wrapper)).toBeUndefined()
  })

  it('切换参与开关立即按 UID 自动保存，并采用服务端返回的 revision', async () => {
    const wrapper = mountPanel()
    await flushPromises()
    const firstPolicy = {
      channels: [
        { channelUid: 'a', enabled: false },
        { channelUid: 'b', enabled: true }
      ]
    }
    vi.mocked(api.updateSubagentRouting).mockResolvedValueOnce({ ...cloneView(), revision: 'r2', policy: firstPolicy })
    await wrapper.findAll('.policy-switch')[0].setValue(false)
    await flushPromises()
    expect(api.updateSubagentRouting).toHaveBeenLastCalledWith('responses', 'r1', firstPolicy)
    vi.mocked(api.updateSubagentRouting).mockResolvedValueOnce({ ...cloneView(), revision: 'r3' })
    await wrapper.findAll('.policy-switch')[0].setValue(true)
    await flushPromises()
    expect(api.updateSubagentRouting).toHaveBeenLastCalledWith('responses', 'r2', cloneView().policy)
    expect(wrapper.emitted('success')).toBeUndefined()
  })

  it('拖拽结束立即按新顺序自动保存', async () => {
    const reversed = {
      channels: [
        { channelUid: 'b', enabled: true },
        { channelUid: 'a', enabled: true }
      ]
    }
    const saved = cloneView()
    saved.policy = reversed
    saved.channels.reverse()
    vi.mocked(api.updateSubagentRouting).mockResolvedValue(saved)
    const wrapper = mountPanel()
    await flushPromises()
    await wrapper.find('.drag-reverse').trigger('click')
    await flushPromises()
    expect(api.updateSubagentRouting).toHaveBeenCalledWith('responses', 'r1', reversed)
    expect(wrapper.findAll('.sa-name').map(name => name.text())).toEqual(['B', 'A'])
  })

  it('开关值未变化时不重复保存', async () => {
    const wrapper = mountPanel()
    await flushPromises()
    await wrapper.findAll('.policy-switch')[0].setValue(true)
    await flushPromises()
    expect(api.updateSubagentRouting).not.toHaveBeenCalled()
  })

  it('保存冲突时读回最新配置并提示重新调整', async () => {
    vi.mocked(api.updateSubagentRouting).mockRejectedValue(
      new ApiError('conflict', 409, { code: 'SUBAGENT_ROUTING_CONFLICT' })
    )
    const latest = cloneView()
    latest.revision = 'r2'
    latest.channels[0].channelName = 'A latest'
    const wrapper = mountPanel()
    await flushPromises()
    vi.mocked(api.getSubagentRouting).mockResolvedValue(latest)
    await wrapper.findAll('.policy-switch')[0].setValue(false)
    await flushPromises()
    expect(api.getSubagentRouting).toHaveBeenCalledTimes(2)
    expect(checked(wrapper, 0)).toBe(true)
    expect(wrapper.text()).toContain('A latest')
    expect(wrapper.text()).toContain('subagentRouting.conflictHint')
    expect(wrapper.emitted('error')).toEqual([['subagentRouting.conflictHint']])
  })

  it('未知错误码的 409 走通用失败，不重新读取配置', async () => {
    vi.mocked(api.updateSubagentRouting).mockRejectedValue(new ApiError('unknown conflict', 409, { code: 'UNKNOWN' }))
    const wrapper = mountPanel()
    await flushPromises()
    await wrapper.findAll('.policy-switch')[0].setValue(false)
    await flushPromises()
    expect(api.getSubagentRouting).toHaveBeenCalledTimes(1)
    expect(checked(wrapper, 0)).toBe(true)
    expect(wrapper.text()).toContain('unknown conflict')
    expect(wrapper.text()).not.toContain('subagentRouting.conflictHint')
    expect(wrapper.emitted('error')).toHaveLength(1)
  })

  it('保存期间锁定编辑，失败后回滚到服务端配置并提示错误', async () => {
    let rejectSave!: (_error: Error) => void
    vi.mocked(api.updateSubagentRouting).mockImplementation(
      () =>
        new Promise((_, reject) => {
          rejectSave = reject
        })
    )
    const wrapper = mountPanel()
    await flushPromises()
    await wrapper.findAll('.policy-switch')[0].setValue(false)
    expect(wrapper.findAll('.policy-switch').every(input => input.attributes('disabled') !== undefined)).toBe(true)
    expect(wrapper.find('.drag-reverse').attributes('disabled')).toBeDefined()
    rejectSave(new Error('offline'))
    await flushPromises()
    expect(wrapper.findAll('.policy-switch').every(input => input.attributes('disabled') === undefined)).toBe(true)
    expect(checked(wrapper, 0)).toBe(true)
    expect(wrapper.text()).toContain('offline')
    expect(api.updateSubagentRouting).toHaveBeenCalledTimes(1)
  })

  it('暂停状态复用已存在的翻译', async () => {
    const data = cloneView()
    data.channels[0].status = 'suspended'
    vi.mocked(api.getSubagentRouting).mockResolvedValue(data)
    const wrapper = mountPanel()
    await flushPromises()
    expect(wrapper.text()).toContain('status.paused')
    expect(wrapper.text()).not.toContain('status.suspended')
  })

  it('备用池渠道不进入子代理序列，也不会随自动保存写回', async () => {
    const data = cloneView()
    data.policy.channels.splice(1, 0, { channelUid: 'c', enabled: true })
    data.channels.splice(1, 0, {
      ...data.channels[1],
      channelUid: 'c',
      channelIndex: 2,
      channelName: 'C',
      status: 'disabled',
      effectiveState: 'disabled'
    })
    vi.mocked(api.getSubagentRouting).mockResolvedValue(data)
    vi.mocked(api.updateSubagentRouting).mockResolvedValue(data)
    const wrapper = mountPanel()
    await flushPromises()
    expect(wrapper.text()).not.toContain('status.disabled')
    expect(wrapper.findAll('.sa-name').map(name => name.text())).toEqual(['A', 'B'])
    await wrapper.findAll('.policy-switch')[0].setValue(false)
    await flushPromises()
    expect(api.updateSubagentRouting).toHaveBeenCalledWith('responses', 'r1', {
      channels: [
        { channelUid: 'a', enabled: false },
        { channelUid: 'b', enabled: true }
      ]
    })
  })

  it('协议切换后忽略前一协议的延迟保存响应', async () => {
    let resolveSave!: (_view: SubagentRoutingView) => void
    vi.mocked(api.updateSubagentRouting).mockImplementation(
      () =>
        new Promise(resolve => {
          resolveSave = resolve
        })
    )
    const wrapper = mountPanel()
    await flushPromises()
    await wrapper.findAll('.policy-switch')[0].setValue(false)
    const nextView = cloneView()
    nextView.protocol = 'messages'
    nextView.channels[0].channelName = 'Messages A'
    vi.mocked(api.getSubagentRouting).mockResolvedValue(nextView)
    await wrapper.setProps({ channelType: 'messages' })
    await flushPromises()
    resolveSave(cloneView())
    await flushPromises()
    expect(wrapper.text()).toContain('Messages A')
    expect(wrapper.findAll('.policy-switch').every(input => input.attributes('disabled') === undefined)).toBe(true)
  })

  it('后台刷新直接采用服务端变化，保存发起后到达的旧刷新结果被丢弃', async () => {
    const wrapper = mountPanel()
    await flushPromises()
    const next = cloneView()
    next.channels[0].channelName = 'A updated'
    vi.mocked(api.getSubagentRouting).mockResolvedValue(next)
    await wrapper.setProps({ availableChannels: [makeChannel('A updated')] })
    await flushPromises()
    expect(wrapper.text()).toContain('A updated')

    let resolveLoad!: (_view: SubagentRoutingView) => void
    vi.mocked(api.getSubagentRouting).mockImplementation(
      () =>
        new Promise(resolve => {
          resolveLoad = resolve
        })
    )
    await wrapper.setProps({ availableChannels: [makeChannel('A renamed')] })
    const saved = cloneView()
    saved.channels[0].channelName = 'A saved'
    vi.mocked(api.updateSubagentRouting).mockResolvedValue(saved)
    await wrapper.findAll('.policy-switch')[0].setValue(false)
    await flushPromises()
    resolveLoad(cloneView())
    await flushPromises()
    expect(wrapper.text()).toContain('A saved')
  })

  it('dashboard 轮询换新数组但视图字段未变时不重新读取', async () => {
    const wrapper = mountPanel([makeChannel('A')])
    await flushPromises()
    const calls = vi.mocked(api.getSubagentRouting).mock.calls.length
    await wrapper.setProps({ availableChannels: [makeChannel('A')] })
    await flushPromises()
    expect(vi.mocked(api.getSubagentRouting).mock.calls.length).toBe(calls)
    await wrapper.setProps({ availableChannels: [{ ...makeChannel('A'), status: 'suspended' }] })
    await flushPromises()
    expect(vi.mocked(api.getSubagentRouting).mock.calls.length).toBe(calls + 1)
  })

  it('按渠道显示实时请求柱状图并跟随 dashboard 更新', async () => {
    const makeActivity = (channelIndex: number, requestCount: number, failureCount = 0): ChannelRecentActivity => ({
      channelIndex,
      segments: {
        149: {
          requestCount,
          successCount: requestCount - failureCount,
          failureCount,
          inputTokens: 0,
          outputTokens: 0
        }
      },
      totalSegs: 150,
      rpm: requestCount,
      tpm: 0
    })
    const wrapper = mountPanel([], [makeActivity(0, 4), makeActivity(1, 2, 2)])
    await flushPromises()

    let rows = wrapper.findAll('.sa-row')
    expect(rows[0].findAll('.activity-bar')).toHaveLength(1)
    expect(rows[0].get('.activity-bar').attributes('fill')).toBe('url(#ccx-act-g0)')
    expect(rows[1].get('.activity-bar').attributes('fill')).toBe('url(#ccx-act-g6)')

    await wrapper.setProps({ dashboardRecentActivity: [makeActivity(0, 8, 4)] })
    await flushPromises()
    rows = wrapper.findAll('.sa-row')
    expect(rows[0].get('.activity-bar').attributes('fill')).toBe('url(#ccx-act-g3)')
    expect(rows[1].findAll('.activity-bar')).toHaveLength(0)
  })
})
