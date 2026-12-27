import { lazy, Suspense, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { Link, useLocation, useNavigate, useSearchParams } from 'react-router-dom'

import { Button, Input, Modal, SegmentedControl } from '../../components/atoms'
import { RecordWatchControl } from '../../components/RecordWatchControl'
import { RecordActionPanel } from '../../components/RecordActionPanel'
import { RecordCommentThread } from '../../components/RecordCommentThread'
import { listVPSAssets, listVPSMonitoringInstances } from '../../lib/api'
import { capabilityFlagsForSession } from '../../lib/auth-client'
import { useAuth } from '../../lib/auth-context'
import { decodeRenderModelStatusV1, insertMaterialToken } from '../../lib/documentMarkdown'
import { parseRecordAllocation, requestDigest } from '../../lib/recordAllocation'
import { captureEvidencePreview, createRecordAllocation, getEvidenceSnapshot } from '../../lib/recordsApi'
import { registerRecordClientAllocation } from '../../lib/recordSecurity'
import type { EvidenceCapturePreview, EvidenceCapturePreviewInput, RecordAllocation } from '../../lib/types'
import { returnVPSIdFromNavigationState, withReturnVPSQuery } from '../monitoring-detail/monitoringDetailHelpers'
import { parseSubjectActivityRoute, type SubjectRouteRef } from './activity/activityQueryState'
import { AttachmentPreviewDialog } from './attachments/AttachmentPreview'
import { useAttachmentMetadata } from './attachments/useAttachmentMetadata'
import { useRecordAttachmentUploads } from './attachments/useRecordAttachmentUploads'
import { DraftBufferClaimConflictError, DraftWriteInvalidatedError, draftBufferKey, draftBufferRecordId, openIndexedDBDraftBuffer } from './draftBuffer'
import { PromoteChecklistActionDialog } from './editor/PromoteChecklistActionDialog'
import { RecordConflictResolver } from './editor/RecordConflictResolver'
import { RecordMaterialDrawer, type RecordMaterialItem } from './editor/RecordMaterialDrawer'
import { describeSaveImpact } from './editor/RecordSaveImpact'
import type { EvidenceCaptureSubject, EvidenceReservationNotice, PendingEvidence } from './evidence/EvidenceCapturePicker'
import { evidenceKindLabel, presentGeneratedEvidenceTitle } from './evidence/evidencePresentation'
import type { OtherEvidenceSourceLoaders } from './evidence/useOtherEvidenceSource'
import { useIdLookup } from './hooks/useIdLookup'
import { useRecordDraft, type RecordWorkspaceMode, type RecordWorkspaceState } from './hooks/useRecordDraft'
import { emptyRecordDraftPayload } from './recordPayload'
import { insertMarkdownSnippet, templateMarkdownForType } from './recordWorkspaceModel'
import { recordSubjectPrefillFromSearchParams } from './searchFilterModel'
import { RecordEditorAside } from './workspace/RecordEditorAside'
import { RecordEditorPanel, type RecordEditorLayout } from './workspace/RecordEditorPanel'
import { displaySubject, subjectLabel } from './workspace/recordPresentation'
import { RecordToolDialogs, type RecordTool } from './workspace/RecordToolDialogs'
import { useRecordCollaboration } from './workspace/useRecordCollaboration'
import { cx, Menu, Notice, PageHead, Panel } from '../../ui'
import './RecordWorkspace.css'
import './editor/RecordEditor.css'

const MarkdownPreview = lazy(() =>
  import('./editor/MarkdownPreview').then((module) => ({
    default: module.MarkdownPreview,
  })),
)

const OTHER_EVIDENCE_SOURCES: OtherEvidenceSourceLoaders = {
  listVPS: () => listVPSAssets(),
  listMonitoringInstances: (vpsId) => listVPSMonitoringInstances(vpsId),
}

const LAYOUT_ITEMS: ReadonlyArray<{ value: RecordEditorLayout; label: string }> = [
  { value: 'edit', label: '编辑' },
  { value: 'split', label: '分栏' },
  { value: 'preview', label: '预览' },
]

function loadEvidenceSummary(snapshotId: string, signal: AbortSignal): Promise<{ title: string; kind: string }> {
  return getEvidenceSnapshot(snapshotId, signal).then((snapshot) => ({ title: snapshot.title, kind: snapshot.kind }))
}

function withSubjectReturnQuery(path: string, subjectReturn: SubjectRouteRef | null): string {
  if (!subjectReturn) return path
  const params = new URLSearchParams()
  params.set('return_to', `${subjectReturn.basePath}/${subjectReturn.view}`)
  return `${path}?${params.toString()}`
}

function formatClock(iso?: string | null): string {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ''
  return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`
}

function syncStatus(state: RecordWorkspaceState, uploading: boolean): { text: string; cls: string } {
  if (state.publicationPending) {
    return state.publishing
      ? { text: '正在确认发布结果…', cls: 'is-saving' }
      : { text: '发布结果待确认', cls: 'is-dirty' }
  }
  if (state.saving) return { text: '正在保存…', cls: 'is-saving' }
  if (uploading) return { text: '附件上传中…', cls: 'is-saving' }
  if (state.dirty) return { text: '未同步', cls: 'is-dirty' }
  if (state.draft) {
    const t = formatClock(state.draft.updated_at)
    return { text: t ? `已保存 ${t}` : '已保存', cls: 'is-ok' }
  }
  return state.mode === 'edit' ? { text: '已同步', cls: 'is-ok' } : { text: '新建草稿', cls: '' }
}

type RecordWorkspaceProps = {
  mode: RecordWorkspaceMode
  recordId?: string
  revisionId?: string
  draftId?: string
}

/**
 * 编辑器入口（/records/new 与 /records/:recordId/edit）。
 * 从草稿列表打开时，按 `?draft=` 指定的身份重建会话。
 */
export function RecordWorkspace(props: RecordWorkspaceProps) {
  const { user } = useAuth()
  const [searchParams] = useSearchParams()
  const requestedDrafts = props.mode === 'new' ? searchParams.getAll('draft') : []
  if (requestedDrafts.length > 1 || (requestedDrafts.length === 1 && !/^rdf_[a-z0-9]{1,64}$/.test(requestedDrafts[0]!))) {
    return <div className="hf-page re-page"><PageHead title="新建记录" /><Panel><p role="alert">草稿链接无效，请从草稿列表重新打开。</p></Panel></div>
  }
  const draftId = requestedDrafts[0]
  const seedKey = props.mode !== 'new' || draftId
    ? ''
    : (() => {
      const prefill = recordSubjectPrefillFromSearchParams(searchParams)
      return prefill ? `${prefill.kind}:${prefill.role}:${prefill.source_id}` : ''
    })()
  return (
    <RecordWorkspaceSession
      key={`${draftId || ''}:${user?.user_id ?? ''}:${props.mode}:${props.recordId ?? ''}:${props.revisionId ?? ''}:${seedKey || draftBufferRecordId(props.recordId)}`}
      {...props}
      {...(draftId ? { draftId } : {})}
    />
  )
}

function RecordWorkspaceSession({ mode, recordId, revisionId, draftId }: RecordWorkspaceProps) {
  const auth = useAuth()
  const { user } = auth
  const { portability } = capabilityFlagsForSession(auth)
  const navigate = useNavigate()
  const location = useLocation()
  const [searchParams] = useSearchParams()
  const userId = user?.user_id ?? ''

  const seedSubjects = useMemo(() => {
    if (mode !== 'new' || draftId) return undefined
    const prefill = recordSubjectPrefillFromSearchParams(searchParams)
    if (!prefill) return undefined
    return [{
      registry_version: 1,
      kind: prefill.kind,
      role: prefill.role,
      source_id: prefill.source_id,
      primary: prefill.primary,
    }]
  }, [draftId, mode, searchParams])

  const subjectReturn = useMemo(() => {
    const raw = searchParams.get('return_to')?.trim() ?? ''
    if (!raw.startsWith('/') || raw.startsWith('//') || raw.includes('?') || raw.includes('#') || raw.includes('\\')) {
      return null
    }
    return parseSubjectActivityRoute(raw)
  }, [searchParams])

  // 默认编辑视图（宽屏新建也不默认分栏）
  const [layout, setLayout] = useState<RecordEditorLayout>('edit')
  const [materialsOpen, setMaterialsOpen] = useState(false)
  const [materialsTool, setMaterialsTool] = useState<'upload' | 'capture'>('capture')
  const [previewing, setPreviewing] = useState<RecordMaterialItem | null>(null)
  const [pendingEvidence, setPendingEvidence] = useState<readonly PendingEvidence[]>([])
  const [newTargetAllocation, setNewTargetAllocation] = useState<RecordAllocation | null>(null)
  const [previewReservationNotice, setPreviewReservationNotice] = useState<EvidenceReservationNotice | null>(null)
  const [previewReady, setPreviewReady] = useState(mode !== 'new')
  const [reservationBusy, setReservationBusy] = useState(false)
  const [discardingReservation, setDiscardingReservation] = useState(false)
  const [preparingPublish, setPreparingPublish] = useState(false)
  const [subjectEditing, setSubjectEditing] = useState(false)
  const [publishConfirmOpen, setPublishConfirmOpen] = useState(false)
  const [promoteOpen, setPromoteOpen] = useState(false)
  const [tool, setTool] = useState<RecordTool>(null)

  const previewStore = useMemo(() => openIndexedDBDraftBuffer(), [])
  const draftIdentity = draftBufferRecordId(undefined, seedSubjects, draftId)
  const draftKey = draftBufferKey(userId, draftIdentity)
  const previewKey = draftBufferKey(userId, `${draftIdentity}:evidence-reservation`)
  const reservationRef = useRef<Promise<RecordAllocation | undefined> | null>(null)
  const discardInFlightRef = useRef(false)
  const publishInFlightRef = useRef(false)
  const publishButtonRef = useRef<HTMLButtonElement>(null)
  const reservationRecoveryFocusRef = useRef(false)
  const previewSessionRef = useRef({ active: false })

  const onSecurityClose = useCallback(() => {
    previewSessionRef.current.active = false
    reservationRecoveryFocusRef.current = false
    reservationRef.current = null
    discardInFlightRef.current = false
    publishInFlightRef.current = false
    setPendingEvidence([])
    setNewTargetAllocation(null)
    setPreviewReservationNotice(null)
    setPreviewReady(false)
    setReservationBusy(false)
    setDiscardingReservation(false)
    setPreparingPublish(false)
    setSubjectEditing(false)
    setMaterialsOpen(false)
    setPublishConfirmOpen(false)
    setPreviewing(null)
    setPromoteOpen(false)
  }, [])

  const { state, commands } = useRecordDraft({
    mode,
    userId,
    onSecurityClose,
    loadEnabled: mode !== 'new' || previewReady,
    ...(recordId ? { recordId } : {}),
    ...(revisionId ? { revisionId } : {}),
    ...(mode === 'new' && draftId ? { draftId } : {}),
    ...(seedSubjects ? { seedSubjects } : {}),
  })
  const { bindEvidenceDestination, releaseEvidenceDestination, closeForCleanup } = commands

  const lifecycle = state.lifecycle
  const lifecycleUnsettled = Boolean(lifecycle && (lifecycle.hidden || lifecycle.phase === 'recheck' || lifecycle.phase === 'rechecking'))
  const hasCollaboration = Boolean(recordId) && mode !== 'new' && state.record?.lifecycle === 'active' && !lifecycleUnsettled
  const collaboration = useRecordCollaboration(hasCollaboration ? recordId : undefined, mode)

  useLayoutEffect(() => {
    const session = { active: true }
    previewSessionRef.current = session
    return () => {
      session.active = false
      reservationRef.current = null
    }
  }, [])

  // New-record evidence allocation reservation recovery (100% preserved)
  useEffect(() => {
    if (mode !== 'new') return
    const session = previewSessionRef.current
    let active = true
    void (async () => {
      const scope = await previewStore.captureScope(userId)
      await previewStore.initialize()
      if (draftId) await previewStore.claimLegacyDraft(draftId, scope)
      const pendingDraft = await previewStore.get(draftKey)
      await previewStore.validateScopes([scope])
      if (!active || !session.active) return
      if (pendingDraft?.publication) {
        setPreviewReady(true)
        return
      }
      const stored = await previewStore.get(previewKey)
      if (stored && stored.userId !== userId) throw new Error('记录预留归属不匹配')
      const reservation = stored?.evidenceReservation
      const allocation = reservation?.allocation
        ? parseRecordAllocation(reservation.allocation, {
            purpose: 'evidence_preview',
            idempotencyKey: reservation.allocationKey,
            requestDigest: reservation.requestDigest,
          })
        : undefined
      if (!active || !session.active) return
      if (allocation && !bindEvidenceDestination(allocation.record_id)) throw new DraftWriteInvalidatedError()
      const targetScope = allocation ? await previewStore.captureScope(userId, allocation.record_id) : null
      await previewStore.validateScopes(targetScope ? [scope, targetScope] : [scope])
      const latest = await previewStore.get(previewKey)
      if (JSON.stringify(latest?.evidenceReservation) !== JSON.stringify(reservation)) throw new Error('本地预留状态已变化')
      await previewStore.validateScopes(targetScope ? [scope, targetScope] : [scope])
      if (!active || !session.active) return
      if (allocation) {
        registerRecordClientAllocation(userId, { record_id: allocation.record_id, allocation_id: allocation.allocation_id })
        if (!active || !session.active) return
        setNewTargetAllocation(allocation)
      } else if (reservation) {
        setPreviewReservationNotice({ message: '上次证据记录预留尚未确认，可重试或放弃本地确认', canDiscard: true })
        return
      }
      setPreviewReady(true)
    })().catch((error: unknown) => {
      if (error instanceof DraftWriteInvalidatedError) closeForCleanup()
      else if (active && session.active) setPreviewReservationNotice({ message: error instanceof DraftBufferClaimConflictError ? error.message : '本地预留状态暂不可读取，请刷新后重试', canDiscard: false })
    })
    return () => { active = false }
  }, [bindEvidenceDestination, closeForCleanup, draftId, draftKey, mode, previewKey, previewStore, userId])

  const ensurePreviewAllocation = useCallback((input?: EvidenceCapturePreviewInput): Promise<RecordAllocation | undefined> => {
    const session = previewSessionRef.current
    if (!session.active) return Promise.resolve(undefined)
    if (discardInFlightRef.current) return Promise.reject(new Error('本地预留状态正在清理'))
    if (reservationRef.current) return reservationRef.current
    setReservationBusy(true)
    const run = (async () => {
      const scope = await previewStore.captureScope(userId)
      let buffered = await previewStore.get(previewKey)
      let reservation = buffered?.evidenceReservation
      if (!reservation && (input?.allocation || newTargetAllocation)) throw new Error('本地预留状态已清理，请重新确认')
      if (!reservation && input) {
        reservation = {
          allocationKey: crypto.randomUUID(),
          requestDigest: await requestDigest({ purpose: 'evidence_preview', selection: input }),
        }
        const value = { key: previewKey, userId, ...(draftId ? { draftId } : {}), payload: emptyRecordDraftPayload(userId), updatedAt: Date.now(), evidenceReservation: reservation }
        try {
          await previewStore.set(value, scope)
          buffered = value
        } catch (error) {
          buffered = await previewStore.get(previewKey)
          if (!buffered?.evidenceReservation) throw error
          reservation = buffered.evidenceReservation
        }
      }
      if (!reservation || !buffered) return undefined
      const expected = { purpose: 'evidence_preview' as const, idempotencyKey: reservation.allocationKey, requestDigest: reservation.requestDigest }
      const allocation = reservation.allocation
        ? parseRecordAllocation(reservation.allocation, expected)
        : await createRecordAllocation({ purpose: 'evidence_preview', request_digest: reservation.requestDigest }, reservation.allocationKey)
      if (!session.active) return undefined
      if (!bindEvidenceDestination(allocation.record_id)) throw new DraftWriteInvalidatedError()
      const targetScope = await previewStore.captureScope(userId, allocation.record_id)
      await previewStore.validateScopes([scope, targetScope])
      if (!session.active) return undefined
      if (!await previewStore.bindEvidenceReservation(previewKey, reservation.allocationKey, reservation.requestDigest, allocation, scope)) {
        throw new Error('本地预留状态已清理，请重新确认')
      }
      await previewStore.validateScopes([scope, targetScope])
      if (!session.active) return undefined
      registerRecordClientAllocation(userId, { record_id: allocation.record_id, allocation_id: allocation.allocation_id })
      if (!session.active) return undefined
      setNewTargetAllocation(allocation)
      setPreviewReservationNotice(null)
      return allocation
    })().catch((error: unknown) => {
      if (error instanceof DraftWriteInvalidatedError) closeForCleanup()
      throw error
    })
    reservationRef.current = run
    void run.finally(() => {
      if (reservationRef.current === run) {
        reservationRef.current = null
        if (session.active) setReservationBusy(false)
      }
    }).catch(() => undefined)
    return run
  }, [bindEvidenceDestination, closeForCleanup, draftId, newTargetAllocation, previewKey, previewStore, userId])

  const requestPreview = useCallback(async (input: EvidenceCapturePreviewInput, signal: AbortSignal): Promise<EvidenceCapturePreview> => {
    const session = previewSessionRef.current
    if (recordId) return captureEvidencePreview(input, signal)
    let allocation: RecordAllocation | undefined
    try {
      allocation = await ensurePreviewAllocation(input)
    } catch (error) {
      if (!signal.aborted && session.active) setPreviewReservationNotice({ message: '上次证据记录预留尚未确认，可重试或放弃本地确认', canDiscard: true })
      throw error
    }
    if (!session.active || signal.aborted) throw new DOMException('Aborted', 'AbortError')
    if (!allocation) throw new Error('记录预留不可用')
    return captureEvidencePreview({ ...input, record_id: allocation.record_id, allocation }, signal)
  }, [ensurePreviewAllocation, recordId])

  const discardPreviewReservation = useCallback(async () => {
    const session = previewSessionRef.current
    if (!session.active || discardInFlightRef.current || reservationRef.current || publishInFlightRef.current || commands.isPublishing()) return
    discardInFlightRef.current = true
    setDiscardingReservation(true)
    try {
      const scope = await previewStore.captureScope(userId)
      const stored = await previewStore.get(previewKey)
      await previewStore.validateScopes([scope])
      if (!session.active) return
      if (stored?.evidenceReservation) {
        await previewStore.discardEvidenceReservation(previewKey, stored.evidenceReservation.allocationKey)
        const remaining = await previewStore.get(previewKey)
        await previewStore.validateScopes([scope])
        if (remaining?.evidenceReservation) throw new Error('本地预留状态已变化')
      }
      if (!session.active) return
      if (stored?.evidenceReservation?.allocation) releaseEvidenceDestination(stored.evidenceReservation.allocation.record_id)
      if (!session.active) return
      setNewTargetAllocation(null)
      setPendingEvidence([])
      setPreviewReservationNotice(null)
      setPreviewReady(true)
    } catch {
      if (session.active) setPreviewReservationNotice({ message: '本地预留状态暂不可清理，请重试', canDiscard: true })
    } finally {
      discardInFlightRef.current = false
      if (session.active) setDiscardingReservation(false)
    }
  }, [commands, previewKey, previewStore, releaseEvidenceDestination, userId])

  const editable = (mode === 'new' || mode === 'edit') && !state.publicationPending
  const promotionScope = hasCollaboration && editable
  if (promoteOpen && (!promotionScope || collaboration.promotion === 'created')) setPromoteOpen(false)

  const attachmentMetadata = useAttachmentMetadata(state.payload.attachment_ids)
  const uploads = useRecordAttachmentUploads({
    ensureDraft: commands.ensureDraft,
    isPublishing: () => publishInFlightRef.current || commands.isPublishing(),
    onAvailable: commands.addAttachment,
  })
  const { reset: resetUploads } = uploads
  const uploadDraftId = state.draft?.draft_id ?? null
  const uploadDraftIdRef = useRef(uploadDraftId)
  useEffect(() => {
    if (uploadDraftIdRef.current && uploadDraftIdRef.current !== uploadDraftId) resetUploads()
    uploadDraftIdRef.current = uploadDraftId
  }, [uploadDraftId, resetUploads])

  useEffect(() => {
    if (pendingEvidence.length === 0) return
    const onBeforeUnload = (event: BeforeUnloadEvent) => {
      event.preventDefault()
      event.returnValue = ''
    }
    window.addEventListener('beforeunload', onBeforeUnload)
    return () => window.removeEventListener('beforeunload', onBeforeUnload)
  }, [pendingEvidence.length])

  const recordParticipants = state.record?.current.participants
  const recordEvidenceIds = state.record?.current.evidence_snapshot_ids
  const members = useMemo(() => {
    const options = new Map<string, string>()
    const remember = (id: string, label: string) => {
      const current = options.get(id)
      if (!current || current === id) options.set(id, label || id)
    }
    if (user) remember(user.user_id, user.display_name || user.username)
    if (state.payload.owner_id) remember(state.payload.owner_id, state.payload.owner_id)
    for (const participant of recordParticipants ?? state.revision?.participants ?? []) {
      remember(participant.participant_id, participant.display_name || participant.participant_id)
    }
    return [...options.entries()].map(([id, label]) => ({ id, label }))
  }, [user, state.payload.owner_id, recordParticipants, state.revision?.participants])

  const evidenceIds = useMemo(() => [...(recordEvidenceIds ?? [])], [recordEvidenceIds])
  const evidenceSummaries = useIdLookup(evidenceIds, loadEvidenceSummary)
  const unsavedEvidence = pendingEvidence.filter((ev) => !evidenceIds.includes(ev.snapshot_id))

  const captureSubjects: EvidenceCaptureSubject[] = state.payload.subjects
    .filter((subject) => subject.source_id.trim() !== '')
    .map((subject) => {
      const identity = state.record?.current.subjects.find(
        (published) => published.kind === subject.kind && published.source_id === subject.source_id,
      )?.identity
      return { kind: subject.kind, source_id: subject.source_id, label: identity?.display_name || subject.source_id }
    })

  const materials: RecordMaterialItem[] = [
    ...state.payload.attachment_ids.map((id): RecordMaterialItem => {
      const entry = attachmentMetadata.get(id)
      const metadata = entry?.status === 'ready' ? entry.metadata : undefined
      return {
        kind: 'attachment',
        id,
        label: metadata?.display_name ?? '附件',
        available: metadata?.state === 'available',
        pending: !entry || entry.status === 'loading',
        ...(state.publicationPending && metadata?.state !== 'available' ? { confirmationPending: true } : {}),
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
    ...(editable || state.publicationPending
      ? unsavedEvidence.map((evidence): RecordMaterialItem => ({
          kind: 'evidence',
          id: evidence.snapshot_id,
          label: `${evidence.kind_label} · ${evidence.source_label}`,
          available: true,
          unsaved: true,
        }))
      : []),
  ]

  // Redirect after publishing a new record
  useEffect(() => {
    if (mode === 'new' && state.publishedRecordId) {
      navigate(withSubjectReturnQuery(`/records/${state.publishedRecordId}`, subjectReturn), {
        replace: true,
        state: location.state,
      })
    }
  }, [location.state, mode, navigate, state.publishedRecordId, subjectReturn])

  useEffect(() => {
    if (mode !== 'new' || !state.publishedRecordId) return
    void previewStore.get(previewKey).then((stored) => {
      const reservation = stored?.evidenceReservation
      if (reservation?.allocation?.record_id === state.publishedRecordId) {
        return previewStore.discardEvidenceReservation(previewKey, reservation.allocationKey)
      }
    }).catch(() => undefined)
  }, [mode, previewKey, previewStore, state.publishedRecordId])

  useEffect(() => {
    if (!reservationRecoveryFocusRef.current || !previewReady || !previewSessionRef.current.active) return
    const button = publishButtonRef.current
    if (!button || button.disabled) return
    reservationRecoveryFocusRef.current = false
    button.focus()
  }, [discardingReservation, previewReady, reservationBusy, state.status])

  function executePublish() {
    if (
      subjectEditing
      || !state.payload.subjects.some((subject) => subject.primary && subject.source_id.trim())
      || !previewReady
      || discardInFlightRef.current
      || reservationRef.current
      || publishInFlightRef.current
      || uploads.isBusy()
      || commands.isPublishing()
    ) return
    setPublishConfirmOpen(false)
    publishInFlightRef.current = true
    setPreparingPublish(true)
    const session = previewSessionRef.current
    const evidence = unsavedEvidence
    void (async () => {
      try {
        const allocation = mode === 'new' && !state.publicationPending ? await ensurePreviewAllocation() : undefined
        if (!session.active) return
        const published = await commands.publish(evidence, allocation)
        if (published && session.active) {
          setPendingEvidence((current) => current.filter((item) => !evidence.includes(item)))
          if (mode === 'edit' && recordId) {
            navigate(withSubjectReturnQuery(`/records/${encodeURIComponent(recordId)}`, subjectReturn), {
              state: location.state,
            })
          }
        }
      } catch {
        if (session.active) setPreviewReservationNotice({ message: '上次证据记录预留尚未确认，请稍后重试发布', canDiscard: true })
      } finally {
        publishInFlightRef.current = false
        if (session.active) setPreparingPublish(false)
      }
    })()
  }

  function discardPendingPublication() {
    publishButtonRef.current?.focus()
    const session = previewSessionRef.current
    void (async () => {
      const stored = await previewStore.get(previewKey)
      if (!session.active) return
      const discarded = await commands.discardPendingPublication()
      if (!discarded || !session.active) return
      if (stored?.evidenceReservation) {
        await previewStore.discardEvidenceReservation(previewKey, stored.evidenceReservation.allocationKey)
        if ((await previewStore.get(previewKey))?.evidenceReservation) throw new Error('本地预留状态已变化')
        if (stored.evidenceReservation.allocation) releaseEvidenceDestination(stored.evidenceReservation.allocation.record_id)
      }
      if (!session.active) return
      setPendingEvidence([])
      setNewTargetAllocation(null)
      setPreviewReservationNotice(null)
    })().catch(() => {
      if (session.active) setPreviewReservationNotice({ message: '本地预留状态暂不可清理，请重试', canDiscard: true })
    })
  }

  // ---- Early states ----
  if (mode === 'new' && (state.status === 'empty' || state.status === 'revoked')) {
    return (
      <div className="hf-page re-page">
        <PageHead title="新建记录" />
        <Panel>
          <div className="re-state-row" role="status">
            <span>当前新建记录已收起，可返回记录列表重新新建。</span>
            <Button variant="secondary" size="sm" onClick={() => navigate('/records')}>返回记录列表</Button>
          </div>
        </Panel>
      </div>
    )
  }

  if (state.status === 'empty' || state.status === 'revoked') {
    return (
      <div className="hf-page re-page">
        <PageHead title="编辑记录" />
        <Panel>
          <div className="re-state-row" role="status">
            <span>{state.status === 'revoked' ? '记录访问已撤销，当前内容已收起。' : '记录不存在或不可编辑。'}</span>
            <Link className="btn sm secondary" to="/records">返回记录列表</Link>
          </div>
        </Panel>
      </div>
    )
  }

  if (state.status === 'error') {
    return (
      <div className="hf-page re-page">
        <PageHead title={mode === 'new' ? '新建记录' : '编辑记录'} />
        <Panel>
          <div className="re-state-row" role="alert">
            <span>记录工作区暂不可用：{state.message}</span>
            <Button variant="secondary" size="sm" onClick={() => navigate('/records')}>返回记录列表</Button>
          </div>
        </Panel>
      </div>
    )
  }

  if (mode === 'new' && !previewReady && previewReservationNotice) {
    return (
      <div className="hf-page re-page">
        <PageHead title="新建记录" />
        <Panel>
          <div className="re-state-row" role="alert">
            <span>{previewReservationNotice.message}</span>
            {previewReservationNotice.canDiscard ? (
              <div className="re-state-actions">
                <Button
                  variant="secondary"
                  size="sm"
                  disabled={reservationBusy || discardingReservation}
                  onClick={() => {
                    reservationRecoveryFocusRef.current = true
                    const session = previewSessionRef.current
                    void ensurePreviewAllocation().then((allocation) => {
                      if (session.active && allocation) setPreviewReady(true)
                    }).catch(() => {
                      if (session.active) setPreviewReservationNotice({ message: '上次证据记录预留尚未确认，可重试或放弃本地确认', canDiscard: true })
                    })
                  }}
                >
                  重试预留确认
                </Button>
                <Button
                  variant="ghost"
                  size="sm"
                  disabled={reservationBusy || discardingReservation}
                  onClick={() => {
                    reservationRecoveryFocusRef.current = true
                    void discardPreviewReservation()
                  }}
                >
                  放弃预留确认
                </Button>
              </div>
            ) : null}
          </div>
        </Panel>
      </div>
    )
  }

  if (state.status === 'loading') {
    return (
      <div className="hf-page re-page">
        <PageHead title={mode === 'new' ? '新建记录' : '编辑记录'} />
        <Panel><div className="re-state-row" role="status">正在读取运维记录…</div></Panel>
      </div>
    )
  }

  const sync = syncStatus(state, uploads.active)
  const hasPrimarySubject = state.payload.subjects.some((s) => s.primary && s.source_id.trim())
  const publicationUnavailable = !previewReady || reservationBusy || discardingReservation || preparingPublish || subjectEditing || !hasPrimarySubject
  const publishDisabled = state.publishing || uploads.active || publicationUnavailable
  const canDiscardReservation = previewReady && !reservationBusy && !discardingReservation && !preparingPublish && !state.publicationPending
  const impactChanges = describeSaveImpact(state.record?.current ?? null, state.payload)
  const backHref = subjectReturn
    ? withReturnVPSQuery(`${subjectReturn.basePath}/${subjectReturn.view}`, returnVPSIdFromNavigationState(location.state))
    : recordId
      ? `/records/${encodeURIComponent(recordId)}`
      : '/records'
  const backLabel = subjectReturn ? '返回主体' : recordId ? '返回详情' : '记录列表'
  const pendingSubject = displaySubject(state.record?.current, state.payload)
  const ownerLabel = state.payload.owner_id
    ? (members.find((m) => m.id === state.payload.owner_id)?.label ?? state.payload.owner_id)
    : ''

  const materialUploadsProp = editable
    ? {
        rows: uploads.rows,
        notice: uploads.notice,
        disabled: state.publishing || preparingPublish,
        onFiles: (files: readonly File[]) => { void uploads.addFiles(files) },
        onRetry: uploads.retry,
        onCancel: uploads.cancel,
        onRemove: uploads.remove,
      }
    : undefined

  function handleInsertMaterial(item: RecordMaterialItem) {
    if (!editable) return
    commands.setBody(insertMaterialToken(state.payload.body_markdown, item))
  }

  function handleRemoveMaterial(item: RecordMaterialItem) {
    if (!previewSessionRef.current.active || !editable) return
    if (item.kind === 'evidence') {
      if (item.unsaved && !publishInFlightRef.current && !commands.isPublishing()) {
        setPendingEvidence((current) => current.filter((ev) => ev.snapshot_id !== item.id))
      }
      return
    }
    commands.patchPayload({
      attachment_ids: state.payload.attachment_ids.filter((id) => id !== item.id),
    })
  }

  return (
    <div className="hf-page re-page">
      <PageHead
        title={state.publicationPending && state.payload.title ? state.payload.title : mode === 'new' ? '新建记录' : '编辑记录'}
        meta={
          <>
            <span className={cx('re-sync', sync.cls)} role="status">
              <i />
              <span>{sync.text}{state.message ? ` · ${state.message}` : ''}</span>
            </span>
            <Link className="re-back" to={backHref} state={subjectReturn?.kind === 'target' ? undefined : location.state}>
              ← {backLabel}
            </Link>
          </>
        }
        actions={
          <>
            {recordId && subjectReturn ? (
              <Link className="btn md secondary" to={withSubjectReturnQuery(`/records/${encodeURIComponent(recordId)}`, subjectReturn)} state={location.state}>
                阅读
              </Link>
            ) : null}
            {editable ? (
              <SegmentedControl<RecordEditorLayout>
                label="编辑布局"
                items={LAYOUT_ITEMS}
                value={layout}
                onChange={setLayout}
              />
            ) : null}
            {editable ? (
              <Button
                variant="ghost"
                size="md"
                disabled={state.saving || state.publishing}
                onClick={() => { void commands.saveDraft() }}
              >
                {state.saving ? '保存中…' : '保存草稿'}
              </Button>
            ) : null}
            {state.publicationPending ? (
              <Button
                variant="ghost"
                size="md"
                disabled={state.publishing}
                onClick={discardPendingPublication}
              >
                放弃发布确认
              </Button>
            ) : null}
            <Button
              ref={publishButtonRef}
              variant="primary"
              size="md"
              aria-disabled={publishDisabled}
              title={!hasPrimarySubject ? '请先在右侧属性中选择记录主体' : undefined}
              onClick={() => {
                if (publishDisabled) return
                if (state.publicationPending) executePublish()
                else setPublishConfirmOpen(true)
              }}
            >
              {state.publishing || preparingPublish ? '发布中…' : state.publicationPending ? '重试确认发布' : '发布'}
            </Button>
            {portability ? (
              <Menu
                icon="more"
                variant="secondary"
                ariaLabel="更多编辑器操作"
                groups={[
                  {
                    items: [
                      { label: '导入记录', icon: 'upload', onSelect: () => setTool('import') },
                      ...(recordId ? [{ label: '导出记录', icon: 'download' as const, onSelect: () => setTool('export') }] : []),
                      { label: '管理材料与证据', icon: 'stack', onSelect: () => { setMaterialsTool('capture'); setMaterialsOpen(true) } },
                    ],
                  },
                ]}
              />
            ) : null}
          </>
        }
      />

      {!materialsOpen && previewReservationNotice ? (
        <Notice
          tone="alert"
          action={
            previewReservationNotice.canDiscard && canDiscardReservation ? (
              <Button
                variant="secondary"
                size="sm"
                title="只清除本地确认状态，不撤销已发出的请求"
                onClick={() => {
                  publishButtonRef.current?.focus()
                  void discardPreviewReservation()
                }}
              >
                放弃预留确认
              </Button>
            ) : null
          }
        >
          {previewReservationNotice.message}
        </Notice>
      ) : null}

      {promotionScope && collaboration.promotion === 'created' ? (
        <Notice tone="ok">行动项已创建。</Notice>
      ) : null}

      {/* Main 2-column layout: 1fr borderless writing + 300px single-panel attributes */}
      <div className="re-grid">
        <div>
          {editable ? (
            <RecordEditorPanel
              title={state.payload.title}
              body={state.payload.body_markdown}
              layout={layout}
              references={materials}
              onTitle={(title) => commands.patchPayload({ title })}
              onBody={commands.setBody}
              onLayout={setLayout}
              onSave={() => { void commands.saveDraft() }}
              onInsertTemplate={() => commands.setBody(insertMarkdownSnippet(
                state.payload.body_markdown,
                templateMarkdownForType(state.payload.record_type),
              ))}
              onPromote={promotionScope ? () => {
                collaboration.dismissPromotion()
                setPromoteOpen(true)
              } : undefined}
            />
          ) : (
            /* 待确认发布身份与只读正文 */
            <div className="re-writer">
              <div className="re-pending-facts" aria-label="待确认记录属性">
                {pendingSubject?.source_id.trim() ? <span>主体<strong>{subjectLabel(pendingSubject)}</strong></span> : null}
                <span>可见性<strong>{state.payload.visibility.kind === 'project' ? '项目内' : '受限'}</strong></span>
                {ownerLabel ? <span>负责人<strong>{ownerLabel}</strong></span> : null}
              </div>
              <article className="re-pending-prose rd-prose" aria-label="待确认正文">
                <Suspense fallback={<p className="hf-dim">正在加载正文…</p>}>
                  <MarkdownPreview
                    source={state.payload.body_markdown}
                    model={undefined}
                    modelStatus={decodeRenderModelStatusV1(state.revision?.render_model_status)}
                    references={materials.filter((item) => item.available && !item.pending)}
                    pendingReferences
                  />
                </Suspense>
              </article>
            </div>
          )}
          {hasCollaboration ? (
            <div className="record-layout__collab">
              <RecordActionPanel
                state={collaboration.actionState}
                actions={collaboration.actions}
                members={members}
                busy={collaboration.busy}
                onCreate={collaboration.createAction}
                onUpdate={collaboration.updateAction}
                onTransition={collaboration.transitionAction}
              />
              <RecordCommentThread
                state={collaboration.state}
                comments={collaboration.comments}
                currentUserId={userId}
                members={members}
                busy={collaboration.busy}
                onSubmit={collaboration.submitComment}
                onRedact={collaboration.redactComment}
              />
            </div>
          ) : null}
        </div>

        <div>
        <RecordEditorAside
          payload={state.payload}
          baseline={state.record?.current ?? null}
          members={members}
          materials={materials}
          uploads={materialUploadsProp}
          subjectEditing={subjectEditing}
          onSubjectEditingChange={setSubjectEditing}
          onPatch={commands.patchPayload}
          onOpenMaterials={(nextTool) => {
            if (!previewSessionRef.current.active) return
            setMaterialsTool(nextTool ?? 'capture')
            setMaterialsOpen(true)
          }}
          onInsertMaterial={editable ? handleInsertMaterial : undefined}
          onRemoveMaterial={editable ? handleRemoveMaterial : undefined}
          captureDisabled={!editable || state.publishing || preparingPublish}
        />
        {editable && hasCollaboration ? <RecordWatchControl state={collaboration.state} watch={collaboration.watch} busy={collaboration.busy} onChange={collaboration.setWatchPreference} /> : null}
        </div>
      </div>

      {/* Publish confirmation modal (save_reason + save impact preview) */}
      <Modal
        open={publishConfirmOpen}
        onClose={() => setPublishConfirmOpen(false)}
        title={mode === 'new' ? '确认发布新记录' : '确认发布新修订'}
        size="sm"
        footer={(
          <>
            <Button variant="ghost" onClick={() => setPublishConfirmOpen(false)}>取消</Button>
            <Button
              variant="primary"
              disabled={publishDisabled || !state.payload.title.trim()}
              onClick={executePublish}
            >
              确认发布
            </Button>
          </>
        )}
      >
        <div className="re-pub-modal">
          {!state.payload.title.trim() ? (
            <Notice tone="alert">请先填写记录标题后再发布。</Notice>
          ) : null}
          {!hasPrimarySubject ? (
            <Notice tone="alert">请先在右侧属性中选择记录主体后再发布。</Notice>
          ) : null}
          <Input
            label="保存原因"
            placeholder={mode === 'new' ? '首次发布说明（可选）' : '本次修订改动说明（可选）'}
            value={state.payload.save_reason}
            onChange={(e) => commands.patchPayload({ save_reason: e.target.value })}
          />
          <div className="re-pub-impact" role="group" aria-label="保存影响">
            <p><strong>保存影响</strong></p>
            {impactChanges.length === 0 ? (
              <p className="hf-dim">正式修订字段尚未变化</p>
            ) : (
              <ul>
                {impactChanges.map((item) => <li key={item}>{item}</li>)}
              </ul>
            )}
          </div>
          {unsavedEvidence.length > 0 ? (
            <Notice tone="notice">将随本次发布正式写入 {unsavedEvidence.length} 份新采集的证据快照。</Notice>
          ) : null}
        </div>
      </Modal>

      <RecordToolDialogs
        tool={tool}
        recordId={recordId}
        revisionId={revisionId}
        snapshotIds={evidenceIds}
        onClose={() => setTool(null)}
      />

      <RecordMaterialDrawer
        key={materialsOpen ? materialsTool : 'closed'}
        open={materialsOpen}
        onClose={() => setMaterialsOpen(false)}
        items={materials}
        readOnly={!editable}
        initialTool={materialsTool}
        uploads={materialUploadsProp}
        onInsert={handleInsertMaterial}
        capture={editable ? {
          recordId: recordId ?? newTargetAllocation?.record_id,
          allocation: recordId ? undefined : newTargetAllocation ?? undefined,
          subjects: captureSubjects,
          reservationNotice: previewReservationNotice,
          onDiscardReservation: canDiscardReservation ? discardPreviewReservation : undefined,
          previewBlocked: !previewReady || reservationBusy || discardingReservation || (mode === 'new' && preparingPublish),
          otherSources: OTHER_EVIDENCE_SOURCES,
          requestPreview,
          onConfirm: (evidence) => {
            if (!previewSessionRef.current.active || publishInFlightRef.current || commands.isPublishing()) return
            setPendingEvidence((current) =>
              current.some((item) => item.capture_intent_id === evidence.capture_intent_id) ? current : [...current, evidence],
            )
          },
          disabled: state.publishing || preparingPublish,
        } : undefined}
        onRemove={handleRemoveMaterial}
      />

      {promotionScope && promoteOpen && collaboration.promotion !== 'created' ? (
        <PromoteChecklistActionDialog
          open
          source={state.payload.body_markdown}
          phase={collaboration.promotion}
          operationTitle={collaboration.promotionTitle}
          retryBlocked={collaboration.busy}
          onClose={() => {
            setPromoteOpen(false)
            collaboration.dismissPromotion()
          }}
          onConfirm={(values) => collaboration.submitPromotion({
            title: values.title,
            details: values.details,
            assignee_id: userId,
            due_at: null,
            subject_revision_id: state.record?.current_revision_id ?? state.revision?.revision_id ?? '',
          })}
          onRetryConfirmation={collaboration.retryPromotionConfirmation}
          onRetryRefresh={collaboration.retryPromotionRefresh}
        />
      ) : null}

      <AttachmentPreviewDialog attachment={previewing?.attachment ?? null} onClose={() => setPreviewing(null)} />

      <RecordConflictResolver
        open={state.status === 'conflict' && state.conflictPayload !== null}
        local={state.conflictPayload ?? state.payload}
        server={state.conflictServer ?? state.record?.current ?? state.payload}
        onClose={commands.dismissConflict}
        onResolve={commands.resolveConflict}
      />
    </div>
  )
}
