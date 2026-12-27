import { useEffect, useLayoutEffect, useMemo, useRef, useState, type KeyboardEvent } from 'react'
import { useLocation, useSearchParams } from 'react-router-dom'

import { Button } from '../components/atoms'
import { FilterChip, FilterSelect } from '../components/filters'
import { COMMAND_LABELS } from '../config/commands'
import { ApiError } from '../lib/api'
import { listCommandAudits } from '../lib/observabilityApi'
import type { CommandAuditAction } from '../lib/types'
import { cx, Icon, PageHead, Panel, SearchField, Views } from '../ui'
import { CommandAuditDetail } from './command-audit/CommandAuditDetail'
import {
  actorDisplayName,
  formatElapsed,
  formatFullDateTime,
  rowDurationMs,
  rowExitCode,
} from './command-audit/commandAuditPresentation'
import { CommandAuditFilterDrawer } from './command-audit/CommandAuditFilterDrawer'
import {
  DEFAULT_COMMAND_AUDIT_FILTERS,
  commandAuditFilterKey,
  commandAuditFiltersFromSearchParams,
  commandAuditSearchParamsFromFilters,
  commandAuditToAPIQuery,
  normalizeCommandAuditFilters,
} from './command-audit/filterModel'
import type { CommandAuditFilters, CommandAuditPageState } from './command-audit/types'
import './command-audit/command-audit.css'

type AuditViewKey = 'all' | 'failed' | 'rejected' | 'sensitive' | 'dispatched'

const WINDOW_SELECT_OPTIONS = [
  { value: '24h', label: '最近 24 小时' },
  { value: '7d', label: '最近 7 天' },
  { value: 'all', label: '全部时间' },
  { value: 'custom', label: '自定义时间' },
]

const WINDOW_LABELS: Record<CommandAuditFilters['window'], string> = {
  '24h': '近 24 小时',
  '7d': '近 7 天',
  '30d': '近 30 天',
  all: '全部时间',
  custom: '自定义时段',
}

const OUTCOME_LABELS: Record<Exclude<CommandAuditFilters['outcome'], ''>, string> = {
  rejected: '已拒绝',
  queued: '已排队',
  dispatched: '已派发',
  succeeded: '成功',
  failed: '失败',
  cancelled: '已取消',
}

const WEEKDAYS = ['周日', '周一', '周二', '周三', '周四', '周五', '周六']
const pad2 = (n: number) => String(n).padStart(2, '0')

