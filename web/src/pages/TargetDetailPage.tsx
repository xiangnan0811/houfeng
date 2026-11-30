import { type FormEvent, useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useParams } from 'react-router-dom'

import {
  type ProbeCreateFormState,
  type ProbeFormMode,
  type PendingProbeConfirmation,
  type TargetRuntimeAction,
} from '../components/target-detail'
import { freshnessByProbeId } from '../components/target-detail/observationFreshness'
import {
  ApiError,
  archiveTarget,
  createProbeItem,
  deleteProbeItem,
  enterTargetMaintenance,
  exitTargetMaintenance,
  getTarget,
  getTargetRuntimeFacts,
  listTargetAssetContexts,
  listTargetProbeItems,
  pauseTarget,
  restoreTargetToPaused,
  resumeTarget,
  updateTargetMetadata,
  updateProbeItem,
} from '../lib/api'
import { isManagementReviewStale, isSharedImpactConfirmationRequired } from '../lib/assetLifecycle'
import { listEvents, listHistoricalIncidents, listIncidents } from '../lib/observabilityApi'
import type {
  ActiveIncidentRecord,
  AssetContextForTarget,
  CreateProbeItemInput,
  ProbeItemRecord,
  ProbeObservation,
  TargetRecord,
  GlobalActionConfirmation,
  UpdateProbeItemInput,
} from '../lib/types'
import { useVisibleRefresh } from '../lib/useVisibleRefresh'
import { TargetDetailPageBody } from './target-detail/TargetDetailPageBody'
import { TargetDetailLoading } from './target-detail/TargetDetailLoading'
import { TargetDetailUnavailable } from './target-detail/TargetDetailUnavailable'
import { INITIAL_PROBE_CREATE_FORM } from './target-detail/targetDetailConstants'
import {
  buildProbeCreateInput,
  buildProbeUpdateInput,
  dedupeLabels,
  describeError,
  focusRestoreActionAfterSuccess,
  formStateForProbeItem,
  hasUnsupportedProbeConfigFields,
  INITIAL_TARGET_DETAIL_STATE,
  initialProbeCreateFormForTarget,
  mergeRuntimeTargetRecord,
  parseLabels,
  probeCreateFormForKind,
} from './target-detail/targetDetailHelpers'
import type {
  HistoryTab,
  MetadataFormState,
  PendingRuntimeConfirmation,
  ProbeFocusRestoreRequest,
  TargetDetailPageState,
  TimeWindow,
} from './target-detail/types'

export function TargetDetailPage() {
  const { targetId } = useParams()
  return (
    <TargetDetailPageContent
      key={targetId ?? 'missing-target'}
      {...(targetId === undefined ? {} : { targetId })}
    />
  )
}

