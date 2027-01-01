/**
 * Shared host-metric series helpers.
 *
 * Extracted from `MonitoringInstanceWatchtowerMetrics` so the monitoring detail
 * observation charts can reuse them instead of copying. This module holds no
 * layout, no JSX and no time-window controls.
 */
import { formatBytes } from '../../lib/format'
import type { HostMetricPoint, NetworkRateScope } from '../../lib/types'
import type { MetricThreshold } from '../../config/thresholds'
import type { MetricChartSample } from '../atoms/MetricChart'
import type { TimeWindow } from '../../pages/monitoring-detail/types'

export type MetricTimeWindow = TimeWindow

export type HostMetricSeriesPoint = Pick<
  HostMetricPoint,
  | 'observed_at'
  | 'precision_seconds'
  | 'sample_count'
  | 'cpu_usage_pct'
  | 'mem_used_pct'
  | 'disk_used_pct'
  | 'inode_used_pct'
  | 'load_5'
  | 'cpu_iowait_pct'
  | 'net_in_bytes_per_sec'
  | 'net_out_bytes_per_sec'
  | 'load_1'
  | 'load_15'
  | 'swap_used_pct'
  | 'disk_busy_pct'
  | 'disk_await_ms'
  | 'disk_queue_depth'
  | 'io_psi_some_pct'
  | 'io_psi_full_pct'
  | 'disk_read_bytes_per_sec'
  | 'disk_write_bytes_per_sec'
  | 'network_rate_scope'
>

export function toAscending(samples: HostMetricSeriesPoint[]): HostMetricSeriesPoint[] {
  return [...samples].sort(
    (a, b) => new Date(a.observed_at).getTime() - new Date(b.observed_at).getTime(),
  )
}

export function isPresentValue(value: number | null | undefined): value is number {
  return value != null && Number.isFinite(value)
}

/**
 * `breakBetween` starts a new line segment between two present values that
 * must not be joined (e.g. a network accounting scope change).
 */
export function toSeries(
  samples: HostMetricSeriesPoint[],
  pick: (s: HostMetricSeriesPoint) => number | null,
  breakBetween?: (previous: HostMetricSeriesPoint, current: HostMetricSeriesPoint) => boolean,
): MetricChartSample[] {
  return samples.map((s, index) => {
    const value = pick(s)
    const previousPoint = index > 0 ? samples[index - 1]! : null
    const previous = previousPoint ? pick(previousPoint) : value
    const gap = previousPoint != null && (value == null || previous == null || breakBetween?.(previousPoint, s) === true)
    return {
      value,
      observedAt: s.observed_at,
      ...(gap ? { gapBefore: true } : {}),
    }
  })
}

export function seriesMax(series: MetricChartSample[]): number | undefined {
  let max = Number.NEGATIVE_INFINITY
  for (const point of series) {
    if (isPresentValue(point.value)) max = Math.max(max, point.value)
  }
  return Number.isFinite(max) ? max : undefined
}

/** Last host row in array order. Trailing `sample_count === 0` buckets are not current. */
export function lastHostSamplePoint(points: readonly HostMetricSeriesPoint[]): HostMetricSeriesPoint | null {
  for (let index = points.length - 1; index >= 0; index -= 1) {
    const point = points[index]
    if (point && point.sample_count > 0) return point
  }
  return null
}

export type CurrentHostMetric = 'cpu_usage_pct' | 'cpu_iowait_pct'

/**
 * Current value at the last host row. A null at that row stays null:
 * earlier finite rates are history, not a stand-in for the current sample.
 * Callers distinguish "no host row" with `lastHostSamplePoint`.
 */
export function currentHostMetricValue(
  points: readonly HostMetricSeriesPoint[],
  metric: CurrentHostMetric,
): number | null {
  const point = lastHostSamplePoint(points)
  if (!point) return null
  const value = point[metric]
  return typeof value === 'number' && Number.isFinite(value) ? value : null
}

/** Known scope of a row's network rates; anything else, including an absent field, is unknown. */
export function networkRateScope(point: Pick<HostMetricSeriesPoint, 'network_rate_scope'>): NetworkRateScope | null {
  const scope = point.network_rate_scope
  return scope === 'uplink' || scope === 'legacy' ? scope : null
}

