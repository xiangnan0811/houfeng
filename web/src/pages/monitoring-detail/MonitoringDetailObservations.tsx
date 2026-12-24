import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react'

import { MetricChart, type MetricChartThreshold } from '../../components/atoms/MetricChart'
import { MonoDigits, Timestamp } from '../../components/atoms/Mono'
import { Button } from '../../components/atoms/Button'
import type { MetricThreshold, MetricThresholds } from '../../config/thresholds'
import {
  formatBytes,
  formatBytesPerSecond,
  formatNumber,
  formatPercent,
} from '../../lib/format'
import type { HostSample, MonitoringRuntimeWindow, NetworkRateScope, TelemetryWindow } from '../../lib/types'
import { HeartbeatHistory } from './HeartbeatHistory'
import { HostHistorySummary } from './HostHistorySummary'
import { archiveStats, historyAxis, hostChartReadout } from './metricHistory'
import {
  formatCapacityBytes,
  formatCompactRateAxis,
  hostPointAt,
  isPresentValue,
  lastHostSamplePoint,
  networkRateScope,
  networkRateScopeChanged,
  seriesMax,
  seriesValueAt,
  thresholdLevelsText,
  timeWindowLabel,
  toAscending,
  toSeries,
  type HostMetricSeriesPoint,
} from '../../components/monitoring-detail/metricSeries'
import {
  niceMax,
  OBSERVATION_CHART_HEIGHT,
  type ObservationLayout,
} from './monitoringDetailScale'
import { hostCPURate, hostNetworkRate, hostSampleNetworkRateScope } from './runtimeObservation'
import type { TimeWindow } from './types'

type Layout = ObservationLayout
type TileTone = 'primary' | 'notice' | 'alert' | 'critical'

const NARROW_CONTAINER_PX = 640 // 40rem
/** Four columns need ~270px cells after padding; below this, drop to 2×4. */
const WIDE_CONTAINER_PX = 1100
const NARROW_VIEWPORT_QUERY = '(max-width: 760px)'
/** Same left gutter on every tile so plot origins line up. Keep it tight:
 *  axis ticks use compact labels (100%, 2.0, 3.2M), not "3.2 MB/s". */
const PLOT_GUTTER = 34

type ObservationsProps = {
  /** Page-level window control, rendered in this section's head so it never owns an empty row. */
  timeRangeControl?: ReactNode
  sample: HostSample | null
  /** Window-scoped latest sample for network and mixed-history readouts. */
  networkSample: HostSample | null
  metricPoints: HostMetricSeriesPoint[]
  historyWindows?: TelemetryWindow[] | undefined
  heartbeatHistory?: TelemetryWindow[] | undefined
  timeWindow: TimeWindow
  window?: MonitoringRuntimeWindow
  isMaintenance?: boolean
  thresholds: MetricThresholds | null
  loading: boolean
  error: string | null
  onRetryThresholds: () => void
}

function Plot({
  variant,
  title,
  hint,
  tone = 'primary',
  legend,
  current,
  children,
  notes,
  notesTitle,
}: {
  variant: string
  title: string
  hint: string
  tone?: TileTone
  legend?: ReactNode
  current: ReactNode
  children: ReactNode
  notes?: ReactNode
  notesTitle?: string
}) {
  return (
    <section
      className={`monitoring-detail-chart monitoring-detail-chart--${variant} monitoring-detail-chart--${tone}`}
      aria-label={title}
    >
      <header className="monitoring-detail-chart__head">
        <h3 className="monitoring-detail-chart__title" title={hint} aria-label={`${title}。${hint}`}>
          {title}
        </h3>
        {legend ? <span className="monitoring-detail-chart__legend">{legend}</span> : null}
        <span className="monitoring-detail-chart__current">{current}</span>
      </header>
      {children}
      <dl className="monitoring-detail-chart__notes" title={notesTitle}>{notes}</dl>
    </section>
  )
}

function Note({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="monitoring-detail-chart__note">
      <dt>{label}</dt>
      <dd><MonoDigits>{children}</MonoDigits></dd>
    </div>
  )
}

function toneFor(value: number | null, thresholds: MetricThreshold | undefined): TileTone {
  if (value == null || !Number.isFinite(value) || !thresholds) return 'primary'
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
    // Only the highest visible line carries text; the rest are bare 1px lines.
    // A line on the axis cap is already the top tick — don't also stamp 告警.
    label: index === candidates.length - 1 ? `告警 ${candidate.value}` : '',
  }))
}

