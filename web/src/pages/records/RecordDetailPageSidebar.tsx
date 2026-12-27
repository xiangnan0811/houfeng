import { useEffect, useRef, useState, type FormEvent } from 'react'
import { Link, useLocation } from 'react-router-dom'

import { Button, Input, Modal, SegmentedControl, Select } from '../../components/atoms'
import { RecordCollaborationState } from '../../components/RecordCollaborationState'
import type { RecordActionCreateValues, RecordActionUpdateValues } from '../../components/RecordActionPanel'
import type { RecordCollaborationMemberOption } from '../../components/RecordRevisionCollaborationControls'
import { getAttachmentContent } from '../../lib/recordsApi'
import type {
  AttachmentMetadata,
  RecordAction,
  RecordFollowerPreference,
  RecordRevision,
  RecordWatch,
} from '../../lib/types'
import { attachmentPreviewKind, attachmentSummary, safeDownloadFilename } from './attachments/attachmentFiles'
import type { RecordMaterialItem } from './editor/RecordMaterialDrawer'
import { formatFullStamp, formatShortStamp, resolveAuthorLabel, type EvidenceMiniInfo } from './recordDetailPresentation'
import { useDisplayClock } from './hooks/useDisplayClock'
import type { RecordCollaboration } from './workspace/useRecordCollaboration'
import { cx, Icon, Menu, Panel, Spark, State } from '../../ui'

const pad2 = (n: number) => String(n).padStart(2, '0')

function toDateTimeLocal(value: string | null): string {
  if (!value) return ''
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return ''
  return `${date.getFullYear()}-${pad2(date.getMonth() + 1)}-${pad2(date.getDate())}T${pad2(date.getHours())}:${pad2(date.getMinutes())}`
}

const WATCH_ITEMS: ReadonlyArray<{ value: RecordFollowerPreference; label: string }> = [
  { value: 'watching', label: '全部更新' },
  { value: 'default', label: '自动' },
  { value: 'muted', label: '静默' },
]

const SOURCE_LABELS: Array<[keyof RecordWatch['sources'], string]> = [
  ['author', '创建人'],
  ['owner', '负责人'],
  ['participant', '参与人'],
  ['comment', '评论参与'],
  ['mention', '被提及'],
  ['action', '行动参与'],
]

function IconAttachmentDownload({ attachment }: { attachment: AttachmentMetadata }) {
  const [loading, setLoading] = useState(false)
  const [err, setErr] = useState(false)
  const unavailable = attachment.state !== 'available'

  async function download() {
    if (unavailable || loading) return
    setLoading(true)
    setErr(false)
    try {
      const controller = new AbortController()
      const blob = await getAttachmentContent(attachment.attachment_id, 'original', controller.signal)
      const url = URL.createObjectURL(blob)
      const a = document.createElement('a')
      a.href = url
      a.download = safeDownloadFilename(attachment.display_name)
      a.rel = 'noopener'
      a.click()
      setTimeout(() => URL.revokeObjectURL(url), 1000)
    } catch {
      setErr(true)
    } finally {
      setLoading(false)
    }
  }

  return (
    <button
      type="button"
      className="btn sm ghost is-icon"
      disabled={unavailable || loading}
      title={err ? '下载失败，请重试' : `下载 ${attachment.display_name}`}
      aria-label={`下载${attachment.display_name}`}
      onClick={() => void download()}
    >
      <Icon name="download" size={14} />
    </button>
  )
}

type SidebarProps = {
  collaboration: RecordCollaboration | null
  members: readonly RecordCollaborationMemberOption[]
  materials: readonly RecordMaterialItem[]
  evidenceMiniById: ReadonlyMap<string, EvidenceMiniInfo>
  onPreview: (item: RecordMaterialItem) => void
}

