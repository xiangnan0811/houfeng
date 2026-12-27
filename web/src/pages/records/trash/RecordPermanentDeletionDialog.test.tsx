import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { createMemoryRouter, MemoryRouter, Route, RouterProvider, Routes } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { RecordPermanentDeletionDialog } from './RecordPermanentDeletionDialog'

type Call = { url: string; method: string; body: unknown; key: string | undefined }

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
}

function preview(expiresInMs = 10 * 60_000, token = 'drt1_a') {
  return {
    reservation_id: 'drs_a',
    deletion_request_token: token,
    expires_at: new Date(Date.now() + expiresInMs).toISOString(),
    online_purge_scopes: ['record_core', 'record_search'],
    surviving_copies: [
      { scope: 'record_attachments', kind: 'other_record', count_status: 'known', copy_count: 2 },
      { scope: 'record_markdown_client', kind: 'offline_browser_buffer', count_status: 'unknown', copy_count: null },
    ],
    completion_scope: 'online_only',
    backup_inventory: { availability: 'unavailable', managed_backup: null },
  }
}

function stub(handle: (call: Call, calls: Call[]) => Response | Promise<Response>) {
  const calls: Call[] = []
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    const headers = (init?.headers ?? {}) as Record<string, string>
    const call = { url, method: init?.method ?? 'GET', body: init?.body ? JSON.parse(String(init.body)) : undefined, key: headers['Idempotency-Key'] }
    calls.push(call)
    return handle(call, calls)
  }))
  return calls
}

function renderDialog(canManageTrash = true) {
  const onClose = vi.fn()
  const router = createMemoryRouter([
    { path: '/records/:recordId', element: <RecordPermanentDeletionDialog recordId="rec_a" recordTitle="磁盘告警排查" canManageTrash={canManageTrash} onClose={onClose} /> },
    { path: '/records/trash', element: <p>trash page</p> },
    { path: '/records', element: <p>record list</p> },
  ], { initialEntries: ['/records/rec_a'] })
  render(<RouterProvider router={router} />)
  return { router, onClose }
}

function renderClearable() {
  const onClose = vi.fn()
  const tree = (cleared: boolean) => (
    <MemoryRouter initialEntries={['/records/rec_a']}>
      <Routes>
        <Route path="/records/:recordId" element={(
          <RecordPermanentDeletionDialog recordId="rec_a" recordTitle={cleared ? '' : '磁盘告警排查'} canManageTrash contentCleared={cleared} onClose={onClose} />
        )} />
      </Routes>
    </MemoryRouter>
  )
  const view = render(tree(false))
  return { onClose, clear: () => view.rerender(tree(true)) }
}

afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

