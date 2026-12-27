import { Fragment, useCallback, useEffect, useRef, useState } from 'react'
import { Link } from 'react-router-dom'
import { cx, Icon, Meter, Notice, PageHead } from '../../ui'

import { Button, Modal } from '../../components/atoms'
import { isInteractiveRowTarget } from '../../components/atoms/rowInteraction'
import { PageState } from '../../components/PageState'
import { ApiError } from '../../lib/apiRequest'
import { useAuth } from '../../lib/auth-context'
import { discardRecordDraft, listRecordDrafts } from '../../lib/recordsApi'
import type { RecordDraft } from '../../lib/types'
import { RECORD_SUBJECT_KIND_LABELS, RECORD_TYPE_LABELS } from './recordLabels'
import {
  Ago, BodyPreview, DayHead, RecordSectionNav, RowSkeleton, SectionTitle,
} from './RecordSearchParts'
import { clockOf, fullTime, groupByDay, RECORD_TYPE_ICONS, spanOf, walkRows } from './recordSearchPresentation'
import { authorizeRecordList, createRecordListReadFence, type RecordListReadFence } from './hooks/recordListReadFence'

function describeDraftError(error: unknown): string {
  if (error instanceof ApiError) return error.message
  if (error instanceof Error) return error.message
  return '加载记录草稿失败'
}

function dedupeDrafts(current: RecordDraft[], incoming: RecordDraft[]): RecordDraft[] {
  const seen = new Set(current.map((item) => item.draft_id))
  const result = [...current]
  for (const item of incoming) {
    if (seen.has(item.draft_id)) continue
    seen.add(item.draft_id)
    result.push(item)
  }
  return result
}

/**
 * A draft either becomes a new record or a new revision of an existing one, and
 * that destination decides where the editor opens.
 */
function draftEditorPath(item: RecordDraft): string {
  return item.record_id ? `/records/${item.record_id}/edit` : `/records/new?draft=${encodeURIComponent(item.draft_id)}`
}

const draftTitle = (item: RecordDraft) => item.payload.title.trim() || '未命名草稿'
const expiring = (item: RecordDraft) => Date.parse(item.warning_at) <= Date.now()
function lifeLeft(item: RecordDraft): number {
  const total = Date.parse(item.expires_at) - Date.parse(item.updated_at)
  if (!(total > 0)) return 0
  return Math.max(0, Math.min(1, (Date.parse(item.expires_at) - Date.now()) / total))
}
function expiryLabel(item: RecordDraft): string {
  const left = Date.parse(item.expires_at) - Date.now()
  return left <= 0 ? '即将过期' : `${spanOf(left)}后过期`
}
/** A draft keeps the reference only; the name is resolved once it opens in the editor. */
function subjectOf(item: RecordDraft): string {
  const subject = item.payload.subjects.find((entry) => entry.primary) ?? item.payload.subjects[0]
  return subject ? RECORD_SUBJECT_KIND_LABELS[subject.kind] : ''
}

