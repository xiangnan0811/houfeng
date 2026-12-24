import { useCallback, useEffect, useMemo, useState } from 'react'
import { Link, useLocation, useSearchParams } from 'react-router-dom'

import { ObservabilityNotice } from '../components/observability'
import { Hostname, SegmentedControl } from '../components/atoms'
import { timeWindowLabel } from '../components/monitoring-detail/metricSeries'
import { TIME_WINDOW_ITEMS } from './monitoring-detail/monitoringDetailConstants'
import { isEligibleHostSample, parseTimeWindow, runtimeFactsMatchWindow } from './monitoring-detail/runtimeObservation'
import type { TimeWindow } from './monitoring-detail/types'
import { PageState } from '../components/PageState'
import { DEFAULT_THRESHOLDS, resolveThresholds, type MetricThresholds } from '../config/thresholds'
import { READ_ONLY_PREVIEW } from '../lib/readOnlyPreview'
import { ApiError, getMonitoringInstance, getMonitoringInstanceRuntimeFacts, getSettings } from '../lib/api'
import type { MonitoringInstanceRecord, MonitoringInstanceRuntimeFacts } from '../lib/types'
import { MonitoringCompareMetrics } from './monitoring-compare/MonitoringCompareMetrics'
import { niceMax } from './monitoring-detail/monitoringDetailScale'
import {
  monitoringInstanceAttentionBadges,
  monitoringInstanceHasHeartbeatEvidence,
  monitoringIssueSummary,
} from './monitoring/monitoringHelpers'
import { resolveMonitoringListHref } from './monitoring/monitoringListUrl'
import {
  formatMonitoringInstanceLocation,
  formatMonitoringInstanceProvider,
  withReturnVPSQuery,
} from './monitoring-detail/monitoringDetailHelpers'
import './monitoring-detail/MonitoringDetailWorkspace.css'

type SourceState<T> = {
  loading: boolean
  error: string | null
  value: T | null
}

type MonitoringInstanceState = {
  identityLoading: boolean
  identityError: string | null
  monitoringInstance: MonitoringInstanceRecord | null
  runtimeLoading: boolean
  runtimeError: string | null
  runtimeFacts: MonitoringInstanceRuntimeFacts | null
  retryIdentity: () => void
  retryRuntime: () => void
}

type StoredSource<T> = SourceState<T> & { monitoringInstanceId: string; load: (id: string) => Promise<T> }
const COMPARE_WINDOWS = TIME_WINDOW_ITEMS.filter((item) => item.value !== 'realtime')

const LOADING_SOURCE = { loading: true, error: null, value: null } as const

type CompareSide = 'left' | 'right'

function formatMonitoringLoadError(error: unknown): string {
  if (error instanceof ApiError && error.status === 404) return '监控实例不存在'
  if (error instanceof Error) return error.message
  return '加载失败'
}

// Identity and the runtime snapshot load and retry independently: a runtime retry never
// re-reads or unmounts a healthy identity, and an identity retry never discards loaded metrics.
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
    return () => { cancelled = true }
  }, [monitoringInstanceId, reloadKey, load])

  if (!monitoringInstanceId || state?.monitoringInstanceId !== monitoringInstanceId || state.load !== load) {
    return { ...LOADING_SOURCE, retry }
  }
  return { loading: state.loading, error: state.error, value: state.value, retry }
}

