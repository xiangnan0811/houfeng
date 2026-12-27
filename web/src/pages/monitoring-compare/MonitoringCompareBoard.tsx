import { visualAttrs } from '../../ui/visualAttrs'
import { useEffect, useId, useMemo, useRef, useState, type KeyboardEvent, type MouseEvent, type PointerEvent } from 'react'

import { Button } from '../../components/atoms'
import { lastHostSamplePoint, toSeries, type HostMetricSeriesPoint } from '../../components/monitoring-detail/metricSeries'
import type { MetricThreshold, MetricThresholds } from '../../config/thresholds'
import type { HostSample, MonitoringInstanceRecord, MonitoringInstanceRuntimeFacts } from '../../lib/types'
import { useCopyToClipboard } from '../../lib/useCopyToClipboard'
import { HostHistorySummary } from '../monitoring-detail/HostHistorySummary'
import { archiveStats, displayBucketSeconds, durationLabel, heartbeatStats, hostChartReadout, timestampNanos } from '../monitoring-detail/metricHistory'
import { isEligibleHostSample } from '../monitoring-detail/runtimeObservation'
import { cx, Icon, Panel, toneVar } from '../../ui'
import {
  buildDifferenceAreaPath,
  buildHeartbeatBins,
  buildLinePath,
  COMPARE_ROWS,
  computeLoadYMax,
  coveredObservedAt,
  datedPoints,
  extractRuns,
  finite,
  formatAxisTick,
  formatClock,
  formatDeltaLine,
  formatFullStamp,
  formatHeartbeatSummary,
  formatMetricValue,
  formatShortStamp,
  medianStep,
  nearestPointIndex,
  sharedDomain,
  thresholdTone,
  type CompareField,
  type ComparePoint,
  type MetricRowSpec,
} from './compareModel'

export type CompareSideData = {
  side: 'A' | 'B'
  instance: MonitoringInstanceRecord | null
  identityLoading: boolean
  identityError: string | null
  runtimeLoading: boolean
  runtimeError: string | null
  runtimeFacts: MonitoringInstanceRuntimeFacts | null
  retryIdentity: () => void
  retryRuntime: () => void
}

type Props = {
  timeWindow?: string | undefined
  sideA: CompareSideData
  sideB: CompareSideData
  thresholds: MetricThresholds
  hoveredAt: string | null
  onHoverAtChange: (at: string | null) => void
  infoOpen: boolean
  onToggleInfo: () => void
}

const OUTSIDE_LABEL = '无对应数据'
const OUTSIDE_TITLE = '悬停时刻不在该监控实例已加载的数据范围内'
const HEARTBEAT_POLICY_TEXT = '间隔超过 10.01 秒计为缺口，失联另按告警策略判定。'

function readHostValue(
  rawPoints: readonly HostMetricSeriesPoint[],
  latestSample: HostSample | null,
  field: CompareField,
  paneHoveredAt: string | null,
  hoverOutside: boolean,
): number | null {
  if (hoverOutside) return null
  const readout = hostChartReadout(rawPoints, latestSample, paneHoveredAt)
  const series = toSeries([...rawPoints], (s) => s[field] ?? null)
  return readout.value(field, series)
}

function thresholdCaption(spec: MetricRowSpec, threshold: MetricThreshold): string {
  const unit = spec.unit
  const fmt = (v: number) => (unit === '%' ? `${v}%` : String(v))
  return `告警 ${fmt(threshold.alert)} · 严重 ${fmt(threshold.critical)}`
}