export function RecordDraftsPage() {
  const userId = useAuth().user?.user_id ?? ''
  const [selectedId, setSelectedId] = useState<string | null>(null)
  const [drafts, setDrafts] = useState<RecordDraft[]>([])
  const [draftsUserId, setDraftsUserId] = useState<string | null>(null)
  const [nextCursor, setNextCursor] = useState<string | undefined>()
  const [loading, setLoading] = useState(true)
  const [loadingMore, setLoadingMore] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [discardError, setDiscardError] = useState<string | null>(null)
  const [discarding, setDiscarding] = useState<string | null>(null)
  const [confirmDraftId, setConfirmDraftId] = useState<string | null>(null)
  const [reloadVersion, setReloadVersion] = useState(0)
  const requestGeneration = useRef(0)
  const listFenceRef = useRef<RecordListReadFence | null>(null)
  const visibleDrafts = draftsUserId === userId ? drafts : []
  const confirmDraft = visibleDrafts.find((item) => item.draft_id === confirmDraftId) ?? null
  const resultsRef = useRef<HTMLElement>(null)
  // 确认丢弃会在同一次更新中关闭弹窗并禁用触发按钮，弹窗无法把焦点还给它：
  // 请求期间焦点落在稳定的结果区，失败后再回到该行仍可用的「丢弃」。
  const pendingFocusRef = useRef<{ target: 'results' } | { target: 'discard'; draftId: string } | null>(null)

  useEffect(() => {
    const request = pendingFocusRef.current
    const results = resultsRef.current
    if (!request || !results) return
    if (request.target === 'results') {
      pendingFocusRef.current = null
      results.focus()
      return
    }
    const button = Array.from(results.querySelectorAll<HTMLButtonElement>('button[data-discard-draft-id]'))
      .find((candidate) => candidate.dataset.discardDraftId === request.draftId)
    if (button?.disabled) return
    pendingFocusRef.current = null
    // 只在焦点仍停在结果区（或已丢失）时归还，不抢走用户期间主动移开的焦点。
    const active = document.activeElement
    if (button && (active === results || active === document.body || active === null)) button.focus()
  })

  useEffect(() => {
    let active = true
    const generation = ++requestGeneration.current
    const fence = createRecordListReadFence(userId, (recordId) => {
      setDrafts((current) => current.filter((item) => item.record_id !== recordId))
    })
    listFenceRef.current = fence

    listRecordDrafts()
      .then(async (response) => {
        const items = await authorizeRecordList(Array.isArray(response.items) ? response.items : [], fence, (item) => item.record_id)
        if (!active || generation !== requestGeneration.current) return
        setDrafts(() => items.filter((item) => fence.allows(item.record_id)))
        setDraftsUserId(userId)
        setNextCursor(response.next_cursor || undefined)
        setLoading(false)
        setError(null)
      })
      .catch((cause: unknown) => {
        if (!active || generation !== requestGeneration.current) return
        setDrafts([])
        setDraftsUserId(userId)
        setNextCursor(undefined)
        setLoading(false)
        setError(describeDraftError(cause))
      })

    return () => {
      active = false
      fence.dispose()
      if (listFenceRef.current === fence) listFenceRef.current = null
    }
  }, [reloadVersion, userId])

  const reload = useCallback(() => {
    requestGeneration.current++
    setDrafts([])
    setNextCursor(undefined)
    setLoading(true)
    setLoadingMore(false)
    setError(null)
    setDiscardError(null)
    setConfirmDraftId(null)
    setReloadVersion((value) => value + 1)
  }, [])

  function loadMore() {
    if (!nextCursor || loadingMore) return
    const cursor = nextCursor
    const generation = requestGeneration.current
    const fence = listFenceRef.current
    if (!fence) return
    setLoadingMore(true)
    setError(null)
    listRecordDrafts({ cursor })
      .then(async (response) => {
        const items = await authorizeRecordList(Array.isArray(response.items) ? response.items : [], fence, (item) => item.record_id)
        if (generation !== requestGeneration.current || listFenceRef.current !== fence) return
        setDrafts((current) => dedupeDrafts(
          current.filter((item) => fence.allows(item.record_id)),
          items.filter((item) => fence.allows(item.record_id)),
        ))
        setNextCursor(response.next_cursor || undefined)
        setLoadingMore(false)
      })
      .catch((cause: unknown) => {
        if (generation !== requestGeneration.current) return
        setLoadingMore(false)
        setError(describeDraftError(cause))
      })
  }

  function discard(item: RecordDraft) {
    if (discarding) return
    const generation = requestGeneration.current
    setDiscarding(item.draft_id)
    setDiscardError(null)
    discardRecordDraft(item.draft_id)
      .then(() => {
        if (generation !== requestGeneration.current) return
        // The removed draft is dropped locally rather than by refetching, so the
        // cursor already spent on later pages stays valid.
        setDrafts((current) => current.filter((entry) => entry.draft_id !== item.draft_id))
        setDiscarding(null)
      })
      .catch((cause: unknown) => {
        if (generation !== requestGeneration.current) return
        pendingFocusRef.current = { target: 'discard', draftId: item.draft_id }
        setDiscarding(null)
        setDiscardError(describeDraftError(cause))
      })
  }

  const selected = visibleDrafts.find((item) => item.draft_id === selectedId) ?? visibleDrafts[0]

  return (
    <div className="hf-page rs-page">
      <PageHead title={<SectionTitle name="草稿" />} actions={
        <Link className="btn md primary" to="/records/new"><Icon name="plus" size={15} />新建记录</Link>
      }><RecordSectionNav /></PageHead>

      {discardError ? <Notice tone="critical">丢弃草稿失败：{discardError}</Notice> : null}
      <section ref={resultsRef} tabIndex={-1} className="hf-panel is-flush rs-reader" aria-label="记录草稿" aria-busy={loading || draftsUserId !== userId}>
        {loading || draftsUserId !== userId ? <RowSkeleton label="正在加载记录草稿" rows={4} /> : null}
        {!loading && draftsUserId === userId && error && visibleDrafts.length === 0 ? (
          <PageState
            kind="error"
            title="草稿列表不可用"
            description={error}
            action={<Button size="sm" variant="secondary" onClick={reload}>重试</Button>}
          />
        ) : null}
        {!loading && draftsUserId === userId && !error && visibleDrafts.length === 0 ? (
          <PageState kind="empty" title="没有未发布的草稿" description="编辑记录时会自动保存到这里。" />
        ) : null}
        {selected ? (
          <div className="rs-split">
            <div className="rs-split__list">
              <div className="rs-list" onKeyDown={walkRows}>
                {groupByDay(visibleDrafts, (item) => item.updated_at).map((day) => (
                  <section key={day.key}>
                    <DayHead label={day.label} />
                    <ol>
                      {day.rows.map((item) => {
                        const active = item === selected
                        return (
                          <Fragment key={item.draft_id}>
                          {/* a11y-allow-nonsemantic-click: primary-link-row-enhancement */}
                          <li className={cx('rs-row', active && 'is-active')} aria-current={active || undefined}
                            onClick={(event) => { if (!isInteractiveRowTarget(event.target)) setSelectedId(item.draft_id) }}>
                            <time dateTime={item.updated_at} title={`最后编辑 ${fullTime(item.updated_at)}`}>{clockOf(item.updated_at)}</time>
                            <Icon name={RECORD_TYPE_ICONS[item.payload.record_type]} size={16} className="hf-dim" />
                            <div className="rs-row__name">
                              <Link data-row-link to={draftEditorPath(item)} onFocus={() => setSelectedId(item.draft_id)}>{draftTitle(item)}</Link>
                              <span>{RECORD_TYPE_LABELS[item.payload.record_type]}{subjectOf(item) ? <em>{subjectOf(item)}</em> : null}</span>
                            </div>
                            <div className="rs-row__side">
                              <span>{item.record_id ? '修订已有记录' : '新建记录'}</span>
                              {expiring(item) ? <span className="rs-follow is-late"><Icon name="clock" size={12} />{expiryLabel(item)}</span> : null}
                            </div>
                          </li>
                          </Fragment>
                        )
                      })}
                    </ol>
                  </section>
                ))}
              </div>
              <div className="rs-more">
                {error ? <p role="alert">加载更多失败：{error}</p> : null}
                {nextCursor ? (
                  <Button variant="secondary" size="sm" onClick={loadMore} disabled={loadingMore}>
                    {loadingMore ? '正在加载…' : '加载更多'}
                  </Button>
                ) : <span>已加载全部草稿</span>}
              </div>
            </div>
            <div className="rs-split__peek">
              <article key={selected.draft_id} className="rs-peek" aria-label={`预览 ${draftTitle(selected)}`}>
                <header>
                  <div className="rs-peek__bar">
                    <span className="rs-kind"><Icon name="edit" size={14} />{selected.record_id ? <>将成为 <Link className="text-link" to={`/records/${selected.record_id}`} title={selected.record_id}>已有记录</Link> 的新修订</> : '将发布为新记录'}</span>
                    <span className="hf-spring" />
                    <Button
                      size="sm"
                      variant="ghost"
                      data-discard-draft-id={selected.draft_id}
                      onClick={() => setConfirmDraftId(selected.draft_id)}
                      disabled={discarding === selected.draft_id}
                    >
                      {discarding === selected.draft_id ? '正在丢弃…' : '丢弃'}
                    </Button>
                    <Link className="btn sm secondary" to={draftEditorPath(selected)}>继续编辑<Icon name="arrowRight" size={13} /></Link>
                  </div>
                  <h2>{draftTitle(selected)}</h2>
                </header>
                <BodyPreview markdown={selected.payload.body_markdown} />
                <footer>
                  {selected.payload.save_reason ? <p className="rs-peek__reason">{selected.payload.save_reason}</p> : null}
                  <div className="rs-life" title={`过期时间 ${fullTime(selected.expires_at)}`}>
                    <span>最后编辑 <Ago value={selected.updated_at} /></span>
                    <Meter value={lifeLeft(selected)} max={1} tone={expiring(selected) ? 'alert' : undefined} />
                    <span>{expiryLabel(selected)}</span>
                  </div>
                </footer>
              </article>
            </div>
          </div>
        ) : null}
      </section>

      <Modal
        open={confirmDraft !== null}
        onClose={() => setConfirmDraftId(null)}
        title="确认丢弃草稿"
        dialogRole="alertdialog"
        size="sm"
        persistent={discarding !== null}
        footer={(
          <>
            <Button variant="ghost" disabled={discarding !== null} onClick={() => setConfirmDraftId(null)}>取消</Button>
            <Button
              variant="danger"
              disabled={discarding !== null}
              onClick={() => {
                if (!confirmDraft) return
                pendingFocusRef.current = { target: 'results' }
                setConfirmDraftId(null)
                discard(confirmDraft)
              }}
            >
              确认丢弃
            </Button>
          </>
        )}
      >
        <p className="rs-confirm">
          丢弃草稿“{confirmDraft ? draftTitle(confirmDraft) : ''}”后无法恢复。
        </p>
      </Modal>
    </div>
  )
}
