import { type FormEvent, useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useLocation, useNavigate, useSearchParams } from 'react-router-dom'

import { Icon, Notice, PageHead, Views } from '../ui'
import { Timestamp } from '../components/atoms'
import { PageState } from '../components/PageState'
import {
  ApiError,
  archiveTarget,
  createTarget,
  enterTargetMaintenance,
  exitTargetMaintenance,
  getTargetLifecycleReview,
  listTargetAssetContexts,
  listTargetSparklines,
  listTargets,
  pauseTarget,
  restoreTargetToPaused,
  resumeTarget,
} from '../lib/api'
import { requiresSharedImpactConfirmation } from '../lib/assetLifecycle'
import type { AssetContextForTarget, CreateTargetInput, TargetRecord, TargetSparklinesResponse } from '../lib/types'
import { useVisibleRefresh, type VisibleRefreshContext } from '../lib/useVisibleRefresh'
import { CreateTargetPanel } from './targets/CreateTargetPanel'
import { attentionFirst, hourRange, latestHour, targetHours } from './targets/latency'
import { LatencyScale } from './targets/LatencyScale'
import { TargetsBatchPanel } from './targets/TargetsBatchPanel'
import { TargetsFilterPanel } from './targets/TargetsFilterPanel'
import { TargetsWall } from './targets/TargetsWall'
import {
  buildCreateTargetInput,
  combineCurrentAndRetiredTargets,
  countAbnormalTargets,
  countArchivedTargets,
  countCoverageGapTargets,
  countPausedTargets,
  countStaleTargets,
  countUnobservedTargets,
  describeError,
  distinctSorted,
  initialCreateForm,
  isAbnormalTarget,
  isCoverageGapTarget,
  isStaleTarget,
  isTargetListInvalidatingError,
  isUnobservedTarget,
  parseMultiValue,
  targetMatchesGroup,
} from './targets/targetHelpers'
import type { CreateTargetFormState, TargetFilterState, TargetRuntimeAction } from './targets/types'
import './targets/targets.css'

const TAB_OWNED_RUN_STATUS = new Set(['暂停'])

type TargetQuickView = 'all' | 'abnormal' | 'unobserved' | 'stale' | 'paused' | 'archived' | 'coverage'

