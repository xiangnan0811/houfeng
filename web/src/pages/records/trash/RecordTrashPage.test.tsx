import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { createMemoryRouter, Link, RouterProvider, useLocation } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import * as authContext from '../../../lib/auth-context'
import type { RecordTrashItem } from '../../../lib/types'
import { RecordTrashPage } from './RecordTrashPage'
import { recordTrashReturnFromState } from './recordTrashRoutes'

const DAY = 86_400_000

function session(manager: boolean, permanentDelete = true) {
  vi.spyOn(authContext, 'useAuth').mockReturnValue({
    user: {
      user_id: 'u1',
      username: 'admin',
      role: 'admin',
      display_name: '',
      runtime_capabilities: { records: true, comparison: false, portability: false, ...(permanentDelete ? { permanent_delete: true as const } : {}) },
      management_capabilities: { access: manager },
    },
    loading: false,
    status: 'ready',
    error: null,
    login: vi.fn(),
    logout: vi.fn(),
    refresh: vi.fn(),
    retry: vi.fn(),
  })
}

const STATUS = {
  version: 7,
  retention_days: 30,
  capacity_bytes: 1_000_000,
  status: 'active',
  first_enabled_at: '2026-12-01T00:00:00Z',
  managed_bytes: 1_500_000,
  protected_bytes: 10,
  total_bytes: 1_500_010,
  protected_count: 1,
  pending_count: 0,
  physical_released_bytes: null,
  next_expiry_at: null,
  supported: true,
  enabled: true,
  enabled_at: '2026-12-01T00:00:00Z',
  observed_at: '2026-12-15T00:00:00Z',
  earliest_cleanup_at: new Date(Date.now() + 2 * DAY).toISOString(),
  attention_cleanup_at: null,
  total_count: 4,
  overdue_count: 2,
  over_capacity_bytes: 500_000,
  grace_count: 3,
  attention_count: 2,
}
const CLEAR_STATUS = { ...STATUS, overdue_count: 0, over_capacity_bytes: 0, attention_count: 0 }

function item(id: string, title: string, overrides: Partial<RecordTrashItem> = {}): RecordTrashItem {
  return {
    record_id: id,
    title,
    current_revision_id: `rrv_${id}`,
    lock_version: 3,
    authorization_epoch: 2,
    trashed_at: '2026-11-01T00:00:00Z',
    logical_bytes: 100,
    protected: false,
    overdue: false,
    grace_until: new Date(Date.now() + 10 * DAY).toISOString(),
    earliest_cleanup_at: new Date(Date.now() + 10 * DAY).toISOString(),
    suggested: false,
    ...overrides,
  }
}

const ITEMS = [
  item('rec_old', '最早的到期记录', { trashed_at: '2026-10-01T00:00:00Z', logical_bytes: 400_000, overdue: true, suggested: true }),
  item('rec_mid', '第二条建议记录', { trashed_at: '2026-10-05T00:00:00Z', logical_bytes: 900_000, overdue: true, suggested: true }),
  item('rec_new', '最近的记录', { trashed_at: '2026-12-14T00:00:00Z', logical_bytes: 200_000 }),
  item('rec_safe', '受保护的历史记录', { trashed_at: '2026-09-01T00:00:00Z', logical_bytes: 10, protected: true, overdue: true, grace_until: null, earliest_cleanup_at: null }),
]

function basis(entry: RecordTrashItem) {
  return {
    trash_basis: {
      current_revision_id: entry.current_revision_id,
      lock_version: entry.lock_version,
      authorization_epoch: entry.authorization_epoch,
      trashed_at: entry.trashed_at,
    },
  }
}

function preview(recordId: string) {
  return {
    reservation_id: `drs_${recordId}`,
    deletion_request_token: `drt1_${recordId}`,
    expires_at: new Date(Date.now() + 10 * 60_000).toISOString(),
    online_purge_scopes: ['record_core', 'record_attachments'],
    surviving_copies: [{ scope: 'record_markdown_client', kind: 'offline_browser_buffer', count_status: 'unknown', copy_count: null }],
    completion_scope: 'online_only',
    backup_inventory: { availability: 'unavailable', managed_backup: null },
  }
}

type Call = { url: string; method: string; body: unknown; key: string | undefined }
type Handler = (call: Call) => Response | undefined

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
}

