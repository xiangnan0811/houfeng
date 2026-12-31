import type { MetricChartProps, MetricChartSample } from '../../components/atoms/MetricChart'
import { currentHostMetricValue, lastHostSamplePoint, seriesValueAt, type HostMetricSeriesPoint } from '../../components/monitoring-detail/metricSeries'
import type { HostSample, MonitoringRuntimeWindow, TelemetryPoint, TelemetryStat, TelemetryWindow } from '../../lib/types'
import { hostCPURate } from './runtimeObservation'
import type { TimeWindow } from './types'

type ChartMetric = Exclude<keyof HostMetricSeriesPoint, 'observed_at' | 'precision_seconds' | 'sample_count' | 'network_rate_scope' | 'net_in_bytes_per_sec' | 'net_out_bytes_per_sec'>

// Raw averages are plotted at bucket starts, archived samples at actual times.
// In a mixed history their plot order says nothing about the latest observation.
export function hostChartReadout(points: readonly HostMetricSeriesPoint[], latest: HostSample | null, hoveredAt: string | null) {
  const hasArchive = points.some((p) => p.precision_seconds)
  const hasCurrent = hasArchive ? latest != null : lastHostSamplePoint(points) != null
  function value(metric: ChartMetric, series: MetricChartSample[]) {
    if (hoveredAt != null) return seriesValueAt(series, hoveredAt)
    if (metric === 'cpu_usage_pct' || metric === 'cpu_iowait_pct') {
      return hasArchive ? hostCPURate(latest, metric) : currentHostMetricValue(points, metric)
    }
    return hasArchive ? latest?.[metric] ?? null : seriesValueAt(series, null)
  }
  return { hasArchive, hasCurrent, value }
}

// Parse the RFC3339 wire timestamp without truncating its fractional seconds.
export function timestampNanos(value: string): bigint | null {
  const match = /^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2})(?:\.(\d{1,9}))?([zZ]|[+-]\d{2}:\d{2})$/.exec(value)
  if (!match) return null
  const seconds = Date.parse(`${match[1]}${match[3]}`)
  if (!Number.isFinite(seconds)) return null
  return BigInt(seconds) * 1_000_000n + BigInt((match[2] ?? '').padEnd(9, '0'))
}

export function durationLabel(seconds: number) {
  let remaining = Math.round(seconds * 1000)
  const parts: string[] = []
  for (const [size, unit] of [[86400000, '天'], [3600000, '小时'], [60000, '分钟']] as const) {
    const amount = Math.floor(remaining / size)
    if (amount) parts.push(`${amount} ${unit}`)
    remaining %= size
  }
  if (remaining || !parts.length) parts.push(`${remaining / 1000} 秒`)
  return parts.join(' ')
}

export function displayBucketSeconds(window?: MonitoringRuntimeWindow) {
  if (!window || window.bucket_count <= 0) return 0
  return (Date.parse(window.ended_at) - Date.parse(window.started_at)) / (1000 * window.bucket_count)
}

function dateTick(iso: string) {
  const date = new Date(iso)
  return `${date.getMonth() + 1}/${date.getDate()}`
}

function monthTick(iso: string) {
  const date = new Date(iso)
  return `${String(date.getFullYear()).slice(-2)}/${date.getMonth() + 1}`
}

// Several extrema can fall inside a single display bucket. Their real timestamps,
// rather than the number of selected points, determine the horizontal distance.
export function historyAxis(
  key: TimeWindow,
  window: MonitoringRuntimeWindow | undefined,
  points: readonly HostMetricSeriesPoint[] | readonly MetricChartSample[],
): Pick<MetricChartProps, 'timeScale' | 'formatTime'> {
  if (key === 'realtime') return {}
  const axis: Pick<MetricChartProps, 'timeScale' | 'formatTime'> = {}
  const startMs = window ? Date.parse(window.started_at) : NaN
  const endMs = window ? Date.parse(window.ended_at) : NaN
  const days = (endMs - startMs) / 86_400_000
  if (days >= 365) axis.formatTime = monthTick
  else if (days > 1 || (!window && key !== '24h')) axis.formatTime = dateTick
  if (endMs > startMs && points.some((p) => 'observedAt' in p || p.precision_seconds)) {
    axis.timeScale = { startMs, endMs, times: points.map((p) => Date.parse('observedAt' in p ? p.observedAt : p.observed_at)) }
  }
  return axis
}

export type ArchiveSummary = {
  metrics: ReadonlyMap<string, TelemetryStat>
  snapshots: ReadonlyMap<string, TelemetryPoint>
  eventTimes: ReadonlySet<string>
  mixedNetwork: boolean
  count: number
  backfilled: number
  maintenance: number
  partial: boolean
  approximate: boolean
  spans: number[]
}

