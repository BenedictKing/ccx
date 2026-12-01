// @vitest-environment jsdom

import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError, type Channel, type SubagentRoutingView } from '../services/api'
import SubagentRoutingPanel from './SubagentRoutingPanel.vue'

vi.mock('../i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('../services/api', async importOriginal => {
  const actual = await importOriginal<typeof import('../services/api')>()
  return { ...actual, api: { getSubagentRouting: vi.fn(), updateSubagentRouting: vi.fn(), getProtocolChannelModels: vi.fn() } }
})
const { api } = await import('../services/api')
const cloneView = () => JSON.parse(JSON.stringify(view)) as SubagentRoutingView

const view: SubagentRoutingView = {
  protocol: 'responses',
  activated: true,
  revision: 'r1',
  legacyMixed: false,
  policy: {
    model: 'sol',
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
      enabled: true,
      requestModel: 'sol',
      resolvedModel: 'actual-a',
      modelSupported: true
    },
    {
      channelUid: 'b',
      channelIndex: 1,
      channelName: 'B',
      serviceType: 'responses',
      status: 'active',
      effectiveState: 'active',
      enabled: true,
      requestModel: 'sol',
      resolvedModel: 'actual-b',
      modelSupported: true
    }
  ]
}

const wrappers: ReturnType<typeof mount>[] = []
function mountPanel(availableChannels: Channel[] = []) {
  const wrapper = mount(SubagentRoutingPanel, {
    props: { channelType: 'responses', availableChannels },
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
        'v-autocomplete': {
          name: 'ModelSelect',
          props: ['modelValue', 'disabled', 'items'],
          emits: ['update:modelValue', 'update:menu', 'update:search'],
          template: '<input class="policy-model" :value="modelValue" :disabled="disabled" @input="$emit(\'update:modelValue\', $event.target.value)">'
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
    vi.mocked(api.getProtocolChannelModels).mockReset()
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
    const firstPolicy = { model: 'sol', channels: [{ channelUid: 'a', enabled: false }, { channelUid: 'b', enabled: true }] }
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
    const reversed = { model: 'sol', channels: [{ channelUid: 'b', enabled: true }, { channelUid: 'a', enabled: true }] }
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

  it('未变化的模型选择不重复保存', async () => {
    const wrapper = mountPanel()
    await flushPromises()
    await wrapper.find('.policy-model').setValue('sol')
    await flushPromises()
    expect(api.updateSubagentRouting).not.toHaveBeenCalled()
  })

  it('保存冲突时读回最新配置并提示重新调整', async () => {
    vi.mocked(api.updateSubagentRouting).mockRejectedValue(new ApiError('conflict', 409))
    const latest = cloneView()
    latest.revision = 'r2'
    latest.policy.model = 'astra'
    const wrapper = mountPanel()
    await flushPromises()
    vi.mocked(api.getSubagentRouting).mockResolvedValue(latest)
    await wrapper.findAll('.policy-switch')[0].setValue(false)
    await flushPromises()
    expect(api.getSubagentRouting).toHaveBeenCalledTimes(2)
    expect(checked(wrapper, 0)).toBe(true)
    expect(wrapper.find('.policy-model').element).toHaveProperty('value', 'astra')
    expect(wrapper.text()).toContain('subagentRouting.conflictHint')
    expect(wrapper.emitted('error')).toHaveLength(1)
  })

  it('保存期间锁定编辑，失败后回滚到服务端配置并提示错误', async () => {
    let rejectSave!: (_error: Error) => void
    vi.mocked(api.updateSubagentRouting).mockImplementation(() => new Promise((_, reject) => { rejectSave = reject }))
    const wrapper = mountPanel()
    await flushPromises()
    await wrapper.find('.policy-model').setValue('luna')
    expect(wrapper.find('.policy-model').attributes('disabled')).toBeDefined()
    expect(wrapper.findAll('.policy-switch').every(input => input.attributes('disabled') !== undefined)).toBe(true)
    expect(wrapper.find('.drag-reverse').attributes('disabled')).toBeDefined()
    rejectSave(new Error('offline'))
    await flushPromises()
    expect(wrapper.find('.policy-model').attributes('disabled')).toBeUndefined()
    expect(wrapper.find('.policy-model').element).toHaveProperty('value', 'sol')
    expect(wrapper.text()).toContain('offline')
    expect(api.updateSubagentRouting).toHaveBeenCalledTimes(1)
  })

  it('暂停状态复用已存在的翻译，映射平局采用固定规则', async () => {
    const data = cloneView()
    data.policy.model = 'sol-sun'
    data.channels[0].status = 'suspended'
    data.channels[0].modelMapping = { sun: 'sun-target', sol: 'sol-target' }
    vi.mocked(api.getSubagentRouting).mockResolvedValue(data)
    const wrapper = mountPanel()
    await flushPromises()
    expect(wrapper.text()).toContain('status.paused')
    expect(wrapper.text()).not.toContain('status.suspended')
    expect(wrapper.findAll('.model-preview')[0].text()).toContain('sol-target')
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
      effectiveState: 'disabled',
      resolvedModel: 'actual-c'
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
      model: 'sol',
      channels: [
        { channelUid: 'a', enabled: false },
        { channelUid: 'b', enabled: true }
      ]
    })
  })

  it('协议切换后忽略前一协议的延迟保存响应', async () => {
    let resolveSave!: (_view: SubagentRoutingView) => void
    vi.mocked(api.updateSubagentRouting).mockImplementation(() => new Promise(resolve => { resolveSave = resolve }))
    const wrapper = mountPanel()
    await flushPromises()
    await wrapper.find('.policy-model').setValue('luna')
    const nextView = cloneView()
    nextView.protocol = 'messages'
    nextView.policy.model = 'haiku'
    vi.mocked(api.getSubagentRouting).mockResolvedValue(nextView)
    await wrapper.setProps({ channelType: 'messages' })
    await flushPromises()
    resolveSave(cloneView())
    await flushPromises()
    expect(wrapper.find('.policy-model').element).toHaveProperty('value', 'haiku')
    expect(wrapper.find('.policy-model').attributes('disabled')).toBeUndefined()
  })

  it('后台刷新直接采用服务端变化，保存发起后到达的旧刷新结果被丢弃', async () => {
    const wrapper = mountPanel()
    await flushPromises()
    const next = cloneView()
    next.policy.model = 'astra'
    next.channels[0].channelName = 'A updated'
    vi.mocked(api.getSubagentRouting).mockResolvedValue(next)
    await wrapper.setProps({ availableChannels: [] })
    await flushPromises()
    expect(wrapper.find('.policy-model').element).toHaveProperty('value', 'astra')
    expect(wrapper.text()).toContain('A updated')

    let resolveLoad!: (_view: SubagentRoutingView) => void
    vi.mocked(api.getSubagentRouting).mockImplementation(() => new Promise(resolve => { resolveLoad = resolve }))
    await wrapper.setProps({ availableChannels: [] })
    const saved = cloneView()
    saved.policy.model = 'luna'
    vi.mocked(api.updateSubagentRouting).mockResolvedValue(saved)
    await wrapper.find('.policy-model').setValue('luna')
    await flushPromises()
    resolveLoad(cloneView())
    await flushPromises()
    expect(wrapper.find('.policy-model').element).toHaveProperty('value', 'luna')
  })

  it('模型搜索不修改保存值，清空选择自动保存为空而非占位文案', async () => {
    const wrapper = mountPanel()
    await flushPromises()
    const select = wrapper.findComponent({ name: 'ModelSelect' })
    select.vm.$emit('update:search', 'uuu')
    await flushPromises()
    expect(wrapper.find('.policy-model').element).toHaveProperty('value', 'sol')
    expect(api.updateSubagentRouting).not.toHaveBeenCalled()
    vi.mocked(api.updateSubagentRouting).mockResolvedValue({ ...cloneView(), policy: { ...view.policy, model: '' } })
    select.vm.$emit('update:modelValue', null)
    await flushPromises()
    expect(api.updateSubagentRouting).toHaveBeenCalledWith('responses', 'r1', expect.objectContaining({ model: '' }))
  })
})
