import type { HostMetricSeriesPoint } from '../../components/monitoring-detail/metricSeries'
import type { MetricThreshold, MetricThresholds } from '../../config/thresholds'
import { formatBytesPerSecond } from '../../lib/format'
import type { Tone } from '../../ui'
import { niceMax } from './monitoringDetailScale'

export type Field = Exclude<keyof HostMetricSeriesPoint, 'observed_at' | 'precision_seconds' | 'sample_count' | 'network_rate_scope'>
export type Point = HostMetricSeriesPoint & { t: number }
export type LaneSpec = {
  key: string
  title: string
  shortTitle?: string
  unit: '%' | 'rate' | '' | 'ms' | '个' | 'psi'
  color: string
  series: Array<{ field: Field; label: string }>
  threshold?: keyof MetricThresholds
  hint: string
}

export const BASE_LANES: LaneSpec[] = [
  { key: 'cpu', title: 'CPU 使用率', shortTitle: 'CPU', unit: '%', color: 'var(--chart-1)', series: [{ field: 'cpu_usage_pct', label: '使用' }], threshold: 'cpu', hint: 'CPU 使用率可能包含也可能不包含 I/O 等待时间，两者分开显示。' },
  { key: 'mem', title: '内存使用率', shortTitle: '内存', unit: '%', color: 'var(--chart-2)', series: [{ field: 'mem_used_pct', label: '使用' }, { field: 'swap_used_pct', label: '交换' }], threshold: 'mem', hint: '内存占用和交换都是 0–100%，共用一张图，阈值按内存判断。' },
  { key: 'disk', title: '磁盘使用率', shortTitle: '磁盘', unit: '%', color: 'var(--chart-3)', series: [{ field: 'disk_used_pct', label: '使用' }], threshold: 'disk', hint: '磁盘容量占用，不是 Inode，也不是磁盘繁忙。' },
  { key: 'inode', title: 'Inode 使用率', shortTitle: 'Inode', unit: '%', color: 'var(--chart-1)', series: [{ field: 'inode_used_pct', label: '使用' }], threshold: 'inode', hint: 'Inode 耗尽和磁盘容量不是同一件事。' },
  { key: 'load', title: '5 分钟负载', shortTitle: '负载', unit: '', color: 'var(--chart-2)', series: [{ field: 'load_5', label: '5 分钟' }, { field: 'load_1', label: '1 分' }, { field: 'load_15', label: '15 分' }], threshold: 'load5', hint: '主线是 5 分钟负载，阈值也看这条。没有核数，不能按核归一。' },
  { key: 'iowait', title: 'I/O 等待', shortTitle: 'I/O 等待', unit: '%', color: 'var(--chart-3)', series: [{ field: 'cpu_iowait_pct', label: '等待' }, { field: 'disk_busy_pct', label: '繁忙' }], threshold: 'iowait', hint: 'I/O 等待是 CPU 在等 I/O，磁盘繁忙是盘本身的利用率，两者共用按数据缩放的纵轴。' },
  { key: 'net', title: '网络下行', shortTitle: '网络', unit: 'rate', color: 'var(--chart-5)', series: [{ field: 'net_in_bytes_per_sec', label: '下行' }, { field: 'net_out_bytes_per_sec', label: '上行' }], hint: '下行与上行共用纵轴。口径变化或速率缺测时曲线断开。' },
  { key: 'io', title: '磁盘读取', shortTitle: '磁盘 I/O', unit: 'rate', color: 'var(--chart-1)', series: [{ field: 'disk_read_bytes_per_sec', label: '读' }, { field: 'disk_write_bytes_per_sec', label: '写' }], hint: '磁盘读与写速率，共用纵轴。' },
]

export const LANES: LaneSpec[] = [
  ...BASE_LANES,
  { key: 'await', title: '磁盘延迟', shortTitle: '磁盘延迟', unit: 'ms', color: 'var(--chart-2)',
    series: [{ field: 'disk_await_ms', label: '延迟' }],
    hint: '采样区间内读写请求的合计耗时增量除以完成请求数。没有完成请求时延迟缺测。' },
  { key: 'queue', title: '队列深度', shortTitle: '队列深度', unit: '个', color: 'var(--chart-3)',
    series: [{ field: 'disk_queue_depth', label: '队列' }],
    hint: '采样区间内平均在途的磁盘 I/O 请求数，包含正在处理和排队的请求。' },
  { key: 'psi', title: 'I/O 压力', shortTitle: 'I/O 压力', unit: 'psi', color: 'var(--chart-5)',
    series: [{ field: 'io_psi_some_pct', label: 'some' }, { field: 'io_psi_full_pct', label: 'full' }],
    hint: '内核 PSI 的 10 秒平均值（avg10）。some 表示至少一个任务因 I/O 停顿的时间占比，full 表示所有非空闲任务同时停顿的时间占比。' },
]

export const known = (v: number | null | undefined): v is number => v != null && Number.isFinite(v)

