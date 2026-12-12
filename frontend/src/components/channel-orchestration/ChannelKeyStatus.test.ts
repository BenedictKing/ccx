// @vitest-environment jsdom
/* eslint-disable vue/one-component-per-file */
import { mount } from '@vue/test-utils'
import { defineComponent, nextTick } from 'vue'
import { describe, expect, it, vi } from 'vitest'
import type { Channel, ChannelMetrics } from '../../services/api'
import ChannelKeyStatus from './ChannelKeyStatus.vue'

vi.mock('../../i18n', () => ({
  useI18n: () => ({
    t: (key: string, params?: Record<string, unknown>) => (params ? `${key}${JSON.stringify(params)}` : key)
  })
}))

const chipStub = defineComponent({
  name: 'VChip',
  props: { color: { type: String, default: undefined } },
  emits: ['click'],
  template: '<span class="chip" :data-color="color" v-bind="$attrs" @click="$emit(\'click\')"><slot /></span>'
})
const tooltipStub = defineComponent({ name: 'VTooltip', template: '<div class="tooltip"><slot /></div>' })
const iconStub = defineComponent({ name: 'VIcon', template: '<i />' })

const now = Date.parse('2026-12-07T03:00:00Z')
const resetAt = '2026-12-07T05:49:29Z'

const channel: Channel = {
  name: 'open-bigmodel',
  index: 0,
  baseUrl: 'https://open.bigmodel.cn',
  serviceType: 'claude',
  status: 'active',
  apiKeys: ['sk-live-0000000000000001', 'sk-cool-0000000000000002', 'sk-paused-0000000000000003'],
  apiKeyConfigs: [{ key: 'sk-paused-0000000000000003', enabled: false }],
  disabledApiKeys: [
    {
      key: 'sk-usage-000000000000003',
      reason: 'usage_limit',
      message: '',
      disabledAt: '2026-12-07T02:22:48Z',
      recoverAt: resetAt
    },
    { key: 'sk-auth-0000000000000004', reason: 'authentication_error', message: '', disabledAt: '2026-12-07T02:22:48Z' }
  ]
}
const metrics = {
  channelIndex: 0,
  requestCount: 0,
  successCount: 0,
  failureCount: 0,
  successRate: 100,
  errorRate: 0,
  consecutiveFailures: 0,
  latency: 0,
  keyStates: [{}, { cooldownUntil: resetAt }, {}]
} as ChannelMetrics

function render(props: Partial<{ channel: Channel; metrics?: ChannelMetrics }> = {}) {
  return mount(ChannelKeyStatus, {
    props: { channel, metrics, now, ...props },
    global: { stubs: { VChip: chipStub, VTooltip: tooltipStub, VIcon: iconStub } }
  })
}

describe('ChannelKeyStatus', () => {
  it('主徽标合并显示暂停数，不重复显示受限计数', () => {
    const wrapper = render()
    const chips = wrapper.findAll('.chip')
    expect(chips).toHaveLength(1)
    expect(chips[0].text()).toContain('1/4')
    expect(chips[0].find('.paused-key-count').text()).toBe('1')
    expect(chips[0].attributes('data-color')).toBe('warning')
    expect(wrapper.find('[data-testid="blacklisted-keys-chip"]').exists()).toBe(false)
    expect(wrapper.find('.tooltip').exists()).toBe(false)
  })

  it('悬停主徽标时才挂载提示，并合并列出受限与拉黑原因', async () => {
    const wrapper = render()
    await wrapper.findAll('.chip')[0].element.parentElement!.dispatchEvent(new Event('mouseenter'))
    await nextTick()
    const text = wrapper.get('.tooltip').text()
    expect(text).toContain('orchestration.keyStatus.limitedKeys{"count":1}')
    expect(text).toContain('orchestration.keyStatus.issue.cooldown')
    expect(text).toContain('orchestration.pausedKeys{"count":1}')
    expect(text).toContain('orchestration.blacklistedKeys')
    expect(text).toContain('channelCard.blacklistReason.usage_limit')
    expect(text).toContain('orchestration.keyStatus.recoverAt')
    expect(text).toContain('orchestration.keyStatus.recoverManual')
  })

  it('没有可调度 Key 时主徽标为错误色；无运行态数据时与旧显示一致', () => {
    const blocked = render({
      metrics: { ...metrics, keyStates: [{ cooldownUntil: resetAt }, { circuitState: 'open' }] }
    })
    expect(blocked.findAll('.chip')[0].text()).toContain('0/4')
    expect(blocked.findAll('.chip')[0].attributes('data-color')).toBe('error')

    const plain = render({ channel: { ...channel, apiKeyConfigs: [], disabledApiKeys: [] }, metrics: undefined })
    expect(plain.findAll('.chip')).toHaveLength(1)
    expect(plain.findAll('.chip')[0].text()).toBe('3')
    expect(plain.findAll('.chip')[0].attributes('data-color')).toBeUndefined()
  })
})
