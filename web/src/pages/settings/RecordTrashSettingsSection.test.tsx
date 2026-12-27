import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { createMemoryRouter, RouterProvider } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { RecordTrashSettingsSection } from './RecordTrashSettingsSection'

function renderSection({ permanentDeleteSupported = true }: { permanentDeleteSupported?: boolean } = {}) {
  const router = createMemoryRouter([
    { path: '/settings', element: <RecordTrashSettingsSection permanentDeleteSupported={permanentDeleteSupported} /> },
    { path: '/records/trash', element: <p>trash page</p> },
  ], { initialEntries: ['/settings?tab=record-trash'] })
  render(<RouterProvider router={router} />)
  return router
}

const BASE = {
  version: 3,
  retention_days: 30,
  capacity_bytes: 1_000_000_000,
  status: 'disabled',
  first_enabled_at: null,
  managed_bytes: 250_000_000,
  protected_bytes: 40_000_000,
  total_bytes: 290_000_000,
  protected_count: 2,
  pending_count: 0,
  physical_released_bytes: null,
  next_expiry_at: null,
  supported: true,
  enabled: false,
  enabled_at: null,
  observed_at: '2026-12-15T00:00:00Z',
  earliest_cleanup_at: null,
  attention_cleanup_at: null,
  total_count: 3,
  overdue_count: 0,
  over_capacity_bytes: 0,
  grace_count: 0,
  attention_count: 0,
}

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
}

type Call = { url: string; method: string; body: unknown }

