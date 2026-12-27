import type { HostMetricSeriesPoint } from '../../components/monitoring-detail/metricSeries'
import { toAscending } from '../../components/monitoring-detail/metricSeries'
import type { MetricThreshold } from '../../config/thresholds'
import { formatPercent } from '../../lib/format'
import type { MonitoringInstanceRecord, MonitoringInstanceRuntimeFacts, MonitoringRuntimeWindow, TelemetryWindow } from '../../lib/types'
import { durationLabel, heartbeatStats, timestampNanos } from '../monitoring-detail/metricHistory'
import { niceMax } from '../monitoring-detail/monitoringDetailScale'
import {
  monitoringInstanceAttentionBadges,
  monitoringInstanceHasHeartbeatEvidence,
  monitoringIssueSummary,
} from '../monitoring/monitoringHelpers'
import type { Tone } from '../../ui'

export type CompareField =
  | 'cpu_usage_pct'
  | 'mem_used_pct'
  | 'swap_used_pct'
  | 'disk_used_pct'
  | 'load_5'
  | 'load_1'
  | 'load_15'

export type ComparePoint = HostMetricSeriesPoint & { t: number }

export type MetricRowSpec = {
  key: 'cpu' | 'mem' | 'disk' | 'load'
  title: string
  unit: '%' | ''
  primaryField: CompareField
  secondaryFields?: Array<{ field: CompareField; label: string }>
  thresholdKey: 'cpu' | 'mem' | 'disk' | 'load5'
}

export const COMPARE_ROWS: readonly MetricRowSpec[] = [
  { key: 'cpu', title: 'CPU 使用率', unit: '%', primaryField: 'cpu_usage_pct', thresholdKey: 'cpu' },
  {
    key: 'mem',
    title: '内存使用率',
    unit: '%',
    primaryField: 'mem_used_pct',
    secondaryFields: [{ field: 'swap_used_pct', label: '交换' }],
    thresholdKey: 'mem',
  },
  { key: 'disk', title: '磁盘使用率', unit: '%', primaryField: 'disk_used_pct', thresholdKey: 'disk' },
  {
    key: 'load',
    title: '5 分钟负载',
    unit: '',
    primaryField: 'load_5',
    secondaryFields: [
      { field: 'load_1', label: '1 分' },
      { field: 'load_15', label: '15 分' },
    ],
    thresholdKey: 'load5',
  },
]

export const finite = (v: number | null | undefined): v is number => v != null && Number.isFinite(v)

export function datedPoints(points: readonly HostMetricSeriesPoint[] | undefined): ComparePoint[] {
  if (!points?.length) return []
  return toAscending([...points])
    .map((p) => ({ ...p, t: Date.parse(p.observed_at) }))
    .filter((p) => Number.isFinite(p.t))
}

export function medianStep(points: readonly ComparePoint[]): number {
  const diffs: number[] = []
  for (let i = 1; i < points.length; i++) {
    const d = points[i]!.t - points[i - 1]!.t
    if (d > 0) diffs.push(d)
  }
  if (!diffs.length) return Infinity
  diffs.sort((a, b) => a - b)
  return diffs[diffs.length >> 1]!
}

export function sharedDomain(
  factsA: MonitoringInstanceRuntimeFacts | null,
  factsB: MonitoringInstanceRuntimeFacts | null,
  pointsA: readonly ComparePoint[],
  pointsB: readonly ComparePoint[],
): { start: number; end: number; span: number } {
  const starts: number[] = []
  const ends: number[] = []
  for (const w of [factsA?.window, factsB?.window]) {
    if (!w) continue
    const s = Date.parse(w.started_at)
    const e = Date.parse(w.ended_at)
    if (Number.isFinite(s) && Number.isFinite(e) && e > s) {
      starts.push(s)
      ends.push(e)
    }
  }
  if (starts.length && ends.length) {
    const start = Math.min(...starts)
    const end = Math.max(...ends)
    return { start, end, span: Math.max(1, end - start) }
  }
  const allT = [...pointsA.map((p) => p.t), ...pointsB.map((p) => p.t)]
  if (allT.length >= 2) {
    const start = Math.min(...allT)
    const end = Math.max(...allT)
    return { start, end, span: Math.max(1, end - start) }
  }
  const now = Date.now()
  return { start: now - 86_400_000, end: now, span: 86_400_000 }
}

