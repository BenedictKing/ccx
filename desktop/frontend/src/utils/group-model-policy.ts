import type { APIKeyConfig, DisabledGroupModelInfo } from '@/services/admin-api'

export function groupModelPolicyKey(record: Pick<DisabledGroupModelInfo, 'quotaGroup' | 'key' | 'model'>): string {
  const group = record.quotaGroup?.trim() || ''
  return JSON.stringify([
    group ? 'group' : 'key',
    group || record.key?.trim() || '',
    record.model.trim().toLowerCase(),
  ])
}

export interface GroupModelTarget {
  key: string
  quotaGroup: string
  keyCount: number
}

/** 分组模型限制的作用对象：每个额度组列一次（以首个 Key 代表）；未分组 Key 不提供单 Key 限制。 */
export function groupModelTargets(apiKeys: string[], configs?: Pick<APIKeyConfig, 'key' | 'quotaGroup'>[] | null): GroupModelTarget[] {
  const targets: GroupModelTarget[] = []
  const byGroup = new Map<string, GroupModelTarget>()
  for (const key of apiKeys) {
    const quotaGroup = configs?.find(config => config.key === key)?.quotaGroup?.trim() || ''
    if (!quotaGroup) continue
    const existing = byGroup.get(quotaGroup)
    if (existing) {
      existing.keyCount++
      continue
    }
    const target = { key, quotaGroup, keyCount: 1 }
    byGroup.set(quotaGroup, target)
    targets.push(target)
  }
  return targets
}
