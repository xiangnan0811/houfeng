import { describe, expect, it, vi } from 'vitest'

import { ApiError } from '../../../lib/apiRequest'
import type {
  AttachmentMetadata,
  AttachmentUploadCompletion,
  AttachmentUploadSession,
} from '../../../lib/types'
import {
  createRecordAttachmentQueueController,
  type RecordAttachmentQueueDependencies,
  type RecordAttachmentQueueItem,
} from './recordAttachments'

const quota = {
  logical_bytes: 0,
  reserved_bytes: 12,
  physical_bytes: 0,
  effective_record_bytes: 12,
  project_warning: false,
}

function session(transport: 'local' | 's3' = 'local'): AttachmentUploadSession {
  return {
    upload_id: 'aup_queue',
    attachment_id: 'att_queue',
    state: transport === 'local' ? 'created' : 'uploading',
    expires_at: '2026-08-09T20:00:00Z',
    quota,
    target: transport === 'local'
      ? {
          transport: 'local',
          upload_url: '/api/attachment-uploads/aup_queue/content',
          method: 'PUT',
          required_headers: ['X-Houfeng-Draft-ID', 'X-Content-SHA256'],
        }
      : {
          transport: 's3',
          upload_url: 'https://objects.example.test/private-upload',
          method: 'PUT',
          required_headers: [],
          temporary_object_key: 'temporary/' + 'b'.repeat(64),
        },
  }
}

function completion(state: 'quarantined' | 'available'): AttachmentUploadCompletion {
  return {
    upload_id: 'aup_queue',
    attachment_id: 'att_queue',
    state,
    quota,
  }
}

function metadata(state: AttachmentMetadata['state']): AttachmentMetadata {
  return {
    attachment_id: 'att_queue',
    state,
    display_name: 'incident.txt',
    media_type: 'text/plain',
    size_bytes: 12,
    preview_available: state === 'available',
  }
}

function dependencies(
  overrides: Partial<RecordAttachmentQueueDependencies> = {},
): RecordAttachmentQueueDependencies {
  return {
    newClientID: () => 'queue_item',
    digestFile: vi.fn().mockResolvedValue('a'.repeat(64)),
    createUpload: vi.fn().mockResolvedValue(session()),
    uploadContent: vi.fn().mockResolvedValue(undefined),
    completeUpload: vi.fn().mockResolvedValue(completion('available')),
    getMetadata: vi.fn().mockResolvedValue(metadata('available')),
    waitForPoll: vi.fn().mockResolvedValue(undefined),
    now: () => Date.parse('2026-08-09T19:00:00Z'),
    ...overrides,
  }
}

function latestItem(snapshots: readonly RecordAttachmentQueueItem[][]): RecordAttachmentQueueItem {
  const snapshot = snapshots.at(-1)
  const item = snapshot?.[0]
  if (!item) throw new Error('missing queue item')
  return item
}

function freshSession(): AttachmentUploadSession {
  return {
    ...session(),
    upload_id: 'aup_fresh',
    attachment_id: 'att_fresh',
    target: {
      transport: 'local',
      upload_url: '/api/attachment-uploads/aup_fresh/content',
      method: 'PUT',
      required_headers: ['X-Houfeng-Draft-ID', 'X-Content-SHA256'],
    },
  }
}

function statusesSince(snapshots: readonly RecordAttachmentQueueItem[][], from: number) {
  return snapshots.slice(from).map((items) => items[0]?.status)
}

async function failThenRetry(
  deps: RecordAttachmentQueueDependencies,
  snapshots: RecordAttachmentQueueItem[][],
) {
  const controller = createRecordAttachmentQueueController({
    draftId: 'rdf_queue',
    dependencies: deps,
    onChange: (items) => snapshots.push([...items]),
  })
  const file = new File(['safe content'], 'incident.txt', { type: 'text/plain' })
  controller.enqueue([file])
  await vi.waitFor(() => expect(latestItem(snapshots).status).toBe('failed'))
  const retriedAt = snapshots.length
  expect(controller.retry('queue_item')).toBe(true)
  return { controller, file, retriedAt }
}

