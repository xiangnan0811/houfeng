import { useMemo, useState, type ReactNode } from 'react'

import { MetricChart, type MetricChartThreshold } from '../../components/atoms/MetricChart'
import { MonoDigits } from '../../components/atoms/Mono'
import {
  lastHostSamplePoint,
  seriesMax,
  timeWindowLabel,
  toAscending,
  toSeries,
  type HostMetricSeriesPoint,
} from '../../components/monitoring-detail/metricSeries'
import { DEFAULT_THRESHOLDS, type MetricThreshold, type MetricThresholds } from '../../config/thresholds'
import { formatNumber, formatPercent } from '../../lib/format'
import type { HostSample, MonitoringRuntimeWindow, TelemetryWindow } from '../../lib/types'
import { HeartbeatHistory } from '../monitoring-detail/HeartbeatHistory'
import { HostHistorySummary } from '../monitoring-detail/HostHistorySummary'
import { archiveStats, historyAxis, hostChartReadout, timestampNanos } from '../monitoring-detail/metricHistory'
import type { TimeWindow } from '../monitoring-detail/types'
import { niceMax } from '../monitoring-detail/monitoringDetailScale'

type TileTone = 'primary' | 'notice' | 'alert' | 'critical'

function tileTone(value: number | null, thresholds: MetricThreshold): TileTone {
  if (value == null || !Number.isFinite(value)) return 'primary'
  if (value >= thresholds.critical) return 'critical'
  if (value >= thresholds.alert) return 'alert'
  if (value >= thresholds.warning) return 'notice'
  return 'primary'
}

function scaledThresholdLines(thresholds: MetricThreshold, yMax: number): MetricChartThreshold[] {
  const candidates = ([
    { value: thresholds.warning, tone: 'notice' as const },
    { value: thresholds.alert, tone: 'alert' as const },
    { value: thresholds.critical, tone: 'critical' as const },
  ]).filter((candidate) => candidate.value < yMax * 0.98)
  return candidates.map((candidate, index) => ({
    ...candidate,
    label: index === candidates.length - 1 ? `告警 ${candidate.value}` : '',
  }))
}

function seriesLegend(...items: Array<{ label: string; swatch: 'down' | 'up' | 'tertiary' }>): ReactNode {
  return items.map((item) => (
    <span key={item.label} className="monitoring-detail-chart__legend-item">
      <i
        className={`monitoring-detail-chart__legend-swatch monitoring-detail-chart__legend-swatch--${item.swatch}`}
        aria-hidden
      />
      {item.label}
    </span>
  ))
}

function valueClass(tone: TileTone): string {
  return `monitoring-detail-chart__value monitoring-detail-chart__value--${tone}`
}

const CHART_HEIGHT = 120
const PLOT_GUTTER = 34
const OUTSIDE_WINDOW_LABEL = '无对应数据'
const OUTSIDE_WINDOW_TITLE = '悬停时刻不在该监控实例已加载的数据范围内'


// pgx truncates timestamptz parameters to PostgreSQL's microsecond precision.
function postgresTimestampNanos(value: string): bigint | null {
  const nanos = timestampNanos(value)
  if (nanos === null) return null
  return nanos - ((nanos % 1_000n + 1_000n) % 1_000n)
}

