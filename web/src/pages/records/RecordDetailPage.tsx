import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { Link, useLocation, useNavigate, useParams, useSearchParams } from 'react-router-dom'

import { ActionConfirmationModal } from '../../components/ActionConfirmationModal'
import { Button } from '../../components/atoms'
import { capabilityFlagsForSession, managementAccessForSession, permanentDeleteSupportedForSession } from '../../lib/auth-client'
import { useAuth } from '../../lib/auth-context'
import { decodeDocumentRenderModelV1, decodeRenderModelStatusV1 } from '../../lib/documentMarkdown'
import { getEvidenceSnapshot, listRecordRevisions } from '../../lib/recordsApi'
import type { RecordRevision, RecordSubject, RecordSubjectReference } from '../../lib/types'
import { returnVPSIdFromNavigationState, withReturnVPSQuery } from '../monitoring-detail/monitoringDetailHelpers'
import { parseSubjectActivityRoute, type SubjectRouteRef } from './activity/activityQueryState'
import { AttachmentPreviewDialog } from './attachments/AttachmentPreview'
import { useAttachmentMetadata } from './attachments/useAttachmentMetadata'
import { comparisonEntryHref, comparisonSubjectsFromSources } from './compare/comparisonQueryState'
import type { RecordMaterialItem } from './editor/RecordMaterialDrawer'
import { evidenceKindLabel, presentGeneratedEvidenceTitle } from './evidence/evidencePresentation'
import { useIdLookup } from './hooks/useIdLookup'
import { availableLifecycleActions, useRecordDraft } from './hooks/useRecordDraft'
import { RECORD_LIFECYCLE_LABELS, RECORD_TYPE_LABELS } from './recordLabels'
import { BUSINESS_STATUS_LABELS } from './recordWorkspaceModel'
import { RecordPermanentDeletionDialog } from './trash/RecordPermanentDeletionDialog'
import { RecordTrashRetentionSection } from './trash/RecordTrashRetentionSection'
import { recordTrashReturnFromState } from './trash/recordTrashRoutes'
import { RecordToolDialogs, type RecordTool } from './workspace/RecordToolDialogs'
import { displaySubject, impactLevelLabel, impactTone, statusGroupTone, subjectLabel } from './workspace/recordPresentation'
import { useRecordCollaboration } from './workspace/useRecordCollaboration'
import { extractEvidenceMini, formatFullStamp, formatRelativeTime, formatShortStamp, type EvidenceMiniInfo } from './recordDetailPresentation'
import { RecordDetailPageSidebar, RecordRevisionSpineModal } from './RecordDetailPageSidebar'
import { RecordDetailPageComments } from './RecordDetailPageComments'
import { cx, Menu, Notice, PageHead, Panel, State, type MenuGroup, type Tone } from '../../ui'
import './RecordDetailPage.css'

const MarkdownPreview = lazy(() =>
  import('./editor/MarkdownPreview').then((m) => ({ default: m.MarkdownPreview })),
)

const LIFECYCLE_COPY = {
  archive: {
    title: '归档记录',
    current: RECORD_LIFECYCLE_LABELS.active,
    result: RECORD_LIFECYCLE_LABELS.archived,
    impact: '记录转为只读，不再提供编辑、行动与评论；可在记录列表「已归档」找到。',
    unchanged: '正文、修订历史、证据与附件保持不变，当前链接仍可打开。',
    confirmLabel: '确认归档',
  },
  restore: {
    title: '取消归档',
    current: RECORD_LIFECYCLE_LABELS.archived,
    result: RECORD_LIFECYCLE_LABELS.active,
    impact: '记录回到在用状态，可继续编辑并处理行动与评论。',
    unchanged: '正文、修订历史、证据与附件保持不变，当前链接仍可打开。',
    confirmLabel: '确认取消归档',
  },
  trash: {
    title: '移入回收站',
    current: RECORD_LIFECYCLE_LABELS.active,
    result: RECORD_LIFECYCLE_LABELS.trashed,
    impact: '记录转为只读，不再提供编辑、行动与评论；可在回收站审阅或恢复。',
    unchanged: '正文、修订历史、证据与附件保持不变，当前链接仍可打开。',
    confirmLabel: '确认移入回收站',
  },
  restore_from_trash: {
    title: '从回收站恢复',
    current: RECORD_LIFECYCLE_LABELS.trashed,
    result: RECORD_LIFECYCLE_LABELS.active,
    impact: '记录回到在用状态，可继续编辑并处理行动与评论。',
    unchanged: '正文、修订历史、证据与附件保持不变，当前链接仍可打开。',
    confirmLabel: '确认恢复',
  },
} as const

