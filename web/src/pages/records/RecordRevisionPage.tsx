import { lazy, Suspense, useEffect, useMemo, useState } from 'react'
import { Link, useLocation, useNavigate, useParams, useSearchParams } from 'react-router-dom'
import { diffLines } from 'diff'

import { Button, Input, Modal, SegmentedControl } from '../../components/atoms'
import { capabilityFlagsForSession } from '../../lib/auth-client'
import { useAuth } from '../../lib/auth-context'
import { decodeRenderModelStatusV1 } from '../../lib/documentMarkdown'
import { getEvidenceSnapshot, listRecordRevisions } from '../../lib/recordsApi'
import type { AttachmentMetadata, RecordDraftPayload, RecordRevision } from '../../lib/types'
import { parseSubjectActivityRoute, type SubjectRouteRef } from './activity/activityQueryState'
import { AttachmentPreviewDialog } from './attachments/AttachmentPreview'
import { attachmentPreviewKind } from './attachments/attachmentFiles'
import { AuthorizedAttachmentDownload } from './attachments/AuthorizedAttachmentDownload'
import { useAttachmentMetadata } from './attachments/useAttachmentMetadata'
import { comparisonEntryHref, comparisonSubjectsFromSources } from './compare/comparisonQueryState'
import { RecordMaterialList } from './editor/RecordMaterialList'
import { evidenceKindLabel, presentGeneratedEvidenceTitle } from './evidence/evidencePresentation'
import { useIdLookup } from './hooks/useIdLookup'
import { useRecordDraft } from './hooks/useRecordDraft'
import { differingRecordFields, recordComparablePayload, recordFieldText, type RecordComparableField } from './recordFields'
import { RECORD_TYPE_LABELS } from './recordLabels'
import { BUSINESS_STATUS_LABELS } from './recordWorkspaceModel'
import { impactLevelLabel, subjectLabel } from './workspace/recordPresentation'
import { RecordToolDialogs, type RecordTool } from './workspace/RecordToolDialogs'
import { formatFullStamp, formatShortStamp, resolveAuthorLabel } from './recordDetailPresentation'
import { cx, Icon, Menu, Notice, PageHead, Panel } from '../../ui'
import './RecordDetailPage.css'

const MarkdownPreview = lazy(() =>
  import('./editor/MarkdownPreview').then((m) => ({ default: m.MarkdownPreview })),
)

type RevisionViewMode = 'diff' | 'old'

const VIEW_ITEMS: ReadonlyArray<{ value: RevisionViewMode; label: string }> = [
  { value: 'diff', label: '与当前版本差异' },
  { value: 'old', label: '仅看此旧版' },
]

function loadEvidenceSummary(snapshotId: string, signal: AbortSignal): Promise<{ title: string; kind: string }> {
  return getEvidenceSnapshot(snapshotId, signal).then((s) => ({ title: s.title, kind: s.kind }))
}

function withSubjectReturnQuery(path: string, subjectReturn: SubjectRouteRef | null): string {
  if (!subjectReturn) return path
  const params = new URLSearchParams()
  params.set('return_to', `${subjectReturn.basePath}/${subjectReturn.view}`)
  return `${path}?${params.toString()}`
}

function formatDiffFieldValue(
  payload: RecordDraftPayload,
  field: RecordComparableField,
  authorMap: ReadonlyMap<string, string>,
  subjectNameMap: ReadonlyMap<string, string>,
): string {
  if (field === 'subjects') {
    if (!payload.subjects.length) return '（空）'
    return payload.subjects
      .map((s) => subjectNameMap.get(`${s.kind}:${s.source_id}`) ?? subjectLabel(s))
      .join('、')
  }
  if (field === 'owner_id') {
    return payload.owner_id ? resolveAuthorLabel(payload.owner_id, authorMap) : '（空）'
  }
  if (field === 'participant_ids') {
    return payload.participant_ids.length
      ? payload.participant_ids.map((id) => resolveAuthorLabel(id, authorMap)).join('、')
      : '（空）'
  }
  if (field === 'record_type') {
    return RECORD_TYPE_LABELS[payload.record_type] ?? payload.record_type
  }
  if (field === 'business_status') {
    return payload.business_status ? (BUSINESS_STATUS_LABELS[payload.business_status] ?? payload.business_status) : '（空）'
  }
  if (field === 'impact_level') {
    return payload.impact_level ? impactLevelLabel(payload.impact_level) : '（空）'
  }
  const value = recordFieldText(payload, field)
  if (!value) return '（空）'
  if (/_at$/.test(field) && Number.isFinite(Date.parse(value))) {
    return formatShortStamp(value)
  }
  return value
}

