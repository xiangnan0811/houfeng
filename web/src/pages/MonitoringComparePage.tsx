import { useCallback, useEffect, useState } from 'react'
import { Link, useLocation, useSearchParams } from 'react-router-dom'

import { Button, SegmentedControl } from '../components/atoms'
import { timeWindowLabel } from '../components/monitoring-detail/metricSeries'
import { DEFAULT_THRESHOLDS, resolveThresholds, type MetricThresholds } from '../config/thresholds'
import { ApiError, getMonitoringInstance, getMonitoringInstanceRuntimeFacts, getSettings } from '../lib/api'
import { READ_ONLY_PREVIEW } from '../lib/readOnlyPreview'
import { cx, Icon, PageHead, Panel, State } from '../ui'
import { TIME_WINDOW_ITEMS } from './monitoring-detail/monitoringDetailConstants'
import {
  formatMonitoringInstanceLocation,
  formatMonitoringInstanceProvider,
  withReturnVPSQuery,
} from './monitoring-detail/monitoringDetailHelpers'
import { parseTimeWindow, runtimeFactsMatchWindow } from './monitoring-detail/runtimeObservation'
import type { TimeWindow } from './monitoring-detail/types'
import { resolveMonitoringListHref } from './monitoring/monitoringListUrl'
import { MonitoringCompareBoard, type CompareSideData } from './monitoring-compare/MonitoringCompareBoard'
import { resolveCompareHostStatus } from './monitoring-compare/compareModel'
import './monitoring-compare/compare.css'

type SourceState<T> = {
  loading: boolean
  error: string | null
  value: T | null
}

type StoredSource<T> = SourceState<T> & { monitoringInstanceId: string; load: (id: string) => Promise<T> }

const COMPARE_WINDOWS = TIME_WINDOW_ITEMS.filter((item) => item.value !== 'realtime')
const LOADING_SOURCE = { loading: true, error: null, value: null } as const

function formatMonitoringLoadError(error: unknown): string {
  if (error instanceof ApiError && error.status === 404) return '监控实例不存在'
  if (error instanceof Error) return error.message
  return '加载失败'
}

// Identity and runtime load and retry independently so a runtime retry never discards a healthy identity.
function useMonitoringSource<T>(
  monitoringInstanceId: string | null,
  load: (monitoringInstanceId: string) => Promise<T>,
): SourceState<T> & { retry: () => void } {
  const [reloadKey, setReloadKey] = useState(0)
  const [state, setState] = useState<StoredSource<T> | null>(null)

  const retry = useCallback(() => {
    setState((current) => (current ? { ...current, loading: true, error: null } : current))
    setReloadKey((current) => current + 1)
  }, [])

  useEffect(() => {
    if (!monitoringInstanceId) return
    let cancelled = false
    load(monitoringInstanceId).then(
      (value) => {
        if (cancelled) return
        setState({ monitoringInstanceId, load, loading: false, error: null, value })
      },
      (error: unknown) => {
        if (cancelled) return
        setState({ monitoringInstanceId, load, loading: false, error: formatMonitoringLoadError(error), value: null })
      },
    )
    return () => {
      cancelled = true
    }
  }, [monitoringInstanceId, reloadKey, load])

  if (!monitoringInstanceId || state?.monitoringInstanceId !== monitoringInstanceId || state.load !== load) {
    return { ...LOADING_SOURCE, retry }
  }
  return { loading: state.loading, error: state.error, value: state.value, retry }
}

function useCompareSide(
  side: 'A' | 'B',
  monitoringInstanceId: string | null,
  timeWindow: TimeWindow,
): CompareSideData {
  const identity = useMonitoringSource(monitoringInstanceId, getMonitoringInstance)
  const loadRuntime = useCallback(async (id: string) => {
    const facts = await getMonitoringInstanceRuntimeFacts(id, timeWindow)
    if (facts.monitoring_instance_id !== id || !runtimeFactsMatchWindow(facts, timeWindow)) {
      throw new Error('运行指标与所选实例或时间窗口不符。')
    }
    return facts
  }, [timeWindow])
  const runtime = useMonitoringSource(monitoringInstanceId, loadRuntime)

  if (!monitoringInstanceId) {
    return {
      side,
      instance: null,
      identityLoading: false,
      identityError: '缺少监控实例 ID',
      runtimeLoading: false,
      runtimeError: null,
      runtimeFacts: null,
      retryIdentity: identity.retry,
      retryRuntime: runtime.retry,
    }
  }

  return {
    side,
    instance: identity.value,
    identityLoading: identity.loading,
    identityError: identity.error,
    runtimeLoading: runtime.loading,
    runtimeError: runtime.error,
    runtimeFacts: runtime.value,
    retryIdentity: identity.retry,
    retryRuntime: runtime.retry,
  }
}

