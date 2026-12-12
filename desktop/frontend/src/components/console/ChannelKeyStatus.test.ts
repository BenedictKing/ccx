import { createApp, nextTick, type App, type InjectionKey, type Ref } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Channel, ChannelMetrics } from '@/services/admin-api'
import ChannelKeyStatus from './ChannelKeyStatus.vue'

vi.mock('@/composables/useLanguage', () => ({
  useLanguage: () => ({
    t: (key: string, params?: Record<string, string>) => (params ? `${key}${JSON.stringify(params)}` : key)
  })
}))

// reka-ui 的浮层定位依赖真实布局；这里只保留“触发后才挂载内容”的语义。
const tooltipOpen = Symbol('tooltip-open') as InjectionKey<Ref<boolean>>
vi.mock('@/components/ui/tooltip', async () => {
  const { defineComponent, h, inject, provide, ref } = await import('vue')
  return {
    Tooltip: defineComponent({
      setup(_props, { slots }) {
        provide(tooltipOpen, ref(false))
        return () => h('div', { class: 'tooltip-root' }, slots.default?.())
      }
    }),
    TooltipTrigger: defineComponent({
      setup(_props, { slots }) {
        const open = inject(tooltipOpen, ref(false))
        return () =>
          h(
            'span',
            {
              onPointermove: () => {
                open.value = true
              },
              onPointerleave: () => {
                open.value = false
              },
              onFocusin: () => {
                open.value = true
              },
              onFocusout: () => {
                open.value = false
              }
            },
            slots.default?.()
          )
      }
    }),
    TooltipContent: defineComponent({
      setup(_props, { slots }) {
        const open = inject(tooltipOpen, ref(false))
        return () => (open.value ? h('div', { class: 'tooltip' }, slots.default?.()) : null)
      }
    })
  }
})

const now = Date.parse('2026-12-07T03:00:00Z')
const resetAt = '2026-12-07T05:49:29Z'

const channel: Channel = {
  index: 0,
  name: 'open-bigmodel',
  serviceType: 'claude',
  baseUrl: 'https://open.bigmodel.cn',
  status: 'active',
  apiKeys: ['sk-live-0000000000000001', 'sk-cool-0000000000000002', 'sk-paused-0000000000000003'],
  apiKeyConfigs: [{ key: 'sk-paused-0000000000000003', enabled: false }],
  disabledApiKeys: [
    {
      key: 'sk-usage-000000000000004',
      reason: 'usage_limit',
      message: '',
      disabledAt: '2026-12-07T02:22:48Z',
      recoverAt: resetAt
    },
    {
      key: 'sk-usage-000000000000004',
      reason: 'usage_limit',
      message: '',
      disabledAt: '2026-12-07T02:22:48Z',
      recoverAt: resetAt
    },
    { key: 'sk-auth-0000000000000005', reason: 'authentication_error', message: '', disabledAt: '2026-12-07T02:22:48Z' }
  ]
}
const metrics: ChannelMetrics = {
  channelIndex: 0,
  requestCount: 0,
  successCount: 0,
  failureCount: 0,
  successRate: 100,
  errorRate: 0,
  consecutiveFailures: 0,
  latency: 0,
  keyStates: [{}, { cooldownUntil: resetAt }, {}]
}

let apps: App[] = []
let hovered: HTMLElement | null = null

function render(props: { channel?: Channel; metrics?: ChannelMetrics } = {}) {
  const root = document.createElement('div')
  document.body.append(root)
  const onEdit = vi.fn()
  const app = createApp(ChannelKeyStatus, { channel, metrics, onEdit, ...props })
  app.mount(root)
  apps.push(app)
  return { root, onEdit }
}

function must<T>(value: T | null | undefined, label: string): T {
  if (value == null) throw new Error(`missing ${label}`)
  return value
}

const tooltip = (root: HTMLElement) => must(root.querySelector<HTMLElement>('.tooltip'), 'tooltip')
const badge = (root: HTMLElement) =>
  must(root.querySelector<HTMLElement>('[data-testid="main-keys-badge"]'), 'main-keys-badge')
const chip = (root: HTMLElement, id: string) => must(root.querySelector<HTMLElement>(`[data-testid="${id}"]`), id)

async function hover(element: HTMLElement) {
  hovered?.dispatchEvent(new Event('pointerleave'))
  hovered = element
  element.dispatchEvent(new Event('pointermove'))
  await nextTick()
}