/** 右栏 300px 粘性侧栏：一个 Panel 分三段（行动项 / 材料 / 关注），段间 1px 分隔。 */
export function RecordDetailPageSidebar({
  collaboration,
  members,
  materials,
  evidenceMiniById,
  onPreview,
}: SidebarProps) {
  const { state: locState } = useLocation()

  return (
    <aside className="rd-aside" aria-label="行动项、材料与关注">
      <Panel flush className="rd-aside__panel">
        {/* 1. Actions Section (top of right rail) */}
        {collaboration ? (
          <ActionsSection
            collaboration={collaboration}
            members={members}
          />
        ) : null}

        {/* 2. Materials (Attachments & System Evidence with 40px mini-trend Spark) */}
        <section className="rd-aside__sec" aria-labelledby="rd-materials-heading">
          <header className="rd-aside__sec-head">
            <h2 id="rd-materials-heading">材料</h2>
            <span className="hf-count">{materials.length}</span>
          </header>
          {materials.length === 0 ? (
            <p className="rd-aside__empty">没有附件或证据</p>
          ) : (
            <ul className="rd-mat-list" aria-label="材料清单">
              {materials.map((item) => {
                const mini = item.kind === 'evidence' ? evidenceMiniById.get(item.id) : undefined
                return (
                  <li key={`${item.kind}:${item.id}`} className={cx('rd-mat-item', !item.available && 'is-stale')}>
                    {item.kind === 'evidence' ? (
                      <div className="rd-mat-ev">
                        {mini && mini.series.length >= 2 ? (
                          <Link
                            to={`/evidence/${encodeURIComponent(item.id)}`}
                            state={locState}
                            className="rd-mat-spark"
                            aria-label={`查看证据 ${item.label}`}
                          >
                            <Spark values={mini.series} tone={mini.tone} height={40} dot={false} />
                            {mini.partial ? <span className="rd-mat-partial">部分覆盖</span> : null}
                          </Link>
                        ) : null}
                        <div className="rd-mat-row">
                          <div className="rd-mat-info">
                            {item.available && !item.pending ? (
                              <Link className="rd-mat-name hf-clip" to={`/evidence/${encodeURIComponent(item.id)}`} state={locState} title={item.label}>
                                {item.label}
                              </Link>
                            ) : (
                              <span className="rd-mat-name hf-clip">{item.label}</span>
                            )}
                            <span className="rd-mat-meta mono">
                              {mini?.windowLabel || (item.pending ? '读取中…' : !item.available ? '引用已失效' : '系统证据')}
                            </span>
                          </div>
                          {item.available && !item.pending ? (
                            <Link
                              className="btn sm ghost is-icon"
                              to={`/evidence/${encodeURIComponent(item.id)}`}
                              state={locState}
                              title="打开证据快照"
                              aria-label={`查看证据 ${item.label}`}
                            >
                              <Icon name="arrowRight" size={14} />
                            </Link>
                          ) : null}
                        </div>
                      </div>
                    ) : (
                      <div className="rd-mat-row">
                        <div className="rd-mat-info">
                          <span className="rd-mat-name hf-clip" title={item.attachment?.display_name ?? item.label}>
                            {item.attachment?.display_name ?? item.label}
                          </span>
                          <span className="rd-mat-meta">
                            {item.attachment
                              ? attachmentSummary(item.attachment)
                              : item.pending
                                ? '读取中…'
                                : '引用已失效'}
                          </span>
                        </div>
                        {item.attachment ? (
                          <div className="rd-mat-icons">
                            {attachmentPreviewKind(item.attachment) ? (
                              <button
                                type="button"
                                className="btn sm ghost is-icon"
                                title={`预览 ${item.attachment.display_name}`}
                                aria-label={`预览${item.attachment.display_name}`}
                                onClick={() => onPreview(item)}
                              >
                                <Icon name="eye" size={14} />
                              </button>
                            ) : null}
                            <IconAttachmentDownload attachment={item.attachment} />
                          </div>
                        ) : null}
                      </div>
                    )}
                  </li>
                )
              })}
            </ul>
          )}
        </section>

        {/* 3. Watch Control */}
        {collaboration ? (
          <WatchSection collaboration={collaboration} />
        ) : null}
      </Panel>
    </aside>
  )
}

