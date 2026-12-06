import { act, renderHook, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { ApiError } from '../../../lib/apiRequest'
import type { RecordComment } from '../../../lib/types'
import { useRecordCollaboration } from './useRecordCollaboration'

const collab = vi.hoisted(() => ({
  listRecordActions: vi.fn(),
  listRecordComments: vi.fn(),
  getRecordWatch: vi.fn(),
  createRecordAction: vi.fn(),
  updateRecordAction: vi.fn(),
  transitionRecordAction: vi.fn(),
  createRecordComment: vi.fn(),
  editRecordComment: vi.fn(),
  redactRecordComment: vi.fn(),
  setRecordWatch: vi.fn(),
}))
vi.mock('../../../lib/recordCollaborationApi', () => collab)

const comment = {
  comment_id: 'rcm_one', record_id: 'rec_one', author_id: 'usr_self', version: 2, state: 'active',
  body_markdown: '原文', render_model: null, reply_to_comment_id: '', mention_user_ids: ['usr_gone'],
  created_at: '2026-08-17T09:00:00Z', updated_at: '2026-08-17T10:00:00Z', redacted_at: null,
} as unknown as RecordComment

const edit = {
  mode: 'edit' as const, comment_id: 'rcm_one', version: 2, body_markdown: '新内容',
  reply_to_comment_id: '', mention_user_ids: ['usr_gone'],
}

describe('useRecordCollaboration comment writes', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    collab.listRecordActions.mockResolvedValue({ items: [] })
    collab.listRecordComments.mockResolvedValue({ comments: [comment] })
    collab.getRecordWatch.mockResolvedValue(null)
  })

  it('keeps the surface ready and reports a recoverable outcome when the server rejects comment content', async () => {
    collab.editRecordComment.mockRejectedValueOnce(new ApiError(422, 'comment content is invalid', { code: 'comment_invalid' }))
    const { result } = renderHook(() => useRecordCollaboration('rec_one', 'read'))
    await waitFor(() => expect(result.current.state).toBe('ready'))

    let outcome: unknown
    await act(async () => { outcome = await result.current.submitComment(edit) })

    expect(outcome).toBe('invalid')
    expect(result.current.state).toBe('ready')
    expect(result.current.busy).toBe(false)
    expect(result.current.comments).toEqual([comment])
    expect(collab.listRecordComments).toHaveBeenCalledTimes(1)
  })

  it('still clears the collaboration surface when access is denied or the record is gone', async () => {
    collab.editRecordComment.mockRejectedValueOnce(new ApiError(404, 'not found'))
    const { result } = renderHook(() => useRecordCollaboration('rec_one', 'read'))
    await waitFor(() => expect(result.current.state).toBe('ready'))

    let outcome: unknown
    await act(async () => { outcome = await result.current.submitComment(edit) })

    expect(outcome).toBe('failed')
    expect(result.current.state).toBe('revoked')
    expect(result.current.comments).toEqual([])
  })

  it('reports a saved outcome after refreshing from the server list', async () => {
    const updated = { ...comment, version: 3, body_markdown: '新内容', mention_user_ids: [] }
    collab.editRecordComment.mockResolvedValueOnce({})
    collab.listRecordComments.mockResolvedValueOnce({ comments: [comment] }).mockResolvedValueOnce({ comments: [updated] })
    const { result } = renderHook(() => useRecordCollaboration('rec_one', 'read'))
    await waitFor(() => expect(result.current.state).toBe('ready'))

    let outcome: unknown
    await act(async () => { outcome = await result.current.submitComment({ ...edit, mention_user_ids: [] }) })

    expect(outcome).toBe('saved')
    expect(result.current.comments).toEqual([updated])
  })
})

const values = {
  title: 'inspect logs', details: 'inspect logs', assignee_id: 'usr_self', due_at: null, subject_revision_id: 'rrv_one',
}

const receipt = {
  action_id: 'act_new', record_id: 'rec_one', version: 1, status: 'open', event_kind: 'created', replayed: false,
  changed_at: '2026-08-17T11:00:00Z',
}

const created = { action_id: 'act_new', record_id: 'rec_one', title: 'inspect logs', status: 'open', version: 1 }

const watch = {
  record_id: 'rec_one', preference: 'default', version: 1,
  sources: { author: true, owner: false, participant: false, comment: false, mention: false, action: false },
}

// lib 目标为 ES2023，没有 Promise.withResolvers。
function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>((res) => { resolve = res })
  return { promise, resolve }
}

async function readyHook() {
  const hook = renderHook(({ id }) => useRecordCollaboration(id, 'edit'), { initialProps: { id: 'rec_one' as string | undefined } })
  await waitFor(() => expect(hook.result.current.promotion).toBe('ready'))
  return hook
}

