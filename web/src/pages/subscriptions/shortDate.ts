/** 与参考日同年时省略年份；完整日期由调用方放进 title 与 dateTime。 */
export function shortDate(value: string | null | undefined, referenceNow: number): string {
  if (!value) return '—'
  return value.startsWith(`${new Date(referenceNow).getUTCFullYear()}-`) ? value.slice(5) : value
}
