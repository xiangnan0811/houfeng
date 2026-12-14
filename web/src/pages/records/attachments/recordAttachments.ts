import { ApiError } from '../../../lib/apiRequest'
import {
  completeAttachmentUpload,
  createAttachmentUpload,
  getAttachmentMetadata,
  uploadAttachmentContent,
} from '../../../lib/recordsApi'
import type {
  AttachmentMetadata,
  AttachmentUploadCompletion,
  AttachmentUploadSession,
  CreateAttachmentUploadInput,
} from '../../../lib/types'

export type RecordAttachmentQueueStatus =
  | 'queued'
  | 'hashing'
  | 'creating'
  | 'uploading'
  | 'processing'
  | 'available'
  | 'rejected'
  | 'expired'
  | 'failed'
  | 'cancelled'

export type RecordAttachmentQueueItem = Readonly<{
  client_id: string
  file: File
  display_name: string
  media_type: string
  size_bytes: number
  status: RecordAttachmentQueueStatus
  upload_id?: string
  attachment_id?: string
  error?: string
}>

export type RecordAttachmentQueueDependencies = Readonly<{
  newClientID: (file: File) => string
  digestFile: (file: File, signal: AbortSignal) => Promise<string>
  createUpload: (
    input: CreateAttachmentUploadInput,
    signal: AbortSignal,
  ) => Promise<AttachmentUploadSession>
  uploadContent: (
    session: AttachmentUploadSession,
    draftId: string,
    sha256: string,
    content: Blob,
    signal: AbortSignal,
  ) => Promise<void>
  completeUpload: (
    uploadId: string,
    draftId: string,
    signal: AbortSignal,
  ) => Promise<AttachmentUploadCompletion>
  getMetadata: (attachmentId: string, signal: AbortSignal) => Promise<AttachmentMetadata>
  waitForPoll: (delayMs: number, signal: AbortSignal) => Promise<void>
  /** 判断上传会话是否已过期用的当前时间（毫秒）。 */
  now: () => number
}>

export type RecordAttachmentQueueController = Readonly<{
  enqueue: (files: readonly File[]) => string[]
  retry: (clientId: string) => boolean
  cancel: (clientId: string) => boolean
  remove: (clientId: string) => boolean
  getSnapshot: () => RecordAttachmentQueueItem[]
  dispose: () => void
}>

/**
 * 重试时从哪一步接着走：PUT 未确认成功就重发同一正文，PUT 已成功就重发 complete，complete 已成功只继续轮询。
 * 只在内存里保留同源（transport=local）会话，外部预签名地址不留到重试，也不写入任何存储。
 */
type UploadResume = Readonly<{
  session: AttachmentUploadSession
  sha256: string
  stage: 'put' | 'complete' | 'poll'
}>

type QueueEntry = {
  item: RecordAttachmentQueueItem
  generation: number
  abortController: AbortController | null
  resume: UploadResume | null
}

const activeStatuses = new Set<RecordAttachmentQueueStatus>([
  'queued',
  'hashing',
  'creating',
  'uploading',
  'processing',
])

function abortReason(): DOMException {
  return new DOMException('Attachment upload cancelled', 'AbortError')
}

function assertNotAborted(signal: AbortSignal): void {
  if (signal.aborted) throw signal.reason ?? abortReason()
}

async function digestFile(file: File, signal: AbortSignal): Promise<string> {
  assertNotAborted(signal)
  const content = await file.arrayBuffer()
  assertNotAborted(signal)
  const digest = await crypto.subtle.digest('SHA-256', content)
  assertNotAborted(signal)
  return Array.from(new Uint8Array(digest), (value) => value.toString(16).padStart(2, '0')).join('')
}

// 安全检查前两分钟每秒查一次，之后放慢到每十秒，直到服务端给出终态或上传被取消。
const FAST_POLL_DELAY_MS = 1000
const SLOW_POLL_DELAY_MS = 10_000

function waitForPoll(delayMs: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    if (signal.aborted) {
      reject(signal.reason ?? abortReason())
      return
    }
    const timer = window.setTimeout(() => {
      signal.removeEventListener('abort', onAbort)
      resolve()
    }, delayMs)
    function onAbort() {
      window.clearTimeout(timer)
      reject(signal.reason ?? abortReason())
    }
    signal.addEventListener('abort', onAbort, { once: true })
  })
}

const defaultDependencies: RecordAttachmentQueueDependencies = {
  newClientID: () => `attachment_${crypto.randomUUID()}`,
  digestFile,
  createUpload: createAttachmentUpload,
  uploadContent: uploadAttachmentContent,
  completeUpload: completeAttachmentUpload,
  getMetadata: getAttachmentMetadata,
  waitForPoll,
  now: Date.now,
}

function initialItem(clientId: string, file: File, mediaType: string): RecordAttachmentQueueItem {
  return {
    client_id: clientId,
    file,
    display_name: file.name,
    media_type: mediaType,
    size_bytes: file.size,
    status: 'queued',
  }
}

