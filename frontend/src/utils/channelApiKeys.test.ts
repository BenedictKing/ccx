import { describe, expect, it } from 'vitest'
import {
  availableChannelApiKeyCount,
  channelKeySchedulability,
  disabledChannelApiKeyCount,
  disabledKeyReasonLabelKey,
  groupModelPolicyKey,
  isAutoRecoverableDisabledReason,
  pausedChannelApiKeyCount
} from './channelApiKeys'

describe('渠道 Key 状态计数', () => {
  it('分别统计可用、暂停和拉黑 Key，并处理重复及重叠记录', () => {
    const channel = {
      apiKeys: ['active', 'paused', 'blocked', 'active'],
      apiKeyConfigs: [{ key: 'paused', enabled: false }],
      disabledApiKeys: [
        { key: 'blocked', reason: 'invalid', message: '', disabledAt: '' },
        { key: 'historical', reason: 'invalid', message: '', disabledAt: '' }
      ]
    }

    expect(availableChannelApiKeyCount(channel)).toBe(1)
    expect(pausedChannelApiKeyCount(channel)).toBe(1)
    expect(disabledChannelApiKeyCount(channel)).toBe(2)
  })

  it('分组模型策略按组或单 Key 生成稳定标识', () => {
    expect(groupModelPolicyKey({ quotaGroup: 'vip', model: 'Model-A' })).toBe('["group","vip","model-a"]')
    expect(groupModelPolicyKey({ key: 'sk-a', model: 'Model-A' })).toBe('["key","sk-a","model-a"]')
  })
})

describe('渠道 Key 可调度状态', () => {
  const now = Date.parse('2026-12-07T03:00:00Z')
  const later = '2026-12-07T05:49:29Z'
  const earlier = '2026-12-07T02:00:00Z'

  it('冷却、熔断 open 与远端状态不可调度，keyStates 按 apiKeys 下标对齐', () => {
    const summary = channelKeySchedulability(
      {
        apiKeys: ['cool', 'open', 'remote', 'paused', 'ok', 'expired'],
        apiKeyConfigs: [
          { key: 'remote', remoteStatus: 'quota_exhausted' },
          { key: 'paused', enabled: false }
        ],
        keyStates: [
          { cooldownUntil: later },
          { circuitState: 'open', nextRetryAt: later },
          {},
          { cooldownUntil: later },
          {},
          { cooldownUntil: earlier }
        ]
      },
      now
    )
    // 暂停 Key 计入总数但不可调度
    expect(summary.total).toBe(6)
    expect(summary.schedulable).toBe(2)
    expect(summary.blocked.map(item => [item.key, item.issues.map(issue => issue.kind)])).toEqual([
      ['cool', ['cooldown']],
      ['open', ['circuit-open']],
      ['remote', ['remote']]
    ])
  })

  it('拉黑 Key 计入主徽标总数但不计入可调度数，其余受限 Key 仍按比例显示', () => {
    const summary = channelKeySchedulability(
      {
        apiKeys: ['ok', 'cool', 'usage', 'auth', 'invalid'],
        disabledApiKeys: [
          { key: 'usage', reason: 'usage_limit' },
          { key: 'usage', reason: 'usage_limit' },
          { key: 'auth', reason: 'authentication_error' },
          { key: 'invalid', reason: 'invalid' },
          { key: 'historical', reason: 'invalid' }
        ],
        keyStates: [{}, { cooldownUntil: later }, {}, { circuitState: 'open' }, {}]
      },
      now
    )
    expect(summary).toMatchObject({ schedulable: 1, total: 6 })
    expect(summary.blocked.map(item => [item.key, item.issues.map(issue => issue.kind)])).toEqual([
      ['cool', ['cooldown']]
    ])
  })

  it('渠道冷却时全部不可调度；half-open 与模型限制仅作提示', () => {
    const channel = {
      apiKeys: ['a', 'b'],
      apiKeyConfigs: [{ key: 'b', quotaGroup: 'g' }],
      keyStates: [{ circuitState: 'half_open' as const }, {}],
      disabledKeyModels: [
        { key: 'a', model: 'glm-5', reason: 'model_not_found', message: '', disabledAt: earlier, recoverAt: later },
        { key: 'b', model: 'old', reason: 'model_not_found', message: '', disabledAt: earlier, recoverAt: earlier }
      ],
      disabledGroupModels: [{ quotaGroup: 'g', model: 'glm-4', disabledAt: earlier }]
    }
    const summary = channelKeySchedulability(channel, now)
    expect(summary.schedulable).toBe(2)
    expect(summary.notes).toEqual([
      { key: 'a', issues: [{ kind: 'half-open' }, { kind: 'model-restricted', detail: 'glm-5', until: later }] },
      { key: 'b', issues: [{ kind: 'model-restricted', detail: 'glm-4' }] }
    ])
    const cooling = channelKeySchedulability({ ...channel, channelCooldownUntil: later }, now)
    expect(cooling.schedulable).toBe(0)
    expect(cooling.blocked).toHaveLength(2)
  })

  it('没有运行态数据时与旧计数一致', () => {
    const summary = channelKeySchedulability({ apiKeys: ['a', 'b'] }, now)
    expect(summary).toMatchObject({ schedulable: 2, total: 2, blocked: [], notes: [] })
  })

  it('拉黑原因标签与自动恢复判定覆盖 usage_limit', () => {
    expect(disabledKeyReasonLabelKey('usage_limit')).toBe('channelCard.blacklistReason.usage_limit')
    expect(disabledKeyReasonLabelKey('remote_token_deleted')).toBe('channelCard.blacklistReason.remote_token_deleted')
    expect(disabledKeyReasonLabelKey('weird')).toBe('channelCard.blacklistReason.unknown')
    expect(isAutoRecoverableDisabledReason('usage_limit')).toBe(true)
    expect(isAutoRecoverableDisabledReason('authentication_error')).toBe(false)
  })
})
