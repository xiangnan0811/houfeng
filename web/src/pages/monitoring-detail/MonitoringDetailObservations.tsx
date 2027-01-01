import { visualAttrs } from '../../ui/visualAttrs'
import { memo, useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type CSSProperties, type KeyboardEvent, type MouseEvent, type ReactNode } from 'react'
import { useInRouterContext, useLocation } from 'react-router-dom'
import { Button, Modal, SegmentedControl, Timestamp } from '../../components/atoms'
import { formatCompactRateAxis, thresholdLevelsText, timeWindowLabel, toAscending, type HostMetricSeriesPoint } from '../../components/monitoring-detail/metricSeries'
import type { MetricThresholds } from '../../config/thresholds'
import { getMonitoringInstanceBaseline } from '../../lib/api'
import { capabilityFlagsForSession } from '../../lib/auth-client'
import { useAuth } from '../../lib/auth-context'
import { formatBytes } from '../../lib/format'
import type { HostSample, MonitoringRuntimeWindow, StateChangeEventRecord, TelemetryWindow } from '../../lib/types'
import { cx, Icon, Menu, MoreLink, Readout, toneOf, toneStyle, toneVar, type Tone } from '../../ui'
import { formatSampledUptime } from '../monitoring/monitoringHelpers'
import type { HeartbeatFreshness } from '../monitoring/types'
import { HeartbeatHistory } from './HeartbeatHistory'
import { HostHistorySummary } from './HostHistorySummary'
import { archiveStats, displayBucketSeconds, durationLabel, heartbeatStats, hostChartReadout } from './metricHistory'
import { withReturnVPSQuery } from './monitoringDetailHelpers'
import { hostCPURate, hostNetworkRate, hostSampleNetworkRateScope } from './runtimeObservation'
import {
  BASE_LANES,
  baselineAt,
  breach,
  breachSpan,
  cadence,
  clock,
  compactDuration,
  deltaAt,
  domainOf,
  isCoarse,
  known,
  LANES,
  linePath,
  lookbackLabel,
  nearest,
  readings,
  shortStamp,
  spell,
  spellDelta,
  stamp,
  tick,
  toneAt,
  type LaneSpec,
  type Point,
} from './trendModel'
import type { OnlineEvidenceStatus, TimeWindow } from './types'
import './trends.css'

type Props = {
  instanceId: string
  timeRangeControl?: ReactNode
  sample: HostSample | null
  networkSample: HostSample | null
  metricPoints: HostMetricSeriesPoint[]
  historyWindows?: TelemetryWindow[] | undefined
  heartbeatHistory?: TelemetryWindow[] | undefined
  events?: StateChangeEventRecord[]
  timeWindow: TimeWindow
  window?: MonitoringRuntimeWindow
  hostPeriodMs?: number | undefined
  thresholds: MetricThresholds | null
  loading: boolean
  error: string | null
  onRetryRuntimeFacts?: () => void
  onRetryThresholds: () => void
  onOpenEvents?: (() => void) | undefined
  heartbeatFreshness?: HeartbeatFreshness | undefined
  waitingForHeartbeat?: boolean | undefined
  onlineEvidenceStatus?: OnlineEvidenceStatus | undefined
  snapshotReadAt?: Date | null | undefined
  subjectBase?: string | undefined
  returnVPSId?: string | null | undefined
}

const dated = (points: readonly HostMetricSeriesPoint[]): Point[] =>
  toAscending([...points])
    .map(p => {
      const point = { ...p, t: Date.parse(p.observed_at) }
      // Empty buckets carry the time axis only, even if optional counters default to zero.
      if (p.sample_count === 0) {
        for (const lane of LANES) for (const series of lane.series) point[series.field] = null
      }
      return point
    })
    .filter(p => Number.isFinite(p.t))

function formatAxisTop(high: number, unit: LaneSpec['unit']): string {
  if (unit === 'rate') return formatCompactRateAxis(high)
  if (unit === 'psi') return `${Number(high.toFixed(2))}%`
  if (unit === 'ms' || unit === '个') return String(Number(high.toFixed(2)))
  if (unit === '%') return `${Number(high.toFixed(high < 10 ? 1 : 0))}%`
  return String(Number(high.toFixed(high < 10 ? 1 : 0)))
}

function scaleLabel(value: number, range: number, unit: LaneSpec['unit']) {
  if ((unit !== '%' && unit !== '') || range >= 0.4) return spell(value, unit)
  return `${value.toFixed(2)}${unit}`
}

function pickPoint(event: MouseEvent<HTMLDivElement>, { points, axis, trailing }: Board) {
  const r = event.currentTarget.getBoundingClientRect()
  const share = Math.max(0, Math.min(1, (event.clientX - r.left) / (r.width || 1)))
  if (!points.length || (trailing != null && share * 100 > trailing + 1)) return null
  return nearest(points, axis.start + share * (axis.end - axis.start))
}

function PointTip({ board, index, lane, baseline, active, combined = false }: {
  board: Board; index: number; lane: LaneSpec; baseline: boolean; active: boolean; combined?: boolean
}) {
  const { axis, points, baselines, domains } = board
  const p = points[index]!
  const x = Math.max(0, Math.min(100, (p.t - axis.start) / (axis.end - axis.start || 1) * 100))
  const [low, high] = domains.get(lane.key)!
  const value = p[lane.series[0]!.field]
  const y = known(value) ? Math.max(0, Math.min(100, 100 - (value - low) / (high - low) * 100)) : 50
  const tip = useRef<HTMLSpanElement>(null)
  const [position, setPosition] = useState({ left: 0, top: 0, split: -1 })
  useLayoutEffect(() => {
    const el = tip.current
    if (!combined || !el) return
    const plot = el.parentElement!
    const frame = el.closest('.modal-body, .tb')!
    const scrollport = frame.closest('.hf-scroll')
    const place = () => {
      const rect = plot.getBoundingClientRect()
      const bounds = frame.getBoundingClientRect()
      const { width, height } = el.getBoundingClientRect()
      const px = rect.width * x / 100
      const py = rect.height * y / 100
      const minX = bounds.left - rect.left + 4
      const maxX = bounds.right - rect.left - width - 4
      const minY = Math.max(bounds.top, scrollport?.getBoundingClientRect().top ?? 0) - rect.top + 4
      const maxY = Math.min(bounds.bottom, window.innerHeight) - rect.top - height - 4
      // Keep the cursor clear horizontally, or move above/below the dot on narrow plots.
      const right = px + 10
      const leftSide = px - width - 10
      const fits = right <= maxX || leftSide >= minX
      const left = !fits ? Math.max(minX, Math.min(maxX, px - width / 2))
        : right > maxX || (x > 50 && leftSide >= minX) ? leftSide : right
      const preferred = fits ? py - height / 2 : py + 10 <= maxY ? py + 10 : py - height - 10
      // Keep the overlay inside the plot when there is room beside the cursor.
      const plotTop = Math.max(minY, 0)
      const plotBottom = Math.min(maxY, rect.height - height)
      let top = fits && plotBottom >= plotTop
        ? Math.max(plotTop, Math.min(plotBottom, preferred))
        : Math.max(minY, Math.min(maxY, preferred))
      let split = -1
      if (!fits && py + 10 > maxY && py - height - 10 < minY) {
        // Keep the plot stationary under a finger. Open a gap between rows
        // around the dot when neither side fits the entire panel.
        const rows = el.children
        const center = (minY + maxY) / 2 - 10
        let nearestDistance = Infinity
        for (let i = 1; i < rows.length; i++) {
          const boundary = (rows[i] as HTMLElement).offsetTop + el.clientTop
          const candidate = py - boundary - 10
          const distance = Math.abs(candidate - center)
          if (distance < nearestDistance) {
            nearestDistance = distance
            split = i - 1
            top = candidate
          }
        }
      }
      setPosition(old => old.left === left && old.top === top && old.split === split ? old : { left, top, split })
    }
    place()
    const resize = typeof ResizeObserver !== 'undefined' ? new ResizeObserver(place) : null
    resize?.observe(el)
    resize?.observe(plot)
    window.addEventListener('scroll', place, true)
    window.addEventListener('resize', place)
    return () => {
      resize?.disconnect()
      window.removeEventListener('scroll', place, true)
      window.removeEventListener('resize', place)
    }
  }, [combined, x, y])
  const time = active && <time dateTime={p.observed_at}>{shortStamp(p.t)}{!axis.bucketMs && `:${String(new Date(p.t).getSeconds()).padStart(2, '0')}`}{!p.sample_count && ' 缺测'}</time>
  const base = baseline && <b>基线 {spell(baselines.get(lane.key)?.[index], lane.unit)}</b>
  if (combined) return (
    <span ref={tip} className={cx('tb-tip tb-tip-all', x > 50 && 'is-left', position.split >= 0 && 'is-split')} aria-hidden="true" {...visualAttrs({ left: position.left, top: position.top })}>
      <span className="tb-tip-head">{time}{base}</span>
      {board.lanes.map((resource, i) => (
        <span key={resource.key} data-resource={resource.key} className={cx('tb-tip-row', resource === lane && 'is-active', i === position.split && 'is-after-dot')}>
          <strong>{resource.shortTitle}</strong>
          {resource.series.map(s => <span key={s.field} data-field={s.field}>{resource.series.length > 1 && `${s.label} `}{spell(p[s.field], resource.unit)}</span>)}
        </span>
      ))}
    </span>
  )
  return (
    <span className={cx('tb-tip tb-tip-lane', x > 50 && 'is-left')} aria-hidden="true" {...visualAttrs({ left: `${x}%`, top: '50%' })}>
      {time}
      {lane.series.map(s => <span key={s.field}>{s.label} {spell(p[s.field], lane.unit)}</span>)}
      {base}
    </span>
  )
}