export const readings = (value: number | null | undefined, unit: LaneSpec['unit']): [string, string] => {
  if (!known(value)) return ['—', '']
  if (unit === 'rate') {
    const parts = formatBytesPerSecond(value).split(' ')
    return [parts[0] ?? '—', parts[1] ?? '']
  }
  return [value.toFixed(unit === '%' ? 1 : 2), unit === 'psi' ? '%' : unit]
}

export const spell = (value: number | null | undefined, unit: LaneSpec['unit']) => {
  const [n, u] = readings(value, unit)
  return u === '%' ? n + u : `${n} ${u}`.trim()
}

export const spellDelta = (change: number | null, unit: LaneSpec['unit']): string => {
  if (change == null || !Number.isFinite(change)) return '—'
  const sign = change > 0 ? '+' : change < 0 ? '−' : ''
  const abs = Math.abs(change)
  if (unit === '%' || unit === 'psi') return `${sign}${readings(abs, unit)[0]} 个百分点`
  return `${sign}${spell(abs, unit)}`
}

export const toneAt = (value: number | null | undefined, t: MetricThreshold | undefined): Tone =>
  !known(value) || !t ? 'ok' : value >= t.critical ? 'critical' : value >= t.alert ? 'alert' : value >= t.warning ? 'notice' : 'ok'

export type Scale = { start: number; end: number; low: number; high: number; period: number }

export function domainOf(points: readonly Point[], lane: LaneSpec, local = false, baseline?: readonly (number | null)[]): [number, number] {
  if (!local && lane.unit === '%' && lane.key !== 'iowait') return [0, 100]
  let min = Infinity, max = -Infinity
  const include = (v: number | null | undefined) => {
    if (known(v)) {
      min = Math.min(min, v)
      max = Math.max(max, v)
    }
  }
  for (const point of points) for (const series of lane.series) include(point[series.field])
  if (baseline) for (const value of baseline) include(value)
  const percent = lane.unit === '%' || lane.unit === 'psi'
  if (!Number.isFinite(min)) return [0, percent ? 100 : 1]
  if (local) {
    const span = max - min
    const pad = Math.max(lane.unit === 'rate' ? Math.max(1024, max * 0.08) : 0.04, span * 0.16)
    const lo = Math.max(0, min - pad)
    const hi = percent ? Math.min(100, max + pad) : max + pad
    return hi > lo ? [lo, hi] : [Math.max(0, lo - 0.5), hi + 0.5]
  }
  const high = niceMax(max * (lane.unit === 'rate' ? 1.08 : 1.18))
  return [0, lane.unit === 'psi' ? Math.min(100, high) : high]
}

export function nearest(points: readonly { t: number }[], time: number): number {
  if (!points.length) return 0
  let a = 0, b = points.length
  while (a < b) {
    const m = (a + b) >> 1
    if (points[m]!.t < time) a = m + 1
    else b = m
  }
  return a === 0 ? 0 : a === points.length || time - points[a - 1]!.t < points[a]!.t - time ? a - 1 : a
}

/** Typical distance between samples; a longer silence breaks the line. */
export function cadence(points: readonly { t: number }[], hostPeriodMs = 5_000): number {
  // A single interval cannot distinguish regular sampling from an outage.
  if (points.length < 3) return hostPeriodMs
  const gaps = points.slice(1).map((p, i) => p.t - points[i]!.t).filter(g => g > 0).sort((a, b) => a - b)
  return gaps.length ? gaps[(gaps.length - 1) >> 1]! : hostPeriodMs
}

type Continuity = { period: number; bucketMs: number }

function contiguous(a: Point, b: Point, axis: Continuity) {
  // Archive snapshots in adjacent buckets may be almost two buckets apart.
  const maxGap = axis.bucketMs
    ? axis.bucketMs * (a.precision_seconds || b.precision_seconds ? 2 : 1) + 1
    : axis.period * 2.5
  return b.t - a.t <= maxGap
}

export function linePath(
  points: readonly Point[],
  field: Field,
  x: (t: number) => number,
  y: (v: number) => number,
  axis: { period: number; bucketMs: number },
  scoped = false,
  baseline?: readonly (number | null)[],
): { line: string; area: string } {
  let line = '', area = '', open: Point | null = null, last: Point | null = null
  const close = () => { if (!baseline && open && last) area += `L${x(last.t).toFixed(2)} 100L${x(open.t).toFixed(2)} 100Z` }
  for (let i = 0; i < points.length; i++) {
    const p = points[i]!
    const v = baseline ? baseline[i] : p[field]
    if (p.sample_count === 0 || !known(v)) { close(); open = last = null; continue }
    const joined = last && contiguous(last, p, axis) && !(scoped && p.network_rate_scope !== last.network_rate_scope)
    if (!joined) { close(); open = p }
    const at = `${joined ? 'L' : 'M'}${x(p.t).toFixed(2)} ${y(v).toFixed(2)}`
    line += at
    if (!joined) line += 'l0 0'
    if (!baseline) area += at
    last = p
  }
  close()
  return { line, area }
}

