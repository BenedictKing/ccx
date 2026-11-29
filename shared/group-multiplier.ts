/** 未设置时不展示标签。常规倍率保留至多四位小数，极小倍率保留原值。 */
export function formatGroupMultiplier(value?: number | null): string | null {
  if (value == null || !Number.isFinite(value)) return null
  const rounded = Number(value.toFixed(4))
  return `${rounded === 0 ? value : rounded}x`
}

/** 站点分组选项标签，如 `default · 0.1x`；倍率未知（含 Key 模式返回的 null）时只显示分组名。 */
export function formatSiteGroupLabel(name: string, ratio?: number | null): string {
  const formatted = formatGroupMultiplier(ratio)
  return formatted ? `${name} · ${formatted}` : name
}
