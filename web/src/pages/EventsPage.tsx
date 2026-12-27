import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { useSearchParams } from 'react-router-dom'

import { Button } from '../components/atoms'
import { FilterChip, FilterSelect } from '../components/filters'
import { ApiError, listMonitoringInstances, listTargets } from '../lib/api'
import { listEvents } from '../lib/observabilityApi'
import {
  STATE_CHANGE_EVENT_TYPE_LABELS,
  type EventListFilter,
  type StateChangeEventRecord,
  type StateChangeEventType,
} from '../lib/types'
import { Icon, PageHead, Panel, SearchField, Views } from '../ui'
import { EventsDensityBand } from './events/EventsDensityBand'
import { EventsDetailDrawer } from './events/EventsDetailDrawer'
import { EventsFilterDrawer } from './events/EventsFilterDrawer'
import { EventsStreamSection } from './events/EventsStreamSection'
import {
  ALLOWED_EVENT_TYPES,
  ALLOWED_TIME_RANGES,
  DEFAULT_FILTERS,
  DEFAULT_LIMIT,
  EVENT_TYPE_SELECT_OPTIONS,
  INCIDENT_CLASS_OPTIONS,
  OBJECT_TYPE_OPTIONS,
  PAGE_SIZE,
  TIME_RANGE_DURATIONS_MS,
  TIME_RANGE_LABELS,
} from './events/eventsPageConstants'
import type { EventsPageState, FilterState, TimeRange } from './events/types'
import './events/events.css'

type EventViewKey = 'all' | 'anomaly' | 'recovery' | 'maintenance'

type BandContext = {
  nonTimeKey: string
  startMs: number
  endMs: number
  sourceRange: TimeRange
  events: StateChangeEventRecord[]
}

function nonTimeFilterKey(filters: FilterState): string {
  return JSON.stringify([
    filters.object_type,
    filters.object_id,
    filters.severity,
    filters.event_type,
    filters.label,
    filters.notification_only,
    filters.recovery_only,
    filters.maintenance_only,
    filters.include_backfilled,
  ])
}

function parseCustomWindowMs(fromRaw: string, toRaw: string, events: readonly StateChangeEventRecord[], nowMs: number): { startMs: number; endMs: number } | null {
  const fromMs = fromRaw.trim() ? Date.parse(fromRaw.trim()) : NaN
  const toMs = toRaw.trim() ? Date.parse(toRaw.trim()) : NaN
  const hasFrom = Number.isFinite(fromMs)
  const hasTo = Number.isFinite(toMs)
  if (!hasFrom && !hasTo) return null
  const times = events.map((e) => Date.parse(e.created_at)).filter(Number.isFinite)
  if (hasFrom && hasTo) {
    return toMs > fromMs ? { startMs: fromMs, endMs: toMs } : { startMs: fromMs, endMs: fromMs + 86_400_000 }
  }
  if (hasFrom) {
    const endMs = Math.max(nowMs, ...times, fromMs + 3_600_000)
    return { startMs: fromMs, endMs }
  }
  const earliest = times.length ? Math.min(...times) : toMs - 86_400_000
  return { startMs: Math.min(earliest, toMs - 3_600_000), endMs: toMs }
}

function isObjectType(value: string | null): value is FilterState['object_type'] {
  return value === 'monitoring_instance' || value === 'target'
}
function isSeverity(value: string | null): value is FilterState['severity'] {
  return value === '关注' || value === '告警' || value === '严重'
}
function isEventType(value: string | null): value is StateChangeEventType {
  return value !== null && ALLOWED_EVENT_TYPES.has(value as StateChangeEventType)
}
function isTimeRange(value: string | null): value is TimeRange {
  return value !== null && ALLOWED_TIME_RANGES.has(value as TimeRange)
}
function isValidDateInput(value: string): boolean {
  return value.trim() !== '' && !Number.isNaN(Date.parse(value.trim()))
}
function normalizeDateInput(value: string): string {
  const trimmed = value.trim()
  return isValidDateInput(trimmed) ? trimmed : ''
}

const RFC3339_TIMESTAMP_RE =
  /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:[zZ]|[+-]\d{2}:\d{2})$/