function ActionsSection({
  collaboration,
  members,
}: {
  collaboration: RecordCollaboration
  members: readonly RecordCollaborationMemberOption[]
}) {
  const { actionState, actions, busy, createAction, updateAction, transitionAction } = collaboration
  const [composing, setComposing] = useState(false)
  const [editingId, setEditingId] = useState('')
  const [title, setTitle] = useState('')
  const [details, setDetails] = useState('')
  const [assigneeId, setAssigneeId] = useState('')
  const [dueAt, setDueAt] = useState('')
  const [subjectRevId, setSubjectRevId] = useState('')
  const titleRef = useRef<HTMLInputElement>(null)

  const editingAction = actions.find((a) => a.action_id === editingId) ?? null
  const composerOpen = composing || editingAction !== null

  useEffect(() => {
    if (composerOpen) titleRef.current?.focus()
  }, [composerOpen])

  const memberLabel = (id: string) => members.find((m) => m.id === id)?.label ?? id

  function resetComposer() {
    setComposing(false)
    setEditingId('')
    setTitle('')
    setDetails('')
    setAssigneeId('')
    setDueAt('')
    setSubjectRevId('')
  }

  function startEdit(action: RecordAction) {
    setEditingId(action.action_id)
    setComposing(false)
    setTitle(action.title)
    setDetails(action.details)
    setAssigneeId(action.assignee_id)
    setDueAt(toDateTimeLocal(action.due_at))
    setSubjectRevId(action.subject_revision_id)
  }

  function handleSubmit(e: FormEvent) {
    e.preventDefault()
    const cleanTitle = title.trim()
    if (!cleanTitle || busy) return
    const values: RecordActionCreateValues = {
      title: cleanTitle,
      details,
      assignee_id: assigneeId,
      due_at: dueAt ? new Date(dueAt).toISOString() : null,
      subject_revision_id: subjectRevId,
    }
    if (editingAction) {
      updateAction(editingAction, { ...values, version: editingAction.version } as RecordActionUpdateValues)
    } else {
      createAction(values)
    }
    resetComposer()
  }

  const openCount = actions.filter((a) => a.status === 'open').length
  const nowMs = useDisplayClock()

  return (
    <section className="rd-aside__sec" aria-labelledby="rd-actions-heading">
      <header className="rd-aside__sec-head">
        <h2 id="rd-actions-heading">行动项</h2>
        <span className="hf-count">{openCount > 0 ? openCount : actions.length}</span>
        {actionState === 'ready' || actionState === 'empty' ? (
          <button
            type="button"
            className="btn sm ghost is-icon rd-aside__add"
            title="新增行动"
            aria-label="新增行动"
            disabled={busy}
            onClick={() => {
              if (composerOpen) resetComposer()
              else setComposing(true)
            }}
          >
            <Icon name={composerOpen ? 'x' : 'plus'} size={14} />
          </button>
        ) : null}
      </header>

      {actionState === 'loading' || actionState === 'error' || actionState === 'revoked' || actionState === 'deleted' ? (
        <div className="rd-aside__state">
          <RecordCollaborationState state={actionState} loadingTitle="读取行动项…" emptyTitle="暂无行动项" errorTitle="行动项暂不可用" />
        </div>
      ) : (
        <>
          {actions.length === 0 && !composerOpen ? (
            <p className="rd-aside__empty">暂无行动项</p>
          ) : (
            <ol className="rd-act-list">
              {actions.map((action) => {
                const done = action.status === 'completed'
                const cancelled = action.status === 'cancelled'
                const dueMs = action.due_at ? Date.parse(action.due_at) : NaN
                const overdue = action.status === 'open' && Number.isFinite(dueMs) && dueMs < nowMs
                const menuItems = [
                  ...(action.status === 'open'
                    ? [
                        { label: '完成', icon: 'check' as const, onSelect: () => transitionAction(action, 'complete') },
                        { label: '取消行动', icon: 'x' as const, onSelect: () => transitionAction(action, 'cancel') },
                      ]
                    : [{ label: '重开', icon: 'refresh' as const, onSelect: () => transitionAction(action, 'reopen') }]),
                  { label: '编辑', icon: 'edit' as const, onSelect: () => startEdit(action) },
                ]

                return (
                  <li key={action.action_id} className={cx('rd-act-row', (done || cancelled) && 'is-done')}>
                    <button
                      type="button"
                      className={cx('rd-act-check', done && 'is-checked', cancelled && 'is-cancelled')}
                      disabled={busy}
                      aria-label={action.status === 'open' ? `完成“${action.title}”` : `重开“${action.title}”`}
                      onClick={() => transitionAction(action, action.status === 'open' ? 'complete' : 'reopen')}
                    >
                      {done ? <Icon name="check" size={11} /> : cancelled ? <Icon name="minus" size={11} /> : null}
                    </button>

                    <div className="rd-act-body">
                      <span className="rd-act-title">{action.title}</span>
                      {action.details ? <span className="rd-act-details">{action.details}</span> : null}
                      <span className="rd-act-meta">
                        <span>{action.assignee_id ? memberLabel(action.assignee_id) : '未指派'}</span>
                        {action.due_at ? (
                          <span className={cx('mono', overdue && 'is-overdue')} title={formatFullStamp(action.due_at)}>
                            {overdue ? '逾期 ' : '截止 '}{formatShortStamp(action.due_at)}
                          </span>
                        ) : null}
                        {cancelled ? <span>已取消</span> : null}
                      </span>
                    </div>

                    <Menu
                      icon="more"
                      variant="ghost"
                      size="sm"
                      ariaLabel={`操作行动“${action.title}”`}
                      disabled={busy}
                      groups={[{ items: menuItems }]}
                    />
                  </li>
                )
              })}
            </ol>
          )}

          {composerOpen ? (
            <form className="rd-act-form" onSubmit={handleSubmit} aria-label={editingAction ? '编辑行动' : '新增行动'}>
              <Input
                ref={titleRef}
                label="行动标题"
                placeholder="输入待办行动…"
                value={title}
                maxLength={512}
                required
                disabled={busy}
                onChange={(e) => setTitle(e.target.value)}
              />
              <textarea
                className="input rd-act-textarea"
                rows={2}
                placeholder="补充详情（可选）"
                aria-label="行动详情"
                value={details}
                maxLength={4096}
                disabled={busy}
                onChange={(e) => setDetails(e.target.value)}
              />
              <div className="rd-act-form__grid">
                <Select label="负责人" value={assigneeId} disabled={busy} onChange={(e) => setAssigneeId(e.target.value)}>
                  <option value="">暂不指派</option>
                  {members.map((m) => <option key={m.id} value={m.id}>{m.label}</option>)}
                </Select>
                <Input
                  label="截止时间"
                  type="datetime-local"
                  value={dueAt}
                  disabled={busy}
                  onChange={(e) => setDueAt(e.target.value)}
                />
              </div>
              <div className="rd-act-form__btns">
                <Button type="button" variant="ghost" size="sm" disabled={busy} onClick={resetComposer}>取消</Button>
                <Button type="submit" variant="primary" size="sm" disabled={busy || !title.trim()}>
                  {editingAction ? '保存' : '添加'}
                </Button>
              </div>
            </form>
          ) : null}
        </>
      )}
    </section>
  )
}