function stubApi({
  status = STATUS,
  items = () => ITEMS,
  handle,
}: { status?: unknown; items?: () => RecordTrashItem[]; handle?: Handler } = {}) {
  const calls: Call[] = []
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    const headers = (init?.headers ?? {}) as Record<string, string>
    const call = { url, method: init?.method ?? 'GET', body: init?.body ? JSON.parse(String(init.body)) : undefined, key: headers['Idempotency-Key'] }
    calls.push(call)
    const custom = handle?.(call)
    if (custom) return custom
    if (url === '/api/settings/record-trash') return json(status)
    if (url === '/api/settings/record-trash/items') return json({ items: items() })
    const previewId = /^\/api\/records\/([^/]+)\/permanent-delete-preview$/.exec(url)?.[1]
    if (previewId) return json(preview(decodeURIComponent(previewId)))
    const executeMatch = /^\/api\/records\/([^/]+)\/permanent-delete$/.exec(url)
    if (executeMatch) return json({ operation_id: `rpo_${executeMatch[1]}`, state: 'online_purged' }, 202)
    return json({ error: `unhandled ${url}` }, 500)
  }))
  return calls
}

// 与记录页相同的返回入口：只经 recordTrashReturnFromState 读取，state 原样带回。
function RecordDetailStub() {
  const back = recordTrashReturnFromState(useLocation().state)
  return (
    <>
      <p>record detail</p>
      {back ? <Link to={back.to} state={back.state}>返回回收站审阅</Link> : null}
    </>
  )
}

function renderPage(entry = '/records/trash') {
  const router = createMemoryRouter([
    { path: '/records/trash', element: <RecordTrashPage /> },
    { path: '/records/:recordId', element: <RecordDetailStub /> },
    { path: '/', element: <p>dashboard home</p> },
  ], { initialEntries: [entry] })
  render(<RouterProvider router={router} />)
  return router
}

function rowTitles() {
  const table = screen.getByRole('table', { name: '回收站记录' })
  return within(table).getAllByRole('row').slice(1).map((row) => within(row).getByRole('link').textContent)
}

function writes(calls: Call[], pattern: RegExp) {
  return calls.filter((call) => call.method === 'POST' && pattern.test(call.url))
}

beforeEach(() => {
  session(true)
})

afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