export function RecordRevisionPage() {
  const { recordId, revisionId } = useParams()
  const { user } = useAuth()
  return (
    <RecordRevisionSession
      key={`${user?.user_id ?? ''}:revision:${recordId ?? ''}:${revisionId ?? ''}`}
      recordId={recordId}
      revisionId={revisionId}
    />
  )
}

function RecordRevisionSession({ recordId, revisionId }: { recordId?: string | undefined; revisionId?: string | undefined }) {
  const auth = useAuth()
  const { user } = auth
  const { comparison, portability } = capabilityFlagsForSession(auth)
  const location = useLocation()
  const navigate = useNavigate()
  const [searchParams] = useSearchParams()
  const userId = user?.user_id ?? ''

  const [viewMode, setViewMode] = useState<RevisionViewMode>('diff')
  const [revisions, setRevisions] = useState<RecordRevision[]>([])
  const [restoreOpen, setRestoreOpen] = useState(false)
  const [restoreReason, setRestoreReason] = useState('恢复历史修订')
  const [tool, setTool] = useState<RecordTool>(null)
  const [previewAttachment, setPreviewAttachment] = useState<AttachmentMetadata | null>(null)

  const subjectReturn = useMemo(() => {
    const raw = searchParams.get('return_to')?.trim() ?? ''
    if (!raw.startsWith('/') || raw.startsWith('//') || raw.includes('?') || raw.includes('#') || raw.includes('\\')) {
      return null
    }
    return parseSubjectActivityRoute(raw)
  }, [searchParams])

  const { state, commands } = useRecordDraft({
    mode: 'revision',
    userId,
    loadEnabled: true,
    ...(recordId ? { recordId } : {}),
    ...(revisionId ? { revisionId } : {}),
  })

  // Redirect back to record detail once restored
  useEffect(() => {
    if (state.restoredToRecordId) {
      navigate(withSubjectReturnQuery(`/records/${encodeURIComponent(state.restoredToRecordId)}`, subjectReturn), {
        replace: true,
        state: location.state,
      })
    }
  }, [state.restoredToRecordId, navigate, subjectReturn, location.state])

  // Load full revision history for the horizontal top spine
  useEffect(() => {
    if (!recordId) return
    let active = true
    listRecordRevisions(recordId, { limit: 50 })
      .then((res) => {
        if (active) setRevisions(res.items)
      })
      .catch(() => {})
    return () => {
      active = false
    }
  }, [recordId])

  const evidenceIds = useMemo(
    () => [...(state.revision?.evidence_snapshot_ids ?? [])],
    [state.revision?.evidence_snapshot_ids],
  )
  const evidenceSummaries = useIdLookup(evidenceIds, loadEvidenceSummary)
  const attachmentIds = useMemo(() => [...(state.revision?.attachment_ids ?? [])], [state.revision?.attachment_ids])
  const attachmentMetadata = useAttachmentMetadata(attachmentIds)

  const recordHref = (path: string) => withSubjectReturnQuery(path, subjectReturn)

  const orderedRevisions = useMemo(() => {
    const map = new Map<string, RecordRevision>()
    for (const r of revisions) map.set(r.revision_id, r)
    if (state.revision) map.set(state.revision.revision_id, state.revision)
    if (state.record?.current) map.set(state.record.current.revision_id, state.record.current)
    return [...map.values()].sort((a, b) => a.revision_no - b.revision_no)
  }, [revisions, state.revision, state.record])

  const authorMap = useMemo(() => {
    const map = new Map<string, string>()
    if (user?.user_id) {
      map.set(user.user_id, user.display_name || user.username || user.user_id)
    }
    for (const item of orderedRevisions) {
      for (const p of item.participants ?? []) {
        if (p.participant_id && p.display_name) map.set(p.participant_id, p.display_name)
      }
    }
    return map
  }, [user, orderedRevisions])

  const subjectNameMap = useMemo(() => {
    const map = new Map<string, string>()
    for (const item of orderedRevisions) {
      for (const s of item.subjects ?? []) {
        const label = subjectLabel(s)
        if (label) map.set(`${s.kind}:${s.source_id}`, label)
      }
    }
    return map
  }, [orderedRevisions])

  const currentRevision = state.record?.current
  const diffModel = useMemo(() => {
    if (!state.revision || !currentRevision) return null
    const oldPayload = recordComparablePayload(state.revision)
    const curPayload = recordComparablePayload(currentRevision)
    const changed = differingRecordFields(oldPayload, curPayload)
    const metaFields = changed.filter((f) => f.field !== 'body_markdown')
    const bodyParts = diffLines(oldPayload.body_markdown, curPayload.body_markdown)
    const added = bodyParts.reduce((sum, p) => sum + (p.added ? p.count ?? 0 : 0), 0)
    const removed = bodyParts.reduce((sum, p) => sum + (p.removed ? p.count ?? 0 : 0), 0)
    return { oldPayload, curPayload, metaFields, bodyParts, added, removed }
  }, [state.revision, currentRevision])

  if (state.status === 'loading') {
    return (
      <div className="hf-page rd-page">
        <PageHead title="历史修订" />
        <Panel><div className="rd-state-row" role="status">正在读取历史修订…</div></Panel>
      </div>
    )
  }

  if (state.status === 'empty' || state.status === 'revoked') {
    return (
      <div className="hf-page rd-page">
        <PageHead title="历史修订" />
        <Panel>
          <div className="rd-state-row" role="status">
            <span>{state.status === 'revoked' ? '记录访问已撤销。' : '修订不存在。'}</span>
            <Link className="btn sm secondary" to="/records">返回运维记录</Link>
          </div>
        </Panel>
      </div>
    )
  }

  if (state.status === 'error' || !state.revision || !state.record) {
    return (
      <div className="hf-page rd-page">
        <PageHead title="历史修订" />
        <Panel>
          <div className="rd-state-row" role="alert">
            <span>修订读取失败：{state.message || '未知错误'}</span>
            {recordId ? <Link className="btn sm secondary" to={recordHref(`/records/${encodeURIComponent(recordId)}`)}>当前版本</Link> : null}
          </div>
        </Panel>
      </div>
    )
  }

  const rev = state.revision
  const record = state.record
  const isLatest = rev.revision_id === record.current_revision_id
  const canRestore = !isLatest && record.lifecycle === 'active' && record.capabilities.update
  const previewModel = rev.render_model
  const previewModelStatus = decodeRenderModelStatusV1(rev.render_model_status)
  const references = evidenceIds.map((id) => {
    const entry = evidenceSummaries.get(id)
    const s = entry?.status === 'ready' ? entry.metadata : undefined
    return {
      kind: 'evidence' as const,
      id,
      label: s ? `${evidenceKindLabel(s.kind)} · ${presentGeneratedEvidenceTitle(s.title)}` : '证据',
      available: entry?.status !== 'unavailable',
      pending: !entry || entry.status === 'loading',
    }
  })

  return (
    <div className="hf-page rd-page">
      <PageHead
        title={rev.title || record.current.title || '历史修订'}
        meta={
          <>
            <span className="mono">修订 #{rev.revision_no}</span>
            <span className="hf-dim" title={formatFullStamp(rev.created_at)}>
              {isLatest ? '最新版本' : '历史查看'} · {formatShortStamp(rev.created_at)}
            </span>
          </>
        }
        actions={
          <>
            {canRestore ? (
              <Button variant="primary" size="md" disabled={state.publishing} onClick={() => setRestoreOpen(true)}>
                恢复为新修订
              </Button>
            ) : null}
            {recordId ? (
              <Link className="btn md secondary" to={recordHref(`/records/${encodeURIComponent(recordId)}`)} state={location.state}>
                当前版本
              </Link>
            ) : null}
            <Menu
              icon="more"
              ariaLabel="更多修订操作"
              variant="secondary"
              groups={[
                {
                  items: [
                    ...(comparison && recordId && revisionId
                      ? [{
                          label: '横向比较',
                          icon: 'compare' as const,
                          to: comparisonEntryHref({
                            subjects: comparisonSubjectsFromSources(state.payload.subjects),
                            items: [{ record_id: recordId, revision_id: revisionId }],
                          }),
                          state: location.state,
                        }]
                      : []),
                    ...(portability && recordId ? [{ label: '导出此修订', icon: 'download' as const, onSelect: () => setTool('export') }] : []),
                    ...(portability ? [{ label: '导入记录', icon: 'upload' as const, onSelect: () => setTool('import') }] : []),
                  ],
                },
              ]}
            />
          </>
        }
      />

      {state.message ? <Notice tone="alert">{state.message}</Notice> : null}

      {/* Top Horizontal Revision Spine: #1 —— #2 (当前查看) —— #3 最新 */}
      <Panel className="rd-rev-spine-panel" aria-label="修订历史脊线">
        <ol className="rd-rev-spine">
          {orderedRevisions.map((item, idx) => {
            const viewing = item.revision_id === rev.revision_id
            const latest = item.revision_id === record.current_revision_id
            const to = latest && recordId
              ? recordHref(`/records/${encodeURIComponent(recordId)}`)
              : recordId
                ? recordHref(`/records/${encodeURIComponent(recordId)}/revisions/${encodeURIComponent(item.revision_id)}`)
                : '#'
            return (
              <li key={item.revision_id} className={cx('rd-rev-step', viewing && 'is-viewing', latest && 'is-latest')}>
                {idx > 0 ? <span className="rd-rev-step__line" aria-hidden="true" /> : null}
                <Link
                  to={to}
                  state={location.state}
                  className="rd-rev-step__node"
                  aria-current={viewing ? 'step' : undefined}
                  title={`修订 #${item.revision_no} · ${item.author_id} · ${formatFullStamp(item.created_at)}${item.save_reason ? ` · ${item.save_reason}` : ''}`}
                >
                  <i className="rd-rev-step__dot" />
                  <span className="rd-rev-step__label">
                    <strong className="mono">#{item.revision_no}</strong>
                    {viewing ? <em className="rd-rev-step__tag">当前查看</em> : latest ? <em className="rd-rev-step__tag is-latest">最新</em> : null}
                  </span>
                  <span className="rd-rev-step__meta">
                    <span className="mono">{formatShortStamp(item.created_at)}</span>
                    {' · '}
                    <span>{resolveAuthorLabel(item.author_id, authorMap)}</span>
                  </span>
                </Link>
              </li>
            )
          })}
        </ol>
      </Panel>

      {/* Main 680px centered body: Diff (default) or Old Revision Only */}
      <div className="rd-rev-content">
        <div className="rd-rev-toolbar">
          <SegmentedControl<RevisionViewMode>
            label="修订查看模式"
            items={VIEW_ITEMS}
            value={viewMode}
            onChange={setViewMode}
          />
          {diffModel && viewMode === 'diff' ? (
            <span className="rd-rev-stats mono">
              {diffModel.metaFields.length > 0 ? `${diffModel.metaFields.length} 项字段变更 · ` : ''}
              <span className="is-add">+{diffModel.added}</span>
              {' / '}
              <span className="is-rem">−{diffModel.removed}</span> 行
            </span>
          ) : null}
        </div>

        {/* Field Diffs table above body */}
        {viewMode === 'diff' && diffModel ? (
          diffModel.metaFields.length > 0 ? (
            <div className="rd-field-diffs" aria-label="字段差异">
              {diffModel.metaFields.map(({ field, label }) => (
                <div key={field} className="rd-field-diff-row">
                  <span className="rd-field-diff__key">{label}</span>
                  <span className="rd-field-diff__vals">
                    <del className="rd-field-diff__old">{formatDiffFieldValue(diffModel.oldPayload, field, authorMap, subjectNameMap)}</del>
                    <Icon name="arrowRight" size={12} className="hf-dim" />
                    <ins className="rd-field-diff__new">{formatDiffFieldValue(diffModel.curPayload, field, authorMap, subjectNameMap)}</ins>
                  </span>
                </div>
              ))}
            </div>
          ) : null
        ) : null}

        {/* Diff body vs Old revision preview */}
        {viewMode === 'diff' && diffModel ? (
          isLatest ? (
            <p className="hf-dim">当前查看的已是最新修订，无差异。</p>
          ) : (
            <div className="rd-body-diff" role="region" aria-label="正文差异对比">
              {diffModel.bodyParts.map((part, idx) => {
                const lines = part.value.replace(/\n$/, '').split('\n')
                const kind = part.added ? 'add' : part.removed ? 'remove' : 'same'
                return lines.map((line, lIdx) => (
                  <div key={`${idx}-${lIdx}`} className={cx('rd-diff-line', `is-${kind}`)} data-diff={kind}>
                    <span className="rd-diff-gutter mono" aria-hidden="true">
                      {kind === 'add' ? '+' : kind === 'remove' ? '−' : ' '}
                    </span>
                    <span className="rd-diff-text mono">{line || ' '}</span>
                  </div>
                ))
              })}
            </div>
          )
        ) : (
          <article className="rd-prose" aria-label="历史修订正文">
            <Suspense fallback={<p className="hf-dim">正在加载正文…</p>}>
              <MarkdownPreview
                source={state.payload.body_markdown}
                model={previewModel}
                modelStatus={previewModelStatus}
                references={references}
              />
            </Suspense>
          </article>
        )}
      </div>

      {(attachmentIds.length > 0 || references.length > 0) ? (
        <Panel aria-label="历史修订材料">
          <h2>材料</h2>
          <RecordMaterialList
            items={[
              ...attachmentIds.map((id) => {
                const entry = attachmentMetadata.get(id)
                const attachment = entry?.status === 'ready' ? entry.metadata : undefined
                return { kind: 'attachment' as const, id, label: attachment?.display_name ?? '附件', available: entry?.status !== 'unavailable', pending: !entry || entry.status === 'loading', ...(attachment ? { attachment } : {}) }
              }),
              ...references,
            ]}
            renderActions={(item) => item.attachment ? (
              <>
                {attachmentPreviewKind(item.attachment) ? <button type="button" className="text-link" onClick={() => setPreviewAttachment(item.attachment!)}>预览</button> : null}
                <AuthorizedAttachmentDownload attachment={item.attachment} />
              </>
            ) : null}
          />
        </Panel>
      ) : null}
      <AttachmentPreviewDialog attachment={previewAttachment} onClose={() => setPreviewAttachment(null)} />

      {/* Restore Revision Small Modal */}
      <Modal
        open={restoreOpen}
        onClose={() => { if (!state.publishing) setRestoreOpen(false) }}
        title={`恢复修订 #${rev.revision_no} 为新修订`}
        size="sm"
        persistent={state.publishing}
        footer={
          <>
            <Button variant="secondary" disabled={state.publishing} onClick={() => setRestoreOpen(false)}>
              取消
            </Button>
            <Button
              variant="primary"
              disabled={state.publishing || !restoreReason.trim()}
              onClick={() => void commands.restore(restoreReason)}
            >
              {state.publishing ? '恢复中…' : '确认恢复'}
            </Button>
          </>
        }
      >
        <div className="rd-restore-modal">
          <p className="hf-sub">
            将以修订 #{rev.revision_no} 的正文和字段生成一条新的修订，不会覆盖或删除现有修订历史。
          </p>
          <Input
            label="恢复原因"
            value={restoreReason}
            disabled={state.publishing}
            onChange={(e) => setRestoreReason(e.target.value)}
          />
        </div>
      </Modal>

      <RecordToolDialogs
        tool={tool}
        recordId={recordId}
        revisionId={revisionId}
        snapshotIds={evidenceIds}
        onClose={() => setTool(null)}
      />
    </div>
  )
}