function WatchSection({ collaboration }: { collaboration: RecordCollaboration }) {
  const { state, watch, busy, setWatchPreference } = collaboration

  if (state !== 'ready' || !watch) {
    return (
      <section className="rd-aside__sec" aria-labelledby="rd-watch-heading">
        <header className="rd-aside__sec-head">
          <h2 id="rd-watch-heading">关注</h2>
        </header>
        <div className="rd-aside__state">
          <RecordCollaborationState state={state === 'ready' ? 'error' : state} loadingTitle="读取关注…" emptyTitle="暂无关注" errorTitle="关注暂不可用" />
        </div>
      </section>
    )
  }

  const activeSources = SOURCE_LABELS.filter(([k]) => watch.sources[k]).map(([, lbl]) => lbl)
  const sourceText = activeSources.length ? activeSources.join('、') : '无自动来源'

  return (
    <section className="rd-aside__sec" aria-labelledby="rd-watch-heading">
      <header className="rd-aside__sec-head">
        <h2 id="rd-watch-heading">关注</h2>
      </header>
      <div className="rd-watch-box" title={`自动来源：${sourceText}`}>
        <SegmentedControl<RecordFollowerPreference>
          label="关注偏好"
          items={WATCH_ITEMS}
          value={watch.preference}
          onChange={(pref) => { if (!busy) setWatchPreference(pref) }}
        />
        <p className="rd-watch-sources">自动来源：{sourceText}</p>
        {watch.preference === 'muted' ? (
          <p className="rd-watch-sources">直接指派、安全提醒与提及仍会送达。</p>
        ) : null}
      </div>
    </section>
  )
}