function loadEvidenceMini(snapshotId: string, signal: AbortSignal): Promise<EvidenceMiniInfo> {
  return getEvidenceSnapshot(snapshotId, signal).then(extractEvidenceMini)
}

function withSubjectReturnQuery(path: string, subjectReturn: SubjectRouteRef | null): string {
  if (!subjectReturn) return path
  const params = new URLSearchParams()
  params.set('return_to', `${subjectReturn.basePath}/${subjectReturn.view}`)
  return `${path}?${params.toString()}`
}

function subjectHref(subject: RecordSubjectReference | RecordSubject | undefined): string | null {
  if (!subject || !subject.source_id) return null
  if (subject.kind === 'vps') return `/vps/${encodeURIComponent(subject.source_id)}`
  if (subject.kind === 'monitoring_instance') return `/monitoring/${encodeURIComponent(subject.source_id)}`
  if (subject.kind === 'target') return `/targets/${encodeURIComponent(subject.source_id)}`
  return null
}

function extractHeadings(model: unknown, source: string): Array<{ level: number; text: string }> {
  if (model !== undefined) {
    try {
      return decodeDocumentRenderModelV1(model).nodes.flatMap((node) => {
        if (node.type !== 'heading') return []
        const text = node.children.map((c) => ('text' in c ? c.text : '')).join('').trim()
        return text ? [{ level: node.level, text }] : []
      })
    } catch {
      // fall through
    }
  }
  let fence = ''
  return source.split(/\r\n|\r|\n/u).flatMap((line) => {
    if (fence) {
      const closing = /^ {0,3}(`{3,}|~{3,})[ \t]*$/u.exec(line)?.[1]
      if (closing && closing[0] === fence[0] && closing.length >= fence.length) fence = ''
      return []
    }
    const opening = /^ {0,3}(`{3,}|~{3,})/u.exec(line)?.[1]
    if (opening) {
      fence = opening
      return []
    }
    const m = /^(#{1,6})[ \t]+(.+)$/u.exec(line)
    return m?.[1] && m[2] ? [{ level: m[1].length, text: m[2].trim() }] : []
  })
}

function mapTone(badgeTone: string): Tone {
  if (badgeTone === 'critical') return 'critical'
  if (badgeTone === 'alert') return 'alert'
  if (badgeTone === 'notice') return 'notice'
  if (badgeTone === 'normal') return 'ok'
  if (badgeTone === 'maintenance') return 'maintenance'
  return 'idle'
}

export function RecordDetailPage() {
  const { recordId } = useParams()
  const { user } = useAuth()
  return (
    <RecordDetailSession
      key={`${user?.user_id ?? ''}:read:${recordId ?? ''}`}
      recordId={recordId}
    />
  )
}

function RecordDetailSession({ recordId }: { recordId?: string | undefined }) {
  const auth = useAuth()
  const { user } = auth
  const { comparison, portability } = capabilityFlagsForSession(auth)
  const canManageTrash = managementAccessForSession(auth)
  const permanentDeleteSupported = permanentDeleteSupportedForSession(auth)
  const location = useLocation()
  const navigate = useNavigate()
  const [searchParams] = useSearchParams()
  const userId = user?.user_id ?? ''

  const [tool, setTool] = useState<RecordTool>(null)
  const [previewing, setPreviewing] = useState<RecordMaterialItem | null>(null)
  const [permanentDeleteOpen, setPermanentDeleteOpen] = useState(false)
  const [revModalOpen, setRevModalOpen] = useState(false)
  const [revisions, setRevisions] = useState<RecordRevision[]>([])
  const [revLoading, setRevLoading] = useState(false)
  const [revError, setRevError] = useState<string | null>(null)
  const [activeHeadingIdx, setActiveHeadingIdx] = useState(0)

  const proseRef = useRef<HTMLElement>(null)
  const lifecycleStatusRef = useRef<HTMLParagraphElement>(null)
  const lifecycleMessageRef = useRef<HTMLParagraphElement>(null)
  const recheckRef = useRef<HTMLButtonElement>(null)
  const accessRef = useRef<HTMLDivElement>(null)
  const menuRef = useRef<HTMLDivElement>(null)
  const previousLifecycleRef = useRef('idle')

  const subjectReturn = useMemo(() => {
    const raw = searchParams.get('return_to')?.trim() ?? ''
    if (!raw.startsWith('/') || raw.startsWith('//') || raw.includes('?') || raw.includes('#') || raw.includes('\\')) {
      return null
    }
    return parseSubjectActivityRoute(raw)
  }, [searchParams])

  const onSecurityClose = useCallback(() => {
    setPreviewing(null)
    setTool(null)
    setRevModalOpen(false)
  }, [])

  const { state, commands } = useRecordDraft({
    mode: 'read',
    userId,
    onSecurityClose,
    loadEnabled: true,
    ...(recordId ? { recordId } : {}),
  })

  const lifecycle = state.lifecycle
  const lifecycleUnsettled = Boolean(lifecycle && (lifecycle.hidden || lifecycle.phase === 'recheck' || lifecycle.phase === 'rechecking'))
  useEffect(() => {
    const previous = previousLifecycleRef.current
    const current = state.status === 'revoked' ? 'revoked' : lifecycle ? `${lifecycle.hidden ? 'hidden-' : ''}${lifecycle.phase}` : 'idle'
    previousLifecycleRef.current = current
    if (previous === current) return
    if (current === 'submitting') lifecycleStatusRef.current?.focus()
    else if (current === 'revoked' && previous !== 'idle') accessRef.current?.focus()
    else if (current.endsWith('recheck')) recheckRef.current?.focus()
    else if (current === 'confirming' && (previous.endsWith('submitting') || previous.endsWith('rechecking'))) lifecycleMessageRef.current?.focus()
    else if (current === 'idle' && previous !== 'idle' && (!document.activeElement || document.activeElement === document.body || !document.activeElement.isConnected)) menuRef.current?.querySelector('button')?.focus()
  }, [lifecycle, state.status])
  const hasCollaboration = Boolean(recordId) && state.record?.lifecycle === 'active' && !lifecycleUnsettled
  const collaboration = useRecordCollaboration(hasCollaboration ? recordId : undefined, 'read')

  const attachmentMetadata = useAttachmentMetadata(state.payload.attachment_ids)
  const recordEvidenceIds = state.record?.current.evidence_snapshot_ids
  const recordParticipants = state.record?.current.participants
  const evidenceIds = useMemo(() => [...(recordEvidenceIds ?? [])], [recordEvidenceIds])
  const evidenceSummaries = useIdLookup(evidenceIds, loadEvidenceMini)

  const evidenceMiniById = useMemo(() => {
    const map = new Map<string, EvidenceMiniInfo>()
    for (const id of evidenceIds) {
      const entry = evidenceSummaries.get(id)
      if (entry?.status === 'ready') map.set(id, entry.metadata)
    }
    return map
  }, [evidenceIds, evidenceSummaries])

  const materials: RecordMaterialItem[] = useMemo(() => [
    ...state.payload.attachment_ids.map((id): RecordMaterialItem => {
      const entry = attachmentMetadata.get(id)
      const metadata = entry?.status === 'ready' ? entry.metadata : undefined
      return {
        kind: 'attachment',
        id,
        label: metadata?.display_name ?? '附件',
        available: metadata?.state === 'available',
        pending: !entry || entry.status === 'loading',
        ...(metadata ? { attachment: metadata } : {}),
      }
    }),
    ...evidenceIds.map((id): RecordMaterialItem => {
      const entry = evidenceSummaries.get(id)
      const summary = entry?.status === 'ready' ? entry.metadata : undefined
      return {
        kind: 'evidence',
        id,
        label: summary ? `${evidenceKindLabel(summary.kind)} · ${presentGeneratedEvidenceTitle(summary.title)}` : '证据',
        available: entry?.status !== 'unavailable',
        pending: !entry || entry.status === 'loading',
      }
    }),
  ], [state.payload.attachment_ids, attachmentMetadata, evidenceIds, evidenceSummaries])

  const members = useMemo(() => {
    const map = new Map<string, string>()
    const put = (id: string, label: string) => {
      if (!id) return
      const cur = map.get(id)
      if (!cur || cur === id) map.set(id, label || id)
    }
    if (user) put(user.user_id, user.display_name || user.username || user.user_id)
    for (const p of recordParticipants ?? []) {
      put(p.participant_id, p.display_name || p.participant_id)
    }
    return [...map.entries()].map(([id, label]) => ({ id, label }))
  }, [user, recordParticipants])

  const previewModel = state.revision?.render_model
  const previewModelStatus = decodeRenderModelStatusV1(state.revision?.render_model_status)
  const headings = useMemo(
    () => extractHeadings(previewModel, state.payload.body_markdown),
    [previewModel, state.payload.body_markdown],
  )
  const showOutline = headings.length >= 3

  // Load revision list when revision modal opens
  function openRevisionModal() {
    setRevModalOpen(true)
    if (!recordId) return
    setRevLoading(true)
    setRevError(null)
    listRecordRevisions(recordId, { limit: 50 })
      .then((res) => {
        setRevisions(res.items)
        setRevLoading(false)
      })
      .catch((err: unknown) => {
        setRevError(err instanceof Error ? err.message : '加载修订历史失败')
        setRevLoading(false)
      })
  }

  // Scroll-spy for left sticky outline (when >= 3 headings)
  useEffect(() => {
    if (!showOutline) return
    const scroller = document.querySelector('.hf-scroll')
    if (!scroller) return
    const updateActive = () => {
      const nodes = proseRef.current?.querySelectorAll('h1, h2, h3, h4, h5, h6')
      if (!nodes?.length) return
      const topLine = scroller.getBoundingClientRect().top + 88
      let current = 0
      nodes.forEach((el, idx) => {
        if (el.getBoundingClientRect().top <= topLine) current = idx
      })
      setActiveHeadingIdx(current)
    }
    updateActive()
    scroller.addEventListener('scroll', updateActive, { passive: true })
    return () => scroller.removeEventListener('scroll', updateActive)
  }, [showOutline, state.status, state.payload.body_markdown])

  function jumpToHeading(idx: number) {
    const nodes = proseRef.current?.querySelectorAll('h1, h2, h3, h4, h5, h6')
    const target = nodes?.[idx]
    if (target) {
      target.scrollIntoView({ behavior: 'smooth', block: 'start' })
      setActiveHeadingIdx(idx)
    }
  }

  // Permanent deletion dialog stays sibling outside main content tree so cleanup never unmounts it
  const deletionDialog = permanentDeleteOpen && recordId ? (
    <RecordPermanentDeletionDialog
      recordId={recordId}
      recordTitle={state.record?.current.title ?? ''}
      canManageTrash={canManageTrash}
      contentCleared={state.status === 'empty' || state.status === 'revoked'}
      onClose={() => setPermanentDeleteOpen(false)}
    />
  ) : null
  const withDeletionDialog = (content: ReactNode) => <>{content}{deletionDialog}</>

  const recordHref = (path: string) => withSubjectReturnQuery(path, subjectReturn)
  const trashReturn = recordTrashReturnFromState(location.state)

  if (state.status === 'empty') {
    return withDeletionDialog(
      <div className="hf-page rd-page">
        <PageHead title="运维记录" />
        <Panel>
          <div className="rd-state-row" role="status">
            <span>记录不存在或不可访问。</span>
            <Link className="btn sm secondary" to="/records">返回运维记录</Link>
          </div>
        </Panel>
      </div>,
    )
  }

  if (state.status === 'revoked') {
    return withDeletionDialog(
      <div className="hf-page rd-page">
        <PageHead title="运维记录" />
        <Panel>
          <div className="rd-state-row" role="status" tabIndex={-1} ref={accessRef}>
            <span>记录访问已撤销，当前内容已收起。</span>
            <Link className="btn sm secondary" to="/records">返回运维记录</Link>
          </div>
        </Panel>
      </div>,
    )
  }

  if (state.status === 'error') {
    return withDeletionDialog(
      <div className="hf-page rd-page">
        <PageHead title="运维记录" />
        <Panel>
          <div className="rd-state-row" role="alert">
            <span>记录读取失败：{state.message}</span>
            <Button variant="secondary" size="sm" onClick={() => navigate(0)}>重试</Button>
          </div>
        </Panel>
      </div>,
    )
  }

  if (lifecycle?.hidden && lifecycle.phase === 'recheck') {
    return withDeletionDialog(
      <div className="hf-page rd-page">
        <PageHead title="运维记录" />
        <Panel>
          <div className="rd-state-row" role="alert">
            <span>记录访问待确认：{lifecycle.message}</span>
            <Button ref={recheckRef} variant="secondary" size="sm" onClick={commands.recheckLifecycle}>重查状态</Button>
          </div>
        </Panel>
      </div>,
    )
  }

  if (state.status === 'loading') {
    return withDeletionDialog(
      <div className="hf-page rd-page">
        <PageHead title="运维记录" />
        <Panel>
          <div className="rd-state-row" role="status">正在读取运维记录…</div>
        </Panel>
      </div>,
    )
  }

  const record = state.record
  const current = record?.current
  const payload = state.payload
  const title = payload.title || '未命名记录'
  const typeLabel = RECORD_TYPE_LABELS[payload.record_type] ?? payload.record_type
  const businessStatus = payload.business_status ? BUSINESS_STATUS_LABELS[payload.business_status] : ''
  const statusText = [typeLabel, businessStatus].filter(Boolean).join(' · ')
  const statusTone = mapTone(statusGroupTone(current?.status_group))
  const impTone = payload.impact_level ? impactTone(payload.impact_level) : 'neutral'
  const impHigh = impTone === 'alert' || impTone === 'critical'
  const subject = displaySubject(current, payload)
  const subHref = subjectHref(subject)
  const ownerLabel = payload.owner_id
    ? (members.find((m) => m.id === payload.owner_id)?.label ?? payload.owner_id)
    : ''

  const currentActions = Boolean(recordId) && !lifecycleUnsettled
  const lifecycleActions = currentActions ? availableLifecycleActions(record) : []
  const canEdit = currentActions && record?.lifecycle === 'active' && record.capabilities.update
  const canPermanentDelete = currentActions && record?.capabilities.permanent_delete === true
    && (record.lifecycle === 'active' || record.lifecycle === 'trashed')

  const menuGroups: MenuGroup[] = [
    ...(portability && recordId
      ? [{
          label: '便携',
          items: [
            { label: '导出记录', icon: 'download' as const, onSelect: () => setTool('export') },
            { label: '导入记录', icon: 'upload' as const, onSelect: () => setTool('import') },
          ],
        }]
      : []),
    ...(recordId
      ? [{
          label: '比较与修订',
          items: [
            ...(comparison && current
              ? [{
                  label: '横向比较',
                  icon: 'compare' as const,
                  to: comparisonEntryHref({
                    subjects: comparisonSubjectsFromSources(payload.subjects),
                    items: [{ record_id: recordId, revision_id: current.revision_id }],
                  }),
                  state: location.state,
                }]
              : []),
            { label: '历史修订', icon: 'history' as const, onSelect: openRevisionModal },
          ],
        }]
      : []),
    ...(lifecycleActions.some((a) => a === 'archive' || a === 'restore' || a === 'restore_from_trash')
      ? [{
          label: '归档',
          items: lifecycleActions
            .filter((a) => a === 'archive' || a === 'restore' || a === 'restore_from_trash')
            .map((a) => ({
              label: a === 'archive' ? '归档' : a === 'restore' ? '取消归档' : '从回收站恢复',
              icon: 'archive' as const,
              onSelect: () => commands.openLifecycle(a),
            })),
        }]
      : []),
    ...(lifecycleActions.includes('trash') || canPermanentDelete
      ? [{
          label: '危险操作',
          items: [
            ...(lifecycleActions.includes('trash')
              ? [{ label: '移入回收站', icon: 'trash' as const, danger: true, onSelect: () => commands.openLifecycle('trash') }]
              : []),
            ...(canPermanentDelete
              ? [{ label: '永久删除…', icon: 'trash' as const, danger: true, onSelect: () => setPermanentDeleteOpen(true) }]
              : []),
          ],
        }]
      : []),
  ]

  const lifecycleCopy = lifecycle ? LIFECYCLE_COPY[lifecycle.action] : null
  const topLevel = headings.length ? Math.min(...headings.map((h) => h.level)) : 2

  return withDeletionDialog(
    <div className="hf-page rd-page">
      <PageHead
        title={title}
        meta={
          <>
            <State tone={statusTone} mark="dot">{statusText}</State>
            {payload.impact_level ? (
              impHigh ? (
                <State tone={impTone === 'critical' ? 'critical' : 'alert'} mark="none">
                  影响 {impactLevelLabel(payload.impact_level)}
                </State>
              ) : (
                <span className="hf-dim">影响 {impactLevelLabel(payload.impact_level)}</span>
              )
            ) : null}
            {record && record.lifecycle !== 'active' ? (
              <State tone={record.lifecycle === 'trashed' ? 'alert' : 'idle'} mark="dot">
                {RECORD_LIFECYCLE_LABELS[record.lifecycle]}
              </State>
            ) : null}
          </>
        }
        actions={
          <>
            {canEdit && recordId ? (
              <Link className="btn md primary" to={recordHref(`/records/${encodeURIComponent(recordId)}/edit`)} state={location.state}>
                编辑
              </Link>
            ) : null}
            {menuGroups.length > 0 ? (
              <div ref={menuRef}>
                <Menu
                  icon="more"
                  ariaLabel="更多记录操作"
                  variant="secondary"
                  groups={menuGroups}
                />
              </div>
            ) : null}
          </>
        }
      />

      {subjectReturn ? (
        <div>
          <Link className="text-link" to={withReturnVPSQuery(`${subjectReturn.basePath}/${subjectReturn.view}`, returnVPSIdFromNavigationState(location.state))} state={subjectReturn.kind === 'target' ? undefined : location.state}>
            返回主体
          </Link>
        </div>
      ) : null}

      {trashReturn ? (
        <div>
          <Link className="text-link" to={trashReturn.to} state={trashReturn.state}>
            ← 返回回收站审阅
          </Link>
        </div>
      ) : null}

      {!lifecycle && state.message ? <Notice tone="notice">{state.message}</Notice> : null}

      {lifecycle && !lifecycle.hidden && (lifecycle.phase === 'recheck' || lifecycle.phase === 'rechecking') ? (
        <Notice
          tone="alert"
          action={
            <Button
              ref={recheckRef}
              variant="secondary"
              size="sm"
              disabled={lifecycle.phase === 'rechecking'}
              onClick={commands.recheckLifecycle}
            >
              {lifecycle.phase === 'rechecking' ? '重查中…' : '重查状态'}
            </Button>
          }
        >
          {lifecycle.message}
        </Notice>
      ) : null}

      {recordId && permanentDeleteSupported && record?.lifecycle === 'archived' && !lifecycleUnsettled ? (
        <Notice tone="idle">已归档记录需先取消归档才能永久删除。</Notice>
      ) : null}

      {recordId && canManageTrash && record?.lifecycle === 'trashed' && !lifecycleUnsettled ? (
        <RecordTrashRetentionSection
          recordId={recordId}
          refreshKey={`${record.trashed_at ?? ''}|${record.lock_version}`}
        />
      ) : null}

      {/* Three-column reading layout: [168 sticky outline (only when >= 3 headings) | 680 borderless prose + comments | 300 sticky right rail] */}
      <div className={cx('rd-layout', showOutline ? 'has-outline' : 'no-outline')}>
        {showOutline ? (
          <nav className="rd-outline" aria-label="正文大纲">
            <h2 className="rd-outline__title">大纲</h2>
            <ol className="rd-outline__list">
              {headings.map((h, idx) => (
                <li key={`${h.level}-${h.text}-${idx}`} data-depth={Math.min(2, Math.max(0, h.level - topLevel))}>
                  <button
                    type="button"
                    className={cx('rd-outline__btn', activeHeadingIdx === idx && 'is-active')}
                    onClick={() => jumpToHeading(idx)}
                  >
                    {h.text}
                  </button>
                </li>
              ))}
            </ol>
          </nav>
        ) : null}

        {/* Center 680px borderless reading column */}
        <div className="rd-center">
          {/* Identity strip above prose */}
          <div className="rd-identity" aria-label="记录身份信息">
            {subject ? (
              subHref ? (
                <Link className="rd-identity__subject" to={subHref}>{subjectLabel(subject)}</Link>
              ) : (
                <span className="rd-identity__subject">{subjectLabel(subject)}</span>
              )
            ) : null}
            {ownerLabel ? <span>负责人 {ownerLabel}</span> : null}
            {payload.occurred_at ? (
              <span title={`发生于 ${formatFullStamp(payload.occurred_at)}`}>
                发生 <span className="mono">{formatShortStamp(payload.occurred_at)}</span>
              </span>
            ) : null}
            {record?.updated_at ? (
              <span title={`更新于 ${formatFullStamp(record.updated_at)}`}>
                更新 {formatRelativeTime(record.updated_at)}
              </span>
            ) : null}
            {current ? (
              <button
                type="button"
                className="rd-rev-trigger mono"
                onClick={openRevisionModal}
                title="查看历史修订脊线"
              >
                修订 #{current.revision_no}
              </button>
            ) : null}
          </div>

          {payload.tags.length > 0 ? (
            <div className="rd-tags" aria-label="标签">
              {payload.tags.map((tag) => <span key={tag} className="rd-tag">#{tag}</span>)}
            </div>
          ) : null}

          {/* Borderless prose directly on page background */}
          <article ref={proseRef} className="rd-prose" aria-label="记录正文">
            <Suspense fallback={<p className="hf-dim">正在加载正文…</p>}>
              <MarkdownPreview
                source={payload.body_markdown}
                model={previewModel}
                modelStatus={previewModelStatus}
                references={materials}
              />
            </Suspense>
          </article>

          {/* Comments directly below prose (same 680px width) */}
          {hasCollaboration ? (
            <RecordDetailPageComments
              state={collaboration.state}
              comments={collaboration.comments}
              currentUserId={userId}
              members={members}
              busy={collaboration.busy}
              onSubmit={collaboration.submitComment}
              onRedact={collaboration.redactComment}
            />
          ) : null}
        </div>

        {/* Right 300px sticky sidebar (single panel with 3 sections) */}
        <RecordDetailPageSidebar
          collaboration={hasCollaboration ? collaboration : null}
          members={members}
          materials={materials}
          evidenceMiniById={evidenceMiniById}
          onPreview={setPreviewing}
        />
      </div>

      {/* Tool dialogs (Export / Import) */}
      <RecordToolDialogs
        tool={tool}
        recordId={recordId}
        snapshotIds={evidenceIds}
        onClose={() => setTool(null)}
      />

      {/* Revision Spine Modal */}
      {recordId && current ? (
        <RecordRevisionSpineModal
          open={revModalOpen}
          recordId={recordId}
          currentRevisionId={current.revision_id}
          revisions={revisions}
          members={members}
          loading={revLoading}
          error={revError}
          recordHref={recordHref}
          onClose={() => setRevModalOpen(false)}
        />
      ) : null}

      {/* Attachment Preview */}
      {previewing?.attachment ? (
        <AttachmentPreviewDialog
          attachment={previewing.attachment}
          onClose={() => setPreviewing(null)}
        />
      ) : null}

      {/* Lifecycle Confirmation Modal */}
      {lifecycle && lifecycleCopy && (lifecycle.phase === 'confirming' || lifecycle.phase === 'submitting') ? (
        <ActionConfirmationModal
          open
          title={lifecycleCopy.title}
          current={lifecycleCopy.current}
          result={lifecycleCopy.result}
          impact={lifecycleCopy.impact}
          unchanged={lifecycleCopy.unchanged}
          confirmLabel={lifecycle.phase === 'submitting' ? '处理中…' : lifecycleCopy.confirmLabel}
          disabled={lifecycle.phase === 'submitting'}
          cancelDisabled={lifecycle.phase === 'submitting'}
          closeDisabled={lifecycle.phase === 'submitting'}
          onCancel={commands.cancelLifecycle}
          onConfirm={commands.confirmLifecycle}
        >
          {lifecycle.phase === 'submitting' ? <p role="status" tabIndex={-1} ref={lifecycleStatusRef}>正在提交并核对记录状态</p> : null}
          {lifecycle.message ? <p role="alert" tabIndex={-1} ref={lifecycleMessageRef}>{lifecycle.message}</p> : null}
        </ActionConfirmationModal>
      ) : null}
    </div>,
  )
}