/** Map a shared time to the bucket containing it in this pane's own runtime window. */
function coveredObservedAt(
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
    const index = (target - start) * count / duration
    const bucket = index < count ? index : count - 1n

    // Archive projections retain multiple true timestamps per display bucket.
    // Only compare snapshots from the containing bucket, using their own times.
    let nearest: string | null = null
    let distance: bigint | null = null
    for (const point of points) {
      if (!point.precision_seconds || point.sample_count === 0) continue
      const observed = timestampNanos(point.observed_at)
      if (observed === null || observed < start || observed > end) continue
      const observedBucket = observed === end ? count - 1n : (observed - start) * count / duration
      if (observedBucket !== bucket) continue
      const diff = observed > target ? observed - target : target - observed
      if (distance === null || diff < distance) {
        distance = diff
        nearest = point.observed_at
      }
    }
    if (distance === 0n) return nearest

    // SQL generates every bucket index, but legacy or incomplete responses may
    // omit points. Match a point to a single expected index, never a neighbor.
    // to_timestamp uses floating-point epoch seconds and can round by a
    // microsecond; the half-width guard prevents ambiguous adjacent matches.
    const pointForBucket = (candidate: bigint): string | null => {
      if (candidate < 0n || candidate >= count) return null
      const matches = points.filter((point) => {
        if (point.precision_seconds) return false
        const observed = timestampNanos(point.observed_at)
        if (observed === null) return false
        const delta = (observed - start) * count - candidate * duration
        const distance = delta < 0n ? -delta : delta
        return distance <= 1_000n * count && distance * 2n < duration
      })
      return matches.length === 1 ? matches[0]!.observed_at : null
    }
    // A rounded SQL timestamp can fall just before its mathematical boundary.
    // A hover on that actual point belongs to it, not the preceding bucket.
    const next = pointForBucket(bucket + 1n)
    if (next !== null && timestampNanos(next) === target) return next
    const raw = pointForBucket(bucket)
    if (raw && timestampNanos(raw) === target) return raw
    return nearest ?? raw
  }
  const first = timestampNanos(points[0]!.observed_at)
  const last = timestampNanos(points[points.length - 1]!.observed_at)
  if (first === null || last === null || target < first || target > last) return null
  let nearest: string | null = null
  let distance: bigint | null = null
  for (const point of points) {
    const observed = timestampNanos(point.observed_at)
    if (observed === null) continue
    const difference = observed - target
    const nextDistance = difference < 0n ? -difference : difference
    if (distance === null || nextDistance < distance) {
      nearest = point.observed_at
      distance = nextDistance
    }
  }
  return nearest
}

type Props = {
  metricPoints: HostMetricSeriesPoint[]
  latestSample?: HostSample | null
  timeWindow?: TimeWindow
  historyWindows?: TelemetryWindow[] | undefined
  heartbeatHistory?: TelemetryWindow[] | undefined
  window?: MonitoringRuntimeWindow
  hoveredAt?: string | null
  onHoverAtChange?: (at: string | null) => void
  thresholds?: MetricThresholds
  loadYMax?: number
}