export function archiveStats(windows: readonly TelemetryWindow[] | undefined): ArchiveSummary {
  const metrics = new Map<string, TelemetryStat>()
  const snapshots = new Map<string, TelemetryPoint>()
  const eventTimes = new Set<string>()
  const spans = new Set<number>()
  let count = 0
  let backfilled = 0
  let maintenance = 0
  let partial = false
  const networkScopes = new Set<string>()
  let approximate = false
  for (const item of windows ?? []) {
    const { payload, span_seconds } = item
    approximate ||= !!item.approximate
    if (item.source_spans) {
      for (const span of item.source_spans) spans.add(span)
    } else {
      spans.add(span_seconds)
    }
    count += payload.N
    backfilled += payload.Backfilled
    maintenance += payload.Maintenance
    partial ||= payload.Partial
    if (payload.NetworkScope) networkScopes.add(payload.NetworkScope)
    for (const event of payload.Events ?? []) {
      snapshots.set(event.At, event)
      eventTimes.add(event.At)
    }
    for (const point of payload.Points ?? []) snapshots.set(point.At, point)
    for (const [key, stat] of Object.entries(payload.Stats ?? {})) {
      if (stat.N <= 0) continue
      let total = metrics.get(key)
      if (!total) {
        total = { N: 0, Sum: 0, Min: stat.Min, MinAt: stat.MinAt, Max: stat.Max, MaxAt: stat.MaxAt }
        metrics.set(key, total)
      }
      total.N += stat.N
      total.Sum += stat.Sum
      if (stat.CoveredSeconds && stat.CoveredSeconds > 0) {
        total.CoveredSeconds = (total.CoveredSeconds ?? 0) + stat.CoveredSeconds
        // Positive coverage with an omitted byte estimate is Go's omitempty zero.
        total.EstimatedBytes = (total.EstimatedBytes ?? 0) + (stat.EstimatedBytes ?? 0)
      }
      if (stat.Min < total.Min) {
        total.Min = stat.Min
        total.MinAt = stat.MinAt
      }
      if (stat.Max > total.Max) {
        total.Max = stat.Max
        total.MaxAt = stat.MaxAt
      }
    }
  }
  const mixedNetwork = networkScopes.size > 1 || networkScopes.has('mixed')
  if (mixedNetwork) {
    metrics.delete('net_in_bytes_per_sec')
    metrics.delete('net_out_bytes_per_sec')
  }
  return { metrics, snapshots, eventTimes, mixedNetwork, count, backfilled, maintenance, partial, approximate, spans: [...spans].sort((a, b) => a - b) }
}

export function heartbeatStats(windows: readonly TelemetryWindow[], window?: MonitoringRuntimeWindow) {
  let live = 0
  let backfilled = 0
  let maxGap = 0
  let gaps = 0
  let partial = false
  let lastLive: bigint | null = null
  const spans = new Set<number>()
  const samples: MetricChartSample[] = []
  const width = displayBucketSeconds(window) * 1000
  const start = window ? Date.parse(window.started_at) : NaN
  let nextIndex = 0
  function addMissingBefore(index: number) {
    for (; nextIndex < index; nextIndex++) {
      samples.push({ observedAt: new Date(start + nextIndex * width).toISOString(), value: null })
    }
  }
  for (const item of windows) {
    const { payload, bucket_at, span_seconds } = item
    spans.add(span_seconds)
    const count = payload.N - payload.Backfilled
    live += count
    backfilled += payload.Backfilled
    partial ||= payload.Partial
    gaps += payload.Gaps
    maxGap = Math.max(maxGap, payload.MaxGapMS)
    // Only live receipts can close a gap. An hour of replay cannot establish connectivity.
    if (count && payload.LiveFirst && payload.LiveLast) {
      const first = timestampNanos(payload.LiveFirst)
      if (first !== null && lastLive !== null) {
        const elapsed = first - lastLive
        maxGap = Math.max(maxGap, Number(elapsed / 1_000_000n))
        if (elapsed > 10_010_000_000n) gaps++
      }
      lastLive = timestampNanos(payload.LiveLast)
    }
    // A source hour can cover several finer display buckets. Keep actual
    // holes selectable without manufacturing zero counts for missing buckets.
    if (window && width > 0) {
      const index = Math.round((Date.parse(bucket_at) - start) / width)
      addMissingBefore(Math.min(index, window.bucket_count))
      nextIndex = index + Math.max(1, Math.ceil(span_seconds * 1000 / width))
    }
    samples.push({ observedAt: bucket_at, value: payload.N ? count : null })
  }
  if (window && width > 0 && windows.length) addMissingBefore(window.bucket_count)
  return { samples, live, backfilled, maxGap, gaps, partial, spans: [...spans].sort((a, b) => a - b) }
}
