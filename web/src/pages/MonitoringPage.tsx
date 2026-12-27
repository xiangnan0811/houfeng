import { useEffect, useMemo, useRef, useState } from 'react'
import { Link, useLocation, useNavigate, useSearchParams } from 'react-router-dom'

import { PageState } from '../components/PageState'
import {
  ApiError,
  getSettings,
  listMonitoringInstances,
  listMonitoringInstanceRuntimeSummaries,
  listMonitoringInstanceSparklines,
  postMonitoringInstanceAction,
  postMonitoringInstanceBatch,
  getMonitoringInstanceManagementReview,
} from '../lib/api'
import { COMMAND_LABELS } from '../config/commands'
import { resolveThresholds, type MetricThresholds } from '../config/thresholds'
import type {
  GlobalActionConfirmation,
  MonitoringInstanceManagementReview,
  MonitoringInstanceRecord,
  MonitoringInstanceRuntimeSummariesResponse,
  MonitoringInstanceSparklinesResponse,
} from '../lib/types'
import { requiresSharedImpactConfirmation } from '../lib/assetLifecycle'
import { cx, Icon, Notice, PageHead, Panel } from '../ui'
import { hostReadings } from '../lib/hostReadings'
import { FleetFilters } from './monitoring/FleetFilters'
import { FleetTable } from './monitoring/FleetTable'
import { QuickViews } from './monitoring/QuickViews'
import { SelectionBar } from './monitoring/SelectionBar'
import './monitoring/fleet.css'
import { AgentUpgradePlanDialog } from './agent-upgrades/AgentUpgradePlanDialog'
import { agentUpgradeBatchPath } from './agent-upgrades/agentUpgradeRoutes'
import { classifyHeartbeatFreshness, HEARTBEAT_RECONNECT_DETAIL, readHeartbeatFreshnessPolicy } from './monitoring/heartbeatFreshness'
import { useHeartbeatReconnect } from './monitoring/useHeartbeatReconnect'
import {
  compareMonitoringHealth,
  compareMonitoringHeartbeat,
  countAbnormalMonitoringInstances,
  countBindingConflictMonitoringInstances,
  countMaintenanceOrPausedMonitoringInstances,
  countPendingOnboardingMonitoringInstances,
  distinctSorted,
  matchesMonitoringFilters,
  matchesMonitoringQuickView,
  matchesMonitoringSearch,
  monitoringLocationLine,
} from './monitoring/monitoringHelpers'
import {
  clearMonitoringFilters,
  currentMonitoringListHref,
  hasActiveMonitoringFilters,
  monitoringListNavigationState,
  parseMonitoringFilters,
  parseMonitoringQuickView,
  parseMonitoringSearchQuery,
  parseMonitoringSelectedIds,
  parseMonitoringSortState,
  quickViewPanelId,
  quickViewTabId,
  writeMonitoringFilters,
  writeMonitoringQuickView,
  writeMonitoringSearchQuery,
  writeMonitoringSelectedIds,
  writeMonitoringSort,
} from './monitoring/monitoringListUrl'
import type {
  HeartbeatFreshness,
  HeartbeatFreshnessPolicy,
  MonitoringInstanceFilterState,
  MonitoringInstanceQuickView,
  MonitoringInstanceSortKey,
  MonitoringInstanceSortState,
} from './monitoring/types'

const QUICK_VIEW_ID_BASE = 'monitoring-quick-view'

const BATCH_ACTION_LABELS: Record<string, string> = {
  'enter-maintenance': '进入维护',
  'exit-maintenance': '退出维护',
  pause: '暂停监控',
  resume: '恢复监控',
}

function describeError(error: unknown, fallback: string) {
  if (error instanceof ApiError) return error.message
  if (error instanceof Error) return error.message
  return fallback
}