function formatOffsetIso(date: Date): string {
  const year = date.getFullYear()
  if (year < 0 || year > 9999) return date.toISOString()
  const pad = (n: number) => (n < 10 ? `0${n}` : `${n}`)
  const yearStr = String(year).padStart(4, '0')
  const tzOffsetMin = -Math.trunc(date.getTimezoneOffset())
  const sign = tzOffsetMin >= 0 ? '+' : '-'
  const absMin = Math.abs(tzOffsetMin)
  const hh = pad(Math.floor(absMin / 60))
  const mm = pad(absMin % 60)
  const ms = date.getMilliseconds()
  const frac = ms > 0 ? `.${String(ms).padStart(3, '0')}` : ''
  const candidate = `${yearStr}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}${frac}${sign}${hh}:${mm}`
  return Date.parse(candidate) === date.getTime() ? candidate : date.toISOString()
}

function serializeDateInput(value: string): string {
  const trimmed = normalizeDateInput(value)
  if (!trimmed) return ''
  if (RFC3339_TIMESTAMP_RE.test(trimmed)) return trimmed
  if (/^\d{4}-\d{2}-\d{2}$/.test(trimmed)) return trimmed
  const parsed = new Date(trimmed)
  return Number.isNaN(parsed.getTime()) ? '' : formatOffsetIso(parsed)
}

function normalizeDateForApi(value: string): string {
  const trimmed = normalizeDateInput(value)
  if (!trimmed) return ''
  if (RFC3339_TIMESTAMP_RE.test(trimmed)) return trimmed
  if (/^\d{4}-\d{2}-\d{2}$/.test(trimmed)) {
    const parsed = new Date(trimmed)
    return Number.isNaN(parsed.getTime()) ? '' : parsed.toISOString()
  }
  const parsed = new Date(trimmed)
  return Number.isNaN(parsed.getTime()) ? '' : formatOffsetIso(parsed)
}

function parseEventSearchParams(searchParams: URLSearchParams): FilterState {
  const rawTimeRange = searchParams.get('time_range')
  const timeRange = isTimeRange(rawTimeRange) ? rawTimeRange : DEFAULT_FILTERS.time_range
  const customRange = timeRange === 'custom'
  const rawObjectType = searchParams.get('object_type')
  const rawSeverity = searchParams.get('severity')
  const rawEventType = searchParams.get('event_type')

  return {
    object_type: isObjectType(rawObjectType) ? rawObjectType : DEFAULT_FILTERS.object_type,
    object_id: (searchParams.get('object_id') ?? '').trim(),
    severity: isSeverity(rawSeverity) ? rawSeverity : DEFAULT_FILTERS.severity,
    event_type: isEventType(rawEventType) ? rawEventType : DEFAULT_FILTERS.event_type,
    limit: String(DEFAULT_LIMIT),
    created_from: customRange
      ? normalizeDateInput(searchParams.get('created_from') ?? '')
      : DEFAULT_FILTERS.created_from,
    created_to: customRange
      ? normalizeDateInput(searchParams.get('created_to') ?? '')
      : DEFAULT_FILTERS.created_to,
    label: (searchParams.get('label') ?? '').trim(),
    notification_only: searchParams.get('notification_only') === '1',
    recovery_only: searchParams.get('recovery_only') === '1',
    maintenance_only: searchParams.get('maintenance_only') === '1',
    include_backfilled: searchParams.get('include_backfilled') === '1',
    time_range: timeRange,
    incident_class: (searchParams.get('incident_class') ?? '').trim(),
    keyword: (searchParams.get('keyword') ?? '').trim(),
  }
}

function normalizeFilters(filters: FilterState): FilterState {
  const timeRange = isTimeRange(filters.time_range) ? filters.time_range : 'all'
  const custom = timeRange === 'custom'
  const createdFrom = custom ? serializeDateInput(filters.created_from) : ''
  const createdTo = custom ? serializeDateInput(filters.created_to) : ''
  const validCustom = custom && (Boolean(createdFrom) || Boolean(createdTo))
  return {
    object_type: isObjectType(filters.object_type) ? filters.object_type : '',
    object_id: filters.object_id.trim(),
    severity: isSeverity(filters.severity) ? filters.severity : '',
    event_type: isEventType(filters.event_type) ? filters.event_type : '',
    limit: String(DEFAULT_LIMIT),
    created_from: validCustom ? createdFrom : '',
    created_to: validCustom ? createdTo : '',
    label: filters.label.trim(),
    notification_only: Boolean(filters.notification_only),
    recovery_only: Boolean(filters.recovery_only),
    maintenance_only: Boolean(filters.maintenance_only),
    include_backfilled: Boolean(filters.include_backfilled),
    time_range: validCustom ? 'custom' : custom ? 'all' : timeRange,
    incident_class: filters.incident_class.trim(),
    keyword: filters.keyword.trim(),
  }
}