function postgresTimestampNanos(value: string): bigint | null {
  const nanos = timestampNanos(value)
  if (nanos === null) return null
  return nanos - (((nanos % 1_000n) + 1_000n) % 1_000n)
}

/** Map a shared timestamp to the bucket containing it in one host's runtime window. */
export function coveredObservedAt(
  points: readonly HostMetricSeriesPoint[],
  hoveredAt: string,
  runtimeWindow: MonitoringRuntimeWindow | undefined,
): string | null {
  const target = timestampNanos(hoveredAt)
  if (target === null || points.length === 0) return null
  if (runtimeWindow && runtimeWindow.bucket_count > 0 && Number.isInteger(runtimeWindow.bucket_count)) {
    const start = postgresTimestampNanos(runtimeWindow.started_at)
    const end = postgresTimestampNanos(runtimeWindow.ended_at)
    if (start === null || end === null || end <= start || target < start || target > end) return null
    const count = BigInt(runtimeWindow.bucket_count)
    const duration = end - start
    const index = ((target - start) * count) / duration
    const bucket = index < count ? index : count - 1n

    let nearest: string | null = null
    let distance: bigint | null = null
    for (const point of points) {
      if (!point.precision_seconds || point.sample_count === 0) continue
      const observed = timestampNanos(point.observed_at)
      if (observed === null || observed < start || observed > end) continue
      const observedBucket = observed === end ? count - 1n : ((observed - start) * count) / duration
      if (observedBucket !== bucket) continue
      const diff = observed > target ? observed - target : target - observed
      if (distance === null || diff < distance) {
        distance = diff
        nearest = point.observed_at
      }
    }
    if (distance === 0n) return nearest

    let match: string | null = null
    let matchDistance: bigint | null = null
    for (const point of points) {
      if (point.precision_seconds || point.sample_count === 0) continue
      const observed = timestampNanos(point.observed_at)
      if (observed === null || observed < start || observed > end) continue
      const observedBucket = ((observed - start) * count + duration / 2n) / duration
      const clampedBucket = observedBucket < count ? observedBucket : count - 1n
      if (clampedBucket !== bucket) continue
      const diff = observed > target ? observed - target : target - observed
      if (matchDistance === null || diff < matchDistance) {
        matchDistance = diff
        match = point.observed_at
      }
    }
    return match ?? nearest
  }
  const exact = points.find((point) => point.observed_at === hoveredAt)
  return exact ? exact.observed_at : null
}

export function nearestPointIndex(points: readonly ComparePoint[], targetMs: number): number {
  if (!points.length) return -1
  let lo = 0
  let hi = points.length - 1
  while (lo < hi) {
    const mid = (lo + hi) >> 1
    if (points[mid]!.t < targetMs) lo = mid + 1
    else hi = mid
  }
  if (lo > 0 && Math.abs(points[lo - 1]!.t - targetMs) <= Math.abs(points[lo]!.t - targetMs)) {
    return lo - 1
  }
  return lo
}

export function computeLoadYMax(
  pointsA: readonly ComparePoint[],
  pointsB: readonly ComparePoint[],
  includeSecondary: boolean,
): number {
  const fields: CompareField[] = includeSecondary ? ['load_5', 'load_1', 'load_15'] : ['load_5']
  let maxVal = 0
  for (const list of [pointsA, pointsB]) {
    for (const p of list) {
      for (const f of fields) {
        const v = p[f]
        if (finite(v) && v > maxVal) maxVal = v
      }
    }
  }
  return maxVal > 0 ? niceMax(maxVal * 1.15) : 1
}

