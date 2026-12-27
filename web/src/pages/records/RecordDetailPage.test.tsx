import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { ApiError } from '../../lib/apiRequest'
import type { RecordDetail } from '../../lib/types'
import { recordDetailFixture, recordRevisionFixture } from './testFixtures'
import { RecordDetailPage } from './RecordDetailPage'
import type * as DraftBuffers from './draftBuffer'

vi.mock('./draftBuffer', async (importOriginal) => {
  const actual = await importOriginal<typeof DraftBuffers>()
  return { ...actual, openIndexedDBDraftBuffer: () => actual.memoryDraftBufferStore() }
})

const api = vi.hoisted(() => ({
  getRecord: vi.fn(),
  getRecordRevision: vi.fn(),
  createRecordDraft: vi.fn(),
  patchRecordDraft: vi.fn(),
  createRecord: vi.fn(),
  createRecordRevision: vi.fn(),
  restoreRecordRevision: vi.fn(),
  archiveRecord: vi.fn(),
  restoreRecord: vi.fn(),
  listRecordDrafts: vi.fn().mockResolvedValue({ items: [] }),
  getRecordDraft: vi.fn(),
  createAttachmentUpload: vi.fn(),
  uploadAttachmentContent: vi.fn(),
  completeAttachmentUpload: vi.fn(),
  getAttachmentMetadata: vi.fn(),
  getAttachmentContent: vi.fn(),
  captureEvidencePreview: vi.fn(),
  getEvidenceSnapshot: vi.fn(),
}))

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

vi.mock('../../lib/auth-context', () => {
  const auth = {
    user: {
      user_id: 'usr_1',
      username: 'admin',
      role: 'admin',
      display_name: '管理员',
      runtime_capabilities: { records: true, comparison: true, portability: true },
      management_capabilities: { access: false },
    },
    loading: false,
    status: 'ready' as const,
    error: null,
    login: vi.fn(),
    logout: vi.fn(),
    refresh: vi.fn(),
    retry: vi.fn(),
  }
  return {
    useAuth: () => auth,
  }
})

vi.mock('../../lib/recordsApi', () => api)
vi.mock('../../lib/recordCollaborationApi', () => collab)

function renderDetail(path = '/records/rec_001') {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <Routes>
        <Route path="/records/:recordId" element={<RecordDetailPage />} />
      </Routes>
    </MemoryRouter>,
  )
}

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (error: unknown) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

const RETRY_MESSAGE = '上次请求结果未确认，记录未变化；再次确认会沿用同一请求重试'

async function openArchive() {
  fireEvent.click(await screen.findByRole('button', { name: '更多记录操作' }))
  fireEvent.click(screen.getByRole('menuitem', { name: '归档' }))
}

async function confirmArchive() {
  await openArchive()
  const dialog = screen.getByRole('alertdialog', { name: '归档记录' })
  fireEvent.click(within(dialog).getByRole('button', { name: '确认归档' }))
  return dialog
}

