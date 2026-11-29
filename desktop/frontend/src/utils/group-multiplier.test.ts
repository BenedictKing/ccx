import { describe, expect, it } from 'vitest'
import { formatGroupMultiplier } from './group-multiplier'

describe('formatGroupMultiplier', () => {
  it.each([
    [undefined, null],
    [null, null],
    [Number.NaN, null],
    [0, '0x'],
    [0.00001, '0.00001x'],
    [Number.MIN_VALUE, '5e-324x'],
    [1, '1x'],
    [0.04, '0.04x'],
    [0.5, '0.5x'],
    [1.25, '1.25x'],
    [0.123456, '0.1235x'],
  ])('%s -> %s', (value, expected) => {
    expect(formatGroupMultiplier(value as number | null | undefined)).toBe(expected)
  })
})