/** 修订脊线弹层：从身份条“修订 #N”或 Menu“历史修订”打开。 */
export function RecordRevisionSpineModal({
  open,
  recordId,
  currentRevisionId,
  revisions,
  members = [],
  loading,
  error,
  recordHref,
  onClose,
}: {
  open: boolean
  recordId: string
  currentRevisionId: string
  revisions: readonly RecordRevision[]
  members?: readonly RecordCollaborationMemberOption[]
  loading: boolean
  error: string | null
  recordHref: (path: string) => string
  onClose: () => void
}) {
  const location = useLocation()
  const sorted = [...revisions].sort((a, b) => b.revision_no - a.revision_no)
  const memberMap = new Map(members.map((m) => [m.id, m.label]))

  return (
    <Modal open={open} onClose={onClose} title="修订历史" size="md">
      {loading ? (
        <p className="hf-dim" role="status">正在读取修订历史…</p>
      ) : error ? (
        <p className="hf-dim" role="alert">修订历史加载失败：{error}</p>
      ) : sorted.length === 0 ? (
        <p className="hf-dim">暂无历史修订。</p>
      ) : (
        <ol className="rd-rev-modal-list">
          {sorted.map((rev) => {
            const isLatest = rev.revision_id === currentRevisionId
            const targetTo = isLatest
              ? recordHref(`/records/${encodeURIComponent(recordId)}`)
              : recordHref(`/records/${encodeURIComponent(recordId)}/revisions/${encodeURIComponent(rev.revision_id)}`)
            return (
              <li key={rev.revision_id} className="rd-rev-modal-item">
                <Link to={targetTo} state={location.state} className="rd-rev-modal-link" onClick={onClose}>
                  <span className="mono rd-rev-modal-no">#{rev.revision_no}</span>
                  <div className="rd-rev-modal-body">
                    <strong>{rev.save_reason || (isLatest ? '当前最新版本' : '历史修订')}</strong>
                    <span className="hf-dim" title={`${rev.author_id} · ${formatFullStamp(rev.created_at)}`}>
                      {resolveAuthorLabel(rev.author_id, memberMap)} · {formatShortStamp(rev.created_at)}
                    </span>
                  </div>
                  {isLatest ? <State tone="ok" mark="dot">最新</State> : <Icon name="right" size={14} />}
                </Link>
              </li>
            )
          })}
        </ol>
      )}
    </Modal>
  )
}