/** Two rows whose network rates come from different known scopes are not one continuous line. */
export function networkRateScopeChanged(previous: HostMetricSeriesPoint, current: HostMetricSeriesPoint): boolean {
  const before = networkRateScope(previous)
  const after = networkRateScope(current)
  return before != null && after != null && before !== after
}

function nearestByObservedAt<T extends object>(items: readonly T[], observedAtOf: (item: T) => string, observedAt: string): T | null {
  const target = new Date(observedAt).getTime()
  if (Number.isNaN(target) || items.length === 0) return null
  const exact = items.find((item) => observedAtOf(item) === observedAt)
  if (exact) return exact
  let nearest: T = items[0]!
  let nearestDiff = Number.POSITIVE_INFINITY
  for (const item of items) {
    const ms = new Date(observedAtOf(item)).getTime()
    if (Number.isNaN(ms)) continue
    const diff = Math.abs(ms - target)
    if (diff < nearestDiff) {
      nearestDiff = diff
      nearest = item
    }
  }
  return nearest
}

/** Row nearest to a hovered timestamp, matching `seriesValueAt`'s pick. */
export function hostPointAt(points: readonly HostMetricSeriesPoint[], observedAt: string): HostMetricSeriesPoint | null {
  return nearestByObservedAt(points, (point) => point.observed_at, observedAt)
}

export function seriesValueAt(series: MetricChartSample[], observedAt: string | null): number | null {
  if (!observedAt) {
    for (let index = series.length - 1; index >= 0; index -= 1) {
      const point = series[index]
      if (point && isPresentValue(point.value)) return point.value
    }
    return null
  }
  const nearest = nearestByObservedAt(series, (point) => point.observedAt, observedAt)
  return nearest && isPresentValue(nearest.value) ? nearest.value : null
}

export function formatNetworkAxis(value: number): string {
  const abs = Math.abs(value)
  if (abs >= 1073741824) return `${(value / 1073741824).toFixed(1)} GB/s`
  if (abs >= 1048576) return `${(value / 1048576).toFixed(1)} MB/s`
  if (abs >= 1024) return `${(value / 1024).toFixed(0)} KB/s`
  return `${Math.round(value)} B/s`
}

/** Short y-tick labels so every tile can share a tight left gutter. */
export function formatCompactRateAxis(value: number): string {
  const abs = Math.abs(value)
  if (!(abs > 0)) return '0'
  if (abs >= 1073741824) return `${(value / 1073741824).toFixed(1)}G`
  if (abs >= 1024 * 1000) return `${(value / 1048576).toFixed(1)}M`
  if (abs >= 1024) return `${(value / 1024).toFixed(0)}K`
  return `${Math.round(value)}`
}

export function thresholdLines(thresholds: MetricThreshold, suffix = '') {
  return [
    { value: thresholds.warning, tone: 'notice' as const, label: `${thresholds.warning}${suffix}` },
    { value: thresholds.alert, tone: 'alert' as const, label: `${thresholds.alert}${suffix}` },
    { value: thresholds.critical, tone: 'critical' as const, label: `${thresholds.critical}${suffix}` },
  ]
}

export function thresholdTitle(metric: string, thresholds: MetricThreshold | undefined, suffix: string, extra: string) {
  if (!thresholds) return `${metric}。阈值策略不可用。${extra}`
  return `${metric}。正常：< ${thresholds.warning}${suffix}，关注：≥ ${thresholds.warning}${suffix}，告警：≥ ${thresholds.alert}${suffix}，严重：≥ ${thresholds.critical}${suffix}。${extra}`
}

/** Three resolved levels as one sentence, e.g. `正常 < 80%，关注 ≥ 80%，告警 ≥ 90%，严重 ≥ 95%`. */
export function thresholdLevelsText(thresholds: MetricThreshold, suffix = ''): string {
  return `正常 < ${thresholds.warning}${suffix}，关注 ≥ ${thresholds.warning}${suffix}，告警 ≥ ${thresholds.alert}${suffix}，严重 ≥ ${thresholds.critical}${suffix}`
}

export function formatCapacityBytes(value?: number | null): string {
  if (value == null || !Number.isFinite(value) || value <= 0) return '—'
  return formatBytes(value)
}

export function timeWindowLabel(timeWindow: MetricTimeWindow): string {
  if (timeWindow === 'realtime') return '实时'
  return timeWindow === 'all' ? '全部历史' : `近 ${timeWindow}`
}