function availabilityLine(timeWindow: TimeWindow, window?: MonitoringRuntimeWindow): string {
  if (timeWindow === 'realtime') return '实时'
  const prefix = timeWindowLabel(timeWindow)
  if (!window) return `${prefix} · 窗口样本数未知`
  return `${prefix} · ${window.sample_count} 个统计样本`
}

function pointHasFiniteMetric(point: HostMetricSeriesPoint): boolean {
  return [
    point.cpu_usage_pct,
    point.mem_used_pct,
    point.disk_used_pct,
    point.inode_used_pct,
    point.load_5,
    point.load_1,
    point.load_15,
    point.swap_used_pct,
    point.cpu_iowait_pct,
    point.disk_busy_pct,
    point.net_in_bytes_per_sec,
    point.net_out_bytes_per_sec,
    point.disk_read_bytes_per_sec,
    point.disk_write_bytes_per_sec,
  ].some((value) => value != null && Number.isFinite(value))
}

function windowRange(runtimeWindow: MonitoringRuntimeWindow | undefined, points: HostMetricSeriesPoint[]): {
  start: string | null
  end: string | null
} {
  const availableStart = runtimeWindow?.available_started_at ?? null
  const availableEnd = runtimeWindow?.available_ended_at ?? null
  if (availableStart && availableEnd) return { start: availableStart, end: availableEnd }
  const present = points.filter(pointHasFiniteMetric)
  return {
    start: present.at(0)?.observed_at ?? null,
    end: present.at(-1)?.observed_at ?? null,
  }
}


const NETWORK_SCOPE_LABEL: Record<NetworkRateScope, string> = {
  uplink: '出口网卡',
  legacy: '旧版汇总',
}

const NETWORK_SCOPE_DETAIL: Record<NetworkRateScope, string> = {
  uplink: '统计 Agent 选定的一个上联接口。',
  legacy: '旧版 Agent 汇总所有非回环接口，包括容器接口。',
}

/** Scope note for the value being read: a known scope, 未知 for a rate without one, — when there is no rate and no scope. */
function networkScopeNote(scope: NetworkRateScope | null, hasRate: boolean): { text: string; title: string } {
  if (scope) return { text: NETWORK_SCOPE_LABEL[scope], title: `统计口径：${NETWORK_SCOPE_DETAIL[scope]}` }
  return hasRate
    ? { text: '未知', title: '统计口径：该数据未标注口径。' }
    : { text: '—', title: '统计口径：该时刻没有可用的网络速率。' }
}