describe('ChannelKeyStatus', () => {
  beforeEach(() => {
    apps = []
    vi.useFakeTimers({ toFake: ['Date'], now })
  })

  afterEach(() => {
    apps.forEach(app => app.unmount())
    document.body.innerHTML = ''
    hovered = null
    vi.useRealTimers()
  })

  it('主徽标显示可调度/含拉黑的总数，并在同一徽标内标出暂停数量', () => {
    const { root } = render()
    expect(badge(root).textContent?.trim()).toContain('1/4 keys')
    expect(badge(root).className).toContain('border-amber-500/40')
    expect(chip(root, 'paused-keys-count').textContent?.trim()).toBe('1')
    expect(root.querySelector('[data-testid="paused-keys-chip"]')).toBeNull()
    expect(root.querySelectorAll('button')).toHaveLength(1)
    expect(root.querySelector('[data-testid="blacklisted-keys-chip"]')).toBeNull()
    expect(root.querySelector('.tooltip')).toBeNull()
  })

  it('拉黑 Key 并入主徽标计数，不再显示独立徽标', () => {
    const { root } = render({
      channel: {
        ...channel,
        apiKeys: [1, 2, 3, 4].map(i => `sk-live-${String(i).padStart(16, '0')}`),
        apiKeyConfigs: [],
        disabledApiKeys: [1, 2, 3].map(i => ({
          key: `sk-live-${String(i).padStart(16, '0')}`,
          reason: 'usage_limit',
          message: '',
          disabledAt: '2026-12-07T02:22:48Z',
          recoverAt: resetAt
        }))
      },
      metrics: { ...metrics, keyStates: [{}, {}, {}, {}] }
    })
    expect(badge(root).textContent?.trim()).toBe('1/4 keys')
    expect(badge(root).className).toContain('border-amber-500/40')
    expect(root.querySelector('[data-testid="limited-keys-chip"]')).toBeNull()
    expect(root.querySelector('[data-testid="blacklisted-keys-chip"]')).toBeNull()
  })

  it('悬停时才挂载提示，主徽标合并列出受限与拉黑原因', async () => {
    const { root } = render()

    await hover(badge(root).parentElement!)
    const text = tooltip(root).textContent ?? ''
    expect(text).toContain('orchestration.keyStatus.schedulable{"schedulable":"1","total":"4"}')
    expect(text).toContain('orchestration.blacklistedKeys{"count":"2"}')
    expect(text).toContain('channelCard.blacklistReason.usage_limit')
    expect(text).toContain('orchestration.keyStatus.recoverAt')
    expect(text).toContain('channelCard.blacklistReason.authentication_error')
    expect(text).toContain('orchestration.keyStatus.recoverManual')

    expect(text).toContain('orchestration.keyStatus.limitedKeys{"count":"1"}')
    expect(text).toContain('sk-coo***002：orchestration.keyStatus.issue.cooldown')
    expect(text).toContain('orchestration.pausedKeys{"count":"1"}')
  })

  it('跨天的截止时间带日期', async () => {
    const { root } = render({ metrics: { ...metrics, keyStates: [{}, { cooldownUntil: '2026-12-10T05:49:29Z' }, {}] } })
    await hover(badge(root).parentElement!)
    expect(tooltip(root).textContent).toMatch(/issue\.cooldown\{"time":"\d{2}-\d{2} \d{2}:\d{2}"\}/)
  })

  it('仅部分模型受限的 Key 仍计入可调度数，只在主徽标提示中列出', async () => {
    const { root } = render({
      channel: {
        ...channel,
        apiKeyConfigs: [],
        disabledApiKeys: [],
        disabledKeyModels: [
          {
            key: 'sk-live-0000000000000001',
            model: 'gpt-5',
            reason: 'model_not_found',
            disabledAt: '2026-12-07T02:22:48Z',
            recoverAt: resetAt
          }
        ]
      },
      metrics: { ...metrics, keyStates: [{ circuitState: 'half_open' }, { cooldownUntil: '2000-01-01T00:00:00Z' }, {}] }
    })
    expect(badge(root).textContent?.trim()).toBe('3 keys')
    expect(root.querySelector('[data-testid="limited-keys-chip"]')).toBeNull()
    await hover(badge(root).parentElement!)
    const text = tooltip(root).textContent ?? ''
    expect(text).toContain('orchestration.keyStatus.issue.halfOpen')
    expect(text).toContain('orchestration.keyStatus.issue.modelRestricted{"model":"gpt-5"}')
  })

  it('没有可调度 Key 时主徽标为错误色', () => {
    const { root } = render({
      channel: { ...channel, apiKeyConfigs: [] },
      metrics: {
        ...metrics,
        keyStates: [
          { circuitState: 'open' },
          { cooldownUntil: resetAt },
          { circuitState: 'open', nextRetryAt: resetAt }
        ]
      }
    })
    expect(badge(root).textContent?.trim()).toBe('0/5 keys')
    expect(badge(root).className).toContain('border-rose-500/40')
    expect(root.querySelectorAll('button')).toHaveLength(1)
    expect(root.querySelector('[data-testid="paused-keys-chip"]')).toBeNull()
  })

  it('渠道级冷却期间可调度数为 0', async () => {
    const { root } = render({ metrics: { ...metrics, keyStates: [], cooldownUntil: resetAt } })
    expect(badge(root).textContent?.trim()).toContain('0/4 keys')
    await hover(badge(root).parentElement!)
    expect(tooltip(root).textContent).toContain('orchestration.keyStatus.issue.channelCooldown')
  })

  it('无运行态数据时与旧显示一致', () => {
    const plain = render({
      channel: { ...channel, apiKeyConfigs: undefined, disabledApiKeys: undefined },
      metrics: undefined
    })
    expect(plain.root.querySelectorAll('button')).toHaveLength(1)
    expect(badge(plain.root).textContent?.trim()).toBe('3 keys')
    expect(badge(plain.root).className).toContain('bg-secondary/50')
  })

  it('点击徽标触发编辑，不冒泡到卡片', () => {
    const { root, onEdit } = render()
    const onBubble = vi.fn()
    root.addEventListener('click', onBubble)
    badge(root).dispatchEvent(new MouseEvent('click', { bubbles: true }))
    expect(onEdit).toHaveBeenCalledTimes(1)
    expect(onBubble).not.toHaveBeenCalled()
  })
})