function TargetDetailPageContent({ targetId }: { targetId?: string }) {
  const [state, setState] = useState<TargetDetailPageState>(INITIAL_TARGET_DETAIL_STATE)
  const [runtimeSubmitting, setRuntimeSubmitting] = useState(false)
  const [runtimeError, setRuntimeError] = useState<string | null>(null)
  const [reviewGeneration, setReviewGeneration] = useState(0)
  const [pendingRuntimeConfirmation, setPendingRuntimeConfirmation] =
    useState<PendingRuntimeConfirmation | null>(null)
  const [maintenanceOpen, setMaintenanceOpen] = useState(false)
  const [historyOpen, setHistoryOpen] = useState(false)
  const [historyTab, setHistoryTab] = useState<HistoryTab>('events')
  const [historyIncidents, setHistoryIncidents] = useState<ActiveIncidentRecord[] | null>(
    null,
  )
  const [historyIncidentsLoading, setHistoryIncidentsLoading] = useState(false)
  const [historyIncidentsError, setHistoryIncidentsError] = useState<string | null>(null)
  const [incidentsRetrying, setIncidentsRetrying] = useState(false)
  const [eventsRetrying, setEventsRetrying] = useState(false)
  const [windowKey, setWindowKey] = useState<TimeWindow>('24h')
  const [loadedWindow, setLoadedWindow] = useState<TimeWindow>('24h')
  const [windowError, setWindowError] = useState<string | null>(null)
  const [windowRetryKey, setWindowRetryKey] = useState(0)
  const [probeCreateOpen, setProbeCreateOpen] = useState(false)
  const [probeFormMode, setProbeFormMode] = useState<ProbeFormMode>({ kind: 'create' })
  const [probeCreateSubmitting, setProbeCreateSubmitting] = useState(false)
  const [probeCreateError, setProbeCreateError] = useState<string | null>(null)
  const [probeMutationError, setProbeMutationError] = useState<string | null>(null)
  const [probeMutationBusyId, setProbeMutationBusyId] = useState<string | null>(null)
  const [metadataEditing, setMetadataEditing] = useState(false)
  const [metadataSubmitting, setMetadataSubmitting] = useState(false)
  const [metadataError, setMetadataError] = useState<string | null>(null)
  const [metadataForm, setMetadataForm] = useState<MetadataFormState>({ group: '', labels: '', note: '' })
  const [metadataBaselineUpdatedAt, setMetadataBaselineUpdatedAt] = useState<string | null>(null)
  const [pendingProbeConfirmation, setPendingProbeConfirmation] =
    useState<PendingProbeConfirmation | null>(null)
  const [probeCreateForm, setProbeCreateForm] = useState<ProbeCreateFormState>(
    INITIAL_PROBE_CREATE_FORM,
  )
  const currentRouteTargetIdRef = useRef<string | null>(targetId ?? null)
  const currentRequestedTargetIdRef = useRef<string | null>(null)
  const isMountedRef = useRef(true)
  const probeFormRequestRef = useRef(0)
  const probeFormSubmittingRef = useRef(false)
  const probeRowMutationRequestRef = useRef(0)
  const probeRowMutationInFlightRef = useRef(false)
  const runtimeActionButtonRefs = useRef<Record<TargetRuntimeAction, HTMLButtonElement | null>>({
    'enter-maintenance': null,
    'exit-maintenance': null,
    pause: null,
    resume: null,
    archive: null,
    'restore-to-paused': null,
  })
  const pendingRuntimeFocusRestoreRef = useRef<TargetRuntimeAction | null>(null)
  const probeDeleteButtonRefs = useRef<Record<string, HTMLButtonElement | null>>({})
  const addProbeButtonRef = useRef<HTMLButtonElement | null>(null)
  const pendingProbeFocusRestoreRef = useRef<ProbeFocusRestoreRequest | null>(null)
  const metadataRequestRef = useRef(0)
  const incidentsRetryRef = useRef(0)
  const eventsRetryRef = useRef(0)
  const [assetContextState, setAssetContextState] = useState<{
    requestedTargetId: string | null
    context: AssetContextForTarget | null
    error: string | null
  }>({ requestedTargetId: null, context: null, error: null })
  const assetContextLoadedForRef = useRef<string | null>(null)
  const [projectionRefreshFailedAt, setProjectionRefreshFailedAt] = useState<string | null>(null)
  const projectionGenerationRef = useRef(0)
  const projectionMutationRef = useRef(0)

  const refreshTargetProjection = useCallback(async (context: { isCurrent: () => boolean }) => {
    const requestedId = currentRouteTargetIdRef.current
    if (!requestedId) return
    if (projectionMutationRef.current > 0) return
    const generation = projectionGenerationRef.current
    try {
      const next = await getTarget(requestedId)
      if (!context.isCurrent()) return
      if (!isMountedRef.current || currentRouteTargetIdRef.current !== requestedId) return
      if (projectionGenerationRef.current !== generation || projectionMutationRef.current > 0) return
      setProjectionRefreshFailedAt(null)
      setState((current) => {
        if (current.requestedTargetId !== requestedId || current.target == null) return current
        if (current.target.target_id !== next.target_id) return current
        return { ...current, target: next, error: null }
      })
    } catch (refreshError: unknown) {
      if (!context.isCurrent()) return
      if (!isMountedRef.current || currentRouteTargetIdRef.current !== requestedId) return
      if (projectionGenerationRef.current !== generation || projectionMutationRef.current > 0) return
      if (
        refreshError instanceof ApiError
        && (refreshError.status === 401 || refreshError.status === 403 || refreshError.status === 404)
      ) {
        setProjectionRefreshFailedAt(null)
        setState((current) => ({
          ...current,
          requestedTargetId: requestedId,
          error: refreshError.status === 404 ? '目标不存在' : describeError(refreshError, '加载目标详情失败'),
          target: null,
          probeItems: [],
          runtimeFacts: null,
        }))
        return
      }
      setProjectionRefreshFailedAt(new Date().toISOString())
    }
  }, [])

  const projectionWatchEnabled = Boolean(
    targetId && state.requestedTargetId === targetId && state.target && state.error == null,
  )
  const { refresh: refreshProjection, invalidate: invalidateProjection } = useVisibleRefresh(
    refreshTargetProjection,
    { enabled: projectionWatchEnabled, refreshKey: targetId ?? 'missing' },
  )
  const refreshProjectionRef = useRef(refreshProjection)
  const invalidateProjectionRef = useRef(invalidateProjection)
  refreshProjectionRef.current = refreshProjection
  invalidateProjectionRef.current = invalidateProjection

  function beginProjectionMutation() {
    projectionGenerationRef.current += 1
    projectionMutationRef.current += 1
    invalidateProjectionRef.current()
    return currentRouteTargetIdRef.current
  }

  function endProjectionMutation(actionTargetId: string | null) {
    projectionMutationRef.current = Math.max(0, projectionMutationRef.current - 1)
    if (!isMountedRef.current) return
    if (currentRouteTargetIdRef.current !== actionTargetId) return
    if (projectionMutationRef.current > 0) return
    void refreshProjectionRef.current()
  }

  useEffect(() => {
    currentRouteTargetIdRef.current = targetId ?? null
    metadataRequestRef.current += 1
    setMetadataBaselineUpdatedAt(null)
  }, [targetId])

  useEffect(() => {
    currentRequestedTargetIdRef.current = state.requestedTargetId
  }, [state.requestedTargetId])

  useEffect(() => {
    isMountedRef.current = true
    return () => {
      isMountedRef.current = false
    }
  }, [])

  // Refetch runtime facts when time window changes (keep old data and loadedWindow visible).
  // The mounted ref skips the initial invocation so the main load effect handles
  // the first fetch. It resets on targetId change for the same reason.
  const timeWindowMountedRef = useRef(false)
  useEffect(() => {
    timeWindowMountedRef.current = false
    setWindowKey('24h')
    setLoadedWindow('24h')
    setWindowError(null)
    setWindowRetryKey(0)
  }, [targetId])

  useEffect(() => {
    if (!timeWindowMountedRef.current) {
      timeWindowMountedRef.current = true
      return
    }

    let cancelled = false
    if (!targetId) return

    setWindowError(null)
    getTargetRuntimeFacts(targetId, windowKey)
      .then((runtimeFacts) => {
        if (cancelled) return
        setWindowError(null)
        setLoadedWindow(windowKey)
        setState((current) => {
          if (current.requestedTargetId !== targetId) return current
          return { ...current, runtimeFacts }
        })
      })
      .catch((fetchError: unknown) => {
        if (cancelled) return
        setWindowError(describeError(fetchError, '切换时间窗口失败'))
      })

    return () => { cancelled = true }
  }, [targetId, windowKey, windowRetryKey])

  useEffect(() => {
    if (pendingRuntimeConfirmation) return

    const action = pendingRuntimeFocusRestoreRef.current
    if (!action) return

    const preferred = runtimeActionButtonRefs.current[action]
    const fallback =
      action === 'pause'
        ? runtimeActionButtonRefs.current.resume
        : action === 'archive'
          ? runtimeActionButtonRefs.current['restore-to-paused']
          : null
    const target = [preferred, fallback].find((element) => element?.isConnected)

    pendingRuntimeFocusRestoreRef.current = null
    if (!target) return

    queueMicrotask(() => {
      if (target.isConnected && !target.closest('[inert]')) target.focus()
    })
  }, [pendingRuntimeConfirmation, state.target])

  useEffect(() => {
    if (pendingProbeConfirmation) return

    const request = pendingProbeFocusRestoreRef.current
    if (!request) return

    const preferred = request.probeItemId
      ? probeDeleteButtonRefs.current[request.probeItemId]
      : null
    const fallback = addProbeButtonRef.current
    const target = [preferred, fallback].find((element) => element?.isConnected)

    target?.focus()
    pendingProbeFocusRestoreRef.current = null
  }, [pendingProbeConfirmation, state.probeItems])

  useEffect(() => {
    let cancelled = false
    if (!targetId) return

    Promise.all([
      getTarget(targetId),
      listTargetProbeItems(targetId),
      getTargetRuntimeFacts(targetId),
    ])
      .then(([target, probeItems, runtimeFacts]) => {
        if (cancelled) return
        setState((current) => ({
          ...current,
          requestedTargetId: targetId,
          error: null,
          target,
          probeItems,
          runtimeFacts,
        }))
        setMetadataEditing(false)
        setMetadataSubmitting(false)
        setMetadataError(null)
        setMetadataBaselineUpdatedAt(null)
        setMetadataForm({
          group: target.group || '',
          labels: target.labels.join(', '),
          note: target.note,
        })
      })
      .catch((error: unknown) => {
        if (cancelled) return
        const message =
          error instanceof ApiError && error.status === 404
            ? '目标不存在'
            : describeError(error, '加载目标详情失败')
        setState((current) => ({
          ...current,
          requestedTargetId: targetId,
          error: message,
          target: null,
          probeItems: [],
          runtimeFacts: null,
        }))
      })

    return () => {
      cancelled = true
    }
  }, [targetId])

  useEffect(() => {
    let cancelled = false
    if (
      typeof IntersectionObserver === 'undefined' ||
      !targetId ||
      !state.target ||
      state.requestedTargetId !== targetId ||
      assetContextLoadedForRef.current === targetId
    ) {
      return
    }
    assetContextLoadedForRef.current = targetId
    listTargetAssetContexts()
      .then((contexts) => {
        if (cancelled) return
        setAssetContextState({
          requestedTargetId: targetId,
          context: Array.isArray(contexts) ? contexts.find((context) => context.target_id === targetId) ?? null : null,
          error: null,
        })
      })
      .catch((error: unknown) => {
        if (cancelled) return
        setAssetContextState({
          requestedTargetId: targetId,
          context: null,
          error: describeError(error, '加载 Target 资产上下文失败'),
        })
      })
    return () => {
      cancelled = true
    }
  }, [state.requestedTargetId, state.target, targetId])

  useEffect(() => {
    let cancelled = false
    if (!targetId) return

    Promise.allSettled([
      listIncidents({ object_type: 'target', object_id: targetId }),
      listEvents({ object_type: 'target', object_id: targetId }),
    ]).then(([incidentsResult, eventsResult]) => {
      if (cancelled) return
      setState((current) => ({
        ...current,
        requestedActivityTargetId: targetId,
        incidents:
          incidentsResult.status === 'fulfilled' ? incidentsResult.value : [],
        incidentsError:
          incidentsResult.status === 'fulfilled'
            ? null
            : describeError(incidentsResult.reason, '加载活跃异常失败'),
        events: eventsResult.status === 'fulfilled' ? eventsResult.value : [],
        eventsError:
          eventsResult.status === 'fulfilled'
            ? null
            : describeError(eventsResult.reason, '加载相关事件失败'),
      }))
    })

    return () => {
      cancelled = true
    }
  }, [targetId])

  const historyFetchRef = useRef<{
    targetId: string | null
    inFlight: boolean
    fetched: boolean
  }>({ targetId: null, inFlight: false, fetched: false })

  useEffect(() => {
    if (historyFetchRef.current.targetId !== targetId) {
      historyFetchRef.current = {
        targetId: targetId ?? null,
        inFlight: false,
        fetched: false,
      }
    }
  }, [targetId])

  const wantsHistoryIncidents = historyOpen && historyTab === 'incidents'

  useEffect(() => {
    if (!targetId) return
    if (!wantsHistoryIncidents) return
    if (historyFetchRef.current.inFlight || historyFetchRef.current.fetched) return

    let cancelled = false
    const actionTargetId = targetId
    historyFetchRef.current = {
      targetId: actionTargetId,
      inFlight: true,
      fetched: false,
    }
    setHistoryIncidentsLoading(true)
    setHistoryIncidentsError(null)

    listHistoricalIncidents('target', actionTargetId)
      .then((records) => {
        if (cancelled) return
        setHistoryIncidents(records)
        historyFetchRef.current = {
          targetId: actionTargetId,
          inFlight: false,
          fetched: true,
        }
      })
      .catch((error: unknown) => {
        if (cancelled) return
        setHistoryIncidentsError(describeError(error, '加载历史异常失败'))
        historyFetchRef.current = {
          targetId: actionTargetId,
          inFlight: false,
          fetched: false,
        }
      })
      .finally(() => {
        if (cancelled) return
        setHistoryIncidentsLoading(false)
      })
    return () => {
      cancelled = true
    }
  }, [targetId, wantsHistoryIncidents])

  const observationsByProbe = useMemo(() => {
    const map = new Map<string, ProbeObservation[]>()
    const add = (observation: ProbeObservation) => {
      const existing = map.get(observation.probe_item_id) ?? []
      existing.push(observation)
      map.set(observation.probe_item_id, existing)
    }
    for (const observation of state.runtimeFacts?.latest_probe_observations ?? []) add(observation)
    for (const observation of state.runtimeFacts?.recent_probe_observations ?? []) add(observation)
    return map
  }, [state.runtimeFacts])
  const recentObservations = state.runtimeFacts?.recent_probe_observations ?? []

  const missingTargetId = !targetId
  const isCurrentTarget = state.requestedTargetId === targetId
  const hasCurrentActivity = state.requestedActivityTargetId === targetId
  const error = isCurrentTarget ? state.error : null
  const target = isCurrentTarget ? state.target : null
  const freshnessByProbe = useMemo(
    () => freshnessByProbeId(target ? target.observation_freshness.probes : []),
    [target],
  )
  const probeItems = isCurrentTarget ? state.probeItems : []
  const incidents = hasCurrentActivity ? state.incidents : []
  const incidentsError = hasCurrentActivity ? state.incidentsError : null
  const events = hasCurrentActivity ? state.events : []
  const eventsError = hasCurrentActivity ? state.eventsError : null
  const runtimeConfirmationActive = pendingRuntimeConfirmation !== null
  const probeConfirmationActive = pendingProbeConfirmation !== null
  const assetContext = assetContextState.requestedTargetId === targetId ? assetContextState.context : null
  const assetContextError = assetContextState.requestedTargetId === targetId ? assetContextState.error : null

  function openHistory(tab: 'events' | 'incidents' = 'events') {
    setHistoryTab(tab)
    setHistoryOpen(true)
  }

  function retryHistoryIncidents() {
    if (!targetId) return
    historyFetchRef.current = {
      targetId,
      inFlight: false,
      fetched: false,
    }
    setHistoryIncidents(null)
    setHistoryIncidentsError(null)
  }

  function retryIncidents() {
    if (!targetId) return
    const actionId = targetId
    const requestId = ++incidentsRetryRef.current
    setIncidentsRetrying(true)
    listIncidents({ object_type: 'target', object_id: actionId })
      .then((records) => {
        if (
          !isMountedRef.current ||
          currentRouteTargetIdRef.current !== actionId ||
          incidentsRetryRef.current !== requestId
        ) {
          return
        }
        setState((current) => ({
          ...current,
          incidents: records,
          incidentsError: null,
        }))
      })
      .catch((error: unknown) => {
        if (
          !isMountedRef.current ||
          currentRouteTargetIdRef.current !== actionId ||
          incidentsRetryRef.current !== requestId
        ) {
          return
        }
        setState((current) => ({
          ...current,
          incidents: [],
          incidentsError: describeError(error, '加载活跃异常失败'),
        }))
      })
      .finally(() => {
        if (
          isMountedRef.current &&
          currentRouteTargetIdRef.current === actionId &&
          incidentsRetryRef.current === requestId
        ) {
          setIncidentsRetrying(false)
        }
      })
  }

  function retryEvents() {
    if (!targetId) return
    const actionId = targetId
    const requestId = ++eventsRetryRef.current
    setEventsRetrying(true)
    listEvents({ object_type: 'target', object_id: actionId })
      .then((records) => {
        if (
          !isMountedRef.current ||
          currentRouteTargetIdRef.current !== actionId ||
          eventsRetryRef.current !== requestId
        ) {
          return
        }
        setState((current) => ({
          ...current,
          events: records,
          eventsError: null,
        }))
      })
      .catch((error: unknown) => {
        if (
          !isMountedRef.current ||
          currentRouteTargetIdRef.current !== actionId ||
          eventsRetryRef.current !== requestId
        ) {
          return
        }
        setState((current) => ({
          ...current,
          events: [],
          eventsError: describeError(error, '加载相关事件失败'),
        }))
      })
      .finally(() => {
        if (
          isMountedRef.current &&
          currentRouteTargetIdRef.current === actionId &&
          eventsRetryRef.current === requestId
        ) {
          setEventsRetrying(false)
        }
      })
  }

  function registerActionRef(
    action: TargetRuntimeAction,
    element: HTMLButtonElement | null,
  ) {
    runtimeActionButtonRefs.current[action] = element
  }

  function updateMetadataField<K extends keyof MetadataFormState>(
    field: K,
    value: MetadataFormState[K],
  ) {
    setMetadataForm((current) => ({ ...current, [field]: value }))
  }

  async function handleMetadataSave(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!target || !targetId) return

    const actionTargetId = targetId
    const expectedUpdatedAt = metadataBaselineUpdatedAt
    if (!expectedUpdatedAt) return
    const requestId = metadataRequestRef.current + 1
    metadataRequestRef.current = requestId
    const projectionTargetId = beginProjectionMutation()
    setMetadataSubmitting(true)
    setMetadataError(null)

    try {
      const updated = await updateTargetMetadata(
        actionTargetId,
        {
          ...(metadataForm.group.trim() ? { group: metadataForm.group.trim() } : {}),
          labels: dedupeLabels(parseLabels(metadataForm.labels)),
          note: metadataForm.note.trim(),
        },
        {
          expectedUpdatedAt,
        },
      )
      if (
        !isMountedRef.current ||
        currentRouteTargetIdRef.current !== actionTargetId ||
        currentRequestedTargetIdRef.current !== actionTargetId ||
        metadataRequestRef.current !== requestId
      ) {
        return
      }
      setState((current) => ({
        ...current,
        target:
          current.target?.target_id === actionTargetId
            ? {
                ...current.target,
                group: updated.group,
                labels: updated.labels,
                note: updated.note,
                updated_at: updated.updated_at,
              }
            : current.target,
      }))
      setMetadataForm({
        group: updated.group || '',
        labels: updated.labels.join(', '),
        note: updated.note,
      })
      setMetadataBaselineUpdatedAt(null)
      setMetadataEditing(false)
    } catch (metadataError) {
      if (
        !isMountedRef.current ||
        currentRouteTargetIdRef.current !== actionTargetId ||
        currentRequestedTargetIdRef.current !== actionTargetId ||
        metadataRequestRef.current !== requestId
      ) {
        return
      }
      setMetadataError(describeError(metadataError, '标签或备注更新失败'))
    } finally {
      if (
        isMountedRef.current &&
        currentRouteTargetIdRef.current === actionTargetId &&
        currentRequestedTargetIdRef.current === actionTargetId &&
        metadataRequestRef.current === requestId
      ) {
        setMetadataSubmitting(false)
      }
      endProjectionMutation(projectionTargetId)
    }
  }

  function rebaseMetadataDraft() {
    if (!target || !metadataEditing || metadataSubmitting || metadataBaselineUpdatedAt == null) return
    setMetadataBaselineUpdatedAt(target.updated_at)
    setMetadataError(null)
  }

  async function handleRuntimeAction(
    action: TargetRuntimeAction,
    confirmed = false,
    confirmation?: GlobalActionConfirmation,
  ) {
    if (!target) return
    if (probeConfirmationActive) return
    if ((action === 'pause' || action === 'archive') && !confirmed) {
      setPendingRuntimeConfirmation({ action })
      return
    }

    const actionTargetId = target.target_id
    const projectionTargetId = beginProjectionMutation()
    setRuntimeSubmitting(true)
    setRuntimeError(null)

    try {
      const updated =
        action === 'enter-maintenance'
          ? await enterTargetMaintenance(actionTargetId, confirmation)
          : action === 'exit-maintenance'
            ? await exitTargetMaintenance(actionTargetId, confirmation)
            : action === 'pause'
              ? await pauseTarget(actionTargetId, confirmation)
              : action === 'resume'
                ? await resumeTarget(actionTargetId, confirmation)
                : action === 'archive'
                  ? await archiveTarget(actionTargetId, confirmation)
                  : await restoreTargetToPaused(actionTargetId, confirmation)
      if (
        !isMountedRef.current ||
        currentRouteTargetIdRef.current !== actionTargetId ||
        currentRequestedTargetIdRef.current !== actionTargetId
      ) {
        return
      }
      setState((current) => ({
        ...current,
        target:
          current.target?.target_id === actionTargetId
            ? mergeRuntimeTargetRecord(current.target, updated)
            : current.target,
      }))
      pendingRuntimeFocusRestoreRef.current = focusRestoreActionAfterSuccess(action)
      setPendingRuntimeConfirmation((current) => (current?.action === action ? null : current))
    } catch (error) {
      if (
        !isMountedRef.current ||
        currentRouteTargetIdRef.current !== actionTargetId ||
        currentRequestedTargetIdRef.current !== actionTargetId
      ) {
        return
      }
      if (
        confirmed
        && (isManagementReviewStale(error) || isSharedImpactConfirmationRequired(error))
      ) {
        setRuntimeError('影响范围已变化，共享确认已清除，不会自动重新提交。')
        setReviewGeneration((current) => current + 1)
        return
      }
      if (isSharedImpactConfirmationRequired(error) && !confirmed) {
        setPendingRuntimeConfirmation({ action })
        return
      }
      setRuntimeError(describeError(error, '目标运行控制操作失败'))
    } finally {
      if (
        isMountedRef.current &&
        currentRouteTargetIdRef.current === actionTargetId &&
        currentRequestedTargetIdRef.current === actionTargetId
      ) {
        setRuntimeSubmitting(false)
      }
      endProjectionMutation(projectionTargetId)
    }
  }

  function updateProbeCreateField<K extends keyof ProbeCreateFormState>(
    field: K,
    value: ProbeCreateFormState[K],
  ) {
    setProbeCreateForm((current) => ({ ...current, [field]: value }))
  }

  function openProbeCreateForm(target: TargetRecord) {
    if (probeCreateSubmitting || runtimeConfirmationActive || probeConfirmationActive) return
    probeFormRequestRef.current += 1
    setProbeFormMode({ kind: 'create' })
    setProbeCreateForm(initialProbeCreateFormForTarget(target))
    setProbeCreateError(null)
    setProbeMutationError(null)
    setProbeCreateOpen(true)
  }

  function openProbeEditForm(probeItem: ProbeItemRecord) {
    if (probeCreateSubmitting || runtimeConfirmationActive || probeConfirmationActive) return
    if (hasUnsupportedProbeConfigFields(probeItem)) {
      probeFormRequestRef.current += 1
      setProbeCreateOpen(false)
      setProbeCreateError(null)
      setProbeMutationError('探测项包含当前 V1 表单不支持的配置字段，不能安全编辑。')
      return
    }

    probeFormRequestRef.current += 1
    setProbeFormMode({ kind: 'edit', probeItemId: probeItem.probe_item_id })
    setProbeCreateForm(formStateForProbeItem(probeItem))
    setProbeCreateError(null)
    setProbeMutationError(null)
    setProbeCreateOpen(true)
  }

  function closeProbeForm(target: TargetRecord) {
    if (probeCreateSubmitting) return
    probeFormRequestRef.current += 1
    setProbeCreateOpen(false)
    setProbeFormMode({ kind: 'create' })
    setProbeCreateForm(initialProbeCreateFormForTarget(target))
    setProbeCreateError(null)
  }

  function replaceProbeItem(updated: ProbeItemRecord) {
    setState((current) => ({
      ...current,
      probeItems: current.probeItems.map((item) =>
        item.probe_item_id === updated.probe_item_id ? updated : item,
      ),
    }))
  }

  function removeProbeItem(probeItemId: string) {
    setState((current) => ({
      ...current,
      probeItems: current.probeItems.filter((item) => item.probe_item_id !== probeItemId),
    }))
  }

  async function handleProbeCreate(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!target || probeFormSubmittingRef.current) return

    const actionTargetId = target.target_id
    let payload: CreateProbeItemInput | UpdateProbeItemInput
    try {
      payload =
        probeFormMode.kind === 'edit'
          ? buildProbeUpdateInput(probeCreateForm)
          : buildProbeCreateInput(probeCreateForm)
    } catch (validationError) {
      setProbeCreateError(
        describeError(
          validationError,
          probeFormMode.kind === 'edit' ? '保存探测项失败' : '创建探测项失败',
        ),
      )
      return
    }

    const requestId = probeFormRequestRef.current + 1
    probeFormRequestRef.current = requestId
    probeFormSubmittingRef.current = true
    const projectionTargetId = beginProjectionMutation()
    setProbeCreateError(null)
    setProbeMutationError(null)
    setProbeCreateSubmitting(true)
    try {
      const createdOrUpdated =
        probeFormMode.kind === 'edit'
          ? await updateProbeItem(actionTargetId, probeFormMode.probeItemId, payload)
          : await createProbeItem(actionTargetId, payload)
      if (
        currentRouteTargetIdRef.current !== actionTargetId ||
        currentRequestedTargetIdRef.current !== actionTargetId ||
        probeFormRequestRef.current !== requestId
      ) {
        return
      }
      if (probeFormMode.kind === 'edit') {
        replaceProbeItem(createdOrUpdated)
      } else {
        setState((current) => ({
          ...current,
          probeItems: [...current.probeItems, createdOrUpdated],
        }))
      }
      setProbeCreateOpen(false)
      setProbeFormMode({ kind: 'create' })
      setProbeCreateForm(initialProbeCreateFormForTarget(target))
    } catch (submitError) {
      if (
        currentRouteTargetIdRef.current !== actionTargetId ||
        currentRequestedTargetIdRef.current !== actionTargetId ||
        probeFormRequestRef.current !== requestId
      ) {
        return
      }
      setProbeCreateError(
        describeError(
          submitError,
          probeFormMode.kind === 'edit' ? '保存探测项失败' : '创建探测项失败',
        ),
      )
    } finally {
      if (probeFormRequestRef.current === requestId) {
        probeFormSubmittingRef.current = false
        setProbeCreateSubmitting(false)
      }
      endProjectionMutation(projectionTargetId)
    }
  }

  async function handleToggleProbeItem(probeItem: ProbeItemRecord) {
    if (
      !target ||
      probeCreateSubmitting ||
      probeRowMutationInFlightRef.current ||
      runtimeConfirmationActive ||
      probeConfirmationActive
    ) {
      return
    }

    const actionTargetId = target.target_id
    const requestId = probeRowMutationRequestRef.current + 1
    probeRowMutationRequestRef.current = requestId
    probeRowMutationInFlightRef.current = true
    const projectionTargetId = beginProjectionMutation()
    setProbeMutationBusyId(probeItem.probe_item_id)
    setProbeMutationError(null)

    try {
      const updated = await updateProbeItem(actionTargetId, probeItem.probe_item_id, {
        probe_kind: probeItem.probe_kind,
        enabled: !probeItem.enabled,
        frequency_tier: probeItem.frequency_tier,
        timeout_seconds: probeItem.timeout_seconds,
        config: probeItem.config,
      })
      if (
        !isMountedRef.current ||
        currentRouteTargetIdRef.current !== actionTargetId ||
        currentRequestedTargetIdRef.current !== actionTargetId ||
        probeRowMutationRequestRef.current !== requestId
      ) {
        return
      }
      replaceProbeItem(updated)
    } catch (error) {
      if (
        !isMountedRef.current ||
        currentRouteTargetIdRef.current !== actionTargetId ||
        currentRequestedTargetIdRef.current !== actionTargetId ||
        probeRowMutationRequestRef.current !== requestId
      ) {
        return
      }
      setProbeMutationError(describeError(error, '探测项操作失败'))
    } finally {
      const isCurrentRowMutation = probeRowMutationRequestRef.current === requestId
      if (isCurrentRowMutation) {
        probeRowMutationInFlightRef.current = false
      }
      if (
        isMountedRef.current &&
        currentRouteTargetIdRef.current === actionTargetId &&
        currentRequestedTargetIdRef.current === actionTargetId &&
        isCurrentRowMutation
      ) {
        setProbeMutationBusyId(null)
      }
      endProjectionMutation(projectionTargetId)
    }
  }

  async function handleDeleteProbeItem(probeItem: ProbeItemRecord, confirmed = false) {
    if (!target || probeCreateSubmitting || probeRowMutationInFlightRef.current) {
      return
    }
    if (runtimeConfirmationActive) return
    if (probeConfirmationActive && (!confirmed || pendingProbeConfirmation?.probeItemId !== probeItem.probe_item_id)) {
      return
    }
    if (!confirmed) {
      setPendingProbeConfirmation({ probeItemId: probeItem.probe_item_id, action: 'delete' })
      return
    }

    const actionTargetId = target.target_id
    const requestId = probeRowMutationRequestRef.current + 1
    probeRowMutationRequestRef.current = requestId
    probeRowMutationInFlightRef.current = true
    const projectionTargetId = beginProjectionMutation()
    setProbeMutationBusyId(probeItem.probe_item_id)
    setProbeMutationError(null)

    try {
      await deleteProbeItem(actionTargetId, probeItem.probe_item_id)
      if (
        !isMountedRef.current ||
        currentRouteTargetIdRef.current !== actionTargetId ||
        currentRequestedTargetIdRef.current !== actionTargetId ||
        probeRowMutationRequestRef.current !== requestId
      ) {
        return
      }
      removeProbeItem(probeItem.probe_item_id)
      pendingProbeFocusRestoreRef.current = {}
      setPendingProbeConfirmation((current) =>
        current?.probeItemId === probeItem.probe_item_id ? null : current,
      )
      if (probeFormMode.kind === 'edit' && probeFormMode.probeItemId === probeItem.probe_item_id) {
        setProbeCreateOpen(false)
        setProbeFormMode({ kind: 'create' })
        setProbeCreateForm(initialProbeCreateFormForTarget(target))
        setProbeCreateError(null)
      }
    } catch (error) {
      if (
        !isMountedRef.current ||
        currentRouteTargetIdRef.current !== actionTargetId ||
        currentRequestedTargetIdRef.current !== actionTargetId ||
        probeRowMutationRequestRef.current !== requestId
      ) {
        return
      }
      setProbeMutationError(describeError(error, '探测项操作失败'))
    } finally {
      const isCurrentRowMutation = probeRowMutationRequestRef.current === requestId
      if (isCurrentRowMutation) {
        probeRowMutationInFlightRef.current = false
      }
      if (
        isMountedRef.current &&
        currentRouteTargetIdRef.current === actionTargetId &&
        currentRequestedTargetIdRef.current === actionTargetId &&
        isCurrentRowMutation
      ) {
        setProbeMutationBusyId(null)
      }
      endProjectionMutation(projectionTargetId)
    }
  }

  const handleTimeWindowChange = useCallback((nextWindow: TimeWindow) => {
    setWindowError(null)
    if (nextWindow === windowKey) {
      if (windowError !== null) setWindowRetryKey((current) => current + 1)
      return
    }
    setWindowKey(nextWindow)
  }, [windowKey, windowError])

  const retryWindow = useCallback(() => {
    setWindowError(null)
    setWindowRetryKey((current) => current + 1)
  }, [])

  const retryProjection = useCallback(() => {
    void refreshProjectionRef.current()
  }, [])

  if (!missingTargetId && !isCurrentTarget) {
    return <TargetDetailLoading />
  }

  if (missingTargetId || error || !target) {
    return <TargetDetailUnavailable error={error} />
  }

  return (
    <TargetDetailPageBody
      target={target}
      probeItems={probeItems}
      activityLoaded={hasCurrentActivity}
      incidents={incidents}
      incidentsError={incidentsError}
      events={events}
      eventsError={eventsError}
      incidentsRetrying={incidentsRetrying}
      eventsRetrying={eventsRetrying}
      onRetryIncidents={retryIncidents}
      onRetryEvents={retryEvents}
      recentObservations={recentObservations}
      observationsByProbe={observationsByProbe}
      observationFreshness={target.observation_freshness}
      freshnessByProbe={freshnessByProbe}
      projectionRefreshFailedAt={projectionRefreshFailedAt}
      onRetryProjection={retryProjection}
      windowError={windowError}
      onRetryWindow={retryWindow}
      runtimeSubmitting={runtimeSubmitting}
      runtimeError={runtimeError}
      reviewGeneration={reviewGeneration}
      pendingRuntimeConfirmation={pendingRuntimeConfirmation}
      runtimeConfirmationActive={runtimeConfirmationActive}
      probeConfirmationActive={probeConfirmationActive}
      assetContext={assetContext}
      assetContextError={assetContextError}
      onRuntimeAction={(action, confirmed, confirmation) => void handleRuntimeAction(action, confirmed, confirmation)}
      onCancelPauseConfirmation={() => {
        pendingRuntimeFocusRestoreRef.current = pendingRuntimeConfirmation?.action ?? 'pause'
        setPendingRuntimeConfirmation(null)
      }}
      onCancelArchiveConfirmation={() => {
        pendingRuntimeFocusRestoreRef.current = 'archive'
        setPendingRuntimeConfirmation(null)
      }}
      registerActionRef={registerActionRef}
      timeWindow={loadedWindow}
      onTimeWindowChange={handleTimeWindowChange}
      addProbeButtonRef={addProbeButtonRef}
      probeCreateOpen={probeCreateOpen}
      probeFormMode={probeFormMode}
      probeCreateForm={probeCreateForm}
      probeCreateSubmitting={probeCreateSubmitting}
      probeCreateError={probeCreateError}
      probeMutationError={probeMutationError}
      onOpenProbeCreate={() => openProbeCreateForm(target)}
      onCloseProbeForm={() => closeProbeForm(target)}
      onProbeSubmit={handleProbeCreate}
      onProbeKindChange={(probeKind) => {
        if (probeFormMode.kind === 'edit') {
          updateProbeCreateField('probeKind', probeKind)
          return
        }
        setProbeCreateForm((current) => probeCreateFormForKind(current, probeKind))
      }}
      onProbeFieldChange={updateProbeCreateField}
      metadataEditing={metadataEditing}
      metadataSubmitting={metadataSubmitting}
      metadataError={metadataError}
      metadataForm={metadataForm}
      onMetadataGroupChange={(value) => updateMetadataField('group', value)}
      onMetadataLabelChange={(value) => updateMetadataField('labels', value)}
      onMetadataNoteChange={(value) => updateMetadataField('note', value)}
      metadataCanRebase={
        metadataEditing
        && metadataBaselineUpdatedAt != null
        && metadataBaselineUpdatedAt !== target.updated_at
      }
      onStartMetadataEdit={() => {
        setMetadataEditing(true)
        setMetadataError(null)
        setMetadataBaselineUpdatedAt(target.updated_at)
        setMetadataForm({
          group: target.group || '',
          labels: target.labels.join(', '),
          note: target.note,
        })
      }}
      onCancelMetadataEdit={() => {
        setMetadataEditing(false)
        setMetadataError(null)
        setMetadataBaselineUpdatedAt(null)
        setMetadataForm({
          group: target.group || '',
          labels: target.labels.join(', '),
          note: target.note,
        })
      }}
      onRebaseMetadata={rebaseMetadataDraft}
      onMetadataSubmit={handleMetadataSave}
      probeMutationBusyId={probeMutationBusyId}
      pendingProbeConfirmation={pendingProbeConfirmation}
      registerDeleteButtonRef={(probeItemId, element) => {
        probeDeleteButtonRefs.current[probeItemId] = element
      }}
      onAddProbe={() => openProbeCreateForm(target)}
      onEditProbe={(probeItem) => openProbeEditForm(probeItem)}
      onToggleProbe={(probeItem) => void handleToggleProbeItem(probeItem)}
      onDeleteProbe={(probeItem) => void handleDeleteProbeItem(probeItem)}
      onConfirmDeleteProbe={(probeItem) => void handleDeleteProbeItem(probeItem, true)}
      onCancelDeleteConfirmation={(probeItem) => {
        pendingProbeFocusRestoreRef.current = {
          probeItemId: probeItem.probe_item_id,
        }
        setPendingProbeConfirmation((current) =>
          current?.probeItemId === probeItem.probe_item_id ? null : current,
        )
      }}
      historyOpen={historyOpen}
      historyTab={historyTab}
      historyIncidents={historyIncidents}
      historyIncidentsLoading={historyIncidentsLoading}
      historyIncidentsError={historyIncidentsError}
      onOpenHistory={openHistory}
      onCloseHistory={() => setHistoryOpen(false)}
      onHistoryTabChange={setHistoryTab}
      onRetryHistoryIncidents={retryHistoryIncidents}
      maintenanceOpen={maintenanceOpen}
      onOpenMaintenance={() => setMaintenanceOpen(true)}
      onCloseMaintenance={() => setMaintenanceOpen(false)}
      />
  )
}