export function MonitoringDetailObservations({
  timeRangeControl,
  sample,
  networkSample,
  metricPoints,
  historyWindows,
  heartbeatHistory,
  timeWindow,
  window: runtimeWindow,
  isMaintenance = false,
  thresholds,
  loading,
  error,
  onRetryThresholds,
}: ObservationsProps) {
  const gridRef = useRef<HTMLDivElement>(null)
  const [layout, setLayout] = useState<Layout>('wide')
  const [hoveredAt, setHoveredAt] = useState<string | null>(null)
  const [previousWindow, setPreviousWindow] = useState(timeWindow)
  if (timeWindow !== previousWindow) {
    setPreviousWindow(timeWindow)
    setHoveredAt(null)
  }

  useEffect(() => {
    const element = gridRef.current
    if (!element) return

    const measure = () => {
      const width = element.getBoundingClientRect().width
      const viewportNarrow =
        typeof globalThis.matchMedia === 'function' &&
        globalThis.matchMedia(NARROW_VIEWPORT_QUERY).matches
      if (viewportNarrow || (width > 0 && width < NARROW_CONTAINER_PX)) setLayout('narrow')
      else if (width > 0 && width < WIDE_CONTAINER_PX) setLayout('medium')
      else setLayout('wide')
    }

    measure()

    let observer: ResizeObserver | undefined
    if (typeof globalThis.ResizeObserver !== 'undefined') {
      observer = new globalThis.ResizeObserver(measure)
      observer.observe(element)
    }
    const mediaQuery =
      typeof globalThis.matchMedia === 'function'
        ? globalThis.matchMedia(NARROW_VIEWPORT_QUERY)
        : null
    mediaQuery?.addEventListener?.('change', measure)

    return () => {
      observer?.disconnect()
      mediaQuery?.removeEventListener?.('change', measure)
    }
  }, [])

  const ascending = useMemo(() => toAscending(metricPoints), [metricPoints])
  const summary = useMemo(() => archiveStats(historyWindows), [historyWindows])
  const axis = useMemo(() => historyAxis(timeWindow, runtimeWindow, ascending), [timeWindow, runtimeWindow, ascending])
  const cpuSeries = useMemo(() => toSeries(ascending, (s) => s.cpu_usage_pct), [ascending])
  const memSeries = useMemo(() => toSeries(ascending, (s) => s.mem_used_pct), [ascending])
  const swapSeries = useMemo(() => toSeries(ascending, (s) => s.swap_used_pct ?? null), [ascending])
  const diskSeries = useMemo(() => toSeries(ascending, (s) => s.disk_used_pct), [ascending])
  const inodeSeries = useMemo(() => toSeries(ascending, (s) => s.inode_used_pct), [ascending])
  const load1Series = useMemo(() => toSeries(ascending, (s) => s.load_1 ?? null), [ascending])
  const loadSeries = useMemo(() => toSeries(ascending, (s) => s.load_5), [ascending])
  const load15Series = useMemo(() => toSeries(ascending, (s) => s.load_15 ?? null), [ascending])
  const iowaitSeries = useMemo(() => toSeries(ascending, (s) => s.cpu_iowait_pct), [ascending])
  const diskBusySeries = useMemo(() => toSeries(ascending, (s) => s.disk_busy_pct ?? null), [ascending])
  const netInSeries = useMemo(() => toSeries(ascending, (s) => s.net_in_bytes_per_sec, networkRateScopeChanged), [ascending])
  const netOutSeries = useMemo(() => toSeries(ascending, (s) => s.net_out_bytes_per_sec, networkRateScopeChanged), [ascending])
  const diskReadSeries = useMemo(() => toSeries(ascending, (s) => s.disk_read_bytes_per_sec ?? null), [ascending])
  const diskWriteSeries = useMemo(() => toSeries(ascending, (s) => s.disk_write_bytes_per_sec ?? null), [ascending])

  const pointCount = ascending.length
  const lastPoint = ascending.at(-1) ?? null
  const lastFinitePoint = ascending.findLast(pointHasFiniteMetric) ?? null
  const range = useMemo(() => windowRange(runtimeWindow, ascending), [runtimeWindow, ascending])
  const hoverAt = hoveredAt
  const liveAt = timeWindow === 'realtime' ? lastPoint?.observed_at ?? lastFinitePoint?.observed_at ?? null : null

  const netYMaxRaw = seriesMax([...netInSeries, ...netOutSeries])
  const netYMax = netYMaxRaw === undefined ? 1 : Math.max(netYMaxRaw * 1.1, 1)
  const diskIOYMaxRaw = seriesMax([...diskReadSeries, ...diskWriteSeries])
  const diskIOYMax = diskIOYMaxRaw === undefined ? 1 : Math.max(diskIOYMaxRaw * 1.1, 1)

  const loadDataMax = seriesMax([...load1Series, ...loadSeries, ...load15Series])
  const loadYMax = loadDataMax === undefined ? undefined : niceMax(loadDataMax * 1.15)
  const iowaitDataMax = seriesMax([...iowaitSeries, ...diskBusySeries])
  const iowaitYMax = iowaitDataMax === undefined ? undefined : niceMax(iowaitDataMax * 1.15)

  const primaryTone = isMaintenance ? 'maintenance' : 'accent'
  const outboundTone = isMaintenance ? 'maintenance' : 'accent-2'

  const shared = {
    ...axis,
    hoveredAt,
    onHoverAtChange: setHoveredAt,
    allowSinglePoint: true,
  }

  const chartHint = (levels: string, extra = '') =>
    thresholds ? `${levels}。${extra}`.trim() : `阈值策略不可用。${extra}`.trim()

  const cpuHint = chartHint(
    thresholds ? thresholdLevelsText(thresholds.cpu, '%') : '',
    'CPU 使用率可能包含也可能不包含 I/O 等待时间，两者分开显示。',
  )
  const memHint = chartHint(
    thresholds ? thresholdLevelsText(thresholds.mem, '%') : '',
    '内存占用和交换都是 0–100%，共用一张图。警告线用内存的阈值。',
  )
  const diskHint = chartHint(
    thresholds ? thresholdLevelsText(thresholds.disk, '%') : '',
    '磁盘占用，不是 Inode，也不是磁盘繁忙。',
  )
  const inodeHint = chartHint(
    thresholds ? thresholdLevelsText(thresholds.inode, '%') : '',
    'Inode 耗尽和磁盘容量不是同一件事。',
  )
  const loadHint = thresholds
    ? `三条线是 1 / 5 / 15 分钟负载。阈值看 5 分钟：关注 ≥ ${thresholds.load5.warning}，告警 ≥ ${thresholds.load5.alert}，严重 ≥ ${thresholds.load5.critical}。无核数，不能按核归一。`
    : '三条线是 1 / 5 / 15 分钟负载。阈值策略不可用。无核数，不能按核归一。'
  const iowaitHint = chartHint(
    thresholds ? thresholdLevelsText(thresholds.iowait, '%') : '',
    'I/O 等待是 CPU 在等 I/O；磁盘繁忙是盘本身的利用率。共用按数据缩放的纵轴：繁忙远大于等待时，等待线会贴近底轴，读右上角和图例。',
  )
  const netHint = '下行与上行共用纵轴，单位为 B/s。新版按选定上联接口计数，旧版汇总所有非回环接口。口径变化或速率缺测时曲线断开，同一时间桶有两种口径时留空。'
  const diskIOHint = '磁盘读与写速率（B/s），两条都为正、共用纵轴。'

  const readout = hostChartReadout(ascending, networkSample, hoveredAt)
  const noteSample = readout.hasArchive ? networkSample : sample
  const cpuReadout = readout.value('cpu_usage_pct', cpuSeries)
  const memReadout = readout.value('mem_used_pct', memSeries)
  const swapReadout = readout.value('swap_used_pct', swapSeries)
  const diskReadout = readout.value('disk_used_pct', diskSeries)
  const inodeReadout = readout.value('inode_used_pct', inodeSeries)
  const loadReadout = readout.value('load_5', loadSeries)
  const iowaitReadout = readout.value('cpu_iowait_pct', iowaitSeries)
  const cpuUnavailable = hoveredAt == null && readout.hasCurrent && cpuReadout == null
  const iowaitUnavailable = hoveredAt == null && readout.hasCurrent && iowaitReadout == null
  const diskBusyReadout = readout.value('disk_busy_pct', diskBusySeries)
  // Unhovered network reads the displayed snapshot's raw latest sample (validity flag, agent_version scope), never a
  // bucket average: an older valid row sharing the latest bucket is history. Hover keeps reading the bucket lines.
  const netInReadout = hoveredAt ? seriesValueAt(netInSeries, hoveredAt) : networkSample ? hostNetworkRate(networkSample, 'in') : null
  const netOutReadout = hoveredAt ? seriesValueAt(netOutSeries, hoveredAt) : networkSample ? hostNetworkRate(networkSample, 'out') : null
  const hoveredNetPoint = hoveredAt ? hostPointAt(ascending, hoveredAt) : null
  const selectedValues = hoveredNetPoint?.precision_seconds ? summary.snapshots.get(hoveredNetPoint.observed_at)?.Values : undefined
  const netScope = hoveredAt
    ? hoveredNetPoint ? networkRateScope(hoveredNetPoint) : null
    : networkSample ? hostSampleNetworkRateScope(networkSample) ?? null : null
  const netScopeNote = networkScopeNote(netScope, isPresentValue(netInReadout) || isPresentValue(netOutReadout))
  const diskReadReadout = readout.value('disk_read_bytes_per_sec', diskReadSeries)
  const diskWriteReadout = readout.value('disk_write_bytes_per_sec', diskWriteSeries)

  const realtimeWaiting = timeWindow === 'realtime' && pointCount === 0
  // A window can hold buckets that are all gaps: no samples is still "no samples".
  const historyHasNoSamples =
    timeWindow !== 'realtime' &&
    (runtimeWindow !== undefined ? runtimeWindow.sample_count === 0 && !lastHostSamplePoint(ascending) : pointCount === 0)
  const showEmptyLine = !realtimeWaiting && (pointCount === 0 || (!loading && historyHasNoSamples))

  const placeholder = realtimeWaiting ? (
    <p className="monitoring-detail-chart__waiting" role="status">等待实时样本</p>
  ) : null

  const seriesLegend = (...items: Array<{ label: string; swatch: 'down' | 'up' | 'tertiary' }>) => (
    <>
      {items.map((item) => (
        <span key={item.label} className="monitoring-detail-chart__legend-item">
          <i
            className={[
              'monitoring-detail-chart__legend-swatch',
              `monitoring-detail-chart__legend-swatch--${item.swatch}`,
              isMaintenance && item.swatch !== 'tertiary' && 'monitoring-detail-chart__legend-swatch--maintenance',
            ].filter(Boolean).join(' ')}
            aria-hidden
          />
          {item.label}
        </span>
      ))}
    </>
  )

  const percentChart = (
    samples: typeof cpuSeries,
    alertFrom: number | undefined,
    ariaLabel: string,
  ) =>
    placeholder ?? (
      <MetricChart
        samples={samples}
        {...shared}
        tone={primaryTone}
        height={OBSERVATION_CHART_HEIGHT}
        paddingLeft={PLOT_GUTTER}
        yMin={0}
        yMax={100}
        {...(alertFrom !== undefined ? { alertBandFrom: alertFrom } : {})}
        formatValue={(v) => formatPercent(v)}
        formatAxisValue={(v) => formatPercent(v, 0)}
        ariaLabel={ariaLabel}
      />
    )

  return (
    <section className="monitoring-detail-section monitoring-detail-observations" aria-label="资源趋势">
      <header className="monitoring-detail-section__head monitoring-detail-observations__head">
        <h2>资源趋势</h2>
        <div className="monitoring-detail-observations__toolbar">
          {thresholds ? null : (
            <span className="monitoring-detail-observations__readout">
              阈值策略不可用{' '}
              <Button variant="ghost" size="sm" onClick={onRetryThresholds}>重试策略</Button>
            </span>
          )}
          {timeRangeControl}
        </div>
      </header>
      {timeWindow !== 'realtime' ? (
        <HostHistorySummary points={ascending} summary={summary} window={runtimeWindow}
          hoveredAt={hoveredAt} onSelect={setHoveredAt} />
      ) : null}
      {showEmptyLine ? (
        <p className="monitoring-detail-observations__empty" role="status">
          {loading ? '正在加载运行指标…' : error ? '运行指标不可用。' : '该窗口没有样本'}
        </p>
      ) : null}
      <div
        className="monitoring-detail-charts"
        data-layout={layout}
        ref={gridRef}
        role="group"
        aria-label="资源趋势"
      >
        <Plot
          variant="cpu"
          title="CPU 使用率"
          hint={cpuHint}
          tone={toneFor(cpuReadout, thresholds?.cpu)}
          current={
            <span className={`monitoring-detail-chart__value monitoring-detail-chart__value--${toneFor(cpuReadout, thresholds?.cpu)}`}>
              <MonoDigits>{formatPercent(cpuReadout)}</MonoDigits>
              {cpuUnavailable ? <span className="monitoring-detail-chart__cpu-unavailable">CPU 采样不可用</span> : null}
            </span>
          }
          notes={<Note label="被窃取">{formatPercent(hoveredAt ? selectedValues?.cpu_steal_pct : hostCPURate(noteSample, 'cpu_steal_pct'))}</Note>}
        >
          {percentChart(cpuSeries, thresholds?.cpu.warning, `CPU 使用率${availabilityLine(timeWindow, runtimeWindow)}趋势`)}
        </Plot>

        <Plot
          variant="mem"
          title="内存使用率"
          hint={memHint}
          tone={toneFor(memReadout, thresholds?.mem)}
          legend={seriesLegend({ label: '使用率', swatch: 'down' }, { label: '交换', swatch: 'up' })}
          current={
            <span className={`monitoring-detail-chart__value monitoring-detail-chart__value--${toneFor(memReadout, thresholds?.mem)}`}>
              <MonoDigits>{formatPercent(memReadout)} · {formatPercent(swapReadout)}</MonoDigits>
            </span>
          }
          notes={
            <>
              <Note label="可用">{formatBytes(hoveredAt ? selectedValues?.mem_available_bytes : noteSample?.mem_available_bytes)}</Note>
              <Note label="容量">{formatCapacityBytes(hoveredAt ? selectedValues?.mem_total_bytes : noteSample?.mem_total_bytes)}</Note>
            </>
          }
        >
          {placeholder ?? (
            <MetricChart
              samples={memSeries}
              secondarySamples={swapSeries}
              secondaryTone={outboundTone}
              {...shared}
              tone={primaryTone}
              height={OBSERVATION_CHART_HEIGHT}
              paddingLeft={PLOT_GUTTER}
              yMin={0}
              yMax={100}
              {...(thresholds ? { alertBandFrom: thresholds.mem.warning } : {})}
              formatValue={(v) => formatPercent(v)}
              formatAxisValue={(v) => formatPercent(v, 0)}
              ariaLabel={`内存使用率与交换${availabilityLine(timeWindow, runtimeWindow)}趋势`}
            />
          )}
        </Plot>

        <Plot
          variant="disk"
          title="磁盘使用率"
          hint={diskHint}
          tone={toneFor(diskReadout, thresholds?.disk)}
          current={
            <span className={`monitoring-detail-chart__value monitoring-detail-chart__value--${toneFor(diskReadout, thresholds?.disk)}`}>
              <MonoDigits>{formatPercent(diskReadout)}</MonoDigits>
            </span>
          }
          notes={<Note label="容量">{formatCapacityBytes(hoveredAt ? selectedValues?.disk_total_bytes : noteSample?.disk_total_bytes)}</Note>}
        >
          {percentChart(diskSeries, thresholds?.disk.warning, `磁盘使用率${availabilityLine(timeWindow, runtimeWindow)}趋势`)}
        </Plot>

        <Plot
          variant="inode"
          title="Inode 使用率"
          hint={inodeHint}
          tone={toneFor(inodeReadout, thresholds?.inode)}
          current={
            <span className={`monitoring-detail-chart__value monitoring-detail-chart__value--${toneFor(inodeReadout, thresholds?.inode)}`}>
              <MonoDigits>{formatPercent(inodeReadout)}</MonoDigits>
            </span>
          }
        >
          {percentChart(inodeSeries, thresholds?.inode.warning, `Inode 使用率${availabilityLine(timeWindow, runtimeWindow)}趋势`)}
        </Plot>

        <Plot
          variant="load"
          title="负载"
          hint={loadHint}
          tone={toneFor(loadReadout, thresholds?.load5)}
          legend={seriesLegend(
            { label: '5 分钟', swatch: 'down' },
            { label: '1 分钟', swatch: 'up' },
            { label: '15 分钟', swatch: 'tertiary' },
          )}
          current={
            <span className={`monitoring-detail-chart__value monitoring-detail-chart__value--${toneFor(loadReadout, thresholds?.load5)}`}>
              <MonoDigits>{formatNumber(loadReadout)}</MonoDigits>
            </span>
          }
        >
          {placeholder ?? (
            <MetricChart
              samples={loadSeries}
              secondarySamples={load1Series}
              secondaryTone={outboundTone}
              tertiarySamples={load15Series}
              tertiaryTone="muted"
              {...shared}
              tone={primaryTone}
              height={OBSERVATION_CHART_HEIGHT}
              paddingLeft={PLOT_GUTTER}
              yMin={0}
              {...(loadYMax === undefined ? {} : { yMax: loadYMax })}
              {...(thresholds && loadYMax !== undefined
                ? { thresholds: scaledThresholdLines(thresholds.load5, loadYMax) }
                : {})}
              formatValue={(v) => formatNumber(v)}
              formatAxisValue={(v) => formatNumber(v)}
              ariaLabel={`1 / 5 / 15 分钟负载${availabilityLine(timeWindow, runtimeWindow)}趋势`}
            />
          )}
        </Plot>

        <Plot
          variant="iowait"
          title="I/O 等待"
          hint={iowaitHint}
          tone={toneFor(iowaitReadout, thresholds?.iowait)}
          legend={seriesLegend({ label: '等待', swatch: 'down' }, { label: '繁忙', swatch: 'up' })}
          current={
            <span className={`monitoring-detail-chart__value monitoring-detail-chart__value--${toneFor(iowaitReadout, thresholds?.iowait)}`}>
              <MonoDigits>{formatPercent(iowaitReadout)} · {formatPercent(diskBusyReadout)}</MonoDigits>
              {iowaitUnavailable ? <span className="monitoring-detail-chart__cpu-unavailable">CPU 采样不可用</span> : null}
            </span>
          }
        >
          {placeholder ?? (
            <MetricChart
              samples={iowaitSeries}
              secondarySamples={diskBusySeries}
              secondaryTone={outboundTone}
              {...shared}
              tone={primaryTone}
              height={OBSERVATION_CHART_HEIGHT}
              paddingLeft={PLOT_GUTTER}
              yMin={0}
              {...(iowaitYMax === undefined ? {} : { yMax: iowaitYMax })}
              {...(thresholds && iowaitYMax !== undefined
                ? { thresholds: scaledThresholdLines(thresholds.iowait, iowaitYMax) }
                : {})}
              formatValue={(v) => formatPercent(v)}
              formatAxisValue={(v) => formatPercent(v, iowaitYMax !== undefined && iowaitYMax < 5 ? 1 : 0)}
              ariaLabel={`CPU I/O 等待与磁盘繁忙${availabilityLine(timeWindow, runtimeWindow)}趋势`}
            />
          )}
        </Plot>

        <Plot
          variant="network"
          title="网络"
          hint={netHint}
          legend={seriesLegend({ label: '下行', swatch: 'down' }, { label: '上行', swatch: 'up' })}
          current={
            <span className="monitoring-detail-chart__value monitoring-detail-chart__value--primary">
              <MonoDigits>↓ {formatBytesPerSecond(netInReadout)} ↑ {formatBytesPerSecond(netOutReadout)}</MonoDigits>
            </span>
          }
          notes={<Note label="口径">{netScopeNote.text}</Note>}
          notesTitle={netScopeNote.title}
        >
          {placeholder ?? (
            <MetricChart
              samples={netInSeries}
              secondarySamples={netOutSeries}
              secondaryTone={outboundTone}
              {...shared}
              tone={primaryTone}
              height={OBSERVATION_CHART_HEIGHT}
              paddingLeft={PLOT_GUTTER}
              yMin={0}
              yMax={netYMax}
              formatValue={(v) => formatBytesPerSecond(v)}
              formatAxisValue={formatCompactRateAxis}
              ariaLabel={`网络下行与上行${availabilityLine(timeWindow, runtimeWindow)}趋势`}
            />
          )}
        </Plot>

        <Plot
          variant="disk-io"
          title="磁盘读写"
          hint={diskIOHint}
          legend={seriesLegend({ label: '读', swatch: 'down' }, { label: '写', swatch: 'up' })}
          current={
            <span className="monitoring-detail-chart__value monitoring-detail-chart__value--primary">
              <MonoDigits>↓ {formatBytesPerSecond(diskReadReadout)} ↑ {formatBytesPerSecond(diskWriteReadout)}</MonoDigits>
            </span>
          }
        >
          {placeholder ?? (
            <MetricChart
              samples={diskReadSeries}
              secondarySamples={diskWriteSeries}
              secondaryTone={outboundTone}
              {...shared}
              tone={primaryTone}
              height={OBSERVATION_CHART_HEIGHT}
              paddingLeft={PLOT_GUTTER}
              yMin={0}
              yMax={diskIOYMax}
              formatValue={(v) => formatBytesPerSecond(v)}
              formatAxisValue={formatCompactRateAxis}
              ariaLabel={`磁盘读与写${availabilityLine(timeWindow, runtimeWindow)}趋势`}
            />
          )}
        </Plot>
      </div>
      <p className="monitoring-detail-observations__footer">
        {timeWindowLabel(timeWindow)}
        {timeWindow !== 'realtime' && range.start && range.end ? (
          <>
            {' · '}
            <Timestamp value={range.start} mode="absolute" />
            {' – '}
            <Timestamp value={range.end} mode="absolute" />
          </>
        ) : timeWindow !== 'realtime' && !showEmptyLine ? (
          ' · 窗口区间未知'
        ) : null}
        {hoverAt ? (
          <>
            {' · 选中 '}
            <Timestamp value={hoverAt} mode="absolute" />
          </>
        ) : liveAt ? (
          <>
            {' · 实时点 '}
            <Timestamp value={liveAt} mode="absolute" />
          </>
        ) : null}
      </p>
      {timeWindow !== 'realtime' && heartbeatHistory ? (
        <HeartbeatHistory windows={heartbeatHistory} window={runtimeWindow} timeWindow={timeWindow} />
      ) : null}
    </section>
  )
}
