import { createApp, h, nextTick, ref } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import i18n from '@/i18n/vue-i18n'
import { AdminApiError } from '@/composables/useAdminApi'
import type {
  SiteAccount,
  SiteAccountInspection,
  SiteProvisionPreview
} from '../../../../../frontend/src/services/api-types'
import SiteOnboardingPanel from './SiteOnboardingPanel.vue'

const { get, post } = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn() }))
vi.mock('@/composables/useAdminApi', async importOriginal => ({
  ...(await importOriginal<typeof import('@/composables/useAdminApi')>()),
  useAdminApi: () => ({ get, post })
}))
vi.mock('@/composables/useStatus', () => ({ useStatus: () => ({ status: ref({ url: 'http://localhost:3910' }) }) }))
vi.mock('@bindings/github.com/BenedictKing/ccx/desktop/desktopservice', () => ({}))

const accountsPath = '/api/siteaccess/accounts'
const account: SiteAccount = {
  uid: 'account-a',
  baseUrl: 'https://relay.invalid',
  siteType: 'newapi',
  userId: '33',
  credentialMode: 'management',
  createdAt: '2026-12-01T00:00:00Z',
  updatedAt: '2026-12-01T00:00:00Z',
  syncIntervalSeconds: 3600,
  linkedChannels: [
    {
      uid: 'channel-a',
      name: 'Relay A',
      protocol: 'responses',
      group: 'vip',
      primary: true,
      multiplierManaged: true,
      groupMultiplier: 1,
      keys: [{ maskedKey: 'sk-123***789', name: 'Managed key', group: 'vip', remoteTokenId: 7 }]
    }
  ]
}
const inspected: SiteAccountInspection = {
  account,
  verified: false,
  error: 'Information endpoint not supported',
  groups: [{ name: 'vip', ratio: 0, models: ['model-a', 'model-b'] }],
  keys: []
}
const preview: SiteProvisionPreview = {
  protocol: 'responses',
  groups: [
    { group: 'vip', keyName: 'remote-key-vip', channelName: 'Relay A', keyAction: 'reuse', channelAction: 'update' }
  ],
  routing: {
    agent: 'codex',
    protocol: 'responses',
    before: [{ requestModel: 'sol', protocol: 'responses', models: ['old-model'], maxAttempts: 1, maxWaitSeconds: 10 }],
    after: [
      {
        agent: 'codex',
        requestModel: 'sol',
        protocol: 'responses',
        models: ['model-a', 'model-b'],
        maxAttempts: 6,
        maxWaitSeconds: 90
      }
    ]
  }
}
let cleanup: (() => void) | undefined

beforeEach(() => {
  i18n.global.locale.value = 'en'
  get.mockReset().mockResolvedValue({ accounts: [] })
  post.mockReset().mockImplementation((path: string) => {
    if (path === `${accountsPath}/inspect`) return Promise.resolve(inspected)
    if (path === `${accountsPath}/provision-preview`) return Promise.resolve(preview)
    if (path === accountsPath) return Promise.resolve({ account })
    if (path === `${accountsPath}/account-a/provision`) {
      return Promise.resolve({
        accountUID: account.uid,
        protocol: 'responses',
        groups: [
          {
            group: 'vip',
            keyName: 'remote-key-vip',
            channelName: 'Relay A',
            skipped: '',
            reused: true
          }
        ]
      })
    }
    throw new Error(`Unexpected POST ${path}`)
  })
})
afterEach(() => cleanup?.())

function mount() {
  const root = document.createElement('div')
  document.body.append(root)
  const configureAgent = vi.fn()
  const app = createApp(() => h(SiteOnboardingPanel, { onConfigureAgent: configureAgent }))
  app.use(i18n).mount(root)
  cleanup = () => {
    app.unmount()
    root.remove()
  }
  return { root, configureAgent }
}

function fill(input: HTMLInputElement, value: string) {
  input.value = value
  input.dispatchEvent(new Event('input', { bubbles: true }))
}

async function button(root: HTMLElement, text: string) {
  return await vi.waitFor(() => {
    const target = [...root.querySelectorAll('button')].find(item => item.textContent?.trim() === text)
    expect(target, `button not found: ${text}`).toBeDefined()
    return target!
  })
}

async function goToPreview(root: HTMLElement) {
  fill(root.querySelector('input[placeholder="https://relay.example.com"]')!, 'https://relay.invalid')
  fill(root.querySelector('input[type="password"]')!, 'fixture-token')
  ;(await button(root, 'Verify & Continue')).click()
  await vi.waitFor(() => expect(root.textContent).toContain('Information endpoint not supported'))
  fill(root.querySelector('input[list="site-models"]')!, 'model-a, model-b')
  await nextTick()
  expect(root.querySelector<HTMLInputElement>('input[type="checkbox"]')?.checked).toBe(true)
  ;(await button(root, 'Next')).click()
  ;(await button(root, 'Preview setup changes')).click()
  await button(root, 'Confirm setup')
}

