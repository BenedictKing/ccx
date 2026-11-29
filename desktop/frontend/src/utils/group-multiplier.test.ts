import { describe, expect, it } from 'vitest'
import { formatGroupMultiplier } from './group-multiplier'

describe('formatGroupMultiplier', () => {
  it.each([
    [undefined, null],
    [null, null],
    [Number.NaN, null],
    [0, '×0'],
    [1, '×1'],
    [0.5, '×0.5'],
    [1.25, '×1.25'],
    [0.123456, '×0.1235'],
  ])('%s -> %s', (value, expected) => {
    expect(formatGroupMultiplier(value as number | null | undefined)).toBe(expected)
  })
})
