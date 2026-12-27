import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'

import { ApiError } from '../../../lib/apiRequest'
import {
  archiveRecord,
  createRecord,
  createRecordAllocation,
  createRecordDraft,
  createRecordRevision,
  getRecord,
  getRecordDraft,
  getRecordRevision,
  listRecordDrafts,
  patchRecordDraft,
  restoreRecord,
  restoreRecordFromTrash,
  restoreRecordRevision,
  trashRecord,
} from '../../../lib/recordsApi'
import { requestDigest, sameRecordAllocation, unresolvedPublicationMessage } from '../../../lib/recordAllocation'
import { createRecordSecurityController, registerRecordClientAllocation, registerRecordClientTarget, type RecordSecurityController } from '../../../lib/recordSecurity'
import type { RecordAllocation, RecordDetail, RecordDraft, RecordDraftPayload, RecordLifecycleBasis, RecordRevision, RecordSubjectReference } from '../../../lib/types'
import {
  boundPublication,
  draftBufferKey,
  draftBufferRecordId,
  DraftWriteInvalidatedError,
  openIndexedDBDraftBuffer,
  readUnsyncedDraft,
  writeUnsyncedDraft,
  type DraftBufferStore,
  type DraftWriteScope,
  type PendingRecordPublication,
  type UnsyncedDraft,
} from '../draftBuffer'
import { emptyRecordDraftPayload, existingEvidenceItems, payloadFromRevision } from '../recordPayload'

export type RecordWorkspaceMode = 'new' | 'edit' | 'read' | 'revision'
export type RecordWorkspaceStatus = 'loading' | 'ready' | 'empty' | 'error' | 'revoked' | 'conflict'

export type RecordLifecycleAction = 'archive' | 'restore' | 'trash' | 'restore_from_trash'

/** 当前记录生命周期操作的进行状态；null 表示没有操作。 */
export type RecordLifecycleOperation = Readonly<{
  action: RecordLifecycleAction
  /** confirming 等待确认；submitting 请求与回读进行中；recheck 状态暂无法确认、只能重查；rechecking 重查进行中。 */
  phase: 'confirming' | 'submitting' | 'recheck' | 'rechecking'
  /** 资源拒绝后正文已收起，只有同一记录的新读取才能恢复。 */
  hidden: boolean
  message: string
}>

/** 按服务端生命周期与资源能力提供当前记录的动作。 */
export function availableLifecycleActions(record: RecordDetail | null): RecordLifecycleAction[] {
  if (!record) return []
  if (record.lifecycle === 'active') return [
    ...(record.capabilities.archive ? ['archive' as const] : []),
    ...(record.capabilities.trash ? ['trash' as const] : []),
  ]
  if (record.lifecycle === 'archived' && record.capabilities.restore) return ['restore']
  if (record.lifecycle === 'trashed' && record.capabilities.restore_from_trash) return ['restore_from_trash']
  return []
}

export type RecordWorkspaceState = {
  status: RecordWorkspaceStatus
  mode: RecordWorkspaceMode
  payload: RecordDraftPayload
  record: RecordDetail | null
  revision: RecordRevision | null
  draft: RecordDraft | null
  dirty: boolean
  saving: boolean
  publishing: boolean
  /** 新建记录的发布请求已发出但结果未确认：编辑暂停，发布按钮原样重发。 */
  publicationPending: boolean
  message: string
  conflictPayload: RecordDraftPayload | null
  conflictServer: RecordDraftPayload | null
  publishedRecordId: string | null
  restoredToRecordId: string | null
  lifecycle: RecordLifecycleOperation | null
}

export type RecordWorkspaceCommands = {
  patchPayload: (patch: Partial<RecordDraftPayload>) => void
  setBody: (body: string) => void
  saveDraft: () => Promise<void>
  /**
   * 发布当前编辑；evidence 是本次新采集、待保存的证据，按采集顺序追加在已有证据之后。
   * 返回记录或修订是否已写入：写入后即使随后的读取失败也返回 true，调用方据此放下已发布的证据。
   */
  publish: (evidence?: readonly PublishEvidence[], allocation?: RecordAllocation) => Promise<boolean>
  /**
   * 用户明确放弃确认未决的新建发布：只删本地发布状态、保留正文。不代表原请求未生效；
   * 绑定在原预留上的证据随之作废，之后的发布要重新预留、重新采集。返回是否已放弃。
   */
  discardPendingPublication: () => Promise<boolean>
  restore: (saveReason: string) => Promise<void>
  resolveConflict: (payload: RecordDraftPayload) => void
  dismissConflict: () => void
  /** 返回当前草稿；还没有草稿时先保存一次。冲突未解决、发布进行中或保存失败时为 undefined。 */
  ensureDraft: () => Promise<RecordDraft | undefined>
  /** 同步读取是否正在发布。 */
  isPublishing: () => boolean
  /** Bind and release the current evidence reservation before exposing it. */
  bindEvidenceDestination: (recordId: string) => boolean
  releaseEvidenceDestination: (recordId?: string) => void
  closeForCleanup: () => void
  /** 把已可引用的附件加入草稿；不改变冲突状态。 */
  addAttachment: (attachmentId: string) => void
  /** 打开归档 / 取消归档确认；只在阅读态、记录就绪且服务端允许该动作时生效。 */
  openLifecycle: (action: RecordLifecycleAction) => void
  /** 关闭确认；提交、回读或待重查期间无效。 */
  cancelLifecycle: () => void
  /** 提交已确认的动作，随后以新读取的记录详情为准。 */
  confirmLifecycle: () => void
  /** 状态暂无法确认时只重新读取记录详情，不再发出写入。 */
  recheckLifecycle: () => void
}

/** 待保存证据在发布时需要的部分：采集意图与其绑定的记录 ID、有效期；新记录还带首次预览的服务端预留。 */
export type PublishEvidence = Readonly<{
  record_id: string
  capture_intent_id: string
  valid_until: string
  allocation?: RecordAllocation
}>

type BoundPublication = Extract<PendingRecordPublication, { phase: 'bound' }>

type LifecycleOutcome = 'committed' | 'unknown' | 'rejected' | 'denied'
type LifecycleAttempt = RecordLifecycleOperation & Readonly<{
  /** 已发出请求的幂等键：只有记录仍与 origin 一致时才可原样重试。 */
  key: string | null
  origin: RecordDetail | null
  body: RecordLifecycleBasis | null
  outcome: LifecycleOutcome | null
}>

// 依据所需的记录头：修订、锁版本、授权代次与生命周期都不变才算同一状态。
function sameRecordHead(latest: RecordDetail, origin: RecordDetail): boolean {
  return latest.current_revision_id === origin.current_revision_id && latest.lock_version === origin.lock_version
    && latest.authorization_epoch === origin.authorization_epoch && latest.lifecycle === origin.lifecycle
}

function sameLifecycleBasis(latest: RecordDetail, origin: RecordDetail, action: RecordLifecycleAction): boolean {
  return sameRecordHead(latest, origin) && latest.capabilities[action] === origin.capabilities[action]
}

/** 结果未确认、确认框已被关闭的请求：同一工作区内按同一依据再次打开时沿用它的幂等键。 */
type RetainedLifecycleAttempt = Readonly<{ action: RecordLifecycleAction; key: string; origin: RecordDetail; body: RecordLifecycleBasis | null }>

const LIFECYCLE_RETRY_MESSAGE = '上次请求结果未确认，记录未变化；再次确认会沿用同一请求重试'
const LIFECYCLE_STALE_MESSAGE = '记录状态已更新，请按当前状态操作'
const LIFECYCLE_RECONFIRM_MESSAGE = '记录已有更新，请重新确认'

function lifecycleOutcome(error: unknown): LifecycleOutcome {
  if (isClosedError(error)) return 'denied'
  // 响应丢失、服务端失败或同一请求仍在处理：请求可能已生效，先回读再决定能否原样重试。
  if (!(error instanceof ApiError) || error.status >= 500 || error.code === 'record_operation_in_progress') return 'unknown'
  return 'rejected'
}

const AUTOSAVE_MS = 2000
const EVIDENCE_EXPIRED_MESSAGE = '有证据预览已过期，请移除后重新采集'
const PUBLICATION_RESUMING_MESSAGE = '正在确认上次发布结果'

function isClosedError(error: unknown): boolean {
  return error instanceof ApiError && (error.status === 403 || error.status === 404 || error.status === 410)
}

function isDraftConflict(error: unknown): boolean {
  return Boolean(error instanceof ApiError && error.recovery && typeof error.recovery === 'object' && 'server_draft' in error.recovery)
}

// 锁版本或授权代次推进时后端只返回错误码、不带 recovery，同样要重新读取当前头让用户确认。
function isRevisionConflict(error: unknown): boolean {
  if (!(error instanceof ApiError) || error.status !== 409) return false
  return error.code === 'record_revision_conflict'
    || Boolean(error.recovery && typeof error.recovery === 'object' && 'server_revision_id' in error.recovery)
}

function newIdempotencyKey(): string {
  return crypto.randomUUID()
}

function workspaceIdentity(mode: RecordWorkspaceMode, recordId?: string, revisionId?: string, draftId?: string): string {
  return `${mode}\0${recordId ?? ''}\0${revisionId ?? ''}\0${draftId ?? ''}`
}

function errorMessage(error: unknown, fallback: string): string {
  // 草稿名下附件仍在安全检查时后端暂不清理草稿，稍后重试即可。
  if (error instanceof ApiError && error.code === 'draft_attachments_busy') return '附件仍在安全检查，请稍后再发布'
  // 发布时会重新采集：来源数据变化、预览过期或来源已不可用都会让预览失效。
  if (error instanceof ApiError && error.code === 'evidence_preview_stale') return '有证据预览已失效（过期或来源数据已变化），请移除后重新采集'
  return error instanceof Error ? error.message : fallback
}

