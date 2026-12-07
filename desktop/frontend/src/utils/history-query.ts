/**
 * 趋势/历史类请求（全局统计趋势、渠道指标历史、Key 指标历史）共用的查询串构造。
 * 后端按 timezone（IANA 名）的日历日对 24 小时粒度分桶，缺省时用服务进程时区，
 * 因此统一带上浏览器时区，让“今天/按天”的边界与用户看到的本地时间一致。
 */

/** 浏览器所在时区的 IANA 名；运行环境给不出时区时回退 UTC。 */
export function browserTimeZone(): string {
  return Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
}

/** 构造 duration / interval / timezone 查询串（不含前导 ?）。 */
export function historyQuery(duration: string, interval?: string): string {
  const params = new URLSearchParams({ duration })
  if (interval) params.set('interval', interval)
  params.set('timezone', browserTimeZone())
  return params.toString()
}
