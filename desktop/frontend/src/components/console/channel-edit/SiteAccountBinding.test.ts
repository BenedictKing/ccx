import { createApp, h, nextTick } from 'vue'
import { afterEach, describe, expect, it, vi } from 'vitest'
import i18n from '@/i18n/vue-i18n'
import { TooltipProvider } from '@/components/ui/tooltip'
import type { SiteAccount, SiteReconcileAction } from '../../../../../../frontend/src/services/api-types'
import AuthPanel from './AuthPanel.vue'
import GroupMultiplierField from './GroupMultiplierField.vue'

vi.mock('@/composables/useAdminApi', () => ({ useAdminApi: () => ({}) }))
vi.mock('@bindings/github.com/BenedictKing/ccx/desktop/desktopservice', () => ({}))

const account: SiteAccount = {
  uid: 'a',
  siteType: 'newapi',
  baseUrl: 'https://relay.invalid',
  userId: '121',
  credentialMode: 'management',
  createdAt: '2026-12-01T00:00:00Z',
  updatedAt: '2026-12-01T00:00:00Z',
  syncIntervalSeconds: 3600
}
let cleanup: (() => void) | undefined

afterEach(() => cleanup?.())

function render(view: ReturnType<typeof h>) {
  i18n.global.locale.value = 'en'
  const root = document.createElement('div')
  document.body.append(root)
  const app = createApp(() => h(TooltipProvider, null, { default: () => view }))
  app.use(i18n).mount(root)
  cleanup = () => {
    app.unmount()
    root.remove()
  }
  return root
}

describe('Desktop 渠道的站点关联', () => {
  it('现用与禁用 Key 各自用自己的归属，区分未绑定、账号缺失和远端 ID 未知', async () => {
    const viewAccount = vi.fn()
    const root = render(
      h(AuthPanel, {
        apiKeyConfigs: [
          {
            key: 'sk-fixture-secondary-owner',
            sourceAccountUid: 'a',
            quotaGroup: 'a/key-group',
            remoteStatus: 'disabled'
          },
          { key: 'sk-fixture-deleted-account', sourceAccountUid: 'missing', sourceRemoteTokenId: 123 },
          { key: 'sk-fixture-detached', sourceAccountUid: 'primary', sourceRemoteTokenId: 99, siteDetached: true }
        ],
        siteAccounts: [account],
        siteAccountUid: 'primary',
        siteGroup: 'channel-group',
        existingApiKeys: ['sk-fixture-secondary-owner', 'sk-fixture-deleted-account', 'sk-fixture-detached'],
        newApiKeysText: '',
        copiedKeyIndex: null,
        duplicateKeyIndex: null,
        disabledApiKeys: [
          {
            key: 'sk-fixture-disabled',
            config: { key: 'sk-fixture-disabled', sourceAccountUid: 'a', sourceRemoteTokenId: 456 }
          }
        ],
        historicalApiKeys: [],
        restoringKey: '',
        removingKey: '',
        localRestoredKeys: new Set<string>(),
        keyModelsStatus: new Map(),
        serviceType: 'openai',
        channelKind: 'responses',
        errors: {},
        onViewSiteAccount: viewAccount
      })
    )
    await nextTick()
    expect(root.textContent).toContain('https://relay.invalid')
    expect(root.textContent).toContain('User ID: 121')
    expect(root.textContent).toContain('Group: key-group')
    expect(root.textContent).toContain('Remote key ID unknown')
    expect(root.textContent).toContain('Disabled upstream')
    expect(root.textContent).toContain('Linked account no longer exists')
    expect(root.textContent).toContain('No site account linked')
    expect(root.textContent).toContain('#456')
    expect(root.textContent).not.toContain('sk-fixture-secondary-owner')
    const views = [...root.querySelectorAll('button')].filter(button =>
      button.textContent?.includes('View account details')
    )
    expect(views).toHaveLength(2)
    views[0].click()
    expect(viewAccount).toHaveBeenCalledWith('a')
  })

  it('倍率区域从主账号展示同步状态与当前渠道的倍率变化，可直接同步', async () => {
    const onSync = vi.fn()
    const change: SiteReconcileAction = {
      action: 'multiplier_updated',
      protocol: 'responses',
      channelUid: 'channel-a',
      channelName: 'Current channel',
      detail: '',
      group: 'vip',
      keyName: 'remote-key',
      previousMultiplier: 1,
      groupMultiplier: 0,
      changedAt: '2026-12-13T08:01:00Z'
    }
    const root = render(
      h(GroupMultiplierField, {
        account: { ...account, lastSyncAt: change.changedAt },
        groupMultiplier: 0,
        managedMultiplier: true,
        siteGroup: 'vip',
        siteAccountUid: account.uid,
        channelUid: 'channel-a',
        onSync,
        syncResult: { actions: [change, { ...change, channelUid: 'channel-b', channelName: 'Other channel' }] }
      })
    )
    await nextTick()
    expect(root.querySelector<HTMLInputElement>('input[readonly]')?.value).toBe('0')
    expect(root.textContent).toContain('Sync source: https://relay.invalid · User ID: 121')
    expect(root.textContent).toContain('Last attempt:')
    expect(root.textContent).toContain('Current channel: 1× → 0×')
    expect(root.textContent).not.toContain('Other channel')
    const sync = [...root.querySelectorAll('button')].find(button => button.textContent?.trim() === 'Sync now')
    expect(sync).toBeDefined()
    sync?.click()
    expect(onSync).toHaveBeenCalledWith('a')
  })
})