export function MonitoringPage() {
  const navigate = useNavigate()
  const location = useLocation()
  const [searchParams, setSearchParams] = useSearchParams()
  const [records, setMonitoringInstances] = useState<MonitoringInstanceRecord[]>([])
  const [loading, setLoading] = useState(true)
  const [refreshing, setRefreshing] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [snapshotReadAt, setSnapshotReadAt] = useState<Date | null>(null)
  const [sparklines, setSparklines] = useState<MonitoringInstanceSparklinesResponse | null>(null)
  const [sparklinesError, setSparklinesError] = useState<string | null>(null)
  const [runtimeSummaries, setRuntimeSummaries] = useState<MonitoringInstanceRuntimeSummariesResponse | null>(null)
  const [runtimeSummariesError, setRuntimeSummariesError] = useState<string | null>(null)
  const [thresholds, setThresholds] = useState<MetricThresholds | null>(null)
  const [heartbeatPolicy, setHeartbeatPolicy] = useState<HeartbeatFreshnessPolicy | null>(null)
  const [settingsError, setSettingsError] = useState<string | null>(null)
  const [settingsResolved, setSettingsResolved] = useState(false)
  const [batchSubmitting, setBatchSubmitting] = useState(false)
  const [pendingBatchAction, setPendingBatchAction] = useState<string | null>(null)
  const [frozenBatchIds, setFrozenBatchIds] = useState<string[] | null>(null)
  const [batchError, setBatchError] = useState<string | null>(null)
  const [batchNotice, setBatchNotice] = useState<string | null>(null)
  const [batchPauseReviews, setBatchPauseReviews] = useState<MonitoringInstanceManagementReview[]>([])
  const [batchPauseConfirmations, setBatchPauseConfirmations] = useState<Record<string, GlobalActionConfirmation>>({})
  const [commandOpen, setCommandOpen] = useState(false)
  const [commandID, setCommandID] = useState('')
  const [upgradeOpen, setUpgradeOpen] = useState(false)
  const [listReloadKey, setListReloadKey] = useState(0)
  const [sparkReloadKey, setSparkReloadKey] = useState(0)
  const [settingsReloadKey, setSettingsReloadKey] = useState(0)
  const [runtimeSummariesReloadKey, setRuntimeSummariesReloadKey] = useState(0)
  const loadedRef = useRef(false)
  const listGeneration = useRef(0)
  const sparkGeneration = useRef(0)
  const settingsGeneration = useRef(0)
  const runtimeSummariesGeneration = useRef(0)

  const searchQuery = parseMonitoringSearchQuery(searchParams)
  const quickView = parseMonitoringQuickView(searchParams)
  const sortState = parseMonitoringSortState(searchParams)
  const filterState = useMemo(() => parseMonitoringFilters(searchParams), [searchParams])
  const selectedIds = useMemo(() => parseMonitoringSelectedIds(searchParams), [searchParams])
  const listHref = currentMonitoringListHref(location.search)
  const detailState = monitoringListNavigationState(location.state, listHref)
  const navigationLocked = pendingBatchAction !== null || commandOpen || batchSubmitting || upgradeOpen
  const selectionSnapshotReady = snapshotReadAt !== null
  const waiting = useHeartbeatReconnect(records, () => {
    if (!refreshing) setListReloadKey((key) => key + 1)
  })
  const monitoring = useMemo(() => (
    waiting.size === 0
      ? records
      : records.map((record) => (
        waiting.has(record.monitoring_instance_id) ? { ...record, waitingForHeartbeat: true } : record
      ))
  ), [records, waiting])

  useEffect(() => {
    const generation = ++listGeneration.current
    if (loadedRef.current) {
      setRefreshing(true)
    } else {
      setLoading(true)
      setError(null)
    }

    listMonitoringInstances()
      .then((result) => {
        if (generation !== listGeneration.current) return
        loadedRef.current = true
        setMonitoringInstances(
          result.filter((record) => (
            !record.archived_at &&
            record.lifecycle_status !== '已退役' &&
            record.is_current !== false &&
            record.vps_lifecycle_status !== 'archived'
          )),
        )
        setError(null)
        setSnapshotReadAt(new Date())
        setLoading(false)
        setRefreshing(false)
      })
      .catch((value: unknown) => {
        if (generation !== listGeneration.current) return
        setError(describeError(value, '加载监控实例列表失败'))
        setLoading(false)
        setRefreshing(false)
      })

    return () => {
      listGeneration.current += 1
    }
  }, [listReloadKey])

  useEffect(() => {
    const generation = ++sparkGeneration.current
    listMonitoringInstanceSparklines(['cpu_usage_pct', 'mem_used_pct', 'disk_used_pct'])
      .then((data) => {
        if (generation !== sparkGeneration.current) return
        setSparklines(data)
        setSparklinesError(null)
      })
      .catch((value: unknown) => {
        if (generation !== sparkGeneration.current) return
        setSparklinesError(describeError(value, '24小时趋势不可用'))
      })
    return () => {
      sparkGeneration.current += 1
    }
  }, [sparkReloadKey])

  useEffect(() => {
    const generation = ++runtimeSummariesGeneration.current
    listMonitoringInstanceRuntimeSummaries()
      .then((data) => {
        if (generation !== runtimeSummariesGeneration.current) return
        setRuntimeSummaries(data)
        setRuntimeSummariesError(null)
      })
      .catch((value: unknown) => {
        if (generation !== runtimeSummariesGeneration.current) return
        setRuntimeSummariesError(describeError(value, '运行时长与网络速率不可用'))
      })
    return () => {
      runtimeSummariesGeneration.current += 1
    }
  }, [runtimeSummariesReloadKey])

  useEffect(() => {
    const generation = ++settingsGeneration.current
    getSettings()
      .then((settings) => {
        if (generation !== settingsGeneration.current) return
        const policy = readHeartbeatFreshnessPolicy(settings.incident_defaults)
        setHeartbeatPolicy(policy)
        setThresholds(resolveThresholds(settings.incident_defaults))
        setSettingsError(policy ? null : '新鲜度策略不可用')
        setSettingsResolved(true)
      })
      .catch((value: unknown) => {
        if (generation !== settingsGeneration.current) return
        setHeartbeatPolicy(null)
        setThresholds(null)
        setSettingsError(describeError(value, '新鲜度策略不可用'))
        setSettingsResolved(true)
      })
    return () => {
      settingsGeneration.current += 1
    }
  }, [settingsReloadKey])

  const freshnessById = useMemo(() => {
    const now = snapshotReadAt ?? new Date()
    const map = new Map<string, HeartbeatFreshness>()
    for (const monitoringInstance of monitoring) {
      map.set(
        monitoringInstance.monitoring_instance_id,
        classifyHeartbeatFreshness(
          monitoringInstance.last_trusted_online_at ?? undefined,
          heartbeatPolicy,
          now,
          settingsResolved,
        ),
      )
    }
    return map
  }, [monitoring, heartbeatPolicy, snapshotReadAt, settingsResolved])

  const staleHeartbeatCount = useMemo(() => {
    let count = 0
    for (const monitoringInstance of monitoring) {
      if (waiting.has(monitoringInstance.monitoring_instance_id)) continue
      if (freshnessById.get(monitoringInstance.monitoring_instance_id)?.kind === 'stale') {
        count += 1
      }
    }
    return count
  }, [monitoring, freshnessById, waiting])

  const abnormalMonitoringInstanceCount = useMemo(
    () => countAbnormalMonitoringInstances(monitoring),
    [monitoring],
  )
  const pendingOnboardingMonitoringInstanceCount = useMemo(
    () => countPendingOnboardingMonitoringInstances(monitoring),
    [monitoring],
  )
  const maintenanceOrPausedMonitoringInstanceCount = useMemo(
    () => countMaintenanceOrPausedMonitoringInstances(monitoring),
    [monitoring],
  )
  const bindingConflictMonitoringInstanceCount = useMemo(
    () => countBindingConflictMonitoringInstances(monitoring),
    [monitoring],
  )

  const baseMonitoringInstances = useMemo(
    () => monitoring.filter((monitoringInstance) => matchesMonitoringQuickView(monitoringInstance, quickView)),
    [monitoring, quickView],
  )

  const filteredMonitoringInstances = useMemo(() => {
    return baseMonitoringInstances.filter((monitoringInstance) => {
      if (!matchesMonitoringFilters(monitoringInstance, filterState)) return false
      return matchesMonitoringSearch(monitoringInstance, searchQuery)
    })
  }, [baseMonitoringInstances, filterState, searchQuery])

  const readingsById = useMemo(
    () => new Map(monitoring.map((m) => [m.monitoring_instance_id, hostReadings(sparklines, m.monitoring_instance_id, thresholds)])),
    [monitoring, sparklines, thresholds],
  )

  const sortedFilteredMonitoringInstances = useMemo(() => {
    if (!sortState) return filteredMonitoringInstances
    const sorted = [...filteredMonitoringInstances]
    sorted.sort((a, b) => {
      let cmp = 0
      if (sortState.key === 'identity') {
        cmp = (a.display_name || '').localeCompare(b.display_name || '', 'zh-Hans-CN')
      } else if (sortState.key === 'issue') {
        cmp = (a.current_active_incident_count ?? 0) - (b.current_active_incident_count ?? 0)
      } else if (sortState.key === 'location') {
        cmp = monitoringLocationLine(a).localeCompare(monitoringLocationLine(b), 'zh-Hans-CN')
      } else if (sortState.key === 'health') {
        cmp = compareMonitoringHealth(a, b)
      } else if (sortState.key === 'cpu' || sortState.key === 'mem' || sortState.key === 'disk') {
        const av = readingsById.get(a.monitoring_instance_id)?.[sortState.key].latest
        const bv = readingsById.get(b.monitoring_instance_id)?.[sortState.key].latest
        if (av == null && bv == null) return 0
        if (av == null) return 1
        if (bv == null) return -1
        cmp = av - bv
      } else if (sortState.key === 'heartbeat') {
        cmp = compareMonitoringHeartbeat(
          freshnessById.get(a.monitoring_instance_id) ?? { kind: 'missing' },
          freshnessById.get(b.monitoring_instance_id) ?? { kind: 'missing' },
        )
      }
      return sortState.direction === 'desc' ? -cmp : cmp
    })
    return sorted
  }, [filteredMonitoringInstances, sortState, freshnessById, readingsById])

  const visibleEligibleIds = useMemo(
    () => sortedFilteredMonitoringInstances
      .filter((monitoringInstance) => !monitoringInstance.archived_at)
      .map((monitoringInstance) => monitoringInstance.monitoring_instance_id),
    [sortedFilteredMonitoringInstances],
  )
  const visibleEligibleSet = useMemo(() => new Set(visibleEligibleIds), [visibleEligibleIds])
  const selectedIdsForView = (
    selectionSnapshotReady && frozenBatchIds === null
      ? selectedIds.filter((id) => visibleEligibleSet.has(id))
      : selectedIds
  )

  useEffect(() => {
    if (!selectionSnapshotReady || frozenBatchIds !== null) return
    const nextSelectedIds = selectedIds.filter((id) => visibleEligibleSet.has(id))
    const next = new URLSearchParams(searchParams)
    writeMonitoringSelectedIds(next, nextSelectedIds)
    if (next.toString() === searchParams.toString()) return
    setSearchParams(next, { replace: true, state: location.state })
  }, [
    frozenBatchIds,
    location.state,
    searchParams,
    selectedIds,
    selectionSnapshotReady,
    setSearchParams,
    visibleEligibleSet,
  ])

  const selectedSet = new Set(selectedIdsForView)
  const selectedVisibleCount = visibleEligibleIds.filter((id) => selectedSet.has(id)).length
  const allVisibleSelected = visibleEligibleIds.length > 0 && selectedVisibleCount === visibleEligibleIds.length
  const someVisibleSelected = selectedVisibleCount > 0 && !allVisibleSelected
  const batchTargetIds = frozenBatchIds ?? selectedIdsForView

  const hasActiveFilters = hasActiveMonitoringFilters(filterState)
  const groupOptions = useMemo(
    () => distinctSorted(monitoring.map((monitoringInstance) => monitoringInstance.group)).map((value) => ({ value, label: value })),
    [monitoring],
  )
  const regionOptions = useMemo(
    () => distinctSorted(monitoring.map((monitoringInstance) => monitoringInstance.region)).map((value) => ({ value, label: value })),
    [monitoring],
  )
  const cityOptions = useMemo(
    () => distinctSorted(monitoring.map((monitoringInstance) => monitoringInstance.city)).map((value) => ({ value, label: value })),
    [monitoring],
  )
  const providerOptions = useMemo(
    () => distinctSorted(monitoring.map((monitoringInstance) => monitoringInstance.provider)).map((value) => ({ value, label: value })),
    [monitoring],
  )
  const labelOptions = useMemo(
    () => distinctSorted(monitoring.flatMap((monitoringInstance) => monitoringInstance.labels)).map((value) => ({ value, label: value })),
    [monitoring],
  )

  function navigateQuery(next: URLSearchParams, replace: boolean, flushSync = false) {
    setSearchParams(next, { replace, state: location.state, flushSync })
  }

  function refreshAll() {
    setListReloadKey((key) => key + 1)
    setSparkReloadKey((key) => key + 1)
    setSettingsReloadKey((key) => key + 1)
    setRuntimeSummariesReloadKey((key) => key + 1)
  }

  function setQuickView(view: MonitoringInstanceQuickView) {
    if (navigationLocked) return
    const next = new URLSearchParams(searchParams)
    writeMonitoringQuickView(next, view)
    navigateQuery(next, false)
  }

  function setSearchQuery(value: string) {
    if (navigationLocked) return
    const next = new URLSearchParams(searchParams)
    writeMonitoringSearchQuery(next, value)
    navigateQuery(next, true, true)
  }

  function handleSortChange(key: string) {
    if (navigationLocked) return
    const sortKey = key as MonitoringInstanceSortKey
    let nextSort: MonitoringInstanceSortState | null
    if (sortState?.key === sortKey) {
      nextSort = { key: sortKey, direction: sortState.direction === 'asc' ? 'desc' : 'asc' }
    } else {
      nextSort = { key: sortKey, direction: ['cpu', 'mem', 'disk', 'health'].includes(sortKey) ? 'desc' : 'asc' }
    }
    const next = new URLSearchParams(searchParams)
    writeMonitoringSort(next, nextSort)
    navigateQuery(next, true)
  }

  function sortOldestHeartbeat() {
    if (navigationLocked) return
    const next = new URLSearchParams(searchParams)
    if (quickView !== 'all') writeMonitoringQuickView(next, 'all')
    writeMonitoringSort(next, { key: 'heartbeat', direction: 'asc' })
    navigateQuery(next, true)
  }

  function applyFilters(nextFilters: MonitoringInstanceFilterState) {
    if (navigationLocked) return
    const next = new URLSearchParams(searchParams)
    writeMonitoringFilters(next, nextFilters)
    navigateQuery(next, true)
  }

  function replaceSelectedIds(nextSelectedIds: string[]) {
    const next = new URLSearchParams(searchParams)
    writeMonitoringSelectedIds(next, nextSelectedIds)
    navigateQuery(next, true, true)
  }

  function toggleSelected(monitoringInstanceId: string) {
    if (navigationLocked) return
    if (!visibleEligibleIds.includes(monitoringInstanceId)) return
    replaceSelectedIds(
      selectedIdsForView.includes(monitoringInstanceId)
        ? selectedIdsForView.filter((id) => id !== monitoringInstanceId)
        : [...selectedIdsForView, monitoringInstanceId],
    )
  }

  function toggleSelectAll(checked: boolean) {
    if (navigationLocked) return
    replaceSelectedIds(checked ? [...visibleEligibleIds] : [])
  }

  function clearFilterFields() {
    if (navigationLocked) return
    const next = new URLSearchParams(searchParams)
    clearMonitoringFilters(next)
    navigateQuery(next, true)
  }

  function clearAllFilters() {
    if (navigationLocked) return
    const next = new URLSearchParams(searchParams)
    clearMonitoringFilters(next)
    writeMonitoringSearchQuery(next, '')
    writeMonitoringQuickView(next, 'all')
    navigateQuery(next, true)
  }

  async function executeBatchAction(action: string) {
    const monitoringInstanceIDs = batchTargetIds
    if (action === 'agent-upgrade') {
      if (monitoringInstanceIDs.length === 0) return
      setBatchError(null)
      setBatchNotice(null)
      setFrozenBatchIds([...monitoringInstanceIDs])
      setUpgradeOpen(true)
      return
    }
    if (action === 'pause') {
      setBatchError(null)
      setBatchNotice(null)
      setBatchPauseReviews([])
      setBatchPauseConfirmations({})
      setFrozenBatchIds([...monitoringInstanceIDs])
      setPendingBatchAction('pause')
      return
    }
    if (monitoringInstanceIDs.length === 0) {
      replaceSelectedIds([])
      return
    }
    setFrozenBatchIds([...monitoringInstanceIDs])
    setBatchSubmitting(true)
    setBatchError(null)
    setBatchNotice(null)
    try {
      const res = await postMonitoringInstanceBatch(monitoringInstanceIDs, action)
      const failed = res.results.filter((result) => !result.ok)
      if (failed.length > 0) {
        const succeeded = monitoringInstanceIDs.length - failed.length
        const actionName = BATCH_ACTION_LABELS[action] ?? '批量操作'
        setBatchError(
          succeeded > 0
            ? `${actionName}部分失败：${succeeded} 台已生效，${failed.length}/${monitoringInstanceIDs.length} 个监控实例失败`
            : `${failed.length}/${monitoringInstanceIDs.length} 个监控实例失败`,
        )
      } else {
        const actionName = BATCH_ACTION_LABELS[action] ?? '批量操作'
        setBatchNotice(`已对 ${monitoringInstanceIDs.length} 台监控实例执行「${actionName}」`)
      }
    } catch (e) {
      setBatchError(describeError(e, '批量操作失败'))
    } finally {
      setBatchSubmitting(false)
      replaceSelectedIds([])
      setFrozenBatchIds(null)
      refreshAll()
    }
  }

  async function executeBatchPauseConfirmed() {
    const monitoringInstanceIDs = frozenBatchIds ?? batchTargetIds
    if (monitoringInstanceIDs.length === 0) {
      setPendingBatchAction(null)
      replaceSelectedIds([])
      setFrozenBatchIds(null)
      return
    }
    setFrozenBatchIds([...monitoringInstanceIDs])
    setBatchSubmitting(true)
    setBatchError(null)
    setBatchNotice(null)
    try {
      const reviews = await Promise.all(monitoringInstanceIDs.map(async (id) => {
        try {
          return await getMonitoringInstanceManagementReview(id)
        } catch {
          return null
        }
      }))
      if (reviews.some((review) => review === null)) {
        setBatchError('共享影响预览加载失败，未执行批量暂停')
        return
      }
      const confirmations: Record<string, GlobalActionConfirmation> = {}
      const missing = reviews.filter((review) => {
        if (!review) return false
        const id = review.record.monitoring_instance_id
        if (!requiresSharedImpactConfirmation(review.dependency_impacts ?? [], 'monitoring_instance', id)) return false
        const existing = batchPauseConfirmations[id]
        if (existing?.confirm_shared_impact && existing.preview_digest === review.preview_digest) {
          confirmations[id] = existing
          return false
        }
        return true
      })
      if (missing.length > 0) {
        setBatchPauseReviews(reviews.filter((review): review is MonitoringInstanceManagementReview => review !== null))
        setBatchError('有监控实例影响多台 VPS。请确认共享影响后再暂停。')
        return
      }
      const res = await postMonitoringInstanceBatch(
        monitoringInstanceIDs,
        'pause',
        Object.keys(confirmations).length > 0 ? confirmations : undefined,
      )
      const failed = res.results.filter((result) => !result.ok)
      if (failed.length > 0) {
        setBatchError(`${failed.length}/${monitoringInstanceIDs.length} 个监控实例失败`)
      } else {
        setBatchNotice(`已暂停 ${monitoringInstanceIDs.length} 台监控实例`)
      }
      setPendingBatchAction(null)
      setBatchPauseReviews([])
      setBatchPauseConfirmations({})
      replaceSelectedIds([])
      setFrozenBatchIds(null)
    } catch (e) {
      setBatchError(describeError(e, '批量暂停失败'))
    } finally {
      setBatchSubmitting(false)
      refreshAll()
    }
  }

  async function executeBatchCommand(commandId: string, options: { confirmedSensitive?: boolean } = {}) {
    const selectedCommandID = commandId.trim()
    if (!selectedCommandID) return
    const monitoringInstanceIDs = frozenBatchIds ?? batchTargetIds
    if (monitoringInstanceIDs.length === 0) {
      setCommandOpen(false)
      replaceSelectedIds([])
      setFrozenBatchIds(null)
      return
    }
    setFrozenBatchIds([...monitoringInstanceIDs])
    setBatchSubmitting(true)
    setBatchError(null)
    setBatchNotice(null)
    let failCount = 0
    for (const monitoringInstanceID of monitoringInstanceIDs) {
      try {
        await postMonitoringInstanceAction(monitoringInstanceID, selectedCommandID, options)
      } catch {
        failCount++
      }
    }
    setBatchSubmitting(false)
    setCommandOpen(false)
    replaceSelectedIds([])
    setFrozenBatchIds(null)
    setCommandID('')
    if (failCount > 0) {
      setBatchError(`${monitoringInstanceIDs.length - failCount} 个监控实例已下发，${failCount} 个失败，等待 agent 执行`)
    } else {
      const commandName = COMMAND_LABELS[selectedCommandID] ?? selectedCommandID
      setBatchNotice(`已向 ${monitoringInstanceIDs.length} 台监控实例下发 ${commandName}，等待 agent 执行`)
    }
    refreshAll()
  }

  const compareHref = selectedIdsForView.length === 2
    ? `/monitoring/compare?${selectedIdsForView.map((id) => `id=${encodeURIComponent(id)}`).join('&')}`
    : ''
  const settingsFreshnessUnavailable = settingsResolved && heartbeatPolicy === null
  const summaryCountsReady = snapshotReadAt !== null
  const empty = !hasActiveFilters && searchQuery.trim() === '' && baseMonitoringInstances.length === 0

  type PageNotice = {
    key: string
    tone: 'critical' | 'alert' | 'stale' | 'ok'
    text: string
    action?: { label: string; onClick: () => void }
  }

  const notices: PageNotice[] = []
  if (batchError && pendingBatchAction !== 'pause') {
    notices.push({
      key: 'batch-error',
      tone: 'critical',
      text: batchError,
      action: { label: '关闭', onClick: () => setBatchError(null) },
    })
  } else if (batchNotice) {
    notices.push({
      key: 'batch-notice',
      tone: 'ok',
      text: batchNotice,
      action: { label: '关闭', onClick: () => setBatchNotice(null) },
    })
  }
  if (waiting.size > 0 && sortedFilteredMonitoringInstances.some((record) => waiting.has(record.monitoring_instance_id))) {
    notices.push({ key: 'waiting', tone: 'stale', text: HEARTBEAT_RECONNECT_DETAIL })
  }
  if (error && monitoring.length > 0) {
    notices.push({
      key: 'list',
      tone: 'critical',
      text: `列表刷新失败，仍显示上次读取结果。${error}`,
      action: { label: '重试', onClick: refreshAll },
    })
  }
  if (sparklines?.history_bucket_alignment === 'may_be_approximate') {
    notices.push({
      key: 'approx',
      tone: 'stale',
      text: '历史趋势中的归档时间桶可能与图表刻度近似对齐。',
    })
  }
  if (sparklinesError) {
    notices.push({
      key: 'spark',
      tone: 'alert',
      text: `24 小时历史趋势不可用。${sparklinesError}`,
      action: { label: '重试趋势', onClick: () => setSparkReloadKey((key) => key + 1) },
    })
  }
  if (runtimeSummariesError) {
    notices.push({
      key: 'runtime',
      tone: 'alert',
      text: `${runtimeSummaries ? '运行时长与网络速率刷新失败，仍显示上次读取结果。' : '运行时长与网络速率不可用。'}${runtimeSummariesError}`,
      action: { label: '重试运行指标', onClick: () => setRuntimeSummariesReloadKey((key) => key + 1) },
    })
  }
  if (settingsFreshnessUnavailable) {
    notices.push({
      key: 'policy',
      tone: 'alert',
      text: `新鲜度策略不可用，心跳时间仍保留。${thresholds ? '' : '指标颜色不按配置阈值着色。'}${settingsError && settingsError !== '新鲜度策略不可用' ? settingsError : ''}`,
      action: { label: '重试策略', onClick: () => setSettingsReloadKey((key) => key + 1) },
    })
  }

  return (
    <div className="hf-page fl">
      <PageHead
        title="监控"
        meta={
          snapshotReadAt ? (
            <span className="fl-head-meta">
              <span title={snapshotReadAt.toLocaleString('zh-CN')}>
                {monitoring.length} 台 · {snapshotReadAt.toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit' })} 读取
              </span>
              {staleHeartbeatCount > 0 ? (
                <>
                  <span className="fl-head-sep" aria-hidden="true">·</span>
                  <button
                    type="button"
                    className={cx('fl-head-stale', sortState?.key === 'heartbeat' && sortState.direction === 'asc' && 'is-sorted')}
                    disabled={navigationLocked}
                    title="点击按最久未上报心跳排序"
                    onClick={sortOldestHeartbeat}
                  >
                    <Icon name="clock" size={12} />
                    {staleHeartbeatCount} 台数据陈旧
                  </button>
                </>
              ) : null}
            </span>
          ) : null
        }
        actions={
          <>
            <button
              type="button"
              className="btn md ghost"
              onClick={refreshAll}
              disabled={refreshing || loading || navigationLocked}
            >
              <Icon name="refresh" size={14} className={refreshing ? 'fl-turning' : ''} />
              {refreshing ? '正在刷新…' : '刷新'}
            </button>
            <Link
              className="btn md ghost"
              to="/monitoring/upgrades"
              aria-disabled={navigationLocked || undefined}
              onClick={(event) => {
                if (navigationLocked) event.preventDefault()
              }}
            >
              Agent 升级记录
            </Link>
            <Link
              className="btn md primary"
              to="/vps?view=unlinked"
              title="从尚未关联监控的 VPS 创建实例并接入 agent"
              aria-disabled={navigationLocked || undefined}
              onClick={(event) => {
                if (navigationLocked) event.preventDefault()
              }}
            >
              从未关联 VPS 接入
            </Link>
          </>
        }
      />

      {notices.map((notice) => (
        <Notice
          key={notice.key}
          tone={notice.tone}
          action={
            notice.action ? (
              <button type="button" className="btn sm ghost" onClick={notice.action.onClick}>
                {notice.action.label}
              </button>
            ) : null
          }
        >
          {notice.text}
        </Notice>
      ))}

      <Panel flush className="fl-panel" aria-label="监控实例">
        <div className="hf-toolbar">
          <QuickViews
            idBase={QUICK_VIEW_ID_BASE}
            label="关注视图"
            value={quickView}
            disabled={navigationLocked}
            onChange={setQuickView}
            items={[
              { value: 'all', label: '全部', count: summaryCountsReady ? monitoring.length : undefined },
              { value: 'abnormal', label: '异常', tone: 'critical', count: summaryCountsReady ? abnormalMonitoringInstanceCount : undefined },
              { value: 'onboarding', label: '待接入', tone: 'notice', count: summaryCountsReady ? pendingOnboardingMonitoringInstanceCount : undefined },
              { value: 'runtime-attention', label: '维护/暂停', tone: 'maintenance', count: summaryCountsReady ? maintenanceOrPausedMonitoringInstanceCount : undefined },
              { value: 'binding-conflict', label: '绑定异常', tone: 'alert', count: summaryCountsReady ? bindingConflictMonitoringInstanceCount : undefined },
            ]}
          />
          <span className="hf-spring" />
          <label className={cx('hf-search fl-search', navigationLocked && 'is-disabled')}>
            <Icon name="search" size={15} />
            <input
              type="search"
              value={searchQuery}
              placeholder="名称、ID、位置或标签"
              aria-label="搜索监控实例"
              disabled={navigationLocked}
              onChange={(event) => setSearchQuery(event.target.value)}
            />
            {searchQuery ? (
              <button
                type="button"
                aria-label="清除搜索"
                disabled={navigationLocked}
                onClick={() => setSearchQuery('')}
              >
                <Icon name="x" size={12} />
              </button>
            ) : null}
          </label>
          <FleetFilters
            value={filterState}
            disabled={navigationLocked}
            onChange={applyFilters}
            onClear={clearFilterFields}
            active={hasActiveFilters}
            options={{
              group: groupOptions,
              region: regionOptions,
              city: cityOptions,
              provider: providerOptions,
              labels: labelOptions,
            }}
          />
        </div>

        <div
          id={quickViewPanelId(QUICK_VIEW_ID_BASE)}
          role="tabpanel"
          aria-labelledby={quickViewTabId(QUICK_VIEW_ID_BASE, quickView)}
        >
          {loading && monitoring.length === 0 ? (
            <PageState kind="loading" title="正在加载监控实例列表…" />
          ) : error && monitoring.length === 0 ? (
            <PageState
              kind="error"
              title="监控实例列表不可用"
              description={error}
              action={
                <button type="button" className="btn md secondary" onClick={refreshAll}>
                  重试
                </button>
              }
            />
          ) : sortedFilteredMonitoringInstances.length === 0 ? (
            <EmptyFleet
              view={quickView}
              scoped={empty}
              onClear={clearAllFilters}
              onOnboard={() => navigate('/vps?view=unlinked')}
            />
          ) : (
            <FleetTable
              rows={sortedFilteredMonitoringInstances}
              readings={readingsById}
              runtime={runtimeSummaries}
              freshness={freshnessById}
              readAt={snapshotReadAt}
              selected={selectedSet}
              allSelected={allVisibleSelected}
              someSelected={someVisibleSelected}
              locked={navigationLocked}
              busy={refreshing}
              sort={sortState}
              onSort={handleSortChange}
              onToggle={toggleSelected}
              onToggleAll={toggleSelectAll}
              detailState={detailState}
              approximate={sparklines?.history_bucket_alignment === 'may_be_approximate'}
            />
          )}
        </div>
      </Panel>

      <SelectionBar
        onClear={() => replaceSelectedIds([])}
        selectedCount={selectedIdsForView.length}
        confirmedBatchCount={batchTargetIds.length}
        batchSubmitting={batchSubmitting}
        batchError={batchError}
        commandOpen={commandOpen}
        commandID={commandID}
        pendingBatchAction={pendingBatchAction}
        navigationLocked={navigationLocked}
        compareHref={compareHref}
        compareState={detailState}
        onBatchAction={(action) => void executeBatchAction(action)}
        onCommandOpenChange={(open) => {
          setCommandOpen(open)
          if (open) {
            setBatchError(null)
            setBatchNotice(null)
            setFrozenBatchIds([...selectedIdsForView])
          } else if (pendingBatchAction === null) {
            setFrozenBatchIds(null)
          }
        }}
        onCommandIDChange={setCommandID}
        onExecuteBatchCommand={(commandId, options) => void executeBatchCommand(commandId, options)}
        onConfirmBatchPause={() => void executeBatchPauseConfirmed()}
        pauseSharedContent={
          batchPauseReviews.length > 0 ? (
            <div className="fl-shared-checks">
              {batchPauseReviews.map((review) => {
                const id = review.record.monitoring_instance_id
                if (!requiresSharedImpactConfirmation(review.dependency_impacts ?? [], 'monitoring_instance', id)) return null
                const checked = Boolean(batchPauseConfirmations[id]?.confirm_shared_impact)
                return (
                  <label key={id} className="hf-check">
                    <input
                      type="checkbox"
                      checked={checked}
                      disabled={batchSubmitting}
                      onChange={(event) => {
                        setBatchPauseConfirmations((current) => ({
                          ...current,
                          [id]: {
                            preview_digest: review.preview_digest,
                            confirm_shared_impact: event.target.checked,
                          },
                        }))
                      }}
                    />
                    <span>
                      确认 {review.record.display_name || id} 对多台 VPS 的影响。摘要{' '}
                      <code className="mono">{review.preview_digest}</code>
                    </span>
                  </label>
                )
              })}
            </div>
          ) : null
        }
        onCancelBatchPause={() => {
          setPendingBatchAction(null)
          setFrozenBatchIds(null)
          setBatchPauseReviews([])
          setBatchPauseConfirmations({})
          setBatchError(null)
        }}
      />

      <AgentUpgradePlanDialog
        open={upgradeOpen}
        subjects={batchTargetIds.map((id) => ({
          instance_id: id,
          name: monitoring.find((record) => record.monitoring_instance_id === id)?.display_name || id,
        }))}
        onClose={() => {
          setUpgradeOpen(false)
          setFrozenBatchIds(null)
        }}
        onCreated={(batch) => {
          setUpgradeOpen(false)
          setFrozenBatchIds(null)
          navigate(agentUpgradeBatchPath(batch.id))
        }}
      />
    </div>
  )
}

const EMPTY: Record<Exclude<MonitoringInstanceQuickView, 'all'>, [string, string]> = {
  'binding-conflict': ['没有绑定异常监控实例', '当前没有等待绑定确认的监控实例。'],
  'runtime-attention': ['没有维护或暂停监控实例', '当前没有维护中或暂停监控的监控实例。'],
  abnormal: ['没有已知异常监控实例', '当前没有健康为关注、告警或严重的监控实例。'],
  onboarding: ['没有待接入监控实例', '当前没有待接入或绑定待处理的监控实例。'],
}

function EmptyFleet({
  view,
  scoped,
  onClear,
  onOnboard,
}: {
  view: MonitoringInstanceQuickView
  scoped: boolean
  onClear: () => void
  onOnboard: () => void
}) {
  if (!scoped) {
    return (
      <PageState
        kind="empty"
        title="没有匹配当前筛选的监控实例"
        action={
          <button type="button" className="btn md secondary" onClick={onClear}>
            清空筛选
          </button>
        }
      />
    )
  }
  if (view !== 'all') {
    return <PageState kind="empty" title={EMPTY[view][0]} description={EMPTY[view][1]} />
  }
  return (
    <PageState
      kind="empty"
      title="还没有接入主机"
      description="从未关联 VPS 中选择一台，创建监控实例并接入 agent。"
      action={
        <button type="button" className="btn md primary" onClick={onOnboard}>
          选择未关联 VPS
        </button>
      }
    />
  )
}
