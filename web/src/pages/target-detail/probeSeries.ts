import { toneOf, type Tone } from '../../ui'
import type { StateChangeEventRecord } from '../../lib/types'
import { formatConfigSummary } from '../../lib/format'
import type { FrequencyTier, ProbeItemRecord, ProbeObservation } from '../../lib/types'
import { hasUnsupportedProbeConfigFields } from './targetDetailHelpers'
import type { TimeWindow } from './types'

const MINUTE = 60_000
const HOUR = 60 * MINUTE
export const WINDOW_MS: Record<TimeWindow, number> = { '24h': 24 * HOUR, '7d': 168 * HOUR, '30d': 720 * HOUR }
export const WINDOW_TEXT: Record<TimeWindow, string> = { '24h': '近 24 小时', '7d': '近 7 天', '30d': '近 30 天' }
/** Target runtime-facts limits the recent rows across all probes, not per probe. */
export const RECENT_SAMPLE_LIMIT: Record<TimeWindow, number> = { '24h': 288, '7d': 2016, '30d': 8640 }
const CADENCE_MS: Record<FrequencyTier, number> = { '5s': 5000, '1m': MINUTE, '5m': 5 * MINUTE, '15m': 15 * MINUTE, '6h': 6 * HOUR }
export const CADENCE_TEXT: Record<FrequencyTier, string> = { '5s': '每 5 秒', '1m': '每分钟', '5m': '每 5 分钟', '15m': '每 15 分钟', '6h': '每 6 小时' }

export type TimeAxis = { start: number; end: number; window: TimeWindow }

const pad = (value: number) => String(value).padStart(2, '0')
export const clockText = (ms: number) => { const d = new Date(ms); return `${pad(d.getHours())}:${pad(d.getMinutes())}` }
export const dayText = (ms: number) => { const d = new Date(ms); return `${pad(d.getMonth() + 1)}-${pad(d.getDate())}` }
export const momentText = (ms: number) => `${dayText(ms)} ${clockText(ms)}`

/** Ticks land on whole local hours or midnights, never on odd minutes. */
export function axisTicks({ start, end, window }: TimeAxis): Array<{ at: number; label: string }> {
  const ticks: Array<{ at: number; label: string }> = []
  const cursor = new Date(start)
  if (window === '24h') {
    cursor.setMinutes(0, 0, 0)
    cursor.setHours(Math.ceil((cursor.getHours() + 1) / 4) * 4)
    for (; cursor.getTime() < end; cursor.setHours(cursor.getHours() + 4)) {
      ticks.push({ at: cursor.getTime(), label: cursor.getHours() === 0 ? dayText(cursor.getTime()) : clockText(cursor.getTime()) })
    }
  } else {
    const step = window === '7d' ? 1 : 5
    cursor.setHours(24, 0, 0, 0)
    for (; cursor.getTime() < end; cursor.setDate(cursor.getDate() + step)) ticks.push({ at: cursor.getTime(), label: dayText(cursor.getTime()) })
  }
  return ticks
}

export const isFailure = (observation: ProbeObservation) => observation.result_kind !== 'success'

export function resultText(kind: string): string {
  return { success: '成功', failure: '失败', timeout: '超时' }[kind] ?? '结果未知'
}

export function latestOf(observations: ProbeObservation[] | undefined): ProbeObservation | null {
  let latest: ProbeObservation | null = null
  for (const item of observations ?? []) if (!latest || Date.parse(item.observed_at) > Date.parse(latest.observed_at)) latest = item
  return latest
}

export function probeAddress(item: ProbeItemRecord): string {
  if (hasUnsupportedProbeConfigFields(item)) return formatConfigSummary(item.config)
  const { method, path, port } = item.config
  return item.probe_kind === 'http' ? `${method} ${path}` : `端口 ${port}`
}

export function probeExpectation(item: ProbeItemRecord): string {
  if (hasUnsupportedProbeConfigFields(item)) return formatConfigSummary(item.config)
  const { scheme, expected_status_range: range, expiry_warning_days: days } = item.config
  if (item.probe_kind === 'http') return `${scheme}，状态码 ${Array.isArray(range) ? range.join('–') : '不限'}`
  return item.probe_kind === 'tls' ? `证书到期前 ${days} 天预警` : '端口可连接'
}

/** One drawn point: a single sample, or the mean of the samples that share its pixels. */
export type Point = { at: number; mean: number | null; low: number; high: number; total: number; failed: number }

export type Lane = {
  item: ProbeItemRecord
  /** Ordered oldest first. */
  samples: ProbeObservation[]
  latest: ProbeObservation | null
  mean: number | null
  high: number | null
  failed: number
  instances: number
}

