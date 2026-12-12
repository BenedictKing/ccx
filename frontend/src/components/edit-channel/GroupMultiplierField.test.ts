// @vitest-environment jsdom
/* eslint-disable vue/one-component-per-file, vue/require-prop-types */
import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent, h } from 'vue'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import GroupMultiplierField from './GroupMultiplierField.vue'
import api from '../../services/api'

vi.mock('../../i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('../../services/api', () => ({ default: { listSiteAccounts: vi.fn() } }))

const box = defineComponent({
  setup(_, { slots }) {
    return () => h('div', slots.default?.())
  }
})
const field = defineComponent({
  props: ['label', 'modelValue'],
  emits: ['update:modelValue'],
  setup: () => () => h('div')
})
const button = defineComponent({
  emits: ['click'],
  setup(_, { slots, emit }) {
    return () => h('button', { onClick: () => emit('click') }, slots.default?.())
  }
})
const account = {
  uid: 'account-1',
  siteType: 'newapi',
  baseUrl: 'https://relay.example',
  createdAt: '',
  updatedAt: '',
  siteRechargePrice: 7.3
}

function renderField(props: Record<string, unknown> = {}) {
  return mount(GroupMultiplierField, {
    props,
    global: { stubs: { VTextField: field, VBtn: button, VChip: box, VIcon: box } }
  })
}

function rechargeField(wrapper: ReturnType<typeof renderField>) {
  const input = wrapper.findAllComponents(field).find(item => item.props('label') === 'channelEditor.auth.rechargeRate')
  expect(input).toBeDefined()
  return input!
}

beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(api.listSiteAccounts).mockResolvedValue({ accounts: [account] })
})

describe('渠道充值汇率字段', () => {
  it('输入数字更新汇率，清空恢复默认', async () => {
    const wrapper = renderField({ rechargeRate: null })
    rechargeField(wrapper).vm.$emit('update:modelValue', '1.2')
    rechargeField(wrapper).vm.$emit('update:modelValue', '')
    expect(wrapper.emitted('update:rechargeRate')).toEqual([[1.2], [null]])
    expect(api.listSiteAccounts).not.toHaveBeenCalled()
  })

  it('绑定账号时只展示站点公示价格，点击采用才写入', async () => {
    const wrapper = renderField({ rechargeRate: null, siteAccountUid: 'account-1' })
    await flushPromises()
    expect(wrapper.text()).toContain('channelEditor.group.siteRechargePrice')
    expect(wrapper.emitted('update:rechargeRate')).toBeUndefined()
    await wrapper
      .findAll('button')
      .find(item => item.text() === 'channelEditor.group.useSiteRechargePrice')!
      .trigger('click')
    expect(wrapper.emitted('update:rechargeRate')).toEqual([[7.3]])
  })

  it('已采用站点价格时隐藏采用按钮', async () => {
    const wrapper = renderField({ rechargeRate: 7.3, siteAccountUid: 'account-1' })
    await flushPromises()
    expect(wrapper.findAll('button').some(item => item.text() === 'channelEditor.group.useSiteRechargePrice')).toBe(
      false
    )
  })
})