describe('RecordTrashPage', () => {
  it('lists every authorized row oldest first with filters, size sorting and honest badges', async () => {
    stubApi()
    renderPage()

    await screen.findByRole('table', { name: '回收站记录' })
    expect(rowTitles()).toEqual(['受保护的历史记录', '最早的到期记录', '第二条建议记录', '最近的记录'])
    const safeRow = screen.getByRole('link', { name: '受保护的历史记录' }).closest('tr')!
    expect(within(safeRow).getByText('受保护')).toBeInTheDocument()
    expect(within(safeRow).getByText('不参与自动清理')).toBeInTheDocument()
    expect(within(safeRow).queryByText('建议处理')).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: '已到期 2' }))
    expect(rowTitles()).toEqual(['最早的到期记录', '第二条建议记录'])

    fireEvent.click(screen.getByRole('button', { name: '全部' }))
    fireEvent.change(screen.getByLabelText('排序'), { target: { value: 'size_desc' } })
    expect(rowTitles()).toEqual(['第二条建议记录', '最早的到期记录', '最近的记录', '受保护的历史记录'])
  })

  it('selects all overdue rows without protected records and never deletes protected selections', async () => {
    const calls = stubApi()
    renderPage()

    fireEvent.click(await screen.findByRole('button', { name: '选择全部已到期' }))
    expect(screen.getByRole('checkbox', { name: '选择 最早的到期记录' })).toBeChecked()
    expect(screen.getByRole('checkbox', { name: '选择 第二条建议记录' })).toBeChecked()
    expect(screen.getByRole('checkbox', { name: '选择 受保护的历史记录' })).not.toBeChecked()

    fireEvent.click(screen.getByRole('checkbox', { name: '选择 受保护的历史记录' }))
    expect(screen.getByText(/其中 1 条受保护，不会被删除/)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '永久删除所选…' }))

    const dialog = await screen.findByRole('alertdialog', { name: '确认永久删除' })
    await within(dialog).findByText('2 条可永久删除。')
    expect(writes(calls, /permanent-delete-preview$/).map((call) => [call.url, call.body])).toEqual([
      ['/api/records/rec_old/permanent-delete-preview', basis(ITEMS[0]!)],
      ['/api/records/rec_mid/permanent-delete-preview', basis(ITEMS[1]!)],
    ])
  })

  it('preselects editable suggestions and deletes only the reviewed, explicitly confirmed rows', async () => {
    const calls = stubApi()
    renderPage('/records/trash?review=activation&select=suggested')

    const banner = await screen.findByTestId('record-trash-review-banner')
    await waitFor(() => expect(banner).toHaveTextContent('已预选 2 条建议处理的记录'))
    await waitFor(() => expect(screen.getByRole('checkbox', { name: '选择 第二条建议记录' })).toBeChecked())
    expect(calls.some((call) => call.method === 'POST')).toBe(false)

    fireEvent.click(screen.getByRole('checkbox', { name: '选择 第二条建议记录' }))
    fireEvent.click(screen.getByRole('button', { name: '永久删除所选…' }))
    const dialog = await screen.findByRole('alertdialog', { name: '确认永久删除' })
    const confirm = await within(dialog).findByRole('button', { name: '确认永久删除 1 条' })
    expect(within(dialog).getByText(/只清除在线系统中的数据/)).toBeInTheDocument()
    expect(confirm).toBeDisabled()
    expect(writes(calls, /permanent-delete$/)).toHaveLength(0)

    fireEvent.click(within(dialog).getByRole('checkbox', { name: '我已了解这些记录将从在线系统永久删除' }))
    fireEvent.click(confirm)

    const progress = await screen.findByRole('region', { name: '处理进度' })
    expect(await within(progress).findByText('已从在线系统删除')).toBeInTheDocument()
    expect(within(progress).getByRole('status')).toHaveTextContent('已完成 1 条，处理中 0 条，未完成 0 条')
    expect(writes(calls, /permanent-delete$/)).toEqual([{
      url: '/api/records/rec_old/permanent-delete',
      method: 'POST',
      body: { reservation_id: 'drs_rec_old', confirmed: true },
      key: 'drt1_rec_old',
    }])
  })

  it('retries an unconfirmed submission with the same token and never re-previews silently', async () => {
    let attempts = 0
    const calls = stubApi({
      handle: (call) => {
        if (call.url !== '/api/records/rec_mid/permanent-delete') return undefined
        attempts += 1
        return attempts === 1 ? json({ code: 'deletion_safety_unavailable', error: 'x' }, 503) : undefined
      },
    })
    renderPage()

    fireEvent.click(await screen.findByRole('button', { name: '选择全部已到期' }))
    fireEvent.click(screen.getByRole('button', { name: '永久删除所选…' }))
    const dialog = await screen.findByRole('alertdialog', { name: '确认永久删除' })
    fireEvent.click(await within(dialog).findByRole('checkbox', { name: '我已了解这些记录将从在线系统永久删除' }))
    fireEvent.click(within(dialog).getByRole('button', { name: '确认永久删除 2 条' }))

    const progress = await screen.findByRole('region', { name: '处理进度' })
    expect(await within(progress).findByText(/删除结果未确认，可原样重试/)).toBeInTheDocument()
    expect(within(progress).getByRole('status')).toHaveTextContent('已完成 1 条，处理中 0 条，未完成 1 条')

    fireEvent.click(within(progress).getByRole('button', { name: '重试未完成项' }))
    await waitFor(() => expect(within(progress).getByRole('status')).toHaveTextContent('已完成 2 条'))
    const midWrites = writes(calls, /rec_mid\/permanent-delete$/)
    expect(midWrites.map((call) => [call.key, call.body])).toEqual([
      ['drt1_rec_mid', { reservation_id: 'drs_rec_mid', confirmed: true }],
      ['drt1_rec_mid', { reservation_id: 'drs_rec_mid', confirmed: true }],
    ])
    expect(writes(calls, /rec_mid\/permanent-delete-preview$/)).toHaveLength(1)
  })

  it('keeps an unconfirmed deletion out of new batches when the list refresh fails, preserving its token', async () => {
    let listReads = 0
    let attempts = 0
    const calls = stubApi({
      handle: (call) => {
        if (call.url === '/api/settings/record-trash/items') {
          listReads += 1
          return listReads === 1 ? undefined : json({ error: 'list unavailable' }, 500)
        }
        if (call.url !== '/api/records/rec_old/permanent-delete') return undefined
        attempts += 1
        return attempts === 1 ? json({ code: 'deletion_safety_unavailable', error: 'x' }, 503) : undefined
      },
    })
    renderPage()

    fireEvent.click(await screen.findByRole('checkbox', { name: '选择 最早的到期记录' }))
    fireEvent.click(screen.getByRole('button', { name: '永久删除所选…' }))
    const dialog = await screen.findByRole('alertdialog', { name: '确认永久删除' })
    fireEvent.click(await within(dialog).findByRole('checkbox', { name: '我已了解这些记录将从在线系统永久删除' }))
    fireEvent.click(within(dialog).getByRole('button', { name: '确认永久删除 1 条' }))

    const progress = await screen.findByRole('region', { name: '处理进度' })
    expect(await within(progress).findByText(/删除结果未确认，可原样重试/)).toBeInTheDocument()
    await waitFor(() => expect(listReads).toBeGreaterThan(1))
    // 列表刷新失败，旧行仍显示且仍勾选，但不能再发起新的删除或恢复。
    expect(screen.getByRole('checkbox', { name: '选择 最早的到期记录' })).toBeChecked()
    expect(await screen.findByText(/1 条所选记录已在处理、结果未确认或已处理完/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '永久删除所选…' })).toBeDisabled()
    expect(screen.getByRole('button', { name: '恢复所选' })).toBeDisabled()

    fireEvent.click(within(progress).getByRole('button', { name: '清除结果' }))
    expect(within(progress).getByText(/删除结果未确认，可原样重试/)).toBeInTheDocument()

    fireEvent.click(within(progress).getByRole('button', { name: '重试未完成项' }))
    await waitFor(() => expect(within(progress).getByRole('status')).toHaveTextContent('已完成 1 条'))
    expect(writes(calls, /rec_old\/permanent-delete$/).map((call) => call.key)).toEqual(['drt1_rec_old', 'drt1_rec_old'])
    expect(writes(calls, /permanent-delete-preview$/)).toHaveLength(1)
    expect(writes(calls, /restore-from-trash$/)).toHaveLength(0)
  })

  it('requires a fresh review and confirmation after a stale preview', async () => {
    let stale = true
    const calls = stubApi({
      handle: (call) => {
        if (call.url === '/api/records/rec_old/permanent-delete' && stale) {
          stale = false
          return json({ code: 'deletion_preview_stale', error: 'x' }, 409)
        }
        return undefined
      },
    })
    renderPage()

    fireEvent.click(await screen.findByRole('checkbox', { name: '选择 最早的到期记录' }))
    fireEvent.click(screen.getByRole('button', { name: '永久删除所选…' }))
    let dialog = await screen.findByRole('alertdialog', { name: '确认永久删除' })
    fireEvent.click(await within(dialog).findByRole('checkbox', { name: '我已了解这些记录将从在线系统永久删除' }))
    fireEvent.click(within(dialog).getByRole('button', { name: '确认永久删除 1 条' }))

    const progress = await screen.findByRole('region', { name: '处理进度' })
    expect(await within(progress).findByText('删除预览已失效，请重新获取预览并确认。')).toBeInTheDocument()
    fireEvent.click(within(progress).getByRole('button', { name: '重试未完成项' }))

    dialog = await screen.findByRole('alertdialog', { name: '确认永久删除' })
    expect(await within(dialog).findByRole('button', { name: '确认永久删除 1 条' })).toBeDisabled()
    // 重新预览沿用选中时的依据，而不是刷新后的列表。
    expect(writes(calls, /rec_old\/permanent-delete-preview$/).map((call) => call.body)).toEqual([basis(ITEMS[0]!), basis(ITEMS[0]!)])
    expect(writes(calls, /rec_old\/permanent-delete$/)).toHaveLength(1)
  })

  it('follows an accepted deletion until the server reports it purged', async () => {
    let polled = 0
    stubApi({
      handle: (call) => {
        if (call.url === '/api/records/rec_new/permanent-delete') return json({ operation_id: 'rpo_new', state: 'online_purging' }, 202)
        if (call.url === '/api/record-deletions/rpo_new') {
          polled += 1
          return json({ operation_id: 'rpo_new', state: 'online_purged' })
        }
        return undefined
      },
    })
    renderPage()

    fireEvent.click(await screen.findByRole('checkbox', { name: '选择 最近的记录' }))
    fireEvent.click(screen.getByRole('button', { name: '永久删除所选…' }))
    const dialog = await screen.findByRole('alertdialog', { name: '确认永久删除' })
    fireEvent.click(await within(dialog).findByRole('checkbox', { name: '我已了解这些记录将从在线系统永久删除' }))
    fireEvent.click(within(dialog).getByRole('button', { name: '确认永久删除 1 条' }))

    const progress = await screen.findByRole('region', { name: '处理进度' })
    expect(await within(progress).findByText('正在在线删除')).toBeInTheDocument()
    expect(within(progress).getByText(/关闭页面后仍由服务端继续完成/)).toBeInTheDocument()
    expect(await within(progress).findByText('已从在线系统删除', {}, { timeout: 4000 })).toBeInTheDocument()
    expect(polled).toBe(1)
  })

  it('restores each selected row with its own CAS basis and idempotency key and reports changed rows', async () => {
    const calls = stubApi({
      handle: (call) => {
        if (call.url === '/api/records/rec_new/restore-from-trash') return json({ code: 'record_revision_conflict', error: 'x' }, 409)
        if (call.url === '/api/records/rec_safe/restore-from-trash') {
          return json({ record_id: 'rec_safe', current_revision_id: 'rrv_rec_safe', lock_version: 4, authorization_epoch: 2, lifecycle: 'active', replayed: false, changed_at: '2026-12-15T00:00:00Z' })
        }
        return undefined
      },
    })
    renderPage()

    fireEvent.click(await screen.findByRole('checkbox', { name: '选择 受保护的历史记录' }))
    fireEvent.click(screen.getByRole('checkbox', { name: '选择 最近的记录' }))
    fireEvent.click(screen.getByRole('button', { name: '恢复所选' }))
    fireEvent.click(within(await screen.findByRole('alertdialog', { name: '恢复所选记录' })).getByRole('button', { name: '确认恢复 2 条' }))

    const progress = await screen.findByRole('region', { name: '处理进度' })
    expect(await within(progress).findByText('已恢复')).toBeInTheDocument()
    expect(await within(progress).findByText('记录状态已变化，未恢复；刷新后可重新选择。')).toBeInTheDocument()
    expect(within(progress).queryByRole('button', { name: '重试未完成项' })).not.toBeInTheDocument()
    const restores = writes(calls, /restore-from-trash$/)
    expect(restores.map((call) => call.body)).toEqual([
      { current_revision_id: 'rrv_rec_safe', lock_version: 3, authorization_epoch: 2 },
      { current_revision_id: 'rrv_rec_new', lock_version: 3, authorization_epoch: 2 },
    ])
    expect(new Set(restores.map((call) => call.key)).size).toBe(2)
  })

  it('keeps the edited selection bound to the version it was chosen at across a refresh', async () => {
    let listed = ITEMS
    const calls = stubApi({ items: () => listed })
    renderPage()

    fireEvent.click(await screen.findByRole('checkbox', { name: '选择 最早的到期记录' }))
    fireEvent.click(screen.getByRole('checkbox', { name: '选择 第二条建议记录' }))
    // 在其他页面恢复后再次移入回收站：同一记录 ID，新的回收周期与锁版本。
    listed = ITEMS.map((entry) => (entry.record_id === 'rec_mid'
      ? { ...entry, lock_version: 5, trashed_at: '2026-12-16T00:00:00Z' }
      : entry))
    fireEvent.click(screen.getByRole('button', { name: '刷新' }))

    expect(await screen.findByText(/1 条所选记录在选中后已被恢复或重新移入回收站/)).toBeInTheDocument()
    expect(screen.getByRole('checkbox', { name: '选择 第二条建议记录' })).not.toBeChecked()
    expect(screen.getByRole('checkbox', { name: '选择 最早的到期记录' })).toBeChecked()

    fireEvent.click(screen.getByRole('button', { name: '永久删除所选…' }))
    const dialog = await screen.findByRole('alertdialog', { name: '确认永久删除' })
    await within(dialog).findByRole('button', { name: '确认永久删除 1 条' })
    expect(writes(calls, /permanent-delete-preview$/).map((call) => [call.url, call.body])).toEqual([
      ['/api/records/rec_old/permanent-delete-preview', basis(ITEMS[0]!)],
    ])
  })

  it('preserves a dismissed reminder and edited selection across record inspection and back', async () => {
    stubApi()
    const router = renderPage('/records/trash?review=activation&select=suggested')
    await waitFor(() => expect(screen.getByRole('checkbox', { name: '选择 第二条建议记录' })).toBeChecked())
    await screen.findByText('超出容量')

    await act(() => router.navigate('/'))
    fireEvent.click(within(await screen.findByRole('alertdialog', { name: '离开前确认' })).getByRole('button', { name: '继续处理' }))
    await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
    fireEvent.click(screen.getByRole('checkbox', { name: '选择 第二条建议记录' }))

    fireEvent.click(screen.getByRole('link', { name: '最近的记录' }))
    expect(await screen.findByText('record detail')).toBeInTheDocument()
    await act(() => router.navigate(-1))

    await screen.findByRole('table', { name: '回收站记录' })
    await waitFor(() => expect(screen.getByRole('checkbox', { name: '选择 最早的到期记录' })).toBeChecked())
    expect(screen.getByRole('checkbox', { name: '选择 第二条建议记录' })).not.toBeChecked()

    await act(() => router.navigate('/'))
    expect(await screen.findByText('dashboard home')).toBeInTheDocument()
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
  })

  it('returns from the record page to the same review through its explicit return link', async () => {
    stubApi()
    const router = renderPage('/records/trash?review=activation&select=suggested&sort=size_desc')
    await waitFor(() => expect(screen.getByRole('checkbox', { name: '选择 第二条建议记录' })).toBeChecked())
    fireEvent.click(screen.getByRole('checkbox', { name: '选择 最早的到期记录' }))

    fireEvent.click(screen.getByRole('link', { name: '最近的记录' }))
    fireEvent.click(await screen.findByRole('link', { name: '返回回收站审阅' }))

    await screen.findByRole('table', { name: '回收站记录' })
    expect(router.state.location.search).toBe('?review=activation&select=suggested&sort=size_desc')
    await waitFor(() => expect(screen.getByRole('checkbox', { name: '选择 第二条建议记录' })).toBeChecked())
    expect(screen.getByRole('checkbox', { name: '选择 最早的到期记录' })).not.toBeChecked()
  })

  it('shows cleanup dates and urgency only while cleanup is active, keeping the grace deadline', async () => {
    // 一小时后到期的记录在 active 时会显示“24 小时内清理”；暂停自动清理时不能再给出这一承诺。
    const imminent = new Date(Date.now() + 3_600_000).toISOString()
    stubApi({
      status: { ...STATUS, status: 'blocked' },
      items: () => ITEMS.map((entry) => (entry.record_id === 'rec_new' ? { ...entry, earliest_cleanup_at: imminent } : entry)),
    })
    renderPage()

    const table = await screen.findByRole('table', { name: '回收站记录' })
    await screen.findByText('超出容量')
    expect(screen.queryByText('最早可能自动清理')).not.toBeInTheDocument()
    expect(within(table).queryByText(/内清理$/)).not.toBeInTheDocument()
    const row = within(table).getByRole('link', { name: '最近的记录' }).closest('tr')!
    expect(row.querySelector('[data-label="最早自动清理"]')).toHaveTextContent(/^—$/)
    expect(row.querySelector('[data-label="宽限期至"]')).not.toHaveTextContent(/^—$/)
    // 暂停时也不提示容量可能让时间提前。
    expect(screen.queryByTestId('record-trash-capacity-note')).not.toBeInTheDocument()
  })

  it('says the time is uncertain for an active unprotected row without a date and warns that capacity can advance timing', async () => {
    stubApi({
      items: () => ITEMS.map((entry) => (entry.record_id === 'rec_new' ? { ...entry, earliest_cleanup_at: null } : entry)),
    })
    renderPage()

    const table = await screen.findByRole('table', { name: '回收站记录' })
    expect(await screen.findByTestId('record-trash-capacity-note')).toHaveTextContent('较早的记录被清理后如果仍超出上限，后面的记录可能接着被清理')
    const unknownRow = within(table).getByRole('link', { name: '最近的记录' }).closest('tr')!
    expect(unknownRow.querySelector('[data-label="最早自动清理"]')).toHaveTextContent(/^时间无法确定$/)
    expect(unknownRow.querySelector('[data-label="最早自动清理"] .timestamp')).toBeNull()
    expect(within(unknownRow).queryByText(/内清理$/)).not.toBeInTheDocument()
    expect(unknownRow.className).not.toMatch(/record-trash-table__row--/)
    const knownRow = within(table).getByRole('link', { name: '最早的到期记录' }).closest('tr')!
    expect(knownRow.querySelector('[data-label="最早自动清理"] .timestamp')).not.toBeNull()
    const safeRow = within(table).getByRole('link', { name: '受保护的历史记录' }).closest('tr')!
    expect(safeRow.querySelector('[data-label="最早自动清理"]')).toHaveTextContent('不参与自动清理')
  })

  it('keeps an unknown row uncertain without the capacity note when the trash is within capacity', async () => {
    stubApi({
      status: CLEAR_STATUS,
      items: () => ITEMS.map((entry) => (entry.record_id === 'rec_new' ? { ...entry, earliest_cleanup_at: null } : entry)),
    })
    renderPage()

    const table = await screen.findByRole('table', { name: '回收站记录' })
    await screen.findByText('未超出')
    const row = within(table).getByRole('link', { name: '最近的记录' }).closest('tr')!
    expect(row.querySelector('[data-label="最早自动清理"]')).toHaveTextContent(/^时间无法确定$/)
    expect(screen.queryByTestId('record-trash-capacity-note')).not.toBeInTheDocument()
  })

  it('offers restore but no permanent delete when the deployment does not support it', async () => {
    session(true, false)
    const calls = stubApi()
    renderPage('/records/trash?review=activation')

    fireEvent.click(await screen.findByRole('checkbox', { name: '选择 最早的到期记录' }))
    expect(screen.queryByRole('button', { name: '永久删除所选…' })).not.toBeInTheDocument()
    expect(screen.getByText('当前部署不支持在回收站永久删除记录；可以恢复所选记录。')).toBeInTheDocument()
    expect(await screen.findByTestId('record-trash-review-banner')).not.toHaveTextContent('确认后永久删除')
    fireEvent.click(screen.getByRole('button', { name: '恢复所选' }))
    fireEvent.click(within(await screen.findByRole('alertdialog', { name: '恢复所选记录' })).getByRole('button', { name: '确认恢复 1 条' }))
    await waitFor(() => expect(writes(calls, /rec_old\/restore-from-trash$/)).toHaveLength(1))
    expect(writes(calls, /permanent-delete/)).toHaveLength(0)
  })

  it('reminds once when leaving the activation review while the boundary remains, but not for record inspection', async () => {
    stubApi()
    const router = renderPage('/records/trash?review=activation')
    await screen.findByTestId('record-trash-review-banner')
    await screen.findByText('超出容量')

    await act(() => router.navigate('/records/rec_old'))
    expect(await screen.findByText('record detail')).toBeInTheDocument()
    await act(() => router.navigate('/records/trash?review=activation'))
    await screen.findByText('超出容量')

    await act(() => router.navigate('/'))
    const reminder = await screen.findByRole('alertdialog', { name: '离开前确认' })
    fireEvent.click(within(reminder).getByRole('button', { name: '继续处理' }))
    await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
    expect(router.state.location.pathname).toBe('/records/trash')

    await act(() => router.navigate('/'))
    expect(await screen.findByText('dashboard home')).toBeInTheDocument()
  })

  it('does not remind once the fresh status shows no remaining boundary', async () => {
    stubApi({ status: CLEAR_STATUS })
    const router = renderPage('/records/trash?review=activation')
    expect(await screen.findByText('回收站已没有到期或超出容量的记录。')).toBeInTheDocument()

    await act(() => router.navigate('/'))
    expect(await screen.findByText('dashboard home')).toBeInTheDocument()
  })

  it('closes without reading trash data for a non-supervisor', async () => {
    session(false)
    const calls = stubApi()
    renderPage()

    expect(await screen.findByText('无权管理回收站')).toBeInTheDocument()
    expect(calls).toHaveLength(0)
  })
})