export function MonitoringCompareBoard({
  timeWindow,
  sideA,
  sideB,
  thresholds,
  hoveredAt,
  onHoverAtChange,
  infoOpen,
  onToggleInfo,
}: Props) {
  const [pinnedAt, setPinnedAt] = useState<string | null>(null)
  const [moreLines, setMoreLines] = useState<Record<string, boolean>>({})
  const [heartbeatPolicyOpen, setHeartbeatPolicyOpen] = useState(false)
  const { copy, copied } = useCopyToClipboard()
  const boardRef = useRef<HTMLDivElement>(null)

  const scopeKey = [
    timeWindow ?? '',
    sideA.instance?.monitoring_instance_id ?? '',
    sideB.instance?.monitoring_instance_id ?? '',
    sideA.runtimeFacts?.window?.started_at ?? '',
    sideA.runtimeFacts?.window?.ended_at ?? '',
    sideB.runtimeFacts?.window?.started_at ?? '',
    sideB.runtimeFacts?.window?.ended_at ?? '',
  ].join('|')
  const [prevScopeKey, setPrevScopeKey] = useState(scopeKey)
  const scopeChanged = prevScopeKey !== scopeKey
  if (scopeChanged) {
    setPrevScopeKey(scopeKey)
    if (pinnedAt !== null) setPinnedAt(null)
  }

  useEffect(() => {
    onHoverAtChange(null)
  }, [scopeKey, onHoverAtChange])

  const effectivePinnedAt = !scopeChanged && hoveredAt !== null ? pinnedAt : null
  const activeHoveredAt = scopeChanged ? null : (effectivePinnedAt ?? hoveredAt)

  const pointsA = useMemo(() => datedPoints(sideA.runtimeFacts?.host_metric_points), [sideA.runtimeFacts])
  const pointsB = useMemo(() => datedPoints(sideB.runtimeFacts?.host_metric_points), [sideB.runtimeFacts])
  const stepA = useMemo(() => medianStep(pointsA), [pointsA])
  const stepB = useMemo(() => medianStep(pointsB), [pointsB])

  const latestA = useMemo(() => {
    const id = sideA.instance?.monitoring_instance_id
    const sample = sideA.runtimeFacts?.latest_host_sample
    return id && isEligibleHostSample(sample, id, { allowBackfilled: true }) ? sample : null
  }, [sideA.instance, sideA.runtimeFacts])

  const latestB = useMemo(() => {
    const id = sideB.instance?.monitoring_instance_id
    const sample = sideB.runtimeFacts?.latest_host_sample
    return id && isEligibleHostSample(sample, id, { allowBackfilled: true }) ? sample : null
  }, [sideB.instance, sideB.runtimeFacts])

  const domain = useMemo(
    () => sharedDomain(sideA.runtimeFacts, sideB.runtimeFacts, pointsA, pointsB),
    [sideA.runtimeFacts, sideB.runtimeFacts, pointsA, pointsB],
  )

  const allTimestamps = useMemo(() => {
    const map = new Map<bigint, { t: number; iso: string }>()
    const add = (p: ComparePoint) => {
      if (p.sample_count <= 0) return
      const ns = timestampNanos(p.observed_at) ?? BigInt(Math.trunc(p.t)) * 1_000_000n
      if (!map.has(ns)) map.set(ns, { t: p.t, iso: p.observed_at })
    }
    for (const p of pointsA) add(p)
    for (const p of pointsB) add(p)
    return [...map.entries()]
      .sort((a, b) => (a[0] < b[0] ? -1 : a[0] > b[0] ? 1 : 0))
      .map(([, item]) => item)
  }, [pointsA, pointsB])

  const activeMs = useMemo(() => {
    if (!activeHoveredAt) return null
    const ms = Date.parse(activeHoveredAt)
    return Number.isFinite(ms) ? ms : null
  }, [activeHoveredAt])

  const cursorPct = useMemo(() => {
    if (activeMs == null) return null
    return Math.max(0, Math.min(100, ((activeMs - domain.start) / domain.span) * 100))
  }, [activeMs, domain])

  const mappedA = useMemo(() => {
    if (!activeHoveredAt || !pointsA.length) return { at: null as string | null, outside: false }
    const covered = coveredObservedAt(pointsA, activeHoveredAt, sideA.runtimeFacts?.window)
    return { at: covered, outside: covered === null }
  }, [activeHoveredAt, pointsA, sideA.runtimeFacts])

  const mappedB = useMemo(() => {
    if (!activeHoveredAt || !pointsB.length) return { at: null as string | null, outside: false }
    const covered = coveredObservedAt(pointsB, activeHoveredAt, sideB.runtimeFacts?.window)
    return { at: covered, outside: covered === null }
  }, [activeHoveredAt, pointsB, sideB.runtimeFacts])

  const loadYMax = useMemo(
    () => computeLoadYMax(pointsA, pointsB, Boolean(moreLines.load)),
    [pointsA, pointsB, moreLines.load],
  )

  const ticks = useMemo(
    () => Array.from({ length: 7 }, (_, i) => domain.start + (domain.span * i) / 6),
    [domain],
  )

  const summaryA = useMemo(() => archiveStats(sideA.runtimeFacts?.history_windows), [sideA.runtimeFacts])
  const summaryB = useMemo(() => archiveStats(sideB.runtimeFacts?.history_windows), [sideB.runtimeFacts])

  const heartbeatBinsA = useMemo(
    () => buildHeartbeatBins(sideA.runtimeFacts?.heartbeat_history, domain.start, domain.end, 72),
    [sideA.runtimeFacts, domain],
  )
  const heartbeatBinsB = useMemo(
    () => buildHeartbeatBins(sideB.runtimeFacts?.heartbeat_history, domain.start, domain.end, 72),
    [sideB.runtimeFacts, domain],
  )
  const hbStatsA = useMemo(
    () => heartbeatStats(sideA.runtimeFacts?.heartbeat_history ?? [], sideA.runtimeFacts?.window),
    [sideA.runtimeFacts],
  )
  const hbStatsB = useMemo(
    () => heartbeatStats(sideB.runtimeFacts?.heartbeat_history ?? [], sideB.runtimeFacts?.window),
    [sideB.runtimeFacts],
  )
  const hbSummaryA = useMemo(
    () => formatHeartbeatSummary(sideA.runtimeFacts?.heartbeat_history, sideA.runtimeFacts?.window),
    [sideA.runtimeFacts],
  )
  const hbSummaryB = useMemo(
    () => formatHeartbeatSummary(sideB.runtimeFacts?.heartbeat_history, sideB.runtimeFacts?.window),
    [sideB.runtimeFacts],
  )

  function timestampFromClientX(clientX: number, targetEl: Element | null): string | null {
    const plot = targetEl?.closest('.cmp-plot, .cmp-hb-track') ?? boardRef.current?.querySelector('.cmp-plot')
    if (!plot || !allTimestamps.length) return null
    const rect = plot.getBoundingClientRect()
    const ratio = Math.max(0, Math.min(1, (clientX - rect.left) / (rect.width || 1)))
    const targetMs = domain.start + ratio * domain.span
    let lo = 0
    let hi = allTimestamps.length - 1
    while (lo < hi) {
      const mid = (lo + hi) >> 1
      if (allTimestamps[mid]!.t < targetMs) lo = mid + 1
      else hi = mid
    }
    if (lo > 0 && Math.abs(allTimestamps[lo - 1]!.t - targetMs) <= Math.abs(allTimestamps[lo]!.t - targetMs)) {
      lo -= 1
    }
    return allTimestamps[lo]?.iso ?? null
  }

  function handlePointerMove(event: PointerEvent) {
    if (effectivePinnedAt || event.pointerType !== 'mouse' || !allTimestamps.length) return
    const next = timestampFromClientX(event.clientX, event.target as Element)
    if (next) onHoverAtChange(next)
  }

  function handlePointerLeave() {
    if (!effectivePinnedAt) onHoverAtChange(null)
  }

  function handlePlotClick(event: MouseEvent) {
    if (!allTimestamps.length) return
    const clicked = timestampFromClientX(event.clientX, event.target as Element)
    if (!clicked) return
    if (effectivePinnedAt === clicked) {
      setPinnedAt(null)
      onHoverAtChange(null)
    } else {
      setPinnedAt(clicked)
      onHoverAtChange(clicked)
    }
  }

  function handleSliderKeyDown(event: KeyboardEvent) {
    if (!allTimestamps.length) return
    if (event.key === 'Escape') {
      if (pinnedAt || hoveredAt) {
        event.preventDefault()
        setPinnedAt(null)
        onHoverAtChange(null)
      }
      return
    }
    const currentIdx = activeMs == null
      ? allTimestamps.length - 1
      : (() => {
          const idx = allTimestamps.findIndex((item) => item.iso === activeHoveredAt)
          if (idx >= 0) return idx
          let nearest = 0
          let best = Infinity
          allTimestamps.forEach((item, i) => {
            const d = Math.abs(item.t - activeMs)
            if (d < best) {
              best = d
              nearest = i
            }
          })
          return nearest
        })()
    const jump = Math.max(1, Math.round(allTimestamps.length / 20))
    const nextIdx = ({
      ArrowLeft: currentIdx - 1,
      ArrowRight: currentIdx + 1,
      PageDown: currentIdx - jump,
      PageUp: currentIdx + jump,
      Home: 0,
      End: allTimestamps.length - 1,
    } as Record<string, number | undefined>)[event.key]
    if (nextIdx === undefined) return
    event.preventDefault()
    const clamped = Math.max(0, Math.min(allTimestamps.length - 1, nextIdx))
    const iso = allTimestamps[clamped]!.iso
    setPinnedAt(iso)
    onHoverAtChange(iso)
  }

  const sliderIndex = useMemo(() => {
    if (!allTimestamps.length || !activeHoveredAt) return Math.max(0, allTimestamps.length - 1)
    const idx = allTimestamps.findIndex((item) => item.iso === activeHoveredAt)
    return idx >= 0 ? idx : allTimestamps.length - 1
  }, [allTimestamps, activeHoveredAt])

  const bucketA = displayBucketSeconds(sideA.runtimeFacts?.window)
  const bucketB = displayBucketSeconds(sideB.runtimeFacts?.window)
  const precisionSpans = useMemo(() => {
    const s = new Set<number>([...summaryA.spans, ...summaryB.spans])
    for (const p of [...pointsA, ...pointsB]) if (p.precision_seconds) s.add(p.precision_seconds)
    return [...s].sort((a, b) => a - b)
  }, [summaryA.spans, summaryB.spans, pointsA, pointsB])
  const totalBackfilled = summaryA.backfilled + summaryB.backfilled + hbStatsA.backfilled + hbStatsB.backfilled

  const cpuUnavailableA = useMemo(() => {
    if (sideA.runtimeError || sideA.runtimeLoading) return false
    const hasCurrent = hostChartReadout(pointsA, latestA, null).hasCurrent
    const val = readHostValue(pointsA, latestA, 'cpu_usage_pct', null, false)
    return hasCurrent && val === null
  }, [pointsA, latestA, sideA.runtimeError, sideA.runtimeLoading])

  const cpuUnavailableB = useMemo(() => {
    if (sideB.runtimeError || sideB.runtimeLoading) return false
    const hasCurrent = hostChartReadout(pointsB, latestB, null).hasCurrent
    const val = readHostValue(pointsB, latestB, 'cpu_usage_pct', null, false)
    return hasCurrent && val === null
  }, [pointsB, latestB, sideB.runtimeError, sideB.runtimeLoading])

  const fmtActual = (ms: number) => (domain.span <= 86_400_000 * 1.5 ? formatClock(ms) : formatShortStamp(ms))
  const momentLabel = activeMs != null ? fmtActual(activeMs) : null
  const actualMsA = mappedA.at ? Date.parse(mappedA.at) : null
  const actualMsB = mappedB.at ? Date.parse(mappedB.at) : null
  const actualLabelA = actualMsA != null && Number.isFinite(actualMsA) ? fmtActual(actualMsA) : null
  const actualLabelB = actualMsB != null && Number.isFinite(actualMsB) ? fmtActual(actualMsB) : null

  return (
    <Panel flush className="cmp-board" aria-label="双主机对比仪表">
      <div
        ref={boardRef}
        className="cmp-grid"
        onPointerMove={handlePointerMove}
        onPointerLeave={handlePointerLeave}
      >
        {/* Shared time scale header */}
        <div className="cmp-row cmp-row--head">
          <div className="cmp-col-meta cmp-head-label">
            <span>资源趋势</span>
            {effectivePinnedAt ? (
              <button
                type="button"
                className="cmp-pin-pill"
                onClick={() => { setPinnedAt(null); onHoverAtChange(null) }}
                title="点击解除锁定时刻"
              >
                <span className="mono">{momentLabel}</span>
                <Icon name="x" size={11} />
              </button>
            ) : momentLabel ? (
              <span className="cmp-hover-time mono" title={activeMs != null ? formatFullStamp(activeMs) : undefined}>
                {momentLabel}
              </span>
            ) : null}
          </div>
          <div className="cmp-col-plot cmp-axis">
            {ticks.map((t, idx) => (
              <time
                key={idx}
                {...visualAttrs({ left: `${(idx / (ticks.length - 1)) * 100}%` })}
                dateTime={new Date(t).toISOString()}
                title={formatFullStamp(t)}
              >
                {formatAxisTick(t, domain.span)}
              </time>
            ))}
            {cursorPct != null && momentLabel ? (
              <span className="cmp-axis__cursor mono" {...visualAttrs({ left: `${cursorPct}%` })}>
                {momentLabel}
              </span>
            ) : null}
          </div>
          <div
            className="cmp-col-read cmp-head-legend"
            data-actual-a={mappedA.at ?? ''}
            data-actual-b={mappedB.at ?? ''}
          >
            <span
              className="cmp-legend-item"
              title={actualMsA != null && Number.isFinite(actualMsA) ? `A 实际时刻 ${formatFullStamp(actualMsA)}` : activeMs != null ? OUTSIDE_TITLE : undefined}
            >
              <i className="cmp-swatch cmp-swatch--a" />
              <span>A</span>
              {activeMs != null ? <span className="mono">{actualLabelA ?? '无'}</span> : null}
            </span>
            <span
              className="cmp-legend-item"
              title={actualMsB != null && Number.isFinite(actualMsB) ? `B 实际时刻 ${formatFullStamp(actualMsB)}` : activeMs != null ? OUTSIDE_TITLE : undefined}
            >
              <i className="cmp-swatch cmp-swatch--b" />
              <span>B</span>
              {activeMs != null ? <span className="mono">{actualLabelB ?? '无'}</span> : null}
            </span>
            {activeMs == null ? <span className="cmp-head-read-hint">当前读数</span> : null}
          </div>
        </div>

        {/* 4 metric rows */}
        {COMPARE_ROWS.map((spec) => (
          <MetricCompareRow
            key={spec.key}
            spec={spec}
            threshold={thresholds[spec.thresholdKey]}
            yHigh={spec.unit === '%' ? 100 : loadYMax}
            domain={domain}
            pointsA={pointsA}
            pointsB={pointsB}
            stepA={stepA}
            stepB={stepB}
            latestA={latestA}
            latestB={latestB}
            sideA={sideA}
            sideB={sideB}
            mappedA={mappedA}
            mappedB={mappedB}
            activeMs={activeMs}
            cursorPct={cursorPct}
            showMore={Boolean(moreLines[spec.key])}
            onToggleMore={() => setMoreLines((prev) => ({ ...prev, [spec.key]: !prev[spec.key] }))}
            cpuUnavailableA={spec.key === 'cpu' && cpuUnavailableA}
            cpuUnavailableB={spec.key === 'cpu' && cpuUnavailableB}
            sliderCount={allTimestamps.length}
            sliderIndex={sliderIndex}
            sliderValueText={activeMs != null ? formatFullStamp(activeMs) : '最新时刻'}
            onPlotClick={handlePlotClick}
            onKeyDown={handleSliderKeyDown}
          />
        ))}

        {/* Heartbeat aligned row */}
        <div className="cmp-row cmp-row--hb">
          <div className="cmp-col-meta cmp-hb-meta">
            <div className="cmp-metric-head">
              <span className="cmp-metric-name">心跳</span>
              <button
                type="button"
                className="btn sm ghost cmp-policy-btn"
                title={HEARTBEAT_POLICY_TEXT}
                aria-expanded={heartbeatPolicyOpen}
                onClick={() => setHeartbeatPolicyOpen((v) => !v)}
              >
                心跳口径
              </button>
            </div>
            <span className="cmp-metric-sub">A / B 实时脉冲</span>
          </div>
          {/* a11y-allow-nonsemantic-click: keyboard-complete-row */}
          <div
            className="cmp-col-plot cmp-hb-track"
            role="slider"
            tabIndex={0}
            aria-label="A 与 B 心跳连续性对比，方向键移动时刻"
            aria-valuemin={0}
            aria-valuemax={Math.max(0, allTimestamps.length - 1)}
            aria-valuenow={sliderIndex}
            aria-valuetext={activeMs != null ? formatFullStamp(activeMs) : '最新时刻'}
            onClick={handlePlotClick}
            onKeyDown={handleSliderKeyDown}
          >
            <div className="cmp-hb-lane" aria-label="A 心跳条">
              {heartbeatBinsA.map((bin, i) => (
                <i
                  key={i}
                  className={cx('cmp-hb-cell', `is-${bin.kind}`, 'is-a')}
                  title={`A · ${formatShortStamp(bin.from)}–${formatClock(bin.to)} · ${bin.kind === 'empty' ? '缺测' : `实时 ${bin.liveCount}，回填 ${bin.backfilled}，缺口 ${bin.gaps}`}`}
                />
              ))}
            </div>
            <div className="cmp-hb-lane" aria-label="B 心跳条">
              {heartbeatBinsB.map((bin, i) => (
                <i
                  key={i}
                  className={cx('cmp-hb-cell', `is-${bin.kind}`, 'is-b')}
                  title={`B · ${formatShortStamp(bin.from)}–${formatClock(bin.to)} · ${bin.kind === 'empty' ? '缺测' : `实时 ${bin.liveCount}，回填 ${bin.backfilled}，缺口 ${bin.gaps}`}`}
                />
              ))}
            </div>
            {cursorPct != null ? <span className="cmp-cursor" {...visualAttrs({ left: `${cursorPct}%` })} /> : null}
          </div>
          <div className="cmp-col-read cmp-hb-read">
            <div className="cmp-hb-read-line">
              <span className="cmp-read-tag"><i className="cmp-swatch cmp-swatch--a" /><span>A</span></span>
              <span className="hf-clip" title={hbSummaryA}>{hbSummaryA}</span>
            </div>
            <div className="cmp-hb-read-line">
              <span className="cmp-read-tag"><i className="cmp-swatch cmp-swatch--b" /><span>B</span></span>
              <span className="hf-clip" title={hbSummaryB}>{hbSummaryB}</span>
            </div>
          </div>
        </div>
      </div>

      {/* Optional inline heartbeat policy note */}
      {heartbeatPolicyOpen ? (
        <div className="cmp-policy-note" role="status">
          <Icon name="info" size={14} />
          <span>{HEARTBEAT_POLICY_TEXT}</span>
          <span>A 实时 {hbStatsA.live} 次 / 回填 {hbStatsA.backfilled} 次</span>
          <span>B 实时 {hbStatsB.live} 次 / 回填 {hbStatsB.backfilled} 次</span>
        </div>
      ) : null}

      {/* Footer telemetry summary + collapsible details */}
      <footer className="cmp-foot">
        <div className="cmp-foot__line">
          <span>
            桶宽{' '}
            <span className="mono">
              {bucketA > 0 ? durationLabel(bucketA) : bucketB > 0 ? durationLabel(bucketB) : '—'}
            </span>
          </span>
          {precisionSpans.length > 0 ? (
            <span>归档精度 {precisionSpans.map(durationLabel).join(' / ')}</span>
          ) : (
            <span>{bucketA > 0 || bucketB > 0 ? '桶均值' : '原始采样'}</span>
          )}
          <span>回填 <span className="mono">{totalBackfilled}</span> 次</span>
          <button
            type="button"
            className="btn sm ghost cmp-foot__toggle"
            aria-expanded={infoOpen}
            onClick={onToggleInfo}
          >
            {infoOpen ? '收起对象信息与归档明细' : '对象信息与归档明细'}
            <Icon name={infoOpen ? 'up' : 'down'} size={12} />
          </button>
        </div>

        {infoOpen ? (
          <div className="cmp-details">
            <div className="cmp-details__hosts">
              {[sideA, sideB].map((side) => {
                const inst = side.instance
                if (!inst) return null
                return (
                  <div key={side.side} className="cmp-details__host">
                    <div className="cmp-details__host-head">
                      <i className={cx('cmp-swatch', side.side === 'A' ? 'cmp-swatch--a' : 'cmp-swatch--b')} />
                      <strong>{side.side} · {inst.display_name}</strong>
                      {inst.group ? <span className="hf-dim">分组 {inst.group}</span> : null}
                      <button
                        type="button"
                        className="btn sm ghost cmp-copy-id"
                        onClick={() => void copy(inst.monitoring_instance_id)}
                        title={`复制 ${inst.monitoring_instance_id}`}
                      >
                        <code className="mono">{inst.monitoring_instance_id}</code>
                        <Icon name={copied ? 'check' : 'copy'} size={12} />
                      </button>
                    </div>
                    {side.runtimeFacts ? (
                      <HostHistorySummary
                        points={side.side === 'A' ? pointsA : pointsB}
                        summary={side.side === 'A' ? summaryA : summaryB}
                        window={side.runtimeFacts.window}
                        hoveredAt={side.side === 'A' ? mappedA.at : mappedB.at}
                        onSelect={(at) => {
                          setPinnedAt(at)
                          onHoverAtChange(at)
                        }}
                      />
                    ) : null}
                  </div>
                )
              })}
            </div>
          </div>
        ) : null}
      </footer>
    </Panel>
  )
}