/** Matches Date local wall clock used by clock/shortStamp/stamp/tick in any browser timezone. */
function tzOffsetLabel(t: number): string {
  const offsetMin = -new Date(t).getTimezoneOffset()
  if (offsetMin === 0) return 'UTC'
  const sign = offsetMin > 0 ? '+' : '−'
  const abs = Math.abs(offsetMin)
  const h = Math.floor(abs / 60)
  const m = abs % 60
  return m === 0 ? `UTC${sign}${h}` : `UTC${sign}${h}:${String(m).padStart(2, '0')}`
}

function heartbeatFooterLabel(
  freshness: HeartbeatFreshness | undefined,
  snapshotReadAt: Date | null | undefined,
  waiting: boolean | undefined,
  onlineEvidenceStatus: OnlineEvidenceStatus | undefined,
) {
  if (!freshness) return null
  if (freshness.kind === 'missing') {
    return <span className="tb-beat">{waiting ? '等待心跳' : '未收到心跳'}</span>
  }
  if (freshness.kind === 'invalid') {
    return <span className="tb-beat is-stale">心跳时间无效</span>
  }
  const stale = !waiting && freshness.kind === 'stale'
  return (
    <span className={cx('tb-beat', stale && 'is-stale')}>
      <Icon name="activity" size={12} />
      <span>{waiting ? '上次心跳' : '心跳'}</span>
      {snapshotReadAt ? (
        <Timestamp value={freshness.at} mode="relative" now={snapshotReadAt} />
      ) : (
        <Timestamp value={freshness.at} mode="absolute" />
      )}
      {freshness.kind === 'policy-unavailable' ? ' · 策略不可用' : null}
      {onlineEvidenceStatus && onlineEvidenceStatus !== 'current' ? ' · 待确认' : null}
    </span>
  )
}

function ActivityMoreLink({ subjectBase, returnVPSId }: { subjectBase: string; returnVPSId: string | null | undefined }) {
  const location = useLocation()
  return (
    <div className="tb-read__foot">
      <MoreLink to={withReturnVPSQuery(`${subjectBase}/activity`, returnVPSId)} state={location.state}>
        查看关联活动
      </MoreLink>
    </div>
  )
}