function useMonitoringInstanceData(monitoringInstanceId: string | null, timeWindow: TimeWindow): MonitoringInstanceState {
  const identity = useMonitoringSource(monitoringInstanceId, getMonitoringInstance)
  const loadRuntime = useCallback(async (id: string) => {
    const facts = await getMonitoringInstanceRuntimeFacts(id, timeWindow)
    if (facts.monitoring_instance_id !== id || !runtimeFactsMatchWindow(facts, timeWindow)) throw new Error('运行指标与所选实例或时间窗口不符。')
    return facts
  }, [timeWindow])
  const runtime = useMonitoringSource(monitoringInstanceId, loadRuntime)

  if (!monitoringInstanceId) {
    return {
      identityLoading: false,
      identityError: '缺少监控实例 ID',
      monitoringInstance: null,
      runtimeLoading: false,
      runtimeError: null,
      runtimeFacts: null,
      retryIdentity: identity.retry,
      retryRuntime: runtime.retry,
    }
  }

  return {
    identityLoading: identity.loading,
    identityError: identity.error,
    monitoringInstance: identity.value,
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

  const [hoveredAt, setHoveredAt] = useState<string | null>(null)
  const [thresholds, setThresholds] = useState<MetricThresholds>(DEFAULT_THRESHOLDS)

  const monitoringInstanceA = useMonitoringInstanceData(idA, timeWindow)
  const monitoringInstanceB = useMonitoringInstanceData(idB, timeWindow)

  useEffect(() => {
    if (!idsReady) return
    let cancelled = false
    getSettings()
      .then((settings) => {
        if (cancelled) return
        setThresholds(resolveThresholds(settings.incident_defaults))
      })
      .catch(() => {
        if (cancelled) return
        setThresholds(DEFAULT_THRESHOLDS)
      })
    return () => { cancelled = true }
  }, [idsReady])

  const sharedLoadYMax = useMemo(() => {
    const points = [
      ...(monitoringInstanceA.runtimeFacts?.host_metric_points ?? []),
      ...(monitoringInstanceB.runtimeFacts?.host_metric_points ?? []),
    ]
    let maxVal: number | undefined
    for (const point of points) {
      for (const value of [point.load_1, point.load_5, point.load_15]) {
        if (value != null && Number.isFinite(value)) {
          maxVal = maxVal === undefined ? value : Math.max(maxVal, value)
        }
      }
    }
    return maxVal === undefined ? undefined : niceMax(maxVal * 1.15)
  }, [monitoringInstanceA.runtimeFacts, monitoringInstanceB.runtimeFacts])

  const nameA = monitoringInstanceA.monitoringInstance?.display_name
  const nameB = monitoringInstanceB.monitoringInstance?.display_name
  const title = nameA && nameB ? `${nameA} · ${nameB}` : '监控实例对比'

  if (!hasEnoughRawIds) {
    return (
      <PageState
        kind="empty"
        eyebrow="监控实例对比"
        title="需要选择 2 个监控实例"
        description="请先在监控实例列表勾选两个监控实例，再进入 A / B 指标对比。"
        action={<Link className="btn md secondary" to={listHref} state={location.state}>返回监控实例列表</Link>}
      />
    )
  }

  if (selfComparison) {
    return (
      <PageState
        kind="empty"
        eyebrow="监控实例对比"
        title="请选择两个不同的监控实例"
        description="不能将同一监控实例与自身对比，请返回监控实例列表重新选择两个不同的监控实例。"
        action={<Link className="btn md secondary" to={listHref} state={location.state}>返回监控实例列表</Link>}
      />
    )
  }

  return (
    <div className="page monitoring-compare">
      <header className="monitoring-compare__head">
        <div>
          <h1>{title}</h1>
          <p className="monitoring-compare__sub">
            {timeWindowLabel(timeWindow)}
            {READ_ONLY_PREVIEW ? ' · 只读预览' : ''}
          </p>
        </div>
        <div className="monitoring-detail-window-tabs">
          <SegmentedControl label="对比时间窗口" items={COMPARE_WINDOWS} value={timeWindow} onChange={(next) => {
            const params = new URLSearchParams(searchParams)
            if (next === '24h') params.delete('window')
            else params.set('window', next)
            setHoveredAt(null)
            setSearchParams(params, { state: location.state })
          }} />
        </div>
        <Link className="btn sm ghost" to={listHref} state={location.state}>返回监控实例列表</Link>
      </header>
      <div className="monitoring-compare__columns">
        <ComparePane
          state={monitoringInstanceA}
          side="left"
          timeWindow={timeWindow}
          hoveredAt={hoveredAt}
          onHoverAtChange={setHoveredAt}
          thresholds={thresholds}
          loadYMax={sharedLoadYMax}
        />
        <ComparePane
          state={monitoringInstanceB}
          side="right"
          timeWindow={timeWindow}
          hoveredAt={hoveredAt}
          onHoverAtChange={setHoveredAt}
          thresholds={thresholds}
          loadYMax={sharedLoadYMax}
        />
      </div>
    </div>
  )
}

function sideLabel(side: CompareSide): 'A' | 'B' {
  return side === 'left' ? 'A' : 'B'
}

function ComparePane({
  state,
  timeWindow,
  side,
  hoveredAt,
  onHoverAtChange,
  thresholds,
  loadYMax,
}: {
  state: MonitoringInstanceState
  timeWindow: TimeWindow
  side: CompareSide
  hoveredAt: string | null
  onHoverAtChange: (at: string | null) => void
  thresholds: MetricThresholds
  loadYMax: number | undefined
}) {
  const location = useLocation()
  const [searchParams] = useSearchParams()
  const label = sideLabel(side)
  const listHref = resolveMonitoringListHref(location.state)

  if (!state.monitoringInstance && state.identityLoading) {
    return (
      <section className="monitoring-compare-pane" aria-label={`${label} 监控实例`}>
        <PageState
          kind="loading"
          title={`${label} 读取中`}
          description={`正在读取身份与${timeWindowLabel(timeWindow)}运行事实。`}
          surface="empty"
          compact
        />
      </section>
    )
  }

  if (state.identityError || !state.monitoringInstance) {
    return (
      <section className="monitoring-compare-pane" aria-label={`${label} 监控实例`}>
        <PageState
          kind="error"
          title={`${label} 监控实例不可用`}
          description="当前监控实例无法参与对比，请重试或返回监控实例列表重新选择。"
          technicalSummary={state.identityError ?? '监控实例不可用'}
          surface="empty"
          compact
          action={(
            <>
              <button type="button" className="btn sm secondary" onClick={state.retryIdentity}>重试</button>
              <Link className="btn sm ghost" to={listHref} state={location.state}>返回监控实例列表重新选择</Link>
            </>
          )}
        />
      </section>
    )
  }

  const monitoringInstance = state.monitoringInstance
  const facts = state.runtimeFacts
  const detailTo = withReturnVPSQuery(
    `/monitoring/${monitoringInstance.monitoring_instance_id}${timeWindow === '24h' ? '' : `?window=${timeWindow}`}`,
    searchParams.get('return_vps'),
  )
  const provider = formatMonitoringInstanceProvider(monitoringInstance.provider)
  const locationText = formatMonitoringInstanceLocation(monitoringInstance.region, monitoringInstance.city)
  const notice = compareNotice(monitoringInstance)

  return (
    <section className="monitoring-compare-pane" aria-label={`${label} ${monitoringInstance.display_name}`}>
      <header className="monitoring-compare-pane__identity">
        <div className="monitoring-compare-pane__title">
          <span className="monitoring-compare-pane__side">{label}</span>
          <Link className="text-link monitoring-compare-pane__name" to={detailTo} state={location.state}>
            {monitoringInstance.display_name}
          </Link>
        </div>
        <dl className="monitoring-compare-pane__facts">
          {provider ? (
            <div>
              <dt>服务商</dt>
              <dd>{provider}</dd>
            </div>
          ) : null}
          {locationText ? (
            <div>
              <dt>位置</dt>
              <dd>{locationText}</dd>
            </div>
          ) : null}
          {monitoringInstance.group ? (
            <div>
              <dt>分组</dt>
              <dd>{monitoringInstance.group}</dd>
            </div>
          ) : null}
          <div>
            <dt>ID</dt>
            <dd><Hostname>{monitoringInstance.monitoring_instance_id}</Hostname></dd>
          </div>
        </dl>
      </header>
      {notice ? (
        <div className="monitoring-compare-pane__notice">
          <ObservabilityNotice
            tone={notice.tone}
            mark={notice.mark}
            title={notice.title}
            role={notice.tone === 'maintenance' || notice.tone === 'offline' ? 'status' : 'alert'}
            action={(
              <Link className="btn sm secondary" to={detailTo} state={location.state}>打开详情</Link>
            )}
          />
        </div>
      ) : null}
      {facts && !state.runtimeError ? (
        <MonitoringCompareMetrics
          metricPoints={facts.host_metric_points ?? []}
          latestSample={isEligibleHostSample(facts.latest_host_sample, monitoringInstance.monitoring_instance_id, { allowBackfilled: true }) ? facts.latest_host_sample : null}
          historyWindows={facts.history_windows}
          heartbeatHistory={facts.heartbeat_history}
          timeWindow={timeWindow}
          hoveredAt={hoveredAt}
          onHoverAtChange={onHoverAtChange}
          thresholds={thresholds}
          {...(loadYMax === undefined ? {} : { loadYMax })}
          {...(facts.window === undefined ? {} : { window: facts.window })}
        />
      ) : state.runtimeLoading ? (
        <PageState
          kind="loading"
          title="指标读取中"
          description={`正在读取${timeWindowLabel(timeWindow)}运行事实。`}
          surface="empty"
          compact
        />
      ) : (
        <PageState
          kind="error"
          title="指标不可用"
          description="当前监控实例没有可用于对比的主机指标。"
          technicalSummary={state.runtimeError ?? '指标不可用'}
          surface="empty"
          compact
          action={<button type="button" className="btn sm ghost" onClick={state.retryRuntime}>重试</button>}
        />
      )}
    </section>
  )
}

function compareNotice(monitoringInstance: MonitoringInstanceRecord): {
  tone: 'critical' | 'alert' | 'notice' | 'maintenance' | 'offline'
  mark: string
  title: string
} | null {
  const badges = monitoringInstanceAttentionBadges(
    monitoringInstance,
    monitoringInstanceHasHeartbeatEvidence(monitoringInstance),
  )
  const summary = monitoringIssueSummary(monitoringInstance)
  const health = badges.find((badge) => badge.label === '严重' || badge.label === '告警' || badge.label === '关注')
  if (health) {
    return {
      tone: health.label === '严重' ? 'critical' : health.label === '关注' ? 'notice' : 'alert',
      mark: health.label,
      title: summary && summary !== health.label ? summary : '存在活跃异常',
    }
  }
  const control = badges[0]
  if (!control) return null
  if (control.label === '维护中') return { tone: 'maintenance', mark: '维护中', title: '观测继续，异常通知已抑制' }
  if (control.label === '暂停') return { tone: 'offline', mark: '暂停', title: '监控已暂停' }
  if (control.label === '未绑定') return { tone: 'alert', mark: '未绑定', title: '尚未接入 agent' }
  if (control.label === '等待绑定确认') return { tone: 'alert', mark: '待确认', title: '绑定冲突待确认' }
  if (control.label === '未知') return { tone: 'alert', mark: '未收到心跳', title: '还没有来自这台主机的心跳' }
  return { tone: 'alert', mark: control.label, title: summary || control.label }
}