export function MonitoringComparePage() {
  const location = useLocation()
  const [searchParams, setSearchParams] = useSearchParams()
  const requested = parseTimeWindow(searchParams.get('window'))
  const timeWindow = requested === 'realtime' ? '24h' : requested
  const rawIds = searchParams.getAll('id').map((id) => id.trim()).filter(Boolean)
  const uniqueIds = Array.from(new Set(rawIds))
  const hasEnoughRawIds = rawIds.length >= 2
  const selfComparison = hasEnoughRawIds && uniqueIds.length < 2
  const idsReady = !selfComparison && uniqueIds.length >= 2
  const idA = idsReady ? (uniqueIds[0] ?? null) : null
  const idB = idsReady ? (uniqueIds[1] ?? null) : null
  const listHref = resolveMonitoringListHref(location.state)

  const compareKey = `${timeWindow}|${idA ?? ''}|${idB ?? ''}`
  const [hoveredAt, setHoveredAt] = useState<string | null>(null)
  const [prevCompareKey, setPrevCompareKey] = useState(compareKey)
  if (prevCompareKey !== compareKey) {
    setPrevCompareKey(compareKey)
    if (hoveredAt !== null) setHoveredAt(null)
  }
  const activeHoveredAt = prevCompareKey === compareKey ? hoveredAt : null

  const [infoOpen, setInfoOpen] = useState(false)
  const [thresholds, setThresholds] = useState<MetricThresholds>(DEFAULT_THRESHOLDS)
  const [staleMs, setStaleMs] = useState(300_000)
  const [nowMs] = useState(() => Date.now())

  const sideA = useCompareSide('A', idA, timeWindow)
  const sideB = useCompareSide('B', idB, timeWindow)

  useEffect(() => {
    if (!idsReady) return
    let cancelled = false
    getSettings()
      .then((settings) => {
        if (cancelled) return
        setThresholds(resolveThresholds(settings.incident_defaults))
        const interval = settings.incident_defaults?.heartbeat_interval_seconds
        const missed = settings.incident_defaults?.stale_threshold_intervals
        if (interval && missed) setStaleMs(interval * missed * 1000)
      })
      .catch(() => {
        if (cancelled) return
        setThresholds(DEFAULT_THRESHOLDS)
      })
    return () => {
      cancelled = true
    }
  }, [idsReady])

  function handleWindowChange(next: TimeWindow) {
    const params = new URLSearchParams(searchParams)
    if (next === '24h') params.delete('window')
    else params.set('window', next)
    setHoveredAt(null)
    setSearchParams(params, { state: location.state })
  }

  const head = (
    <PageHead
      title="监控对比"
      meta={READ_ONLY_PREVIEW ? `${timeWindowLabel(timeWindow)} · 只读预览` : timeWindowLabel(timeWindow)}
      actions={
        <>
          <Link className="btn sm ghost" to={listHref} state={location.state}>
            返回监控实例列表
          </Link>
          <SegmentedControl
            label="对比时间窗口"
            items={COMPARE_WINDOWS}
            value={timeWindow}
            onChange={handleWindowChange}
          />
        </>
      }
    />
  )

  if (!hasEnoughRawIds || selfComparison) {
    return (
      <div className="hf-page cmp-page">
        {head}
        <Panel flush className="cmp-objects">
          <div className="cmp-objects__grid">
            <div className="cmp-obj cmp-obj--empty">
              <i className="cmp-swatch cmp-swatch--a" />
              <span className="hf-dim">未选择主机 A</span>
            </div>
            <div className="cmp-obj cmp-obj--empty">
              <i className="cmp-swatch cmp-swatch--b" />
              <span className="hf-dim">{selfComparison ? '不能与同一台主机对比' : '未选择主机 B'}</span>
            </div>
          </div>
        </Panel>
        <Panel className="cmp-empty-panel">
          <p className="cmp-empty-panel__text">
            {selfComparison
              ? '不能将同一台监控实例与自身对比，请选择两台不同的主机。'
              : '需要选择两台监控实例，才能在同一时间轴上对比资源趋势与心跳。'}
          </p>
          <Link className="btn sm primary" to={listHref} state={location.state}>
            去选择主机
          </Link>
        </Panel>
      </div>
    )
  }

  return (
    <div className="hf-page cmp-page">
      {head}

      {/* Single 72px object strip divided in half */}
      <Panel flush className="cmp-objects" aria-label="对比对象">
        <div className="cmp-objects__grid">
          <ObjectHalf
            sideData={sideA}
            timeWindow={timeWindow}
            returnVPS={searchParams.get('return_vps')}
            listHref={listHref}
            nowMs={nowMs}
            staleMs={staleMs}
          />
          <ObjectHalf
            sideData={sideB}
            timeWindow={timeWindow}
            returnVPS={searchParams.get('return_vps')}
            listHref={listHref}
            nowMs={nowMs}
            staleMs={staleMs}
          />
        </div>
      </Panel>

      {/* Main dual-line instrument */}
      <MonitoringCompareBoard
        timeWindow={timeWindow}
        sideA={sideA}
        sideB={sideB}
        thresholds={thresholds}
        hoveredAt={activeHoveredAt}
        onHoverAtChange={setHoveredAt}
        infoOpen={infoOpen}
        onToggleInfo={() => setInfoOpen((v) => !v)}
      />
    </div>
  )
}