function dayKey(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return 'unknown'
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}`
}

function dayHeading(key: string, nowMs: number): string {
  if (key === 'unknown') return '未知日期'
  const [y, m, d] = key.split('-').map(Number)
  const date = new Date(y!, m! - 1, d!)
  const now = new Date(nowMs)
  const todayStart = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime()
  const targetStart = new Date(y!, m! - 1, d!).getTime()
  const diffDays = Math.round((todayStart - targetStart) / 86_400_000)
  const prefix = diffDays === 0 ? '今天 ' : diffDays === 1 ? '昨天 ' : ''
  const yearPrefix = y !== now.getFullYear() ? `${y} 年 ` : ''
  return `${prefix}${yearPrefix}${m} 月 ${d} 日 ${WEEKDAYS[date.getDay()]}`
}

function formatClockHM(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return '—'
  return `${pad2(d.getHours())}:${pad2(d.getMinutes())}`
}

function describeCommandAuditError(error: unknown): string {
  if (error instanceof ApiError) return error.message
  if (error instanceof Error) return error.message
  return '加载命令审计失败'
}

function dedupeActions(current: CommandAuditAction[], incoming: CommandAuditAction[]): CommandAuditAction[] {
  const seen = new Set(current.map((item) => item.id))
  const result = [...current]
  for (const item of incoming) {
    if (seen.has(item.id)) continue
    seen.add(item.id)
    result.push(item)
  }
  return result
}

function countDrawerFilters(filters: CommandAuditFilters): number {
  let c = 0
  if (filters.command_id) c++
  if (filters.actor) c++
  if (filters.action_id) c++
  if (filters.window === 'custom') c++
  if (filters.outcome && filters.outcome !== 'failed' && filters.outcome !== 'rejected' && filters.outcome !== 'dispatched') c++
  if (filters.sensitivity === 'standard') c++
  return c
}

export function CommandAuditPage() {
  const [searchParams, setSearchParams] = useSearchParams()
  const rawSearchKey = searchParams.toString()
  const parsedFilters = useMemo(
    () => commandAuditFiltersFromSearchParams(new URLSearchParams(rawSearchKey)),
    [rawSearchKey],
  )
  const appliedFilterKey = useMemo(() => commandAuditFilterKey(parsedFilters), [parsedFilters])
  const appliedFilters = useMemo(
    () => commandAuditFiltersFromSearchParams(new URLSearchParams(appliedFilterKey)),
    [appliedFilterKey],
  )

  const [instanceQuery, setInstanceQuery] = useState(appliedFilters.monitoring_instance)
  const { key: navigationKey } = useLocation()
  const [previousNavigation, setPreviousNavigation] = useState(navigationKey)
  if (previousNavigation !== navigationKey) {
    setPreviousNavigation(navigationKey)
    setInstanceQuery(appliedFilters.monitoring_instance)
  }
  const [drawerDraft, setDrawerDraft] = useState<CommandAuditFilters>(appliedFilters)
  const [drawerOpen, setDrawerOpen] = useState(false)
  const [items, setItems] = useState<CommandAuditAction[]>([])
  const [nextCursor, setNextCursor] = useState<string | undefined>()
  const [selectedId, setSelectedId] = useState<string | null>(null)
  const [state, setState] = useState<CommandAuditPageState>({
    loading: true,
    loadingMore: false,
    error: null,
  })
  const [reloadVersion, setReloadVersion] = useState(0)
  const [resultFilterKey, setResultFilterKey] = useState<string | null>(null)

  const requestGeneration = useRef(0)
  const debounceRef = useRef<number | null>(null)
  const listRef = useRef<HTMLDivElement>(null)

  useEffect(() => {
    if (rawSearchKey !== appliedFilterKey) {
      setSearchParams(commandAuditSearchParamsFromFilters(appliedFilters), { replace: true })
    }
  }, [appliedFilterKey, appliedFilters, rawSearchKey, setSearchParams])

  useEffect(() => {
    let active = true
    const generation = ++requestGeneration.current

    listCommandAudits(commandAuditToAPIQuery(appliedFilters))
      .then((response) => {
        if (!active || generation !== requestGeneration.current) return
        const nextItems = Array.isArray(response.items) ? response.items : []
        setItems(nextItems)
        setNextCursor(response.next_cursor || undefined)
        setSelectedId((prev) => (prev && nextItems.some((item) => item.id === prev) ? prev : nextItems[0]?.id ?? null))
        setResultFilterKey(appliedFilterKey)
        setState({ loading: false, loadingMore: false, error: null })
      })
      .catch((error: unknown) => {
        if (!active || generation !== requestGeneration.current) return
        setItems([])
        setNextCursor(undefined)
        setSelectedId(null)
        setResultFilterKey(appliedFilterKey)
        setState({ loading: false, loadingMore: false, error: describeCommandAuditError(error) })
      })

    return () => {
      active = false
    }
  }, [appliedFilterKey, appliedFilters, reloadVersion])

  function cancelPendingSearch() {
    if (debounceRef.current !== null) window.clearTimeout(debounceRef.current)
    debounceRef.current = null
  }

  useLayoutEffect(() => cancelPendingSearch, [navigationKey])

  function commitFilters(nextFilters: CommandAuditFilters) {
    cancelPendingSearch()
    const normalized = normalizeCommandAuditFilters(nextFilters)
    setInstanceQuery(normalized.monitoring_instance)
    const nextKey = commandAuditFilterKey(normalized)
    if (nextKey !== appliedFilterKey) {
      requestGeneration.current++
      setResultFilterKey(null)
      setState({ loading: true, loadingMore: false, error: null })
    }
    setSearchParams(commandAuditSearchParamsFromFilters(normalized), { replace: true })
  }

  function handleInstanceSearchChange(value: string) {
    setInstanceQuery(value)
    if (debounceRef.current != null) window.clearTimeout(debounceRef.current)
    debounceRef.current = window.setTimeout(() => {
      commitFilters({ ...appliedFilters, monitoring_instance: value })
    }, 220)
  }

  function handleInstanceSearchSubmit() {
    commitFilters({ ...appliedFilters, monitoring_instance: instanceQuery })
  }

  // A quick filter change commits the visible search term in the same navigation.
  const currentFilters = { ...appliedFilters, monitoring_instance: instanceQuery }

  function retryInitialLoad() {
    requestGeneration.current++
    setItems([])
    setNextCursor(undefined)
    setResultFilterKey(null)
    setState({ loading: true, loadingMore: false, error: null })
    setReloadVersion((v) => v + 1)
  }

  function loadMore() {
    if (!nextCursor || state.loadingMore) return
    const cursor = nextCursor
    const generation = requestGeneration.current
    setState((current) => ({ ...current, loadingMore: true, error: null }))
    listCommandAudits({ cursor })
      .then((response) => {
        if (generation !== requestGeneration.current) return
        setItems((current) => dedupeActions(current, Array.isArray(response.items) ? response.items : []))
        setNextCursor(response.next_cursor || undefined)
        setState((current) => ({ ...current, loadingMore: false }))
      })
      .catch((error: unknown) => {
        if (generation !== requestGeneration.current) return
        setState((current) => ({ ...current, loadingMore: false, error: describeCommandAuditError(error) }))
      })
  }

  function removeAppliedFilter(key: keyof CommandAuditFilters) {
    if (key === 'window' || key === 'started_from' || key === 'started_to') {
      commitFilters({ ...currentFilters, window: '30d', started_from: '', started_to: '' })
      return
    }
    commitFilters({ ...currentFilters, [key]: '' })
  }

  function clearAllFilters() {
    setInstanceQuery('')
    commitFilters(DEFAULT_COMMAND_AUDIT_FILTERS)
    setDrawerOpen(false)
  }

  // Honest 1-to-1 view mapping to real API outcome / sensitivity filters (never fabricating unsupported combos)
  const activeView: AuditViewKey = appliedFilters.outcome === 'failed'
    ? 'failed'
    : appliedFilters.outcome === 'rejected'
      ? 'rejected'
      : appliedFilters.outcome === 'dispatched'
        ? 'dispatched'
        : appliedFilters.sensitivity === 'sensitive' && !appliedFilters.outcome
          ? 'sensitive'
          : 'all'

  function handleViewChange(view: AuditViewKey) {
    if (view === 'all') {
      commitFilters({ ...currentFilters, outcome: '', sensitivity: '' })
    } else if (view === 'failed') {
      commitFilters({ ...currentFilters, outcome: 'failed', sensitivity: '' })
    } else if (view === 'rejected') {
      commitFilters({ ...currentFilters, outcome: 'rejected', sensitivity: '' })
    } else if (view === 'dispatched') {
      commitFilters({ ...currentFilters, outcome: 'dispatched', sensitivity: '' })
    } else {
      commitFilters({ ...currentFilters, outcome: '', sensitivity: 'sensitive' })
    }
  }

  const resultMatchesFilters = resultFilterKey === appliedFilterKey
  const visibleItems = useMemo(() => (resultMatchesFilters ? items : []), [resultMatchesFilters, items])
  const visibleError = resultMatchesFilters ? state.error : null
  const visibleNextCursor = resultMatchesFilters ? nextCursor : undefined
  const initialLoading = state.loading || !resultMatchesFilters

  const selectedRow = useMemo(
    () => visibleItems.find((row) => row.id === selectedId) ?? visibleItems[0] ?? null,
    [visibleItems, selectedId],
  )

  const dayGroups = useMemo(() => {
    const groups: Array<{ key: string; rows: CommandAuditAction[] }> = []
    for (const row of visibleItems) {
      const k = dayKey(row.started_at)
      const last = groups.at(-1)
      if (last && last.key === k) last.rows.push(row)
      else groups.push({ key: k, rows: [row] })
    }
    return groups
  }, [visibleItems])

  function handleListKeyDown(event: KeyboardEvent) {
    if (!visibleItems.length) return
    const currentIdx = visibleItems.findIndex((item) => item.id === selectedRow?.id)
    const nextIdx = ({
      ArrowDown: Math.min(visibleItems.length - 1, currentIdx + 1),
      ArrowUp: Math.max(0, currentIdx - 1),
      Home: 0,
      End: visibleItems.length - 1,
    } as Record<string, number | undefined>)[event.key]
    if (nextIdx === undefined || nextIdx === currentIdx) return
    event.preventDefault()
    const target = visibleItems[nextIdx]
    if (!target) return
    setSelectedId(target.id)
    const el = listRef.current?.querySelector<HTMLElement>(`[data-audit-id="${CSS.escape(target.id)}"]`)
    el?.focus()
    el?.scrollIntoView({ block: 'nearest' })
  }

  const drawerCount = countDrawerFilters(appliedFilters)
  const showSensitivityChip = Boolean(appliedFilters.sensitivity && activeView !== 'sensitive')
  const hasChips = Boolean(
    appliedFilters.command_id ||
    appliedFilters.actor ||
    appliedFilters.action_id ||
    appliedFilters.window === 'custom' ||
    showSensitivityChip ||
    (appliedFilters.outcome && !['failed', 'rejected', 'dispatched'].includes(appliedFilters.outcome)),
  )

  const [nowMs] = useState(() => Date.now())

  return (
    <div className="hf-page ca-page">
      <PageHead
        title="命令审计"
        meta={
          <>
            <span>{WINDOW_LABELS[appliedFilters.window]}</span>
            {!initialLoading && !visibleError ? (
              <span className="hf-dim">{visibleItems.length} 条{visibleNextCursor ? '+' : ''}</span>
            ) : null}
          </>
        }
        actions={
          <>
            <Button
              variant="secondary"
              size="md"
              onClick={() => {
                setDrawerDraft(currentFilters)
                setDrawerOpen(true)
              }}
            >
              <Icon name="filter" size={14} />
              筛选
              {drawerCount > 0 ? <span className="hf-count">{drawerCount}</span> : null}
            </Button>
            <Button
              variant="ghost"
              size="md"
              className="is-icon"
              aria-label="刷新"
              title="刷新命令审计"
              disabled={initialLoading || state.loadingMore}
              onClick={retryInitialLoad}
            >
              <Icon name="refresh" size={15} />
            </Button>
          </>
        }
      />

      <Panel flush className="ca-panel" aria-label="命令审计终端记录">
        {/* Toolbar: Views + Instance search + Time window (immediate apply) */}
        <div className="hf-toolbar">
          <Views<AuditViewKey>
            label="命令审计视图"
            value={activeView}
            onChange={handleViewChange}
            items={[
              { value: 'all', label: '全部' },
              { value: 'failed', label: '失败', tone: 'critical' },
              { value: 'rejected', label: '已拒绝', tone: 'alert' },
              { value: 'sensitive', label: '敏感', tone: 'notice' },
              { value: 'dispatched', label: '已派发', tone: 'notice' },
            ]}
          />
          <div className="hf-spring" />
          <SearchField
            label="按监控实例筛选"
            placeholder="实例名称或稳定 ID…"
            value={instanceQuery}
            onChange={handleInstanceSearchChange}
            onSubmit={handleInstanceSearchSubmit}
          />
          <FilterSelect
            label="时间范围"
            value={appliedFilters.window === '30d' ? null : appliedFilters.window}
            options={WINDOW_SELECT_OPTIONS}
            placeholder="最近 30 天"
            onChange={(value) => {
              if (value === 'custom') {
                setDrawerDraft({ ...currentFilters, window: 'custom' })
                setDrawerOpen(true)
                return
              }
              commitFilters({
                ...currentFilters,
                window: (value ?? '30d') as CommandAuditFilters['window'],
                started_from: '',
                started_to: '',
              })
            }}
          />
        </div>

        {/* Active advanced filter chips */}
        {hasChips ? (
          <div className="ca-chips">
            {appliedFilters.window === 'custom' ? (
              <FilterChip
                label={`自定义: ${appliedFilters.started_from} ~ ${appliedFilters.started_to}`}
                onRemove={() => removeAppliedFilter('window')}
              />
            ) : null}
            {appliedFilters.command_id ? (
              <FilterChip
                label={`命令: ${COMMAND_LABELS[appliedFilters.command_id] ?? appliedFilters.command_id}`}
                onRemove={() => removeAppliedFilter('command_id')}
              />
            ) : null}
            {appliedFilters.outcome && !['failed', 'rejected', 'dispatched'].includes(appliedFilters.outcome) ? (
              <FilterChip
                label={`结果: ${OUTCOME_LABELS[appliedFilters.outcome]}`}
                onRemove={() => removeAppliedFilter('outcome')}
              />
            ) : null}
            {showSensitivityChip ? (
              <FilterChip
                label={`敏感级别: ${appliedFilters.sensitivity === 'sensitive' ? '敏感' : '标准'}`}
                onRemove={() => removeAppliedFilter('sensitivity')}
              />
            ) : null}
            {appliedFilters.actor ? (
              <FilterChip
                label={`操作者: ${appliedFilters.actor}`}
                onRemove={() => removeAppliedFilter('actor')}
              />
            ) : null}
            {appliedFilters.action_id ? (
              <FilterChip
                label={`动作 ID: ${appliedFilters.action_id}`}
                onRemove={() => removeAppliedFilter('action_id')}
              />
            ) : null}
            <button type="button" className="filter-bar__clear" onClick={clearAllFilters}>
              清空筛选
            </button>
          </div>
        ) : null}

        {/* Content: loading / error / empty / 2-column terminal log + sticky inspector */}
        {initialLoading ? (
          <div className="ca-state" role="status">
            <span className="hf-dim">正在加载命令审计…</span>
          </div>
        ) : visibleError && visibleItems.length === 0 ? (
          <div className="ca-state" role="alert">
            <span>命令审计不可用：{visibleError}</span>
            <Button variant="secondary" size="sm" onClick={retryInitialLoad}>重试</Button>
          </div>
        ) : visibleItems.length === 0 ? (
          <div className="ca-state" role="status">
            <span>当前时间范围和筛选条件下没有匹配的命令记录。</span>
            <Button variant="secondary" size="sm" onClick={clearAllFilters}>重置筛选</Button>
          </div>
        ) : (
          <div className="ca-split">
            <div
              ref={listRef}
              className="ca-list-col"
              role="listbox"
              aria-label="命令审计记录列表，上下方向键切换"
              onKeyDown={handleListKeyDown}
            >
              {dayGroups.map((group) => (
                <section key={group.key} role="group" className="ca-day" aria-label={dayHeading(group.key, nowMs)}>
                  <header className="ca-day__head" aria-hidden="true">
                    <span>{dayHeading(group.key, nowMs)}</span>
                    <span className="ca-day__count mono">{group.rows.length}</span>
                  </header>
                  <div className="ca-rows" role="presentation">
                    {group.rows.map((row) => {
                      const active = selectedRow?.id === row.id
                      const cmd = COMMAND_LABELS[row.command_id] ?? row.command_id
                      const host = row.monitoring_instance.name || row.monitoring_instance.id
                      const actor = actorDisplayName(row)
                      const initial = actor.slice(0, 1)
                      const exitCode = rowExitCode(row)
                      const duration = rowDurationMs(row)
                      return (
                        <button
                          key={row.id}
                          type="button"
                          role="option"
                          aria-selected={active}
                          data-audit-id={row.id}
                          className={cx('ca-row', active && 'is-active')}
                          onClick={() => setSelectedId(row.id)}
                        >
                          <time className="ca-row__time mono" title={formatFullDateTime(row.started_at)}>
                            {formatClockHM(row.started_at)}
                          </time>

                          <span className="ca-row__cmd mono hf-clip" title={cmd}>
                            <span className="ca-dollar">$</span> {cmd}
                            {row.sensitivity === 'sensitive' ? (
                              <span className="ca-shield" title="敏感命令">
                                <Icon name="shield" size={13} />
                              </span>
                            ) : null}
                          </span>

                          <span
                            className={cx('ca-row__host hf-clip', row.monitoring_instance.deleted && 'is-deleted')}
                            title={`${host} (${row.monitoring_instance.id})${row.monitoring_instance.deleted ? ' · 已删除' : ''}`}
                          >
                            {host}
                          </span>

                          <span className="ca-row__actor" title={row.actor ? `${actor} (${row.actor.user_id})` : actor}>
                            <span className="ca-avatar" aria-hidden="true">{initial}</span>
                            <span className="hf-clip">{actor}</span>
                          </span>

                          <span className={cx('ca-row__res', `is-${row.outcome}`)}>
                            {row.outcome === 'succeeded' ? (
                              <span className="mono">{duration != null ? formatElapsed(duration) : '成功'}</span>
                            ) : row.outcome === 'failed' ? (
                              <span className="mono">{exitCode != null ? `退出码 ${exitCode}` : '失败'}</span>
                            ) : row.outcome === 'rejected' ? (
                              '已拒绝'
                            ) : row.outcome === 'dispatched' ? (
                              '已派发'
                            ) : row.outcome === 'queued' ? (
                              '已排队'
                            ) : (
                              '已取消'
                            )}
                          </span>
                        </button>
                      )
                    })}
                  </div>
                </section>
              ))}

              <div className="ca-list-foot">
                {visibleError ? <p className="ca-err-text" role="alert">加载更多失败：{visibleError}</p> : null}
                {visibleNextCursor ? (
                  <Button variant="secondary" size="sm" disabled={state.loadingMore} onClick={loadMore}>
                    {state.loadingMore ? '正在加载…' : '加载更多'}
                  </Button>
                ) : (
                  <span className="hf-dim">已加载全部 {visibleItems.length} 条记录</span>
                )}
              </div>
            </div>

            <CommandAuditDetail row={selectedRow} />
          </div>
        )}
      </Panel>
      <p className="hf-note">只展示命令、身份、时间和结果元数据，不保存或展示命令输出。</p>

      <CommandAuditFilterDrawer
        open={drawerOpen}
        filters={drawerDraft}
        onChange={(key, value) =>
          setDrawerDraft((prev) => ({
            ...prev,
            [key]: value,
            ...(key === 'window' && value !== 'custom' ? { started_from: '', started_to: '' } : {}),
          }))
        }
        onApply={() => {
          commitFilters(drawerDraft)
          setDrawerOpen(false)
        }}
        onReset={() => {
          setDrawerDraft(DEFAULT_COMMAND_AUDIT_FILTERS)
          clearAllFilters()
        }}
        onClose={() => setDrawerOpen(false)}
      />
    </div>
  )
}
