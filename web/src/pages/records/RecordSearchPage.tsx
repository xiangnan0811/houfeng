import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'

import { Button, Modal } from '../../components/atoms'
import { PageState } from '../../components/PageState'
import { capabilityFlagsForSession, managementAccessForSession } from '../../lib/auth-client'
import { useAuth } from '../../lib/auth-context'
import { ApiError } from '../../lib/apiRequest'
import { searchRecords } from '../../lib/recordsApi'
import type { RecordDetail } from '../../lib/types'
import { RecordSearchFilterDrawer } from './RecordSearchFilterDrawer'
import { RecordSearchFilterPanel } from './RecordSearchFilterPanel'
import { RecordSearchResultsTable } from './RecordSearchResultsTable'
import { RecordTrashPolicySummary } from './trash/RecordTrashPolicySummary'
import { recordTrashPagePath } from './trash/recordTrashRoutes'
import {
  comparisonEntryHref,
  comparisonSubjectsFromRecords,
} from './compare/comparisonQueryState'
import {
  DEFAULT_RECORD_SEARCH_FILTERS,
  recordSearchFilterChips,
  recordSearchFilterKey,
  recordSearchFiltersFromSearchParams,
  recordSearchParamsFromFilters,
  recordSearchToAPIQuery,
  type RecordSearchFilterChip,
  type RecordSearchFilters,
} from './searchFilterModel'

const RecordExportPanel = lazy(() => import('./RecordExportPanel').then((module) => ({
  default: module.RecordExportPanel,
})))
const RecordImportPanel = lazy(() => import('./RecordImportPanel').then((module) => ({
  default: module.RecordImportPanel,
})))

const EMPTY_SNAPSHOT_IDS: readonly string[] = []

const ADVANCED_FIELDS = [
  'owner', 'participant', 'tag', 'follow_up', 'action',
  'occurred_from', 'occurred_to', 'updated_from', 'updated_to',
] as const

type SearchFailure = {
  message: string
  /** True when the index has not been built yet, which retrying can resolve. */
  indexUnavailable: boolean
}

function describeSearchFailure(error: unknown): SearchFailure {
  if (error instanceof ApiError) {
    if (error.code === 'search_unavailable') {
      return { message: '记录搜索索引尚未就绪。', indexUnavailable: true }
    }
    if (error.code === 'query_invalid') {
      return { message: '搜索条件无法被服务端接受。', indexUnavailable: false }
    }
    return { message: error.message, indexUnavailable: false }
  }
  if (error instanceof Error) return { message: error.message, indexUnavailable: false }
  return { message: '搜索记录失败', indexUnavailable: false }
}

function generationSuperseded(error: unknown): boolean {
  return error instanceof ApiError && error.code === 'search_generation_superseded'
}

function dedupeRecords(current: RecordDetail[], incoming: RecordDetail[]): RecordDetail[] {
  const seen = new Set(current.map((record) => record.record_id))
  const result = [...current]
  for (const record of incoming) {
    if (seen.has(record.record_id)) continue
    seen.add(record.record_id)
    result.push(record)
  }
  return result
}