function errorMessage(reason: unknown): string {
  return reason instanceof Error && reason.message ? reason.message : '附件上传失败'
}

// 服务端明确否定了这次上传会话（409 涵盖过期、摘要或版本不符、对象缺失；404 为草稿或权限不在；
// 413/422 为内容不被接受）；网络中断、取消、401 与 5xx 不说明会话失效，保留给下一次重试。
const SESSION_REJECTED_STATUSES: ReadonlySet<number> = new Set([404, 409, 413, 422])

export function createRecordAttachmentQueueController(options: Readonly<{
  draftId: string
  onChange: (items: readonly RecordAttachmentQueueItem[]) => void
  dependencies?: RecordAttachmentQueueDependencies
  /** 以快频率轮询的次数，之后放慢但不放弃。 */
  fastPollAttempts?: number
  /** 声明给后端的媒体类型；默认取浏览器给出的 file.type。 */
  mediaTypeFor?: (file: File) => string
}>): RecordAttachmentQueueController {
  const dependencies = options.dependencies ?? defaultDependencies
  const mediaTypeFor = options.mediaTypeFor ?? ((file: File) => file.type || 'application/octet-stream')
  const fastPollAttempts = options.fastPollAttempts ?? 120
  const entries = new Map<string, QueueEntry>()
  let disposed = false

  function getSnapshot(): RecordAttachmentQueueItem[] {
    return Array.from(entries.values(), (entry) => ({ ...entry.item }))
  }

  function emit(): void {
    if (!disposed) options.onChange(getSnapshot())
  }

  function current(entry: QueueEntry, generation: number): boolean {
    return !disposed && entry.generation === generation &&
      entries.get(entry.item.client_id) === entry && !entry.abortController?.signal.aborted
  }

  function transition(
    entry: QueueEntry,
    generation: number,
    item: RecordAttachmentQueueItem,
  ): boolean {
    if (!current(entry, generation)) return false
    entry.item = item
    emit()
    return true
  }

  async function poll(
    entry: QueueEntry,
    generation: number,
    attachmentId: string,
    signal: AbortSignal,
  ): Promise<void> {
    // 处理时间不设上限：一直保持“安全检查中”，发布入口也一直被挡住，直到终态、取消或卸载。
    for (let attempt = 1; current(entry, generation); attempt += 1) {
      let result: AttachmentMetadata
      try {
        result = await dependencies.getMetadata(attachmentId, signal)
      } catch (reason: unknown) {
        // 附件已在安全检查中：网络中断（fetch 的 TypeError）与 408/429/5xx 只是暂时读不到状态，
        // 保持“安全检查中”、发布继续被挡住，按慢频率再查。取消、认证、404、响应无法解析等照常结束本次。
        const transient = !signal.aborted && (reason instanceof TypeError || (reason instanceof ApiError &&
          (reason.status === 408 || reason.status === 429 || reason.status >= 500)))
        if (!transient) throw reason
        await dependencies.waitForPoll(SLOW_POLL_DELAY_MS, signal)
        continue
      }
      if (result.state === 'available' || result.state === 'rejected' || result.state === 'expired') {
        settle(entry, generation, result.state)
        return
      }
      await dependencies.waitForPoll(attempt < fastPollAttempts ? FAST_POLL_DELAY_MS : SLOW_POLL_DELAY_MS, signal)
    }
  }

  /** 终态：会话已用完或已作废，不再留给重试。 */
  function settle(
    entry: QueueEntry,
    generation: number,
    status: 'available' | 'rejected' | 'expired',
  ): void {
    if (transition(entry, generation, { ...entry.item, status })) entry.resume = null
  }

  /** 只有当前一轮可以推进续传点；被取消或已被新一轮取代的结果不能改写它。 */
  function remember(entry: QueueEntry, generation: number, resume: UploadResume): boolean {
    if (!current(entry, generation)) return false
    entry.resume = resume.session.target.transport === 'local' ? resume : null
    return true
  }

  async function createSession(
    entry: QueueEntry,
    generation: number,
    signal: AbortSignal,
  ): Promise<UploadResume | null> {
    if (!transition(entry, generation, { ...entry.item, status: 'hashing' })) return null
    const sha256 = await dependencies.digestFile(entry.item.file, signal)
    if (!transition(entry, generation, { ...entry.item, status: 'creating' })) return null
    const session = await dependencies.createUpload({
      draft_id: options.draftId,
      display_name: entry.item.display_name,
      media_type: entry.item.media_type,
      declared_size_bytes: entry.item.size_bytes,
    }, signal)
    if (!transition(entry, generation, {
      ...entry.item,
      status: 'uploading',
      upload_id: session.upload_id,
      attachment_id: session.attachment_id,
    })) return null
    const resume: UploadResume = { session, sha256, stage: 'put' }
    return remember(entry, generation, resume) ? resume : null
  }

  async function advance(
    entry: QueueEntry,
    generation: number,
    from: UploadResume,
    signal: AbortSignal,
  ): Promise<void> {
    let resume = from
    if (resume.stage === 'put') {
      await dependencies.uploadContent(resume.session, options.draftId, resume.sha256, entry.item.file, signal)
      resume = { ...resume, stage: 'complete' }
      if (!remember(entry, generation, resume)) return
    }
    if (resume.stage === 'complete') {
      let completedState: 'quarantined' | 'available'
      try {
        completedState = (await dependencies.completeUpload(resume.session.upload_id, options.draftId, signal)).state
      } catch (reason: unknown) {
        if (!(reason instanceof ApiError && reason.status === 409)) throw reason
        // 409 不说明附件失败：先前的 complete 可能已经生效。以附件的实际状态为准，
        // 只有它仍停在上传前（created/uploading）才算这次会话作废。
        const observed = await dependencies.getMetadata(resume.session.attachment_id, signal)
        if (observed.state === 'created' || observed.state === 'uploading') throw reason
        if (observed.state !== 'quarantined') {
          settle(entry, generation, observed.state)
          return
        }
        completedState = 'quarantined'
      }
      if (completedState === 'available') {
        settle(entry, generation, 'available')
        return
      }
      resume = { ...resume, stage: 'poll' }
      if (!remember(entry, generation, resume)) return
    }
    if (!transition(entry, generation, { ...entry.item, status: 'processing' })) return
    await poll(entry, generation, resume.session.attachment_id, signal)
  }

  async function run(entry: QueueEntry, generation: number): Promise<void> {
    const abortController = entry.abortController
    if (!abortController) return
    const { signal } = abortController
    try {
      const retained = entry.resume
      if (retained && retained.stage !== 'poll' &&
        !transition(entry, generation, { ...entry.item, status: 'uploading' })) return
      const resume = retained ?? await createSession(entry, generation, signal)
      if (resume) await advance(entry, generation, resume, signal)
    } catch (reason: unknown) {
      if (!current(entry, generation)) return
      // 被服务端否定的会话不自动换新：本次显示失败，下一次显式重试再重新建。
      if (reason instanceof ApiError && SESSION_REJECTED_STATUSES.has(reason.status)) entry.resume = null
      transition(entry, generation, {
        ...entry.item,
        status: signal.aborted ? 'cancelled' : 'failed',
        error: signal.aborted ? '上传已取消' : errorMessage(reason),
      })
    }
  }

  function start(entry: QueueEntry): void {
    entry.generation += 1
    entry.abortController = new AbortController()
    void run(entry, entry.generation)
  }

  function enqueue(files: readonly File[]): string[] {
    if (disposed) return []
    const clientIds: string[] = []
    for (const file of files) {
      const clientId = dependencies.newClientID(file)
      if (entries.has(clientId)) throw new Error(`duplicate attachment queue id: ${clientId}`)
      const entry: QueueEntry = {
        item: initialItem(clientId, file, mediaTypeFor(file)),
        generation: 0,
        abortController: null,
        resume: null,
      }
      entries.set(clientId, entry)
      clientIds.push(clientId)
      emit()
      start(entry)
    }
    return clientIds
  }

  function cancel(clientId: string): boolean {
    const entry = entries.get(clientId)
    if (!entry || !activeStatuses.has(entry.item.status)) return false
    entry.generation += 1
    entry.abortController?.abort(abortReason())
    entry.abortController = null
    entry.item = { ...entry.item, status: 'cancelled', error: '上传已取消' }
    emit()
    return true
  }

  function retry(clientId: string): boolean {
    const entry = entries.get(clientId)
    if (!entry || !['failed', 'cancelled', 'expired'].includes(entry.item.status)) return false
    entry.abortController?.abort(abortReason())
    // 同一队列、同一文件：仍有效的同源会话接着用。还没确认 PUT 成功的会话过期就丢掉重新建；
    // PUT 已成功的不看浏览器时钟——服务端会重放已完成的 complete，或在轮询结果里给出过期。
    if (entry.resume?.stage === 'put' &&
      !(Date.parse(entry.resume.session.expires_at) > dependencies.now())) entry.resume = null
    const resume = entry.resume
    entry.item = resume
      ? {
          ...initialItem(clientId, entry.item.file, entry.item.media_type),
          upload_id: resume.session.upload_id,
          attachment_id: resume.session.attachment_id,
        }
      : initialItem(clientId, entry.item.file, entry.item.media_type)
    emit()
    start(entry)
    return true
  }

  function remove(clientId: string): boolean {
    const entry = entries.get(clientId)
    if (!entry || activeStatuses.has(entry.item.status)) return false
    entry.abortController?.abort(abortReason())
    entries.delete(clientId)
    emit()
    return true
  }

  function dispose(): void {
    if (disposed) return
    disposed = true
    for (const entry of entries.values()) entry.abortController?.abort(abortReason())
    entries.clear()
  }

  return { enqueue, retry, cancel, remove, getSnapshot, dispose }
}