function ObjectHalf({
  sideData,
  timeWindow,
  returnVPS,
  listHref,
  nowMs,
  staleMs,
}: {
  sideData: CompareSideData
  timeWindow: TimeWindow
  returnVPS: string | null
  listHref: string
  nowMs: number
  staleMs: number
}) {
  const location = useLocation()
  const { side, instance, identityLoading, identityError, retryIdentity } = sideData
  const swatchClass = side === 'A' ? 'cmp-swatch--a' : 'cmp-swatch--b'

  if (!instance && identityLoading) {
    return (
      <div className="cmp-obj cmp-obj--loading" aria-label={`${side} 监控实例读取中`}>
        <i className={cx('cmp-swatch', swatchClass)} />
        <span className="hf-dim">{side} 读取中…</span>
      </div>
    )
  }

  if (identityError || !instance) {
    return (
      <div className="cmp-obj cmp-obj--error" role="alert" aria-label={`${side} 监控实例不可用`}>
        <i className={cx('cmp-swatch', swatchClass)} />
        <div className="cmp-obj__main">
          <div className="cmp-obj__name">{side} 监控实例不可用</div>
          <div className="cmp-obj__sub">{identityError ?? '无法读取实例信息'}</div>
        </div>
        <div className="cmp-obj__actions">
          <Button variant="secondary" size="sm" onClick={retryIdentity}>重试</Button>
          <Link className="btn sm ghost" to={listHref} state={location.state}>重选</Link>
        </div>
      </div>
    )
  }

  const detailTo = withReturnVPSQuery(
    `/monitoring/${encodeURIComponent(instance.monitoring_instance_id)}${timeWindow === '24h' ? '' : `?window=${timeWindow}`}`,
    returnVPS,
  )
  const provider = formatMonitoringInstanceProvider(instance.provider)
  const loc = formatMonitoringInstanceLocation(instance.region, instance.city)
  const subtitle = [provider, loc].filter(Boolean).join(' · ') || '—'
  const status = resolveCompareHostStatus(instance, nowMs, staleMs)
  const titleHint = [
    instance.display_name,
    instance.group ? `分组 ${instance.group}` : null,
    `ID ${instance.monitoring_instance_id}`,
  ].filter(Boolean).join(' · ')

  return (
    <Link
      to={detailTo}
      state={location.state}
      className="cmp-obj cmp-obj--link"
      title={titleHint}
      aria-label={`${side} ${instance.display_name}，打开详情`}
    >
      <span className="cmp-obj__mark">
        <i className={cx('cmp-swatch cmp-swatch--lg', swatchClass)} />
        <span className="cmp-obj__side mono">{side}</span>
      </span>
      <span className="cmp-obj__main">
        <span className="cmp-obj__name hf-clip">{instance.display_name}</span>
        <span className="cmp-obj__sub hf-clip">{subtitle}</span>
      </span>
      <span className="cmp-obj__state">
        <State tone={status.tone} mark={status.mark}>{status.label}</State>
        {status.reason ? <span className="cmp-obj__reason hf-clip" title={status.reason}>{status.reason}</span> : null}
      </span>
      <Icon name="right" size={14} className="cmp-obj__chev" />
    </Link>
  )
}