function searchParamsFromFilters(filters: FilterState): URLSearchParams {
  const normalized = normalizeFilters(filters)
  const next = new URLSearchParams()
  if (normalized.object_type) next.set('object_type', normalized.object_type)
  if (normalized.object_id) next.set('object_id', normalized.object_id)
  if (normalized.severity) next.set('severity', normalized.severity)
  if (normalized.event_type) next.set('event_type', normalized.event_type)
  if (normalized.time_range === 'custom' && (normalized.created_from || normalized.created_to)) {
    next.set('time_range', 'custom')
    if (normalized.created_from) next.set('created_from', normalized.created_from)
    if (normalized.created_to) next.set('created_to', normalized.created_to)
  } else if (normalized.time_range !== 'all') {
    next.set('time_range', normalized.time_range)
  }
  if (normalized.label) next.set('label', normalized.label)
  if (normalized.notification_only) next.set('notification_only', '1')
  if (normalized.recovery_only) next.set('recovery_only', '1')
  if (normalized.maintenance_only) next.set('maintenance_only', '1')
  if (normalized.include_backfilled) next.set('include_backfilled', '1')
  if (normalized.incident_class) next.set('incident_class', normalized.incident_class)
  if (normalized.keyword) next.set('keyword', normalized.keyword)
  return next
}

function filterKey(filters: FilterState): string {
  return searchParamsFromFilters(filters).toString()
}

function hasActiveFilters(filters: FilterState, anomalyView: boolean): boolean {
  const n = normalizeFilters(filters)
  return (
    anomalyView ||
    n.object_type !== '' ||
    n.object_id !== '' ||
    n.severity !== '' ||
    n.event_type !== '' ||
    n.created_from !== '' ||
    n.created_to !== '' ||
    n.label !== '' ||
    n.notification_only ||
    n.recovery_only ||
    n.maintenance_only ||
    n.include_backfilled ||
    n.time_range !== 'all' ||
    n.incident_class !== '' ||
    n.keyword !== ''
  )
}

function countDrawerFilters(filters: FilterState): number {
  let c = 0
  if (filters.severity) c++
  if (filters.event_type) c++
  if (filters.incident_class) c++
  if (filters.label) c++
  if (filters.object_id) c++
  if (filters.notification_only) c++
  if (filters.include_backfilled) c++
  if (filters.time_range === 'custom') c++
  return c
}

function buildFilterQuery(filters: FilterState, effectiveLimit: number): EventListFilter {
  const query: EventListFilter = {
    object_type: filters.object_type,
    object_id: filters.object_id,
    severity: filters.severity,
    event_type: filters.event_type,
    limit: effectiveLimit,
    label: filters.label,
    notification_only: filters.notification_only,
    recovery_only: filters.recovery_only,
    maintenance_only: filters.maintenance_only,
    include_backfilled: filters.include_backfilled,
  }
  if (filters.time_range === 'all') return query
  if (filters.time_range === 'custom') {
    query.created_from = normalizeDateForApi(filters.created_from)
    query.created_to = normalizeDateForApi(filters.created_to)
    return query
  }
  const now = new Date()
  const from = new Date(now.getTime() - TIME_RANGE_DURATIONS_MS[filters.time_range])
  query.created_from = from.toISOString()
  query.created_to = now.toISOString()
  return query
}

function applyTimeRange(filters: FilterState, range: TimeRange): FilterState {
  return {
    ...filters,
    time_range: range,
    created_from: range === 'custom' ? filters.created_from : '',
    created_to: range === 'custom' ? filters.created_to : '',
  }
}

function applyLocalFilters(
  events: StateChangeEventRecord[],
  incidentClass: string,
  keyword: string,
  anomalyOnly: boolean,
): StateChangeEventRecord[] {
  let result = events
  if (anomalyOnly) {
    result = result.filter((e) => e.event_type === 'incident_started' || e.event_type === 'incident_escalated')
  }
  if (incidentClass) {
    result = result.filter((e) => e.incident_class === incidentClass)
  }
  if (keyword) {
    const kw = keyword.toLowerCase()
    result = result.filter(
      (e) => e.summary.toLowerCase().includes(kw) || e.incident_class.toLowerCase().includes(kw),
    )
  }
  return result
}

function neutralizeCsvFormula(raw: string): string {
  if (raw === '') return ''
  return /^[\s]*[=+\-@\t\r]/.test(raw) ? `'${raw}` : raw
}