/** Start, peak, and duration of the breach still running at the end of the window. */
export function breach(points: readonly Point[], thresholds: MetricThresholds | null, axis: Continuity) {
  if (!thresholds || !points.length) return null
  const end = points.length - 1
  if (points[end]!.sample_count === 0) return null
  for (const lane of LANES) {
    const t = lane.threshold && thresholds[lane.threshold]
    const field = lane.series[0]!.field
    const latest = points[end]![field]
    if (!t || !known(latest) || latest < t.warning) continue
    const limit = latest >= t.alert ? t.alert : t.warning
    let from = end, peak = end
    while (from > 0 && contiguous(points[from - 1]!, points[from]!, axis) && points[from - 1]!.sample_count > 0 && known(points[from - 1]![field]) && points[from - 1]![field]! >= limit) {
      from--
      if (points[from]![field]! > points[peak]![field]!) peak = from
    }
    return { lane, limit, from, peak, count: end - from + 1, whole: from === 0 && end > 0, durationMs: points[end]!.t - points[from]!.t }
  }
  return null
}

/** Median of the same moment on each of the previous seven days; fewer than four readings is not a baseline. */
export function baselineAt(history: readonly Point[], time: number, field: Field): number | null {
  if (!history.length) return null
  const tolerance = 30 * 60_000
  const day = 86_400_000
  // Long views often predate the 30-day projection entirely.
  if (time - 4 * day + tolerance < history[0]!.t || time - 4 * day - tolerance > history[history.length - 1]!.t) return null
  const found: number[] = []
  for (let i = 0; i < 7; i++) {
    const target = time - day * (i + 1)
    // Search outward by distance. An empty bucket or missing metric must not
    // hide the next valid reading, and each day contributes at most once.
    let right = nearest(history, target)
    if (history[right]!.t < target) right++
    let left = right - 1
    while (true) {
      const before = left >= 0 ? target - history[left]!.t : Infinity
      const after = right < history.length ? history[right]!.t - target : Infinity
      if (Math.min(before, after) > tolerance) break
      const p = history[before < after ? left-- : right++]!
      const value = p[field]
      if (p.sample_count > 0 && known(value)) {
        found.push(value)
        break
      }
    }
  }
  if (found.length < 4) return null
  found.sort((a, b) => a - b)
  return (found[(found.length - 1) >> 1]! + found[found.length >> 1]!) / 2
}

const LOOKBACK = 900_000
/** Points this far apart cannot resolve a 15-minute change; the step between two neighbours is the finest honest answer. */
export const isCoarse = (period: number) => Number.isFinite(period) && period > LOOKBACK
export const lookbackLabel = (period: number) => (isCoarse(period) ? '较上一点' : '较 15 分钟前')

/** Change since 15 minutes earlier, or since the previous point when sampling is coarser than that. */
export function deltaAt(points: readonly Point[], time: number, current: number | null, field: Field, period: number): number | null {
  if (!points.length) return null
  const at = nearest(points, time)
  if (isCoarse(period)) {
    const here = points[at]!, before = points[at - 1]
    if (!before || here.t - before.t > period * 1.5 || !known(here[field]) || !known(before[field])) return null
    return here[field]! - before[field]!
  }
  if (!known(current)) return null
  const target = time - LOOKBACK
  const from = nearest(points, target)
  const tolerance = Math.max(60_000, Number.isFinite(period) ? period / 2 : 0)
  if (from >= at || Math.abs(points[from]!.t - target) > tolerance) return null
  const old = points[from]![field]
  return known(old) ? current - old : null
}

/** How long a breach has run, never finer than the points that show it: one coarse point says that it breached, not when. */
export function breachSpan(count: number, durationMs: number, period: number): string {
  if (Number.isFinite(period) && period >= 60_000) return count === 1 ? `最近一点超限，每点 ${compactDuration(period)}` : `最近 ${count} 点超限，每点 ${compactDuration(period)}`
  return count === 1 ? '刚刚超限' : `超限 ${compactDuration(durationMs)}`
}

export function compactDuration(ms: number): string {
  const mins = Math.round(ms / 60_000)
  if (mins < 1) return '不足 1 分钟'
  if (mins < 60) return `${mins} 分钟`
  const hours = Math.floor(mins / 60)
  const remMins = mins % 60
  if (hours < 24) return remMins ? `${hours} 小时 ${remMins} 分钟` : `${hours} 小时`
  const days = Math.floor(hours / 24)
  const remHours = hours % 24
  return remHours ? `${days} 天 ${remHours} 小时` : `${days} 天`
}

const two = (n: number) => String(n).padStart(2, '0')
export const clock = (t: number) => { const d = new Date(t); return `${two(d.getHours())}:${two(d.getMinutes())}` }
export const stamp = (t: number) => { const d = new Date(t); return `${d.getMonth() + 1} 月 ${d.getDate()} 日 ${clock(t)}` }
export const shortStamp = (t: number) => { const d = new Date(t); return `${two(d.getMonth() + 1)}-${two(d.getDate())} ${clock(t)}` }
export const tick = (t: number, span: number) => {
  const d = new Date(t)
  return span <= 86_400_000 * 1.5
    ? clock(t)
    : span <= 86_400_000 * 200
      ? `${two(d.getMonth() + 1)}-${two(d.getDate())}`
      : `${d.getFullYear()}-${two(d.getMonth() + 1)}`
}