describe('RecordDetailPage', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    // 排队的一次性结果不随 clearAllMocks 清掉：失败用例剩下的结果不能流到下一个用例。
    api.getRecord.mockReset()
    api.archiveRecord.mockReset()
    collab.listRecordActions.mockResolvedValue({ items: [] })
    collab.listRecordComments.mockResolvedValue({ comments: [] })
    collab.getRecordWatch.mockResolvedValue({
      record_id: 'rec_001',
      preference: 'default',
      version: 1,
      sources: { author: true, owner: false, participant: false, comment: false, mention: false, action: false },
    })
  })

  it('renders the current revision body from the allowlisted model', async () => {
    api.getRecord.mockResolvedValue(recordDetailFixture())
    renderDetail()
    expect(screen.getByText('正在读取运维记录…')).toBeInTheDocument()
    expect(await screen.findByRole('heading', { name: 'Database outage' })).toBeInTheDocument()
    expect(await screen.findByRole('heading', { name: 'Details' })).toBeInTheDocument()
  })

  it('shows a revoked empty shell when authorization is closed', async () => {
    api.getRecord.mockRejectedValue(new ApiError(403, 'forbidden'))
    renderDetail()
    await waitFor(() => expect(screen.getByText('记录访问已撤销，当前内容已收起。')).toBeInTheDocument())
    expect(screen.queryByText('Database outage')).toBeNull()
  })

  it('rechecks only the detail after an archive commits but its readback fails', async () => {
    api.getRecord
      .mockResolvedValueOnce(recordDetailFixture())
      .mockRejectedValueOnce(new ApiError(503, 'unavailable'))
      .mockResolvedValueOnce(recordDetailFixture({ lifecycle: 'archived', lock_version: 8, authorization_epoch: 6 }))
    api.archiveRecord.mockResolvedValue({})
    renderDetail()

    await openArchive()
    const confirm = within(screen.getByRole('alertdialog', { name: '归档记录' })).getByRole('button', { name: '确认归档' })
    fireEvent.click(confirm)
    fireEvent.click(confirm)

    const recheck = await screen.findByRole('button', { name: '重查状态' })
    await waitFor(() => expect(recheck).toHaveFocus())
    expect(screen.queryByRole('link', { name: '编辑' })).toBeNull()
    expect(screen.queryByRole('button', { name: '归档' })).toBeNull()

    fireEvent.click(recheck)
    expect(await screen.findByText('已归档')).toBeInTheDocument()
    expect(api.archiveRecord).toHaveBeenCalledTimes(1)
    expect(api.archiveRecord).toHaveBeenCalledWith('rec_001', expect.any(String))
    expect(api.getRecord).toHaveBeenCalledTimes(3)
    await waitFor(() => expect(screen.getByRole('button', { name: '更多记录操作' })).toHaveFocus())
    expect(screen.queryByRole('link', { name: '编辑' })).toBeNull()
  })

  it('reuses the unresolved request key when the retry prompt is dismissed with Escape and reopened', async () => {
    api.getRecord
      .mockResolvedValueOnce(recordDetailFixture())
      .mockResolvedValueOnce(recordDetailFixture())
      .mockResolvedValueOnce(recordDetailFixture({ lifecycle: 'archived', lock_version: 8 }))
    api.archiveRecord.mockRejectedValueOnce(new TypeError('Failed to fetch')).mockResolvedValueOnce({})
    renderDetail()

    await confirmArchive()
    await waitFor(() => expect(screen.getByText(RETRY_MESSAGE)).toHaveFocus())
    fireEvent.keyDown(document, { key: 'Escape' })
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())

    await openArchive()
    const reopened = screen.getByRole('alertdialog', { name: '归档记录' })
    expect(within(reopened).getByText(RETRY_MESSAGE)).toBeInTheDocument()
    fireEvent.click(within(reopened).getByRole('button', { name: '确认归档' }))

    expect(await screen.findByText('记录已归档')).toBeInTheDocument()
    expect(api.archiveRecord).toHaveBeenCalledTimes(2)
    expect(new Set(api.archiveRecord.mock.calls.map(([, key]) => key)).size).toBe(1)
  })

  it('starts a fresh request when a newer reading changes the basis of a dismissed retry', async () => {
    api.getRecord
      .mockResolvedValueOnce(recordDetailFixture())
      .mockResolvedValueOnce(recordDetailFixture())
      .mockResolvedValueOnce(recordDetailFixture({ lock_version: 8 }))
      .mockResolvedValueOnce(recordDetailFixture({ lifecycle: 'archived', lock_version: 9 }))
    api.archiveRecord.mockRejectedValueOnce(new TypeError('Failed to fetch')).mockResolvedValueOnce({})
    renderDetail()

    await confirmArchive()
    await screen.findByText(RETRY_MESSAGE)
    fireEvent.click(within(screen.getByRole('alertdialog')).getByRole('button', { name: '取消' }))
    await act(async () => {
      window.dispatchEvent(new Event('online'))
    })
    await waitFor(() => expect(api.getRecord).toHaveBeenCalledTimes(3))

    await openArchive()
    const reopened = screen.getByRole('alertdialog', { name: '归档记录' })
    expect(within(reopened).queryByText(RETRY_MESSAGE)).toBeNull()
    fireEvent.click(within(reopened).getByRole('button', { name: '确认归档' }))

    expect(await screen.findByText('记录已归档')).toBeInTheDocument()
    expect(api.archiveRecord).toHaveBeenCalledTimes(2)
    expect(new Set(api.archiveRecord.mock.calls.map(([, key]) => key)).size).toBe(2)
  })

  it('rechecks read-only when the network returns while the archive result is unconfirmed', async () => {
    api.getRecord
      .mockResolvedValueOnce(recordDetailFixture())
      .mockRejectedValueOnce(new ApiError(503, 'unavailable'))
      .mockResolvedValueOnce(recordDetailFixture({ lifecycle: 'archived', lock_version: 8 }))
    api.archiveRecord.mockRejectedValueOnce(new TypeError('Failed to fetch'))
    renderDetail()

    await confirmArchive()
    await waitFor(() => expect(screen.getByRole('button', { name: '重查状态' })).toHaveFocus())
    expect(screen.getByRole('heading', { name: 'Details' })).toBeInTheDocument()

    await act(async () => {
      window.dispatchEvent(new Event('online'))
    })
    expect(await screen.findByText('记录已归档')).toBeInTheDocument()
    expect(api.archiveRecord).toHaveBeenCalledTimes(1)
    expect(api.getRecord).toHaveBeenCalledTimes(3)
  })

  it('closes the record and focuses the revoked heading when an automatic recheck is denied', async () => {
    api.getRecord
      .mockResolvedValueOnce(recordDetailFixture())
      .mockRejectedValueOnce(new ApiError(503, 'unavailable'))
      .mockRejectedValueOnce(new ApiError(404, 'not found'))
    api.archiveRecord.mockRejectedValueOnce(new ApiError(404, 'not found'))
    renderDetail()

    await confirmArchive()
    await waitFor(() => expect(screen.getByRole('button', { name: '重查状态' })).toHaveFocus())
    expect(screen.getByText(/记录访问待确认：/)).toBeInTheDocument()
    expect(screen.queryByText('Database outage')).toBeNull()

    await act(async () => {
      window.dispatchEvent(new Event('online'))
    })
    expect((await screen.findByText('记录访问已撤销，当前内容已收起。')).parentElement).toHaveFocus()
    expect(api.archiveRecord).toHaveBeenCalledTimes(1)
    expect(api.getRecord).toHaveBeenCalledTimes(3)
  })

  it('keeps focus on the pending status and ignores a background read issued before submission', async () => {
    const background = deferred<RecordDetail>()
    const post = deferred<unknown>()
    api.getRecord
      .mockResolvedValueOnce(recordDetailFixture())
      .mockReturnValueOnce(background.promise)
      .mockResolvedValueOnce(recordDetailFixture({ lifecycle: 'archived', lock_version: 8 }))
    api.archiveRecord.mockReturnValueOnce(post.promise)
    renderDetail()

    await screen.findByRole('button', { name: '更多记录操作' })
    await act(async () => {
      window.dispatchEvent(new Event('online'))
    })
    const dialog = await confirmArchive()
    const pending = await within(dialog).findByRole('status')
    expect(pending).toHaveTextContent('正在提交并核对记录状态')
    expect(pending).toHaveFocus()
    expect(within(dialog).getByRole('button', { name: '关闭' })).toBeDisabled()
    fireEvent.keyDown(document, { key: 'Escape' })
    expect(screen.getByRole('alertdialog', { name: '归档记录' })).toBeInTheDocument()

    await act(async () => {
      background.reject(new ApiError(403, 'forbidden'))
    })
    await act(async () => {
      post.resolve({})
    })
    expect(await screen.findByText('记录已归档')).toBeInTheDocument()
    expect(screen.queryByText('记录访问已撤销')).toBeNull()
    expect(screen.getByRole('button', { name: '更多记录操作' })).toHaveFocus()
  })

  it('applies a newer background reading to the header and body together and drops the stale archive notice', async () => {
    api.getRecord
      .mockResolvedValueOnce(recordDetailFixture())
      .mockResolvedValueOnce(recordDetailFixture({ lifecycle: 'archived', lock_version: 8 }))
      .mockResolvedValueOnce(recordDetailFixture({
        lock_version: 10,
        current: recordRevisionFixture({ revision_id: 'rrv_002', revision_no: 2, title: 'Database outage follow-up' }),
      }))
    api.archiveRecord.mockResolvedValueOnce({})
    renderDetail()

    await confirmArchive()
    expect(await screen.findByText('记录已归档')).toBeInTheDocument()

    await act(async () => {
      window.dispatchEvent(new Event('online'))
    })
    expect(await screen.findByRole('heading', { level: 1, name: 'Database outage follow-up' })).toBeInTheDocument()
    expect(screen.queryByText('记录已归档')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: '更多记录操作' }))
    expect(screen.getByRole('menuitem', { name: '归档' })).toBeInTheDocument()
  })
})
