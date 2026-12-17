import { useCallback, useEffect, useId, useMemo, useRef, useState } from 'react'
import { Link, useBlocker, useLocation, useSearchParams, type BlockerFunction } from 'react-router-dom'

import { Badge, Button, SegmentedControl, Timestamp } from '../../../components/atoms'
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
  RECORD_TRASH_CLEANUP_UNKNOWN,
  RECORD_TRASH_FILTER_LABELS,
  RECORD_TRASH_SORT_LABELS,
  RECORD_TRASH_STATE_COPY,
  recordTrashCapacityPressure,
  recordTrashCleanupActive,
  recordTrashCleanupEstimate,
  recordTrashCleanupUrgency,
  recordTrashEstimateUrgency,
  recordTrashFilterCounts,
  recordTrashItemInGrace,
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
        eyebrow="运维记录"
        title="无权管理回收站"
        description="只有当前有效的主管理员可以查看回收站管理页。可在记录列表「生命周期 → 回收站」查看自己有权访问的记录。"
        action={<Link className="btn md secondary" to="/records">返回记录列表</Link>}
      />
    )
  }
  return <RecordTrashManager />
}

function RecordTrashManager() {
  const headingId = useId()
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
        eyebrow="运维记录"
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

  return (
    <div className="page record-trash-page">
      <header className="page__head">
        <div>
          <h1 className="page__title" id={headingId}>回收站</h1>
          <p className="page-sub">
            {status?.observed_at ? <>统计读取于 <Timestamp value={status.observed_at} mode="both" /></> : '查看、恢复或永久删除回收站中的记录。'}
          </p>
        </div>
        <div className="page__actions">
          <Link className="btn md secondary" to="/settings?tab=record-trash">回收站规则</Link>
          <Button size="md" variant="secondary" disabled={busy} onClick={refresh}>刷新</Button>
        </div>
      </header>

      {query.review === 'activation' ? (
        <section className="record-trash-page__review" data-testid="record-trash-review-banner" aria-label="启用后的审阅">
          {!status ? (
            <p className="record-trash-page__review-title">{policyLoad.phase === 'loading' ? '正在读取回收站状态…' : '暂时无法确认剩余记录。'}</p>
          ) : boundaryRemains(status) ? (
            <>
              <p className="record-trash-page__review-title">自动清理已启用，现有记录获得完整宽限期</p>
              <p className="record-trash-page__review-text">
                {deleteSupported
                  ? '宽限期内的记录在截止前不会被自动删除。你可以现在恢复需要保留的记录，或确认后永久删除不再需要的记录；勾选的建议只是起点，提交前可随时修改。'
                  : '宽限期内的记录在截止前不会被自动删除。你可以现在恢复需要保留的记录；当前部署不支持在此永久删除。勾选的建议只是起点，提交前可随时修改。'}
              </p>
              {query.select === 'suggested' ? (
                <p className="record-trash-page__review-text">已预选 {suggestedCount} 条建议处理的记录，可取消勾选。</p>
              ) : null}
            </>
          ) : (
            <p className="record-trash-page__review-title">回收站已没有到期或超出容量的记录。</p>
          )}
        </section>
      ) : null}

      <section className="record-trash-page__status" aria-label="回收站状态" aria-busy={policyLoad.phase === 'loading'}>
        <div className="record-trash-summary__head">
          {stateCopy ? <Badge variant="state" tone={stateCopy.tone} withDot>{stateCopy.label}</Badge> : null}
          {status && !status.supported ? <Badge variant="info">当前部署不支持自动清理</Badge> : null}
          {policyLoad.phase === 'loading' && !status ? <span className="record-muted" role="status">正在读取回收站状态…</span> : null}
        </div>
        {policyLoad.phase === 'error' ? (
          <div className="record-trash-summary__error">
            <p className="record-trash-summary__desc" role="alert">{policyLoad.message}</p>
            <Button size="sm" variant="secondary" onClick={reloadPolicy}>重试</Button>
          </div>
        ) : null}
        {stateCopy ? <p className="record-trash-summary__desc">{stateCopy.description}</p> : null}
        {status ? (
          <dl className="record-trash-facts" aria-label="回收站概况">
            <div className="record-trash-facts__item">
              <dt>记录</dt>
              <dd>{status.total_count === null ? '未知' : `${status.total_count} 条`}</dd>
            </div>
            <div className="record-trash-facts__item">
              <dt>已到期</dt>
              <dd>{status.overdue_count === null ? '未知' : `${status.overdue_count} 条`}</dd>
            </div>
            <div className="record-trash-facts__item">
              <dt>超出容量</dt>
              <dd>{status.over_capacity_bytes === null ? '未知' : status.over_capacity_bytes === 0 ? '未超出' : formatDecimalBytes(status.over_capacity_bytes)}</dd>
            </div>
            <div className="record-trash-facts__item">
              <dt>宽限期内</dt>
              <dd>{status.grace_count === null ? '未知' : `${status.grace_count} 条`}</dd>
            </div>
            {cleanupActive ? (
              <div className="record-trash-facts__item record-trash-facts__item--wide">
                <dt>最早可能自动清理</dt>
                <dd>
                  {status.earliest_cleanup_at ? <Timestamp value={status.earliest_cleanup_at} mode="both" /> : '暂无'}
                  {earliestUrgency ? (
                    <Badge tone={earliestUrgency === 'imminent' ? 'critical' : 'alert'}>
                      {earliestUrgency === 'imminent' ? '24 小时内' : '7 天内'}
                    </Badge>
                  ) : null}
                </dd>
              </div>
            ) : null}
          </dl>
        ) : null}
      </section>

      {batch.progress.length > 0 ? (
        <section className="record-trash-page__progress" aria-label="处理进度">
          <div className="record-trash-page__progress-head">
            <p className="record-trash-page__progress-summary" role="status">
              已完成 {done} 条，处理中 {pending} 条，未完成 {failed} 条
            </p>
            <div className="record-trash-page__progress-actions">
              {retryable.length > 0 ? (
                <Button size="sm" variant="secondary" disabled={busy} onClick={batch.retryUnresolved}>重试未完成项</Button>
              ) : null}
              <Button size="sm" variant="ghost" disabled={batch.running} onClick={batch.clearProgress}>清除结果</Button>
            </div>
          </div>
          {pending > 0 ? (
            <p className="record-muted">已提交的删除在关闭页面后仍由服务端继续完成；尚未提交的项不会在后台发出。</p>
          ) : null}
          <ol className="record-trash-page__progress-list">
            {batch.progress.map((row) => (
              <li key={row.record_id} className={`record-trash-page__progress-item record-trash-page__progress-item--${progressTone(row)}`}>
                <span className="record-trash-page__progress-action">{row.action === 'restore' ? '恢复' : '永久删除'}</span>
                <span className="record-trash-page__progress-title">{row.title || row.record_id}</span>
                <span className="record-trash-page__progress-state">{progressText(row)}</span>
              </li>
            ))}
          </ol>
        </section>
      ) : null}

      <section className="record-trash-page__list" aria-label="回收站记录列表">
        <div className="record-trash-page__toolbar">
          <SegmentedControl
            label="筛选"
            items={FILTERS.map((value) => ({ value, label: RECORD_TRASH_FILTER_LABELS[value], ...(value === 'all' ? {} : { count: counts[value] }) }))}
            value={query.filter}
            onChange={(filter) => updateQuery({ filter })}
          />
          <label className="record-trash-page__sort">
            <span>排序</span>
            <select
              className="input input--compact"
              value={query.sort}
              onChange={(event) => updateQuery({ sort: event.target.value as RecordTrashSort })}
            >
              {SORTS.map((value) => <option key={value} value={value}>{RECORD_TRASH_SORT_LABELS[value]}</option>)}
            </select>
          </label>
        </div>

        <div className="record-trash-page__selection" role="toolbar" aria-label="批量操作">
          <span className="record-trash-page__selection-count" aria-live="polite">
            已选 {selectedItems.length} 条{deleteSupported && selectedProtected > 0 ? `（其中 ${selectedProtected} 条受保护，不会被删除）` : ''}
          </span>
          <Button size="sm" variant="secondary" disabled={busy || counts.overdue === 0} onClick={selectAllOverdue}>选择全部已到期</Button>
          {selected.size > 0 ? (
            <Button size="sm" variant="ghost" disabled={busy} onClick={() => setSelected(new Map())}>清除选择</Button>
          ) : null}
          <span className="record-trash-page__selection-spacer" />
          <Button size="sm" variant="secondary" disabled={busy || selectedActionable.length === 0} onClick={() => batch.startRestore(selectedActionable)}>
            恢复所选
          </Button>
          {deleteSupported ? (
            <Button size="sm" variant="danger" disabled={busy || selectedDeletable.length === 0} onClick={() => void batch.startDeleteReview(selectedDeletable)}>
              永久删除所选…
            </Button>
          ) : null}
        </div>
        {selectedHeld > 0 ? (
          <p className="record-muted" role="status">
            {selectedHeld} 条所选记录已在处理、结果未确认或已处理完，不会加入新的恢复或删除；请在处理进度中查看或重试。
          </p>
        ) : null}
        {selectionChanged > 0 ? (
          <p className="record-muted" role="status">
            {selectionChanged} 条所选记录在选中后已被恢复或重新移入回收站，已取消选择；如仍需处理请重新勾选。
          </p>
        ) : null}
        {deleteSupported ? null : (
          <p className="record-muted">当前部署不支持在回收站永久删除记录；可以恢复所选记录。</p>
        )}

        {itemsLoad.phase === 'error' ? (
          <div className="record-trash-summary__error">
            <p className="record-trash-summary__desc" role="alert">{itemsLoad.message}</p>
            <Button size="sm" variant="secondary" onClick={refresh}>重试</Button>
          </div>
        ) : null}
        {items === null ? (
          itemsLoad.phase === 'loading' ? <PageState kind="loading" title="正在读取回收站记录" /> : null
        ) : items.length === 0 ? (
          <PageState kind="empty" surface="empty" title="回收站是空的" description="移入回收站的记录会出现在这里。" />
        ) : visible.length === 0 ? (
          <PageState kind="empty" surface="empty" title="没有符合筛选的记录" description="切换到“全部”查看回收站中的所有记录。" />
        ) : (
          <>
            {capacityPressure ? (
              <p className="record-muted" data-testid="record-trash-capacity-note">
                {status?.over_capacity_bytes === null ? '暂时无法确认回收站占用。' : '回收站当前超出容量上限。'}
                较早的记录被清理后如果仍超出上限，后面的记录可能接着被清理，具体时间无法确定。宽限期内的记录在截止前不会被自动删除。
              </p>
            ) : null}
            <div className="record-trash-page__table-wrap">
              <table className="record-trash-table" role="table" aria-label="回收站记录" aria-busy={itemsLoad.phase === 'loading'}>
                <thead role="rowgroup">
                  <tr role="row">
                    <th role="columnheader" scope="col" className="record-trash-table__check">
                      <input
                        ref={selectAllRef}
                        type="checkbox"
                        aria-label={`选择当前筛选的全部记录（${visible.length} 条）`}
                        checked={allVisibleSelected}
                        disabled={busy}
                        onChange={(event) => toggleAllVisible(event.target.checked)}
                      />
                    </th>
                    <th role="columnheader" scope="col">标题</th>
                    <th role="columnheader" scope="col">移入回收站</th>
                    <th role="columnheader" scope="col" className="record-trash-table__num">占用</th>
                    <th role="columnheader" scope="col">状态</th>
                    <th role="columnheader" scope="col">宽限期至</th>
                    <th role="columnheader" scope="col">最早自动清理</th>
                  </tr>
                </thead>
                <tbody role="rowgroup">
                  {pageRows.map((item) => {
                    const estimate = recordTrashCleanupEstimate(status, item)
                    const urgency = recordTrashEstimateUrgency(estimate, nowMs)
                    const inGrace = recordTrashItemInGrace(item, nowMs)
                    const rowProgress = progressById.get(item.record_id)
                    const title = item.title || item.record_id
                    return (
                      <tr
                        role="row"
                        key={item.record_id}
                        className={[
                          'record-trash-table__row',
                          selectedIds.has(item.record_id) ? 'is-selected' : '',
                          urgency ? `record-trash-table__row--${urgency}` : '',
                        ].filter(Boolean).join(' ')}
                      >
                        <td role="cell" className="record-trash-table__check">
                          <input
                            type="checkbox"
                            aria-label={`选择 ${title}`}
                            checked={selectedIds.has(item.record_id)}
                            disabled={busy}
                            onChange={(event) => toggle(item, event.target.checked)}
                          />
                        </td>
                        <td role="cell" data-label="标题" className="record-trash-table__title">
                          <Link
                            className="text-link"
                            to={`/records/${encodeURIComponent(item.record_id)}`}
                            state={inspectState}
                            onClick={() => { parkedReview = { key: location.key, review: { selected, reminded, page: currentPage } } }}
                          >
                            {title}
                          </Link>
                          {rowProgress ? <span className="record-trash-table__progress">{progressText(rowProgress)}</span> : null}
                        </td>
                        <td role="cell" data-label="移入回收站"><Timestamp value={item.trashed_at} mode="both" /></td>
                        <td role="cell" data-label="占用" className="record-trash-table__num">
                          <span title={formatExactBytes(item.logical_bytes)}>{formatDecimalBytes(item.logical_bytes)}</span>
                        </td>
                        <td role="cell" data-label="状态">
                          <span className="record-trash-table__badges">
                            {item.protected ? <Badge tone="maintenance">受保护</Badge> : null}
                            {item.overdue && !item.protected ? <Badge tone="alert">已到期</Badge> : null}
                            {inGrace ? <Badge tone="notice">宽限期内</Badge> : null}
                            {item.suggested ? <Badge tone="normal">建议处理</Badge> : null}
                            {urgency === 'imminent' ? <Badge tone="critical">24 小时内清理</Badge> : null}
                            {urgency === 'soon' ? <Badge tone="alert">7 天内清理</Badge> : null}
                          </span>
                        </td>
                        <td role="cell" data-label="宽限期至">{item.grace_until ? <Timestamp value={item.grace_until} mode="absolute" /> : '—'}</td>
                        <td role="cell" data-label="最早自动清理">
                          {estimate.kind === 'protected'
                            ? '不参与自动清理'
                            : estimate.kind === 'known'
                              ? <Timestamp value={estimate.at} mode="both" />
                              : estimate.kind === 'unknown' ? RECORD_TRASH_CLEANUP_UNKNOWN : '—'}
                        </td>
                      </tr>
                    )
                  })}
                </tbody>
              </table>
            </div>
            <nav className="record-trash-page__pager" aria-label="回收站分页">
              <span>共 {visible.length} 条 · 第 {currentPage + 1} / {pageCount} 页</span>
              <Button size="sm" variant="secondary" disabled={currentPage === 0} onClick={() => setPage(currentPage - 1)}>上一页</Button>
              <Button size="sm" variant="secondary" disabled={currentPage >= pageCount - 1} onClick={() => setPage(currentPage + 1)}>下一页</Button>
            </nav>
          </>
        )}
      </section>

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