describe('Desktop 站点接入', () => {
  it('临时验证和预览不保存，取消会清除凭据与草稿', async () => {
    const { root } = mount()
    await goToPreview(root)
    expect(root.textContent).toContain('remote-key-vip')
    expect(root.textContent).toContain('Update channel')
    expect(root.textContent).toContain('old-model')
    expect(root.textContent).toContain('model-a → model-b')
    expect(root.textContent).toContain('Up to 6 attempts within 90 s')
    expect(post.mock.calls.map(([path]) => path)).toEqual([
      `${accountsPath}/inspect`,
      `${accountsPath}/provision-preview`
    ])
    ;(await button(root, 'Cancel setup')).click()
    await nextTick()
    expect(root.querySelector<HTMLInputElement>('input[type="password"]')?.value).toBe('')
    expect(post).toHaveBeenCalledTimes(2)
  })

  it('确认时才保存账号，并将原预览提交给接入接口，保留 Agent 配置入口', async () => {
    const { root, configureAgent } = mount()
    await goToPreview(root)
    ;(await button(root, 'Confirm setup')).click()
    expect(post.mock.calls.map(([path]) => path)).toEqual([
      `${accountsPath}/inspect`,
      `${accountsPath}/provision-preview`,
      accountsPath
    ])
    const configure = await button(root, 'Preview and configure agent')
    expect(post).toHaveBeenLastCalledWith(
      `${accountsPath}/account-a/provision`,
      expect.objectContaining({ expectedPreview: preview, groups: ['vip'] })
    )
    expect(root.textContent).toContain('Account User ID: 33 is saved.')
    configure.click()
    expect(configureAgent).toHaveBeenCalledWith('codex')
  })

  it('已保存账号后发现计划冲突，展示部分成功且要求重新预览', async () => {
    const postRequest = post.getMockImplementation()!
    post.mockImplementation((path: string, data: unknown) =>
      path.endsWith('/provision')
        ? Promise.reject(new AdminApiError('Remote group changed', 409, { code: 'SITE_PROVISION_PREVIEW_CHANGED' }))
        : postRequest(path, data)
    )
    const { root } = mount()
    await goToPreview(root)
    ;(await button(root, 'Confirm setup')).click()
    await button(root, 'Preview setup changes')
    expect(root.textContent).toContain('Account User ID: 33 is saved. Generate a new preview')
    expect(root.textContent).toContain('Remote group changed')
    expect(root.textContent).not.toContain('Confirm setup')
    ;(await button(root, 'Preview setup changes')).click()
    await button(root, 'Confirm setup')
    expect(post).toHaveBeenLastCalledWith(
      `${accountsPath}/provision-preview`,
      expect.objectContaining({ account: expect.objectContaining({ uid: account.uid, accessToken: '' }) })
    )
  })

  it('按站点归集多个账号，并展示关联渠道、Key 与实际同步变化与部分失败', async () => {
    const second: SiteAccount = {
      ...account,
      uid: 'account-b',
      userId: undefined,
      maskedAccessToken: '***9912',
      credentialMode: 'key',
      linkedChannels: []
    }
    get.mockResolvedValue({ accounts: [account, second] })
    const changes = [
      {
        action: 'multiplier_updated',
        protocol: 'responses',
        channelUid: 'channel-a',
        channelName: 'Relay A',
        detail: '',
        group: 'vip',
        keyName: 'Managed key',
        previousMultiplier: null,
        groupMultiplier: 0,
        changedAt: '2026-12-13T08:00:00Z'
      }
    ]
    post.mockRejectedValue(new AdminApiError('Account sync state could not be saved', 400, { actions: changes }))
    const { root } = mount()
    await vi.waitFor(() => expect(root.querySelectorAll('h4')).toHaveLength(1))
    const accountRows = root.querySelectorAll<HTMLButtonElement>('button[aria-expanded]')
    expect(accountRows).toHaveLength(2)
    expect(accountRows[1].textContent).toContain('***9912')
    accountRows[0].click()
    await nextTick()
    expect(root.textContent).toContain('Managed key')
    expect(root.textContent).toContain('sk-123***789')
    expect(root.textContent).toContain('Syncs every 1 h')
    ;(await button(root, 'Sync now')).click()
    await vi.waitFor(() => expect(root.textContent).toContain('Relay A: Not set → 0×'))
    expect(root.textContent).toContain('Account sync state could not be saved')
    expect(get).toHaveBeenCalledTimes(2)
    expect(post).toHaveBeenCalledWith(`${accountsPath}/account-a/reconcile`)
  })
})