export function MonitoringDetailObservations({
  instanceId,
  timeRangeControl,
  sample,
  networkSample,
  metricPoints,
  historyWindows,
  heartbeatHistory,
  events = [],
  timeWindow,
  window: range,
  hostPeriodMs,
  thresholds,
  loading,
  error,
  onRetryRuntimeFacts,
  onRetryThresholds,
  onOpenEvents,
  heartbeatFreshness,
  waitingForHeartbeat,
  onlineEvidenceStatus,
  snapshotReadAt,
  subjectBase,
  returnVPSId,
}: Props) {
  const inRouter = useInRouterContext()
  const auth = useAuth()
  const { records } = capabilityFlagsForSession(auth)

  const points = useMemo(() => dated(metricPoints), [metricPoints])
  const readout = useMemo(() => hostChartReadout(points, networkSample, null), [points, networkSample])
  const lanes = useMemo(() => {
    const hasIO = (p: HostMetricSeriesPoint | HostSample) => known(p.disk_await_ms) || known(p.disk_queue_depth)
      || known(p.io_psi_some_pct) || known(p.io_psi_full_pct)
    return (readout.hasArchive && networkSample && hasIO(networkSample)) || points.some(hasIO) ? LANES : BASE_LANES
  }, [points, networkSample, readout.hasArchive])
  const summary = useMemo(() => archiveStats(historyWindows), [historyWindows])
  const beats = useMemo(() => (heartbeatHistory?.length ? heartbeatStats(heartbeatHistory, range) : null), [heartbeatHistory, range])
  const [hover, setHover] = useState<number | null>(null)
  const [activeLane, setActiveLane] = useState('cpu')
  const boardRef = useRef<HTMLDivElement>(null)
  const [combined, setCombined] = useState(false)
  const [scale, setScale] = useState<'full' | 'local'>('full')
  const [pinned, setPinned] = useState<Point | null>(null)
  const [focus, setFocus] = useState<string | null>(null)
  const [tall, setTall] = useState(false)
  const [baseline, setBaseline] = useState(false)
  const [baselineFetch, setBaselineFetch] = useState<{ instanceId: string; status: 'idle' | 'loading' | 'loaded' | 'error'; points: Point[] }>({
    instanceId,
    status: 'idle',
    points: [],
  })
  const [baselineRetryKey, setBaselineRetryKey] = useState(0)
  const [dialog, setDialog] = useState<'stats' | 'read' | LaneSpec | null>(null)
  const [previous, setPrevious] = useState({ instanceId, timeWindow, lanes })

  if (previous.lanes !== lanes || previous.timeWindow !== timeWindow || previous.instanceId !== instanceId) {
    setPrevious({ instanceId, timeWindow, lanes })
    // A rolling realtime window can lose its last I/O observation.
    if (dialog && typeof dialog === 'object' && !lanes.includes(dialog)) setDialog(null)
    if (focus && !lanes.some(lane => lane.key === focus)) setFocus(null)
    if (!lanes.some(lane => lane.key === activeLane)) setActiveLane('cpu')
  }
  if (previous.timeWindow !== timeWindow || previous.instanceId !== instanceId) {
    setActiveLane('cpu')
    setHover(null)
    setPinned(null)
  }

  const reusesCurrentWindowForBaseline = timeWindow === '30d'
  const baselineForInstance = baselineFetch.instanceId === instanceId ? baselineFetch : null
  const baselineStatus = reusesCurrentWindowForBaseline
    ? (loading ? 'loading' : error ? 'error' : 'loaded')
    : (baselineForInstance?.status ?? 'idle')
  const history = reusesCurrentWindowForBaseline
    ? (baselineStatus === 'loaded' ? points : null)
    : (baselineForInstance?.status === 'loaded' ? baselineForInstance.points : null)

  // The 30d view already has the same points as the baseline projection.
  const needsBaselineFetch = baseline && !reusesCurrentWindowForBaseline && Boolean(instanceId) && baselineStatus !== 'loaded'
  useEffect(() => {
    if (!needsBaselineFetch) return
    const controller = new AbortController()
    const { signal } = controller
    getMonitoringInstanceBaseline(instanceId, signal).then(
      facts => {
        if (!signal.aborted) setBaselineFetch({ instanceId, status: 'loaded', points: dated(facts.host_metric_points) })
      },
      () => {
        if (!signal.aborted) setBaselineFetch({ instanceId, status: 'error', points: [] })
      },
    )
    return () => controller.abort()
  }, [needsBaselineFetch, instanceId, baselineRetryKey])

  const baselines = useMemo(() => {
    const curves = new Map<string, (number | null)[]>()
    if (baseline && history?.length) {
      for (const lane of lanes) {
        const field = lane.series[0]!.field
        const values = points.map(p => p.sample_count && known(p[field]) ? baselineAt(history, p.t, field) : null)
        if (values.some(known)) curves.set(lane.key, values)
      }
    }
    return curves
  }, [baseline, history, points, lanes])
  const domains = useMemo(() => new Map(lanes.map(lane => [lane.key, domainOf(points, lane, scale === 'local', baselines.get(lane.key))])), [points, scale, baselines, lanes])
  const readAt = snapshotReadAt?.getTime()
  const bucket = displayBucketSeconds(range)

  const axis = useMemo(() => {
    const first = points[0]?.t ?? 0
    const last = points.at(-1)?.t ?? 0
    const start = range && timeWindow !== 'realtime' ? Date.parse(range.available_started_at ?? range.started_at) : first
    // The axis always runs to the moment of reading, so a silent host shows its silence.
    const end = timeWindow === 'realtime' ? readAt ?? last : range ? Date.parse(range.ended_at) : last
    const resolvedStart = Number.isFinite(start) ? Math.min(start, first || start) : first
    const resolvedEnd = Math.max(Number.isFinite(end) ? end : last, last)
    // Archive snapshots can be much denser than the recent bucket averages.
    // Only realtime has an unbucketed sampling cadence.
    const bucketMs = timeWindow !== 'realtime' && bucket > 0 ? bucket * 1000 : 0
    const period = bucketMs || cadence(points, hostPeriodMs)
    return { start: resolvedStart, end: resolvedEnd, period, bucketMs }
  }, [points, range, timeWindow, readAt, bucket, hostPeriodMs])

  const span = axis.end - axis.start || 1
  const x = (t: number) => Math.max(0, Math.min(100, ((t - axis.start) / span) * 100))

  const at = useMemo(() => {
    if (!pinned || !points.length) return hover
    // A raw bucket can start at the same instant as an archived snapshot.
    const first = nearest(points, pinned.t)
    for (let i = first; i < points.length && points[i]!.t === pinned.t; i++) {
      const p = points[i]!
      if (p === pinned || (p.observed_at === pinned.observed_at && !!p.precision_seconds === !!pinned.precision_seconds)) return i
    }
    return first
  }, [points, pinned, hover])
  const row = at != null ? points[at] ?? null : null
  const lost = !waitingForHeartbeat && heartbeatFreshness?.kind === 'stale'
  const latestIndex = useMemo(() => points.findLastIndex(p => p.sample_count > 0), [points])
  const latest = points[latestIndex] ?? null
  const silence = latest ? axis.end - latest.t : 0
  // One missed 5 s sample is jitter, not a gap worth drawing.
  const trailing = latest && Number.isFinite(axis.period) && silence > Math.max(axis.period * 1.8, 60_000) ? x(latest.t) : null
  // A breach is only "still running" while readings still arrive.
  const alert = useMemo(() => (lost ? null : breach(points, thresholds, axis)), [points, thresholds, lost, axis])
  const alertSpan = alert && (readout.hasArchive ? `最近 ${alert.count} 个显示点超限` : breachSpan(alert.count, alert.durationMs, axis.period))
  const coarse = isCoarse(axis.period)
  const moment = (t: number) => (span <= 86_400_000 * 1.5 ? clock(t) : shortStamp(t))
  const hasRaw = points.some(p => p.sample_count > 0 && !p.precision_seconds)
  const isBucketedSeries = timeWindow !== 'realtime' && hasRaw && !readout.hasArchive
  const lastAt = networkSample ? Date.parse(networkSample.observed_at) : latest?.t ?? null
  const noteSample = readout.hasArchive ? networkSample : sample

  const now = (field: LaneSpec['series'][number]['field']): number | null => {
    if (field === 'net_in_bytes_per_sec') return networkSample ? hostNetworkRate(networkSample, 'in') : null
    if (field === 'net_out_bytes_per_sec') return networkSample ? hostNetworkRate(networkSample, 'out') : null
    if (field === 'cpu_usage_pct' || field === 'cpu_iowait_pct') return readout.value(field, [])
    const own = networkSample?.[field as keyof HostSample]
    return readout.hasArchive
      ? known(own as number) ? (own as number) : null
      : (latest?.[field] as number | null) ?? null
  }
  const value = (field: LaneSpec['series'][number]['field']) => (row ? row[field] ?? null : now(field))
  const selectedSnapshot = row?.precision_seconds ? summary.snapshots.get(row.observed_at) : undefined
  const extra = selectedSnapshot?.Values
  const pick = <K extends keyof HostSample>(key: K) => (row ? extra?.[key as string] : (noteSample?.[key] as number | undefined)) ?? null
  const cpuUnavailable = !row && readout.hasCurrent && now('cpu_usage_pct') == null
  const iowaitUnavailable = !row && readout.hasCurrent && now('cpu_iowait_pct') == null
  // Show steal only from genuine sampled observations (archived real snapshots or the window's own raw host sample).
  const archivedSteal = known(extra?.cpu_steal_pct) && extra.cpu_steal_pct >= 0 && extra.cpu_steal_pct <= 100
    ? extra.cpu_steal_pct
    : null
  const steal = row
    ? archivedSteal
    : cpuUnavailable
      ? null
      : hostCPURate(networkSample, 'cpu_steal_pct')
  const scope = row ? row.network_rate_scope ?? null : networkSample ? hostSampleNetworkRateScope(networkSample) ?? null : null
  const hasNetRate = known(value('net_in_bytes_per_sec')) || known(value('net_out_bytes_per_sec'))
  const netScopeText = scope === 'uplink'
    ? '出口网卡'
    : scope === 'legacy'
      ? '旧版汇总'
      : hasNetRate
        ? '未知'
        : null
  const capacity = pick('disk_total_bytes')
  const diskTotal = known(capacity) && capacity > 0 ? capacity : null
  const diskPct = value('disk_used_pct')
  const diskAvail = known(diskTotal) && known(diskPct) ? Math.max(0, diskTotal * (1 - diskPct / 100)) : null

  const notes: Record<string, string | null> = {
    cpu: cpuUnavailable ? 'CPU 采样不可用' : known(steal) ? `窃取 ${steal.toFixed(1)}%` : null,
    mem: known(pick('mem_available_bytes')) ? `可用 ${formatBytes(pick('mem_available_bytes'))}` : null,
    disk: known(diskAvail) && known(diskTotal) ? `可用 ${formatBytes(diskAvail)} / ${formatBytes(diskTotal)}` : known(diskTotal) ? `共 ${formatBytes(diskTotal)}` : null,
    inode: '根分区 /',
    await: '读写请求平均耗时',
    queue: '平均在途请求数',
    psi: '主线 some · avg10',
    iowait: iowaitUnavailable ? 'CPU 采样不可用' : null,
  }

  const pin = (index: number) => {
    const p = points[Math.max(0, Math.min(points.length - 1, index))]
    if (p) {
      setPinned(p)
      setHover(null)
    }
  }
  const release = () => {
    setPinned(null)
    setHover(null)
  }

  const keys = (event: KeyboardEvent, lane: LaneSpec) => {
    if (!points.length) return
    const from = at ?? points.length - 1
    const step = Math.max(1, Math.round(points.length / 20))
    const next = {
      ArrowLeft: from - 1,
      ArrowRight: from + 1,
      PageDown: from - step,
      PageUp: from + step,
      Home: 0,
      End: points.length - 1,
    }[event.key]
    if (event.key === 'Escape' && pinned != null) {
      event.preventDefault()
      return release()
    }
    if (next === undefined) return
    event.preventDefault()
    setActiveLane(lane.key)
    pin(next)
  }

  const ticks = Array.from({ length: 7 }, (_, i) => axis.start + (span * i) / 6)
  const marks = useMemo(
    () => events.map(e => ({ ...e, t: Date.parse(e.created_at) })).filter(e => Number.isFinite(e.t) && e.t >= axis.start && e.t <= axis.end),
    [events, axis.start, axis.end],
  )
  const empty = latest === null
  useEffect(() => {
    const el = boardRef.current
    if (!el || typeof IntersectionObserver === 'undefined') return
    let clipped = false
    const update = () => setCombined(clipped || el.clientWidth < 900)
    const observer = new IntersectionObserver(([entry]) => {
      clipped = !!entry && entry.intersectionRatio < 0.999
      update()
    }, { threshold: [0, 0.999, 1] })
    const resize = new ResizeObserver(update)
    observer.observe(el)
    resize.observe(el)
    return () => { observer.disconnect(); resize.disconnect() }
  }, [empty])
  const archive = [...new Set([...summary.spans, ...points.map(p => p.precision_seconds ?? 0).filter(Boolean)])].sort((a, b) => a - b)
  const rowSourceTag = row
    ? !row.sample_count
      ? '缺测'
      : row.precision_seconds
        ? [
            `实采 · ${durationLabel(row.precision_seconds)}归档`,
            selectedSnapshot && summary.eventTimes.has(selectedSnapshot.At) ? '事件' : null,
            selectedSnapshot?.Backfilled ? '回填' : null,
            selectedSnapshot?.Maintenance ? '维护' : null,
          ].filter(Boolean).join(' · ')
        : timeWindow !== 'realtime'
          ? '桶均值'
          : '实采'
    : null
  const restingLabel = isBucketedSeries && !readout.hasArchive
    ? (lost ? '末桶均值' : '最近桶均值')
    : (lost ? '末次采样' : '最新')
  const peakWord = isBucketedSeries ? '最高桶均值' : '峰值'

  const alertTone = alert && thresholds ? toneAt(points.at(-1)![alert.lane.series[0]!.field], thresholds[alert.lane.threshold!]) : 'alert'
  const board: Board = {
    lanes,
    latestIndex: latestIndex < 0 ? null : latestIndex,
    points,
    axis,
    thresholds,
    trailing,
    alertFrom: alert ? points[alert.from]!.t : null,
    alertLaneKey: alert?.lane.key ?? null,
    alertTone,
    baselines,
    domains,
  }

  const activeTime = row?.t ?? latest?.t ?? 0
  const showShortAxisTime = span <= 86_400_000 * 1.5
  const sameDayRange =
    new Date(axis.start).toDateString() === new Date(axis.end).toDateString()
  const startTz = tzOffsetLabel(axis.start)
  const endTz = tzOffsetLabel(axis.end)
  const rangeLabel = startTz !== endTz
    ? `${shortStamp(axis.start)} ${startTz} – ${shortStamp(axis.end)} ${endTz}`
    : sameDayRange
      ? `${shortStamp(axis.start)} – ${clock(axis.end)} ${endTz}`
      : `${shortStamp(axis.start)} – ${shortStamp(axis.end)} ${endTz}`
  const cursorX = row ? x(row.t) : null
  const scaleControl = (
    <SegmentedControl
      label="纵轴范围"
      value={scale}
      onChange={setScale}
      items={[
        { value: 'full', label: '完整刻度' },
        { value: 'local', label: '局部刻度' },
      ]}
    />
  )
  const baselineNote = (lane?: LaneSpec) => baseline && (
    <div className="tb-baseline-note" role="status">
      {baselineStatus === 'error' ? (
        <>
          七日基线读取失败{' '}
          <button type="button" className="btn-text tb-foot__link" onClick={reusesCurrentWindowForBaseline ? onRetryRuntimeFacts : () => {
            setBaselineFetch({ instanceId, status: 'loading', points: [] })
            setBaselineRetryKey(k => k + 1)
          }}>重试</button>
        </>
      ) : !history ? '读取基线…' : !history.some(p => p.sample_count > 0 && (!lane || known(p[lane.series[0]!.field]))) ? '无七日基线数据' : (
        <>
          {(lane ? baselines.has(lane.key) : baselines.size > 0)
            ? '虚线为前七天同期中位数，仅对照主线。有效样本不足四天的时刻留空。'
            : '同期样本不足，前七天至少四天有有效读数才能绘制基线。'}
          {timeWindow === '90d' || timeWindow === '1y' || timeWindow === 'all' ? ' 基线仅使用最近 30 天的历史。' : null}
        </>
      )}
    </div>
  )

  return (
    <section className={cx('hf-panel is-flush tb', lost && 'is-lost')} aria-label="资源趋势">
      <header className="tb-head">
        <h2>资源趋势</h2>
        <button
          type="button"
          className={cx('tb-stamp', pinned != null && 'is-pinned', row && pinned == null && 'is-hover', !row && lost && 'is-lost')}
          disabled={pinned == null}
          onClick={release}
          title={pinned == null ? '移动指针同步读数，点按锁定时刻' : '取消锁定，回到最新'}
        >
          {row
            ? `${pinned != null ? '已锁定 ' : ''}${moment(row.t)}${rowSourceTag ? ` · ${rowSourceTag}` : ''}`
            : lastAt != null
              ? `${restingLabel} ${moment(lastAt)}`
              : '等待数据'}
          {pinned != null ? <Icon name="x" size={11} /> : null}
        </button>

        {alert && pinned == null ? (
          <span className="tb-breach" data-tone={alertTone}>
            <button
              type="button"
              onClick={() => pin(alert.from)}
              title={`定位起点 ${stamp(points[alert.from]!.t)}（${alert.lane.title} 超过 ${alert.limit}${alert.lane.unit}）`}
            >
              {alert.whole && !readout.hasArchive ? '整个窗口超限' : `${alert.count > 1 && axis.period < 60_000 ? `${moment(points[alert.from]!.t)} 起` : ''}${alertSpan}`}
            </button>
            <button
              type="button"
              onClick={() => pin(alert.peak)}
              title={`定位${peakWord} ${stamp(points[alert.peak]!.t)}`}
            >
              {peakWord} {spell(points[alert.peak]![alert.lane.series[0]!.field], alert.lane.unit)}
            </button>
          </span>
        ) : null}

        <span className="hf-spring" />

        {thresholds ? null : (
          <span className="hf-note tb-thresh-warn">
            阈值不可用 <Button variant="ghost" size="sm" onClick={onRetryThresholds}>重试策略</Button>
          </span>
        )}

        {timeRangeControl}
        {scaleControl}

        <button
          type="button"
          className="tb-toggle"
          aria-pressed={baseline}
          onClick={() => setBaseline(v => !v)}
          title="叠加前七天同一时刻中位数虚线"
        >
          七日基线
        </button>

        <Menu
          ariaLabel="趋势选项"
          icon="more"
          variant="ghost"
          size="sm"
          caret={false}
          groups={[
            {
              items: [
                { label: '对照七日同期', checked: baseline, onSelect: () => setBaseline(v => !v) },
                { label: '全部加高', checked: tall, onSelect: () => setTall(v => !v) },
              ],
            },
            {
              items: [
                { label: '解读选中时刻', icon: 'list', onSelect: () => setDialog('read') },
                timeWindow !== 'realtime' && { label: '归档与心跳统计', icon: 'history', onSelect: () => setDialog('stats') },
              ],
            },
          ]}
        />
      </header>
      {baselineNote()}

      {empty ? (
        <div className="tb-empty" role="status">
          <div>
            <span>{timeWindow === 'realtime' ? '等待实时样本' : loading ? '正在加载运行指标…' : error ? '运行指标不可用' : '该窗口没有样本'}</span>
            {timeWindow !== 'realtime' && networkSample ? (
              <div className="hf-note">
                最新网络 · <time dateTime={networkSample.observed_at}>{stamp(Date.parse(networkSample.observed_at))}</time> · 下行 {spell(now('net_in_bytes_per_sec'), 'rate')} · 上行 {spell(now('net_out_bytes_per_sec'), 'rate')}
                {netScopeText ? ` · 口径 ${netScopeText}` : null}
              </div>
            ) : null}
          </div>
        </div>
      ) : (
        <div
          ref={boardRef}
          className={cx('tb-board', lanes === LANES && 'has-io', beats && 'has-beats', tall && 'is-tall', focus && 'has-focus', loading && 'is-loading')}
        >
          <div className="tb-axis">
            <div className="tb-axis__tools">
              <button
                type="button"
                className="tb-axis__btn"
                aria-pressed={tall}
                onClick={() => setTall(v => !v)}
                title={tall ? '恢复默认高度' : '加高全部曲线以便细看波动'}
              >
                <Icon name="expand" size={11} />
                {tall ? '适应窗口' : '全部加高'}
              </button>
              <button
                type="button"
                className="tb-axis__btn"
                onClick={() => setDialog('read')}
                title="对照近期变化、窗口峰值与七日同期中位数"
              >
                趋势解读
              </button>
            </div>
            <span />
            <div className="tb-axis__track">
              {ticks.map((t, i) => {
                const pos = (i * 100) / 6
                const dimmed = cursorX != null ? !combined && Math.abs(pos - cursorX) < 7 : trailing != null && trailing < 90 && pos > trailing - 4 && pos < 100
                return (
                  <time key={i} className={dimmed ? 'is-dim' : undefined} {...visualAttrs({ left: `${pos}%` })}>
                    {tick(t, span)}
                  </time>
                )
              })}
              {marks.map((e, i) => (
                <button
                  key={e.event_id ?? i}
                  type="button"
                  className="tb-mark"
                  {...visualAttrs(toneStyle(e.event_type === 'incident_recovered' ? 'ok' : e.severity ? toneOf(e.severity) : 'maintenance', { left: `${x(e.t)}%` }))}
                  title={`${stamp(e.t)}，${e.summary}`}
                  aria-label={`定位 ${stamp(e.t)}，${e.summary}`}
                  onClick={() => pin(nearest(points, e.t))}
                />
              ))}
              {trailing != null && trailing < 90 && !row ? (
                <span className="tb-silence" {...visualAttrs({ left: `${trailing}%` })} title={`${stamp(latest!.t)} 之后没有样本`}>
                  <span>{compactDuration(silence)}无样本</span>
                </span>
              ) : null}
              {!combined && row && cursorX != null ? (
                <b className={cx(cursorX < 25 && 'is-start', cursorX > 75 && 'is-end')} {...visualAttrs({ left: `${cursorX}%` })}>
                  {showShortAxisTime ? clock(row.t) : shortStamp(row.t)}
                </b>
              ) : null}
            </div>
          </div>

          {lanes.map(lane => {
            const leadField = lane.series[0]!.field
            const lead = value(leadField)
            const t = lane.threshold ? thresholds?.[lane.threshold] : undefined
            const tone = toneAt(lead, t)
            const [n, unit] = readings(lead, lane.unit)
            const [low, high] = domains.get(lane.key)!
            const rangeY = high - low || 1
            const isFocused = focus === lane.key
            const isBreachedLane = alert?.lane.key === lane.key

            const cy = known(lead) && row ? Math.max(0, Math.min(100, 100 - ((lead - low) / rangeY) * 100)) : null
            const latestVal = latest ? latest[leadField] : null
            const endY = !row && latest && known(latestVal) ? Math.max(0, Math.min(100, 100 - ((latestVal - low) / rangeY) * 100)) : null
            const endX = !row && latest ? x(latest.t) : null
            const endTone = toneAt(latestVal, t)

            const onsetPoint = isBreachedLane && alert ? points[alert.from] : null
            const onsetVal = onsetPoint ? onsetPoint[leadField] : null
            const rawOnsetX = onsetPoint ? x(onsetPoint.t) : null
            const hasNearbyEventMark = rawOnsetX != null && marks.some(m => Math.abs(x(m.t) - rawOnsetX) < 3)
            const onsetX = rawOnsetX != null && !hasNearbyEventMark ? rawOnsetX : null
            const onsetY = onsetPoint && known(onsetVal) ? Math.max(0, Math.min(100, 100 - ((onsetVal - low) / rangeY) * 100)) : null

            const side = [
              ...lane.series.slice(1).map((s, i) => ({ text: `${s.label} ${spell(value(s.field), lane.unit)}`, dash: i + 1 })),
              ...(notes[lane.key] ? [{ text: notes[lane.key]!, dash: 0 }] : []),
              ...(lane.key === 'net' && netScopeText ? [{ text: `口径 ${netScopeText}`, dash: 0 }] : []),
            ]

            return (
              <div
                key={lane.key}
                className={cx('tb-lane', isFocused && 'is-focus', isBreachedLane && 'is-hot')}
                {...visualAttrs({ '--ink': lane.color } as CSSProperties)}
                data-lane={lane.key}
              >
                <div className="tb-key">
                  <button
                    type="button"
                    className="tb-name"
                    aria-pressed={isFocused}
                    title={isFocused ? '恢复默认高度' : '单行聚焦展开'}
                    onClick={() => setFocus(isFocused ? null : lane.key)}
                  >
                    {lane.title}
                  </button>
                  <button
                    type="button"
                    className="tb-zoom"
                    aria-label={`放大 ${lane.title}`}
                    title={`放大 ${lane.title}（完整 / 局部刻度）`}
                    onClick={() => setDialog(lane)}
                  >
                    <Icon name="expand" size={12} />
                  </button>
                  <Readout size="s" value={n} unit={unit} tone={tone === 'ok' || (lost && !row) ? undefined : tone} />
                  <small
                    title={
                      lane.key === 'net' && scope
                        ? scope === 'uplink'
                          ? '统计 Agent 选定的一个上联接口'
                          : '旧版 Agent 汇总所有非回环接口，包括容器接口'
                        : undefined
                    }
                  >
                    {side.map(s => (
                      <span key={s.text}>
                        {s.dash ? <i className={`is-${s.dash}`} /> : null}
                        {s.text}
                      </span>
                    ))}
                  </small>
                </div>

                <div className="tb-scale" aria-hidden="true">
                  <span>{scale === 'local' && lane.unit !== 'rate' ? scaleLabel(high, high - low, lane.unit) : formatAxisTop(high, lane.unit)}</span>
                  {isFocused ? <span className="tb-scale__mid">{lane.unit === 'rate' ? formatCompactRateAxis((high + low) / 2) : scaleLabel((high + low) / 2, high - low, lane.unit)}</span> : null}
                  <span>{scale === 'full' ? '0' : lane.unit === 'rate' ? formatCompactRateAxis(low) : scaleLabel(low, high - low, lane.unit)}</span>
                </div>

                {/* a11y-allow-nonsemantic-click: keyboard-complete-row */}
                <div
                  className="tb-plot"
                  role="slider"
                  tabIndex={0}
                  aria-label={lane.title}
                  aria-valuemin={0}
                  aria-valuemax={Math.max(0, points.length - 1)}
                  aria-valuenow={at ?? Math.max(0, points.length - 1)}
                  aria-valuetext={`${row ? stamp(row.t) : restingLabel}，${lane.series.map(s => `${s.label} ${spell(value(s.field), lane.unit)}`).join('，')}${baseline && at != null ? `，基线 ${spell(baselines.get(lane.key)?.[at], lane.unit)}` : ''}`}
                  onKeyDown={event => keys(event, lane)}
                  onPointerMove={event => {
                    if (event.pointerType === 'touch' || pinned != null) return
                    setActiveLane(lane.key)
                    setHover(pickPoint(event, board))
                  }}
                  onPointerLeave={() => setHover(null)}
                  onClick={event => {
                    const i = pickPoint(event, board)
                    if (i == null || (pinned && points[i]!.t === row?.t && activeLane === lane.key)) return release()
                    setActiveLane(lane.key)
                    pin(i)
                  }}
                >
                  <LanePlot lane={lane} {...board} />
                  {row && at != null && !dialog && (!combined || activeLane === lane.key) ? (
                    <PointTip board={board} index={at} lane={lane} baseline={baseline} active={activeLane === lane.key} combined={combined} />
                  ) : null}
                  {onsetX != null && onsetY != null ? (
                    <span
                      className="tb-onset-dot"
                      {...visualAttrs({ left: `${onsetX}%`, top: `${onsetY}%`, ...toneStyle(alertTone) })}
                      aria-hidden="true"
                    />
                  ) : null}
                  {endX != null && endY != null ? (
                    <span
                      className="tb-end-dot"
                      {...visualAttrs({
                        left: `${endX}%`,
                        top: `${endY}%`,
                        ...(lost ? {} : { background: endTone === 'ok' ? 'var(--ink)' : toneVar(endTone) }),
                      })}
                      aria-hidden="true"
                    />
                  ) : null}
                  {row ? (
                    <i className="tb-cursor" {...visualAttrs({ left: `${x(row.t)}%` })}>
                      {cy != null ? (
                        <em {...visualAttrs({ top: `${cy}%`, background: tone === 'ok' ? 'var(--ink)' : toneVar(tone) })} />
                      ) : null}
                    </i>
                  ) : null}
                </div>
              </div>
            )
          })}

          {beats ? (
            <div className="tb-lane tb-beats">
              <div className="tb-key">
                <button type="button" className="tb-name" onClick={() => setDialog('stats')}>心跳</button>
                <small>
                  <span>{beats.gaps ? `缺口 ${beats.gaps} 次，最长 ${durationLabel(Math.round(beats.maxGap / 1000))}` : `连续，共 ${beats.live} 次`}</span>
                </small>
              </div>
              <div className="tb-scale" />
              <div className="tb-pulse" role="img" aria-label={`心跳：实时 ${beats.live} 次，缺口 ${beats.gaps} 次`}>
                <Pulse windows={heartbeatHistory!} x={x} />
              </div>
            </div>
          ) : null}
        </div>
      )}

      <footer className="tb-foot">
        {heartbeatFooterLabel(heartbeatFreshness, snapshotReadAt, waitingForHeartbeat, onlineEvidenceStatus)}
        {!empty && lanes === BASE_LANES ? <span>本窗口暂无磁盘延迟、队列深度和 I/O 压力数据</span> : null}
        {sample ? (
          <span>已运行 {formatSampledUptime(sample.uptime_seconds)}</span>
        ) : null}
        <span className="hf-spring" />
        <span>
          {timeWindowLabel(timeWindow)}
          {!empty ? ` · ${rangeLabel}` : ''}
        </span>
        {hasRaw && bucket > 0 && timeWindow !== 'realtime' ? <span>原始数据按 {durationLabel(bucket)} 取均值</span> : null}
        {archive.length ? <span>含 {archive.map(durationLabel).join(' / ')} 归档</span> : null}
        {summary.partial || beats?.partial ? <span {...visualAttrs({ color: toneVar('alert') })}>覆盖不完整</span> : null}
        {summary.approximate ? <span>归档时间近似</span> : null}
        {timeWindow !== 'realtime' ? (
          <button type="button" className="btn-text tb-foot__link" onClick={() => setDialog('stats')}>归档与心跳</button>
        ) : null}
        {marks.length && onOpenEvents ? (
          <button type="button" className="hf-more" onClick={onOpenEvents}>
            窗口内 {marks.length} 个事件
            <Icon name="arrowRight" size={12} />
          </button>
        ) : null}
      </footer>

      {dialog && typeof dialog === 'object' ? (
        <LaneDialog
          lane={dialog}
          board={board}
          at={at}
          locked={pinned != null}
          onHover={setHover}
          isBucketed={isBucketedSeries}
          baselineOn={baseline}
          scaleControl={scaleControl}
          baselineNote={baselineNote(dialog)}
          onRelease={release}
          onToggleBaseline={() => setBaseline(v => !v)}
          onPin={index => { setActiveLane(dialog.key); pin(index) }}
          onClose={() => { setHover(null); setDialog(null) }}
        />
      ) : null}

      <Modal open={dialog === 'read'} onClose={() => setDialog(null)} title="趋势解读 · 选中时刻对照" size="lg" contentClassName="tb-modal-lg">
        {alert ? (
          <div className="tb-read__breach" data-tone={alertTone}>
            <span>
              <strong>{alert.lane.title}</strong>
              {' · '}
              {alert.whole && !readout.hasArchive ? `整个窗口超过 ${alert.limit}${alert.lane.unit}` : `阈值 ${alert.limit}${alert.lane.unit}，${alertSpan}`}
              {` · ${peakWord} `}
              {spell(points[alert.peak]![alert.lane.series[0]!.field], alert.lane.unit)}
            </span>
            <span className="tb-read__jumps">
              {alert.from === alert.peak ? null : (
                <button type="button" className="btn sm ghost" onClick={() => { pin(alert.from); setDialog(null) }}>
                  定位起点 {moment(points[alert.from]!.t)}
                </button>
              )}
              <button type="button" className="btn sm ghost" onClick={() => { pin(alert.peak); setDialog(null) }}>
                定位{peakWord} {moment(points[alert.peak]!.t)}
              </button>
            </span>
          </div>
        ) : null}
        <p className="tb-lead">
          {row ? `${stamp(row.t)}${rowSourceTag ? `（${rowSourceTag}）` : ''}` : lastAt != null ? `${restingLabel}，${stamp(lastAt)}` : '暂无读数'}
          {coarse ? `。显示桶宽 ${compactDuration(axis.period)}，与上一点相比。归档实采按实际时间显示` : ''}
        </p>
        <table className="table tb-read">
          <thead>
            <tr>
              <th>指标</th>
              <th>{row ? '选中时刻' : restingLabel}</th>
              <th>{lookbackLabel(axis.period)}</th>
              <th>{isBucketedSeries ? '窗口最高桶均值' : '窗口峰值'}</th>
              <th>
                七日同期中位数
                {!baseline && !history ? (
                  <>
                    {' '}
                    <button type="button" className="btn-text" onClick={() => setBaseline(true)}>
                      按需加载
                    </button>
                  </>
                ) : null}
              </th>
            </tr>
          </thead>
          <tbody>
            {lanes.map(lane => {
              const field = lane.series[0]!.field
              const v = value(field)
              const change = deltaAt(points, activeTime, v, field, axis.period)
              const base = history?.length ? baselineAt(history, activeTime, field) : null
              const tone = toneAt(v, lane.threshold ? thresholds?.[lane.threshold] : undefined)
              let peakIdx: number | null = null
              for (let i = 0; i < points.length; i++) {
                const pv = points[i]![field]
                if (!known(pv)) continue
                if (peakIdx == null || pv > points[peakIdx]![field]!) peakIdx = i
              }
              return (
                <tr key={lane.key}>
                  <td>
                    <button type="button" className="tb-read__name" onClick={() => { setFocus(lane.key); setDialog(null) }}>
                      {lane.title}
                    </button>
                  </td>
                  <td className="mono" {...visualAttrs(tone === 'ok' ? undefined : { color: toneVar(tone) })}>
                    {spell(v, lane.unit)}
                  </td>
                  <td className="mono">{spellDelta(change, lane.unit)}</td>
                  <td className="mono">
                    {peakIdx != null ? (
                      <button
                        type="button"
                        className="btn-text mono"
                        title={`定位${peakWord} ${stamp(points[peakIdx]!.t)}`}
                        onClick={() => { pin(peakIdx!); setDialog(null) }}
                      >
                        {spell(points[peakIdx]![field], lane.unit)}
                      </button>
                    ) : '—'}
                  </td>
                  <td className="mono">
                    {history
                      ? spell(base, lane.unit)
                      : baselineStatus === 'error'
                        ? '读取失败'
                        : baseline
                          ? '读取中…'
                          : '未加载'}
                  </td>
                </tr>
              )
            })}
          </tbody>
        </table>
        {inRouter && records && subjectBase ? (
          <ActivityMoreLink subjectBase={subjectBase} returnVPSId={returnVPSId} />
        ) : null}
      </Modal>

      <Modal open={dialog === 'stats'} onClose={() => setDialog(null)} title="归档与心跳统计" size="xl" contentClassName="tb-modal-xl">
        <div className="tb-stats">
          {summary.metrics.size || archive.length || points.length ? (
            <HostHistorySummary
              points={points}
              summary={summary}
              window={range}
              hoveredAt={row}
              onSelect={iso => {
                const index = iso ? points.findIndex(p => p.precision_seconds && p.observed_at === iso) : -1
                if (index >= 0) pin(index)
                else release()
              }}
            />
          ) : null}
          {heartbeatHistory ? (
            <HeartbeatHistory windows={heartbeatHistory} window={range} timeWindow={timeWindow} />
          ) : null}
        </div>
      </Modal>
    </section>
  )
}