export function thresholdTone(value: number | null, threshold: MetricThreshold): Tone {
  if (!finite(value)) return 'idle'
  if (value >= threshold.critical) return 'critical'
  if (value >= threshold.alert) return 'alert'
  if (value >= threshold.warning) return 'notice'
  return 'ok'
}

export type SeriesRun = Array<{ t: number; v: number }>

export function extractRuns(
  points: readonly ComparePoint[],
  field: CompareField,
  stepMs: number,
): { runs: SeriesRun[]; gaps: Array<[number, number]>; lastPoint: { t: number; v: number } | null } {
  const runs: SeriesRun[] = []
  const gaps: Array<[number, number]> = []
  const maxStep = Number.isFinite(stepMs) ? stepMs * 2.4 : Infinity
  let current: SeriesRun = []
  let lastValid: { t: number; v: number } | null = null
  let gapStart: number | null = null

  for (const p of points) {
    const v = p[field]
    const has = p.sample_count > 0 && finite(v)
    if (!has) {
      if (current.length) {
        runs.push(current)
        current = []
      }
      if (gapStart === null) gapStart = lastValid ? lastValid.t : p.t
      continue
    }
    if (gapStart !== null) {
      gaps.push([gapStart, p.t])
      gapStart = null
    } else if (current.length && p.t - current.at(-1)!.t > maxStep) {
      gaps.push([current.at(-1)!.t, p.t])
      runs.push(current)
      current = []
    }
    current.push({ t: p.t, v })
    lastValid = { t: p.t, v }
  }
  if (current.length) runs.push(current)
  if (gapStart !== null && points.length) {
    const tail = points.at(-1)!.t
    if (tail > gapStart) gaps.push([gapStart, tail])
  }
  return { runs, gaps, lastPoint: lastValid }
}

export function buildLinePath(
  runs: readonly SeriesRun[],
  start: number,
  span: number,
  yLow: number,
  yHigh: number,
): string {
  const ySpan = Math.max(1e-6, yHigh - yLow)
  const x = (t: number) => ((t - start) / span) * 100
  const y = (v: number) => 100 - ((Math.max(yLow, Math.min(yHigh, v)) - yLow) / ySpan) * 100
  let d = ''
  for (const run of runs) {
    if (!run.length) continue
    if (run.length === 1) {
      const cx = x(run[0]!.t)
      const cy = y(run[0]!.v)
      d += `M${Math.max(0, cx - 0.35).toFixed(2)} ${cy.toFixed(2)}L${Math.min(100, cx + 0.35).toFixed(2)} ${cy.toFixed(2)}`
      continue
    }
    d += 'M' + run.map((p) => `${x(p.t).toFixed(2)} ${y(p.v).toFixed(2)}`).join('L')
  }
  return d
}

function sampleRunsAt(runs: readonly SeriesRun[], t: number): number | null {
  for (const run of runs) {
    if (!run.length || t < run[0]!.t || t > run.at(-1)!.t) continue
    if (run.length === 1) return run[0]!.t === t ? run[0]!.v : null
    let lo = 0
    let hi = run.length - 1
    while (lo < hi) {
      const mid = (lo + hi) >> 1
      if (run[mid]!.t < t) lo = mid + 1
      else hi = mid
    }
    const right = run[lo]!
    if (right.t === t || lo === 0) return right.v
    const left = run[lo - 1]!
    const ratio = (t - left.t) / Math.max(1, right.t - left.t)
    return left.v + (right.v - left.v) * ratio
  }
  return null
}