export function TargetsPage() {
  const location = useLocation()
  const navigate = useNavigate()
  const [searchParams, setSearchParams] = useSearchParams()
  const mountedRef = useRef(false)
  const createRequestRef = useRef(0)
  const [targets, setTargets] = useState<TargetRecord[]>([])
  const [loading, setLoading] = useState(true)
  const [refreshing, setRefreshing] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [createOpen, setCreateOpen] = useState(false)
  const [createSubmitting, setCreateSubmitting] = useState(false)
  const [createError, setCreateError] = useState<string | null>(null)
  const [createForm, setCreateForm] = useState<CreateTargetFormState>(initialCreateForm)
  const [sparklines, setSparklines] = useState<TargetSparklinesResponse | null>(null)
  const [sparklinesAt, setSparklinesAt] = useState(() => Date.now())
  const [sparklinesError, setSparklinesError] = useState(false)
  const [hour, setHour] = useState<number | null>(null)
  const [pointedId, setPointedId] = useState<string | null>(null)
  const [selectedIds, setSelectedIds] = useState<string[]>([])
  const selectAllRef = useRef<HTMLInputElement>(null)
  const [frozenBatchIds, setFrozenBatchIds] = useState<string[] | null>(null)
  const [batchSubmitting, setBatchSubmitting] = useState(false)
  const [pendingBatchAction, setPendingBatchAction] = useState<string | null>(null)
  const [batchError, setBatchError] = useState<string | null>(null)
  const [targetAssetContexts, setTargetAssetContexts] = useState<Map<string, AssetContextForTarget>>(new Map())
  const [targetAssetContextError, setTargetAssetContextError] = useState<string | null>(null)
  const retiredRef = useRef<TargetRecord[] | null>(null)
  const pendingCurrentRef = useRef<TargetRecord[] | null>(null)
  const initialDoneRef = useRef(false)
  const mutationRef = useRef(false)
  const pairedReadRef = useRef(false)
  const retiredSnapshotStaleRef = useRef(false)
  const snapshotAtRef = useRef<string | null>(null)
  const [refreshFailureAt, setRefreshFailureAt] = useState<string | null>(null)
  const [retiredSnapshotStale, setRetiredSnapshotStale] = useState(false)

  useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
    }
  }, [])

  const publishList = useCallback((currentTargets: TargetRecord[], retiredTargets: TargetRecord[]) => {
    const at = new Date().toISOString()
    snapshotAtRef.current = at
    pendingCurrentRef.current = currentTargets
    retiredRef.current = retiredTargets
    retiredSnapshotStaleRef.current = false
    initialDoneRef.current = true
    setRetiredSnapshotStale(false)
    setRefreshFailureAt(null)
    setError(null)
    setTargets(combineCurrentAndRetiredTargets(currentTargets, retiredTargets))
    setLoading(false)
  }, [])

  const failInitialLoad = useCallback((value: unknown) => {
    if (initialDoneRef.current) return
    initialDoneRef.current = true
    setTargets([])
    setRefreshFailureAt(null)
    setError(value instanceof ApiError ? value.message : '加载目标列表失败')
    setLoading(false)
  }, [])

  const invalidateDisplayedList = useCallback((value: unknown) => {
    retiredSnapshotStaleRef.current = false
    setRetiredSnapshotStale(false)
    pendingCurrentRef.current = []
    retiredRef.current = []
    snapshotAtRef.current = null
    setRefreshFailureAt(null)
    setTargets([])
    setError(value instanceof ApiError ? value.message : '加载目标列表失败')
    setLoading(false)
  }, [])

  const refreshTrends = useCallback(async (context: VisibleRefreshContext) => {
    const requestedAt = Date.now()
    try {
      const data = await listTargetSparklines()
      if (!mountedRef.current || !context.isCurrent()) return
      setSparklines(data)
      setSparklinesAt(requestedAt)
      setSparklinesError(false)
    } catch {
      if (!mountedRef.current || !context.isCurrent()) return
      setSparklinesError(true)
    }
  }, [])

  const refreshCurrent = useCallback(async (context: VisibleRefreshContext) => {
    if (pairedReadRef.current) {
      const [currentResult, retiredResult] = await Promise.allSettled([
        listTargets('current'),
        listTargets('retired'),
      ])
      if (!context.isCurrent() || mutationRef.current || !mountedRef.current) return
      pairedReadRef.current = false
      if (currentResult.status === 'fulfilled' && retiredResult.status === 'fulfilled') {
        publishList(currentResult.value, retiredResult.value)
        return
      }
      const failures = [currentResult, retiredResult].flatMap((result) =>
        result.status === 'rejected' ? [result.reason] : [],
      )
      const invalidating = failures.find((failure) => isTargetListInvalidatingError(failure))
      if (invalidating) {
        invalidateDisplayedList(invalidating)
        return
      }
      retiredSnapshotStaleRef.current = true
      setRetiredSnapshotStale(true)
      setRefreshFailureAt(snapshotAtRef.current)
      return
    }

    try {
      const currentTargets = await listTargets('current')
      if (!context.isCurrent() || mutationRef.current || !mountedRef.current) return
      if (retiredSnapshotStaleRef.current) {
        setRefreshFailureAt(snapshotAtRef.current)
        return
      }
      pendingCurrentRef.current = currentTargets
      if (retiredRef.current == null) return
      publishList(currentTargets, retiredRef.current)
    } catch (value: unknown) {
      if (!context.isCurrent() || mutationRef.current || !mountedRef.current) return
      if (!initialDoneRef.current) {
        failInitialLoad(value)
        return
      }
      if (isTargetListInvalidatingError(value)) {
        invalidateDisplayedList(value)
        return
      }
      setRefreshFailureAt(snapshotAtRef.current)
    }
  }, [failInitialLoad, invalidateDisplayedList, publishList])

  const { refresh, invalidate } = useVisibleRefresh(refreshCurrent, {
    enabled: !batchSubmitting,
  })

  const { refresh: refreshTrendLane } = useVisibleRefresh(refreshTrends, {
    enabled: !batchSubmitting,
  })

  useEffect(() => {
    void refresh()
  }, [refresh])

  useEffect(() => {
    void refreshTrendLane()
  }, [refreshTrendLane])

  useEffect(() => {
    let cancelled = false
    listTargets('retired')
      .then((retiredTargets) => {
        if (cancelled || !mountedRef.current) return
        retiredRef.current = retiredTargets
        if (mutationRef.current || initialDoneRef.current || pendingCurrentRef.current == null) return
        publishList(pendingCurrentRef.current, retiredTargets)
      })
      .catch((value: unknown) => {
        if (cancelled || !mountedRef.current || mutationRef.current) return
        failInitialLoad(value)
      })
    return () => {
      cancelled = true
    }
  }, [failInitialLoad, publishList])

  useEffect(() => {
    let cancelled = false
    if (typeof IntersectionObserver === 'undefined') return
    listTargetAssetContexts()
      .then((contexts) => {
        if (cancelled) return
        setTargetAssetContexts(new Map(contexts.map((context) => [context.target_id, context])))
        setTargetAssetContextError(null)
      })
      .catch((value: unknown) => {
        if (cancelled) return
        setTargetAssetContexts(new Map())
        setTargetAssetContextError(describeError(value, '加载 Target 资产上下文失败'))
      })
    return () => {
      cancelled = true
    }
  }, [])

  function resetCreateFlow() {
    createRequestRef.current += 1
    setCreateSubmitting(false)
    setCreateError(null)
    setCreateForm(initialCreateForm)
  }

  function openCreateDrawer() {
    setCreateOpen(true)
  }

  function closeCreateDrawer() {
    resetCreateFlow()
    setCreateOpen(false)
  }

  function updateCreateField<K extends keyof CreateTargetFormState>(
    field: K,
    value: CreateTargetFormState[K],
  ) {
    setCreateForm((current) => ({ ...current, [field]: value }))
  }

  async function handleCreate(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setCreateError(null)

    let payload: CreateTargetInput
    try {
      payload = buildCreateTargetInput(createForm)
    } catch (validationError) {
      setCreateError(describeError(validationError, '创建目标失败'))
      return
    }

    const requestId = createRequestRef.current + 1
    createRequestRef.current = requestId
    setCreateSubmitting(true)
    try {
      invalidate()
      const created = await createTarget(payload)
      if (!mountedRef.current || createRequestRef.current !== requestId) return
      setTargets((current) => [
        created,
        ...current.filter((item) => item.target_id !== created.target_id),
      ])
      navigate(`/targets/${created.target_id}`)
    } catch (submitError) {
      if (!mountedRef.current || createRequestRef.current !== requestId) return
      setCreateError(describeError(submitError, '创建目标失败'))
    } finally {
      if (mountedRef.current && createRequestRef.current === requestId) {
        setCreateSubmitting(false)
      }
    }
  }

  const searchQuery = searchParams.get('q') ?? ''
  const detailState = useMemo(
    () => ({ targetListHref: `${location.pathname}${location.search}` }),
    [location.pathname, location.search],
  )
  const filterState: TargetFilterState = useMemo(
    () => ({
      group: searchParams.get('group'),
      type: searchParams.get('type'),
      runStatus: searchParams.get('run_status'),
      lifecycle: searchParams.get('lifecycle_status'),
      health: searchParams.get('health'),
      labels: parseMultiValue(searchParams.get('labels')),
      executionLabels: parseMultiValue(searchParams.get('execution_labels')),
      abnormal: searchParams.get('abnormal') === '1',
      unobserved: searchParams.get('view') === 'unobserved',
      stale: searchParams.get('view') === 'stale',
      coverageGap: searchParams.get('coverage_gap') === '1',
    }),
    [searchParams],
  )

  const groupOptions = useMemo(
    () =>
      distinctSorted(targets.map((target) => target.group).filter(Boolean)).map((value) => ({
        value,
        label: value,
      })),
    [targets],
  )

  const filteredTargets = useMemo(() => {
    const needle = searchQuery.trim().toLowerCase()
    return attentionFirst(targets.filter((target) => {
      if (filterState.lifecycle && target.lifecycle_status !== filterState.lifecycle) return false
      if (target.lifecycle_status === 'retired' && (filterState.runStatus || filterState.abnormal || filterState.unobserved || filterState.stale || filterState.coverageGap)) return false
      if (filterState.group && !targetMatchesGroup(target, filterState.group)) return false
      if (filterState.type && target.target_type !== filterState.type) return false
      if (filterState.runStatus && target.run_status !== filterState.runStatus) return false
      if (filterState.health && target.current_health_status !== filterState.health) return false
      if (filterState.labels.length > 0) {
        const hasAll = filterState.labels.every((label) => target.labels.includes(label))
        if (!hasAll) return false
      }
      if (filterState.executionLabels.length > 0) {
        const hasAll = filterState.executionLabels.every((label) =>
          target.execution_monitoring_instance_labels.includes(label),
        )
        if (!hasAll) return false
      }
      if (needle) {
        const haystack = [
          target.name,
          target.host,
          ...target.labels,
          ...target.execution_monitoring_instance_labels,
        ]
        if (!haystack.some((item) => item.toLowerCase().includes(needle))) return false
      }
      if (filterState.abnormal && !isAbnormalTarget(target)) return false
      if (filterState.unobserved && !isUnobservedTarget(target)) return false
      if (filterState.stale && !isStaleTarget(target)) return false
      if (filterState.coverageGap && !isCoverageGapTarget(target)) return false
      return true
    }))
  }, [targets, filterState, searchQuery])

  const abnormalTargetCount = useMemo(() => countAbnormalTargets(targets), [targets])
  const unobservedTargetCount = useMemo(() => countUnobservedTargets(targets), [targets])
  const staleTargetCount = useMemo(() => countStaleTargets(targets), [targets])
  const pausedTargetCount = useMemo(() => countPausedTargets(targets), [targets])
  const archivedTargetCount = useMemo(() => countArchivedTargets(targets), [targets])
  const coverageGapTargetCount = useMemo(() => countCoverageGapTargets(targets), [targets])
  const visibleIds = useMemo(() => filteredTargets.filter((target) => target.lifecycle_status !== 'retired').map((target) => target.target_id), [filteredTargets])
  const [prevVisibleIds, setPrevVisibleIds] = useState(visibleIds)
  if (visibleIds !== prevVisibleIds) {
    setPrevVisibleIds(visibleIds)
    if (selectedIds.some((id) => !visibleIds.includes(id))) {
      setSelectedIds(selectedIds.filter((id) => visibleIds.includes(id)))
    }
  }
  const batchTargetIds = frozenBatchIds ?? selectedIds.filter((id) => visibleIds.includes(id))
  const selectedVisibleCount = visibleIds.filter((id) => selectedIds.includes(id)).length
  const allVisibleSelected = visibleIds.length > 0 && selectedVisibleCount === visibleIds.length
  const someVisibleSelected = selectedVisibleCount > 0 && !allVisibleSelected
  const hasActiveFilters = Boolean(
    filterState.type
    || filterState.health
    || filterState.runStatus
    || filterState.lifecycle
    || filterState.group
    || filterState.labels.length > 0
    || filterState.executionLabels.length > 0,
  )
  const navigationLocked = pendingBatchAction !== null || batchSubmitting
  const quickView: TargetQuickView = filterState.unobserved
    ? 'unobserved'
    : filterState.stale
      ? 'stale'
      : filterState.coverageGap
        ? 'coverage'
        : filterState.abnormal
          ? 'abnormal'
          : filterState.runStatus === '暂停'
            ? 'paused'
            : filterState.lifecycle === 'retired'
              ? 'archived'
              : 'all'

  async function runBatchOnIds(action: TargetRuntimeAction, ids: string[]) {
    invalidate()
    mutationRef.current = true
    setBatchSubmitting(true)
    setBatchError(null)
    setPendingBatchAction(null)
    let failCount = 0
    for (const targetID of ids) {
      try {
        const selectedTarget = targets.find((target) => target.target_id === targetID)
        if (selectedTarget?.lifecycle_status === 'retired' && action !== 'restore-to-paused') {
          throw new Error('已退役目标不能执行运行控制')
        }
        const review = await getTargetLifecycleReview(targetID)
        if (review && requiresSharedImpactConfirmation(review.dependency_impacts ?? [], 'target', targetID)) {
          throw new Error('目标影响多台 VPS，请在目标详情确认共享影响')
        }
        const confirmation = undefined
        if (action === 'enter-maintenance') await enterTargetMaintenance(targetID)
        else if (action === 'exit-maintenance') await exitTargetMaintenance(targetID)
        else if (action === 'pause') await pauseTarget(targetID, confirmation)
        else if (action === 'resume') await resumeTarget(targetID)
        else if (action === 'archive') await archiveTarget(targetID, confirmation)
        else await restoreTargetToPaused(targetID, confirmation)
      } catch {
        failCount++
      }
    }
    if (failCount > 0) setBatchError(`${failCount}/${ids.length} 个目标失败`)
    setFrozenBatchIds(null)
    setSelectedIds([])
    pairedReadRef.current = true
    invalidate()
    mutationRef.current = false
    setBatchSubmitting(false)
    void refreshTrendLane()
    try {
      await refresh()
    } catch {
      /* refreshCurrent keeps the previous rows when either paired read fails */
    }
  }

  async function retryPairedListSnapshot() {
    if (mutationRef.current || !retiredSnapshotStaleRef.current) return
    pairedReadRef.current = true
    invalidate()
    void refreshTrendLane()
    try {
      await refresh()
    } catch {
      /* refreshCurrent keeps the previous rows when either paired read fails */
    }
  }

  async function executeBatchTargetAction(action: TargetRuntimeAction) {
    const ids = batchTargetIds
    if (ids.length === 0) return
    if (action === 'pause' || action === 'archive') {
      setFrozenBatchIds(ids)
      setPendingBatchAction(action)
      return
    }
    await runBatchOnIds(action, ids)
  }

  function updateSearchParam(key: string, value: string | null, flushSync = false) {
    setSearchParams(
      (current) => {
        const next = new URLSearchParams(current)
        if (value === null || value === '') {
          next.delete(key)
        } else {
          next.set(key, value)
        }
        return next
      },
      { replace: true, flushSync },
    )
  }

  function setSingleFilter(key: 'group' | 'type' | 'run_status' | 'health', value: string | null) {
    updateSearchParam(key, value)
  }

  function removeMultiFilter(key: 'labels' | 'execution_labels', value: string) {
    const current = key === 'labels' ? filterState.labels : filterState.executionLabels
    const nextValues = current.filter((item) => item !== value)
    updateSearchParam(key, nextValues.length > 0 ? nextValues.join(',') : null)
  }

  function setSearchQuery(value: string) {
    // A controlled text field must commit each keystroke synchronously; a router transition can restore the
    // previous value between closely spaced input events and drop characters or move the caret.
    updateSearchParam('q', value === '' ? null : value, true)
  }

  async function handleManualRefresh() {
    if (refreshing || batchSubmitting) return
    setRefreshing(true)
    // The trend lane is single-flight and independent: a slow trend read never holds the list refresh.
    void refreshTrendLane()
    try {
      await refresh()
    } finally {
      if (mountedRef.current) setRefreshing(false)
    }
  }

  function setQuickView(view: TargetQuickView) {
    setSearchParams(
      (current) => {
        const next = new URLSearchParams(current)
        const tabOwnedRunStatus = TAB_OWNED_RUN_STATUS.has(next.get('run_status') ?? '')
        next.delete('lifecycle_status')
        next.delete('view')
        if (view === 'all') {
          next.delete('abnormal')
          next.delete('coverage_gap')
          if (tabOwnedRunStatus) next.delete('run_status')
        } else if (view === 'abnormal') {
          next.set('abnormal', '1')
          next.delete('coverage_gap')
          if (tabOwnedRunStatus) next.delete('run_status')
        } else if (view === 'unobserved') {
          next.set('view', 'unobserved')
          next.delete('abnormal')
          next.delete('coverage_gap')
          if (tabOwnedRunStatus) next.delete('run_status')
        } else if (view === 'stale') {
          next.set('view', 'stale')
          next.delete('abnormal')
          next.delete('coverage_gap')
          if (tabOwnedRunStatus) next.delete('run_status')
        } else if (view === 'paused') {
          next.set('run_status', '暂停')
          next.delete('abnormal')
          next.delete('coverage_gap')
        } else if (view === 'archived') {
          next.delete('run_status')
          next.set('lifecycle_status', 'retired')
          next.delete('abnormal')
          next.delete('coverage_gap')
        } else {
          next.set('coverage_gap', '1')
          next.delete('abnormal')
          if (tabOwnedRunStatus) next.delete('run_status')
        }
        return next
      },
      { replace: true },
    )
  }

  function clearAllFilters() {
    setSearchParams(new URLSearchParams(), { replace: true })
  }

  function toggleSelected(targetId: string) {
    setSelectedIds((current) =>
      current.includes(targetId) ? current.filter((id) => id !== targetId) : [...current, targetId],
    )
  }

  function toggleSelectAll(checked: boolean) {
    setSelectedIds(checked ? [...visibleIds] : [])
  }

  const clearSelection = useCallback(() => setSelectedIds([]), [])
  const openTarget = (target: TargetRecord) => navigate(`/targets/${target.target_id}`, { state: detailState })

  const rows = useMemo(
    () => filteredTargets.map((target) => ({ target, hours: targetHours(target, sparklines) })),
    [filteredTargets, sparklines],
  )
  const scaleRows = useMemo(
    () => rows.filter(({ target }) => target.lifecycle_status !== 'retired' && target.run_status !== '暂停'),
    [rows],
  )
  const scaleEntries = useMemo(
    () => scaleRows.map(({ target, hours }) => ({ target, value: hour == null ? latestHour(hours) : hours?.[hour] ?? null })),
    [scaleRows, hour],
  )
  const scaleHasAnySample = useMemo(
    () => scaleRows.some(({ hours }) => hours != null && hours.some((value) => value != null)),
    [scaleRows],
  )

  if (loading) return <PageState kind="loading" title="正在加载目标列表…" />
  if (error) return <PageState kind="error" title="目标列表不可用" description={error} technicalSummary={error} />

  return (
    <div className="hf-page tg-page">
      <PageHead
        title="入口探测"
        actions={(
          <>
            <button type="button" className="btn md ghost" onClick={() => void handleManualRefresh()} disabled={refreshing || batchSubmitting}>
              <Icon name="refresh" size={15} />{refreshing ? '正在刷新…' : '刷新'}
            </button>
            <button type="button" className="btn md primary" onClick={openCreateDrawer}><Icon name="plus" size={15} />新建目标</button>
          </>
        )}
      />

      <CreateTargetPanel
        open={createOpen}
        form={createForm}
        submitting={createSubmitting}
        error={createError}
        onCancel={closeCreateDrawer}
        onSubmit={handleCreate}
        onFieldChange={updateCreateField}
      />

      {targets.length === 0 ? (
        <PageState
          kind="empty"
          surface="empty"
          title="候风尚未配置任何观测目标"
          description="创建第一个目标后，可以继续为它配置探测项。"
          action={<button type="button" className="btn md primary" onClick={openCreateDrawer}>新建第一个目标</button>}
        />
      ) : (
        <>
          {refreshFailureAt ? (
            <Notice
              tone="stale"
              action={retiredSnapshotStale ? <button type="button" className="btn sm ghost" onClick={() => void retryPairedListSnapshot()}>重试</button> : null}
            >
              更新失败，显示上次结果 <Timestamp value={refreshFailureAt} mode="both" />
            </Notice>
          ) : null}
          {targetAssetContextError ? <Notice tone="notice">{targetAssetContextError}</Notice> : null}
          {sparklinesError ? (
            <Notice tone="stale" action={<button type="button" className="btn sm ghost" onClick={() => void refreshTrendLane()}>重试趋势</button>}>
              {sparklines ? <>延迟趋势更新失败，显示上次结果 <Timestamp value={new Date(sparklinesAt).toISOString()} mode="both" /></> : '延迟趋势不可用，暂时无法判断是否有样本。'}
            </Notice>
          ) : null}
          {batchError ? (
            <Notice tone="critical" action={<button type="button" className="btn sm ghost" onClick={() => setBatchError(null)}>知道了</button>}>{batchError}</Notice>
          ) : null}

          <LatencyScale
            entries={scaleEntries}
            moment={hour == null ? '最近一小时' : hourRange(sparklinesAt, hour)}
            keepMounted={scaleHasAnySample || hour != null}
            pointedId={pointedId}
            onPoint={setPointedId}
            onOpen={openTarget}
            locked={navigationLocked}
          />

          <section className="hf-panel is-flush">
            <TargetsFilterPanel
              views={(
                <Views
                  label="关注视图"
                  value={quickView}
                  onChange={(view) => {
                    if (!navigationLocked) setQuickView(view)
                  }}
                  items={[
                    { value: 'all', label: '全部', count: targets.length },
                    { value: 'abnormal', label: '异常', count: abnormalTargetCount || undefined, tone: 'alert' },
                    { value: 'stale', label: '观测过期', count: staleTargetCount || undefined, tone: 'stale' },
                    { value: 'unobserved', label: '尚无观测', count: unobservedTargetCount || undefined },
                    { value: 'coverage', label: '覆盖缺口', count: coverageGapTargetCount || undefined, tone: 'notice' },
                    { value: 'paused', label: '暂停', count: pausedTargetCount || undefined },
                    { value: 'archived', label: '退役', count: archivedTargetCount || undefined },
                  ]}
                />
              )}
              searchQuery={searchQuery}
              filterState={filterState}
              groupOptions={groupOptions}
              hasActiveFilters={hasActiveFilters}
              onSearchChange={setSearchQuery}
              onClearAll={clearAllFilters}
              onSingleFilterChange={setSingleFilter}
              onRemoveMultiFilter={removeMultiFilter}
            />
            {filteredTargets.length === 0 ? (
              <PageState
                kind="empty"
                surface="empty"
                title="没有匹配当前筛选的目标"
                action={<button type="button" className="btn sm secondary" onClick={clearAllFilters}>清空筛选</button>}
              />
            ) : (
              <TargetsWall
                rows={rows}
                trendState={sparklines ? 'ready' : sparklinesError ? 'unavailable' : 'loading'}
                axisEnd={sparklinesAt}
                hour={hour}
                onHour={setHour}
                pointedId={pointedId}
                onPoint={setPointedId}
                assetContexts={targetAssetContexts}
                selectedIds={selectedIds}
                allSelected={allVisibleSelected}
                someSelected={someVisibleSelected}
                selectAllRef={selectAllRef}
                onToggle={toggleSelected}
                onToggleAll={toggleSelectAll}
                locked={navigationLocked}
                linkState={detailState}
                onOpen={openTarget}
              />
            )}
          </section>

          <TargetsBatchPanel
            selectedCount={batchTargetIds.length}
            batchSubmitting={batchSubmitting}
            pendingBatchAction={pendingBatchAction}
            onBatchAction={(action) => void executeBatchTargetAction(action)}
            onClearSelection={clearSelection}
            selectAllRef={selectAllRef}
            onConfirmBatchPause={() => void runBatchOnIds('pause', batchTargetIds)}
            onConfirmBatchArchive={() => void runBatchOnIds('archive', batchTargetIds)}
            onCancelBatchConfirm={() => {
              setPendingBatchAction(null)
              setFrozenBatchIds(null)
            }}
          />
        </>
      )}
    </div>
  )
}
