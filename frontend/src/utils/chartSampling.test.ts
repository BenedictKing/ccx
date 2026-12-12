import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  effectiveChartIntervalMs,
  isLongChartDuration,
  selectDenseSamplingInterval
} from '../../../shared/chart-sampling'

describe('共享图表采样', () => {
  afterEach(() => vi.useRealTimers())

  it.each([
    [3 * 60 * 60 * 1000, undefined, '1m'],
    [10 * 60 * 60 * 1000, undefined, '5m'],
    [10 * 60 * 60 * 1000, 60, undefined],
    [91 * 24 * 60 * 60 * 1000, undefined, undefined]
  ])('只在区间能提高精度时选择密集采样', (span, current, expected) => {
    const now = Date.parse('2026-11-28T00:00:00Z')
    vi.useFakeTimers()
    vi.setSystemTime(now)
    const result = selectDenseSamplingInterval(
      '7d',
      [{ timestamp: new Date(now - span).toISOString() }],
      () => true,
      current
    )
    expect(result).toBe(expected)
  })

  it('忽略短周期、隐藏数据和非法时间戳', () => {
    expect(selectDenseSamplingInterval('24h', [{ timestamp: '2026-11-27T00:00:00Z' }], () => true)).toBeUndefined()
    expect(selectDenseSamplingInterval('7d', [{ timestamp: 'invalid' }], () => true)).toBeUndefined()
    expect(selectDenseSamplingInterval('7d', [{ timestamp: '2026-11-27T00:00:00Z' }], () => false)).toBeUndefined()
  })

  it('解析自适应区间并保持长周期范围', () => {
    expect(effectiveChartIntervalMs(60, '2h')).toBe(7_200_000)
    expect(effectiveChartIntervalMs(60, 'invalid')).toBe(60_000)
    expect(isLongChartDuration('365d')).toBe(true)
    expect(isLongChartDuration('24h')).toBe(false)
  })
})
