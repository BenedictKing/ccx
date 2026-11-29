import { describe, expect, it } from 'vitest'
import type { Channel } from '@/services/admin-api'
import { applyPingResult } from '../../../../shared/channel-ping'
import {
  LATENCY_VALID_DURATION,
  freezeImmutableFields,
  mergeChannelsWithLocalData,
} from '../../../../shared/channel-merge'

function makeChannel(overrides: Partial<Channel> = {}): Channel {
  return {
    name: 'test',
    serviceType: 'openai',
    baseUrl: 'https://example.com',
    apiKeys: ['key1'],
    index: 0,
    ...overrides,
  }
}

describe('freezeImmutableFields', () => {
  it('冻结不可变字段', () => {
    const channel = makeChannel({
      apiKeys: ['k1'],
      apiKeyConfigs: [{ key: 'k1' }],
      disabledApiKeys: [{ key: 'k2', reason: 'expired', message: 'expired', disabledAt: '2026-01-01T00:00:00Z' }],
      modelMapping: { source: 'target' },
    })

    freezeImmutableFields(channel)

    expect(Object.isFrozen(channel.apiKeys)).toBe(true)
    expect(Object.isFrozen(channel.apiKeyConfigs)).toBe(true)
    expect(Object.isFrozen(channel.disabledApiKeys)).toBe(true)
    expect(Object.isFrozen(channel.modelMapping)).toBe(true)
  })
})

describe('mergeChannelsWithLocalData', () => {
  const NOW = 1_700_000_000_000

  it('同一 UID 改名并移动后仍可复用延迟，不同 UID 即使配置相同也不能复用', () => {
    const original = { ...makeChannel(), channelUid: 'a' }
    const cached = { ...original }
    applyPingResult(cached, { channelUid: 'a', latency: 0, status: 'healthy' }, NOW - LATENCY_VALID_DURATION + 1)
    const fresh = [{ ...original, channelUid: 'b' }, { ...original, index: 1, name: '改名' }]
    const result = mergeChannelsWithLocalData(fresh, [cached], NOW)

    expect(result[0]).toBe(fresh[0])
    expect(result[1]).toEqual({ ...cached, ...fresh[1] })
  })

  it('旧渠道按名称、服务类型和测速地址匹配，兼容单地址的两种表示', () => {
    const original = makeChannel()
    const cached = { ...original, latency: 42, latencyTestTime: NOW - 1 }
    const fresh = [
      { ...original, index: 1, baseUrls: [original.baseUrl, 'https://backup.example'] },
      makeChannel({ index: 2, serviceType: 'claude' }),
      makeChannel({ index: 0, baseUrls: [original.baseUrl] }),
    ]
    expect(mergeChannelsWithLocalData(fresh, [cached], NOW).map(ch => ch.latency)).toEqual([undefined, undefined, 42])
  })

  it('旧数据的身份在任一快照中重复时不分配缓存', () => {
    const cached = makeChannel({ latency: 42, latencyTestTime: NOW - 1 })
    const first = makeChannel()
    const second = makeChannel({ index: 1 })
    expect(mergeChannelsWithLocalData([first, second], [cached], NOW)).toEqual([first, second])
    expect(mergeChannelsWithLocalData([first], [cached, second], NOW)[0]).toBe(first)
  })

  it('保留 5 分钟内的本地 latency', () => {
    const existing = [
      makeChannel({ index: 0, latency: 42, latencyTestTime: NOW - 60_000 }),
    ]
    const fresh = [makeChannel({ index: 0 })]

    const result = mergeChannelsWithLocalData(fresh, existing, NOW)

    expect(result[0].latency).toBe(42)
    expect(result[0].latencyTestTime).toBe(NOW - 60_000)
  })

  it('丢弃过期 latency', () => {
    const existing = [
      makeChannel({ index: 0, latency: 42, latencyTestTime: NOW - LATENCY_VALID_DURATION - 1 }),
    ]
    const fresh = [makeChannel({ index: 0 })]

    const result = mergeChannelsWithLocalData(fresh, existing, NOW)

    expect(result[0].latency).toBeUndefined()
  })

  it('过滤非法 index 和重复 index，避免列表 key 冲突', () => {
    const fresh = [
      makeChannel({ index: 0, name: 'first' }),
      makeChannel({ index: -1, name: 'invalid' }),
      makeChannel({ index: 0, name: 'duplicate' }),
      makeChannel({ index: 2, name: 'second' }),
    ]

    const result = mergeChannelsWithLocalData(fresh, undefined, NOW)

    expect(result.map(channel => channel.name)).toEqual(['first', 'second'])
  })
})
