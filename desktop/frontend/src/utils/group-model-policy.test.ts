import { describe, expect, it } from 'vitest'
import { groupModelPolicyKey, groupModelTargets } from './group-model-policy'

describe('groupModelPolicyKey', () => {
  it('按分组或单 Key 生成稳定标识', () => {
    expect(groupModelPolicyKey({ quotaGroup: 'vip', model: 'Model-A' })).toBe('["group","vip","model-a"]')
    expect(groupModelPolicyKey({ key: 'sk-a', model: 'Model-A' })).toBe('["key","sk-a","model-a"]')
  })
})

describe('groupModelTargets', () => {
  it('每个额度组只列一次并计数，未分组 Key 不作为限制对象', () => {
    const configs = [
      { key: 'sk-a', quotaGroup: ' acct/vip ' },
      { key: 'sk-c', quotaGroup: 'acct/vip' },
      { key: 'sk-d', quotaGroup: '' },
      { key: 'sk-e', quotaGroup: 'acct/default' },
    ]
    expect(groupModelTargets(['sk-a', 'sk-b', 'sk-c', 'sk-d', 'sk-e'], configs)).toEqual([
      { key: 'sk-a', quotaGroup: 'acct/vip', keyCount: 2 },
      { key: 'sk-e', quotaGroup: 'acct/default', keyCount: 1 },
    ])
    expect(groupModelTargets(['sk-b', 'sk-d'], configs)).toEqual([])
    expect(groupModelTargets([], configs)).toEqual([])
  })
})