describe('useRecordCollaboration checklist promotion', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    collab.listRecordActions.mockResolvedValue({ items: [] })
    collab.listRecordComments.mockResolvedValue({ comments: [comment] })
    collab.getRecordWatch.mockResolvedValue(null)
  })

  it('waits for the collaboration reads before a promotion can be sent', async () => {
    const initial = deferred<{ items: unknown[] }>()
    collab.listRecordActions.mockReturnValueOnce(initial.promise)
    const { result } = renderHook(() => useRecordCollaboration('rec_one', 'edit'))

    expect(result.current.promotion).toBe('waiting')
    act(() => result.current.submitPromotion(values))
    expect(collab.createRecordAction).not.toHaveBeenCalled()

    await act(async () => initial.resolve({ items: [] }))
    expect(result.current.promotion).toBe('ready')
  })

  it('sends one request for repeated confirmation in the same frame', async () => {
    const post = deferred<typeof receipt>()
    collab.createRecordAction.mockReturnValueOnce(post.promise)
    const { result } = await readyHook()

    act(() => {
      result.current.submitPromotion(values)
      result.current.submitPromotion(values)
    })
    expect(result.current.promotion).toBe('submitting')
    expect(result.current.busy).toBe(true)
    expect(collab.createRecordAction).toHaveBeenCalledTimes(1)

    collab.listRecordActions.mockResolvedValueOnce({ items: [created] })
    await act(async () => post.resolve(receipt))
    expect(result.current.promotion).toBe('created')
    expect(result.current.actions).toEqual([created])
  })

  it('lets the operator confirm again with a new key after a known validation rejection', async () => {
    collab.createRecordAction
      .mockRejectedValueOnce(new ApiError(422, 'action content is invalid', { code: 'action_invalid' }))
      .mockResolvedValueOnce(receipt)
    const { result } = await readyHook()

    await act(async () => result.current.submitPromotion(values))
    expect(result.current.promotion).toBe('rejected')
    expect(result.current.state).toBe('ready')
    expect(result.current.comments).toEqual([comment])

    collab.listRecordActions.mockResolvedValueOnce({ items: [created] })
    await act(async () => result.current.submitPromotion(values))
    expect(result.current.promotion).toBe('created')
    const [first, second] = collab.createRecordAction.mock.calls
    expect(second?.[1]).toEqual(first?.[1])
    expect(second?.[2]).not.toBe(first?.[2])
  })

  it('keeps an unconfirmed attempt across dismissal and replays only the original body and key', async () => {
    collab.createRecordAction
      .mockRejectedValueOnce(new TypeError('Failed to fetch'))
      .mockRejectedValueOnce(new ApiError(422, 'action content is invalid', { code: 'action_invalid' }))
      .mockResolvedValueOnce({ ...receipt, replayed: true })
    const { result } = await readyHook()

    await act(async () => result.current.submitPromotion(values))
    expect(result.current.promotion).toBe('unconfirmed')
    expect(result.current.promotionTitle).toBe('inspect logs')

    act(() => result.current.dismissPromotion())
    expect(result.current.promotion).toBe('unconfirmed')
    // 未确认期间的新确认不能换新幂等键再发一次。
    await act(async () => result.current.submitPromotion({ ...values, title: 'other' }))
    expect(collab.createRecordAction).toHaveBeenCalledTimes(1)

    // 重放被拒绝不能说明原请求未生效。
    await act(async () => result.current.retryPromotionConfirmation())
    expect(result.current.promotion).toBe('unconfirmed')

    collab.listRecordActions.mockResolvedValueOnce({ items: [created] })
    await act(async () => result.current.retryPromotionConfirmation())
    expect(result.current.promotion).toBe('created')
    expect(result.current.actions).toEqual([created])
    const calls = collab.createRecordAction.mock.calls
    expect(calls).toHaveLength(3)
    for (const call of calls) expect(call).toEqual(calls[0])
    expect(calls[0]?.[1]).toEqual(values)
  })

  it('recovers the action list with a read only after the creation receipt', async () => {
    collab.createRecordAction.mockResolvedValueOnce(receipt)
    collab.listRecordActions
      .mockResolvedValueOnce({ items: [] })
      .mockRejectedValueOnce(new ApiError(503, 'record service unavailable'))
      .mockRejectedValueOnce(new TypeError('Failed to fetch'))
      .mockResolvedValueOnce({ items: [created] })
    const { result } = await readyHook()

    await act(async () => result.current.submitPromotion(values))
    expect(result.current.promotion).toBe('refresh-failed')
    expect(result.current.promotionTitle).toBe('inspect logs')
    expect(result.current.actionState).toBe('error')
    expect(result.current.actions).toEqual([])
    expect(result.current.state).toBe('ready')
    expect(result.current.comments).toEqual([comment])

    act(() => result.current.dismissPromotion())
    expect(result.current.promotion).toBe('refresh-failed')
    await act(async () => result.current.retryPromotionRefresh())
    expect(result.current.promotion).toBe('refresh-failed')

    await act(async () => result.current.retryPromotionRefresh())
    expect(result.current.promotion).toBe('created')
    expect(result.current.actionState).toBe('ready')
    expect(result.current.actions).toEqual([created])
    expect(collab.createRecordAction).toHaveBeenCalledTimes(1)
    expect(collab.listRecordActions).toHaveBeenCalledTimes(4)

    act(() => result.current.dismissPromotion())
    expect(result.current.promotion).toBe('ready')
  })

  it('ignores a late receipt after the workspace scope closes', async () => {
    const post = deferred<typeof receipt>()
    collab.createRecordAction.mockReturnValueOnce(post.promise)
    const { result, rerender } = await readyHook()

    act(() => result.current.submitPromotion(values))
    rerender({ id: undefined })
    await act(async () => post.resolve(receipt))

    expect(result.current.promotion).toBe('unavailable')
    expect(result.current.busy).toBe(false)
    expect(collab.listRecordActions).toHaveBeenCalledTimes(1)

    rerender({ id: 'rec_one' })
    await waitFor(() => expect(result.current.promotion).toBe('ready'))
  })

  it('clears protected collaboration data and intent when access is lost', async () => {
    collab.createRecordAction.mockRejectedValueOnce(new ApiError(404, 'not found'))
    const { result } = await readyHook()

    await act(async () => result.current.submitPromotion(values))

    expect(result.current.state).toBe('revoked')
    expect(result.current.promotion).toBe('unavailable')
    expect(result.current.comments).toEqual([])
    act(() => result.current.retryPromotionConfirmation())
    expect(collab.createRecordAction).toHaveBeenCalledTimes(1)
  })

  it('drops an unconfirmed attempt when an ordinary write finds access lost', async () => {
    collab.getRecordWatch.mockResolvedValue(watch)
    collab.createRecordAction.mockRejectedValueOnce(new TypeError('Failed to fetch'))
    collab.setRecordWatch.mockRejectedValueOnce(new ApiError(404, 'not found'))
    const { result } = await readyHook()

    await act(async () => result.current.submitPromotion(values))
    act(() => result.current.dismissPromotion())
    expect(result.current.promotion).toBe('unconfirmed')
    await act(async () => result.current.setWatchPreference('watching'))

    expect(result.current.state).toBe('revoked')
    expect(result.current.actionState).toBe('revoked')
    expect(result.current.promotion).toBe('unavailable')
    expect(result.current.promotionTitle).toBeNull()
    expect(result.current.watch).toBeNull()
    act(() => result.current.retryPromotionConfirmation())
    expect(collab.createRecordAction).toHaveBeenCalledTimes(1)
  })

  it('restores the action list and its commands from a fresh read after an unrelated shared failure', async () => {
    collab.getRecordWatch.mockResolvedValue(watch)
    collab.createRecordAction.mockResolvedValueOnce(receipt)
    collab.listRecordActions
      .mockResolvedValueOnce({ items: [] })
      .mockRejectedValueOnce(new TypeError('Failed to fetch'))
      .mockResolvedValueOnce({ items: [created] })
    collab.setRecordWatch.mockRejectedValueOnce(new ApiError(503, 'record service unavailable'))
    const { result } = await readyHook()

    await act(async () => result.current.submitPromotion(values))
    act(() => result.current.dismissPromotion())
    await act(async () => result.current.setWatchPreference('watching'))
    expect(result.current.state).toBe('error')
    expect(result.current.actionState).toBe('error')
    expect(result.current.promotion).toBe('refresh-failed')

    await act(async () => result.current.retryPromotionRefresh())
    expect(result.current.promotion).toBe('created')
    expect(result.current.actionState).toBe('ready')
    expect(result.current.actions).toEqual([created])
    expect(result.current.state).toBe('error')
    expect(result.current.watch).toBeNull()
    expect(result.current.comments).toEqual([])

    collab.transitionRecordAction.mockResolvedValueOnce({})
    collab.listRecordActions.mockResolvedValueOnce({ items: [{ ...created, status: 'completed', version: 2 }] })
    await act(async () => result.current.transitionAction(created as never, 'complete'))
    expect(collab.transitionRecordAction).toHaveBeenCalledWith('rec_one', 'act_new', 'complete', 1, expect.any(String))
    expect(result.current.actions).toEqual([{ ...created, status: 'completed', version: 2 }])
    expect(collab.createRecordAction).toHaveBeenCalledTimes(1)
  })
})