export function RecordSearchPage() {
  const auth = useAuth()
  const { comparison, portability } = capabilityFlagsForSession(auth)
  const canManage = managementAccessForSession(auth)
  const [searchParams, setSearchParams] = useSearchParams()
  const rawSearchKey = searchParams.toString()
  const parsedFilters = useMemo(
    () => recordSearchFiltersFromSearchParams(new URLSearchParams(rawSearchKey)),
    [rawSearchKey],
  )
  const appliedFilterKey = useMemo(() => recordSearchFilterKey(parsedFilters), [parsedFilters])
  // 排序与每页条数不算筛选；默认搜索范围包括在用和已归档的记录。
  const hasNarrowingFilters = useMemo(() => {
    const params = new URLSearchParams(appliedFilterKey)
    params.delete('sort')
    params.delete('limit')
    return params.toString() !== ''
  }, [appliedFilterKey])
  const appliedFilters = useMemo(
    () => recordSearchFiltersFromSearchParams(new URLSearchParams(appliedFilterKey)),
    [appliedFilterKey],
  )

  const [draftState, setDraftState] = useState(() => ({
    filterKey: appliedFilterKey,
    filters: appliedFilters,
  }))
  const draft = draftState.filterKey === appliedFilterKey ? draftState.filters : appliedFilters
  const [advancedDraft, setAdvancedDraft] = useState<RecordSearchFilters>(appliedFilters)
  const [advancedOpen, setAdvancedOpen] = useState(false)
  const [importOpen, setImportOpen] = useState(false)

  const [records, setRecords] = useState<RecordDetail[]>([])
  const [nextCursor, setNextCursor] = useState<string | undefined>()
  const [loading, setLoading] = useState(true)
  const [loadingMore, setLoadingMore] = useState(false)
  const [failure, setFailure] = useState<SearchFailure | null>(null)
  const [republished, setRepublished] = useState(false)
  const [resultFilterKey, setResultFilterKey] = useState<string | null>(null)
  const [reloadVersion, setReloadVersion] = useState(0)
  const [exportRecordId, setExportRecordId] = useState<string | null>(null)
  const requestGeneration = useRef(0)

  useEffect(() => {
    if (rawSearchKey !== appliedFilterKey) {
      setSearchParams(recordSearchParamsFromFilters(appliedFilters), { replace: true })
    }
  }, [appliedFilterKey, appliedFilters, rawSearchKey, setSearchParams])

  useEffect(() => {
    let active = true
    const generation = ++requestGeneration.current

    searchRecords(recordSearchToAPIQuery(appliedFilters))
      .then((response) => {
        if (!active || generation !== requestGeneration.current) return
        setRecords(Array.isArray(response.items) ? response.items : [])
        setNextCursor(response.next_cursor || undefined)
        setResultFilterKey(appliedFilterKey)
        setLoading(false)
        setFailure(null)
      })
      .catch((cause: unknown) => {
        if (!active || generation !== requestGeneration.current) return
        setRecords([])
        setNextCursor(undefined)
        setResultFilterKey(appliedFilterKey)
        setLoading(false)
        setFailure(describeSearchFailure(cause))
      })

    return () => {
      active = false
    }
  }, [appliedFilterKey, appliedFilters, reloadVersion])

  const restartSearch = useCallback(() => {
    requestGeneration.current++
    setRecords([])
    setNextCursor(undefined)
    setResultFilterKey(null)
    setLoading(true)
    setLoadingMore(false)
    setFailure(null)
    setReloadVersion((value) => value + 1)
  }, [])

  /** `pending` 是提交后仍留在表单中的未提交编辑；缺省时表单与已应用查询一致。 */
  function commitFilters(filters: RecordSearchFilters, pending?: RecordSearchFilters) {
    const params = recordSearchParamsFromFilters(filters)
    const normalized = recordSearchFiltersFromSearchParams(params)
    const nextKey = recordSearchFilterKey(normalized)
    setDraftState({ filterKey: nextKey, filters: pending ?? normalized })
    setAdvancedDraft(normalized)
    setRepublished(false)
    if (nextKey === appliedFilterKey) {
      restartSearch()
      return
    }
    requestGeneration.current++
    setRecords([])
    setNextCursor(undefined)
    setLoading(true)
    setLoadingMore(false)
    setFailure(null)
    setSearchParams(params)
  }

  function updateDraft(filters: RecordSearchFilters) {
    setDraftState({ filterKey: appliedFilterKey, filters })
  }

  // 条目由表单草稿生成；只有已应用查询中的同一条目才立即重新搜索，且只从已应用查询中移除它，
  // 关键词等其他未提交编辑继续留在表单里。仅存在于草稿中的条目只在本地移除。
  function removeFilterChip(chip: RecordSearchFilterChip) {
    const applied = recordSearchFilterChips(appliedFilters)
      .find((candidate) => candidate.key === chip.key && candidate.label === chip.label)
    if (applied) commitFilters(applied.next, chip.next)
    else updateDraft(chip.next)
  }

  function loadMore() {
    if (!nextCursor || loadingMore) return
    const cursor = nextCursor
    const generation = requestGeneration.current
    setLoadingMore(true)
    setFailure(null)
    // The cursor is bound to the query digest, so the filters travel with it.
    searchRecords(recordSearchToAPIQuery(appliedFilters, cursor))
      .then((response) => {
        if (generation !== requestGeneration.current) return
        setRecords((current) => dedupeRecords(
          current,
          Array.isArray(response.items) ? response.items : [],
        ))
        setNextCursor(response.next_cursor || undefined)
        setLoadingMore(false)
      })
      .catch((cause: unknown) => {
        if (generation !== requestGeneration.current) return
        // A republished index invalidates the cursor. Stitching its pages onto
        // results from the retired generation could duplicate or drop records,
        // so the only honest recovery is to read the query again from the top.
        if (generationSuperseded(cause)) {
          setRepublished(true)
          restartSearch()
          return
        }
        setLoadingMore(false)
        setFailure(describeSearchFailure(cause))
      })
  }

  function openAdvanced() {
    setAdvancedDraft(draft)
    setAdvancedOpen(true)
  }

  function closeAdvanced() {
    setAdvancedDraft(appliedFilters)
    setAdvancedOpen(false)
  }

  function resetAdvanced() {
    setAdvancedDraft((current) => {
      const next = { ...current }
      for (const field of ADVANCED_FIELDS) delete next[field]
      return next
    })
  }

  const resultsMatchFilters = resultFilterKey === appliedFilterKey
  const visibleRecords = resultsMatchFilters ? records : []
  const visibleFailure = resultsMatchFilters ? failure : null
  const visibleNextCursor = resultsMatchFilters ? nextCursor : undefined
  const initialLoading = loading || !resultsMatchFilters
  const exportRecord = visibleRecords.find((record) => record.record_id === exportRecordId)
    ?? visibleRecords[0]
  const trashFilterApplied = appliedFilters.lifecycle?.includes('trashed') ?? false

  return (
    <div className="page record-search-page">
      <header className="page__head">
        <h1 className="page__title">运维记录</h1>
        <div className="page__actions">
          {comparison ? (
            <Link className="btn md secondary" to={comparisonEntryHref({
              subjects: comparisonSubjectsFromRecords(visibleRecords),
            })}>横向比较</Link>
          ) : null}
          <Link className="btn md secondary" to="/records/drafts">草稿</Link>
          <Link className="btn md secondary" to="/record-inbox">协作通知</Link>
          {canManage ? <Link className="btn md secondary" to={recordTrashPagePath()}>回收站</Link> : null}
          {portability ? (
            <Button type="button" size="md" variant="secondary" onClick={() => setImportOpen(true)}>导入</Button>
          ) : null}
          <Link className="btn md primary" to="/records/new">新建记录</Link>
        </div>
      </header>

      <RecordSearchFilterPanel
        filters={draft}
        onChange={updateDraft}
        onRemoveChip={removeFilterChip}
        onApply={() => commitFilters(draft)}
        onClear={() => commitFilters(DEFAULT_RECORD_SEARCH_FILTERS)}
        onOpenAdvanced={openAdvanced}
      />
      <RecordSearchFilterDrawer
        open={advancedOpen}
        filters={advancedDraft}
        onChange={setAdvancedDraft}
        onApply={() => {
          setAdvancedOpen(false)
          commitFilters(advancedDraft)
        }}
        onReset={resetAdvanced}
        onClose={closeAdvanced}
      />

      {portability ? (
        <Modal open={importOpen} onClose={() => setImportOpen(false)} title="导入记录" size="lg">
          <Suspense fallback={<section className="card" aria-label="记录导入">正在加载导入</section>}>
            <RecordImportPanel />
          </Suspense>
        </Modal>
      ) : null}


      {canManage && trashFilterApplied ? <RecordTrashPolicySummary /> : null}

      <section className="page-stack record-search-results" aria-label="记录搜索结果">
        {republished ? (
          <p role="status" className="page-sub record-search-results__notice">
            搜索索引已重建，已从第一页重新读取当前条件的结果。
          </p>
        ) : null}
        {initialLoading ? <PageState kind="loading" title="正在搜索记录" /> : null}
        {!initialLoading && visibleFailure && visibleRecords.length === 0 ? (
          <PageState
            kind="error"
            eyebrow="运维记录"
            title={visibleFailure.indexUnavailable ? '记录搜索暂不可用' : '搜索失败'}
            description={visibleFailure.message}
            action={<Button size="sm" onClick={restartSearch}>重试</Button>}
          />
        ) : null}
        {!initialLoading && !visibleFailure && visibleRecords.length === 0 ? (
          <PageState
            kind="empty"
            surface="empty"
            eyebrow="运维记录"
            title={hasNarrowingFilters ? '没有匹配的记录' : '没有在用或已归档的记录'}
            description={hasNarrowingFilters ? '调整关键词或筛选条件后再试。' : '可通过“生命周期 → 回收站”查看回收站，或点击右上角“新建记录”。'}
          />
        ) : null}
        {visibleRecords.length > 0 ? (
          <>
            <p className="page-sub">{portability ? '点击结果行可切换导出对象；标题链接仍打开详情。' : '标题链接打开详情。'}</p>
            <RecordSearchResultsTable
              rows={visibleRecords}
              {...(portability && exportRecord ? { selectedRecordId: exportRecord.record_id } : {})}
              {...(portability ? { onSelect: (record) => setExportRecordId(record.record_id) } : {})}
            />
            <div className="section-heading__actions record-search-results__footer">
              {visibleFailure ? <p role="alert">加载更多失败：{visibleFailure.message}</p> : null}
              {visibleNextCursor ? (
                <Button variant="secondary" onClick={loadMore} disabled={loadingMore}>
                  {loadingMore ? '正在加载…' : '加载更多'}
                </Button>
              ) : <span>已加载当前条件下的全部结果</span>}
            </div>
          </>
        ) : null}
      </section>
      {portability && exportRecord ? (
        <details className="record-search-tools">
          <summary>导出选中记录</summary>
          <Suspense fallback={<section className="card" aria-label="记录导出">正在加载导出</section>}>
            <RecordExportPanel
              key={exportRecord.record_id}
              recordId={exportRecord.record_id}
              snapshotIds={exportRecord.current.evidence_snapshot_ids ?? EMPTY_SNAPSHOT_IDS}
              recordLabel={`${exportRecord.current.title}（${exportRecord.record_id}）`}
            />
          </Suspense>
        </details>
      ) : null}
    </div>
  )
}
