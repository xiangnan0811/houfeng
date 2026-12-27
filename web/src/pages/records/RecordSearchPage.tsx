import { lazy, Suspense, useCallback, useEffect, useEffectEvent, useMemo, useRef, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { Icon, Notice, PageHead } from '../../ui'

import { Button, Modal } from '../../components/atoms'
import { PageState } from '../../components/PageState'
import { capabilityFlagsForSession, managementAccessForSession } from '../../lib/auth-client'
import { useAuth } from '../../lib/auth-context'
import { ApiError } from '../../lib/apiRequest'
import { searchRecords } from '../../lib/recordsApi'
import type { RecordDetail } from '../../lib/types'
import { RecordSearchFilterDrawer } from './RecordSearchFilterDrawer'
import { RecordSearchFilterPanel } from './RecordSearchFilterPanel'
import { RecordPeek, RecordSearchList } from './RecordSearchList'
import { RecordSectionNav, RowSkeleton, SectionTitle } from './RecordSearchParts'
import { authorizeRecordList, createRecordListReadFence, type RecordListReadFence } from './hooks/recordListReadFence'
import { RecordTrashPolicySummary } from './trash/RecordTrashPolicySummary'
import {
  comparisonEntryHref,
  comparisonSubjectsFromRecords,
} from './compare/comparisonQueryState'
import {
  DEFAULT_RECORD_SEARCH_FILTERS,
  recordSearchFilterKey,
  recordSearchFiltersFromSearchParams,
  recordSearchParamsFromFilters,
  recordSearchToAPIQuery,
  withFilter,
  type RecordSearchFilters,
} from './searchFilterModel'

const RecordExportPanel = lazy(() => import('./RecordExportPanel').then((module) => ({
  default: module.RecordExportPanel,
})))
const RecordImportPanel = lazy(() => import('./RecordImportPanel').then((module) => ({
  default: module.RecordImportPanel,
})))

const EMPTY_SNAPSHOT_IDS: readonly string[] = []

const KEYWORD_DELAY_MS = 300

const ADVANCED_FIELDS = [
  'type', 'status', 'status_group', 'lifecycle',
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
  const userId = auth.user?.user_id ?? ''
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

  // The keyword is the only edit that can be ahead of the applied query; everything else applies at once.
  const appliedKeyword = appliedFilters.q ?? ''
  const [keyword, setKeyword] = useState(appliedKeyword)
  const [seenKeyword, setSeenKeyword] = useState(appliedKeyword)
  if (seenKeyword !== appliedKeyword) {
    setSeenKeyword(appliedKeyword)
    if (keyword.trim() !== appliedKeyword) setKeyword(appliedKeyword)
  }
  const [composing, setComposing] = useState(false)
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
  const [resultUserId, setResultUserId] = useState<string | null>(null)
  const [reloadVersion, setReloadVersion] = useState(0)
  const [selectedId, setSelectedId] = useState<string | null>(null)
  const [exportTarget, setExportTarget] = useState<{ userId: string; recordId: string } | null>(null)
  const requestGeneration = useRef(0)
  const listFenceRef = useRef<RecordListReadFence | null>(null)

  useEffect(() => {
    if (rawSearchKey !== appliedFilterKey) {
      setSearchParams(recordSearchParamsFromFilters(appliedFilters), { replace: true })
    }
  }, [appliedFilterKey, appliedFilters, rawSearchKey, setSearchParams])

  useEffect(() => {
    let active = true
    const generation = ++requestGeneration.current
    const fence = createRecordListReadFence(userId, (recordId) => {
      setRecords((current) => current.filter((item) => item.record_id !== recordId))
      setSelectedId((current) => current === recordId ? null : current)
      setExportTarget((current) => current?.userId === userId && current.recordId === recordId ? null : current)
    })
    listFenceRef.current = fence

    searchRecords(recordSearchToAPIQuery(appliedFilters))
      .then(async (response) => {
        const items = await authorizeRecordList(Array.isArray(response.items) ? response.items : [], fence, (item) => item.record_id)
        if (!active || generation !== requestGeneration.current) return
        setRecords(() => items.filter((item) => fence.allows(item.record_id)))
        setNextCursor(response.next_cursor || undefined)
        setResultFilterKey(appliedFilterKey)
        setResultUserId(userId)
        setLoading(false)
        setFailure(null)
      })
      .catch((cause: unknown) => {
        if (!active || generation !== requestGeneration.current) return
        setRecords([])
        setNextCursor(undefined)
        setResultFilterKey(appliedFilterKey)
        setResultUserId(userId)
        setLoading(false)
        setFailure(describeSearchFailure(cause))
      })

    return () => {
      active = false
      fence.dispose()
      if (listFenceRef.current === fence) listFenceRef.current = null
    }
  }, [appliedFilterKey, appliedFilters, reloadVersion, userId])

  const restartSearch = useCallback(() => {
    setExportTarget(null)
    requestGeneration.current++
    setRecords([])
    setNextCursor(undefined)
    setResultFilterKey(null)
    setLoading(true)
    setLoadingMore(false)
    setFailure(null)
    setReloadVersion((value) => value + 1)
  }, [])

  function commitFilters(filters: RecordSearchFilters, replace = false) {
    setExportTarget(null)
    const params = recordSearchParamsFromFilters(filters)
    const normalized = recordSearchFiltersFromSearchParams(params)
    const nextKey = recordSearchFilterKey(normalized)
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
    setSearchParams(params, { replace, flushSync: true })
  }

  function commitKeyword() {
    commitFilters(withFilter(appliedFilters, 'q', keyword.trim() || undefined), true)
  }

  function clearFilters() {
    setKeyword('')
    commitFilters(DEFAULT_RECORD_SEARCH_FILTERS)
  }

  // Pinyin letters inside an open input method are not a query yet.
  const applyKeyword = useEffectEvent(commitKeyword)
  useEffect(() => {
    if (composing || keyword.trim() === appliedKeyword) return
    const timer = setTimeout(applyKeyword, KEYWORD_DELAY_MS)
    return () => clearTimeout(timer)
  }, [appliedKeyword, composing, keyword])

  function loadMore() {
    if (!nextCursor || loadingMore) return
    const cursor = nextCursor
    const generation = requestGeneration.current
    const fence = listFenceRef.current
    if (!fence) return
    setLoadingMore(true)
    setFailure(null)
    // The cursor is bound to the query digest, so the filters travel with it.
    searchRecords(recordSearchToAPIQuery(appliedFilters, cursor))
      .then(async (response) => {
        const items = await authorizeRecordList(Array.isArray(response.items) ? response.items : [], fence, (item) => item.record_id)
        if (generation !== requestGeneration.current || listFenceRef.current !== fence) return
        setRecords((current) => dedupeRecords(
          current.filter((item) => fence.allows(item.record_id)),
          items.filter((item) => fence.allows(item.record_id)),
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
    setAdvancedDraft(appliedFilters)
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

  const resultsMatchFilters = resultFilterKey === appliedFilterKey && resultUserId === userId
  const visibleRecords = resultsMatchFilters ? records : []
  const visibleFailure = resultsMatchFilters ? failure : null
  const visibleNextCursor = resultsMatchFilters ? nextCursor : undefined
  const initialLoading = loading || !resultsMatchFilters
  const selected = visibleRecords.find((record) => record.record_id === selectedId) ?? visibleRecords[0]
  const exportRecord = exportTarget?.userId === userId ? visibleRecords.find((record) => record.record_id === exportTarget.recordId) : undefined
  const trashFilterApplied = appliedFilters.lifecycle?.includes('trashed') ?? false

  function select(record: RecordDetail) {
    setSelectedId(record.record_id)
  }

  return (
    <div className="hf-page rs-page">
      <PageHead title={<SectionTitle />} actions={(
        <>
          {comparison ? (
            <Link className="btn md ghost" to={comparisonEntryHref({
              subjects: comparisonSubjectsFromRecords(visibleRecords),
            })}><Icon name="compare" size={15} />横向比较</Link>
          ) : null}
          {portability ? (
            <Button variant="secondary" onClick={() => setImportOpen(true)}><Icon name="upload" size={15} />导入</Button>
          ) : null}
          <Link className="btn md primary" to="/records/new"><Icon name="plus" size={15} />新建记录</Link>
        </>
      )}><RecordSectionNav /></PageHead>

      {canManage && trashFilterApplied ? <RecordTrashPolicySummary /> : null}
      {republished ? <Notice tone="maintenance">搜索索引已重建，已从第一页重新读取当前条件的结果。</Notice> : null}

      <section className="hf-panel is-flush rs-reader" aria-label="记录搜索结果" aria-busy={initialLoading}>
        <RecordSearchFilterPanel
          filters={appliedFilters}
          keyword={keyword}
          onKeyword={setKeyword}
          onSubmit={commitKeyword}
          onComposing={setComposing}
          onChange={(next) => commitFilters(next)}
          onClear={clearFilters}
          onOpenAdvanced={openAdvanced}
        />
        {initialLoading ? <RowSkeleton label="正在搜索记录" /> : null}
        {!initialLoading && visibleFailure && visibleRecords.length === 0 ? (
          <PageState
            kind="error"
            title={visibleFailure.indexUnavailable ? '记录搜索暂不可用' : '搜索失败'}
            description={visibleFailure.message}
            action={<Button size="sm" variant="secondary" onClick={restartSearch}>重试</Button>}
          />
        ) : null}
        {!initialLoading && !visibleFailure && visibleRecords.length === 0 ? (
          <PageState
            kind="empty"
            title={hasNarrowingFilters ? '没有匹配的记录' : '没有在用或已归档的记录'}
            description={hasNarrowingFilters ? '换个关键词，或放宽筛选条件。' : '新建一条记录，或在高级筛选中查看回收站。'}
            {...(hasNarrowingFilters ? { action: <Button size="sm" variant="secondary" onClick={clearFilters}>清空所有</Button> } : {})}
          />
        ) : null}
        {selected ? (
          <div className="rs-split">
            <div className="rs-split__list">
              <RecordSearchList rows={visibleRecords} selectedId={selected.record_id} q={appliedFilters.q} onSelect={select} />
              <div className="rs-more">
                {visibleFailure ? <p role="alert">加载更多失败：{visibleFailure.message}</p> : null}
                {visibleNextCursor ? (
                  <Button variant="secondary" size="sm" onClick={loadMore} disabled={loadingMore}>
                    {loadingMore ? '正在加载…' : '加载更多'}
                  </Button>
                ) : <span>已加载当前条件下的全部结果</span>}
              </div>
            </div>
            <div className="rs-split__peek">
              <RecordPeek
                record={selected}
                q={appliedFilters.q}
                onExport={portability ? () => setExportTarget({ userId, recordId: selected.record_id }) : null}
                onTag={(tag) => commitFilters(withFilter(appliedFilters, 'tag', [...new Set([...(appliedFilters.tag ?? []), tag])]))}
              />
            </div>
          </div>
        ) : null}
      </section>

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
        <>
          <Modal open={importOpen} onClose={() => setImportOpen(false)} title="导入记录" size="lg">
            <Suspense fallback={<PageState compact kind="loading" title="正在加载导入" />}>
              <RecordImportPanel onApplied={restartSearch} />
            </Suspense>
          </Modal>
          <Modal open={exportRecord !== undefined} onClose={() => setExportTarget(null)} title="导出记录">
            {exportRecord ? (
              <Suspense fallback={<PageState compact kind="loading" title="正在加载导出" />}>
                <RecordExportPanel
                  key={exportRecord.record_id}
                  recordId={exportRecord.record_id}
                  snapshotIds={exportRecord.current.evidence_snapshot_ids ?? EMPTY_SNAPSHOT_IDS}
                  recordLabel={exportRecord.current.title}
                />
              </Suspense>
            ) : null}
          </Modal>
        </>
      ) : null}
    </div>
  )
}
