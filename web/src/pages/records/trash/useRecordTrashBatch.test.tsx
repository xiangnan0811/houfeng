import { act, renderHook, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { ApiError } from '../../../lib/apiRequest'
import type {
  RecordDeletionExecuteInput,
  RecordDeletionOperation,
  RecordDeletionPreview,
  RecordDeletionTrashBasis,
  RecordLifecycleBasis,
  RecordLifecycleResult,
  RecordTrashItem,
} from '../../../lib/types'

const api = vi.hoisted(() => ({
  previewRecordPermanentDeletion: vi.fn<(id: string, signal?: AbortSignal, trashBasis?: RecordDeletionTrashBasis) => Promise<RecordDeletionPreview>>(),
  executeRecordPermanentDeletion: vi.fn<(id: string, input: RecordDeletionExecuteInput) => Promise<RecordDeletionOperation>>(),
  restoreRecordFromTrash: vi.fn<(id: string, input: RecordLifecycleBasis, key: string) => Promise<RecordLifecycleResult>>(),
  getRecordDeletionOperation: vi.fn<(id: string, signal?: AbortSignal) => Promise<RecordDeletionOperation>>(),
}))

vi.mock('../../../lib/recordsApi', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../../../lib/recordsApi')>()),
  ...api,
}))

import { type RecordTrashBatch, useRecordTrashBatch } from './useRecordTrashBatch'

type BatchResult = { current: RecordTrashBatch }

function item(id: string, overrides: Partial<RecordTrashItem> = {}): RecordTrashItem {
  return {
    record_id: id,
    title: `标题 ${id}`,
    current_revision_id: `rrv_${id}`,
    lock_version: 3,
    authorization_epoch: 2,
    trashed_at: '2026-11-01T00:00:00Z',
    logical_bytes: 100,
    protected: false,
    overdue: true,
    grace_until: null,
    earliest_cleanup_at: null,
    suggested: true,
    ...overrides,
  }
}

function basis(entry: RecordTrashItem) {
  return {
    current_revision_id: entry.current_revision_id,
    lock_version: entry.lock_version,
    authorization_epoch: entry.authorization_epoch,
    trashed_at: entry.trashed_at,
  }
}

function preview(recordId: string, generation = 1, expiresAt = new Date(Date.now() + 600_000).toISOString()): RecordDeletionPreview {
  return {
    reservation_id: `drs_${recordId}_${generation}`,
    deletion_request_token: `drt1_${recordId}_${generation}`,
    expires_at: expiresAt,
    online_purge_scopes: ['record_core'],
    surviving_copies: [],
    completion_scope: 'online_only',
    backup_inventory: { availability: 'unavailable', managed_backup: null },
  }
}

const stale = () => new ApiError(409, 'stale', { code: 'deletion_preview_stale' })
const unavailable = () => new ApiError(503, 'unavailable', { code: 'deletion_safety_unavailable' })
const purged = (recordId: string) => ({ operation_id: `rpo_${recordId}`, state: 'online_purged' as const })

function setup() {
  const onSettled = vi.fn()
  const hook = renderHook(() => useRecordTrashBatch({ onSettled }))
  return { ...hook, onSettled }
}

function row(result: BatchResult, recordId: string) {
  return result.current.progress.find((entry) => entry.record_id === recordId)
}

function executedTokens(recordId: string) {
  return api.executeRecordPermanentDeletion.mock.calls
    .filter(([id]) => id === recordId)
    .map(([, input]) => input.deletion_request_token)
}

async function reviewAndConfirm(result: BatchResult, items: RecordTrashItem[]) {
  await act(() => result.current.startDeleteReview(items))
  expect(result.current.review?.phase).toBe('ready')
  act(() => result.current.confirmDelete())
  await waitFor(() => expect(result.current.running).toBe(false))
}

beforeEach(() => {
  for (const mock of Object.values(api)) mock.mockReset()
})

afterEach(() => {
  vi.useRealTimers()
})

