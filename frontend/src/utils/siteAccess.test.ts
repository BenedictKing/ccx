import { describe, expect, it } from 'vitest'
import type { SiteBalance, SiteUsageAuditReport } from '../services/api-types'
import {
  formatSiteBalance,
  usageAuditCategoryCounts,
  usageAuditDeviationPercent,
  usageAuditIssueTotal
} from './siteAccess'

const t = (key: string, params?: Record<string, string | number>) => `${key}:${JSON.stringify(params ?? {})}`

function report(overrides: Partial<SiteUsageAuditReport>): SiteUsageAuditReport {
  return {
    windowStart: '2026-12-14T08:00:00Z',
    windowEnd: '2026-12-15T08:00:00Z',
    generatedAt: '2026-12-15T08:00:00Z',
    complete: true,
    siteLogs: 0,
    matched: 0,
    beforeCapture: 0,
    ccxAttempts: 0,
    counts: {},
    siteCostUSD: 0,
    ccxCostUSD: 0,
    issues: [],
    ...overrides
  }
}

describe('formatSiteBalance', () => {
  it.each<[string, SiteBalance, string]>([
    ['按站点币种展示', { amount: 0.747422, currency: 'CNY', symbol: '¥', fetchedAt: '' }, '¥0.7474'],
    ['美元至少两位小数', { amount: 3, currency: 'USD', symbol: '$', fetchedAt: '' }, '$3.00'],
    ['原始额度标明口径', { amount: 373711, currency: 'quota', fetchedAt: '' }, 'siteOnboarding.balanceRawQuota'],
    ['按额度展示', { amount: 373711, currency: 'TOKENS', fetchedAt: '' }, 'siteOnboarding.balanceTokens']
  ])('%s', (_, balance, expected) => {
    expect(formatSiteBalance(balance, t)).toContain(expected)
  })
})

describe('用量校准汇总', () => {
  it('按固定顺序列出非零类别，差异总数不含仅提示类别', () => {
    const value = report({ counts: { unverified_billing: 3, token_mismatch: 2, site_only: 1, ccx_only: 0 } })
    expect(usageAuditCategoryCounts(value)).toEqual([
      { category: 'site_only', count: 1 },
      { category: 'token_mismatch', count: 2 },
      { category: 'unverified_billing', count: 3 }
    ])
    expect(usageAuditIssueTotal(value)).toBe(3)
  })

  it.each([
    [{ siteCostUSD: 2, ccxCostUSD: 1.5 }, -25],
    [{ siteCostUSD: 1, ccxCostUSD: 1.1 }, 10],
    [{ siteCostUSD: 0, ccxCostUSD: 1 }, null]
  ])('CCX 估算相对站点实扣的偏差 %o', (costs, expected) => {
    const deviation = usageAuditDeviationPercent(report(costs))
    if (expected === null) expect(deviation).toBeNull()
    else expect(deviation).toBeCloseTo(expected)
  })
})
