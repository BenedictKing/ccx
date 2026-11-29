import { describe, expect, it } from 'vitest'
import { groupModelPolicyKey, groupModelTargets } from './group-model-policy'

describe('groupModelPolicyKey', () => {
  it('按分组或单 Key 生成稳定标识', () => {
    expect(groupModelPolicyKey({ quotaGroup: 'vip', model: 'Model-A' })).toBe('["group","vip","model-a"]')
    expect(groupModelPolicyKey({ key: 'sk-a', model: 'Model-A' })).toBe('["key","sk-a","model-a"]')
  })
})

describe('groupModelTargets', () => {
  it('同一额度组只列一次并计数，未分组 Key 各自独立', () => {
    const configs = [
      { key: 'sk-a', quotaGroup: ' acct/vip ' },
      { key: 'sk-c', quotaGroup: 'acct/vip' },
      { key: 'sk-d', quotaGroup: '' },
    ]
    expect(groupModelTargets(['sk-a', 'sk-b', 'sk-c', 'sk-d'], configs)).toEqual([
      { key: 'sk-a', quotaGroup: 'acct/vip', keyCount: 2 },
      { key: 'sk-b', quotaGroup: '', keyCount: 1 },
      { key: 'sk-d', quotaGroup: '', keyCount: 1 },
    ])
    expect(groupModelTargets([], configs)).toEqual([])
  })
})
