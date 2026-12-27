import { visualAttrs } from '../../../ui/visualAttrs'
import { Fragment, useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Link, useBlocker, useLocation, useSearchParams, type BlockerFunction } from 'react-router-dom'
import { Icon, Notice, PageHead, Panel, State, toneOf, Views } from '../../../ui'

import { Button } from '../../../components/atoms'
import { isInteractiveRowTarget } from '../../../components/atoms/rowInteraction'
import { PageState } from '../../../components/PageState'
import { managementAccessForSession, permanentDeleteSupportedForSession } from '../../../lib/auth-client'
import { useAuth } from '../../../lib/auth-context'
import { ApiError } from '../../../lib/apiRequest'
import { listRecordTrashItems, recordTrashPolicyErrorMessage } from '../../../lib/recordTrashPolicyApi'
import type { RecordTrashItem, RecordTrashPolicyStatus } from '../../../lib/types'
import { RecordTrashDeleteReviewDialog, RecordTrashLeaveDialog, RecordTrashRestoreDialog } from './RecordTrashBatchDialogs'
import {
  formatDecimalBytes,
  formatExactBytes,
  RECORD_TRASH_FILTER_LABELS,
  RECORD_TRASH_SORT_LABELS,
  RECORD_TRASH_STATE_COPY,
  recordTrashCapacityPressure,
  recordTrashCleanupActive,
  recordTrashCleanupEstimate,
  recordTrashCleanupUrgency,
  recordTrashEstimateUrgency,
  recordTrashFilterCounts,
  recordTrashItemMatches,
  sortRecordTrashItems,
} from './recordTrashPresentation'
import {
  parseRecordTrashPageQuery,
  recordTrashInspectState,
  recordTrashPageSearch,
  recordTrashResumeFromState,
  type RecordTrashFilter,
  type RecordTrashPageQuery,
  type RecordTrashSort,
} from './recordTrashRoutes'
import {
  recordTrashBatchRowBlocksNewBatch,
  recordTrashBatchRowRetryable,
  type RecordTrashBatchRow,
  useRecordTrashBatch,
} from './useRecordTrashBatch'
import { useRecordTrashPolicy } from './useRecordTrashPolicy'
import { Ago, RecordSectionNav, RowSkeleton, SectionTitle } from '../RecordSearchParts'
import { fullTime, shortDay } from '../recordSearchPresentation'
import { CleanupCountdown } from './RecordTrashCountdown'
import { RecordTrashPolicyFacts } from './RecordTrashPolicyFacts'
import './RecordTrash.css'

const PAGE_SIZE = 50
const NOW_TICK_MS = 60_000
const FILTERS: readonly RecordTrashFilter[] = ['all', 'overdue', 'grace', 'protected']
const SORTS: readonly RecordTrashSort[] = ['trashed_asc', 'trashed_desc', 'size_desc', 'size_asc']
// 记录列表下的其他页面不是“查看记录”，离开到这些页面仍算离开审阅。
const RECORD_NON_INSPECTION_SEGMENTS: Record<string, true> = { trash: true, drafts: true, new: true, compare: true }

type ItemsLoad =
  | { phase: 'loading'; items: RecordTrashItem[] | null }
  | { phase: 'ready'; items: RecordTrashItem[] }
  | { phase: 'forbidden' }
  | { phase: 'error'; message: string; items: RecordTrashItem[] | null }

/**
 * 选择保存选中时读取到的整行，绑定当时的版本与回收周期。刷新后版本、授权代次或移入时间任一变化的记录
 * 不再算作已选（批量删除也只会带着选中时的依据预览），必须重新勾选；离开回收站的记录直接移出选择。
 */
type RecordTrashSelection = ReadonlyMap<string, RecordTrashItem>

/**
 * 查看记录时停放的审阅：选择、离开提醒是否已给出、当前页。只在内存中、只保留最近一次；
 * 返回同一历史条目或经记录页的返回入口回来时恢复一次。不含任何删除令牌。
 */
