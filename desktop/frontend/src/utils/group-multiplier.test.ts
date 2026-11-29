import { describe, expect, it } from 'vitest'
import { formatGroupMultiplier, formatSiteGroupLabel } from './group-multiplier'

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
    [0.1, '0.1x'],
    [0.5, '0.5x'],
    [1.25, '1.25x'],
    [0.123456, '0.1235x'],
  ])('%s -> %s', (value, expected) => {
    expect(formatGroupMultiplier(value as number | null | undefined)).toBe(expected)
  })
})

describe('formatSiteGroupLabel', () => {
  it.each([
    ['default', 0.1, 'default · 0.1x'],
    ['vip', 0, 'vip · 0x'],
    ['imported', null, 'imported'],
    ['unknown', Number.NaN, 'unknown'],
  ])('%s %s -> %s', (name, ratio, expected) => {
    expect(formatSiteGroupLabel(name, ratio as number | null)).toBe(expected)
  })
})