describe('RecordPermanentDeletionDialog', () => {
  it('requires a real preview and an explicit acknowledgement before confirming once', async () => {
    const calls = stub((call) => call.url.endsWith('permanent-delete-preview')
      ? json(preview())
      : json({ operation_id: 'rpo_a', state: 'online_purged' }, 202))
    const { router } = renderDialog()

    const dialog = screen.getByRole('alertdialog', { name: '永久删除记录' })
    expect(within(dialog).getByText('磁盘告警排查')).toBeInTheDocument()
    expect(within(dialog).getByText(/只清除在线系统中的数据/)).toBeInTheDocument()
    expect(calls).toHaveLength(0)

    fireEvent.click(within(dialog).getByRole('button', { name: '获取删除预览' }))
    const confirm = await within(dialog).findByRole('button', { name: '确认永久删除' })
    expect(within(dialog).getByText('其他记录仍引用的相同内容（附件）：').closest('li')).toHaveTextContent('2 份')
    expect(within(dialog).getByText(/浏览器离线草稿缓冲/).closest('li')).toHaveTextContent('数量未知')
    expect(within(dialog).getByText(/无法确认备份中是否仍有副本/)).toBeInTheDocument()
    expect(confirm).toBeDisabled()

    fireEvent.click(within(dialog).getByRole('checkbox', { name: '我已了解这条记录将从在线系统永久删除' }))
    fireEvent.click(confirm)

    expect(await within(dialog).findByText(/已从在线系统删除/)).toBeInTheDocument()
    expect(calls.filter((call) => call.url.endsWith('/permanent-delete'))).toEqual([{
      url: '/api/records/rec_a/permanent-delete',
      method: 'POST',
      body: { reservation_id: 'drs_a', confirmed: true },
      key: 'drt1_a',
    }])
    fireEvent.click(within(dialog).getByRole('button', { name: '返回回收站' }))
    expect(await screen.findByText('trash page')).toBeInTheDocument()
    expect(router.state.location.pathname).toBe('/records/trash')
  })

  it('explains that archived records must be unarchived and offers no retry', async () => {
    stub(() => json({ code: 'deletion_record_archived', error: 'x' }, 409))
    renderDialog(false)

    fireEvent.click(screen.getByRole('button', { name: '获取删除预览' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('已归档记录需先取消归档才能永久删除。')
    expect(screen.queryByRole('button', { name: '重新获取预览' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '确认永久删除' })).not.toBeInTheDocument()
  })

  it('retries an unconfirmed submission with the original token instead of previewing again', async () => {
    let executes = 0
    const calls = stub((call) => {
      if (call.url.endsWith('permanent-delete-preview')) return json(preview())
      executes += 1
      return executes === 1 ? json({ code: 'deletion_safety_unavailable', error: 'x' }, 503) : json({ operation_id: 'rpo_a', state: 'online_purged' }, 202)
    })
    renderDialog()

    fireEvent.click(screen.getByRole('button', { name: '获取删除预览' }))
    fireEvent.click(await screen.findByRole('checkbox', { name: '我已了解这条记录将从在线系统永久删除' }))
    fireEvent.click(screen.getByRole('button', { name: '确认永久删除' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('删除结果未确认，可原样重试')
    fireEvent.click(screen.getByRole('button', { name: '重试确认' }))

    expect(await screen.findByText(/已从在线系统删除/)).toBeInTheDocument()
    expect(calls.filter((call) => call.url.endsWith('/permanent-delete')).map((call) => call.key)).toEqual(['drt1_a', 'drt1_a'])
    expect(calls.filter((call) => call.url.endsWith('permanent-delete-preview'))).toHaveLength(1)
  })

  it('replays the original token after a lost response even when the preview looks expired to this clock', async () => {
    let executes = 0
    const calls = stub((call) => {
      if (call.url.endsWith('permanent-delete-preview')) return json(preview(-60_000))
      executes += 1
      // 第一次已在服务端受理但响应丢失；原样重放按令牌找回同一任务。
      if (executes === 1) throw new TypeError('network connection lost')
      return json({ operation_id: 'rpo_a', state: 'online_purged' }, 200)
    })
    renderDialog()

    fireEvent.click(screen.getByRole('button', { name: '获取删除预览' }))
    fireEvent.click(await screen.findByRole('checkbox', { name: '我已了解这条记录将从在线系统永久删除' }))
    fireEvent.click(screen.getByRole('button', { name: '确认永久删除' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('删除结果未确认，可原样重试')
    expect(screen.queryByRole('button', { name: '重新获取预览' })).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '重试确认' }))

    expect(await screen.findByText(/已从在线系统删除/)).toBeInTheDocument()
    expect(calls.filter((call) => call.url.endsWith('/permanent-delete')).map((call) => call.key)).toEqual(['drt1_a', 'drt1_a'])
    expect(calls.filter((call) => call.url.endsWith('permanent-delete-preview'))).toHaveLength(1)
  })

  it('asks for a new preview and acknowledgement only after the server rejects the replay as stale', async () => {
    let previews = 0
    let executes = 0
    const calls = stub((call) => {
      if (call.url.endsWith('permanent-delete-preview')) {
        previews += 1
        return json(previews === 1 ? preview(-1_000) : preview(10 * 60_000, 'drt1_b'))
      }
      executes += 1
      return executes === 1 ? json({ error: 'gateway' }, 502) : json({ code: 'deletion_preview_stale', error: 'x' }, 409)
    })
    renderDialog()

    fireEvent.click(screen.getByRole('button', { name: '获取删除预览' }))
    fireEvent.click(await screen.findByRole('checkbox', { name: '我已了解这条记录将从在线系统永久删除' }))
    fireEvent.click(screen.getByRole('button', { name: '确认永久删除' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('删除结果未确认，可原样重试')
    fireEvent.click(screen.getByRole('button', { name: '重试确认' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('删除预览已失效')
    expect(screen.queryByRole('button', { name: '重试确认' })).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '重新获取预览' }))

    const confirm = await screen.findByRole('button', { name: '确认永久删除' })
    expect(confirm).toBeDisabled()
    expect(screen.getByRole('checkbox', { name: '我已了解这条记录将从在线系统永久删除' })).not.toBeChecked()
    await waitFor(() => expect(previews).toBe(2))
    expect(calls.filter((call) => call.url.endsWith('/permanent-delete')).map((call) => call.key)).toEqual(['drt1_a', 'drt1_a'])
  })

  it('drops an unsubmitted preview and its token when the workspace content is cleared', async () => {
    const calls = stub(() => json(preview()))
    const { clear, onClose } = renderClearable()

    fireEvent.click(screen.getByRole('button', { name: '获取删除预览' }))
    fireEvent.click(await screen.findByRole('checkbox', { name: '我已了解这条记录将从在线系统永久删除' }))
    clear()

    const dialog = screen.getByRole('alertdialog', { name: '永久删除记录' })
    expect(await within(dialog).findByRole('status')).toHaveTextContent('未提交删除请求')
    expect(within(dialog).queryByText('磁盘告警排查')).not.toBeInTheDocument()
    expect(within(dialog).getByText('rec_a')).toBeInTheDocument()
    expect(within(dialog).queryByRole('button', { name: '确认永久删除' })).not.toBeInTheDocument()
    expect(within(dialog).queryByRole('checkbox')).not.toBeInTheDocument()
    expect(within(dialog).queryByText(/预览有效至/)).not.toBeInTheDocument()
    expect(calls.filter((call) => call.url.endsWith('/permanent-delete'))).toHaveLength(0)
    fireEvent.click(within(dialog).getByText('关闭', { selector: 'button' }))
    expect(onClose).toHaveBeenCalledTimes(1)
  })

  it('keeps an in-flight submission and shows its completion after its own cleanup clears the content', async () => {
    const deferred = Promise as PromiseConstructor & { withResolvers: <T>() => { promise: Promise<T>; resolve: (value: T) => void } }
    const accepted = deferred.withResolvers<Response>()
    stub((call) => call.url.endsWith('permanent-delete-preview') ? json(preview()) : accepted.promise)
    const { clear } = renderClearable()

    fireEvent.click(screen.getByRole('button', { name: '获取删除预览' }))
    fireEvent.click(await screen.findByRole('checkbox', { name: '我已了解这条记录将从在线系统永久删除' }))
    fireEvent.click(screen.getByRole('button', { name: '确认永久删除' }))
    expect(await screen.findByText('正在提交删除请求…')).toBeInTheDocument()
    clear()

    expect(screen.getByText('正在提交删除请求…')).toBeInTheDocument()
    expect(screen.queryByText('磁盘告警排查')).not.toBeInTheDocument()
    await act(async () => { accepted.resolve(json({ operation_id: 'rpo_a', state: 'online_purged' }, 202)) })
    expect(await screen.findByText(/已从在线系统删除/)).toBeInTheDocument()
    expect(screen.queryByText('未提交删除请求', { exact: false })).not.toBeInTheDocument()
  })
})