let parkedReview: { key: string; review: { selected: RecordTrashSelection; reminded: boolean; page: number } } | null = null

function recordInspectionPath(pathname: string): boolean {
  const segment = /^\/records\/([^/]+)(?:\/|$)/.exec(pathname)?.[1]
  return segment !== undefined && !Object.hasOwn(RECORD_NON_INSPECTION_SEGMENTS, decodeURIComponent(segment))
}

/** 最新读取的状态仍显示到期或超容量时，审阅尚未结束。 */
function boundaryRemains(status: RecordTrashPolicyStatus | null): boolean {
  if (!status) return false
  return Boolean(status.overdue_count || status.over_capacity_bytes || status.attention_count)
}

const PROGRESS_STATUS_TEXT: Record<RecordTrashBatchRow['status'], string> = {
  queued: '等待提交',
  previewing: '正在获取预览',
  previewed: '预览就绪',
  preview_failed: '无法删除',
  submitting: '正在提交',
  purging: '正在在线删除',
  purged: '已从在线系统删除',
  restored: '已恢复',
  failed: '未完成',
}

function progressText(row: RecordTrashBatchRow): string {
  if (row.status === 'submitting' && row.action === 'restore') return '正在恢复'
  if (row.status === 'failed' && row.failure) return row.failure.message
  return PROGRESS_STATUS_TEXT[row.status]
}

function progressTone(row: RecordTrashBatchRow): 'done' | 'pending' | 'failed' {
  if (row.status === 'purged' || row.status === 'restored') return 'done'
  return row.status === 'failed' ? 'failed' : 'pending'
}

/** 回收站管理：查看全部有权查看的回收站记录，按时间 / 占用排序、筛选，批量恢复或经确认后永久删除。 */
export function RecordTrashPage() {
  const auth = useAuth()
  if (!managementAccessForSession(auth)) {
    return (
      <PageState
        kind="empty"
        title="无权管理回收站"
        description="只有当前有效的主管理员可以查看回收站管理页。可在记录列表「生命周期 → 回收站」查看自己有权访问的记录。"
        action={<Link className="btn md secondary" to="/records">返回记录列表</Link>}
      />
    )
  }
  return <RecordTrashManager />
}