describe('record attachment queue controller', () => {
  it('moves an upload through hashing, transport, quarantine polling, and availability', async () => {
    const getMetadata = vi.fn()
      .mockResolvedValueOnce(metadata('quarantined'))
      .mockResolvedValueOnce(metadata('available'))
    const deps = dependencies({
      completeUpload: vi.fn().mockResolvedValue(completion('quarantined')),
      getMetadata,
    })
    const snapshots: RecordAttachmentQueueItem[][] = []
    const controller = createRecordAttachmentQueueController({
      draftId: 'rdf_queue',
      dependencies: deps,
      onChange: (items) => snapshots.push([...items]),
    })
    const file = new File(['safe content'], 'incident.txt', { type: 'text/plain' })

    expect(controller.enqueue([file])).toEqual(['queue_item'])
    await vi.waitFor(() => expect(latestItem(snapshots).status).toBe('available'))

    const statuses = snapshots.map((items) => items[0]?.status).filter(Boolean)
    expect(statuses).toEqual([
      'queued',
      'hashing',
      'creating',
      'uploading',
      'processing',
      'available',
    ])
    expect(latestItem(snapshots)).toMatchObject({
      client_id: 'queue_item',
      upload_id: 'aup_queue',
      attachment_id: 'att_queue',
      display_name: 'incident.txt',
    })
    expect(deps.uploadContent).toHaveBeenCalledWith(
      session(),
      'rdf_queue',
      'a'.repeat(64),
      file,
      expect.any(AbortSignal),
    )
    expect(getMetadata).toHaveBeenCalledTimes(2)
  })

  it('cancels an active upload, retries it, and removes the terminal item locally', async () => {
    let uploadAttempt = 0
    const signals: AbortSignal[] = []
    const uploadContent = vi.fn((
      _session: AttachmentUploadSession,
      _draftId: string,
      _sha256: string,
      _content: Blob,
      signal: AbortSignal,
    ) => {
      uploadAttempt += 1
      signals.push(signal)
      if (uploadAttempt > 1) return Promise.resolve()
      return new Promise<void>((_resolve, reject) => {
        signal.addEventListener('abort', () => reject(signal.reason), { once: true })
      })
    })
    const snapshots: RecordAttachmentQueueItem[][] = []
    const controller = createRecordAttachmentQueueController({
      draftId: 'rdf_queue',
      dependencies: dependencies({ uploadContent }),
      onChange: (items) => snapshots.push([...items]),
    })

    controller.enqueue([new File(['safe content'], 'incident.txt', { type: 'text/plain' })])
    await vi.waitFor(() => expect(latestItem(snapshots).status).toBe('uploading'))
    expect(controller.cancel('queue_item')).toBe(true)
    expect(latestItem(snapshots).status).toBe('cancelled')
    expect(signals[0]?.aborted).toBe(true)

    expect(controller.retry('queue_item')).toBe(true)
    await vi.waitFor(() => expect(latestItem(snapshots).status).toBe('available'))
    expect(uploadContent).toHaveBeenCalledTimes(2)
    expect(controller.remove('queue_item')).toBe(true)
    expect(controller.getSnapshot()).toEqual([])
  })

  it('retries a failed Center PUT on the same live session without hashing or creating again', async () => {
    const uploadContent = vi.fn()
      .mockRejectedValueOnce(new TypeError('Failed to fetch'))
      .mockResolvedValueOnce(undefined)
    const deps = dependencies({ uploadContent })
    const snapshots: RecordAttachmentQueueItem[][] = []
    const { file, retriedAt } = await failThenRetry(deps, snapshots)

    await vi.waitFor(() => expect(latestItem(snapshots).status).toBe('available'))
    expect(statusesSince(snapshots, retriedAt)).toEqual(['queued', 'uploading', 'available'])
    expect(snapshots[retriedAt]?.[0]).toMatchObject({ upload_id: 'aup_queue', attachment_id: 'att_queue' })
    expect(deps.digestFile).toHaveBeenCalledTimes(1)
    expect(deps.createUpload).toHaveBeenCalledTimes(1)
    expect(uploadContent).toHaveBeenCalledTimes(2)
    expect(uploadContent).toHaveBeenLastCalledWith(session(), 'rdf_queue', 'a'.repeat(64), file, expect.any(AbortSignal))
    expect(deps.completeUpload).toHaveBeenCalledTimes(1)
    expect(deps.completeUpload).toHaveBeenCalledWith('aup_queue', 'rdf_queue', expect.any(AbortSignal))
  })

  it('resumes at complete when the PUT succeeded but the complete response was lost', async () => {
    const completeUpload = vi.fn()
      .mockRejectedValueOnce(new TypeError('Failed to fetch'))
      .mockResolvedValueOnce(completion('available'))
    const deps = dependencies({ completeUpload })
    const snapshots: RecordAttachmentQueueItem[][] = []
    const { retriedAt } = await failThenRetry(deps, snapshots)

    await vi.waitFor(() => expect(latestItem(snapshots).status).toBe('available'))
    expect(statusesSince(snapshots, retriedAt)).toEqual(['queued', 'uploading', 'available'])
    expect(deps.createUpload).toHaveBeenCalledTimes(1)
    expect(deps.uploadContent).toHaveBeenCalledTimes(1)
    expect(completeUpload).toHaveBeenCalledTimes(2)
    expect(completeUpload).toHaveBeenLastCalledWith('aup_queue', 'rdf_queue', expect.any(AbortSignal))
  })

  it('resumes polling after a successful complete instead of uploading again', async () => {
    const getMetadata = vi.fn()
      .mockRejectedValueOnce(new ApiError(401, 'unauthenticated'))
      .mockResolvedValueOnce(metadata('quarantined'))
      .mockResolvedValueOnce(metadata('available'))
    const deps = dependencies({
      completeUpload: vi.fn().mockResolvedValue(completion('quarantined')),
      getMetadata,
    })
    const snapshots: RecordAttachmentQueueItem[][] = []
    const { retriedAt } = await failThenRetry(deps, snapshots)

    await vi.waitFor(() => expect(latestItem(snapshots).status).toBe('available'))
    expect(statusesSince(snapshots, retriedAt)).toEqual(['queued', 'processing', 'available'])
    expect(deps.createUpload).toHaveBeenCalledTimes(1)
    expect(deps.uploadContent).toHaveBeenCalledTimes(1)
    expect(deps.completeUpload).toHaveBeenCalledTimes(1)
    expect(getMetadata).toHaveBeenCalledTimes(3)
    expect(getMetadata).toHaveBeenLastCalledWith('att_queue', expect.any(AbortSignal))
  })

  it('discards an expired session on retry and starts a fresh upload', async () => {
    let now = Date.parse('2026-08-09T19:00:00Z')
    const createUpload = vi.fn()
      .mockResolvedValueOnce(session())
      .mockResolvedValueOnce(freshSession())
    const uploadContent = vi.fn()
      .mockRejectedValueOnce(new TypeError('Failed to fetch'))
      .mockResolvedValueOnce(undefined)
    const deps = dependencies({ createUpload, uploadContent, now: () => now })
    const snapshots: RecordAttachmentQueueItem[][] = []
    const controller = createRecordAttachmentQueueController({
      draftId: 'rdf_queue',
      dependencies: deps,
      onChange: (items) => snapshots.push([...items]),
    })
    controller.enqueue([new File(['safe content'], 'incident.txt', { type: 'text/plain' })])
    await vi.waitFor(() => expect(latestItem(snapshots).status).toBe('failed'))

    now = Date.parse('2026-08-09T20:00:00Z')
    const retriedAt = snapshots.length
    expect(controller.retry('queue_item')).toBe(true)
    expect(snapshots[retriedAt]?.[0]?.upload_id).toBeUndefined()
    await vi.waitFor(() => expect(latestItem(snapshots).status).toBe('available'))
    expect(statusesSince(snapshots, retriedAt)).toEqual(['queued', 'hashing', 'creating', 'uploading', 'available'])
    expect(createUpload).toHaveBeenCalledTimes(2)
    expect(uploadContent).toHaveBeenLastCalledWith(freshSession(), 'rdf_queue', 'a'.repeat(64), expect.any(File), expect.any(AbortSignal))
    expect(deps.completeUpload).toHaveBeenCalledWith('aup_fresh', 'rdf_queue', expect.any(AbortSignal))
    expect(latestItem(snapshots)).toMatchObject({ upload_id: 'aup_fresh', attachment_id: 'att_fresh' })
  })

  it.each([
    {
      name: 'a 409 on the resumed PUT',
      firstPutFails: true,
      resumedError: new ApiError(409, 'attachment upload changed', { code: 'attachment_upload_conflict' }),
    },
    {
      name: 'a 404 on the resumed PUT',
      firstPutFails: true,
      resumedError: new ApiError(404, 'not found', { code: 'resource_not_found' }),
    },
    {
      name: 'a 409 on the resumed complete while the attachment is still uploading',
      firstPutFails: false,
      resumedError: new ApiError(409, 'attachment upload changed', { code: 'attachment_upload_conflict' }),
    },
  ])('fails on $name without reserving a new upload, and starts fresh only on the next retry', async ({
    firstPutFails,
    resumedError,
  }) => {
    const createUpload = vi.fn()
      .mockResolvedValueOnce(session())
      .mockResolvedValueOnce(freshSession())
    const uploadContent = vi.fn()
    const completeUpload = vi.fn()
    if (firstPutFails) {
      uploadContent.mockRejectedValueOnce(new TypeError('Failed to fetch')).mockRejectedValueOnce(resumedError)
    } else {
      completeUpload.mockRejectedValueOnce(new TypeError('Failed to fetch')).mockRejectedValueOnce(resumedError)
    }
    uploadContent.mockResolvedValue(undefined)
    completeUpload.mockResolvedValue(completion('available'))
    const getMetadata = vi.fn().mockResolvedValueOnce(metadata('uploading')).mockResolvedValue(metadata('available'))
    const deps = dependencies({ createUpload, uploadContent, completeUpload, getMetadata })
    const snapshots: RecordAttachmentQueueItem[][] = []
    const { controller, retriedAt } = await failThenRetry(deps, snapshots)

    await vi.waitFor(() => expect(latestItem(snapshots).status).toBe('failed'))
    expect(statusesSince(snapshots, retriedAt)).toEqual(['queued', 'uploading', 'failed'])
    expect(createUpload).toHaveBeenCalledTimes(1)
    expect(deps.digestFile).toHaveBeenCalledTimes(1)

    const freshAt = snapshots.length
    expect(controller.retry('queue_item')).toBe(true)
    await vi.waitFor(() => expect(latestItem(snapshots).status).toBe('available'))
    expect(statusesSince(snapshots, freshAt)).toEqual(['queued', 'hashing', 'creating', 'uploading', 'available'])
    expect(createUpload).toHaveBeenCalledTimes(2)
    expect(uploadContent).toHaveBeenLastCalledWith(freshSession(), 'rdf_queue', 'a'.repeat(64), expect.any(File), expect.any(AbortSignal))
    expect(completeUpload).toHaveBeenLastCalledWith('aup_fresh', 'rdf_queue', expect.any(AbortSignal))
  })

  it('resumes complete for the same upload after its expiry has passed on the browser clock', async () => {
    let now = Date.parse('2026-08-09T19:00:00Z')
    const completeUpload = vi.fn()
      .mockRejectedValueOnce(new TypeError('Failed to fetch'))
      .mockResolvedValueOnce(completion('quarantined'))
    const deps = dependencies({ completeUpload, now: () => now })
    const snapshots: RecordAttachmentQueueItem[][] = []
    const controller = createRecordAttachmentQueueController({
      draftId: 'rdf_queue',
      dependencies: deps,
      onChange: (items) => snapshots.push([...items]),
    })
    controller.enqueue([new File(['safe content'], 'incident.txt', { type: 'text/plain' })])
    await vi.waitFor(() => expect(latestItem(snapshots).status).toBe('failed'))

    // complete 的响应晚到，浏览器时钟已过上传期限：PUT 已成功，仍对同一上传重放 complete。
    now = Date.parse('2026-08-09T21:00:00Z')
    const retriedAt = snapshots.length
    expect(controller.retry('queue_item')).toBe(true)
    await vi.waitFor(() => expect(latestItem(snapshots).status).toBe('available'))
    expect(statusesSince(snapshots, retriedAt)).toEqual(['queued', 'uploading', 'processing', 'available'])
    expect(deps.createUpload).toHaveBeenCalledTimes(1)
    expect(deps.uploadContent).toHaveBeenCalledTimes(1)
    expect(completeUpload).toHaveBeenLastCalledWith('aup_queue', 'rdf_queue', expect.any(AbortSignal))
  })

  it.each([
    { observed: 'available' as const, statuses: ['queued', 'uploading', 'available'] },
    { observed: 'rejected' as const, statuses: ['queued', 'uploading', 'rejected'] },
    { observed: 'expired' as const, statuses: ['queued', 'uploading', 'expired'] },
    { observed: 'quarantined' as const, statuses: ['queued', 'uploading', 'processing', 'available'] },
  ])('settles a resumed complete 409 from the attachment metadata ($observed)', async ({ observed, statuses }) => {
    const completeUpload = vi.fn()
      .mockRejectedValueOnce(new TypeError('Failed to fetch'))
      .mockRejectedValueOnce(new ApiError(409, 'attachment upload changed', { code: 'attachment_upload_conflict' }))
    const getMetadata = vi.fn()
      .mockResolvedValueOnce(metadata(observed))
      .mockResolvedValue(metadata('available'))
    const deps = dependencies({ completeUpload, getMetadata })
    const snapshots: RecordAttachmentQueueItem[][] = []
    const { retriedAt } = await failThenRetry(deps, snapshots)

    await vi.waitFor(() => expect(statusesSince(snapshots, retriedAt)).toEqual(statuses))
    expect(getMetadata).toHaveBeenNthCalledWith(1, 'att_queue', expect.any(AbortSignal))
    expect(deps.createUpload).toHaveBeenCalledTimes(1)
    expect(deps.uploadContent).toHaveBeenCalledTimes(1)
    expect(completeUpload).toHaveBeenCalledTimes(2)
  })

  it('keeps polling a long safety check at a lower rate until cancelled, then resumes polling on retry', async () => {
    const waits: Array<{ delayMs: number; release: () => void }> = []
    const waitForPoll = vi.fn((delayMs: number, signal: AbortSignal) => new Promise<void>((resolve, reject) => {
      waits.push({ delayMs, release: resolve })
      signal.addEventListener('abort', () => reject(signal.reason), { once: true })
    }))
    const getMetadata = vi.fn().mockResolvedValue(metadata('quarantined'))
    const deps = dependencies({
      completeUpload: vi.fn().mockResolvedValue(completion('quarantined')),
      getMetadata,
      waitForPoll,
    })
    const snapshots: RecordAttachmentQueueItem[][] = []
    const controller = createRecordAttachmentQueueController({
      draftId: 'rdf_queue',
      dependencies: deps,
      fastPollAttempts: 2,
      onChange: (items) => snapshots.push([...items]),
    })
    controller.enqueue([new File(['safe content'], 'incident.txt', { type: 'text/plain' })])

    // 每一轮等待都由测试放行：超出快轮询窗口后仍是“安全检查中”，只是间隔变长。
    for (let polls = 1; polls <= 5; polls += 1) {
      await vi.waitFor(() => expect(waits).toHaveLength(polls))
      expect(getMetadata).toHaveBeenCalledTimes(polls)
      expect(latestItem(snapshots).status).toBe('processing')
      if (polls < 5) waits[polls - 1]?.release()
    }
    expect(waits.map((wait) => wait.delayMs)).toEqual([1000, 10_000, 10_000, 10_000, 10_000])
    expect(controller.getSnapshot()[0]?.status).toBe('processing')

    expect(controller.cancel('queue_item')).toBe(true)
    expect(latestItem(snapshots).status).toBe('cancelled')
    // 取消立即结束正在进行的等待，之后不再轮询。
    await expect(waitForPoll.mock.results[4]?.value).rejects.toMatchObject({ name: 'AbortError' })
    expect(getMetadata).toHaveBeenCalledTimes(5)

    getMetadata.mockResolvedValue(metadata('available'))
    const retriedAt = snapshots.length
    expect(controller.retry('queue_item')).toBe(true)
    await vi.waitFor(() => expect(latestItem(snapshots).status).toBe('available'))
    expect(statusesSince(snapshots, retriedAt)).toEqual(['queued', 'processing', 'available'])
    expect(deps.uploadContent).toHaveBeenCalledTimes(1)
    expect(deps.completeUpload).toHaveBeenCalledTimes(1)
  })

  it('keeps a slow-window safety check busy through transient metadata errors until it is available', async () => {
    const waits: Array<{ delayMs: number; release: () => void }> = []
    const waitForPoll = vi.fn((delayMs: number, signal: AbortSignal) => new Promise<void>((resolve, reject) => {
      waits.push({ delayMs, release: resolve })
      signal.addEventListener('abort', () => reject(signal.reason), { once: true })
    }))
    const getMetadata = vi.fn()
      .mockResolvedValueOnce(metadata('quarantined'))
      .mockResolvedValueOnce(metadata('quarantined'))
      .mockRejectedValueOnce(new TypeError('Failed to fetch'))
      .mockRejectedValueOnce(new ApiError(503, 'attachment service unavailable'))
      .mockRejectedValueOnce(new ApiError(429, 'too many requests'))
      .mockRejectedValueOnce(new ApiError(408, 'request timeout'))
      .mockResolvedValueOnce(metadata('available'))
    const deps = dependencies({
      completeUpload: vi.fn().mockResolvedValue(completion('quarantined')),
      getMetadata,
      waitForPoll,
    })
    const snapshots: RecordAttachmentQueueItem[][] = []
    const controller = createRecordAttachmentQueueController({
      draftId: 'rdf_queue',
      dependencies: deps,
      fastPollAttempts: 2,
      onChange: (items) => snapshots.push([...items]),
    })
    controller.enqueue([new File(['safe content'], 'incident.txt', { type: 'text/plain' })])

    // 第二次轮询起已进入慢窗口；随后的网络与 5xx/429/408 错误都只让它按慢频率再查，状态不离开安全检查。
    for (let polls = 1; polls <= 6; polls += 1) {
      await vi.waitFor(() => expect(waits).toHaveLength(polls))
      expect(getMetadata).toHaveBeenCalledTimes(polls)
      expect(latestItem(snapshots).status).toBe('processing')
      expect(controller.getSnapshot()[0]?.status).toBe('processing')
      waits[polls - 1]?.release()
    }
    await vi.waitFor(() => expect(latestItem(snapshots).status).toBe('available'))
    expect(waits.map((wait) => wait.delayMs)).toEqual([1000, 10_000, 10_000, 10_000, 10_000, 10_000])
    expect(snapshots.map((items) => items[0]?.status).filter((status) => status === 'failed')).toEqual([])
    expect(getMetadata).toHaveBeenCalledTimes(7)
    expect(deps.createUpload).toHaveBeenCalledTimes(1)
    expect(deps.uploadContent).toHaveBeenCalledTimes(1)
    expect(deps.completeUpload).toHaveBeenCalledTimes(1)
  })

  it.each([
    { name: 'authentication', error: new ApiError(401, 'unauthenticated') },
    { name: 'a missing attachment', error: new ApiError(404, 'not found', { code: 'resource_not_found' }) },
    { name: 'an unreadable payload', error: new SyntaxError('Unexpected token') },
  ])('stops polling and fails on $name errors without retrying', async ({ error }) => {
    const getMetadata = vi.fn()
      .mockResolvedValueOnce(metadata('quarantined'))
      .mockRejectedValueOnce(error)
    const deps = dependencies({
      completeUpload: vi.fn().mockResolvedValue(completion('quarantined')),
      getMetadata,
    })
    const snapshots: RecordAttachmentQueueItem[][] = []
    const controller = createRecordAttachmentQueueController({
      draftId: 'rdf_queue',
      dependencies: deps,
      fastPollAttempts: 1,
      onChange: (items) => snapshots.push([...items]),
    })
    controller.enqueue([new File(['safe content'], 'incident.txt', { type: 'text/plain' })])

    await vi.waitFor(() => expect(latestItem(snapshots).status).toBe('failed'))
    expect(getMetadata).toHaveBeenCalledTimes(2)
    expect(deps.waitForPoll).toHaveBeenCalledTimes(1)
    expect(deps.waitForPoll).toHaveBeenCalledWith(10_000, expect.any(AbortSignal))
    expect(deps.uploadContent).toHaveBeenCalledTimes(1)
    expect(deps.completeUpload).toHaveBeenCalledTimes(1)
  })

  it('cancels an in-flight metadata read without retrying it as a transient error', async () => {
    const getMetadata = vi.fn((_attachmentId: string, signal: AbortSignal) => new Promise<AttachmentMetadata>((_resolve, reject) => {
      signal.addEventListener('abort', () => reject(signal.reason), { once: true })
    }))
    const deps = dependencies({
      completeUpload: vi.fn().mockResolvedValue(completion('quarantined')),
      getMetadata,
    })
    const snapshots: RecordAttachmentQueueItem[][] = []
    const controller = createRecordAttachmentQueueController({
      draftId: 'rdf_queue',
      dependencies: deps,
      onChange: (items) => snapshots.push([...items]),
    })
    controller.enqueue([new File(['safe content'], 'incident.txt', { type: 'text/plain' })])
    await vi.waitFor(() => expect(getMetadata).toHaveBeenCalledTimes(1))

    expect(controller.cancel('queue_item')).toBe(true)
    await expect(getMetadata.mock.results[0]?.value).rejects.toMatchObject({ name: 'AbortError' })
    expect(latestItem(snapshots).status).toBe('cancelled')
    expect(deps.waitForPoll).not.toHaveBeenCalled()
    expect(getMetadata).toHaveBeenCalledTimes(1)
  })

  it('keeps the live session after a 5xx so the next retry resumes it', async () => {
    const uploadContent = vi.fn()
      .mockRejectedValueOnce(new TypeError('Failed to fetch'))
      .mockRejectedValueOnce(new ApiError(503, 'attachment service unavailable', { code: 'attachment_service_unavailable' }))
      .mockResolvedValueOnce(undefined)
    const deps = dependencies({ uploadContent })
    const snapshots: RecordAttachmentQueueItem[][] = []
    const { controller } = await failThenRetry(deps, snapshots)

    await vi.waitFor(() => expect(uploadContent).toHaveBeenCalledTimes(2))
    await vi.waitFor(() => expect(latestItem(snapshots).status).toBe('failed'))
    expect(controller.retry('queue_item')).toBe(true)
    await vi.waitFor(() => expect(latestItem(snapshots).status).toBe('available'))
    expect(deps.createUpload).toHaveBeenCalledTimes(1)
    expect(uploadContent).toHaveBeenCalledTimes(3)
    expect(uploadContent).toHaveBeenLastCalledWith(session(), 'rdf_queue', 'a'.repeat(64), expect.any(File), expect.any(AbortSignal))
  })

  it('does not keep an external presigned session for retry', async () => {
    const createUpload = vi.fn()
      .mockResolvedValueOnce(session('s3'))
      .mockResolvedValueOnce(session())
    const uploadContent = vi.fn()
      .mockRejectedValueOnce(new TypeError('Failed to fetch'))
      .mockResolvedValueOnce(undefined)
    const deps = dependencies({ createUpload, uploadContent })
    const snapshots: RecordAttachmentQueueItem[][] = []
    await failThenRetry(deps, snapshots)

    await vi.waitFor(() => expect(latestItem(snapshots).status).toBe('available'))
    expect(createUpload).toHaveBeenCalledTimes(2)
    expect(uploadContent).toHaveBeenLastCalledWith(session(), 'rdf_queue', 'a'.repeat(64), expect.any(File), expect.any(AbortSignal))
  })

  it('ignores a cancelled PUT that settles late while the retry resumes the same session', async () => {
    const settlers: Array<() => void> = []
    const uploadContent = vi.fn(() => new Promise<void>((resolve) => {
      settlers.push(resolve)
    }))
    const deps = dependencies({ uploadContent })
    const snapshots: RecordAttachmentQueueItem[][] = []
    const controller = createRecordAttachmentQueueController({
      draftId: 'rdf_queue',
      dependencies: deps,
      onChange: (items) => snapshots.push([...items]),
    })
    controller.enqueue([new File(['safe content'], 'incident.txt', { type: 'text/plain' })])
    await vi.waitFor(() => expect(uploadContent).toHaveBeenCalledTimes(1))
    expect(controller.cancel('queue_item')).toBe(true)
    expect(controller.retry('queue_item')).toBe(true)
    await vi.waitFor(() => expect(uploadContent).toHaveBeenCalledTimes(2))

    // 被取消那一轮的 PUT 晚到成功：不能替新一轮推进到 complete。
    settlers[0]?.()
    // 队列先于测试登记了对这次 PUT 的等待，等到它兑现时旧一轮的后续已经跑完。
    await uploadContent.mock.results[0]?.value
    expect(deps.completeUpload).not.toHaveBeenCalled()
    expect(latestItem(snapshots).status).toBe('uploading')

    settlers[1]?.()
    await vi.waitFor(() => expect(latestItem(snapshots).status).toBe('available'))
    expect(deps.createUpload).toHaveBeenCalledTimes(1)
    expect(deps.completeUpload).toHaveBeenCalledTimes(1)
  })

  it('aborts active work and suppresses later emissions after dispose', async () => {
    let resolveCreate: ((value: AttachmentUploadSession) => void) | undefined
    let createSignal: AbortSignal | undefined
    const createUpload = vi.fn((
      _input: Parameters<RecordAttachmentQueueDependencies['createUpload']>[0],
      signal: AbortSignal,
    ) => {
      createSignal = signal
      return new Promise<AttachmentUploadSession>((resolve) => {
        resolveCreate = resolve
      })
    })
    const snapshots: RecordAttachmentQueueItem[][] = []
    const controller = createRecordAttachmentQueueController({
      draftId: 'rdf_queue',
      dependencies: dependencies({ createUpload }),
      onChange: (items) => snapshots.push([...items]),
    })

    controller.enqueue([new File(['safe content'], 'incident.txt', { type: 'text/plain' })])
    await vi.waitFor(() => expect(latestItem(snapshots).status).toBe('creating'))
    const emissionsBeforeDispose = snapshots.length
    controller.dispose()
    expect(createSignal?.aborted).toBe(true)
    resolveCreate?.(session())
    await Promise.resolve()
    await Promise.resolve()

    expect(snapshots).toHaveLength(emissionsBeforeDispose)
  })
})
