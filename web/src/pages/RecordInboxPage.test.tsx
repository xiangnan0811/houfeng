import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { ApiError } from '../lib/apiRequest'
import { broadcastRecordInvalidation } from '../lib/recordSecurity'
import * as unreadApi from '../lib/recordInboxUnreadApi'
import * as recordsApi from '../lib/recordsApi'
import { recordDetailFixture } from './records/testFixtures'
import type { RecordNotification } from '../lib/types'
import { RecordInboxPage } from './RecordInboxPage'
import type * as DraftBufferModule from './records/draftBuffer'

const api = vi.hoisted(() => ({
  list: vi.fn(),
  target: vi.fn(),
  read: vi.fn(),
  unread: vi.fn(),
  dismiss: vi.fn(),
}))

vi.mock('../lib/auth-context', () => ({
  useAuth: () => ({ user: { user_id: 'usr_inbox' } }),
}))
vi.mock('./records/draftBuffer', async (importOriginal) => {
  const actual = await importOriginal<typeof DraftBufferModule>()
  return { ...actual, openIndexedDBDraftBuffer: () => actual.memoryDraftBufferStore() }
})
vi.mock('../lib/recordsApi', () => ({ getRecord: vi.fn() }))

vi.mock('../lib/recordCollaborationApi', () => ({
  listRecordNotifications: api.list,
  getRecordNotificationTarget: api.target,
  markRecordNotificationRead: api.read,
  markRecordNotificationUnread: api.unread,
  dismissRecordNotification: api.dismiss,
}))

const unreadNotification: RecordNotification = {
  notification_id: 'rnt_001',
  record_id: 'rec_001',
  event_kind: 'comment_mentioned',
  subject_kind: 'comment',
  subject_id: 'rcm_001',
  source_version: 3,
  reason: 'mention',
  mandatory: true,
  event_at: '2026-08-17T09:30:00Z',
  read_at: null,
  dismissed_at: null,
}

const actionNotification: RecordNotification = {
  ...unreadNotification,
  notification_id: 'rnt_002',
  event_kind: 'action_assigned',
  subject_kind: 'action',
  subject_id: 'ract_002',
  reason: 'assignee',
}

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (error: unknown) => void
  const promise = new Promise<T>((resolvePromise, rejectPromise) => {
    resolve = resolvePromise
    reject = rejectPromise
  })
  return { promise, resolve, reject }
}

function renderPage() {
  return render(<MemoryRouter><RecordInboxPage /></MemoryRouter>)
}

