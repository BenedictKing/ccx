/** 未设置时不展示标签。常规倍率保留至多四位小数，极小倍率保留原值。 */
export function formatGroupMultiplier(value?: number | null): string | null {
  if (value == null || !Number.isFinite(value)) return null
  const rounded = Number(value.toFixed(4))
  return `${rounded === 0 ? value : rounded}x`
}