export function MonitoringCompareMetrics({
  metricPoints,
  latestSample = null,
  timeWindow = '24h',
  historyWindows,
  heartbeatHistory,
  window: runtimeWindow,
  hoveredAt: controlledHoveredAt,
  onHoverAtChange,
  thresholds,
  loadYMax: sharedLoadYMax,
}: Props) {
  const [localHoveredAt, setLocalHoveredAt] = useState<string | null>(null)
  const hoveredAt = controlledHoveredAt !== undefined ? controlledHoveredAt : localHoveredAt
  const setHoveredAt = onHoverAtChange ?? setLocalHoveredAt
  const activeThresholds = thresholds ?? DEFAULT_THRESHOLDS
  const ascending = useMemo(() => toAscending(metricPoints), [metricPoints])
  const summary = useMemo(() => archiveStats(historyWindows), [historyWindows])
  const axis = useMemo(() => historyAxis(timeWindow, runtimeWindow, ascending), [timeWindow, runtimeWindow, ascending])
  const period = timeWindowLabel(timeWindow)
  const cpuSeries = useMemo(() => toSeries(ascending, (s) => s.cpu_usage_pct), [ascending])
  const memSeries = useMemo(() => toSeries(ascending, (s) => s.mem_used_pct), [ascending])
  const swapSeries = useMemo(() => toSeries(ascending, (s) => s.swap_used_pct ?? null), [ascending])
  const diskSeries = useMemo(() => toSeries(ascending, (s) => s.disk_used_pct), [ascending])
  const loadSeries = useMemo(() => toSeries(ascending, (s) => s.load_5), [ascending])
  const load1Series = useMemo(() => toSeries(ascending, (s) => s.load_1 ?? null), [ascending])
  const load15Series = useMemo(() => toSeries(ascending, (s) => s.load_15 ?? null), [ascending])

  const empty =
    ascending.length === 0 ||
    (runtimeWindow?.sample_count === 0 && !lastHostSamplePoint(ascending))

  const paneHoveredAt = hoveredAt == null ? null : coveredObservedAt(ascending, hoveredAt, runtimeWindow)
  const hoverOutside = hoveredAt != null && paneHoveredAt == null
  const readout = hostChartReadout(ascending, latestSample, paneHoveredAt)
  const cpuReadout = hoverOutside ? null : readout.value('cpu_usage_pct', cpuSeries)
  const cpuUnavailable = hoveredAt == null && readout.hasCurrent && cpuReadout == null
  const memReadout = hoverOutside ? null : readout.value('mem_used_pct', memSeries)
  const swapReadout = hoverOutside ? null : readout.value('swap_used_pct', swapSeries)
  const diskReadout = hoverOutside ? null : readout.value('disk_used_pct', diskSeries)
  const loadReadout = hoverOutside ? null : readout.value('load_5', loadSeries)
  const cpuTone = tileTone(cpuReadout, activeThresholds.cpu)
  const memTone = tileTone(memReadout, activeThresholds.mem)
  const diskTone = tileTone(diskReadout, activeThresholds.disk)
  const loadTone = tileTone(loadReadout, activeThresholds.load5)
  const loadDataMax = seriesMax([...load1Series, ...loadSeries, ...load15Series])
  const localLoadYMax = loadDataMax === undefined ? undefined : niceMax(loadDataMax * 1.15)
  const loadYMax = sharedLoadYMax !== undefined ? sharedLoadYMax : localLoadYMax

  const shared = {
    ...axis,
    hoveredAt: paneHoveredAt,
    onHoverAtChange: setHoveredAt,
    allowSinglePoint: true,
    height: CHART_HEIGHT,
    paddingLeft: PLOT_GUTTER,
    yMin: 0,
    tone: 'accent' as const,
  }

  return (
    <div className="monitoring-compare-metrics" role="group" aria-label={`${period} 资源趋势`}>
      <HostHistorySummary points={ascending} summary={summary} window={runtimeWindow}
        hoveredAt={paneHoveredAt} onSelect={setHoveredAt} />
      {empty ? (
        <p className="monitoring-compare-metrics__empty" role="status">该窗口没有样本</p>
      ) : null}
      <div className="monitoring-detail-charts monitoring-compare-metrics__grid" data-layout="medium">
        <article className={`monitoring-detail-chart monitoring-detail-chart--${cpuTone}`} aria-label="CPU 使用率">
          <header className="monitoring-detail-chart__head">
            <h3 className="monitoring-detail-chart__title">CPU 使用率</h3>
            <span className="monitoring-detail-chart__current">
              <span className={valueClass(cpuTone)}>
                {hoverOutside ? <span title={OUTSIDE_WINDOW_TITLE}>{OUTSIDE_WINDOW_LABEL}</span> : <MonoDigits>{formatPercent(cpuReadout)}</MonoDigits>}
                {cpuUnavailable ? <span className="monitoring-detail-chart__cpu-unavailable">CPU 采样不可用</span> : null}
              </span>
            </span>
          </header>
          <MetricChart
            samples={cpuSeries}
            {...shared}
            yMax={100}
            alertBandFrom={activeThresholds.cpu.warning}
            formatValue={(v) => formatPercent(v)}
            formatAxisValue={(v) => formatPercent(v, 0)}
            ariaLabel={`CPU 使用率${period}趋势`}
          />
        </article>
        <article className={`monitoring-detail-chart monitoring-detail-chart--${memTone}`} aria-label="内存使用率">
          <header className="monitoring-detail-chart__head">
            <h3 className="monitoring-detail-chart__title">内存使用率</h3>
            <span className="monitoring-detail-chart__legend">
              {seriesLegend({ label: '使用率', swatch: 'down' }, { label: '交换', swatch: 'up' })}
            </span>
            <span className="monitoring-detail-chart__current">
              <span className={valueClass(memTone)}>
                {hoverOutside ? <span title={OUTSIDE_WINDOW_TITLE}>{OUTSIDE_WINDOW_LABEL}</span> : (
                  <MonoDigits>
                    {formatPercent(memReadout)}
                    {swapReadout != null ? ` · ${formatPercent(swapReadout)}` : ''}
                  </MonoDigits>
                )}
              </span>
            </span>
          </header>
          <MetricChart
            samples={memSeries}
            secondarySamples={swapSeries}
            secondaryTone="accent-2"
            {...shared}
            yMax={100}
            alertBandFrom={activeThresholds.mem.warning}
            formatValue={(v) => formatPercent(v)}
            formatAxisValue={(v) => formatPercent(v, 0)}
            ariaLabel={`内存使用率${period}趋势`}
          />
        </article>
        <article className={`monitoring-detail-chart monitoring-detail-chart--${diskTone}`} aria-label="磁盘使用率">
          <header className="monitoring-detail-chart__head">
            <h3 className="monitoring-detail-chart__title">磁盘使用率</h3>
            <span className="monitoring-detail-chart__current">
              <span className={valueClass(diskTone)}>
                {hoverOutside ? <span title={OUTSIDE_WINDOW_TITLE}>{OUTSIDE_WINDOW_LABEL}</span> : <MonoDigits>{formatPercent(diskReadout)}</MonoDigits>}
              </span>
            </span>
          </header>
          <MetricChart
            samples={diskSeries}
            {...shared}
            yMax={100}
            alertBandFrom={activeThresholds.disk.warning}
            formatValue={(v) => formatPercent(v)}
            formatAxisValue={(v) => formatPercent(v, 0)}
            ariaLabel={`磁盘使用率${period}趋势`}
          />
        </article>
        <article className={`monitoring-detail-chart monitoring-detail-chart--${loadTone}`} aria-label="负载">
          <header className="monitoring-detail-chart__head">
            <h3 className="monitoring-detail-chart__title">负载</h3>
            <span className="monitoring-detail-chart__legend">
              {seriesLegend(
                { label: '5 分钟', swatch: 'down' },
                { label: '1 分钟', swatch: 'up' },
                { label: '15 分钟', swatch: 'tertiary' },
              )}
            </span>
            <span className="monitoring-detail-chart__current">
              <span className={valueClass(loadTone)}>
                {hoverOutside ? <span title={OUTSIDE_WINDOW_TITLE}>{OUTSIDE_WINDOW_LABEL}</span> : <MonoDigits>{formatNumber(loadReadout)}</MonoDigits>}
              </span>
            </span>
          </header>
          <MetricChart
            samples={loadSeries}
            secondarySamples={load1Series}
            secondaryTone="accent-2"
            tertiarySamples={load15Series}
            tertiaryTone="muted"
            {...shared}
            {...(loadYMax === undefined ? {} : { yMax: loadYMax })}
            {...(loadYMax === undefined ? {} : { thresholds: scaledThresholdLines(activeThresholds.load5, loadYMax) })}
            formatValue={(v) => formatNumber(v)}
            formatAxisValue={(v) => formatNumber(v)}
            ariaLabel={`1 / 5 / 15 分钟负载${period}趋势`}
          />
        </article>
      </div>
      {heartbeatHistory ? <HeartbeatHistory windows={heartbeatHistory} window={runtimeWindow} timeWindow={timeWindow} /> : null}
    </div>
  )
}