describe('useRecordTrashBatch', () => {
  it('rejects a record restored before preview and never offers it for confirmation', async () => {
    const restored = item('rec_restored')
    const kept = item('rec_kept')
    api.previewRecordPermanentDeletion.mockImplementation(async (id: string) => {
      if (id === restored.record_id) throw stale()
      return preview(id)
    })
    api.executeRecordPermanentDeletion.mockImplementation(async (id: string) => purged(id))
    const { result } = setup()

    await act(() => result.current.startDeleteReview([restored, kept]))
    expect(api.previewRecordPermanentDeletion.mock.calls).toEqual([
      [restored.record_id, undefined, basis(restored)],
      [kept.record_id, undefined, basis(kept)],
    ])
    expect(result.current.review?.rows.map((entry) => [entry.record_id, entry.status])).toEqual([
      [restored.record_id, 'preview_failed'],
      [kept.record_id, 'previewed'],
    ])

    act(() => result.current.confirmDelete())
    await waitFor(() => expect(row(result, kept.record_id)?.status).toBe('purged'))
    expect(api.executeRecordPermanentDeletion).toHaveBeenCalledTimes(1)
    expect(row(result, restored.record_id)).toMatchObject({ status: 'failed', failure: { kind: 'changed', retry: 'none' } })
  })

  it('re-previews a record restored after preview with the original selection basis and cannot confirm it', async () => {
    const target = item('rec_1')
    api.previewRecordPermanentDeletion.mockResolvedValueOnce(preview(target.record_id)).mockRejectedValueOnce(stale())
    api.executeRecordPermanentDeletion.mockRejectedValueOnce(stale())
    const { result } = setup()

    await reviewAndConfirm(result, [target])
    expect(row(result, target.record_id)?.failure?.retry).toBe('review')

    act(() => result.current.retryUnresolved())
    await waitFor(() => expect(result.current.review?.phase).toBe('ready'))
    expect(api.previewRecordPermanentDeletion.mock.calls).toEqual([
      [target.record_id, undefined, basis(target)],
      [target.record_id, undefined, basis(target)],
    ])
    expect(result.current.review?.rows[0]?.status).toBe('preview_failed')
    act(() => result.current.confirmDelete())
    expect(api.executeRecordPermanentDeletion).toHaveBeenCalledTimes(1)

    act(() => result.current.cancelReview())
    expect(row(result, target.record_id)).toMatchObject({ status: 'failed', preview: null, failure: { retry: 'none' } })
  })

  it('keeps a row whose preview failed temporarily in progress and reviews it again on retry', async () => {
    const ok = item('rec_ok')
    const flaky = item('rec_flaky', { lock_version: 9 })
    let flakyFailures = 1
    api.previewRecordPermanentDeletion.mockImplementation(async (id: string) => {
      if (id === flaky.record_id && flakyFailures > 0) {
        flakyFailures -= 1
        throw unavailable()
      }
      return preview(id)
    })
    api.executeRecordPermanentDeletion.mockImplementation(async (id: string) => purged(id))
    const { result } = setup()

    await reviewAndConfirm(result, [ok, flaky])
    expect(row(result, ok.record_id)?.status).toBe('purged')
    expect(row(result, flaky.record_id)).toMatchObject({ status: 'failed', failure: { retry: 'review' } })
    expect(executedTokens(flaky.record_id)).toEqual([])

    act(() => result.current.retryUnresolved())
    await waitFor(() => expect(result.current.review?.phase).toBe('ready'))
    expect(result.current.review?.rows.map((entry) => entry.record_id)).toEqual([flaky.record_id])
    expect(api.previewRecordPermanentDeletion).toHaveBeenLastCalledWith(flaky.record_id, undefined, basis(flaky))
    expect(executedTokens(flaky.record_id)).toEqual([])

    act(() => result.current.confirmDelete())
    await waitFor(() => expect(row(result, flaky.record_id)?.status).toBe('purged'))
    expect(result.current.progress).toHaveLength(2)
  })

  it('advances a stale row to fresh review even when the ambiguous row keeps failing', async () => {
    const ambiguous = item('rec_ambiguous')
    const changed = item('rec_changed')
    const generations = new Map<string, number>()
    api.previewRecordPermanentDeletion.mockImplementation(async (id: string) => {
      const generation = (generations.get(id) ?? 0) + 1
      generations.set(id, generation)
      return preview(id, generation)
    })
    api.executeRecordPermanentDeletion.mockImplementation(async (id: string) => {
      throw id === ambiguous.record_id ? new TypeError('network down') : stale()
    })
    const { result } = setup()

    await reviewAndConfirm(result, [ambiguous, changed])
    expect(row(result, ambiguous.record_id)?.failure?.retry).toBe('same')
    expect(row(result, changed.record_id)?.failure?.retry).toBe('review')

    act(() => result.current.retryUnresolved())
    await waitFor(() => expect(result.current.review?.phase).toBe('ready'))
    expect(executedTokens(ambiguous.record_id)).toEqual([`drt1_${ambiguous.record_id}_1`, `drt1_${ambiguous.record_id}_1`])
    expect(row(result, ambiguous.record_id)?.failure?.retry).toBe('same')
    expect(result.current.review?.rows.map((entry) => entry.record_id)).toEqual([changed.record_id])
    expect(api.previewRecordPermanentDeletion).toHaveBeenLastCalledWith(changed.record_id, undefined, basis(changed))
    expect(api.previewRecordPermanentDeletion.mock.calls.filter(([id]) => id === ambiguous.record_id)).toHaveLength(1)
  })

  it('reviews a resubmitted row in the same retry once the server definitively rejects it as stale', async () => {
    const target = item('rec_1')
    api.previewRecordPermanentDeletion.mockImplementation(async (id: string) => preview(id))
    api.executeRecordPermanentDeletion.mockRejectedValueOnce(unavailable()).mockRejectedValueOnce(stale())
    const { result } = setup()

    await reviewAndConfirm(result, [target])
    expect(row(result, target.record_id)?.failure?.retry).toBe('same')

    act(() => result.current.retryUnresolved())
    await waitFor(() => expect(result.current.review?.phase).toBe('ready'))
    expect(executedTokens(target.record_id)).toEqual([`drt1_${target.record_id}_1`, `drt1_${target.record_id}_1`])
    expect(api.previewRecordPermanentDeletion.mock.calls).toEqual([
      [target.record_id, undefined, basis(target)],
      [target.record_id, undefined, basis(target)],
    ])
  })

  it('replays the original token after an ambiguous failure even when the client thinks the preview expired', async () => {
    const target = item('rec_1')
    api.previewRecordPermanentDeletion.mockResolvedValue(preview(target.record_id, 1, new Date(Date.now() - 60_000).toISOString()))
    api.executeRecordPermanentDeletion.mockRejectedValueOnce(new ApiError(502, 'bad gateway')).mockResolvedValueOnce(purged(target.record_id))
    const { result } = setup()

    await reviewAndConfirm(result, [target])
    expect(row(result, target.record_id)?.failure?.retry).toBe('same')

    act(() => result.current.retryUnresolved())
    await waitFor(() => expect(row(result, target.record_id)?.status).toBe('purged'))
    expect(executedTokens(target.record_id)).toEqual([`drt1_${target.record_id}_1`, `drt1_${target.record_id}_1`])
    expect(api.previewRecordPermanentDeletion).toHaveBeenCalledTimes(1)
    expect(result.current.review).toBeNull()
  })

  it('keeps unresolved and completed rows out of fresh delete and restore batches', async () => {
    const ambiguous = item('rec_ambiguous')
    const done = item('rec_done')
    const free = item('rec_free')
    api.previewRecordPermanentDeletion.mockImplementation(async (id: string) => preview(id))
    api.executeRecordPermanentDeletion.mockImplementation(async (id: string) => {
      if (id === ambiguous.record_id) throw new TypeError('network down')
      return purged(id)
    })
    const { result } = setup()

    await reviewAndConfirm(result, [ambiguous, done])
    expect(row(result, ambiguous.record_id)?.failure?.retry).toBe('same')
    expect(row(result, done.record_id)?.status).toBe('purged')

    await act(() => result.current.startDeleteReview([ambiguous, done]))
    expect(result.current.review).toBeNull()
    act(() => result.current.startRestore([ambiguous, done]))
    expect(result.current.restoreCandidates).toBeNull()
    expect(api.previewRecordPermanentDeletion).toHaveBeenCalledTimes(2)

    await act(() => result.current.startDeleteReview([ambiguous, free]))
    expect(result.current.review?.rows.map((entry) => entry.record_id)).toEqual([free.record_id])
    act(() => result.current.cancelReview())
    expect(row(result, ambiguous.record_id)?.preview?.deletion_request_token).toBe(`drt1_${ambiguous.record_id}_1`)
  })

  it('never lets a fresh selection review rewrite a row awaiting re-review, even when its preview fails', async () => {
    const target = item('rec_1')
    api.previewRecordPermanentDeletion
      .mockResolvedValueOnce(preview(target.record_id))
      .mockRejectedValueOnce(new ApiError(404, 'not found', { code: 'resource_not_found' }))
    api.executeRecordPermanentDeletion.mockRejectedValueOnce(stale())
    const { result } = setup()

    await reviewAndConfirm(result, [target])
    const before = row(result, target.record_id)
    expect(before?.failure?.retry).toBe('review')

    await act(() => result.current.startDeleteReview([target]))
    expect(result.current.review?.rows[0]).toMatchObject({ status: 'preview_failed', failure: { retry: 'none' } })
    act(() => result.current.cancelReview())
    expect(row(result, target.record_id)).toEqual(before)
  })

  it('clears settled results but keeps an ambiguous row and replays its original token', async () => {
    const ambiguous = item('rec_ambiguous')
    const done = item('rec_done')
    api.previewRecordPermanentDeletion.mockImplementation(async (id: string) => preview(id))
    api.executeRecordPermanentDeletion
      .mockImplementationOnce(async () => { throw new ApiError(504, 'timeout') })
      .mockImplementation(async (id: string) => purged(id))
    const { result } = setup()

    await reviewAndConfirm(result, [ambiguous, done])
    act(() => result.current.clearProgress())
    expect(result.current.progress.map((entry) => entry.record_id)).toEqual([ambiguous.record_id])

    act(() => result.current.retryUnresolved())
    await waitFor(() => expect(row(result, ambiguous.record_id)?.status).toBe('purged'))
    expect(executedTokens(ambiguous.record_id)).toEqual([`drt1_${ambiguous.record_id}_1`, `drt1_${ambiguous.record_id}_1`])
  })

  it('re-reads an accepted deletion whose status read failed without resubmitting it', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const target = item('rec_1')
    api.previewRecordPermanentDeletion.mockResolvedValue(preview(target.record_id))
    api.executeRecordPermanentDeletion.mockResolvedValue({ operation_id: 'rpo_1', state: 'online_purging' })
    api.getRecordDeletionOperation.mockRejectedValueOnce(unavailable()).mockResolvedValueOnce({ operation_id: 'rpo_1', state: 'online_purged' })
    const { result } = setup()

    await reviewAndConfirm(result, [target])
    await act(() => vi.advanceTimersByTimeAsync(2_000))
    await waitFor(() => expect(row(result, target.record_id)?.failure?.retry).toBe('status'))

    act(() => result.current.retryUnresolved())
    await act(() => vi.advanceTimersByTimeAsync(2_000))
    await waitFor(() => expect(row(result, target.record_id)?.status).toBe('purged'))
    expect(api.executeRecordPermanentDeletion).toHaveBeenCalledTimes(1)
    expect(api.previewRecordPermanentDeletion).toHaveBeenCalledTimes(1)
    expect(result.current.review).toBeNull()
  })
})
