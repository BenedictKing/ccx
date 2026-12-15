import { ApiError } from '../services/api-helpers'
import type { APIKeyConfig, SiteAccount, SiteBalance, SiteGroupPreview, SiteReconcileAction } from '../services/api-types'
import { formatGroupMultiplier } from './groupMultiplier'

type Translate = (_key: string, _params?: Record<string, string | number>) => string

export function formatSiteAccountIdentity(account: SiteAccount, t: Translate): string {
  return account.userId
    ? t('siteOnboarding.accountIdentity', { id: account.userId })
    : account.maskedAccessToken || account.uid
}

export function sourceAccountUid(config?: APIKeyConfig, primaryAccountUid?: string): string | undefined {
  if (config?.siteDetached) return undefined
  return config?.sourceAccountUid || (config?.sourceRemoteTokenId ? primaryAccountUid : undefined)
}

export function sortSiteGroups(groups: SiteGroupPreview[]): SiteGroupPreview[] {
  return [...groups].sort((a, b) => (a.ratio ?? Infinity) - (b.ratio ?? Infinity) || a.name.localeCompare(b.name))
}

export function siteErrorMessage(error: unknown): string {
  return error instanceof Error ? error.message : String(error)
}

export function formatSiteSyncAction(action: SiteReconcileAction, t: Translate): string {
  if (action.action === 'multiplier_updated') {
    return t('siteOnboarding.multiplierChanged', {
      channel: action.channelName,
      before: formatGroupMultiplier(action.previousMultiplier) ?? t('siteOnboarding.multiplierUnset'),
      after: formatGroupMultiplier(action.groupMultiplier) ?? t('siteOnboarding.multiplierUnset')
    })
  }
  return [action.channelName || [action.protocol, action.group].filter(Boolean).join('/'), action.detail]
    .filter(Boolean)
    .join(': ')
}

export function formatSiteSyncResult(actions: SiteReconcileAction[], t: Translate): string {
  return actions.length
    ? actions.map(action => formatSiteSyncAction(action, t)).join('\n')
    : t('siteOnboarding.reconcileClean')
}

export function siteSyncError(error: unknown, t: Translate): string {
  const body = error instanceof ApiError ? (error.details as { actions?: SiteReconcileAction[] } | null) : null
  const lines = body?.actions?.map(action => formatSiteSyncAction(action, t)) ?? []
  return [siteErrorMessage(error), ...lines].filter(Boolean).join('\n')
}

export function siteSyncCadence(account: SiteAccount, t: Translate): string {
  return account.syncIntervalSeconds
    ? t('siteOnboarding.syncCadence', { minutes: account.syncIntervalSeconds / 60 })
    : t('siteOnboarding.syncUnavailable')
}

export function siteLastSync(account: SiteAccount, t: Translate): string {
  return account.lastSyncAt
    ? t('siteOnboarding.lastSync', { time: new Date(account.lastSyncAt).toLocaleString() })
    : t('siteOnboarding.notSynced')
}

/** 按站点自身的展示口径格式化余额，与用户在站点上看到的数值一致。 */
export function formatSiteBalance(balance: SiteBalance, t: Translate): string {
  if (balance.currency === 'TOKENS' || balance.currency === 'quota') {
    const amount = balance.amount.toLocaleString(undefined, { maximumFractionDigits: 0 })
    return t(balance.currency === 'TOKENS' ? 'siteOnboarding.balanceTokens' : 'siteOnboarding.balanceRawQuota', { amount })
  }
  const amount = balance.amount.toLocaleString(undefined, { minimumFractionDigits: 2, maximumFractionDigits: 4 })
  return `${balance.symbol ?? ''}${amount}`
}

export function siteBalanceSummary(balance: SiteBalance, t: Translate): string {
  return t('siteOnboarding.balanceSnapshot', {
    amount: formatSiteBalance(balance, t),
    time: new Date(balance.fetchedAt).toLocaleString()
  })
}