function stubFetch(handler: (call: Call, index: number) => Response) {
  const calls: Call[] = []
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    const call = { url, method: init?.method ?? 'GET', body: init?.body ? JSON.parse(String(init.body)) : undefined }
    calls.push(call)
    return handler(call, calls.length - 1)
  }))
  return calls
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('RecordTrashSettingsSection', () => {
  it('shows disabled status honestly without promising an expiry date', async () => {
    stubFetch(() => jsonResponse(BASE))
    renderSection()

    expect(await screen.findByText('自动清理未启用')).toBeInTheDocument()
    const facts = screen.getByRole('region', { name: '回收站' })
    expect(within(facts).queryByText('最早到期')).not.toBeInTheDocument()
    expect(within(facts).queryByText('最早可能自动清理')).not.toBeInTheDocument()
    expect(within(facts).getByText('已物理释放').nextElementSibling).toHaveTextContent('未知')
    expect(screen.getByLabelText('保留天数')).toHaveValue('30')
    expect(screen.getByLabelText('容量上限')).toHaveValue('1000')
  })

  it('saves decimal MB with the read version and adopts the response', async () => {
    const calls = stubFetch((call) => call.method === 'PUT'
      ? jsonResponse({ ...BASE, version: 4, retention_days: 7, capacity_bytes: 2_500_000_000 })
      : jsonResponse(BASE))
    renderSection()

    fireEvent.change(await screen.findByLabelText('保留天数'), { target: { value: '7' } })
    fireEvent.change(screen.getByLabelText('容量上限'), { target: { value: '2500' } })
    fireEvent.click(screen.getByRole('button', { name: '保存规则' }))

    expect(await screen.findByRole('status')).toHaveTextContent('回收站规则已保存')
    expect(calls.filter((call) => call.method === 'PUT').map((call) => call.body)).toEqual([
      { version: 3, retention_days: 7, capacity_bytes: 2_500_000_000 },
    ])
    expect(screen.getByLabelText('容量上限')).toHaveValue('2500')
    expect(calls.filter((call) => call.method === 'GET')).toHaveLength(1)
  })

  it('re-reads the latest rule after a version conflict instead of overwriting it', async () => {
    let reads = 0
    stubFetch((call) => {
      if (call.method === 'PUT') return jsonResponse({ error: 'conflict' }, 409)
      reads += 1
      return jsonResponse(reads === 1 ? BASE : { ...BASE, version: 5, retention_days: 90 })
    })
    renderSection()

    fireEvent.change(await screen.findByLabelText('保留天数'), { target: { value: '7' } })
    fireEvent.click(screen.getByRole('button', { name: '保存规则' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('规则已被其他会话修改')
    await waitFor(() => expect(screen.getByLabelText('保留天数')).toHaveValue('90'))
    expect(screen.getByRole('alert')).toHaveTextContent('已载入最新规则')
    expect(screen.getByRole('button', { name: '保存规则' })).toBeEnabled()
    expect(reads).toBe(2)
  })

  it('keeps saving locked when the re-read after a conflict fails', async () => {
    let reads = 0
    const calls = stubFetch((call) => {
      if (call.method === 'PUT') return jsonResponse({ error: 'conflict' }, 409)
      reads += 1
      if (reads === 2) return jsonResponse({ error: 'unavailable' }, 503)
      return jsonResponse(reads === 1 ? BASE : { ...BASE, version: 5, retention_days: 90 })
    })
    renderSection()

    fireEvent.change(await screen.findByLabelText('保留天数'), { target: { value: '7' } })
    fireEvent.click(screen.getByRole('button', { name: '保存规则' }))

    expect(await screen.findByText('规则已被其他会话修改，最新规则读取失败。重新读取成功前不能保存。')).toBeInTheDocument()
    expect(screen.queryByText(/已载入最新规则/)).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: '保存规则' })).toBeDisabled()
    expect(screen.getByLabelText('保留天数')).toHaveAttribute('readonly')
    fireEvent.submit(screen.getByLabelText('保留天数').closest('form')!)
    expect(calls.filter((call) => call.method === 'PUT')).toHaveLength(1)

    fireEvent.click(screen.getByRole('button', { name: '重试' }))

    expect(await screen.findByText('规则已被其他会话修改，已载入最新规则，请确认后再保存。')).toBeInTheDocument()
    expect(screen.getByLabelText('保留天数')).toHaveValue('90')
    expect(screen.getByRole('button', { name: '保存规则' })).toBeEnabled()
    expect(reads).toBe(3)
  })

  it('rejects out-of-range input locally and focuses the field', async () => {
    const calls = stubFetch(() => jsonResponse(BASE))
    renderSection()

    const capacity = await screen.findByLabelText('容量上限')
    fireEvent.change(capacity, { target: { value: '0.5' } })
    fireEvent.click(screen.getByRole('button', { name: '保存规则' }))

    expect(capacity).toHaveAttribute('aria-invalid', 'true')
    expect(capacity).toHaveAccessibleDescription(/整数 MB/)
    expect(capacity).toHaveFocus()
    expect(calls.some((call) => call.method === 'PUT')).toBe(false)
  })

  it('keeps rules read-only and metrics unknown while the policy is unavailable', async () => {
    stubFetch(() => jsonResponse({
      ...BASE,
      version: 0,
      status: 'unavailable',
      managed_bytes: null,
      protected_bytes: null,
      total_bytes: null,
      protected_count: null,
      pending_count: null,
    }))
    renderSection()

    expect(await screen.findByText('策略不可用')).toBeInTheDocument()
    expect(screen.getByLabelText('保留天数')).toBeDisabled()
    expect(screen.getByRole('button', { name: '保存规则' })).toBeDisabled()
    expect(screen.getByText('可管理占用').nextElementSibling).toHaveTextContent('未知')
    // 占用未知时不给出进度读数。
    expect(screen.queryByRole('meter')).not.toBeInTheDocument()
  })

  it('enables an empty trash directly without a dialog and keeps unsaved rule edits', async () => {
    const empty = { ...BASE, total_count: 0, managed_bytes: 0, protected_bytes: 0, total_bytes: 0, protected_count: 0 }
    const calls = stubFetch((call) => call.url === '/api/settings/record-trash/activation'
      ? jsonResponse({ ...empty, version: 4, enabled: true, status: 'active', enabled_at: '2026-12-15T00:00:00Z' })
      : jsonResponse(empty))
    renderSection()

    fireEvent.change(await screen.findByLabelText('保留天数'), { target: { value: '45' } })
    expect(screen.queryByText(/条记录从启用时起获得完整/)).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('switch', { name: '自动清理回收站' }))

    expect(await screen.findByText('自动清理已启用')).toBeInTheDocument()
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    expect(calls.filter((call) => call.method === 'PUT').map((call) => call.body)).toEqual([
      { version: 3, enabled: true, acknowledged: false },
    ])
    expect(screen.getByRole('switch', { name: '自动清理回收站' })).toHaveAttribute('aria-checked', 'true')
    expect(screen.getByLabelText('保留天数')).toHaveValue('45')
  })

  it('explains the full grace inline for a non-empty trash within the rules', async () => {
    stubFetch(() => jsonResponse(BASE))
    renderSection()

    expect(await screen.findByText(/现有的 3 条记录从启用时起获得完整 30 天保留期/)).toBeInTheDocument()
    expect(screen.getByRole('meter', { name: '可管理占用比例' })).toHaveAttribute('aria-valuenow', '25')
  })

  it('asks before enabling across an overdue boundary and sends nothing on cancel', async () => {
    const overdue = { ...BASE, overdue_count: 2, over_capacity_bytes: 0 }
    const calls = stubFetch(() => jsonResponse(overdue))
    renderSection()

    fireEvent.click(await screen.findByRole('switch', { name: '自动清理回收站' }))
    const dialog = await screen.findByRole('alertdialog', { name: '回收站已有需要处理的记录' })
    expect(within(dialog).getByText('已到期').nextElementSibling).toHaveTextContent('2 条')
    fireEvent.click(within(dialog).getByRole('button', { name: '取消' }))

    await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
    expect(calls.some((call) => call.method === 'PUT')).toBe(false)
    expect(screen.getByRole('switch', { name: '自动清理回收站' })).toHaveAttribute('aria-checked', 'false')
  })

  it('treats unknown counts as a boundary instead of an empty trash', async () => {
    stubFetch(() => jsonResponse({ ...BASE, total_count: null, overdue_count: null, over_capacity_bytes: null }))
    renderSection()

    fireEvent.click(await screen.findByRole('switch', { name: '自动清理回收站' }))
    expect(await screen.findByRole('alertdialog')).toHaveTextContent('暂时无法确认回收站中是否有已到期或超出容量的记录')
  })

  it('enables with acknowledgement and opens the suggested review', async () => {
    const overCapacity = { ...BASE, over_capacity_bytes: 5_000_000 }
    const calls = stubFetch((call) => call.method === 'PUT'
      ? jsonResponse({ ...overCapacity, version: 4, enabled: true, status: 'active', grace_count: 3, attention_count: 1 })
      : jsonResponse(overCapacity))
    const router = renderSection()

    fireEvent.click(await screen.findByRole('switch', { name: '自动清理回收站' }))
    fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: '启用并立即处理建议项' }))

    expect(await screen.findByText('trash page')).toBeInTheDocument()
    expect(router.state.location.pathname).toBe('/records/trash')
    expect(router.state.location.search).toBe('?review=activation&select=suggested')
    expect(calls.filter((call) => call.method === 'PUT').map((call) => call.body)).toEqual([
      { version: 3, enabled: true, acknowledged: true },
    ])
  })

  it('re-reads after an activation conflict and lets the user decide again', async () => {
    let reads = 0
    stubFetch((call) => {
      if (call.method === 'PUT') return jsonResponse({ error: 'record_trash_conflict' }, 409)
      reads += 1
      return jsonResponse(reads === 1 ? BASE : { ...BASE, version: 5, overdue_count: 1 })
    })
    renderSection()

    fireEvent.click(await screen.findByRole('switch', { name: '自动清理回收站' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('回收站状态已变化，请重新确认。')
    await waitFor(() => expect(reads).toBe(2))
    await waitFor(() => expect(screen.getByRole('switch', { name: '自动清理回收站' })).toBeEnabled())
    fireEvent.click(screen.getByRole('switch', { name: '自动清理回收站' }))
    expect(await screen.findByRole('alertdialog', { name: '回收站已有需要处理的记录' })).toBeInTheDocument()
  })

  it('re-reads instead of reporting failure when an enable response is lost, without resending', async () => {
    let reads = 0
    const calls = stubFetch((call) => {
      if (call.method === 'PUT') return jsonResponse({ error: 'bad gateway' }, 502)
      reads += 1
      return jsonResponse(reads === 1
        ? BASE
        : { ...BASE, version: 4, enabled: true, status: 'active', enabled_at: '2026-12-15T00:00:00Z', grace_count: 3 })
    })
    renderSection()

    fireEvent.click(await screen.findByRole('switch', { name: '自动清理回收站' }))

    expect(await screen.findByText(/已重新读取已保存的状态：自动清理当前已启用/)).toBeInTheDocument()
    expect(screen.getByRole('switch', { name: '自动清理回收站' })).toHaveAttribute('aria-checked', 'true')
    expect(screen.getByText('自动清理运行中')).toBeInTheDocument()
    expect(screen.queryByText('切换自动清理失败，请重试。')).not.toBeInTheDocument()
    expect(calls.filter((call) => call.method === 'PUT')).toHaveLength(1)
    expect(reads).toBe(2)
  })

  it('keeps the switch unsettled until the state is re-read after a network failure', async () => {
    let reads = 0
    const calls: string[] = []
    vi.stubGlobal('fetch', vi.fn(async (_url: string, init?: RequestInit) => {
      calls.push(init?.method ?? 'GET')
      if (init?.method === 'PUT') throw new TypeError('Failed to fetch')
      reads += 1
      if (reads === 1) return jsonResponse({ ...BASE, status: 'active', enabled: true, enabled_at: '2026-12-01T00:00:00Z' })
      if (reads === 2) return jsonResponse({ error: 'unavailable' }, 503)
      return jsonResponse({ ...BASE, version: 4 })
    }))
    renderSection()

    fireEvent.click(await screen.findByRole('switch', { name: '自动清理回收站' }))

    expect(await screen.findByText('回收站策略暂不可用。')).toBeInTheDocument()
    expect(screen.getByText(/切换自动清理的结果未确认，可能已经生效/)).toBeInTheDocument()
    expect(screen.queryByRole('switch')).not.toBeInTheDocument()
    expect(screen.queryByText('自动清理运行中')).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: '重试' }))

    expect(await screen.findByText(/自动清理当前未启用/)).toBeInTheDocument()
    expect(screen.getByRole('switch', { name: '自动清理回收站' })).toHaveAttribute('aria-checked', 'false')
    expect(screen.getByRole('switch', { name: '自动清理回收站' })).toBeEnabled()
    expect(calls.filter((method) => method === 'PUT')).toHaveLength(1)
  })

  it('reports a definitive rejection without re-reading', async () => {
    let reads = 0
    stubFetch((call) => {
      if (call.method === 'PUT') return jsonResponse({ error: 'invalid' }, 400)
      reads += 1
      return jsonResponse(BASE)
    })
    renderSection()

    fireEvent.click(await screen.findByRole('switch', { name: '自动清理回收站' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('切换自动清理失败，请重试。')
    expect(screen.queryByText(/结果未确认|已重新读取已保存的状态/)).not.toBeInTheDocument()
    expect(screen.getByRole('switch', { name: '自动清理回收站' })).toHaveAttribute('aria-checked', 'false')
    expect(reads).toBe(1)
  })

  it('shows cleanup dates only while automatic cleanup is active', async () => {
    const dates = { earliest_cleanup_at: '2026-12-20T00:00:00Z', next_expiry_at: '2026-12-19T00:00:00Z' }
    stubFetch(() => jsonResponse({ ...BASE, ...dates, status: 'blocked', enabled: true, enabled_at: '2026-12-01T00:00:00Z' }))
    renderSection()

    const facts = await screen.findByRole('region', { name: '回收站' })
    expect(within(facts).queryByText('最早可能自动清理')).not.toBeInTheDocument()
    expect(within(facts).queryByText('最早到期')).not.toBeInTheDocument()
  })

  it('shows the earliest cleanup over all eligible records while active', async () => {
    stubFetch(() => jsonResponse({
      ...BASE,
      status: 'active',
      enabled: true,
      enabled_at: '2026-12-01T00:00:00Z',
      earliest_cleanup_at: '2026-12-20T00:00:00Z',
      attention_cleanup_at: null,
    }))
    renderSection()

    const facts = await screen.findByRole('region', { name: '回收站' })
    const value = within(facts).getByText('最早可能自动清理').nextElementSibling
    expect(value?.querySelector('.timestamp')).not.toBeNull()
    expect(value).not.toHaveTextContent('暂无')
  })

  it('disables directly even while automatic cleanup is blocked', async () => {
    const blocked = { ...BASE, status: 'blocked', enabled: true, enabled_at: '2026-12-01T00:00:00Z' }
    const calls = stubFetch((call) => call.method === 'PUT'
      ? jsonResponse({ ...BASE, version: 4 })
      : jsonResponse(blocked))
    renderSection()

    fireEvent.click(await screen.findByRole('switch', { name: '自动清理回收站' }))

    expect(await screen.findByText('自动清理已关闭')).toBeInTheDocument()
    expect(calls.filter((call) => call.method === 'PUT').map((call) => call.body)).toEqual([
      { version: 3, enabled: false, acknowledged: false },
    ])
  })

  it('offers no switch on an unsupported deployment', async () => {
    stubFetch(() => jsonResponse({ ...BASE, supported: false }))
    renderSection()

    expect(await screen.findByText(/当前部署不支持自动清理/)).toHaveTextContent('恢复或手动永久删除')
    expect(screen.queryByRole('switch')).not.toBeInTheDocument()
  })

  it('does not point to manual deletion where the deployment cannot permanently delete', async () => {
    stubFetch(() => jsonResponse({ ...BASE, supported: false }))
    renderSection({ permanentDeleteSupported: false })

    const note = await screen.findByText(/当前部署不支持自动清理/)
    expect(note).toHaveTextContent('也不提供永久删除')
    expect(note).not.toHaveTextContent('手动永久删除')
    expect(screen.queryByRole('switch')).not.toBeInTheDocument()
  })

  it('closes for a session the server no longer treats as supervisor', async () => {
    stubFetch(() => jsonResponse({ error: 'forbidden' }, 403))
    renderSection()

    expect(await screen.findByRole('heading', { name: '无权管理回收站策略' })).toBeInTheDocument()
    expect(screen.queryByLabelText('保留天数')).not.toBeInTheDocument()
  })
})
