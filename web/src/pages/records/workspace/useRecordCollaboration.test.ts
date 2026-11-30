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
    expect(result.current.state).toBe('error')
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