type Board = {
  lanes: LaneSpec[]
  latestIndex: number | null
  points: Point[]
  axis: { start: number; end: number; period: number; bucketMs: number }
  thresholds: MetricThresholds | null
  trailing: number | null
  alertFrom: number | null
  alertLaneKey: string | null
  alertTone: Tone
  baselines: Map<string, (number | null)[]>
  domains: Map<string, [number, number]>
}

/** Static layer of one lane. The cursor lives outside, so moving it never redraws paths. */
const LanePlot = memo(function LanePlot({
  lane,
  points,
  axis,
  thresholds,
  trailing,
  alertFrom,
  alertLaneKey,
  alertTone,
  baselines,
  domains,
}: Board & { lane: LaneSpec }) {
  const uid = useId()
  const drawn = useMemo(() => {
    const [low, high] = domains.get(lane.key)!
    const baseline = baselines.get(lane.key)
    const span = axis.end - axis.start || 1
    const rangeY = high - low || 1
    const x = (t: number) => ((t - axis.start) / span) * 1000
    const y = (v: number) => 100 - ((v - low) / rangeY) * 100
    const paths = lane.series.map(s => linePath(points, s.field, x, y, axis, lane.key === 'net'))
    const t = lane.threshold ? thresholds?.[lane.threshold] : undefined
    const lead = points.map(p => p[lane.series[0]!.field]).filter(known)
    const top = lead.length ? Math.max(...lead) : 0
    const limit = t && top >= t.warning ? (top >= t.alert ? t.alert : t.warning) : null
    const tone = toneAt(top, t)
    const base = baseline ? linePath(points, lane.series[0]!.field, x, y, axis, lane.key === 'net', baseline) : null
    const fromX = alertFrom != null ? x(alertFrom) : null
    return {
      paths,
      limit,
      tone,
      edge: limit != null && limit >= low && limit <= high ? y(limit) : null,
      base,
      from: fromX,
    }
  }, [lane, points, axis, thresholds, baselines, domains, alertFrom])

  const gradFill = `${uid}-f`
  const gradStroke = `${uid}-s`
  const { edge } = drawn
  const isHotLane = alertLaneKey === lane.key

  return (
    <>
      <svg viewBox="0 0 1000 100" preserveAspectRatio="none" aria-hidden="true" data-tone={drawn.tone}>
        <defs>
          <linearGradient id={gradFill} x1="0" y1="0" x2="0" y2="1">
            <stop stopColor="var(--ink)" stopOpacity=".16" />
            <stop offset="1" stopColor="var(--ink)" stopOpacity=".01" />
          </linearGradient>
          {edge != null ? (
            <linearGradient id={gradStroke} gradientUnits="userSpaceOnUse" x1="0" y1="0" x2="0" y2="100">
              <stop offset={`${edge}%`} stopColor="var(--tone)" />
              <stop offset={`${edge}%`} stopColor="var(--ink)" />
            </linearGradient>
          ) : null}
        </defs>
        {drawn.from != null ? (
          <>
            {isHotLane ? (
              <rect className="tb-since" x={drawn.from} y="0" width={Math.max(0, 1000 - drawn.from)} height="100" data-tone={alertTone} />
            ) : null}
            <line className="tb-onset-line" x1={drawn.from} y1="0" x2={drawn.from} y2="100" data-tone={alertTone} />
          </>
        ) : null}
        <path d={drawn.paths[0]!.area} fill={`url(#${gradFill})`} />
        {edge != null ? <path className="tb-limit" d={`M0 ${edge}H1000`} /> : null}
        {drawn.paths.slice(1).map((p, i) => (
          <path key={i} className={`tb-side is-${i + 1}`} d={p.line} />
        ))}
        <path className="tb-main" d={drawn.paths[0]!.line} stroke={edge != null ? `url(#${gradStroke})` : 'var(--ink)'} />
        {drawn.base ? <path className="tb-base" d={drawn.base.line} /> : null}
      </svg>
      {trailing != null ? <u className="tb-void" {...visualAttrs({ left: `${trailing}%` })} /> : null}
    </>
  )
})