function RecordTrashManager() {
  const auth = useAuth()
  const deleteSupported = permanentDeleteSupportedForSession(auth)
  const location = useLocation()
  const [searchParams, setSearchParams] = useSearchParams()
  const query = useMemo(() => parseRecordTrashPageQuery(searchParams), [searchParams])
  const [restored] = useState(() => {
    const key = recordTrashResumeFromState(location.state) ?? location.key
    return parkedReview?.key === key ? parkedReview.review : null
  })
  const [refreshSeq, setRefreshSeq] = useState(0)
  const { load: policyLoad, reload: reloadPolicy } = useRecordTrashPolicy({ refreshKey: String(refreshSeq) })
  // 读取结果绑定 refreshSeq；序号变化后在新结果到达前显示为读取中并保留上次列表。
  const [itemsSlot, setItemsSlot] = useState<{ seq: number; load: ItemsLoad }>({ seq: 0, load: { phase: 'loading', items: null } })
  const [selected, setSelected] = useState<RecordTrashSelection>(() => restored?.selected ?? new Map())
  const [page, setPage] = useState(restored?.page ?? 0)
  const [nowMs, setNowMs] = useState(() => Date.now())
  const [reminded, setReminded] = useState(restored?.reminded ?? false)
  // 恢复停放的审阅时预选已经用过，不再覆盖用户修改过的选择。
  const preselectRef = useRef(restored === null && query.select === 'suggested')
  const selectAllRef = useRef<HTMLInputElement>(null)

  const refresh = useCallback(() => setRefreshSeq((value) => value + 1), [])
  const batch = useRecordTrashBatch({ onSettled: refresh })

  useEffect(() => {
    if (restored) parkedReview = null
  }, [restored])

  useEffect(() => {
    const timer = setInterval(() => setNowMs(Date.now()), NOW_TICK_MS)
    return () => clearInterval(timer)
  }, [])

  useEffect(() => {
    const controller = new AbortController()
    const seq = refreshSeq
    listRecordTrashItems(controller.signal)
      .then((items) => {
        setNowMs(Date.now())
        setItemsSlot({ seq, load: { phase: 'ready', items } })
        const present = new Set(items.map((item) => item.record_id))
        if (preselectRef.current) {
          // 预选只发生一次；之后由用户自行增减。受保护记录不会被建议。
          preselectRef.current = false
          setSelected(new Map(items.filter((item) => item.suggested && !item.protected).map((item) => [item.record_id, item])))
        } else {
          setSelected((current) => new Map([...current].filter(([id]) => present.has(id))))
        }
      })
      .catch((error: unknown) => {
        if (controller.signal.aborted) return
        if (error instanceof ApiError && error.status === 403) {
          setItemsSlot({ seq, load: { phase: 'forbidden' } })
          return
        }
        setItemsSlot((current) => ({
          seq,
          load: {
            phase: 'error',
            message: recordTrashPolicyErrorMessage(error, 'items'),
            items: current.load.phase === 'forbidden' ? null : current.load.items,
          },
        }))
      })
    return () => controller.abort()
  }, [refreshSeq])

  const itemsLoad: ItemsLoad = itemsSlot.seq === refreshSeq
    ? itemsSlot.load
    : { phase: 'loading', items: itemsSlot.load.phase === 'forbidden' ? null : itemsSlot.load.items }

  const status = policyLoad.phase === 'forbidden' ? null : policyLoad.status
  const items = itemsLoad.phase === 'forbidden' ? null : itemsLoad.items
  const counts = useMemo(() => recordTrashFilterCounts(items ?? [], nowMs), [items, nowMs])
  const visible = useMemo(
    () => sortRecordTrashItems((items ?? []).filter((item) => recordTrashItemMatches(item, query.filter, nowMs)), query.sort),
    [items, nowMs, query.filter, query.sort],
  )
  const pageCount = Math.max(1, Math.ceil(visible.length / PAGE_SIZE))
  const currentPage = Math.min(page, pageCount - 1)
  const pageRows = visible.slice(currentPage * PAGE_SIZE, (currentPage + 1) * PAGE_SIZE)
  const itemById = useMemo(() => new Map((items ?? []).map((item) => [item.record_id, item])), [items])
  const { selectedItems, selectionChanged } = useMemo(() => {
    const kept: RecordTrashItem[] = []
    let changed = 0
    for (const [id, chosen] of selected) {
      const item = itemById.get(id)
      if (!item) continue
      if (
        item.current_revision_id === chosen.current_revision_id
        && item.lock_version === chosen.lock_version
        && item.authorization_epoch === chosen.authorization_epoch
        && item.trashed_at === chosen.trashed_at
      ) kept.push(item)
      else changed += 1
    }
    return { selectedItems: kept, selectionChanged: changed }
  }, [itemById, selected])
  const selectedIds = useMemo(() => new Set(selectedItems.map((item) => item.record_id)), [selectedItems])
  // 已在处理、结果未确认或已处理完的记录不加入新的批量操作；列表刷新失败时它们可能仍显示为可选。
  const heldIds = useMemo(
    () => new Set(batch.progress.filter(recordTrashBatchRowBlocksNewBatch).map((row) => row.record_id)),
    [batch.progress],
  )
  const selectedActionable = selectedItems.filter((item) => !heldIds.has(item.record_id))
  const selectedHeld = selectedItems.length - selectedActionable.length
  const selectedDeletable = selectedActionable.filter((item) => !item.protected)
  const selectedProtected = selectedActionable.length - selectedDeletable.length
  const visibleSelected = visible.filter((item) => selectedIds.has(item.record_id)).length
  const allVisibleSelected = visible.length > 0 && visibleSelected === visible.length
  const progressById = useMemo(() => new Map(batch.progress.map((row) => [row.record_id, row])), [batch.progress])
  const busy = batch.running || batch.review !== null || batch.restoreCandidates !== null

  useEffect(() => {
    if (selectAllRef.current) selectAllRef.current.indeterminate = visibleSelected > 0 && !allVisibleSelected
  }, [allVisibleSelected, visibleSelected])

  const shouldBlock = useCallback<BlockerFunction>(({ currentLocation, nextLocation }) => (
    query.review === 'activation'
    && !reminded
    && boundaryRemains(status)
    && nextLocation.pathname !== currentLocation.pathname
    && !recordInspectionPath(nextLocation.pathname)
  ), [query.review, reminded, status])
  const blocker = useBlocker(shouldBlock)

  function updateQuery(next: Partial<RecordTrashPageQuery>) {
    setPage(0)
    setSearchParams(new URLSearchParams(recordTrashPageSearch({ ...query, ...next })), { replace: true })
  }

  function toggle(item: RecordTrashItem, checked: boolean) {
    setSelected((current) => {
      const next = new Map(current)
      if (checked) next.set(item.record_id, item)
      else next.delete(item.record_id)
      return next
    })
  }

  function toggleAllVisible(checked: boolean) {
    setSelected((current) => {
      const next = new Map(current)
      for (const item of visible) {
        if (checked) next.set(item.record_id, item)
        else next.delete(item.record_id)
      }
      return next
    })
  }

  function selectAllOverdue() {
    setSelected(new Map((items ?? []).filter((item) => item.overdue && !item.protected).map((item) => [item.record_id, item])))
  }

  if (itemsLoad.phase === 'forbidden' || policyLoad.phase === 'forbidden') {
    return (
      <PageState
        kind="empty"
        title="无权管理回收站"
        description="当前账号无权查看回收站管理页。"
        action={<Link className="btn md secondary" to="/records">返回记录列表</Link>}
      />
    )
  }

  const stateCopy = status ? RECORD_TRASH_STATE_COPY[status.status] : null
  const retryable = batch.progress.filter(recordTrashBatchRowRetryable)
  const done = batch.progress.filter((row) => progressTone(row) === 'done').length
  const failed = batch.progress.filter((row) => progressTone(row) === 'failed').length
  const pending = batch.progress.length - done - failed
  const suggestedCount = (items ?? []).filter((item) => item.suggested && !item.protected).length
  // 只有 active 时才给出清理时间与紧急程度；暂停、阻断或不可用时不承诺任何时间。宽限期截止是独立事实，照常显示。
  const cleanupActive = recordTrashCleanupActive(status)
  const earliestUrgency = cleanupActive && status ? recordTrashCleanupUrgency(status.earliest_cleanup_at, nowMs) : null
  const capacityPressure = recordTrashCapacityPressure(status)
  const inspectState = recordTrashInspectState(`${location.pathname}${location.search}`, location.key)
  const largest = Math.max(1, ...(items ?? []).map((item) => item.logical_bytes))
  const loadingItems = itemsLoad.phase === 'loading'

  return (
    <div className="hf-page rs-page">
      <PageHead title={<SectionTitle name="回收站" />} actions={(
        <>
          <Link className="btn md ghost" to="/settings?tab=record-trash"><Icon name="settings" size={15} />回收站规则</Link>
          <Button variant="secondary" disabled={busy} onClick={refresh}><Icon name="refresh" size={14} />刷新</Button>
        </>
      )}><RecordSectionNav /></PageHead>

      {query.review === 'activation' ? (
        <section className="rt-review" data-testid="record-trash-review-banner" aria-label="启用后的审阅">
          <Icon name={status && !boundaryRemains(status) ? 'ok' : 'info'} size={18} />
          {!status ? (
            <p>{policyLoad.phase === 'loading' ? '正在读取回收站状态…' : '暂时无法确认剩余记录。'}</p>
          ) : boundaryRemains(status) ? (
            <p>
              <strong>自动清理已启用，现有记录获得完整宽限期</strong>
              截止前不会自动删除。{deleteSupported ? '你可以现在恢复或永久删除' : '你可以现在恢复需要保留的记录，当前部署不支持在此永久删除'}
              {query.select === 'suggested' ? `；已预选 ${suggestedCount} 条建议处理的记录，可取消勾选` : ''}。
            </p>
          ) : (
            <p><strong>回收站已没有到期或超出容量的记录。</strong></p>
          )}
        </section>
      ) : null}

      {batch.progress.length > 0 ? (
        <Panel className="rt-progress" flush aria-label="处理进度">
          <header>
            <p role="status">已完成 {done} 条，处理中 {pending} 条，未完成 {failed} 条</p>
            <span className="rt-progress__bar" aria-hidden="true">
              <i {...visualAttrs({ flex: done, background: 'var(--t-ok)' })} /><i {...visualAttrs({ flex: failed, background: 'var(--t-critical)' })} /><i {...visualAttrs({ flex: pending, background: 'var(--line-2)' })} />
            </span>
            {retryable.length > 0 ? (
              <Button size="sm" variant="secondary" disabled={busy} onClick={batch.retryUnresolved}>重试未完成项</Button>
            ) : null}
            <Button size="sm" variant="ghost" disabled={batch.running} onClick={batch.clearProgress}>清除结果</Button>
          </header>
          <ol>
            {batch.progress.map((row) => (
              <li key={row.record_id} className={`is-${progressTone(row)}`}>
                <Icon name={progressTone(row) === 'done' ? 'ok' : progressTone(row) === 'failed' ? 'critical' : 'clock'} size={14} />
                <strong className="hf-clip">{row.title || row.record_id}</strong>
                <span>{row.action === 'restore' ? '恢复' : '永久删除'}</span>
                <em>{progressText(row)}</em>
              </li>
            ))}
          </ol>
          {pending > 0 ? <p className="rt-progress__note">关闭页面后，已提交的删除仍会完成；尚未提交的不会发出。</p> : null}
        </Panel>
      ) : null}

      <div className="rt-cols">
        <section className="hf-panel is-flush rt-list" aria-label="回收站记录列表">
          <div className="hf-toolbar">
            <Views
              label="筛选"
              value={query.filter}
              items={FILTERS.map((value) => ({ value, label: RECORD_TRASH_FILTER_LABELS[value], count: items ? counts[value] : undefined }))}
              onChange={(filter) => updateQuery({ filter })}
            />
            <span className="hf-spring" />
            {counts.overdue > 0 ? <Button size="sm" variant="ghost" disabled={busy} onClick={selectAllOverdue}>选择全部已到期</Button> : null}
            <label className="filter-select">
              <span className="filter-select__label">排序</span>
              <select className="filter-select__control" value={query.sort} onChange={(event) => updateQuery({ sort: event.target.value as RecordTrashSort })}>
                {SORTS.map((value) => <option key={value} value={value}>{RECORD_TRASH_SORT_LABELS[value]}</option>)}
              </select>
            </label>
          </div>

          {itemsLoad.phase === 'error' ? (
            <div className="rt-message is-error"><p role="alert">{itemsLoad.message}</p><Button size="sm" variant="secondary" onClick={refresh}>重试</Button></div>
          ) : null}
          {selectionChanged > 0 ? (
            <p className="rt-message" role="status">{selectionChanged} 条所选记录在选中后已被恢复或重新移入回收站，已取消选择；如仍需处理请重新勾选。</p>
          ) : null}
          {capacityPressure && visible.length > 0 ? (
            <p className="rt-message" data-testid="record-trash-capacity-note">
              {status?.over_capacity_bytes === null ? '暂时无法确认回收站占用。' : '回收站当前超出容量上限。'}
              较早的记录清理后如果仍超出，后面的记录可能接着被清理，具体时间无法确定。宽限期内的记录在截止前不会自动删除。
            </p>
          ) : null}

          {items === null ? (
            loadingItems ? <RowSkeleton label="正在读取回收站记录" /> : null
          ) : items.length === 0 ? (
            <PageState kind="empty" title="回收站是空的" description="移入回收站的记录会出现在这里。" />
          ) : visible.length === 0 ? (
            <PageState kind="empty" title="没有符合筛选的记录" action={<Button size="sm" variant="secondary" onClick={() => updateQuery({ filter: 'all' })}>查看全部</Button>} />
          ) : (
            <>
              <table className="rt-table" role="table" aria-label="回收站记录" aria-busy={loadingItems}>
                <thead>
                  <tr>
                    <th scope="col" className="rt-check">
                      <input
                        ref={selectAllRef}
                        type="checkbox"
                        aria-label={`选择当前筛选的全部记录（${visible.length} 条）`}
                        checked={allVisibleSelected}
                        disabled={busy}
                        onChange={(event) => toggleAllVisible(event.target.checked)}
                      />
                    </th>
                    <th scope="col">记录</th>
                    <th scope="col">占用</th>
                    <th scope="col">{cleanupActive ? '距自动清理' : '自动清理'}</th>
                    <th scope="col"><span className="visually-hidden">操作</span></th>
                  </tr>
                </thead>
                <tbody>
                  {pageRows.map((item) => {
                    const estimate = recordTrashCleanupEstimate(status, item)
                    const urgency = recordTrashEstimateUrgency(estimate, nowMs)
                    const rowProgress = progressById.get(item.record_id)
                    const title = item.title || item.record_id
                    const checked = selectedIds.has(item.record_id)
                    const locked = busy || heldIds.has(item.record_id)
                    return (
                      <Fragment key={item.record_id}>
                      {/* a11y-allow-nonsemantic-click: keyboard-complete-row */}
                      <tr className={checked ? 'is-selected' : undefined}
                        onClick={(event) => { if (!busy && !isInteractiveRowTarget(event.target)) toggle(item, !checked) }}>
                        <td className="rt-check">
                          <input
                            type="checkbox"
                            aria-label={`选择 ${title}`}
                            checked={checked}
                            disabled={busy}
                            onChange={(event) => toggle(item, event.target.checked)}
                          />
                        </td>
                        <td className="rt-name">
                          <Link
                            to={`/records/${encodeURIComponent(item.record_id)}`}
                            state={inspectState}
                            title={title}
                            onClick={() => { parkedReview = { key: location.key, review: { selected, reminded, page: currentPage } } }}
                          >
                            {title}
                          </Link>
                          <span>
                            {rowProgress ? <em>{progressText(rowProgress)}</em> : <>
                              <time dateTime={item.trashed_at} title={`移入回收站 ${fullTime(item.trashed_at)}`}>{shortDay(item.trashed_at)} 移入</time>
                              {item.overdue && !item.protected ? <em className="is-alert">已到期</em> : null}
                              {item.suggested ? <em>建议处理</em> : null}
                            </>}
                          </span>
                        </td>
                        <td className="rt-size" title={formatExactBytes(item.logical_bytes)}>
                          {formatDecimalBytes(item.logical_bytes)}
                          <i aria-hidden="true"><b {...visualAttrs({ width: `${Math.max(2, item.logical_bytes / largest * 100)}%` })} /></i>
                        </td>
                        <td className="rt-when">
                          <CleanupCountdown estimate={estimate} urgency={urgency} since={item.trashed_at} graceUntil={item.grace_until} nowMs={nowMs} />
                        </td>
                        <td className="rt-acts">
                          <Button size="sm" variant="ghost" className="is-icon" disabled={locked} aria-label={`恢复 ${title}`} title="恢复" onClick={() => batch.startRestore([item])}><Icon name="history" size={15} /></Button>
                          {deleteSupported ? (
                            <Button size="sm" variant="ghost" className="is-icon" disabled={locked || item.protected} aria-label={`永久删除 ${title}`} title={item.protected ? '受保护，不能删除' : '永久删除'} onClick={() => void batch.startDeleteReview([item])}><Icon name="trash" size={15} /></Button>
                          ) : null}
                        </td>
                      </tr>
                      </Fragment>
                    )
                  })}
                </tbody>
              </table>
              <nav className="rt-pager" aria-label="回收站分页">
                <span>共 {visible.length} 条{pageCount > 1 ? ` · 第 ${currentPage + 1} / ${pageCount} 页` : ''}</span>
                {pageCount > 1 ? <>
                  <Button size="sm" variant="secondary" disabled={currentPage === 0} onClick={() => setPage(currentPage - 1)}>上一页</Button>
                  <Button size="sm" variant="secondary" disabled={currentPage >= pageCount - 1} onClick={() => setPage(currentPage + 1)}>下一页</Button>
                </> : null}
              </nav>
            </>
          )}
          {selected.size > 0 ? (
            <div className="rt-selection" role="toolbar" aria-label="批量操作">
              <span aria-live="polite">
                已选 <strong>{selectedItems.length}</strong> 条
                {selectedItems.length ? <small>{formatDecimalBytes(selectedItems.reduce((sum, item) => sum + item.logical_bytes, 0))}</small> : null}
                {deleteSupported && selectedProtected > 0 ? <small>{selectedProtected} 条受保护，不会被删除</small> : null}
                {selectedHeld > 0 ? <small>{selectedHeld} 条所选记录已在处理、结果未确认或已处理完，不会加入</small> : null}
              </span>
              <Button size="sm" variant="ghost" disabled={busy} onClick={() => setSelected(new Map())}>清除选择</Button>
              <Button size="sm" variant="secondary" disabled={busy || selectedActionable.length === 0} onClick={() => batch.startRestore(selectedActionable)}>恢复所选</Button>
              {deleteSupported ? (
                <Button size="sm" variant="danger" disabled={busy || selectedDeletable.length === 0} onClick={() => void batch.startDeleteReview(selectedDeletable)}>永久删除所选…</Button>
              ) : null}
            </div>
          ) : null}
        </section>

        <Panel className="rt-status" aria-label="回收站状态">
          <div className="rt-status__head">
            {stateCopy ? <State tone={toneOf(stateCopy.tone)} mark="icon">{stateCopy.label}</State> : null}
            {policyLoad.phase === 'loading' && !status ? <span className="hf-dim" role="status">正在读取回收站状态…</span> : null}
          </div>
          {policyLoad.phase === 'error' ? (
            <div className="rt-message is-error"><p role="alert">{policyLoad.message}</p><Button size="sm" variant="secondary" onClick={reloadPolicy}>重试</Button></div>
          ) : null}
          {status ? <>
            <RecordTrashPolicyFacts status={status} items={items ?? undefined} />
            {earliestUrgency ? (
              <Notice tone={earliestUrgency === 'imminent' ? 'critical' : 'alert'}>{earliestUrgency === 'imminent' ? '24 小时内' : '7 天内'}有记录将被自动清理</Notice>
            ) : null}
            {cleanupActive ? null : <p className="hf-note">{stateCopy?.description}</p>}
            {status.supported ? null : <p className="hf-note">当前部署不支持自动清理。</p>}
            {deleteSupported ? null : <p className="hf-note">当前部署不支持在回收站永久删除记录；可以恢复所选记录。</p>}
            {status.observed_at ? <p className="hf-note">统计于 <Ago value={status.observed_at} /></p> : null}
          </> : null}
        </Panel>
      </div>

      {batch.review ? (
        <RecordTrashDeleteReviewDialog review={batch.review} onCancel={batch.cancelReview} onConfirm={batch.confirmDelete} />
      ) : null}
      {batch.restoreCandidates ? (
        <RecordTrashRestoreDialog items={batch.restoreCandidates} onCancel={batch.cancelRestore} onConfirm={batch.confirmRestore} />
      ) : null}
      {blocker.state === 'blocked' ? (
        <RecordTrashLeaveDialog
          onStay={() => { setReminded(true); blocker.reset() }}
          onLeave={() => { setReminded(true); blocker.proceed() }}
        />
      ) : null}
    </div>
  )
}