/** Build SVG polygon path(s) filling the difference area between series A and series B. */
export function buildDifferenceAreaPath(
  runsA: readonly SeriesRun[],
  runsB: readonly SeriesRun[],
  start: number,
  span: number,
  yLow: number,
  yHigh: number,
): string {
  if (!runsA.length || !runsB.length) return ''
  const timeSet = new Set<number>()
  for (const r of runsA) for (const p of r) timeSet.add(p.t)
  for (const r of runsB) for (const p of r) timeSet.add(p.t)
  const times = [...timeSet].sort((a, b) => a - b)
  if (times.length < 2) return ''

  const ySpan = Math.max(1e-6, yHigh - yLow)
  const x = (t: number) => ((t - start) / span) * 100
  const y = (v: number) => 100 - ((Math.max(yLow, Math.min(yHigh, v)) - yLow) / ySpan) * 100

  let path = ''
  let seg: Array<{ t: number; a: number; b: number }> = []
  const flush = () => {
    if (seg.length >= 2) {
      const forward = seg.map((p, i) => `${i === 0 ? 'M' : 'L'}${x(p.t).toFixed(2)} ${y(p.a).toFixed(2)}`).join('')
      const back = [...seg].reverse().map((p) => `L${x(p.t).toFixed(2)} ${y(p.b).toFixed(2)}`).join('')
      path += `${forward}${back}Z`
    }
    seg = []
  }

  const maxBridge = span / 18
  for (const t of times) {
    const a = sampleRunsAt(runsA, t)
    const b = sampleRunsAt(runsB, t)
    if (a == null || b == null) {
      flush()
      continue
    }
    if (seg.length && t - seg.at(-1)!.t > maxBridge) flush()
    seg.push({ t, a, b })
  }
  flush()
  return path
}

export type HeartbeatBin = {
  from: number
  to: number
  kind: 'live' | 'gap' | 'empty'
  liveCount: number
  backfilled: number
  gaps: number
  maxGapMs: number
}

export function buildHeartbeatBins(
  windows: readonly TelemetryWindow[] | undefined,
  start: number,
  end: number,
  binCount = 72,
): HeartbeatBin[] {
  const span = Math.max(1, end - start)
  const width = span / binCount
  const bins: HeartbeatBin[] = Array.from({ length: binCount }, (_, i) => ({
    from: start + i * width,
    to: start + (i + 1) * width,
    kind: 'empty',
    liveCount: 0,
    backfilled: 0,
    gaps: 0,
    maxGapMs: 0,
  }))
  if (!windows?.length) return bins

  for (const item of windows) {
    const itemStart = Date.parse(item.bucket_at)
    if (!Number.isFinite(itemStart)) continue
    const itemEnd = itemStart + Math.max(5_000, item.span_seconds * 1000)
    const firstIdx = Math.max(0, Math.floor((itemStart - start) / width))
    const lastIdx = Math.min(binCount - 1, Math.floor((itemEnd - 1 - start) / width))
    const live = Math.max(0, item.payload.N - item.payload.Backfilled)
    for (let i = firstIdx; i <= lastIdx; i++) {
      const b = bins[i]!
      b.liveCount += live
      b.backfilled += item.payload.Backfilled
      b.gaps += item.payload.Gaps
      b.maxGapMs = Math.max(b.maxGapMs, item.payload.MaxGapMS)
      if (item.payload.Gaps > 0) b.kind = 'gap'
      else if (live > 0 && b.kind !== 'gap') b.kind = 'live'
    }
  }
  return bins
}

export function formatMetricValue(value: number | null | undefined, unit: '%' | ''): string {
  if (!finite(value)) return '—'
  return unit === '%' ? formatPercent(value) : value.toFixed(2)
}

export function formatDeltaLine(valA: number | null, valB: number | null, unit: '%' | ''): string {
  if (!finite(valA) || !finite(valB)) return '—'
  const diff = Math.abs(valA - valB)
  if (unit === '%') {
    if (diff < 0.05) return '两者持平'
    return `差 ${diff.toFixed(1)} 个百分点`
  }
  if (diff < 0.005) return '两者持平'
  return `差 ${diff.toFixed(2)}`
}