const Pulse = memo(function Pulse({ windows, x }: { windows: TelemetryWindow[]; x: (t: number) => number }) {
  const full = Math.max(1, ...windows.map(w => Math.max(0, w.payload.N - w.payload.Backfilled)))
  return (
    <>
      {windows.map(w => {
        const t = Date.parse(w.bucket_at)
        const left = Math.max(0, x(t))
        const right = Math.min(100, x(t + w.span_seconds * 1000))
        const live = Math.max(0, w.payload.N - w.payload.Backfilled)
        return right > left ? (
          <i
            key={w.bucket_at}
            title={`${stamp(t)}，心跳 ${live} 次${w.payload.Gaps ? `，缺口 ${w.payload.Gaps} 次` : ''}${w.payload.Backfilled ? `，回填 ${w.payload.Backfilled} 次` : ''}`}
            {...visualAttrs({
              left: `${left}%`,
              width: `calc(${right - left}% - 1px)`,
              ...toneStyle(live === 0 || w.payload.Gaps ? 'stale' : 'ok'),
              opacity: live ? 0.35 + (0.45 * live) / full : 1,
            })}
            className={live ? undefined : 'is-void'}
          />
        ) : null
      })}
    </>
  )
})

function LaneDialog({
  lane,
  board,
  at,
  locked,
  onHover,
  isBucketed,
  baselineOn,
  baselineNote,
  scaleControl,
  onRelease,
  onToggleBaseline,
  onPin,
  onClose,
}: {
  lane: LaneSpec
  board: Board
  at: number | null
  locked: boolean
  onHover: (index: number | null) => void
  isBucketed: boolean
  baselineOn: boolean
  baselineNote: ReactNode
  scaleControl: ReactNode
  onRelease: () => void
  onToggleBaseline: () => void
  onPin: (index: number) => void
  onClose: () => void
}) {
  const { points, axis, thresholds } = board
  const field = lane.series[0]!.field
  const t = lane.threshold ? thresholds?.[lane.threshold] : undefined

  const valid = useMemo(() => points.map((_, i) => i).filter(i => points[i]!.sample_count > 0 && known(points[i]![field])), [points, field])
  const by = (better: (a: number, b: number) => boolean) =>
    valid.length ? valid.reduce((a, b) => (better(points[b]![field]!, points[a]![field]!) ? b : a)) : null
  const minIdx = by((a, b) => a < b)
  const maxIdx = by((a, b) => a > b)
  const lastIdx = valid.at(-1) ?? null
  const facts = isBucketed
    ? ([['最低桶均值', minIdx], ['最高桶均值', maxIdx], ['最近桶均值', lastIdx]] as const)
    : ([['最低', minIdx], ['最高', maxIdx], ['末次', lastIdx]] as const)
  const mean = valid.length ? valid.reduce((sum, i) => sum + points[i]![field]!, 0) / valid.length : null

  // An idle interval can have a queue or PSI reading without a completed request.
  const activeIdx = at ?? (BASE_LANES.includes(lane) ? lastIdx : board.latestIndex)
  const row = activeIdx != null ? points[activeIdx] ?? null : null
  const activeVal = row ? row[field] ?? null : null
  const activeBase = activeIdx == null ? null : board.baselines.get(lane.key)?.[activeIdx]
  const activeDelta = row ? deltaAt(points, row.t, activeVal, field, axis.period) : null
  const [low, high] = board.domains.get(lane.key)!
  const rangeY = high - low || 1
  const span = axis.end - axis.start || 1

  const handleDialogPlotKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.key === 'Escape' && at != null) {
      event.preventDefault()
      return onRelease()
    }
    if (!points.length) return
    const from = activeIdx ?? points.length - 1
    const step = Math.max(1, Math.round(points.length / 20))
    const next = {
      ArrowLeft: from - 1,
      ArrowRight: from + 1,
      PageDown: from - step,
      PageUp: from + step,
      Home: 0,
      End: points.length - 1,
    }[event.key]
    if (next === undefined) return
    event.preventDefault()
    onPin(Math.max(0, Math.min(points.length - 1, next)))
  }

  const deltaParts: [string, string] =
    activeDelta == null || !Number.isFinite(activeDelta)
      ? ['—', '']
      : lane.unit === '%' || lane.unit === 'psi'
        ? [`${activeDelta > 0 ? '+' : activeDelta < 0 ? '−' : ''}${readings(Math.abs(activeDelta), lane.unit)[0]}`, '个百分点']
        : (() => {
            const [num, unit] = readings(Math.abs(activeDelta), lane.unit)
            return [`${activeDelta > 0 ? '+' : activeDelta < 0 ? '−' : ''}${num}`, unit]
          })()

  return (
    <Modal open onClose={onClose} title={lane.title} size="xl" contentClassName="tb-modal-xl">
      <div className="tb-dialog" {...visualAttrs({ '--ink': lane.color } as CSSProperties)}>
        <div className="tb-dialog__bar">
          <div className="tb-dialog__facts">
            {facts.map(([name, i]) => (
              <button
                key={name}
                type="button"
                disabled={i == null}
                onClick={() => i != null && onPin(i)}
              >
                <span>{name}</span>
                <Readout size="s" value={i == null ? '—' : spell(points[i]![field], lane.unit)} />
                {i == null ? null : <small>{shortStamp(points[i]!.t)}{!isBucketed && axis.bucketMs ? (points[i]!.precision_seconds ? ' 实采' : ' 桶均值') : ''}</small>}
              </button>
            ))}
            <div>
              <span>显示点均值</span>
              <Readout size="s" value={spell(mean, lane.unit)} />
              <small>{valid.length} {isBucketed ? '个时间桶' : '个显示点'}</small>
            </div>
            <div>
              <span>{lookbackLabel(axis.period)}</span>
              <Readout size="s" value={deltaParts[0]} unit={deltaParts[1]} />
              <small>{row ? shortStamp(row.t) : '—'}</small>
            </div>
          </div>

          <div className="tb-dialog__controls">
            <button
              type="button"
              className="tb-toggle"
              aria-pressed={baselineOn}
              onClick={onToggleBaseline}
            >
              七日基线
            </button>
            {scaleControl}
          </div>
        </div>

        {baselineNote}
        <div className="tb-dialog__plot">
          <div className="tb-dialog__scale">
            {[1, 0.75, 0.5, 0.25, 0].map(f => (
              <span key={f}>{scaleLabel(low + (high - low) * f, high - low, lane.unit)}</span>
            ))}
          </div>
          {/* a11y-allow-nonsemantic-click: keyboard-complete-row */}
          <div
            className="tb-plot"
            role="slider"
            tabIndex={0}
            aria-label={`${lane.title} 放大曲线`}
            aria-valuemin={0}
            aria-valuemax={Math.max(0, points.length - 1)}
            aria-valuenow={activeIdx ?? Math.max(0, points.length - 1)}
            aria-valuetext={row ? `${stamp(row.t)}，${lane.series.map(s => `${s.label} ${spell(row[s.field], lane.unit)}`).join('，')}${baselineOn && activeIdx != null ? `，基线 ${spell(board.baselines.get(lane.key)?.[activeIdx], lane.unit)}` : ''}` : '暂无读数'}
            onPointerMove={e => { if (e.pointerType !== 'touch' && !locked) onHover(pickPoint(e, board)) }}
            onPointerLeave={() => onHover(null)}
            onClick={e => {
              const index = pickPoint(e, board)
              if (index == null || (locked && points[index]!.t === row?.t)) onRelease()
              else onPin(index)
            }}
            onKeyDown={handleDialogPlotKeyDown}
          >
            <LanePlot lane={lane} {...board} />
            {row && at != null ? (
              <PointTip board={board} index={at} lane={lane} baseline={baselineOn} active combined />
            ) : null}
            {row ? (
              <i className="tb-cursor" {...visualAttrs({ left: `${Math.max(0, Math.min(100, ((row.t - axis.start) / span) * 100))}%` })}>
                {known(activeVal) ? (
                  <em
                    {...visualAttrs({
                      top: `${Math.max(0, Math.min(100, 100 - ((activeVal - low) / rangeY) * 100))}%`,
                      background: toneAt(activeVal, t) === 'ok' ? 'var(--ink)' : toneVar(toneAt(activeVal, t)),
                    })}
                  />
                ) : null}
              </i>
            ) : null}
          </div>
          <div className="tb-dialog__ticks">
            {Array.from({ length: 7 }, (_, i) => (
              <time key={i}>{tick(axis.start + (span * i) / 6, span)}</time>
            ))}
          </div>
        </div>

        {row ? (
          <div className="tb-dialog__active">
            <span className="mono">{stamp(row.t)} {tzOffsetLabel(row.t)}{row.sample_count === 0 ? ' 缺测' : row.precision_seconds ? ' 归档实采' : axis.bucketMs ? ' 桶均值' : ' 实采'}</span>
            {lane.series.map((s, i) => (
              <span key={s.field} className="tb-dialog__series">
                <i className={i === 0 ? 'is-0' : `is-${i}`} />
                {s.label} <strong className="mono">{spell(row[s.field], lane.unit)}</strong>
              </span>
            ))}
            {baselineOn ? (
              <span className="tb-dialog__series">
                <i className="is-base" />基线 <strong className="mono">{spell(activeBase, lane.unit)}</strong>
                {known(activeBase) && activeBase === activeVal ? '（与主线重合）' : null}
              </span>
            ) : null}
          </div>
        ) : null}

        <p className="hf-note">
          {lane.series.length > 1 ? `实线为${lane.series[0]!.label}，彩色虚线为${lane.series.slice(1).map(s => s.label).join('、')}。` : ''}
          {lane.hint}
          {lane.key === 'iowait' && t ? '关注取原值与附加值中较低者，告警取原关注与严重的中点。关注和告警看 15 分钟平均值，严重看 30 分钟平均值。' : ''}
          {lane.threshold ? (t ? `${thresholdLevelsText(t, lane.unit)}。` : '阈值策略不可用。') : ''}
        </p>
      </div>
    </Modal>
  )
}