export function buildLanes(items: ProbeItemRecord[], recent: ProbeObservation[], byProbe: Map<string, ProbeObservation[]>): Lane[] {
  const grouped = new Map<string, ProbeObservation[]>()
  for (const observation of recent) {
    const list = grouped.get(observation.probe_item_id)
    if (list) list.push(observation)
    else grouped.set(observation.probe_item_id, [observation])
  }
  return items.map((item) => {
    const samples = (grouped.get(item.probe_item_id) ?? []).sort((a, b) => Date.parse(a.observed_at) - Date.parse(b.observed_at))
    const instances = new Set<string>()
    let sum = 0, count = 0, high: number | null = null, failed = 0
    for (const sample of samples) {
      instances.add(sample.monitoring_instance_id)
      if (isFailure(sample)) failed++
      if (sample.latency_ms == null) continue
      sum += sample.latency_ms
      count++
      if (high == null || sample.latency_ms > high) high = sample.latency_ms
    }
    return { item, samples, latest: latestOf(byProbe.get(item.probe_item_id)), mean: count ? sum / count : null, high, failed, instances: instances.size }
  })
}

/** Columns that share pixels keep their mean and their extremes, so a short spike survives a long window. */
export function buildPoints(samples: ProbeObservation[], axis: TimeAxis, width: number): Point[] {
  const span = axis.end - axis.start
  const columns = samples.length <= width / 2 ? 0 : Math.floor(width / 3)
  const points: Point[] = []
  let column = -1
  let latencies = 0
  for (const sample of samples) {
    const at = Date.parse(sample.observed_at)
    if (at < axis.start) continue
    const next = columns ? Math.floor(((at - axis.start) / span) * columns) : points.length
    const failed = isFailure(sample) ? 1 : 0
    const ms = sample.latency_ms
    if (next !== column) {
      column = next
      latencies = ms == null ? 0 : 1
      points.push({ at: columns ? axis.start + ((column + 0.5) / columns) * span : at, mean: ms, low: ms ?? Infinity, high: ms ?? -Infinity, total: 1, failed })
      continue
    }
    const point = points.at(-1)!
    point.total++
    point.failed += failed
    if (ms == null) continue
    latencies++
    point.mean = point.mean == null ? ms : point.mean + (ms - point.mean) / latencies
    point.low = Math.min(point.low, ms)
    point.high = Math.max(point.high, ms)
  }
  return points
}

/** A silence longer than three cycles is a gap, the same margin the center uses to call an observation stale. */
export function gapAfter(item: ProbeItemRecord, axis: TimeAxis, width: number): number {
  return Math.max(CADENCE_MS[item.frequency_tier] * 3, MINUTE) + item.timeout_seconds * 1000 + ((axis.end - axis.start) / width) * 6
}

export type BandCell = { from: number; to: number; total: number; failed: number; maintenance: number; backfilled: number }

/** Availability cells never cut finer than the probe's own cycle, so a 6-hour check is not a row of holes. */
export function buildBand(item: ProbeItemRecord, samples: ProbeObservation[], axis: TimeAxis): BandCell[] {
  const span = axis.end - axis.start
  const count = Math.max(1, Math.min({ '24h': 48, '7d': 56, '30d': 60 }[axis.window], Math.floor(span / CADENCE_MS[item.frequency_tier])))
  const cells = Array.from({ length: count }, (_, i) => ({ from: axis.start + (i / count) * span, to: axis.start + ((i + 1) / count) * span, total: 0, failed: 0, maintenance: 0, backfilled: 0 }))
  for (const sample of samples) {
    const cell = cells[Math.min(count - 1, Math.floor(((Date.parse(sample.observed_at) - axis.start) / span) * count))]
    if (!cell) continue
    cell.total++
    if (isFailure(sample)) cell.failed++
    if (sample.maintenance_context) cell.maintenance++
    if (sample.is_backfilled) cell.backfilled++
  }
  return cells
}

export function niceCeil(value: number): number {
  const unit = 10 ** Math.floor(Math.log10(Math.max(value, 1)))
  return [1, 1.5, 2, 3, 4, 5, 6, 8, 10].map((step) => step * unit).find((step) => step >= value) ?? value
}

export type LaneTone = Extract<Tone, 'ok' | 'notice' | 'alert' | 'critical' | 'stale' | 'maintenance' | 'idle'>

export const PLOT_TOP = 14
export const PLOT_BAND = 8
export const PLOT_FOOT = 26

export const plotY = (ms: number, top: number, height: number) =>
  PLOT_TOP + (1 - Math.min(1, ms / top)) * (height - PLOT_TOP - PLOT_FOOT)

export function computePlot(lane: Lane, axis: TimeAxis, width: number) {
  const points = width > 0 ? buildPoints(lane.samples, axis, width) : []
  let high = 0
  for (const point of points) if (point.high > high) high = point.high
  return { points, top: niceCeil(high * 1.08) }
}

/** Recovery is good news even though the event keeps the severity it recovered from. */
export function eventTone(event: StateChangeEventRecord) {
  return event.event_type === 'incident_recovered' ? 'ok' : toneOf(event.severity)
}