function escapeCsvCell(value: string): string {
  return `"${neutralizeCsvFormula(String(value ?? '')).replace(/"/g, '""')}"`
}

function exportCsv(events: StateChangeEventRecord[], nameMap: Map<string, string>) {
  const header = ['时间', '严重度', '事件类型', '异常类别', '摘要', '对象类型', '对象名称']
    .map(escapeCsvCell)
    .join(',')
  const rows = events.map((e) => {
    const name = nameMap.get(e.object_id) || e.object_id
    return [
      e.created_at,
      e.severity,
      STATE_CHANGE_EVENT_TYPE_LABELS[e.event_type] ?? e.event_type,
      e.incident_class,
      e.summary || '',
      e.object_type,
      name,
    ].map(escapeCsvCell).join(',')
  })
  const blob = new Blob(['\ufeff' + [header, ...rows].join('\n')], { type: 'text/csv;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = `events-export-${new Date().toISOString().slice(0, 10)}.csv`
  a.click()
  URL.revokeObjectURL(url)
}

export function EventsPage() {
  const [searchParams, setSearchParams] = useSearchParams()
  const appliedFilterKey = useMemo(
    () => filterKey(parseEventSearchParams(searchParams)),
    [searchParams],
  )
  const appliedFilters = useMemo(
    () => normalizeFilters(parseEventSearchParams(new URLSearchParams(appliedFilterKey))),
    [appliedFilterKey],
  )
  const [draftState, setDraftState] = useState(() => ({
    filterKey: appliedFilterKey,
    filters: appliedFilters,
  }))
  const draftFilters = draftState.filterKey === appliedFilterKey ? draftState.filters : appliedFilters
  const [keywordInput, setKeywordInput] = useState(appliedFilters.keyword)
  const [prevAppliedKeyword, setPrevAppliedKeyword] = useState(appliedFilters.keyword)
  if (prevAppliedKeyword !== appliedFilters.keyword) {
    setPrevAppliedKeyword(appliedFilters.keyword)
    if (keywordInput.trim() !== appliedFilters.keyword) {
      setKeywordInput(appliedFilters.keyword)
    }
  }

  const anomalyViewOnly = searchParams.get('view') === 'anomaly' && !appliedFilters.recovery_only && !appliedFilters.maintenance_only
  const anomalyViewRef = useRef(anomalyViewOnly)
  useLayoutEffect(() => { anomalyViewRef.current = anomalyViewOnly }, [anomalyViewOnly])
  const [baseBandRange, setBaseBandRange] = useState<Exclude<TimeRange, 'custom'>>(() =>
    appliedFilters.time_range === 'custom' ? '24h' : appliedFilters.time_range,
  )
  const [prevAppliedTimeRange, setPrevAppliedTimeRange] = useState(appliedFilters.time_range)
  if (prevAppliedTimeRange !== appliedFilters.time_range) {
    setPrevAppliedTimeRange(appliedFilters.time_range)
    if (appliedFilters.time_range !== 'custom') {
      setBaseBandRange(appliedFilters.time_range)
    }
  }
  const [mountNowMs] = useState(() => Date.now())
  const [bandContext, setBandContext] = useState<BandContext | null>(null)
  const [effectiveLimit, setEffectiveLimit] = useState(DEFAULT_LIMIT)
  const [state, setState] = useState<EventsPageState>({
    loading: true,
    error: null,
    events: [],
    exhausted: false,
  })
  const [loadingMore, setLoadingMore] = useState(false)
  const [loadMoreError, setLoadMoreError] = useState<string | null>(null)
  const [filtersDrawerOpen, setFiltersDrawerOpen] = useState(false)
  const [selectedEvent, setSelectedEvent] = useState<{ event: StateChangeEventRecord; durationText: string | null } | null>(null)
  const [page, setPage] = useState(() => {
    const p = Number(searchParams.get('page'))
    return p > 0 ? p : 1
  })
  const [nameMap, setNameMap] = useState<Map<string, string>>(new Map())
  const [reloadKey, setReloadKey] = useState(0)

  const fetchModeRef = useRef<'initial' | 'more'>('initial')
  const loadMoreBoundaryRef = useRef<{ eventId: string | undefined; previousEvents: StateChangeEventRecord[]; previousIds: Set<string> }>({
    eventId: undefined,
    previousEvents: [],
    previousIds: new Set(),
  })

  useEffect(() => {
    Promise.all([listMonitoringInstances(), listTargets()])
      .then(([monitoring, targets]) => {
        const map = new Map<string, string>()
        for (const n of monitoring) map.set(n.monitoring_instance_id, n.display_name)
        for (const t of targets) map.set(t.target_id, t.name)
        setNameMap(map)
      })
      .catch(() => {})
  }, [])

  const activeFilters = hasActiveFilters(appliedFilters, anomalyViewOnly)
  const drawerCount = countDrawerFilters(appliedFilters)

  const filteredEvents = useMemo(
    () => applyLocalFilters(state.events, appliedFilters.incident_class, appliedFilters.keyword, anomalyViewOnly),
    [state.events, appliedFilters.incident_class, appliedFilters.keyword, anomalyViewOnly],
  )

  const currentNonTimeKey = useMemo(() => nonTimeFilterKey(appliedFilters), [appliedFilters])
  const activeBandContext = useMemo(() => {
    if (!bandContext || bandContext.nonTimeKey !== currentNonTimeKey) return null
    if (appliedFilters.time_range === 'custom') {
      const customWin = parseCustomWindowMs(appliedFilters.created_from, appliedFilters.created_to, state.events, bandContext.endMs || mountNowMs)
      if (
        !customWin
        || customWin.startMs < bandContext.startMs - 60_000
        || customWin.endMs > bandContext.endMs + 60_000
      ) {
        return null
      }
    } else if (bandContext.sourceRange !== appliedFilters.time_range) {
      return null
    }
    return bandContext
  }, [bandContext, currentNonTimeKey, appliedFilters.time_range, appliedFilters.created_from, appliedFilters.created_to, state.events, mountNowMs])

  const bandContextEvents = useMemo(
    () => activeBandContext
      ? applyLocalFilters(activeBandContext.events, appliedFilters.incident_class, appliedFilters.keyword, anomalyViewOnly)
      : filteredEvents,
    [activeBandContext, appliedFilters.incident_class, appliedFilters.keyword, anomalyViewOnly, filteredEvents],
  )

  const totalPages = Math.max(1, Math.ceil(filteredEvents.length / PAGE_SIZE))
  const currentPage = Math.min(page, totalPages)

  // Sync URL params
  useEffect(() => {
    const canonicalParams = searchParamsFromFilters(appliedFilters)
    if (anomalyViewOnly) canonicalParams.set('view', 'anomaly')
    if (currentPage > 1) canonicalParams.set('page', String(currentPage))
    if (searchParams.toString() !== canonicalParams.toString()) {
      setSearchParams(canonicalParams, { replace: true })
    }
  }, [appliedFilterKey, appliedFilters, anomalyViewOnly, currentPage, searchParams, setSearchParams])

  function commitFilters(nextFilters: FilterState, nextAnomalyView = anomalyViewOnly) {
    const normalized = normalizeFilters(nextFilters)
    const nextKey = filterKey(normalized)
    const nextParams = searchParamsFromFilters(normalized)
    if (nextAnomalyView && !normalized.recovery_only && !normalized.maintenance_only) nextParams.set('view', 'anomaly')
    if (nextKey !== appliedFilterKey) {
      fetchModeRef.current = 'initial'
      setState((current) => ({ ...current, loading: true, error: null }))
      setEffectiveLimit(DEFAULT_LIMIT)
      setLoadingMore(false)
    }
    setDraftState({ filterKey: nextKey, filters: normalized })
    setLoadMoreError(null)
    setPage(1)
    if (searchParams.toString() !== nextParams.toString()) {
      setSearchParams(nextParams, { replace: true })
    }
  }

  useEffect(() => {
    let cancelled = false
    listEvents(buildFilterQuery(appliedFilters, effectiveLimit))
      .then((events) => {
        if (cancelled) return
        const wasMore = fetchModeRef.current === 'more'
        fetchModeRef.current = 'initial'
        setState({
          loading: false,
          error: null,
          events,
          exhausted: events.length < effectiveLimit,
        })
        const ntKey = nonTimeFilterKey(appliedFilters)
        const nowMs = Date.now()
        if (appliedFilters.time_range !== 'custom') {
          let startMs: number
          let endMs = nowMs
          if (appliedFilters.time_range !== 'all') {
            startMs = nowMs - TIME_RANGE_DURATIONS_MS[appliedFilters.time_range]
          } else {
            const times = events.map((e) => Date.parse(e.created_at)).filter(Number.isFinite)
            if (times.length >= 2) {
              const min = Math.min(...times)
              endMs = Math.max(nowMs, ...times)
              startMs = endMs - Math.max(3_600_000, endMs - min)
            } else {
              startMs = nowMs - 86_400_000
            }
          }
          setBandContext({ nonTimeKey: ntKey, startMs, endMs, sourceRange: appliedFilters.time_range, events })
        } else {
          const customWin = parseCustomWindowMs(appliedFilters.created_from, appliedFilters.created_to, events, nowMs)
          setBandContext((prev) => {
            if (
              prev
              && prev.nonTimeKey === ntKey
              && customWin
              && customWin.startMs >= prev.startMs - 60_000
              && customWin.endMs <= prev.endMs + 60_000
            ) {
              return prev
            }
            if (!customWin) return null
            return { nonTimeKey: ntKey, startMs: customWin.startMs, endMs: customWin.endMs, sourceRange: 'custom', events }
          })
        }
        setLoadingMore(false)
        setLoadMoreError(null)
        if (wasMore) {
          const { eventId, previousEvents, previousIds } = loadMoreBoundaryRef.current
          const boundary = eventId ? events.findIndex((event) => event.event_id === eventId) : -1
          if (boundary >= 0) {
            const currentAnomalyView = anomalyViewRef.current
            const olderMatches = applyLocalFilters(events.slice(boundary + 1), appliedFilters.incident_class, appliedFilters.keyword, currentAnomalyView)
            const firstNewMatch = olderMatches.find((event) => event.event_id && !previousIds.has(event.event_id))
            if (firstNewMatch) {
              const matchingEvents = applyLocalFilters(events, appliedFilters.incident_class, appliedFilters.keyword, currentAnomalyView)
              const previousMatches = applyLocalFilters(previousEvents, appliedFilters.incident_class, appliedFilters.keyword, currentAnomalyView).length
              const matchIndex = matchingEvents.indexOf(firstNewMatch)
              setPage(previousMatches === 0 ? 1 : Math.floor(matchIndex / PAGE_SIZE) + 1)
            }
          }
        }
      })
      .catch((error: unknown) => {
        if (cancelled) return
        const message = error instanceof ApiError ? error.message : error instanceof Error ? error.message : '加载事件失败'
        if (fetchModeRef.current === 'more') {
          fetchModeRef.current = 'initial'
          setLoadingMore(false)
          setLoadMoreError(message)
          return
        }
        setState((current) => ({ ...current, loading: false, error: message }))
      })
    return () => {
      cancelled = true
    }
  }, [appliedFilterKey, appliedFilters, effectiveLimit, reloadKey])

  function handleLoadMore() {
    if (loadingMore || state.exhausted) return
    fetchModeRef.current = 'more'
    loadMoreBoundaryRef.current = {
      eventId: state.events[state.events.length - 1]?.event_id,
      previousEvents: state.events,
      previousIds: new Set(state.events.map((e) => e.event_id).filter((id): id is string => Boolean(id))),
    }
    setLoadMoreError(null)
    setLoadingMore(true)
    setEffectiveLimit((prev) => prev + DEFAULT_LIMIT)
  }

  const handlePageChange = useCallback((p: number) => {
    setPage(p)
    const params = searchParamsFromFilters(appliedFilters)
    if (anomalyViewOnly) params.set('view', 'anomaly')
    if (p > 1) params.set('page', String(p))
    setSearchParams(params, { replace: true })
  }, [appliedFilters, anomalyViewOnly, setSearchParams])

  // Active Views tab
  const currentView: EventViewKey = appliedFilters.recovery_only
    ? 'recovery'
    : appliedFilters.maintenance_only
      ? 'maintenance'
      : anomalyViewOnly
        ? 'anomaly'
        : 'all'

  function handleViewChange(view: EventViewKey) {
    if (view === 'all') {
      commitFilters({ ...appliedFilters, recovery_only: false, maintenance_only: false }, false)
    } else if (view === 'anomaly') {
      commitFilters({ ...appliedFilters, recovery_only: false, maintenance_only: false }, true)
    } else if (view === 'recovery') {
      commitFilters({ ...appliedFilters, recovery_only: true, maintenance_only: false }, false)
    } else {
      commitFilters({ ...appliedFilters, recovery_only: false, maintenance_only: true }, false)
    }
  }

  const viewCounts = useMemo(() => {
    const src = state.events
    let anomaly = 0
    let recovery = 0
    let maintenance = 0
    for (const e of src) {
      if (e.event_type === 'incident_started' || e.event_type === 'incident_escalated') anomaly++
      else if (e.event_type === 'incident_recovered') recovery++
      else if (e.event_type.includes('maintenance')) maintenance++
    }
    return { all: src.length, anomaly, recovery, maintenance }
  }, [state.events])

  function resetAllFilters() {
    setKeywordInput('')
    commitFilters(DEFAULT_FILTERS, false)
    setFiltersDrawerOpen(false)
  }

  function updateDraftFilter<K extends keyof FilterState>(key: K, value: FilterState[K]) {
    setDraftState((current) => {
      const base = current.filterKey === appliedFilterKey ? current.filters : appliedFilters
      const next = key === 'object_type'
        ? { ...base, object_type: value as FilterState['object_type'], object_id: '' }
        : { ...base, [key]: value }
      return { filterKey: appliedFilterKey, filters: next }
    })
  }

  const eventTypeLabel = EVENT_TYPE_SELECT_OPTIONS.find((opt) => opt.value === appliedFilters.event_type)?.label
  const classLabel = INCIDENT_CLASS_OPTIONS.find((opt) => opt.value === appliedFilters.incident_class)?.label
  const hasSecondaryChips = Boolean(
    appliedFilters.object_id ||
    appliedFilters.severity ||
    appliedFilters.event_type ||
    appliedFilters.incident_class ||
    appliedFilters.label ||
    appliedFilters.notification_only ||
    appliedFilters.include_backfilled ||
    appliedFilters.time_range === 'custom',
  )

  return (
    <div className="hf-page ev-page">
      <PageHead
        title="事件流"
        meta={
          <>
            <span>{TIME_RANGE_LABELS[appliedFilters.time_range]}</span>
            {!state.loading && !state.error ? (
              <span className="hf-dim">{filteredEvents.length} 条{state.exhausted ? '' : '+'}</span>
            ) : null}
          </>
        }
        actions={
          <>
            <Button
              variant="ghost"
              size="md"
              disabled={filteredEvents.length === 0 || state.loading}
              onClick={() => exportCsv(filteredEvents, nameMap)}
            >
              <Icon name="download" size={14} />
              导出 CSV
            </Button>
            <Button
              variant="secondary"
              size="md"
              onClick={() => {
                setDraftState({ filterKey: appliedFilterKey, filters: appliedFilters })
                setFiltersDrawerOpen(true)
              }}
            >
              <Icon name="filter" size={14} />
              筛选
              {drawerCount > 0 ? <span className="hf-count">{drawerCount}</span> : null}
            </Button>
          </>
        }
      />

      {/* 48-bin Stacked Density Band */}
      <EventsDensityBand
        events={bandContextEvents}
        selectedEvents={filteredEvents}
        {...(activeBandContext ? { contextDomain: { start: activeBandContext.startMs, end: activeBandContext.endMs, isCustom: activeBandContext.sourceRange === 'custom' } } : {})}
        timeRange={appliedFilters.time_range}
        baseRange={baseBandRange}
        customFrom={appliedFilters.created_from}
        customTo={appliedFilters.created_to}
        onBaseRangeChange={(range) => {
          setBaseBandRange(range)
          commitFilters(applyTimeRange(appliedFilters, range))
        }}
        onSelectCustomRange={(fromIso, toIso) => {
          commitFilters({
            ...appliedFilters,
            time_range: 'custom',
            created_from: fromIso,
            created_to: toIso,
          })
        }}
        onClearCustomRange={() => {
          commitFilters(applyTimeRange(appliedFilters, baseBandRange))
        }}
      />

      {/* Main flush panel: Toolbar + Active chips + Day-grouped Spine */}
      <Panel flush className="ev-panel" aria-label="事件列表">
        <div className="hf-toolbar">
          <Views<EventViewKey>
            label="事件视图"
            value={currentView}
            onChange={handleViewChange}
            items={[
              { value: 'all', label: '全部', count: viewCounts.all },
              { value: 'anomaly', label: '异常', count: viewCounts.anomaly, tone: 'alert' },
              { value: 'recovery', label: '恢复', count: viewCounts.recovery },
              { value: 'maintenance', label: '维护', count: viewCounts.maintenance },
            ]}
          />
          <div className="hf-spring" />
          <FilterSelect
            label="对象类型"
            value={appliedFilters.object_type || null}
            options={OBJECT_TYPE_OPTIONS}
            onChange={(value) =>
              commitFilters({
                ...appliedFilters,
                object_type: value === 'monitoring_instance' || value === 'target' ? value : '',
                object_id: '',
              })
            }
          />
          <SearchField
            label="搜索事件摘要"
            placeholder="搜索摘要或异常类别…"
            value={keywordInput}
            onChange={(val) => {
              setKeywordInput(val)
              commitFilters({ ...appliedFilters, keyword: val })
            }}
          />
        </div>

        {hasSecondaryChips ? (
          <div className="ev-chips">
            {appliedFilters.time_range === 'custom' ? (
              <FilterChip
                label="自定义时段"
                onRemove={() => commitFilters(applyTimeRange(appliedFilters, baseBandRange))}
              />
            ) : null}
            {appliedFilters.object_id ? (
              <FilterChip
                label={`对象: ${nameMap.get(appliedFilters.object_id) || appliedFilters.object_id}`}
                onRemove={() => commitFilters({ ...appliedFilters, object_id: '' })}
              />
            ) : null}
            {appliedFilters.severity ? (
              <FilterChip
                label={`严重度: ${appliedFilters.severity}`}
                onRemove={() => commitFilters({ ...appliedFilters, severity: '' })}
              />
            ) : null}
            {appliedFilters.event_type && eventTypeLabel ? (
              <FilterChip
                label={`类型: ${eventTypeLabel}`}
                onRemove={() => commitFilters({ ...appliedFilters, event_type: '' })}
              />
            ) : null}
            {appliedFilters.incident_class && classLabel ? (
              <FilterChip
                label={`异常: ${classLabel}`}
                onRemove={() => commitFilters({ ...appliedFilters, incident_class: '' })}
              />
            ) : null}
            {appliedFilters.label ? (
              <FilterChip
                label={`标签: ${appliedFilters.label}`}
                onRemove={() => commitFilters({ ...appliedFilters, label: '' })}
              />
            ) : null}
            {appliedFilters.notification_only ? (
              <FilterChip
                label="仅看通知事件"
                onRemove={() => commitFilters({ ...appliedFilters, notification_only: false })}
              />
            ) : null}
            {appliedFilters.include_backfilled ? (
              <FilterChip
                label="包含补传事件"
                onRemove={() => commitFilters({ ...appliedFilters, include_backfilled: false })}
              />
            ) : null}
            <button type="button" className="filter-bar__clear" onClick={resetAllFilters}>
              清空筛选
            </button>
          </div>
        ) : null}

        {state.loading ? (
          <div className="ev-empty" role="status">
            <span className="hf-dim">正在加载事件…</span>
          </div>
        ) : state.error ? (
          <div className="ev-empty" role="alert">
            <span>事件加载失败：{state.error}</span>
            <Button
              variant="secondary"
              size="sm"
              onClick={() => {
                setState((c) => ({ ...c, loading: true, error: null }))
                setReloadKey((k) => k + 1)
              }}
            >
              重试
            </Button>
          </div>
        ) : (
          <EventsStreamSection
            events={filteredEvents}
            allEvents={state.events}
            exhausted={state.exhausted}
            loadingMore={loadingMore}
            loadMoreError={loadMoreError}
            hasActiveFilters={activeFilters}
            page={currentPage}
            nameMap={nameMap}
            onPageChange={handlePageChange}
            onLoadMore={handleLoadMore}
            onClearFilters={resetAllFilters}
            onSelectEvent={(event, durationText) => setSelectedEvent({ event, durationText })}
          />
        )}
      </Panel>

      <EventsFilterDrawer
        open={filtersDrawerOpen}
        filters={draftFilters}
        onClose={() => {
          setDraftState({ filterKey: appliedFilterKey, filters: appliedFilters })
          setFiltersDrawerOpen(false)
        }}
        onApply={() => {
          commitFilters(draftFilters)
          setFiltersDrawerOpen(false)
        }}
        onReset={resetAllFilters}
        onTimeRangeChange={(next) =>
          setDraftState((current) => {
            const base = current.filterKey === appliedFilterKey ? current.filters : appliedFilters
            return { filterKey: appliedFilterKey, filters: applyTimeRange(base, next) }
          })
        }
        onFilterChange={updateDraftFilter}
      />

      <EventsDetailDrawer
        event={selectedEvent?.event ?? null}
        durationText={selectedEvent?.durationText ?? null}
        nameMap={nameMap}
        onClose={() => setSelectedEvent(null)}
        onFilterByObject={(objectType, objectId) => {
          commitFilters({ ...appliedFilters, object_type: objectType, object_id: objectId })
        }}
      />
    </div>
  )
}
