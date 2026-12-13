import { ref } from 'vue'
import { AdminApiError, useAdminApi } from '@/composables/useAdminApi'
import type { SiteAccount, SiteReconcileAction } from '../../../../frontend/src/services/api-types'

const accountsPath = '/api/siteaccess/accounts'

export interface SiteAccountSyncResult {
  actions: SiteReconcileAction[]
  error?: string
}

export function siteAccountLabel(account: SiteAccount, t: (key: string, params?: Record<string, string>) => string) {
  return account.userId
    ? t('siteOnboarding.accountUser', { id: account.userId })
    : account.maskedAccessToken || account.uid
}

export function useSiteAccounts() {
  const api = useAdminApi()
  const accounts = ref<SiteAccount[]>([])
  const loadingAccounts = ref(false)
  const accountsError = ref('')
  const syncingAccount = ref('')
  const syncResults = ref<Record<string, SiteAccountSyncResult>>({})
  let latestLoad = 0

  async function refreshAccounts() {
    const load = ++latestLoad
    loadingAccounts.value = true
    accountsError.value = ''
    try {
      const response = await api.get<{ accounts: SiteAccount[] }>(accountsPath)
      if (load === latestLoad) accounts.value = response.accounts
    } catch (error) {
      if (load === latestLoad) accountsError.value = error instanceof Error ? error.message : String(error)
    } finally {
      if (load === latestLoad) loadingAccounts.value = false
    }
  }

  async function syncAccount(uid: string) {
    if (syncingAccount.value) return
    syncingAccount.value = uid
    delete syncResults.value[uid]
    try {
      const { actions } = await api.post<{ actions: SiteReconcileAction[] }>(
        `${accountsPath}/${encodeURIComponent(uid)}/reconcile`
      )
      syncResults.value[uid] = { actions }
    } catch (error) {
      // 部分失败仍可能已更新渠道；保留服务端返回的动作，并读回已持久化状态。
      const body = error instanceof AdminApiError ? (error.body as Partial<SiteAccountSyncResult> | null) : null
      syncResults.value[uid] = {
        actions: body?.actions ?? [],
        error: error instanceof Error ? error.message : String(error)
      }
    } finally {
      await refreshAccounts()
      syncingAccount.value = ''
    }
  }

  return { accounts, accountsError, loadingAccounts, refreshAccounts, syncingAccount, syncResults, syncAccount }
}
