import { createApp, defineComponent, h, nextTick } from 'vue'
import { afterEach, describe, expect, it, vi } from 'vitest'
import AgentCard from './AgentCard.vue'
import type { AgentConfigStatus } from '@/types'

vi.mock('@/composables/useLanguage', () => ({
  useLanguage: () => ({ t: (key: string) => key })
}))
vi.mock('@/lib/external-link', () => ({
  openProviderConsole: vi.fn(),
  providerConsoleLinks: {}
}))
vi.mock('@bindings/github.com/BenedictKing/ccx/desktop/desktopservice', () => ({
  DetectEditors: vi.fn().mockResolvedValue([]),
  OpenFileInEditor: vi.fn()
}))
vi.mock('@/components/agent/ProviderForm.vue', () => ({
  default: defineComponent({ setup: () => () => h('div') })
}))

const baseStatus: AgentConfigStatus = {
  platform: 'claude',
  configured: true,
  matchesCurrentPort: true,
  needsUpdate: false,
  currentBaseUrl: 'http://127.0.0.1:3000',
  targetBaseUrl: 'http://127.0.0.1:3000',
  configPath: '/tmp/settings.json',
  hasState: false
}

let cleanup: (() => void) | undefined
afterEach(() => {
  cleanup?.()
  cleanup = undefined
})

async function render(agentStatus: AgentConfigStatus, configLoading = false) {
  const root = document.createElement('div')
  document.body.append(root)
  const onRestore = vi.fn()
  const app = createApp(() =>
    h(AgentCard, {
      platform: 'claude',
      agentStatus,
      configLoading,
      agentLabel: 'Claude Code',
      agentStatusText: 'agent.statusConfigured',
      agentStatusClass: 'running',
      canApply: true,
      claudeProviderLabel: () => 'CCX',
      claudeTargetBaseUrl: () => 'http://127.0.0.1:3000',
      onRestore
    })
  )
  app.mount(root)
  cleanup = () => {
    app.unmount()
    root.remove()
  }
  await nextTick()
  return { root, onRestore }
}

const restoreButton = (root: HTMLElement) =>
  [...root.querySelectorAll('button')].find(button => button.textContent?.trim() === 'agent.restoreConfig')!
const backupText = (root: HTMLElement) => root.querySelector('[data-testid="agent-backup"]')?.textContent?.trim()

describe('AgentCard 备份状态', () => {
  it('有备份时显示备份时间且“还原”可用', async () => {
    const backupAt = '2026-12-07T09:30:00Z'
    const { root, onRestore } = await render({ ...baseStatus, hasState: true, backupAt })

    expect(backupText(root)).toBe(new Date(backupAt).toLocaleString())
    expect(restoreButton(root).disabled).toBe(false)
    restoreButton(root).click()
    expect(onRestore).toHaveBeenCalledTimes(1)
  })

  it('无备份时显示无备份且“还原”禁用', async () => {
    const { root } = await render({ ...baseStatus, hasState: false })

    expect(backupText(root)).toBe('agent.backupNone')
    expect(restoreButton(root).disabled).toBe(true)
  })

  it('有备份但仍在加载中时“还原”禁用', async () => {
    const { root } = await render({ ...baseStatus, hasState: true, backupAt: '2026-12-07T09:30:00Z' }, true)

    expect(restoreButton(root).disabled).toBe(true)
  })
})