export function useRecordDraft(options: {
  mode: RecordWorkspaceMode
  recordId?: string
  revisionId?: string
  draftId?: string
  userId: string
  store?: DraftBufferStore
  seedSubjects?: readonly RecordSubjectReference[]
  onSecurityClose?: () => void
  loadEnabled?: boolean
}): { state: RecordWorkspaceState; commands: RecordWorkspaceCommands } {
  const store = useMemo(() => options.store ?? openIndexedDBDraftBuffer(), [options.store])
  const bufferRecordId = draftBufferRecordId(options.recordId, options.seedSubjects, options.mode === 'new' ? options.draftId : undefined)
  const [status, setStatus] = useState<RecordWorkspaceStatus>(
    options.mode === 'new' || options.recordId ? 'loading' : 'empty',
  )
  const [payload, setPayload] = useState<RecordDraftPayload>(() => {
    const base = emptyRecordDraftPayload(options.userId)
    if (options.mode !== 'new' || !options.seedSubjects?.length) return base
    return { ...base, subjects: [...options.seedSubjects] }
  })
  const [record, setRecord] = useState<RecordDetail | null>(null)
  const [revision, setRevision] = useState<RecordRevision | null>(null)
  const [draft, setDraft] = useState<RecordDraft | null>(null)
  const [dirty, setDirty] = useState(false)
  const [saving, setSaving] = useState(false)
  const publishScope = `${options.userId}\0${workspaceIdentity(options.mode, options.recordId, options.revisionId, options.draftId)}\0${bufferRecordId}`
  const [publishingScope, setPublishingScope] = useState<string | null>(null)
  const publishing = publishingScope === publishScope
  const [publicationPending, setPublicationPending] = useState(false)
  const [message, setMessage] = useState('')
  const [conflictPayload, setConflictPayload] = useState<RecordDraftPayload | null>(null)
  const [conflictServer, setConflictServer] = useState<RecordDraftPayload | null>(null)
  const [publishedRecordId, setPublishedRecordId] = useState<string | null>(null)
  const [restoredToRecordId, setRestoredToRecordId] = useState<string | null>(null)
  const [lifecycleState, setLifecycleState] = useState<{ scope: string; operation: RecordLifecycleOperation } | null>(null)
  // 生命周期操作的同步依据与守卫：守卫覆盖提交与随后的回读，迟到结果按令牌丢弃。
  const lifecycleRef = useRef<LifecycleAttempt | null>(null)
  const lifecycleBusyRef = useRef<object | null>(null)
  const retainedLifecycleRef = useRef<RetainedLifecycleAttempt | null>(null)
  // 生命周期结果提示与其依据：之后读到的记录头变化时，提示已过时、需要清掉。
  const lifecycleNoticeRef = useRef<{ message: string; basis: RecordDetail } | null>(null)
  const saveChainRef = useRef(Promise.resolve())
  const restoreKeyRef = useRef<string | null>(null)
  const closedRef = useRef(false)
  const mountedRef = useRef(true)
  const payloadRef = useRef(payload)
  const draftRef = useRef(draft)
  const recordRef = useRef(record)
  const dirtyRef = useRef(dirty)
  const generationRef = useRef(0)
  const bufferIdentityRef = useRef(bufferRecordId)
  const bufferDraftRef = useRef(options.draftId)
  const bufferUserRef = useRef(options.userId)
  const bufferWorkspaceRef = useRef<{ key: string; scope: DraftWriteScope } | null>(null)
  const bufferSnapshotRef = useRef<UnsyncedDraft | null>(null)
  const securityRef = useRef<RecordSecurityController | null>(null)
  const destinationsRef = useRef<{ publication?: string; evidence?: string }>({})
  // 本地编辑所依据的记录头：创建草稿与发布的默认基准。后台刷新与冲突读取只更新展示，不改它。
  const baseRef = useRef<RecordDetail | null>(null)
  // 记录读取序号：较早发出的读取晚到时不能覆盖更新的展示。
  const recordLoadRef = useRef(0)
  // Opaque revision failures require a fresh authorization check before the editor can reopen.
  const authorizationReadbackRef = useRef<object | null>(null)
  const authorizationReadbackGenerationRef = useRef(0)
  // 冲突解决器打开期间为真：服务端保存一律暂停（含定时器已触发、仍在保存链上排队的自动保存），
  // 本地缓冲照常写入。用户解决或关闭冲突后才恢复。
  const conflictOpenRef = useRef(false)
  const conflictBasisRef = useRef<Pick<UnsyncedDraft, 'draftId' | 'etag'> | null>(null)
  const unconfirmedBufferConflictRef = useRef(false)
  // 发布进行中为真：上传入口据此拒绝，避免附件挂到正被发布消费的草稿上。
  const publishingRef = useRef(false)
  const publicationSaveOwnerRef = useRef<object | null>(null)
  // 修订冲突时加载到、等待用户处理的服务端头；用户解决冲突后才成为确认头。
  const pendingHeadRef = useRef<RecordDetail | null>(null)
  // 用户在冲突解决器里确认过的头：下一次保存把草稿原子改到它上面，发布也按它的锁版本、
  // 授权代次和证据提交。后台刷新拿到的更新头不会悄悄替代它，头再变由服务端 409 重新打开解决器。
  const confirmedHeadRef = useRef<RecordDetail | null>(null)
  // 新建记录的持久发布状态（与本地缓冲同一条存储记录）。bound 期间编辑、自动保存和附件都暂停。
  const publicationRef = useRef<PendingRecordPublication | null>(null)
  const autoResumeRef = useRef(false)

  useEffect(() => {
    payloadRef.current = payload
    draftRef.current = draft
    recordRef.current = record
    dirtyRef.current = dirty
  }, [dirty, draft, payload, record])

  const onSecurityClose = options.onSecurityClose
  const emptyShell = useCallback((nextStatus: Extract<RecordWorkspaceStatus, 'error' | 'revoked' | 'empty'>, nextMessage: string) => {
    generationRef.current += 1
    authorizationReadbackRef.current = null
    bufferWorkspaceRef.current = null
    if (nextStatus === 'revoked' || nextStatus === 'empty') {
      closedRef.current = true
    }
    draftRef.current = null
    recordRef.current = null
    baseRef.current = null
    conflictOpenRef.current = false
    unconfirmedBufferConflictRef.current = false
    pendingHeadRef.current = null
    confirmedHeadRef.current = null
    destinationsRef.current = {}
    publicationRef.current = null
    lifecycleRef.current = null
    lifecycleBusyRef.current = null
    retainedLifecycleRef.current = null
    lifecycleNoticeRef.current = null
    publishingRef.current = false
    publicationSaveOwnerRef.current = null
    const nextPayload = emptyRecordDraftPayload(options.userId)
    payloadRef.current = nextPayload
    dirtyRef.current = false
    if (!mountedRef.current) return
    setRecord(null)
    setRevision(null)
    setDraft(null)
    setPayload(nextPayload)
    setDirty(false)
    setConflictPayload(null)
    setConflictServer(null)
    setPublishedRecordId(null)
    setRestoredToRecordId(null)
    setSaving(false)
    setPublishingScope(null)
    setPublicationPending(false)
    setStatus(nextStatus)
    setMessage(nextMessage)
    setLifecycleState(null)
    if (nextStatus === 'revoked' || nextStatus === 'empty') onSecurityClose?.()
  }, [onSecurityClose, options.userId])

  const bindDestination = useCallback((owner: 'publication' | 'evidence', recordId: string): boolean => {
    const controller = securityRef.current
    const other = owner === 'publication' ? destinationsRef.current.evidence : destinationsRef.current.publication
    if (closedRef.current || !mountedRef.current || !controller || controller.lease.userId !== options.userId || (other && other !== recordId)) return false
    const previous = destinationsRef.current[owner]
    if (previous && previous !== recordId) return false
    if (!controller.bindRecordId(recordId)) return false
    destinationsRef.current[owner] = recordId
    return true
  }, [options.userId])

  const releaseDestination = useCallback((owner: 'publication' | 'evidence', expected?: string) => {
    if (expected && destinationsRef.current[owner] !== expected) return
    delete destinationsRef.current[owner]
    const remaining = destinationsRef.current.publication ?? destinationsRef.current.evidence
    if (!closedRef.current) securityRef.current?.bindRecordId(remaining ?? options.recordId ?? 'new')
  }, [options.recordId])

  const bindEvidenceDestination = useCallback((recordId: string) => bindDestination('evidence', recordId), [bindDestination])
  const releaseEvidenceDestination = useCallback((recordId?: string) => releaseDestination('evidence', recordId), [releaseDestination])
  const closeForCleanup = useCallback(() => {
    if (securityRef.current && !securityRef.current.lease.revoked) securityRef.current.revoke('cleanup')
    else if (!closedRef.current) emptyShell('empty', '记录访问已撤销')
  }, [emptyShell])

  const bindReservation = useCallback(async (pending: Extract<PendingRecordPublication, { phase: 'reserving' }>) => {
    const workspace = bufferWorkspaceRef.current
    if (!workspace) return null
    await store.validateScopes([workspace.scope])
    const stored = await store.get(workspace.key)
    if (!mountedRef.current || closedRef.current || workspace !== bufferWorkspaceRef.current) return null
    if (JSON.stringify(stored?.publication) !== JSON.stringify(pending)) throw new DraftWriteInvalidatedError()
    const allocation = await createRecordAllocation({ purpose: 'record_create', request_digest: pending.requestDigest }, pending.allocationKey)
    if (!mountedRef.current || closedRef.current || workspace !== bufferWorkspaceRef.current) return null
    if (!bindDestination('publication', allocation.record_id)) return null
    const request = { ...pending.request, record_id: allocation.record_id, allocation }
    const bound: BoundPublication = {
      version: 1, phase: 'bound', idempotencyKey: pending.idempotencyKey,
      publicationDigest: await requestDigest(request), request,
    }
    const targetScope = await store.captureScope(workspace.scope.userId, allocation.record_id)
    await store.validateScopes([workspace.scope, targetScope])
    if (!mountedRef.current || closedRef.current || workspace !== bufferWorkspaceRef.current) return null
    if (!await store.bindPublication(workspace.key, pending, bound, workspace.scope)) throw new DraftWriteInvalidatedError()
    const latest = await store.get(workspace.key)
    await store.validateScopes([workspace.scope, targetScope])
    if (!mountedRef.current || closedRef.current || workspace !== bufferWorkspaceRef.current) return null
    if (!latest || JSON.stringify(latest.publication) !== JSON.stringify(bound)) throw new DraftWriteInvalidatedError()
    publicationRef.current = bound
    registerRecordClientAllocation(workspace.scope.userId, { record_id: allocation.record_id, allocation_id: allocation.allocation_id })
    if (!mountedRef.current || closedRef.current || workspace !== bufferWorkspaceRef.current) return null
    return { bound, payload: latest.payload }
  }, [bindDestination, store])

  const clearLocalBuffer = useCallback(async () => {
    const key = draftBufferKey(options.userId, bufferRecordId)
    if (options.mode !== 'new' || !options.draftId) {
      await store.delete(key)
      return
    }
    const workspace = bufferWorkspaceRef.current
    const snapshot = bufferSnapshotRef.current
    if (!workspace || !snapshot || workspace.key !== key || snapshot.key !== workspace.key) return
    await store.deleteIfUnchanged(snapshot, workspace.scope)
  }, [bufferRecordId, options.draftId, options.mode, options.userId, store])

  const closeAuthorized = useCallback(async (error: unknown) => {
    const nextMessage = errorMessage(error, '记录访问已撤销')
    if (securityRef.current && !securityRef.current.lease.revoked) {
      securityRef.current.revoke('revoke')
    }
    emptyShell('revoked', nextMessage)
    try {
      await clearLocalBuffer()
    } catch {
      // 本地库删除被拒绝或仍未结束时，不得把已撤销的正文写回。
    }
  }, [clearLocalBuffer, emptyShell])

  const reportSaveError = useCallback((error: unknown) => {
    // 撤销或清空之后的迟到失败只能被丢掉。再写 ready 会把已经收起的工作区重新打开。
    if (!mountedRef.current || closedRef.current || authorizationReadbackRef.current) return
    setStatus((current) => {
      if (closedRef.current || current === 'revoked' || current === 'empty') return current
      return current === 'conflict' ? 'conflict' : 'ready'
    })
    setMessage(errorMessage(error, '草稿暂不可用'))
  }, [])

  useEffect(() => {
    mountedRef.current = true
    const controller = createRecordSecurityController(options.recordId ?? 'new', options.userId, record?.authorization_epoch ?? 0, (reason) => {
      emptyShell(reason === 'visibility' || reason === 'revoke' ? 'revoked' : 'empty', '记录访问已撤销')
      if (reason !== 'cleanup' && reason !== 'logout') void clearLocalBuffer().catch(() => undefined)
    }, { workspaceId: bufferRecordId })
    securityRef.current = controller
    return () => {
      mountedRef.current = false
      securityRef.current = null
      controller.dispose()
    }
  }, [bufferRecordId, clearLocalBuffer, emptyShell, options.recordId, options.userId, record?.authorization_epoch])

  const workspaceIdentityRef = useRef(workspaceIdentity(options.mode, options.recordId, options.revisionId, options.draftId))
  const workspaceUserRef = useRef(options.userId)
  useLayoutEffect(() => {
    workspaceIdentityRef.current = workspaceIdentity(options.mode, options.recordId, options.revisionId, options.draftId)
    workspaceUserRef.current = options.userId
  }, [options.draftId, options.mode, options.recordId, options.revisionId, options.userId])

  // Opening another record reuses this hook, so the closed latch and the restore
  // idempotency key must not survive: otherwise a revoked record would keep every
  // save disabled, and a second restore would replay the first one's key.
  useEffect(() => {
    closedRef.current = false
    restoreKeyRef.current = null
    baseRef.current = null
    conflictOpenRef.current = false
    unconfirmedBufferConflictRef.current = false
    pendingHeadRef.current = null
    confirmedHeadRef.current = null
    destinationsRef.current = {}
    publicationRef.current = null
    autoResumeRef.current = false
    authorizationReadbackRef.current = null
    publishingRef.current = false
    publicationSaveOwnerRef.current = null
    lifecycleRef.current = null
    lifecycleBusyRef.current = null
    retainedLifecycleRef.current = null
    lifecycleNoticeRef.current = null
    recordLoadRef.current += 1
  }, [options.draftId, options.mode, options.recordId, options.revisionId, options.userId, bufferRecordId])

  useEffect(() => {
    if (bufferIdentityRef.current === bufferRecordId && bufferUserRef.current === options.userId && bufferDraftRef.current === options.draftId) return
    bufferDraftRef.current = options.draftId
    bufferIdentityRef.current = bufferRecordId
    bufferUserRef.current = options.userId
    bufferWorkspaceRef.current = null
    generationRef.current += 1
    const next = emptyRecordDraftPayload(options.userId)
    if (options.mode === 'new' && options.seedSubjects?.length) next.subjects = [...options.seedSubjects]
    payloadRef.current = next
    draftRef.current = null
    recordRef.current = null
    dirtyRef.current = false
    setPayload(next)
    setDraft(null)
    setRecord(null)
    setRevision(null)
    setDirty(false)
    setConflictPayload(null)
    setConflictServer(null)
    setPublishedRecordId(null)
    setRestoredToRecordId(null)
    setPublicationPending(false)
    setStatus('loading')
    setMessage('')
  }, [bufferRecordId, options.draftId, options.mode, options.seedSubjects, options.userId])



  useEffect(() => {
    if (options.mode === 'new' && options.loadEnabled === false) return
    let active = true
    const loadGeneration = generationRef.current
    const applyBuffered = (buffered: UnsyncedDraft | undefined, overwriteLocal = false) => {
      if (!buffered || closedRef.current) return false
      if (!overwriteLocal && (dirtyRef.current || generationRef.current !== loadGeneration)) return false
      payloadRef.current = buffered.payload
      setPayload(buffered.payload)
      setDirty(true)
      dirtyRef.current = true
      return true
    }

    const scopePromise = store.captureScope(options.userId, options.recordId)
    const initialize = async () => {
      const scope = await scopePromise
      await store.initialize()
      if (options.mode === 'new' && options.draftId) await store.claimLegacyDraft(options.draftId, scope)
      if (!active || !mountedRef.current || closedRef.current) return false
      bufferWorkspaceRef.current = { key: draftBufferKey(options.userId, bufferRecordId), scope }
      return true
    }
    if (options.mode === 'new') {
      void (async () => {
        if (!await initialize()) return
        let buffered = await readUnsyncedDraft(store, draftBufferKey(options.userId, bufferRecordId))
        if (!active || !mountedRef.current || closedRef.current) return
        if (buffered && buffered.userId !== options.userId) throw new DraftWriteInvalidatedError()
        bufferSnapshotRef.current = buffered ?? null
        if (buffered?.publication?.phase === 'reserving') {
          const pending = buffered.publication
          publicationRef.current = pending
          try {
            const resolved = await bindReservation(pending)
            if (!resolved || !active || !mountedRef.current || closedRef.current) return
            buffered = { ...buffered, publication: resolved.bound, payload: resolved.payload }
          } catch (error) {
            if (error instanceof DraftWriteInvalidatedError) throw error
            if (active && mountedRef.current && !closedRef.current) {
              autoResumeRef.current = true
              setPublicationPending(true)
              setStatus('ready')
              setMessage(unresolvedPublicationMessage(error, '发布'))
            }
            return
          }
        }
        // Install the destination guard before validating or exposing stored content.
        const target = boundPublication(buffered)?.request.record_id
        if (target) {
          if (!bindDestination('publication', target)) return
          const workspace = bufferWorkspaceRef.current
          if (!workspace) return
          const targetScope = await store.captureScope(options.userId, target)
          await store.validateScopes([workspace.scope, targetScope])
          const latest = await store.get(workspace.key)
          await store.validateScopes([workspace.scope, targetScope])
          if (!active || !mountedRef.current || closedRef.current || workspace !== bufferWorkspaceRef.current) return
          if (JSON.stringify(latest?.publication) !== JSON.stringify(buffered?.publication)) throw new DraftWriteInvalidatedError()
        }
        // 未决发布先于自动保存、草稿和证据有效期判断恢复。
        const pending = buffered?.publication
        if (buffered && pending) {
          publicationRef.current = pending
          payloadRef.current = buffered.payload
          dirtyRef.current = false
          setPayload(buffered.payload)
          setDirty(false)
          setPublicationPending(true)
          setMessage(PUBLICATION_RESUMING_MESSAGE)
          setStatus('ready')
          return
        }
        if (options.draftId) {
          const selected = await getRecordDraft(options.draftId)
          if (!active || !mountedRef.current || closedRef.current || generationRef.current !== loadGeneration) return
          if (selected.draft_id !== options.draftId || selected.record_id) throw new Error('草稿不可用于新建记录')
          draftRef.current = selected
          setDraft(selected)
          if (buffered && (buffered.draftId !== selected.draft_id || buffered.etag !== selected.etag)) {
            payloadRef.current = buffered.payload
            dirtyRef.current = true
            conflictOpenRef.current = true
            unconfirmedBufferConflictRef.current = true
            conflictBasisRef.current = { ...(buffered.draftId !== undefined && { draftId: buffered.draftId }), ...(buffered.etag !== undefined && { etag: buffered.etag }) }
            setPayload(buffered.payload)
            setDirty(true)
            setConflictPayload(buffered.payload)
            setConflictServer(selected.payload)
            setStatus('conflict')
            return
          }
          if (!applyBuffered(buffered)) {
            payloadRef.current = selected.payload
            setPayload(selected.payload)
          }
        } else {
          applyBuffered(buffered)
        }
        setStatus('ready')
      })().catch((error: unknown) => {
        if (!active) return
        if (isClosedError(error) || error instanceof DraftWriteInvalidatedError) void closeAuthorized(error)
        else emptyShell('error', errorMessage(error, '本地草稿暂不可用'))
      })
      return () => {
        active = false
      }
    }
    const recordId = options.recordId
    if (!recordId) {
      void scopePromise.catch(() => undefined)
      return
    }

    const load = async () => {
      if (!await initialize()) return
      if (options.mode === 'revision' && options.revisionId) {
        const [loaded, historical] = await Promise.all([
          getRecord(recordId),
          getRecordRevision(recordId, options.revisionId),
        ])
        if (!active || !mountedRef.current || closedRef.current) return
        setRecord(loaded)
        recordRef.current = loaded
        setRevision(historical)
        const nextPayload = payloadFromRevision(historical)
        payloadRef.current = nextPayload
        setPayload(nextPayload)
        setStatus('ready')
        return
      }

      const loaded = await getRecord(recordId)
      if (!active || !mountedRef.current || closedRef.current) return
      if (options.mode === 'edit' && (loaded.lifecycle !== 'active' || !loaded.capabilities.update || !loaded.capabilities.draft)) {
        closedRef.current = true
        emptyShell('error', '记录当前不可编辑；本地未同步草稿已保留。')
        return
      }
      setRecord(loaded)
      recordRef.current = loaded
      baseRef.current = loaded
      setRevision(loaded.current)

      if (options.mode === 'read') {
        const nextPayload = payloadFromRevision(loaded.current)
        payloadRef.current = nextPayload
        setPayload(nextPayload)
        setDraft(null)
        draftRef.current = null
        setDirty(false)
        dirtyRef.current = false
        setStatus('ready')
        return
      }

      // The drafts endpoint has no per-record filter, so this reads the API maximum.
      // A record whose draft falls outside that page keeps its local buffer and
      // surfaces a draft conflict on save rather than losing unsynced work.
      const drafts = await listRecordDrafts({ limit: 100 }).catch((error: unknown) => {
        if (isClosedError(error)) throw error
        return { items: [] }
      })
      const buffered = await readUnsyncedDraft(store, draftBufferKey(options.userId, bufferRecordId))
      if (!active || !mountedRef.current || closedRef.current) return
      bufferSnapshotRef.current = buffered ?? null
      const listedDraft = drafts.items.find((item) => item.record_id === recordId) ?? null
      const fetchedDraft = !listedDraft && buffered?.draftId
        ? await getRecordDraft(buffered.draftId).catch((error: unknown) => {
          if (isClosedError(error)) throw error
          return null
        })
        : null
      const serverDraft = listedDraft ?? fetchedDraft
      if (!active || !mountedRef.current || closedRef.current || generationRef.current !== loadGeneration || dirtyRef.current) return
      if (fetchedDraft && (fetchedDraft.draft_id !== buffered?.draftId || fetchedDraft.record_id !== recordId)) {
        throw new Error('草稿与当前记录不匹配；本地未同步草稿已保留。')
      }

      if (serverDraft) {
        draftRef.current = serverDraft
        setDraft(serverDraft)
      }
      if (buffered && serverDraft && (buffered.draftId !== serverDraft.draft_id || buffered.etag !== serverDraft.etag)) {
        if (!applyBuffered(buffered)) return
        conflictOpenRef.current = true
        unconfirmedBufferConflictRef.current = true
        conflictBasisRef.current = { ...(buffered.draftId !== undefined && { draftId: buffered.draftId }), ...(buffered.etag !== undefined && { etag: buffered.etag }) }
        setConflictPayload(buffered.payload)
        setConflictServer(serverDraft.payload)
        setStatus('conflict')
        return
      }
      // This store contains unsynced work, not a server cache. Wall-clock order
      // cannot prove it was saved, particularly across devices with skewed clocks.
      if (buffered && applyBuffered(buffered)) {
        setStatus('ready')
        return
      }
      if (!active || !mountedRef.current || closedRef.current || generationRef.current !== loadGeneration || dirtyRef.current) return
      const nextPayload = serverDraft ? serverDraft.payload : payloadFromRevision(loaded.current)
      payloadRef.current = nextPayload
      setPayload(nextPayload)
      setDirty(false)
      dirtyRef.current = false
      setStatus('ready')
    }

    load().catch((error: unknown) => {
      if (!active) return
      if (isClosedError(error) || error instanceof DraftWriteInvalidatedError) {
        void closeAuthorized(error)
        return
      }
      emptyShell('error', errorMessage(error, '记录工作区暂不可用'))
    })
    return () => {
      active = false
    }
  }, [bindDestination, bindReservation, bufferRecordId, closeAuthorized, emptyShell, options.draftId, options.loadEnabled, options.mode, options.recordId, options.revisionId, options.userId, store])

  const patchPayload = useCallback((patch: Partial<RecordDraftPayload>) => {
    if (closedRef.current || !bufferWorkspaceRef.current || publicationRef.current || publishingRef.current || authorizationReadbackRef.current || unconfirmedBufferConflictRef.current) return
    // 编辑会把状态置回 ready、关掉解决器，等同关闭冲突。
    conflictOpenRef.current = false
    pendingHeadRef.current = null
    generationRef.current += 1
    setPayload((current) => {
      const next = { ...current, ...patch }
      payloadRef.current = next
      return next
    })
    setDirty(true)
    dirtyRef.current = true
    setStatus('ready')
    setMessage('')
  }, [])

  const persistUnsynced = useCallback(async (next: RecordDraftPayload, generation: number) => {
    const persistIdentity = bufferRecordId
    const key = draftBufferKey(options.userId, persistIdentity)
    const workspace = bufferWorkspaceRef.current
    if (!workspace || workspace.key !== key) return
    const stale = () => closedRef.current || Boolean(publicationRef.current) || workspace !== bufferWorkspaceRef.current || generation !== generationRef.current || !dirtyRef.current
    if (stale()) return
    const run = saveChainRef.current.then(async () => {
      if (stale()) return
      const value: UnsyncedDraft = {
        key,
        userId: options.userId,
        payload: next,
        updatedAt: Date.now(),
        ...(options.recordId ? { recordId: options.recordId } : {}),
        ...(conflictOpenRef.current && conflictBasisRef.current ? conflictBasisRef.current : draftRef.current ? { draftId: draftRef.current.draft_id, etag: draftRef.current.etag } : {}),
      }
      await writeUnsyncedDraft(store, value, workspace.scope)
      if (workspace === bufferWorkspaceRef.current) bufferSnapshotRef.current = value
      if (stale() && persistIdentity === bufferIdentityRef.current) {
        if (options.mode === 'new' && options.draftId) await store.deleteIfUnchanged(value, workspace.scope)
        else await store.delete(key)
      }
    })
    saveChainRef.current = run.then(() => undefined, () => undefined)
    return run
  }, [bufferRecordId, options.draftId, options.mode, options.recordId, options.userId, store])

  const applyDraftConflict = useCallback((error: unknown) => {
    if (authorizationReadbackRef.current) return
    // 先于挂载判断置位：即使页面已卸载，排在保存链上的自动保存也不能拿服务端新 ETag 覆盖对方草稿。
    conflictBasisRef.current = draftRef.current ? { draftId: draftRef.current.draft_id, etag: draftRef.current.etag } : {}
    conflictOpenRef.current = true
    // 解决器改为展示服务端草稿：之前读到的待确认头不再可见，不能随草稿合并一起被确认。
    pendingHeadRef.current = null
    const recovery = error instanceof ApiError && error.recovery && typeof error.recovery === 'object' && 'server_draft' in error.recovery
      ? error.recovery as { server_draft: RecordDraft }
      : null
    if (recovery?.server_draft) {
      draftRef.current = recovery.server_draft
      if (mountedRef.current) {
        setDraft(recovery.server_draft)
        setConflictServer(recovery.server_draft.payload)
      }
    }
    if (mountedRef.current) {
      setConflictPayload(payloadRef.current)
      setStatus('conflict')
    }
  }, [])

  const applyRevisionConflict = useCallback(async () => {
    if (authorizationReadbackRef.current) return
    const readbackGeneration = authorizationReadbackGenerationRef.current
    const workspace = bufferWorkspaceRef.current
    if (options.recordId) {
      const loadSeq = ++recordLoadRef.current
      let latest: RecordDetail
      try {
        latest = await getRecord(options.recordId)
      } catch (loadError) {
        if (authorizationReadbackRef.current || readbackGeneration !== authorizationReadbackGenerationRef.current
          || workspace !== bufferWorkspaceRef.current) return
        if (isClosedError(loadError)) {
          await closeAuthorized(loadError)
          return
        }
        // 读不到新头就没有可确认的对象：不打开解决器，提示稍后重试，下次发布会重新进入冲突。
        if (!closedRef.current) reportSaveError(new Error('记录已有新修订，暂时无法读取，请稍后重试'))
        return
      }
      if (authorizationReadbackRef.current || readbackGeneration !== authorizationReadbackGenerationRef.current
        || workspace !== bufferWorkspaceRef.current) return
      conflictOpenRef.current = true
      if (closedRef.current || !mountedRef.current) return
      pendingHeadRef.current = latest
      if (loadSeq === recordLoadRef.current) {
        setRecord(latest)
        recordRef.current = latest
        setRevision(latest.current)
      }
      // 解决器展示的服务端内容与待确认头是同一份快照，后台刷新不会把两者拆开。
      setConflictServer(payloadFromRevision(latest.current))
    }
    conflictOpenRef.current = true
    if (closedRef.current || !mountedRef.current) return
    setConflictPayload(payloadRef.current)
    setStatus('conflict')
  }, [closeAuthorized, options.recordId, reportSaveError])

  const saveDraft = useCallback(async (owner: 'ordinary' | object): Promise<RecordDraft | undefined> => {
    const workspace = bufferWorkspaceRef.current
    if (!workspace || options.mode === 'read' || options.mode === 'revision' || closedRef.current || conflictOpenRef.current
      || publicationRef.current || authorizationReadbackRef.current
      || (owner === 'ordinary' ? publishingRef.current : !publishingRef.current || owner !== publicationSaveOwnerRef.current)) return
    const run = saveChainRef.current.then(async (): Promise<RecordDraft | undefined> => {
      if (workspace !== bufferWorkspaceRef.current || closedRef.current || conflictOpenRef.current || publicationRef.current || authorizationReadbackRef.current
        || (owner === 'ordinary' ? publishingRef.current : !publishingRef.current || owner !== publicationSaveOwnerRef.current)) return
      const generation = generationRef.current
      const readbackGeneration = authorizationReadbackGenerationRef.current
      const readbackStarted = () => Boolean(authorizationReadbackRef.current) || readbackGeneration !== authorizationReadbackGenerationRef.current
      setSaving(true)
      try {
        const current = payloadRef.current
        const existing = draftRef.current
        const matchingBuffer = options.mode === 'new' && options.draftId ? bufferSnapshotRef.current : null
        const head = confirmedHeadRef.current ?? baseRef.current
        const rebaseTo = existing?.record_id && confirmedHeadRef.current
          && existing.base_revision_id !== confirmedHeadRef.current.current_revision_id
          ? confirmedHeadRef.current.current_revision_id
          : undefined
        const next = existing
          ? await patchRecordDraft(existing.draft_id, rebaseTo ? { payload: current, base_revision_id: rebaseTo } : { payload: current }, existing.etag)
          : await createRecordDraft(options.recordId && head
            ? { record_id: options.recordId, base_revision_id: head.current_revision_id, payload: current }
            : { payload: current })
        if (closedRef.current || workspace !== bufferWorkspaceRef.current || readbackStarted()) return
        if (generation === generationRef.current) {
          if (options.mode === 'new' && options.draftId) {
            if (matchingBuffer?.key === workspace.key) await store.deleteIfUnchanged(matchingBuffer, workspace.scope)
          } else {
            await store.delete(workspace.key)
          }
        }
        if (closedRef.current || workspace !== bufferWorkspaceRef.current || readbackStarted()) {
          if (closedRef.current) draftRef.current = null
          return
        }
        draftRef.current = next
        if (mountedRef.current) {
          setDraft(next)
          if (generation === generationRef.current) {
            setDirty(false)
            dirtyRef.current = false
          }
        }
        return next
      } catch (error) {
        if (closedRef.current || workspace !== bufferWorkspaceRef.current || readbackStarted()) return
        if (isRevisionConflict(error)) {
          await applyRevisionConflict()
          return
        }
        if (isDraftConflict(error)) {
          applyDraftConflict(error)
          return
        }
        if (isClosedError(error)) {
          await closeAuthorized(error)
          return
        }
        reportSaveError(error)
        const value: UnsyncedDraft = {
          key: draftBufferKey(options.userId, bufferRecordId),
          userId: options.userId,
          payload: payloadRef.current,
          updatedAt: Date.now(),
          ...(options.recordId ? { recordId: options.recordId } : {}),
          ...(draftRef.current ? { draftId: draftRef.current.draft_id, etag: draftRef.current.etag } : {}),
        }
        await writeUnsyncedDraft(store, value, workspace.scope).then(async () => {
          if (workspace !== bufferWorkspaceRef.current) return
          if (closedRef.current && options.mode === 'new' && options.draftId) await store.deleteIfUnchanged(value, workspace.scope)
          else bufferSnapshotRef.current = value
        }).catch((storageError: unknown) => {
          if (workspace !== bufferWorkspaceRef.current) return
          if (storageError instanceof DraftWriteInvalidatedError) emptyShell('revoked', '记录访问已撤销')
          else reportSaveError(storageError)
        })
      } finally {
        if (mountedRef.current) setSaving(false)
      }
    })
    saveChainRef.current = run.then(() => undefined, () => undefined)
    return run
  }, [applyDraftConflict, applyRevisionConflict, bufferRecordId, closeAuthorized, emptyShell, options.draftId, options.mode, options.recordId, options.userId, reportSaveError, store])

  useEffect(() => {
    return () => {
      if (closedRef.current) return
      if (options.mode === 'read' || options.mode === 'revision') return
      if (!dirtyRef.current || publicationRef.current || publishingRef.current) return
      const workspace = bufferWorkspaceRef.current
      if (!workspace) return
      void writeUnsyncedDraft(store, {
        key: workspace.key,
        userId: workspace.scope.userId,
        payload: payloadRef.current,
        updatedAt: Date.now(),
        ...(workspace.scope.recordId ? { recordId: workspace.scope.recordId } : {}),
        ...(conflictOpenRef.current && conflictBasisRef.current ? conflictBasisRef.current : draftRef.current ? { draftId: draftRef.current.draft_id, etag: draftRef.current.etag } : {}),
      }, workspace.scope).catch(() => undefined)
    }
  }, [bufferRecordId, options.mode, options.recordId, options.userId, store])

  useEffect(() => {
    // 冲突期间仍写本地缓冲；服务端保存由 saveDraft 按 conflictOpenRef 暂停。status 列入依赖，
    // 使解决或关闭冲突后重新排定一次自动保存（冲突期间的定时器可能已经耗尽）。
    if (!dirty || options.mode === 'read' || options.mode === 'revision') return
    const generation = generationRef.current
    const timer = window.setTimeout(() => {
      if (publishingRef.current || publicationRef.current) return
      const workspace = bufferWorkspaceRef.current
      void persistUnsynced(payloadRef.current, generation).then(() => {
        if (workspace === bufferWorkspaceRef.current && !publishingRef.current && !publicationRef.current) return saveDraft('ordinary')
      }).catch((error: unknown) => {
        if (workspace !== bufferWorkspaceRef.current) return
        if (error instanceof DraftWriteInvalidatedError) emptyShell('revoked', '记录访问已撤销')
        else reportSaveError(error)
      })
    }, AUTOSAVE_MS)
    return () => window.clearTimeout(timer)
  }, [dirty, emptyShell, options.mode, payload, persistUnsynced, reportSaveError, saveDraft, status])

  // 原样重发已绑定的新建请求。任何失败都不能证明它没有生效，所以失败只提示、不删除发布状态，
  // 也不进入冲突或撤销流程；真正的撤销由安全控制器和清理事件处理。
  const sendBoundPublication = useCallback(async (pending: BoundPublication): Promise<boolean> => {
    const key = draftBufferKey(options.userId, bufferRecordId)
    const workspace = bufferWorkspaceRef.current
    if (!workspace) return false
    // 退出登录或清理事件可能已在别处删掉这份状态：内存里的副本不得再发出。
    const targetScope = await store.captureScope(workspace.scope.userId, pending.request.record_id)
    await store.validateScopes([workspace.scope, targetScope])
    if (!mountedRef.current || closedRef.current || workspace !== bufferWorkspaceRef.current) return false
    const stored = boundPublication(await store.get(key))
    if (!mountedRef.current || closedRef.current || workspace !== bufferWorkspaceRef.current) return false
    if (JSON.stringify(stored) !== JSON.stringify(pending)) {
      publicationRef.current = null
      if (mountedRef.current) {
        setPublicationPending(false)
        setMessage('本地发布状态已被清理，未再重发')
      }
      return false
    }
    if (!mountedRef.current || closedRef.current || workspace !== bufferWorkspaceRef.current) return false
    try {
      if (await requestDigest(pending.request) !== pending.publicationDigest) throw new Error('本地发布请求摘要不匹配')
      await store.validateScopes([workspace.scope, targetScope])
      const latest = boundPublication(await store.get(key))
      if (!mountedRef.current || closedRef.current || workspace !== bufferWorkspaceRef.current
        || JSON.stringify(latest) !== JSON.stringify(pending)) return false
      const created = await createRecord(pending.request, pending.idempotencyKey)
      if (created.record_id !== pending.request.record_id) throw new Error('发布结果与预留记录不一致')
      const completed = await store.completePublication(key, pending, workspace.scope)
      if (!completed || closedRef.current || workspace !== bufferWorkspaceRef.current) return false
      registerRecordClientTarget(workspace.scope.userId, created.record_id)
      if (closedRef.current || workspace !== bufferWorkspaceRef.current) return false
      publicationRef.current = null
      draftRef.current = null
      dirtyRef.current = false
      if (mountedRef.current) {
        setPublicationPending(false)
        setDraft(null)
        setPublishedRecordId(created.record_id)
        setDirty(false)
        setMessage('')
      }
      return true
    } catch (error) {
      if (error instanceof DraftWriteInvalidatedError) {
        emptyShell('empty', '记录访问已撤销')
        return false
      }
      if (mountedRef.current && !closedRef.current) {
        setStatus((current) => (current === 'revoked' || current === 'empty' ? current : 'ready'))
        const unresolved = unresolvedPublicationMessage(error, '发布')
        const explained = error instanceof ApiError && (error.code === 'draft_attachments_busy' || error.code === 'evidence_preview_stale')
        setMessage(explained ? `${errorMessage(error, '')}；${unresolved}` : unresolved)
      }
      return false
    }
  }, [bufferRecordId, emptyShell, options.userId, store])

  const persistPublication = useCallback(async (publication: PendingRecordPublication, draftValue: Pick<RecordDraft, 'draft_id' | 'etag'>) => {
    const workspace = bufferWorkspaceRef.current
    if (!workspace || closedRef.current) throw new Error('本地发布状态无法保存，暂不能发布')
    if (publication.phase === 'bound' && !bindDestination('publication', publication.request.record_id)) throw new DraftWriteInvalidatedError()
    const targetScope = publication.phase === 'bound' ? await store.captureScope(workspace.scope.userId, publication.request.record_id) : null
    if (closedRef.current || workspace !== bufferWorkspaceRef.current) throw new DraftWriteInvalidatedError()
    // 发出请求前先持久化：丢失响应或刷新后只能凭这份状态重发同一请求。
    await writeUnsyncedDraft(store, {
      key: workspace.key,
      userId: workspace.scope.userId,
      payload: payloadRef.current,
      updatedAt: Date.now(),
      draftId: draftValue.draft_id,
      etag: draftValue.etag,
      publication,
    }, workspace.scope)
    await store.validateScopes(targetScope ? [workspace.scope, targetScope] : [workspace.scope])
    if (closedRef.current || workspace !== bufferWorkspaceRef.current) throw new DraftWriteInvalidatedError()
    if (publication.phase === 'bound') registerRecordClientAllocation(workspace.scope.userId, { record_id: publication.request.record_id, allocation_id: publication.request.allocation.allocation_id })
    if (closedRef.current || workspace !== bufferWorkspaceRef.current) throw new DraftWriteInvalidatedError()
    publicationRef.current = publication
  }, [bindDestination, store])

  const continuePublication = useCallback(async (pending: PendingRecordPublication): Promise<boolean> => {
    if (pending.phase === 'bound') return sendBoundPublication(pending)
    const resolved = await bindReservation(pending)
    if (!resolved) return false
    payloadRef.current = resolved.payload
    if (mountedRef.current && !closedRef.current) setPayload(resolved.payload)
    return sendBoundPublication(resolved.bound)
  }, [bindReservation, sendBoundPublication])

  const publish = useCallback(async (evidence: readonly PublishEvidence[] = [], targetAllocation?: RecordAllocation) => {
    if (publishingRef.current) return false
    const pending = publicationRef.current
    if (pending) {
      publishingRef.current = true
      setPublishingScope(publishScope)
      try {
        return await continuePublication(pending)
      } catch (error) {
        if (error instanceof DraftWriteInvalidatedError) emptyShell('revoked', '记录访问已撤销')
        else if (mountedRef.current && !closedRef.current) setMessage(unresolvedPublicationMessage(error, '发布'))
        return false
      } finally {
        publishingRef.current = false
        if (mountedRef.current) setPublishingScope((current) => current === publishScope ? null : current)
      }
    }
    // 采集意图 15 分钟内有效：过期的不发出去，免得整笔发布被拒。保存草稿可能耗时，正式提交前再查一次。
    const evidenceExpired = () => evidence.some((item) => !(Date.parse(item.valid_until) > Date.now()))
    if (evidenceExpired()) {
      reportSaveError(new Error(EVIDENCE_EXPIRED_MESSAGE))
      return false
    }
    const creating = options.mode === 'new' || !options.recordId
    // 新记录的证据都绑定在首次预览取得的同一个服务端预留上；缺少或不一致时不能另找目标。
    const evidenceAllocation = creating ? evidence[0]?.allocation ?? targetAllocation : undefined
    if (creating && ((targetAllocation && evidenceAllocation && !sameRecordAllocation(targetAllocation, evidenceAllocation))
      || (evidence.length > 0 && (!evidenceAllocation || evidence.some((item) => !item.allocation
        || !sameRecordAllocation(item.allocation, evidenceAllocation) || item.record_id !== evidenceAllocation.record_id))))) {
      reportSaveError(new Error('证据预览缺少同一个服务端记录预留，请移除后重新采集'))
      return false
    }
    if (evidenceAllocation && !bindEvidenceDestination(evidenceAllocation.record_id)) return false
    publishingRef.current = true
    const publicationSaveOwner = {}
    publicationSaveOwnerRef.current = publicationSaveOwner
    const publishWorkspace = bufferWorkspaceRef.current
    const publishIdentity = workspaceIdentityRef.current
    const publishUser = options.userId
    setPublishingScope(publishScope)
    let published = false
    try {
      if (evidenceAllocation) {
        const workspace = bufferWorkspaceRef.current
        if (!workspace) return false
        const targetScope = await store.captureScope(options.userId, evidenceAllocation.record_id)
        await store.validateScopes([workspace.scope, targetScope])
        if (closedRef.current || workspace !== bufferWorkspaceRef.current) return false
      }
      let currentDraft = await saveDraft(publicationSaveOwner)
      // 首次保存失败或进入冲突时不能再补存一次：那会绕过刚打开的冲突解决器继续发布。
      if (currentDraft && dirtyRef.current) currentDraft = await saveDraft(publicationSaveOwner)
      if (!currentDraft) return false
      if (evidenceExpired()) {
        reportSaveError(new Error(EVIDENCE_EXPIRED_MESSAGE))
        return false
      }
      const head = confirmedHeadRef.current ?? baseRef.current
      if (creating) {
        const evidenceItems = evidence.map((item) => ({ capture_intent_id: item.capture_intent_id }))
        const intent = {
          draft_id: currentDraft.draft_id,
          draft_etag: currentDraft.etag,
          ...(evidenceItems.length > 0 ? { evidence_items: evidenceItems } : {}),
        }
        const allocation = evidenceAllocation
        if (!allocation) {
          const digest = await requestDigest({ purpose: 'record_create', ...intent })
          const reservation: PendingRecordPublication = {
            version: 1, phase: 'reserving', allocationKey: crypto.randomUUID(), requestDigest: digest,
            idempotencyKey: crypto.randomUUID(), request: intent,
          }
          await persistPublication(reservation, currentDraft)
          autoResumeRef.current = true
          if (mountedRef.current) setPublicationPending(true)
          try {
            return await continuePublication(reservation)
          } catch (error) {
            if (error instanceof DraftWriteInvalidatedError) emptyShell('revoked', '记录访问已撤销')
            else if (mountedRef.current && !closedRef.current) setMessage(unresolvedPublicationMessage(error, '发布'))
            return false
          }
        }
        const request = { ...intent, record_id: allocation.record_id, allocation }
        const bound: BoundPublication = {
          version: 1,
          phase: 'bound',
          idempotencyKey: crypto.randomUUID(),
          publicationDigest: await requestDigest(request),
          request,
        }
        await persistPublication(bound, currentDraft)
        // 本次发出由这里负责；打开时的自动确认不能再补发一次。
        autoResumeRef.current = true
        if (mountedRef.current) setPublicationPending(true)
        published = await sendBoundPublication(bound)
        return published
      } else if (head) {
        const generation = generationRef.current
        try {
          await createRecordRevision(options.recordId!, {
            draft_id: currentDraft.draft_id,
            draft_etag: currentDraft.etag,
            base_revision_id: head.current_revision_id,
            lock_version: head.lock_version,
            authorization_epoch: head.authorization_epoch,
            // 证据不在草稿里：沿用基准修订的快照，否则新修订会丢掉全部证据。
            evidence_items: [
              ...existingEvidenceItems(head.current),
              ...evidence.map((item) => ({ capture_intent_id: item.capture_intent_id })),
            ],
          }, newIdempotencyKey())
        } catch (error) {
          if (!(error instanceof ApiError && error.status === 404 && error.code === 'resource_not_found')) throw error
          const isCurrent = () => mountedRef.current && !closedRef.current
            && publishWorkspace === bufferWorkspaceRef.current && publishIdentity === workspaceIdentityRef.current
            && publishUser === workspaceUserRef.current
          if (!isCurrent() || !publishWorkspace) return false
          if (generation !== generationRef.current) {
            await closeAuthorized(error)
            return false
          }
          const readback = {}
          authorizationReadbackGenerationRef.current += 1
          authorizationReadbackRef.current = readback
          const loadSeq = ++recordLoadRef.current
          setStatus('loading')
          let latest: RecordDetail
          try {
            latest = await getRecord(options.recordId!)
          } catch {
            if (isCurrent() && authorizationReadbackRef.current === readback) await closeAuthorized(error)
            return false
          }
          if (!isCurrent() || authorizationReadbackRef.current !== readback) return false
          if (!latest || generation !== generationRef.current || loadSeq !== recordLoadRef.current || latest.record_id !== options.recordId
            || latest.lifecycle !== 'active' || !latest.capabilities?.update || !latest.capabilities?.draft
            || latest.current_revision_id !== head.current_revision_id || latest.current?.revision_id !== head.current_revision_id
            || latest.current?.record_id !== options.recordId || latest.lock_version !== head.lock_version
            || latest.authorization_epoch !== head.authorization_epoch) {
            await closeAuthorized(error)
            return false
          }
          try {
            await store.validateScopes([publishWorkspace.scope])
          } catch {
            if (isCurrent() && authorizationReadbackRef.current === readback) await closeAuthorized(error)
            return false
          }
          if (!isCurrent() || authorizationReadbackRef.current !== readback) return false
          if (generation !== generationRef.current || loadSeq !== recordLoadRef.current) {
            await closeAuthorized(error)
            return false
          }
          authorizationReadbackRef.current = null
          setStatus('ready')
          setMessage('主体或草稿暂不可用，请检查后重试')
          return false
        }
        published = true
        // 发布成功时服务端已在同一事务删除草稿：立刻放下它，不依赖随后的读取成功，
        // 否则读取失败会让上传等入口继续拿到已消费的草稿。
        draftRef.current = null
        if (mountedRef.current) setDraft(null)
        // 发布后的读取最权威：作废此前仍在途的后台读取。
        // 读取返回前授权可能已经撤销。代次、关闭闩和当前身份都不符时，不得把正文写回。
        const refreshGeneration = generationRef.current
        const loadSeq = ++recordLoadRef.current
        const recordId = options.recordId!
        const identity = workspaceIdentityRef.current
        const latest = await getRecord(recordId)
        const currentPublication = !closedRef.current
          && refreshGeneration === generationRef.current
          && loadSeq === recordLoadRef.current
          && identity === workspaceIdentityRef.current
        if (currentPublication) {
          baseRef.current = latest
          pendingHeadRef.current = null
          confirmedHeadRef.current = null
          if (mountedRef.current) {
            setRecord(latest)
            recordRef.current = latest
            setRevision(latest.current)
            const nextPayload = payloadFromRevision(latest.current)
            payloadRef.current = nextPayload
            setPayload(nextPayload)
            setDirty(false)
            dirtyRef.current = false
            setMessage('')
          }
        }
      }
      if (options.mode !== 'new' || !options.draftId) await store.delete(draftBufferKey(options.userId, bufferRecordId))
      return published
    } catch (error) {
      if (isRevisionConflict(error)) {
        await applyRevisionConflict()
        return published
      }
      if (isDraftConflict(error)) {
        applyDraftConflict(error)
        return published
      }
      if (isClosedError(error)) {
        await closeAuthorized(error)
        return published
      }
      if (error instanceof DraftWriteInvalidatedError) {
        emptyShell('revoked', '记录访问已撤销')
        return published
      }
      reportSaveError(error)
      return published
    } finally {
      if (publishWorkspace === bufferWorkspaceRef.current && publishIdentity === workspaceIdentityRef.current && publishUser === workspaceUserRef.current) {
        publishingRef.current = false
        if (publicationSaveOwnerRef.current === publicationSaveOwner) publicationSaveOwnerRef.current = null
        if (mountedRef.current) setPublishingScope((current) => current === publishScope ? null : current)
      }
    }
  }, [applyDraftConflict, applyRevisionConflict, bindEvidenceDestination, bufferRecordId, closeAuthorized, continuePublication, emptyShell, options.draftId, options.mode, options.recordId, options.userId, persistPublication, publishScope, reportSaveError, saveDraft, sendBoundPublication, store])

  // 打开时恢复出的未决发布立即向服务端确认一次；之后的重试由用户点发布触发。
  useEffect(() => {
    if (status !== 'ready' || !publicationPending || autoResumeRef.current) return
    autoResumeRef.current = true
    void publish()
  }, [publicationPending, publish, status])

  const discardPendingPublication = useCallback(async (): Promise<boolean> => {
    const pending = publicationRef.current
    const workspace = bufferWorkspaceRef.current
    if (!pending || !workspace || publishingRef.current || closedRef.current) return false
    let retained: UnsyncedDraft | undefined
    try {
      await store.discardPublication(draftBufferKey(options.userId, bufferRecordId), pending.idempotencyKey)
      retained = await store.get(workspace.key)
      const targetScope = pending.phase === 'bound' ? await store.captureScope(workspace.scope.userId, pending.request.record_id) : null
      await store.validateScopes(targetScope ? [workspace.scope, targetScope] : [workspace.scope])
    } catch (error) {
      if (error instanceof DraftWriteInvalidatedError) closeForCleanup()
      else reportSaveError(error)
      return false
    }
    if (closedRef.current || workspace !== bufferWorkspaceRef.current || publicationRef.current !== pending || !retained || retained.publication) return false
    releaseDestination('publication', pending.phase === 'bound' ? pending.request.record_id : undefined)
    if (closedRef.current || workspace !== bufferWorkspaceRef.current) return false
    publicationRef.current = null
    payloadRef.current = retained.payload
    // 原草稿可能已被那次请求消费：之后按新请求另存新草稿、重新预留。
    draftRef.current = null
    generationRef.current += 1
    dirtyRef.current = true
    if (mountedRef.current) {
      setPayload(retained.payload)
      setPublicationPending(false)
      setDraft(null)
      setDirty(true)
      setMessage('已放弃确认上次发布；它可能已经创建了记录，请在记录列表核对')
    }
    return true
  }, [bufferRecordId, closeForCleanup, options.userId, releaseDestination, reportSaveError, store])

  const restore = useCallback(async (saveReason: string) => {
    const workspace = bufferWorkspaceRef.current
    const generation = generationRef.current
    if (closedRef.current || !workspace || !options.recordId || !options.revisionId ||
      recordRef.current?.lifecycle !== 'active' || !recordRef.current.capabilities.update) return
    restoreKeyRef.current ??= newIdempotencyKey()
    setPublishingScope(publishScope)
    try {
      await restoreRecordRevision(options.recordId, options.revisionId, { save_reason: saveReason }, restoreKeyRef.current)
      if (!mountedRef.current || closedRef.current || workspace !== bufferWorkspaceRef.current || generation !== generationRef.current) return
      const latest = await getRecord(options.recordId)
      if (mountedRef.current && !closedRef.current && workspace === bufferWorkspaceRef.current && generation === generationRef.current) {
        setRecord(latest)
        recordRef.current = latest
        setRestoredToRecordId(options.recordId)
        setMessage('已恢复为新修订')
      }
    } catch (error) {
      if (isClosedError(error)) {
        await closeAuthorized(error)
        return
      }
      reportSaveError(error)
    } finally {
      if (mountedRef.current) setPublishingScope((current) => current === publishScope ? null : current)
    }
  }, [closeAuthorized, options.recordId, options.revisionId, publishScope, reportSaveError])

  const setLifecycle = useCallback((next: LifecycleAttempt | null) => {
    lifecycleRef.current = next
    if (!mountedRef.current) return
    setLifecycleState(next ? {
      scope: publishScope,
      operation: { action: next.action, phase: next.phase, hidden: next.hidden, message: next.message },
    } : null)
  }, [publishScope])

  const showLifecycleNotice = useCallback((text: string, basis: RecordDetail) => {
    lifecycleNoticeRef.current = { message: text, basis }
    setMessage(text)
  }, [])

  // 当前阅读态采用一次权威读取：记录、当前修订与正文来自同一次读取，一起替换；依据已变的提示与保留请求一并作废。
  const applyCurrentReading = useCallback((latest: RecordDetail) => {
    const nextPayload = payloadFromRevision(latest.current)
    baseRef.current = latest
    recordRef.current = latest
    payloadRef.current = nextPayload
    setRecord(latest)
    setRevision(latest.current)
    setPayload(nextPayload)
    const notice = lifecycleNoticeRef.current
    if (notice && !sameRecordHead(latest, notice.basis)) {
      lifecycleNoticeRef.current = null
      setMessage((current) => current === notice.message ? '' : current)
    }
    const retained = retainedLifecycleRef.current
    if (retained && !sameLifecycleBasis(latest, retained.origin, retained.action)) retainedLifecycleRef.current = null
  }, [])

  const openLifecycle = useCallback((action: RecordLifecycleAction) => {
    if (options.mode !== 'read' || status !== 'ready' || closedRef.current || authorizationReadbackRef.current
      || lifecycleRef.current || lifecycleBusyRef.current || !availableLifecycleActions(recordRef.current).includes(action)) return
    const current = recordRef.current
    const retained = retainedLifecycleRef.current
    lifecycleNoticeRef.current = null
    setMessage('')
    // 结果未确认的同一动作、记录仍与原请求依据一致：重新打开仍是那次请求，沿用原幂等键。
    if (current && retained?.action === action && sameLifecycleBasis(current, retained.origin, action)) {
      setLifecycle({ action, phase: 'confirming', hidden: false, message: LIFECYCLE_RETRY_MESSAGE, key: retained.key, origin: retained.origin, body: retained.body, outcome: 'unknown' })
      return
    }
    setLifecycle({ action, phase: 'confirming', hidden: false, message: '', key: null, origin: current, body: null, outcome: null })
  }, [options.mode, setLifecycle, status])

  const cancelLifecycle = useCallback(() => {
    const attempt = lifecycleRef.current
    if (!attempt || attempt.phase !== 'confirming' || attempt.hidden || lifecycleBusyRef.current) return
    // 关闭的只是确认框：已发出但结果未确认的请求仍保留，再次打开时按依据决定能否沿用。
    if (attempt.key && attempt.origin) retainedLifecycleRef.current = { action: attempt.action, key: attempt.key, origin: attempt.origin, body: attempt.body }
    setLifecycle(null)
  }, [setLifecycle])

  // 提交（submit）或只重查：两者都以同一记录的新读取收尾；新读取之前不改动展示的生命周期。
  const runLifecycle = useCallback(async (submit: boolean) => {
    const attempt = lifecycleRef.current
    const recordId = options.recordId
    if (!attempt || !recordId || options.mode !== 'read' || closedRef.current || !mountedRef.current || lifecycleBusyRef.current) return
    if (submit ? attempt.phase !== 'confirming' || attempt.hidden || authorizationReadbackRef.current : attempt.phase !== 'recheck') return
    const { action } = attempt
    let { key, origin, body, outcome, hidden } = attempt
    if (submit) {
      const current = recordRef.current
      if (!current || !availableLifecycleActions(current).includes(action)) {
        setLifecycle(null)
        if (current) showLifecycleNotice(LIFECYCLE_STALE_MESSAGE, current)
        return
      }
      // 原样重试只适用于记录仍与原请求依据一致；否则要求用户重新确认，换新的请求。
      if (origin && !sameLifecycleBasis(current, origin, action)) {
        setLifecycle({ ...attempt, key: null, origin: current, body: null, outcome: null, message: LIFECYCLE_RECONFIRM_MESSAGE })
        return
      }
      if (!key) {
        key = newIdempotencyKey()
        origin = current
        body = { current_revision_id: current.current_revision_id, lock_version: current.lock_version, authorization_epoch: current.authorization_epoch }
      }
      outcome = null
    }
    const token = {}
    lifecycleBusyRef.current = token
    retainedLifecycleRef.current = null
    // 之前发出的后台读取一律作废：它们的成功或失败都早于这次提交 / 重查，不能覆盖随后的回读。
    recordLoadRef.current += 1
    const identity = workspaceIdentityRef.current
    const user = workspaceUserRef.current
    const isCurrent = () => mountedRef.current && !closedRef.current && lifecycleBusyRef.current === token
      && identity === workspaceIdentityRef.current && user === workspaceUserRef.current
    let next: LifecycleAttempt = { ...attempt, key, origin, body, outcome, phase: submit ? 'submitting' : 'rechecking', message: '' }
    setLifecycle(next)
    try {
      if (submit && key) {
        try {
          if (action === 'archive') await archiveRecord(recordId, key)
          else if (action === 'restore') await restoreRecord(recordId, key)
          else if (action === 'trash') await trashRecord(recordId, body!, key)
          else await restoreRecordFromTrash(recordId, body!, key)
          outcome = 'committed'
        } catch (error) {
          if (!isCurrent()) return
          // 401 由统一传输层处理登录失效，不再回读。
          if (error instanceof ApiError && error.status === 401) {
            setLifecycle(null)
            return
          }
          outcome = lifecycleOutcome(error)
        }
        if (!isCurrent()) return
        if (outcome === 'denied') {
          // 资源拒绝或不透明 404：立即收起正文与协作，只有同一记录的新读取才能恢复。
          hidden = true
          authorizationReadbackGenerationRef.current += 1
          authorizationReadbackRef.current = token
          setStatus('loading')
        }
        next = { ...next, outcome, hidden }
        setLifecycle(next)
      }
      const loadSeq = ++recordLoadRef.current
      let latest: RecordDetail
      try {
        latest = await getRecord(recordId)
      } catch (error) {
        if (!isCurrent() || loadSeq !== recordLoadRef.current) return
        if (isClosedError(error)) {
          await closeAuthorized(error)
          return
        }
        setLifecycle({
          ...next,
          phase: 'recheck',
          message: hidden
            ? '暂时无法确认记录访问，正文已收起，请重查状态'
            : outcome === 'committed' ? '操作已提交，但暂时无法读取最新状态，请重查状态' : '暂时无法确认操作结果，请重查状态',
        })
        return
      }
      if (!isCurrent() || loadSeq !== recordLoadRef.current) return
      if (latest.record_id !== recordId || latest.current?.record_id !== recordId || latest.current.revision_id !== latest.current_revision_id) {
        await closeAuthorized(new Error('记录访问已撤销'))
        return
      }
      applyCurrentReading(latest)
      if (hidden) {
        authorizationReadbackRef.current = null
        setStatus('ready')
      }
      const reached = latest.lifecycle === (action === 'archive' ? 'archived' : action === 'trash' ? 'trashed' : 'active')
      if (!reached && outcome !== 'committed' && availableLifecycleActions(latest).includes(action)) {
        const retry = outcome === 'unknown' && origin !== null && sameLifecycleBasis(latest, origin, action)
        setLifecycle({
          action, phase: 'confirming', hidden: false,
          key: retry ? key : null, origin: retry ? origin : latest, body: retry ? body : null, outcome: retry ? outcome : null,
          message: retry ? LIFECYCLE_RETRY_MESSAGE : '记录状态已重新读取，请确认后重新提交',
        })
        return
      }
      setLifecycle(null)
      const successMessage = { archive: '记录已归档', restore: '记录已取消归档', trash: '记录已移入回收站', restore_from_trash: '记录已从回收站恢复' }[action]
      showLifecycleNotice(reached ? successMessage : LIFECYCLE_STALE_MESSAGE, latest)
    } finally {
      if (lifecycleBusyRef.current === token) lifecycleBusyRef.current = null
    }
  }, [applyCurrentReading, closeAuthorized, options.mode, options.recordId, setLifecycle, showLifecycleNotice])

  const revalidateAccess = useCallback(async () => {
    if (closedRef.current) return
    if (options.mode === 'new' && options.draftId && !publicationRef.current) {
      const workspace = bufferWorkspaceRef.current
      const previous = draftRef.current
      if (!workspace || !previous) return
      try {
        const latest = await getRecordDraft(previous.draft_id)
        if (!mountedRef.current || closedRef.current || workspace !== bufferWorkspaceRef.current || previous !== draftRef.current) return
        if (latest.draft_id !== previous.draft_id || latest.record_id) throw new ApiError(403, '草稿访问已撤销')
        if (latest.etag !== previous.etag) {
          draftRef.current = latest
          setDraft(latest)
          if (dirtyRef.current) {
            conflictBasisRef.current = { draftId: previous.draft_id, etag: previous.etag }
            conflictOpenRef.current = true
            setConflictPayload(payloadRef.current)
            setConflictServer(latest.payload)
            setStatus('conflict')
          } else {
            payloadRef.current = latest.payload
            setPayload(latest.payload)
          }
        }
      } catch (error) {
        if (workspace === bufferWorkspaceRef.current && previous === draftRef.current && isClosedError(error)) await closeAuthorized(error)
      }
      return
    }
    if (!options.recordId || options.mode === 'new') return
    // 状态待重查（含正文已收起）时，回到前台或恢复联网走同一只读重查：只读详情、不再发出写入，拒绝时照常收起。
    if (lifecycleRef.current?.phase === 'recheck' && !lifecycleBusyRef.current) {
      await runLifecycle(false)
      return
    }
    if (authorizationReadbackRef.current) return
    // 生命周期操作提交后由它自己的回读确定状态，后台读取不能插队改写。
    if (lifecycleBusyRef.current || (lifecycleRef.current && lifecycleRef.current.phase !== 'confirming')) return
    const loadSeq = ++recordLoadRef.current
    const workspace = bufferWorkspaceRef.current
    try {
      const latest = await getRecord(options.recordId)
      if (!mountedRef.current || closedRef.current || workspace !== bufferWorkspaceRef.current || loadSeq !== recordLoadRef.current) return
      if (options.mode === 'edit' && (latest.lifecycle !== 'active' || !latest.capabilities.update || !latest.capabilities.draft)) {
        closedRef.current = true
        emptyShell('error', '记录当前不可编辑；本地未同步草稿已保留。')
        return
      }
      if (options.mode !== 'read') {
        // 编辑态的正文是草稿、历史修订页展示的是那次修订：只更新记录头。
        setRecord(latest)
        recordRef.current = latest
        return
      }
      applyCurrentReading(latest)
      const attempt = lifecycleRef.current
      if (attempt?.phase !== 'confirming' || attempt.hidden) return
      // 打开中的确认以新读取为准：动作已不可用就关闭，沿用旧请求的依据已变就改为重新确认新请求。
      if (!availableLifecycleActions(latest).includes(attempt.action)) {
        setLifecycle(null)
        showLifecycleNotice(LIFECYCLE_STALE_MESSAGE, latest)
      } else if (attempt.origin && !sameLifecycleBasis(latest, attempt.origin, attempt.action)) {
        setLifecycle({ ...attempt, key: null, origin: latest, body: null, outcome: null, message: LIFECYCLE_RECONFIRM_MESSAGE })
      }
    } catch (error) {
      if (!mountedRef.current || closedRef.current || authorizationReadbackRef.current || workspace !== bufferWorkspaceRef.current || loadSeq !== recordLoadRef.current) return
      if (isClosedError(error)) {
        await closeAuthorized(error)
      }
    }
  }, [applyCurrentReading, closeAuthorized, emptyShell, options.draftId, options.mode, options.recordId, runLifecycle, setLifecycle, showLifecycleNotice])

  useEffect(() => {
    function onPageShow(event: Event) {
      const workspaceAtShow = bufferWorkspaceRef.current
      void (async () => {
        if (closedRef.current) return
        if ('persisted' in event && Boolean((event as { persisted?: boolean }).persisted)) {
          await revalidateAccess()
          if (closedRef.current) return
        }
        if (
          document.visibilityState === 'hidden'
          || dirtyRef.current
          || options.mode === 'read'
          || options.mode === 'revision'
        ) return
        const workspace = bufferWorkspaceRef.current
        if (!workspace || workspace.key !== draftBufferKey(options.userId, bufferRecordId)) return
        const buffered = await readUnsyncedDraft(store, workspace.key)
        if (!mountedRef.current || closedRef.current || workspace !== bufferWorkspaceRef.current || authorizationReadbackRef.current || !buffered || dirtyRef.current || publicationRef.current || buffered.publication) return
        bufferSnapshotRef.current = buffered
        const currentDraft = draftRef.current
        if (currentDraft && (buffered.draftId !== currentDraft.draft_id || buffered.etag !== currentDraft.etag)) {
          unconfirmedBufferConflictRef.current = true
          conflictBasisRef.current = { ...(buffered.draftId !== undefined && { draftId: buffered.draftId }), ...(buffered.etag !== undefined && { etag: buffered.etag }) }
          conflictOpenRef.current = true
          setConflictPayload(buffered.payload)
          setConflictServer(currentDraft.payload)
          setStatus('conflict')
        }
        payloadRef.current = buffered.payload
        setPayload(buffered.payload)
        setDirty(true)
        dirtyRef.current = true
        if (!conflictOpenRef.current) setStatus('ready')
      })().catch((error: unknown) => {
        if (!mountedRef.current || workspaceAtShow !== bufferWorkspaceRef.current) return
        if (error instanceof DraftWriteInvalidatedError) emptyShell('revoked', '记录访问已撤销')
        else reportSaveError(error)
      })
    }
    function onVisibilityChange() {
      if (document.visibilityState !== 'visible' || closedRef.current) return
      void revalidateAccess()
    }
    // Access can be withdrawn while this tab is offline, so regaining the network is
    // the third revalidation trigger next to pageshow and returning to the tab.
    function onOnline() {
      if (closedRef.current) return
      void revalidateAccess()
    }
    window.addEventListener('pageshow', onPageShow)
    document.addEventListener('visibilitychange', onVisibilityChange)
    window.addEventListener('online', onOnline)
    return () => {
      window.removeEventListener('pageshow', onPageShow)
      document.removeEventListener('visibilitychange', onVisibilityChange)
      window.removeEventListener('online', onOnline)
    }
  }, [bufferRecordId, emptyShell, options.mode, options.recordId, options.userId, reportSaveError, revalidateAccess, store])

  useEffect(() => {
    if (!dirty) return
    const onBeforeUnload = (event: BeforeUnloadEvent) => {
      event.preventDefault()
      event.returnValue = ''
    }
    window.addEventListener('beforeunload', onBeforeUnload)
    return () => window.removeEventListener('beforeunload', onBeforeUnload)
  }, [dirty])

  return {
    state: {
      status,
      mode: options.mode,
      payload,
      record,
      revision,
      draft,
      dirty,
      saving,
      publishing,
      publicationPending,
      message,
      conflictPayload,
      conflictServer,
      publishedRecordId,
      restoredToRecordId,
      lifecycle: lifecycleState?.scope === publishScope ? lifecycleState.operation : null,
    },
    commands: {
      patchPayload,
      setBody: (body) => patchPayload({ body_markdown: body }),
      saveDraft: async () => {
        await saveDraft('ordinary')
      },
      publish,
      bindEvidenceDestination,
      releaseEvidenceDestination,
      closeForCleanup,
      discardPendingPublication,
      restore,
      openLifecycle,
      cancelLifecycle,
      confirmLifecycle: () => { void runLifecycle(true) },
      recheckLifecycle: () => { void runLifecycle(false) },
      resolveConflict: (next) => {
        if (closedRef.current || authorizationReadbackRef.current) return
        // 只有已加载服务端新头的修订冲突，解决后才把草稿改到这个头上。
        if (pendingHeadRef.current) {
          confirmedHeadRef.current = pendingHeadRef.current
          pendingHeadRef.current = null
        }
        conflictOpenRef.current = false
        unconfirmedBufferConflictRef.current = false
        setPayload(next)
        payloadRef.current = next
        setConflictPayload(null)
        setConflictServer(null)
        setStatus('ready')
        setDirty(true)
        dirtyRef.current = true
        generationRef.current += 1
      },
      // 冲突未解决、工作区已关闭或新建发布未决时不交出草稿：已有草稿也不行，否则上传会绕过解决器或挂到已消费的草稿上。
      ensureDraft: async () => {
        if (closedRef.current || conflictOpenRef.current || publishingRef.current || publicationRef.current) return undefined
        return draftRef.current ?? saveDraft('ordinary')
      },
      isPublishing: () => publishingRef.current,
      addAttachment: (attachmentId) => {
        if (closedRef.current || authorizationReadbackRef.current || publicationRef.current?.phase === 'bound' || payloadRef.current.attachment_ids.includes(attachmentId)) return
        const next = { ...payloadRef.current, attachment_ids: [...payloadRef.current.attachment_ids, attachmentId] }
        payloadRef.current = next
        setPayload(next)
        // 冲突解决器打开时，本地一侧同样带上新附件，否则确认后会把刚上传的附件丢掉。
        setConflictPayload((current) => current && !current.attachment_ids.includes(attachmentId)
          ? { ...current, attachment_ids: [...current.attachment_ids, attachmentId] }
          : current)
        setDirty(true)
        dirtyRef.current = true
        generationRef.current += 1
      },
      dismissConflict: () => {
        if (closedRef.current || authorizationReadbackRef.current || unconfirmedBufferConflictRef.current) return
        pendingHeadRef.current = null
        conflictOpenRef.current = false
        setConflictPayload(null)
        setConflictServer(null)
        setStatus('ready')
      },
    },
  }
}
