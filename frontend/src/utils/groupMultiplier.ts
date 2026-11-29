/**
 * 渠道分组倍率标签：未设置返回 null（按 1 计费，不额外展示），已设置（含 0）显示为 ×N。
 */
export function formatGroupMultiplier(value?: number | null): string | null {
  if (value == null || !Number.isFinite(value)) return null
  return `×${Number(value.toFixed(4))}`
}