type RowProps = {
  spec: MetricRowSpec
  threshold: MetricThreshold
  yHigh: number
  domain: { start: number; end: number; span: number }
  pointsA: readonly ComparePoint[]
  pointsB: readonly ComparePoint[]
  stepA: number
  stepB: number
  latestA: HostSample | null
  latestB: HostSample | null
  sideA: CompareSideData
  sideB: CompareSideData
  mappedA: { at: string | null; outside: boolean }
  mappedB: { at: string | null; outside: boolean }
  activeMs: number | null
  cursorPct: number | null
  showMore: boolean
  onToggleMore: () => void
  cpuUnavailableA: boolean
  cpuUnavailableB: boolean
  sliderCount: number
  sliderIndex: number
  sliderValueText: string
  onPlotClick: (event: MouseEvent) => void
  onKeyDown: (event: KeyboardEvent) => void
}

function MetricCompareRow({
  spec,
  threshold,
  yHigh,
  domain,
  pointsA,
  pointsB,
  stepA,
  stepB,
  latestA,
  latestB,
  sideA,
  sideB,
  mappedA,
  mappedB,
  activeMs,
  cursorPct,
  showMore,
  onToggleMore,
  cpuUnavailableA,
  cpuUnavailableB,
  sliderCount,
  sliderIndex,
  sliderValueText,
  onPlotClick,
  onKeyDown,
}: RowProps) {
  const gradId = useId()
  const yLow = 0

  const extractedA = useMemo(
    () => extractRuns(pointsA, spec.primaryField, stepA),
    [pointsA, spec.primaryField, stepA],
  )
  const extractedB = useMemo(
    () => extractRuns(pointsB, spec.primaryField, stepB),
    [pointsB, spec.primaryField, stepB],
  )

  const pathA = useMemo(
    () => buildLinePath(extractedA.runs, domain.start, domain.span, yLow, yHigh),
    [extractedA.runs, domain.start, domain.span, yHigh],
  )
  const pathB = useMemo(
    () => buildLinePath(extractedB.runs, domain.start, domain.span, yLow, yHigh),
    [extractedB.runs, domain.start, domain.span, yHigh],
  )
  const diffPath = useMemo(
    () => buildDifferenceAreaPath(extractedA.runs, extractedB.runs, domain.start, domain.span, yLow, yHigh),
    [extractedA.runs, extractedB.runs, domain.start, domain.span, yHigh],
  )

  const secondaryPaths = useMemo(() => {
    if (!showMore || !spec.secondaryFields?.length) return []
    return spec.secondaryFields.flatMap((sf, sIdx) => [
      {
        key: `a-${sf.field}`,
        side: 'a' as const,
        dash: sIdx === 0 ? '4 3' : '2 3',
        d: buildLinePath(extractRuns(pointsA, sf.field, stepA).runs, domain.start, domain.span, yLow, yHigh),
      },
      {
        key: `b-${sf.field}`,
        side: 'b' as const,
        dash: sIdx === 0 ? '4 3' : '2 3',
        d: buildLinePath(extractRuns(pointsB, sf.field, stepB).runs, domain.start, domain.span, yLow, yHigh),
      },
    ])
  }, [showMore, spec.secondaryFields, pointsA, pointsB, stepA, stepB, domain.start, domain.span, yHigh])

  const valA = sideA.runtimeError || sideA.runtimeLoading
    ? null
    : readHostValue(pointsA, latestA, spec.primaryField, mappedA.at, mappedA.outside)
  const valB = sideB.runtimeError || sideB.runtimeLoading
    ? null
    : readHostValue(pointsB, latestB, spec.primaryField, mappedB.at, mappedB.outside)

  const toneA = thresholdTone(valA, threshold)
  const toneB = thresholdTone(valB, threshold)
  const breachA = toneA === 'critical' || toneA === 'alert' || toneA === 'notice'
  const breachB = toneB === 'critical' || toneB === 'alert' || toneB === 'notice'

  const yPos = (v: number) => 100 - ((Math.max(yLow, Math.min(yHigh, v)) - yLow) / Math.max(1e-6, yHigh - yLow)) * 100
  const alertY = threshold.alert < yHigh * 0.99 ? yPos(threshold.alert) : null
  const criticalY = threshold.critical < yHigh * 0.99 ? yPos(threshold.critical) : null
  const warnY = threshold.warning < yHigh * 0.99 ? yPos(threshold.warning) : null

  // Dot Y position at hovered/pinned timestamp or latest resting sample
  const dotY = (points: readonly ComparePoint[], val: number | null, mapped: { at: string | null; outside: boolean }): number | null => {
    if (mapped.outside) return null
    if (finite(val)) return yPos(val)
    if (activeMs == null) return null
    const idx = nearestPointIndex(points, activeMs)
    const pt = idx >= 0 ? points[idx] : undefined
    const pv = pt ? pt[spec.primaryField] : null
    return finite(pv) ? yPos(pv) : null
  }
  const hoverDotYA = activeMs != null && !sideA.runtimeError ? dotY(pointsA, valA, mappedA) : null
  const hoverDotYB = activeMs != null && !sideB.runtimeError ? dotY(pointsB, valB, mappedB) : null

  const endDotA = extractedA.lastPoint ? {
    x: ((extractedA.lastPoint.t - domain.start) / domain.span) * 100,
    y: yPos(extractedA.lastPoint.v),
  } : null
  const endDotB = extractedB.lastPoint ? {
    x: ((extractedB.lastPoint.t - domain.start) / domain.span) * 100,
    y: yPos(extractedB.lastPoint.v),
  } : null

  // Union of gaps for hatching (only show voids that are meaningfully visible >= 1% of span)
  const visibleGaps = useMemo(() => {
    const out: Array<{ left: number; width: number }> = []
    for (const [gStart, gEnd] of [...extractedA.gaps, ...extractedB.gaps]) {
      const left = Math.max(0, ((gStart - domain.start) / domain.span) * 100)
      const right = Math.min(100, ((gEnd - domain.start) / domain.span) * 100)
      if (right - left >= 0.8) out.push({ left, width: right - left })
    }
    return out
  }, [extractedA.gaps, extractedB.gaps, domain.start, domain.span])

  const secondaryReadout = useMemo(() => {
    if (!showMore || !spec.secondaryFields?.length) return null
    return spec.secondaryFields.map((sf) => {
      const a = sideA.runtimeError || sideA.runtimeLoading ? null : readHostValue(pointsA, latestA, sf.field, mappedA.at, mappedA.outside)
      const b = sideB.runtimeError || sideB.runtimeLoading ? null : readHostValue(pointsB, latestB, sf.field, mappedB.at, mappedB.outside)
      return `${sf.label} ${formatMetricValue(a, spec.unit)} / ${formatMetricValue(b, spec.unit)}`
    }).join(' · ')
  }, [showMore, spec, sideA.runtimeError, sideA.runtimeLoading, sideB.runtimeError, sideB.runtimeLoading, pointsA, pointsB, latestA, latestB, mappedA, mappedB])

  const bothEmpty = !sideA.runtimeLoading && !sideB.runtimeLoading && !sideA.runtimeError && !sideB.runtimeError && !pathA && !pathB
  const lastSampleA = lastHostSamplePoint(pointsA)
  const lastSampleB = lastHostSamplePoint(pointsB)
  const axisTopLabel = spec.unit === '%' ? '100%' : String(Number(yHigh.toFixed(yHigh < 10 ? 1 : 0)))
  const axisMidLabel = spec.unit === '%' ? '50%' : String(Number((yHigh / 2).toFixed(yHigh < 10 ? 1 : 0)))

  return (
    <div className="cmp-row cmp-row--metric" aria-label={spec.title}>
      <div className="cmp-col-meta">
        <div className="cmp-metric-head">
          <span className="cmp-metric-name">{spec.title}</span>
          {spec.secondaryFields?.length ? (
            <button
              type="button"
              className={cx('btn sm ghost cmp-more-btn', showMore && 'is-on')}
              aria-pressed={showMore}
              onClick={onToggleMore}
            >
              更多线
            </button>
          ) : null}
        </div>
        <span className="cmp-metric-sub">{thresholdCaption(spec, threshold)}</span>
        {cpuUnavailableA || cpuUnavailableB ? (
          <span className="cmp-metric-warn">
            {cpuUnavailableA && cpuUnavailableB ? 'A/B CPU 采样不可用' : cpuUnavailableA ? 'A CPU 采样不可用' : 'B CPU 采样不可用'}
          </span>
        ) : null}
      </div>

      {/* a11y-allow-nonsemantic-click: keyboard-complete-row */}
      <div
        className="cmp-col-plot cmp-plot"
        role="slider"
        tabIndex={0}
        aria-label={`${spec.title} 双主机对比曲线，方向键移动时刻`}
        aria-valuemin={0}
        aria-valuemax={Math.max(0, sliderCount - 1)}
        aria-valuenow={sliderIndex}
        aria-valuetext={sliderValueText}
        onClick={onPlotClick}
        onKeyDown={onKeyDown}
      >
        <span className="cmp-y-tick cmp-y-tick--top mono" aria-hidden="true">{axisTopLabel}</span>
        <span className="cmp-y-tick cmp-y-tick--mid mono" aria-hidden="true">{axisMidLabel}</span>

        {visibleGaps.map((g, i) => (
          <span key={i} className="cmp-gap" {...visualAttrs({ left: `${g.left}%`, width: `${g.width}%` })} aria-hidden="true" />
        ))}

        {bothEmpty && !lastSampleA && !lastSampleB ? (
          <span className="cmp-plot-empty">该窗口没有样本</span>
        ) : (
          <svg viewBox="0 0 100 100" preserveAspectRatio="none" aria-hidden="true">
            <defs>
              <linearGradient id={`${gradId}-a`} gradientUnits="userSpaceOnUse" x1="0" y1="0" x2="0" y2="100">
                {criticalY != null ? <stop offset={`${criticalY}%`} stopColor="var(--t-critical)" /> : null}
                {criticalY != null ? <stop offset={`${criticalY}%`} stopColor={alertY != null ? 'var(--t-alert)' : 'var(--chart-1)'} /> : null}
                {alertY != null ? <stop offset={`${alertY}%`} stopColor="var(--t-alert)" /> : null}
                {alertY != null ? <stop offset={`${alertY}%`} stopColor="var(--chart-1)" /> : null}
                {alertY == null && criticalY == null ? <stop offset="0%" stopColor="var(--chart-1)" /> : null}
              </linearGradient>
              <linearGradient id={`${gradId}-b`} gradientUnits="userSpaceOnUse" x1="0" y1="0" x2="0" y2="100">
                {criticalY != null ? <stop offset={`${criticalY}%`} stopColor="var(--t-critical)" /> : null}
                {criticalY != null ? <stop offset={`${criticalY}%`} stopColor={alertY != null ? 'var(--t-alert)' : 'var(--chart-2)'} /> : null}
                {alertY != null ? <stop offset={`${alertY}%`} stopColor="var(--t-alert)" /> : null}
                {alertY != null ? <stop offset={`${alertY}%`} stopColor="var(--chart-2)" /> : null}
                {alertY == null && criticalY == null ? <stop offset="0%" stopColor="var(--chart-2)" /> : null}
              </linearGradient>
            </defs>

            {/* Threshold dashed lines */}
            {warnY != null && alertY == null ? (
              <path className="cmp-limit is-warn" d={`M0 ${warnY.toFixed(2)}H100`} vectorEffect="non-scaling-stroke" />
            ) : null}
            {alertY != null ? (
              <path className="cmp-limit is-alert" d={`M0 ${alertY.toFixed(2)}H100`} vectorEffect="non-scaling-stroke" />
            ) : null}
            {criticalY != null ? (
              <path className="cmp-limit is-crit" d={`M0 ${criticalY.toFixed(2)}H100`} vectorEffect="non-scaling-stroke" />
            ) : null}

            {/* Difference fill between A and B */}
            {diffPath ? <path className="cmp-diff-area" d={diffPath} /> : null}

            {/* Optional secondary series (40% opacity thin dashed) */}
            {secondaryPaths.map((sp) => (
              sp.d ? (
                <path
                  key={sp.key}
                  d={sp.d}
                  className={cx('cmp-secondary', sp.side === 'a' ? 'is-a' : 'is-b')}
                  strokeDasharray={sp.dash}
                  vectorEffect="non-scaling-stroke"
                />
              ) : null
            ))}

            {/* Primary curves */}
            {pathB ? <path className="cmp-line" d={pathB} stroke={`url(#${gradId}-b)`} vectorEffect="non-scaling-stroke" /> : null}
            {pathA ? <path className="cmp-line" d={pathA} stroke={`url(#${gradId}-a)`} vectorEffect="non-scaling-stroke" /> : null}
          </svg>
        )}

        {/* Resting latest dots when not hovering */}
        {cursorPct == null ? (
          <>
            {endDotB && !sideB.runtimeError ? (
              <span className="cmp-dot is-b" {...visualAttrs({ left: `${endDotB.x}%`, top: `${endDotB.y}%`, background: breachB ? toneVar(toneB) : 'var(--chart-2)' })} aria-hidden="true" />
            ) : null}
            {endDotA && !sideA.runtimeError ? (
              <span className="cmp-dot is-a" {...visualAttrs({ left: `${endDotA.x}%`, top: `${endDotA.y}%`, background: breachA ? toneVar(toneA) : 'var(--chart-1)' })} aria-hidden="true" />
            ) : null}
          </>
        ) : (
          <span className="cmp-cursor" {...visualAttrs({ left: `${cursorPct}%` })} aria-hidden="true">
            {hoverDotYB != null ? <em {...visualAttrs({ top: `${hoverDotYB}%`, background: breachB ? toneVar(toneB) : 'var(--chart-2)' })} /> : null}
            {hoverDotYA != null ? <em {...visualAttrs({ top: `${hoverDotYA}%`, background: breachA ? toneVar(toneA) : 'var(--chart-1)' })} /> : null}
          </span>
        )}
      </div>

      {/* Right readout column (212px) */}
      <div className="cmp-col-read cmp-readouts">
        <div className="cmp-read-line">
          <span className="cmp-read-tag">
            <i className="cmp-swatch cmp-swatch--a" />
            <span>A</span>
          </span>
          {sideA.runtimeLoading ? (
            <span className="cmp-read-status">读取中…</span>
          ) : sideA.runtimeError ? (
            <span className="cmp-read-err">
              读取失败
              <Button variant="ghost" size="sm" onClick={sideA.retryRuntime}>重试</Button>
            </span>
          ) : mappedA.outside ? (
            <span className="cmp-read-status" title={OUTSIDE_TITLE}>{OUTSIDE_LABEL}</span>
          ) : (
            <span className="cmp-read-val mono" {...visualAttrs(breachA ? { color: toneVar(toneA) } : undefined)}>
              {formatMetricValue(valA, spec.unit)}
            </span>
          )}
        </div>

        <div className="cmp-read-line">
          <span className="cmp-read-tag">
            <i className="cmp-swatch cmp-swatch--b" />
            <span>B</span>
          </span>
          {sideB.runtimeLoading ? (
            <span className="cmp-read-status">读取中…</span>
          ) : sideB.runtimeError ? (
            <span className="cmp-read-err">
              读取失败
              <Button variant="ghost" size="sm" onClick={sideB.retryRuntime}>重试</Button>
            </span>
          ) : mappedB.outside ? (
            <span className="cmp-read-status" title={OUTSIDE_TITLE}>{OUTSIDE_LABEL}</span>
          ) : (
            <span className="cmp-read-val mono" {...visualAttrs(breachB ? { color: toneVar(toneB) } : undefined)}>
              {formatMetricValue(valB, spec.unit)}
            </span>
          )}
        </div>

        <div className="cmp-read-delta">
          {formatDeltaLine(valA, valB, spec.unit)}
        </div>
        {secondaryReadout ? (
          <div className="cmp-read-extra mono" title={secondaryReadout}>
            {secondaryReadout}
          </div>
        ) : null}
      </div>
    </div>
  )
}
