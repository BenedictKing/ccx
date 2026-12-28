import { createApp, defineComponent, h, nextTick } from 'vue'
import { afterEach, describe, expect, it, vi } from 'vitest'
import ChannelCard from './ChannelCard.vue'
import { TooltipProvider } from '@/components/ui/tooltip'
import type { Channel, ChannelMetrics } from '@/services/admin-api'

vi.mock('@/composables/useLanguage', () => ({
  useLanguage: () => ({ t: (key: string) => key })
}))
vi.mock('@/lib/external-link', () => ({ openExternalLink: vi.fn() }))
vi.mock('./ActivityChart.vue', () => ({
  default: defineComponent({ setup: () => () => h('div') })
}))
// 下拉菜单依赖 reka-ui 弹层，这里展开为普通容器，便于断言菜单项是否渲染。
vi.mock('@/components/ui/dropdown-menu', () => {
  const passthrough = defineComponent({
    setup:
      (_props, { slots }) =>
      () =>
        h('div', slots.default?.())
  })
  return {
    DropdownMenu: passthrough,
    DropdownMenuContent: passthrough,
    DropdownMenuGroup: passthrough,
    DropdownMenuItem: passthrough,
    DropdownMenuLabel: passthrough,
    DropdownMenuSeparator: passthrough,
    DropdownMenuTrigger: passthrough
  }
})

const channel = {
  index: 0,
  channelUid: 'uid-0',
  name: 'probe-channel',
  serviceType: 'openai',
  baseUrl: 'https://example.test',
  apiKeys: ['sk-a'],
  status: 'active'
} as Channel

let cleanup: (() => void) | undefined
afterEach(() => {
  cleanup?.()
  cleanup = undefined
})

async function render(metrics?: Partial<ChannelMetrics>, status: Channel['status'] = 'active') {
  const root = document.createElement('div')
  document.body.append(root)
  const app = createApp(() =>
    h(TooltipProvider, null, {
      default: () => h(ChannelCard, { channel: { ...channel, status }, metrics: metrics as ChannelMetrics | undefined })
    })
  )
  app.mount(root)
  cleanup = () => {
    app.unmount()
    root.remove()
  }
  await nextTick()
  return root
}

const badge = (root: HTMLElement) => root.querySelector('[data-testid="circuit-badge"]')
const statusDotTitle = (root: HTMLElement) => root.querySelector('span[title^="status."]')?.getAttribute('title')

describe('ChannelCard 缓存写入偏高提醒', () => {
  const windowStats = (cacheCreationTokens: number, requestCount = 5) => ({
    timeWindows: {
      '15m': {
        requestCount,
        successCount: requestCount,
        failureCount: 0,
        successRate: 100,
        inputTokens: 0,
        cacheReadTokens: 500_000,
        cacheCreationTokens,
        cacheHitRate: 100
      }
    }
  })
  const cacheBadge = (root: HTMLElement) => root.querySelector('[data-testid="cache-hit-badge"]')

  it('达到阈值时在缓存率标签内显示橙色感叹号，说明并入标签提示', async () => {
    const root = await render(windowStats(100_000) as Partial<ChannelMetrics>)
    const icon = cacheBadge(root)?.querySelector('[data-testid="cache-write-warning"]')
    expect(icon?.getAttribute('aria-label')).toBe('orchestration.cacheWriteHigh')
    expect(icon?.getAttribute('class')).toContain('text-orange-500')
    expect(cacheBadge(root)?.className).toContain('emerald')
    expect(cacheBadge(root)?.getAttribute('title')).toContain('orchestration.cacheWriteHighHint')
    expect(root.textContent).not.toContain('orchestration.cacheWriteHigh')
  })

  it.each([
    ['写入量不足', windowStats(99_999)],
    ['请求数不足', windowStats(100_000, 4)]
  ])('%s时只显示缓存率', async (_name, metrics) => {
    const root = await render(metrics as Partial<ChannelMetrics>)
    expect(cacheBadge(root)?.textContent).toContain('100%')
    expect(root.querySelector('[data-testid="cache-write-warning"]')).toBeNull()
    expect(cacheBadge(root)?.getAttribute('title')).not.toContain('orchestration.cacheWriteHighHint')
  })
})

describe('ChannelCard 熔断状态', () => {
  it('half_open 渲染“探测中”，颜色区别于熔断与正常，不提供熔断恢复入口', async () => {
    const root = await render({ circuitState: 'half_open' })
    expect(badge(root)?.textContent?.trim()).toBe('status.probing')
    expect(badge(root)?.className).toContain('sky')
    expect(badge(root)?.className).not.toContain('rose')
    expect(statusDotTitle(root)).toBe('status.probing')
    expect(root.querySelector('[data-testid="main-keys-badge"]')?.textContent?.trim()).toBe('1 keys')
    expect(root.textContent).not.toContain('orchestration.resumeReset')
  })

  it('open 渲染“熔断”并提供恢复入口', async () => {
    const root = await render({ circuitState: 'open' })
    expect(badge(root)?.textContent?.trim()).toBe('status.tripped')
    expect(badge(root)?.className).toContain('rose')
    expect(statusDotTitle(root)).toBe('status.tripped')
    expect(root.textContent).toContain('orchestration.resumeReset')
  })

  it.each([
    ['closed', { circuitState: 'closed' as const }],
    ['无指标', undefined]
  ])('%s 时不显示熔断徽标，按渠道人工状态显示', async (_name, metrics) => {
    const normal = await render(metrics)
    expect(badge(normal)).toBeNull()
    expect(statusDotTitle(normal)).toBe('status.normal')
    cleanup?.()

    const paused = await render(metrics, 'suspended')
    expect(statusDotTitle(paused)).toBe('status.paused')
  })
})