describe('RecordInboxPage', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    Object.values(api).forEach((mock) => mock.mockReset())
    vi.mocked(recordsApi.getRecord).mockResolvedValue(recordDetailFixture())
    api.target.mockResolvedValue({ record_id: 'rec_001', subject_kind: 'comment', subject_id: 'rcm_001' })
    api.read.mockImplementation(async () => ({ ...unreadNotification, read_at: '2026-08-17T10:00:00Z' }))
    api.unread.mockImplementation(async () => ({ ...unreadNotification, read_at: null }))
    api.dismiss.mockImplementation(async () => ({ ...unreadNotification, dismissed_at: '2026-08-17T10:01:00Z' }))
  })

  it('clears an authorized record title when access is revoked', async () => {
    api.list.mockResolvedValue({ items: [unreadNotification] })
    renderPage()
    expect(await screen.findByRole('heading', { name: 'Database outage' })).toBeInTheDocument()
    act(() => broadcastRecordInvalidation('usr_inbox', 'rec_001'))
    expect(screen.queryByText('Database outage')).not.toBeInTheDocument()
    expect(screen.getAllByText('无法读取这条记录').length).toBeGreaterThan(0)
    expect(screen.queryByRole('link', { name: '打开记录' })).not.toBeInTheDocument()
  })

  it('renders a dense closed inbox and resolves only the selected safe target', async () => {
    api.list.mockResolvedValue({ items: [unreadNotification] })
    renderPage()

    expect(screen.getByText('正在读取记录通知')).toBeInTheDocument()
    expect(await screen.findByRole('heading', { name: /运维记录.*协作通知/ })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: '记录' })).toHaveAttribute('href', '/records')
    expect(screen.getByRole('button', { name: '刷新' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /^评论提及/ })).toBeInTheDocument()
    expect(screen.getByText(/必要送达/)).toBeInTheDocument()
    expect(screen.getByText('rec_001')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: '查看“评论提及”的对象' }))
    expect(await screen.findByText('rcm_001')).toBeInTheDocument()
    expect(api.target).toHaveBeenCalledWith('rnt_001')
    expect(await screen.findByRole('link', { name: '打开记录' })).toHaveAttribute('href', '/records/rec_001')
  })

  it('updates read state and removes a dismissed item without exposing mutable record content', async () => {
    const invalidated = vi.fn()
    window.addEventListener('houfeng:record-inbox-unread-invalidated', invalidated)
    api.list
      .mockResolvedValueOnce({ items: [unreadNotification] })
      .mockResolvedValueOnce({ items: [] })
    renderPage()
    await screen.findByRole('button', { name: /^评论提及/ })

    fireEvent.click(screen.getByRole('button', { name: '标记“评论提及”为已读' }))
    await waitFor(() => expect(screen.getByRole('button', { name: '标记“评论提及”为未读' })).toBeInTheDocument())
    expect(api.read).toHaveBeenCalledWith('rnt_001')
    expect(invalidated).toHaveBeenCalledTimes(1)

    fireEvent.click(screen.getByRole('button', { name: '移除“评论提及”' }))
    expect(await screen.findByText('当前没有待处理通知')).toBeInTheDocument()
    expect(api.dismiss).toHaveBeenCalledWith('rnt_001')
    expect(api.list).toHaveBeenCalledTimes(2)
    expect(invalidated).toHaveBeenCalledTimes(2)
    window.removeEventListener('houfeng:record-inbox-unread-invalidated', invalidated)
  })

  it('renders explicit empty, revoked, and opaque error states', async () => {
    api.list.mockResolvedValueOnce({ items: [] })
    const { unmount } = renderPage()
    expect(await screen.findByText('当前没有待处理通知')).toBeInTheDocument()
    unmount()

    api.list.mockRejectedValueOnce(new ApiError(404, 'private-record-title'))
    const revoked = renderPage()
    expect(await screen.findByText('收件箱访问已撤销')).toBeInTheDocument()
    expect(screen.queryByText('private-record-title')).not.toBeInTheDocument()
    revoked.unmount()

    api.list.mockRejectedValueOnce(new ApiError(503, 'postgres.internal:5432'))
    renderPage()
    expect(await screen.findByRole('alert')).toHaveTextContent('记录通知暂不可用')
    expect(screen.queryByText(/postgres\.internal/)).not.toBeInTheDocument()
  })

  it('does not let an older target response overwrite the latest selection', async () => {
    const first = deferred<{ record_id: string; subject_kind: 'comment'; subject_id: string }>()
    const second = deferred<{ record_id: string; subject_kind: 'action'; subject_id: string }>()
    api.list.mockResolvedValue({ items: [unreadNotification, actionNotification] })
    api.target.mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise)
    renderPage()
    await screen.findByRole('button', { name: /^评论提及/ })

    fireEvent.click(screen.getByRole('button', { name: '查看“评论提及”的对象' }))
    fireEvent.click(screen.getByRole('button', { name: /^行动指派/ }))
    fireEvent.click(screen.getByRole('button', { name: '查看“行动指派”的对象' }))
    await act(async () => second.resolve({ record_id: 'rec_001', subject_kind: 'action', subject_id: 'ract_002' }))
    expect(await screen.findByText('ract_002')).toBeInTheDocument()
    await act(async () => first.resolve({ record_id: 'rec_001', subject_kind: 'comment', subject_id: 'rcm_001' }))
    expect(screen.queryByText('rcm_001')).not.toBeInTheDocument()
  })

	it('does not expose a pending target after a same-item dismiss supersedes it', async () => {
		const pendingTarget = deferred<{ record_id: string; subject_kind: 'comment'; subject_id: string }>()
		const pendingDismiss = deferred<RecordNotification>()
		api.list
			.mockResolvedValueOnce({ items: [unreadNotification] })
			.mockResolvedValueOnce({ items: [] })
		api.target.mockReturnValue(pendingTarget.promise)
		api.dismiss.mockReturnValue(pendingDismiss.promise)
		renderPage()
		await screen.findByRole('button', { name: /^评论提及/ })

		const viewButton = screen.getByRole('button', { name: '查看“评论提及”的对象' })
		const dismissButton = screen.getByRole('button', { name: '移除“评论提及”' })
		act(() => {
			viewButton.click()
			dismissButton.click()
		})
		expect(api.target).toHaveBeenCalledTimes(1)
		expect(api.dismiss).toHaveBeenCalledTimes(1)
		await act(async () => pendingTarget.resolve({ record_id: 'rec_001', subject_kind: 'comment', subject_id: 'rcm_001' }))
		expect(screen.queryByText('rcm_001')).not.toBeInTheDocument()
		await act(async () => pendingDismiss.resolve({ ...unreadNotification, dismissed_at: '2026-08-17T10:01:00Z' }))
		expect(await screen.findByText('当前没有待处理通知')).toBeInTheDocument()
	})

	it('does not let a superseded target failure overwrite a successful dismiss', async () => {
		const pendingTarget = deferred<{ record_id: string; subject_kind: 'comment'; subject_id: string }>()
		const pendingDismiss = deferred<RecordNotification>()
		api.list
			.mockResolvedValueOnce({ items: [unreadNotification] })
			.mockResolvedValueOnce({ items: [] })
		api.target.mockReturnValue(pendingTarget.promise)
		api.dismiss.mockReturnValue(pendingDismiss.promise)
		renderPage()
		await screen.findByRole('button', { name: /^评论提及/ })

		act(() => {
			screen.getByRole('button', { name: '查看“评论提及”的对象' }).click()
			screen.getByRole('button', { name: '移除“评论提及”' }).click()
		})
		await act(async () => pendingDismiss.resolve({ ...unreadNotification, dismissed_at: '2026-08-17T10:01:00Z' }))
		expect(await screen.findByText('当前没有待处理通知')).toBeInTheDocument()
		await act(async () => pendingTarget.reject(new ApiError(503, 'private target failure')))
		expect(screen.getByText('当前没有待处理通知')).toBeInTheDocument()
		expect(screen.queryByText('记录通知暂不可用')).not.toBeInTheDocument()
	})

  it.each([
    [404, '收件箱访问已撤销'],
    [503, '记录通知暂不可用'],
  ])('does not suppress target A failure after unrelated item B mutation (%i)', async (status, expectedState) => {
    const pendingTarget = deferred<{ record_id: string; subject_kind: 'comment'; subject_id: string }>()
    api.list.mockResolvedValue({ items: [unreadNotification, actionNotification] })
    api.target.mockReturnValue(pendingTarget.promise)
    api.dismiss.mockResolvedValue({ ...actionNotification, dismissed_at: '2026-08-17T10:01:00Z' })
    renderPage()
    await screen.findByRole('button', { name: /^评论提及/ })

    fireEvent.click(screen.getByRole('button', { name: '查看“评论提及”的对象' }))
    fireEvent.click(screen.getByRole('button', { name: '移除“行动指派”' }))
    await waitFor(() => expect(screen.queryByText('行动指派')).not.toBeInTheDocument())
    await act(async () => pendingTarget.reject(new ApiError(status, 'private target failure')))

    expect(await screen.findByText(expectedState)).toBeInTheDocument()
    expect(screen.queryByRole('group', { name: '记录通知' })).not.toBeInTheDocument()
  })

  it('does not suppress target A failure after selecting unrelated target B', async () => {
    const pendingTargetA = deferred<{ record_id: string; subject_kind: 'comment'; subject_id: string }>()
    api.list.mockResolvedValue({ items: [unreadNotification, actionNotification] })
    api.target
      .mockReturnValueOnce(pendingTargetA.promise)
      .mockResolvedValueOnce({ record_id: 'rec_001', subject_kind: 'action', subject_id: 'ract_002' })
    renderPage()
    await screen.findByRole('button', { name: /^评论提及/ })

    fireEvent.click(screen.getByRole('button', { name: '查看“评论提及”的对象' }))
    fireEvent.click(screen.getByRole('button', { name: /^行动指派/ }))
    fireEvent.click(screen.getByRole('button', { name: '查看“行动指派”的对象' }))
    expect(await screen.findByText('ract_002')).toBeInTheDocument()
    await act(async () => pendingTargetA.reject(new ApiError(404, 'private target failure')))

    expect(await screen.findByText('收件箱访问已撤销')).toBeInTheDocument()
    expect(screen.queryByRole('group', { name: '记录通知' })).not.toBeInTheDocument()
  })

  it('keeps a newer item busy when an older operation settles', async () => {
    const first = deferred<RecordNotification>()
    const second = deferred<RecordNotification>()
    api.list.mockResolvedValue({ items: [unreadNotification, actionNotification] })
    api.read.mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise)
    renderPage()
    await screen.findByRole('button', { name: /^评论提及/ })

    const firstButton = screen.getByRole('button', { name: '标记“评论提及”为已读' })
    const secondButton = screen.getByRole('button', { name: '标记“行动指派”为已读' })
    fireEvent.click(firstButton)
    fireEvent.click(secondButton)
    expect(secondButton).toBeDisabled()
    await act(async () => first.resolve({ ...unreadNotification, read_at: '2026-08-17T10:00:00Z' }))
    expect(secondButton).toBeDisabled()
    await act(async () => second.resolve({ ...actionNotification, read_at: '2026-08-17T10:00:00Z' }))
    await waitFor(() => expect(secondButton).not.toBeDisabled())
  })

  it('clears prior items and target on a revoked transition', async () => {
    api.list.mockResolvedValue({ items: [unreadNotification] })
    api.read.mockRejectedValue(new ApiError(404, 'private target'))
    renderPage()
    await screen.findByRole('button', { name: /^评论提及/ })
    fireEvent.click(screen.getByRole('button', { name: '查看“评论提及”的对象' }))
    expect(await screen.findByText('rcm_001')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '标记“评论提及”为已读' }))

    expect(await screen.findByText('收件箱访问已撤销')).toBeInTheDocument()
    expect(screen.queryByRole('group', { name: '记录通知' })).not.toBeInTheDocument()
  })

  it('fails closed when a target response does not match the selected notification', async () => {
    api.list.mockResolvedValue({ items: [unreadNotification] })
    api.target.mockResolvedValue({ record_id: 'rec_other', subject_kind: 'comment', subject_id: 'rcm_001' })
    renderPage()
    await screen.findByRole('button', { name: /^评论提及/ })
    fireEvent.click(screen.getByRole('button', { name: '查看“评论提及”的对象' }))

    expect(await screen.findByText('记录通知暂不可用')).toBeInTheDocument()
    expect(screen.queryByRole('group', { name: '记录通知' })).not.toBeInTheDocument()
  })

  it('refetches notifications after dismissing all loaded items and avoids false empty when more remain', async () => {
    api.list
      .mockResolvedValueOnce({ items: [unreadNotification] })
      .mockResolvedValueOnce({ items: [actionNotification] })
    renderPage()
    await screen.findByRole('button', { name: /^评论提及/ })

    fireEvent.click(screen.getByRole('button', { name: '移除“评论提及”' }))

    expect(await screen.findByRole('button', { name: /^行动指派/ })).toBeInTheDocument()
    expect(screen.queryByText('当前没有待处理通知')).not.toBeInTheDocument()
    expect(api.list).toHaveBeenCalledTimes(2)
  })

  it('reloads via the refresh button and ignores superseded follow-up fetches', async () => {
    const staleFollowUp = deferred<{ items: RecordNotification[] }>()
    const manualRefresh = deferred<{ items: RecordNotification[] }>()
    api.list
      .mockResolvedValueOnce({ items: [unreadNotification] })
      .mockReturnValueOnce(staleFollowUp.promise)
      .mockReturnValueOnce(manualRefresh.promise)

    renderPage()
    await screen.findByRole('button', { name: /^评论提及/ })

    fireEvent.click(screen.getByRole('button', { name: '移除“评论提及”' }))
    expect(await screen.findByText('正在读取记录通知')).toBeInTheDocument()
    await waitFor(() => expect(api.list).toHaveBeenCalledTimes(2))

    fireEvent.click(screen.getByRole('button', { name: '刷新' }))
    expect(api.list).toHaveBeenCalledTimes(3)

    await act(async () => staleFollowUp.resolve({ items: [] }))
    expect(screen.queryByText('当前没有待处理通知')).not.toBeInTheDocument()

    await act(async () => manualRefresh.resolve({ items: [actionNotification] }))
    expect(await screen.findByRole('button', { name: /^行动指派/ })).toBeInTheDocument()
  })

  it('serializes manual refresh after in-flight writes and preserves unread badge invalidation', async () => {
    const readDeferred = deferred<RecordNotification>()
    const readItem = { ...unreadNotification, read_at: '2026-08-17T10:00:00Z' }
    const invalidateSpy = vi.spyOn(unreadApi, 'invalidateRecordNotificationUnreadCount')
    api.list
      .mockResolvedValueOnce({ items: [unreadNotification] })
      .mockResolvedValueOnce({ items: [readItem] })
    api.read.mockReturnValueOnce(readDeferred.promise)

    renderPage()
    await screen.findByRole('button', { name: /^评论提及/ })

    fireEvent.click(screen.getByRole('button', { name: '标记“评论提及”为已读' }))
    fireEvent.click(screen.getByRole('button', { name: '刷新' }))

    // Refresh must wait for the in-flight mark-read write before reading the list again.
    expect(api.list).toHaveBeenCalledTimes(1)

    await act(async () => {
      readDeferred.resolve(readItem)
    })

    await waitFor(() => expect(api.list).toHaveBeenCalledTimes(2))
    expect(invalidateSpy).toHaveBeenCalledTimes(1)
    expect(await screen.findByRole('button', { name: '标记“评论提及”为未读' })).toBeInTheDocument()
  })

  it('ignores a stale target lookup error after a manual refresh completes', async () => {
    const staleTarget = deferred<{ record_id: string; subject_kind: 'comment'; subject_id: string }>()
    api.list
      .mockResolvedValueOnce({ items: [unreadNotification] })
      .mockResolvedValueOnce({ items: [actionNotification] })
    api.target.mockReturnValueOnce(staleTarget.promise)

    renderPage()
    await screen.findByRole('button', { name: /^评论提及/ })

    fireEvent.click(screen.getByRole('button', { name: '查看“评论提及”的对象' }))
    fireEvent.click(screen.getByRole('button', { name: '刷新' }))
    expect(await screen.findByRole('button', { name: /^行动指派/ })).toBeInTheDocument()

    await act(async () => staleTarget.reject(new ApiError(503, 'stale target failure')))
    expect(screen.getByRole('button', { name: /^行动指派/ })).toBeInTheDocument()
    expect(screen.queryByText('记录通知暂不可用')).not.toBeInTheDocument()
  })

  it('re-enables the same refreshed row while its obsolete target lookup is still pending', async () => {
    const staleTarget = deferred<{ record_id: string; subject_kind: 'comment'; subject_id: string }>()
    const invalidateSpy = vi.spyOn(unreadApi, 'invalidateRecordNotificationUnreadCount')
    api.list
      .mockResolvedValueOnce({ items: [unreadNotification] })
      .mockResolvedValueOnce({ items: [unreadNotification] })
    api.target.mockReturnValueOnce(staleTarget.promise)

    renderPage()
    await screen.findByRole('button', { name: /^评论提及/ })

    fireEvent.click(screen.getByRole('button', { name: '查看“评论提及”的对象' }))
    expect(screen.getByRole('button', { name: '标记“评论提及”为已读' })).toBeDisabled()
    fireEvent.click(screen.getByRole('button', { name: '刷新' }))
    await screen.findByRole('button', { name: /^评论提及/ })

    expect(screen.getByRole('button', { name: '查看“评论提及”的对象' })).toBeEnabled()
    expect(screen.getByRole('button', { name: '移除“评论提及”' })).toBeEnabled()
    fireEvent.click(screen.getByRole('button', { name: '标记“评论提及”为已读' }))
    expect(await screen.findByRole('button', { name: '标记“评论提及”为未读' })).toBeInTheDocument()
    expect(invalidateSpy).toHaveBeenCalledTimes(1)

    await act(async () => staleTarget.resolve({ record_id: 'rec_001', subject_kind: 'comment', subject_id: 'rcm_001' }))
    expect(screen.queryByText('rcm_001')).not.toBeInTheDocument()
    expect(screen.queryByText('记录通知暂不可用')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: '标记“评论提及”为未读' })).toBeEnabled()
  })

  it('does not let an obsolete lookup failure close the refreshed row after a new lookup starts', async () => {
    const staleTarget = deferred<{ record_id: string; subject_kind: 'comment'; subject_id: string }>()
    api.list
      .mockResolvedValueOnce({ items: [unreadNotification] })
      .mockResolvedValueOnce({ items: [unreadNotification] })
    api.target.mockReturnValueOnce(staleTarget.promise)

    renderPage()
    await screen.findByRole('button', { name: /^评论提及/ })
    fireEvent.click(screen.getByRole('button', { name: '查看“评论提及”的对象' }))
    fireEvent.click(screen.getByRole('button', { name: '刷新' }))
    await screen.findByRole('button', { name: /^评论提及/ })

    fireEvent.click(screen.getByRole('button', { name: '查看“评论提及”的对象' }))
    expect(await screen.findByText('rcm_001')).toBeInTheDocument()
    await act(async () => staleTarget.reject(new ApiError(503, 'stale target failure')))
    expect(screen.getByText('rcm_001')).toBeInTheDocument()
    expect(screen.queryByText('记录通知暂不可用')).not.toBeInTheDocument()
  })
})
