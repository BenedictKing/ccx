// @vitest-environment jsdom
import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import ChannelStatusBadge from './ChannelStatusBadge.vue'
import type { ChannelMetrics } from '../services/api'

vi.mock('../i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const metrics = (circuitState: ChannelMetrics['circuitState']): ChannelMetrics => ({
  channelIndex: 0,
  requestCount: 0,
  successCount: 0,
  failureCount: 0,
  successRate: 100,
  errorRate: 0,
  consecutiveFailures: 0,
  latency: 0,
  circuitState,
})

function renderBadge(metricsData?: ChannelMetrics) {
  return mount(ChannelStatusBadge, {
    props: { status: 'active', metrics: metricsData },
    global: { stubs: { VIcon: true, VTooltip: true } },
  })
}

describe('ChannelStatusBadge 熔断状态', () => {
  it.each([
    [metrics('open'), 'status.tripped', 'status-tripped'],
    [metrics('half_open'), 'status.probing', 'status-probing'],
    [metrics('closed'), 'status.normal', 'status-normal'],
    [undefined, 'status.normal', 'status-normal'],
  ])('按指标渲染状态徽标', (metricsData, label, statusClass) => {
    const wrapper = renderBadge(metricsData)
    expect(wrapper.text()).toContain(label)
    expect(wrapper.find('.status-badge').classes()).toContain(statusClass)
  })
})