export function formatHeartbeatSummary(
  windows: readonly TelemetryWindow[] | undefined,
  runtimeWindow: MonitoringRuntimeWindow | undefined,
): string {
  if (!windows?.length) return '无记录'
  const stats = heartbeatStats(windows, runtimeWindow)
  if (stats.gaps > 0) {
    return `缺口 ${stats.gaps} 次，最长 ${stats.live > 1 ? durationLabel(stats.maxGap / 1000) : '—'}`
  }
  if (stats.live > 0) return `缺口 0 次 · 实时 ${stats.live}`
  return '无实时心跳'
}

const pad2 = (n: number) => String(n).padStart(2, '0')

export function formatClock(ms: number): string {
  const d = new Date(ms)
  return `${pad2(d.getHours())}:${pad2(d.getMinutes())}`
}

export function formatShortStamp(ms: number): string {
  const d = new Date(ms)
  return `${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}`
}

export function formatFullStamp(ms: number): string {
  const d = new Date(ms)
  return `${d.getFullYear()}/${pad2(d.getMonth() + 1)}/${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}:${pad2(d.getSeconds())}`
}

export function formatAxisTick(ms: number, span: number): string {
  const d = new Date(ms)
  if (span <= 86_400_000 * 1.5) return formatClock(ms)
  if (span <= 86_400_000 * 200) return `${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}`
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}`
}

export function formatAgeMinutes(iso: string | null | undefined, nowMs: number): string {
  if (!iso) return ''
  const t = Date.parse(iso)
  if (!Number.isFinite(t)) return ''
  const mins = Math.max(0, Math.floor((nowMs - t) / 60_000))
  if (mins < 1) return '刚刚'
  if (mins < 60) return `${mins} 分钟前`
  const hours = Math.floor(mins / 60)
  if (hours < 24) return `${hours} 小时前`
  return `${Math.floor(hours / 24)} 天前`
}

export type HostCompareStatus = {
  tone: Tone
  mark: 'dot' | 'icon'
  label: string
  reason: string | null
}

/** Unified compare status using the cross-module stale vocabulary. */
export function resolveCompareHostStatus(
  instance: MonitoringInstanceRecord,
  nowMs: number,
  staleThresholdMs = 300_000,
): HostCompareStatus {
  const hasHeartbeat = monitoringInstanceHasHeartbeatEvidence(instance)
  const badges = monitoringInstanceAttentionBadges(instance, hasHeartbeat)
  const summary = monitoringIssueSummary(instance)

  const health = badges.find((b) => b.label === '严重' || b.label === '告警' || b.label === '关注')
  if (health) {
    return {
      tone: health.label === '严重' ? 'critical' : health.label === '告警' ? 'alert' : 'notice',
      mark: 'dot',
      label: health.label,
      reason: summary && summary !== health.label ? summary : null,
    }
  }

  if (instance.monitoring_status === '维护中') {
    return { tone: 'maintenance', mark: 'icon', label: '维护中', reason: null }
  }
  if (instance.monitoring_status === '暂停') {
    return { tone: 'idle', mark: 'dot', label: '已暂停', reason: null }
  }
  if (instance.lifecycle_status === '待接入' || instance.binding_status === '未绑定') {
    return { tone: 'notice', mark: 'dot', label: '待接入', reason: null }
  }
  if (instance.binding_status === '指纹变更待确认') {
    return { tone: 'alert', mark: 'dot', label: '待确认', reason: '指纹变更待确认' }
  }

  const lastAt = instance.last_trusted_online_at ? Date.parse(instance.last_trusted_online_at) : NaN
  if (!hasHeartbeat || !Number.isFinite(lastAt)) {
    return { tone: 'stale', mark: 'icon', label: '尚无观测', reason: null }
  }
  if (nowMs - lastAt >= staleThresholdMs) {
    const ago = formatAgeMinutes(instance.last_trusted_online_at, nowMs)
    return { tone: 'stale', mark: 'icon', label: '心跳过期', reason: ago || null }
  }
  if (instance.current_health_status === '未知') {
    return { tone: 'stale', mark: 'icon', label: '状态未知', reason: null }
  }
  return { tone: 'ok', mark: 'dot', label: '正常', reason: null }
}
