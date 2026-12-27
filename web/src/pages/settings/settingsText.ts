import type { ConfigSource } from '../../lib/types'

export function sourceLabel(source: ConfigSource): string {
  if (source === 'deployment') return '部署配置'
  if (source === 'database') return '页面设置'
  return '程序默认'
}

/** 60 → 1 分钟，90 → 1 分 30 秒，86400 → 1 天。 */
export function durationText(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds <= 0) return '—'
  const units: [number, string, string][] = [[86400, '天', '天'], [3600, '小时', '小时'], [60, '分钟', '分'], [1, '秒', '秒']]
  const at = units.findIndex(([size]) => seconds >= size)
  const [size, whole, short] = units[at] ?? units[3]!
  const rest = seconds % size
  const next = units[at + 1]
  if (rest === 0 || !next) return `${Math.floor(seconds / size)} ${whole}`
  const tail = Math.floor(rest / next[0])
  return tail === 0 ? `${Math.floor(seconds / size)} ${whole}` : `${Math.floor(seconds / size)} ${short} ${tail} ${next[2]}`
}

export function wholeNumber(text: string): number | null {
  return /^[1-9]\d*$/.test(text.trim()) ? Number(text) : null
}
