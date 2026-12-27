import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter, Route, Routes, useLocation, useNavigate } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { CommandAuditPage } from './CommandAuditPage'

function mockJSONResponse(body: unknown, status = 200): Response {
  return {
    ok: status >= 200 && status < 300,
    status,
    text: async () => JSON.stringify(body),
  } as Response
}

function auditAction(overrides: Record<string, unknown> = {}) {
  return {
    id: 'act_001',
    action_id: 'act_001',
    monitoring_instance: { id: 'mi_001', name: 'Tokyo Edge', deleted: false },
    command_id: 'uptime',
    sensitivity: 'standard',
    outcome: 'succeeded',
    actor: { user_id: 'usr_001', username: 'admin', display_name: '管理员' },
    started_at: '2026-07-12T10:00:00Z',
    events: [
      {
        audit_id: 'cmd_aud_queued',
        event_type: 'queued',
        source: 'web',
        occurred_at: '2026-07-12T10:00:00Z',
      },
      {
        audit_id: 'cmd_aud_completed',
        event_type: 'completed',
        source: 'agent_sync',
        exit_code: 0,
        occurred_at: '2026-07-12T10:00:02Z',
      },
    ],
    ...overrides,
  }
}

function LocationProbe() {
  const location = useLocation()
  const navigate = useNavigate()
  return <><output aria-label="当前查询参数">{location.search}</output><button onClick={() => navigate(-1)}>返回上一条</button></>
}

function renderPage(initialEntry = '/command-audit') {
  render(
    <MemoryRouter initialEntries={['/command-audit?actor=previous', initialEntry]}>
      <Routes>
        <Route
          path="/command-audit"
          element={(
            <>
              <CommandAuditPage />
              <LocationProbe />
            </>
          )}
        />
      </Routes>
    </MemoryRouter>,
  )
}

describe('CommandAuditPage', () => {
  afterEach(() => {
    vi.useRealTimers()
    vi.restoreAllMocks()
  })

  it('requests the default snapshot without URL parameters and renders command audit list and inspector', async () => {
    const fetchMock = vi.fn().mockResolvedValue(mockJSONResponse({ items: [auditAction()] }))
    vi.stubGlobal('fetch', fetchMock)

    renderPage()

    expect(screen.getByRole('heading', { name: '命令审计' })).toBeInTheDocument()
    expect(screen.getByText('正在加载命令审计…')).toBeInTheDocument()
    await waitFor(() => expect(screen.getAllByText('Tokyo Edge').length).toBeGreaterThan(0))
    const detail = screen.getByRole('complementary', { name: '选中命令详情' })
    expect(within(detail).getByText('act_001')).toBeInTheDocument()
    expect(within(detail).getByText('cmd_aud_completed')).toBeInTheDocument()
    expect(fetchMock).toHaveBeenCalledWith('/api/command-audits', expect.objectContaining({
      credentials: 'include',
    }))
    expect(screen.getByLabelText('当前查询参数')).toHaveTextContent('')
  })

  it('canonicalizes invalid and default URL values without a duplicate request', async () => {
    const fetchMock = vi.fn().mockResolvedValue(mockJSONResponse({ items: [] }))
    vi.stubGlobal('fetch', fetchMock)

    renderPage('/command-audit?window=30d&outcome=done&command_id=rm_rf&unknown=1')

    await screen.findByText('当前时间范围和筛选条件下没有匹配的命令记录。')
    await waitFor(() => expect(screen.getByLabelText('当前查询参数')).toHaveTextContent(''))
    expect(fetchMock).toHaveBeenCalledTimes(1)
    expect(fetchMock).toHaveBeenCalledWith('/api/command-audits', expect.any(Object))
  })

  it('keeps current filters when a pending instance search meets navigation, reset, or a time change', async () => {
    const fetchMock = vi.fn().mockResolvedValue(mockJSONResponse({ items: [] }))
    vi.stubGlobal('fetch', fetchMock)
    renderPage('/command-audit?actor=active')
    await screen.findByText('当前时间范围和筛选条件下没有匹配的命令记录。')
    vi.useFakeTimers()
    const input = screen.getByLabelText('按监控实例筛选')
    const change = (value: string) => fireEvent.change(input, { target: { value } })
    const settle = async () => {
      await act(async () => { await vi.advanceTimersByTimeAsync(250) })
      const query = screen.getByLabelText('当前查询参数').textContent ?? ''
      expect(fetchMock.mock.calls.at(-1)?.[0]).toBe('/api/command-audits' + query)
      return new URLSearchParams(query)
    }
    change('Tokyo')
    fireEvent.click(screen.getByRole('button', { name: '失败' }))
    expect(Object.fromEntries(await settle())).toEqual({ actor: 'active', monitoring_instance: 'Tokyo', outcome: 'failed' })
    change('Osaka')
    fireEvent.change(screen.getByLabelText('时间范围'), { target: { value: '7d' } })
    expect(Object.fromEntries(await settle())).toEqual({ actor: 'active', monitoring_instance: 'Osaka', outcome: 'failed', window: '7d' })
    change('stale')
    fireEvent.click(screen.getByRole('button', { name: '清空筛选' }))
    expect((await settle()).size).toBe(0)
    expect(input).toHaveValue('')
    change('pending')
    fireEvent.click(screen.getByRole('button', { name: '返回上一条' }))
    expect(Object.fromEntries(await settle())).toEqual({ actor: 'previous' })
    expect(input).toHaveValue('')
  })

  it('applies primary filters through canonical URL state', async () => {
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(mockJSONResponse({ items: [] }))
      .mockResolvedValueOnce(mockJSONResponse({ items: [auditAction()] }))
    vi.stubGlobal('fetch', fetchMock)
    renderPage()
    await screen.findByText('当前时间范围和筛选条件下没有匹配的命令记录。')

    fireEvent.click(screen.getByRole('button', { name: '筛选' }))
    const drawer = screen.getByRole('dialog', { name: '命令审计高级筛选' })
    fireEvent.change(within(drawer).getByLabelText('监控实例'), { target: { value: ' Tokyo Edge ' } })
    fireEvent.change(within(drawer).getByLabelText('结果'), { target: { value: 'succeeded' } })
    fireEvent.click(within(drawer).getByRole('button', { name: '应用筛选' }))

    await waitFor(() => expect(screen.getAllByText('Tokyo Edge').length).toBeGreaterThan(0))
    await waitFor(() => expect(screen.getByLabelText('当前查询参数')).toHaveTextContent(
      '?monitoring_instance=Tokyo+Edge&outcome=succeeded',
    ))
    expect(fetchMock).toHaveBeenLastCalledWith(
      '/api/command-audits?monitoring_instance=Tokyo+Edge&outcome=succeeded',
      expect.objectContaining({ credentials: 'include' }),
    )
  })

  it('keeps advanced filter edits as a cancellable draft and supports reset/apply', async () => {
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(mockJSONResponse({ items: [] }))
      .mockResolvedValue(mockJSONResponse({ items: [auditAction()] }))
    vi.stubGlobal('fetch', fetchMock)
    renderPage('/command-audit?actor=existing')
    await screen.findByText('当前时间范围和筛选条件下没有匹配的命令记录。')

    fireEvent.click(screen.getByRole('button', { name: /^筛选(?:\s*\d+)?$/ }))
    let drawer = screen.getByRole('dialog', { name: '命令审计高级筛选' })
    expect(within(drawer).getByLabelText('操作者')).toHaveValue('existing')
    fireEvent.change(within(drawer).getByLabelText('操作者'), { target: { value: 'draft' } })
    fireEvent.click(within(drawer).getByRole('button', { name: '取消' }))
    expect(screen.getByLabelText('当前查询参数')).toHaveTextContent('?actor=existing')

    fireEvent.click(screen.getByRole('button', { name: /^筛选(?:\s*\d+)?$/ }))
    drawer = screen.getByRole('dialog', { name: '命令审计高级筛选' })
    expect(within(drawer).getByLabelText('操作者')).toHaveValue('existing')
    fireEvent.click(within(drawer).getByRole('button', { name: '重置' }))
    await waitFor(() => expect(screen.getByLabelText('当前查询参数')).toHaveTextContent(''))

    fireEvent.click(screen.getByRole('button', { name: /^筛选(?:\s*\d+)?$/ }))
    drawer = screen.getByRole('dialog', { name: '命令审计高级筛选' })
    fireEvent.change(within(drawer).getByLabelText('动作 ID'), { target: { value: ' act_001 ' } })
    fireEvent.click(within(drawer).getByRole('button', { name: '应用筛选' }))

    await waitFor(() => expect(screen.getAllByText('Tokyo Edge').length).toBeGreaterThan(0))
    await waitFor(() => expect(screen.getByLabelText('当前查询参数')).toHaveTextContent('?action_id=act_001'))
    expect(fetchMock).toHaveBeenLastCalledWith(
      '/api/command-audits?action_id=act_001',
      expect.any(Object),
    )
  })

  it('loads cursor pages, deduplicates action ids, and stops when cursor is absent', async () => {
    const second = auditAction({ id: 'act_002', action_id: 'act_002', started_at: '2026-07-12T09:00:00Z' })
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(mockJSONResponse({ items: [auditAction()], next_cursor: 'cursor_2' }))
      .mockResolvedValueOnce(mockJSONResponse({ items: [auditAction(), second] }))
    vi.stubGlobal('fetch', fetchMock)
    renderPage()
    const list = await screen.findByRole('listbox', { name: /命令审计记录列表/ })
    expect(within(list).getAllByRole('option')).toHaveLength(1)

    fireEvent.click(screen.getByRole('button', { name: '加载更多' }))

    await waitFor(() => expect(within(list).getAllByRole('option')).toHaveLength(2))
    expect(fetchMock).toHaveBeenLastCalledWith(
      '/api/command-audits?cursor=cursor_2',
      expect.any(Object),
    )
    expect(screen.queryByRole('button', { name: '加载更多' })).not.toBeInTheDocument()
    expect(fetchMock).toHaveBeenCalledTimes(2)
  })

  it('keeps the current page and cursor retry available when loading more fails', async () => {
    const second = auditAction({
      id: 'act_002',
      action_id: 'act_002',
      monitoring_instance: { id: 'mi_002', name: 'Osaka Relay', deleted: false },
      started_at: '2026-07-12T09:00:00Z',
    })
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(mockJSONResponse({ items: [auditAction()], next_cursor: 'cursor_retry' }))
      .mockResolvedValueOnce(mockJSONResponse({ error: 'temporary failure' }, 500))
      .mockResolvedValueOnce(mockJSONResponse({ items: [second] }))
    vi.stubGlobal('fetch', fetchMock)
    renderPage()
    const list = await screen.findByRole('listbox', { name: /命令审计记录列表/ })
    expect(within(list).getAllByRole('option')).toHaveLength(1)

    fireEvent.click(screen.getByRole('button', { name: '加载更多' }))

    await screen.findByText(/加载更多失败/)
    expect(screen.getAllByText('Tokyo Edge').length).toBeGreaterThan(0)
    expect(screen.getByRole('button', { name: '加载更多' })).toBeEnabled()

    fireEvent.click(screen.getByRole('button', { name: '加载更多' }))

    await screen.findByText('Osaka Relay')
    expect(screen.getAllByText('Tokyo Edge').length).toBeGreaterThan(0)
    expect(fetchMock).toHaveBeenNthCalledWith(
      2,
      '/api/command-audits?cursor=cursor_retry',
      expect.any(Object),
    )
    expect(fetchMock).toHaveBeenNthCalledWith(
      3,
      '/api/command-audits?cursor=cursor_retry',
      expect.any(Object),
    )
    expect(screen.queryByText(/加载更多失败/)).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '加载更多' })).not.toBeInTheDocument()
  })

  it('clears selected detail and old results when filters change', async () => {
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(mockJSONResponse({ items: [auditAction()] }))
      .mockResolvedValueOnce(mockJSONResponse({ items: [] }))
    vi.stubGlobal('fetch', fetchMock)
    renderPage()
    await waitFor(() => expect(screen.getAllByText('Tokyo Edge').length).toBeGreaterThan(0))
    expect(screen.getByRole('complementary', { name: '选中命令详情' })).toHaveTextContent('已完成')

    fireEvent.change(screen.getByLabelText('按监控实例筛选'), { target: { value: 'Osaka' } })
    fireEvent.keyDown(screen.getByLabelText('按监控实例筛选'), { key: 'Enter' })

    expect(screen.queryByText('Tokyo Edge')).not.toBeInTheDocument()
    expect(screen.queryByRole('complementary', { name: '选中命令详情' })).not.toBeInTheDocument()
    await screen.findByText('当前时间范围和筛选条件下没有匹配的命令记录。')
  })

  it('ignores stale initial responses after a filter change', async () => {
    let resolveFirst: ((value: Response) => void) | undefined
    const first = new Promise<Response>((resolve) => {
      resolveFirst = resolve
    })
    const fetchMock = vi.fn()
      .mockImplementationOnce(() => first)
      .mockResolvedValueOnce(mockJSONResponse({
        items: [auditAction({ id: 'act_new', action_id: 'act_new', monitoring_instance: { id: 'mi_new', name: 'New Result', deleted: false } })],
      }))
    vi.stubGlobal('fetch', fetchMock)
    renderPage()

    fireEvent.change(screen.getByLabelText('按监控实例筛选'), { target: { value: 'New' } })
    fireEvent.keyDown(screen.getByLabelText('按监控实例筛选'), { key: 'Enter' })
    await waitFor(() => expect(screen.getAllByText('New Result').length).toBeGreaterThan(0))

    resolveFirst?.(mockJSONResponse({
      items: [auditAction({ id: 'act_old', action_id: 'act_old', monitoring_instance: { id: 'mi_old', name: 'Stale Result', deleted: false } })],
    }))
    await waitFor(() => expect(screen.queryByText('Stale Result')).not.toBeInTheDocument())
    expect(screen.getAllByText('New Result').length).toBeGreaterThan(0)
  })

  it('renders bounded error and empty states', async () => {
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(mockJSONResponse({ error: 'failed' }, 500))
      .mockResolvedValueOnce(mockJSONResponse({ items: [] }))
    vi.stubGlobal('fetch', fetchMock)
    renderPage()

    await screen.findByText(/命令审计不可用/)
    fireEvent.click(screen.getByRole('button', { name: '重试' }))
    await screen.findByText('当前时间范围和筛选条件下没有匹配的命令记录。')
  })

  it('returns the window filter to the default 30 days when the placeholder option is chosen', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(mockJSONResponse({ items: [] })))
    renderPage()
    await screen.findByText('当前时间范围和筛选条件下没有匹配的命令记录。')
    fireEvent.change(screen.getByLabelText('时间范围'), { target: { value: '24h' } })
    expect(screen.getByLabelText('时间范围')).toHaveDisplayValue('最近 24 小时')
    fireEvent.change(screen.getByLabelText('时间范围'), { target: { value: '' } })
    expect(screen.getByLabelText('时间范围')).toHaveDisplayValue('最近 30 天')
    expect(screen.getByLabelText('当前查询参数')).toHaveTextContent('')
  })

  it('renders removable FilterChips, a clear-all button, and a header refresh button', async () => {
    const fetchMock = vi.fn().mockResolvedValue(mockJSONResponse({ items: [auditAction()] }))
    vi.stubGlobal('fetch', fetchMock)

    renderPage('/command-audit?window=7d&monitoring_instance=mi_001&command_id=uptime&outcome=succeeded&sensitivity=sensitive&actor=admin&action_id=act_001')

    await waitFor(() => expect(screen.getAllByText('Tokyo Edge').length).toBeGreaterThan(0))
    expect(screen.getByLabelText('时间范围')).toHaveDisplayValue('最近 7 天')
    expect(screen.getByLabelText('按监控实例筛选')).toHaveValue('mi_001')
    expect(screen.getByRole('button', { name: /移除筛选 命令:/ })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '移除筛选 结果: 成功' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '移除筛选 敏感级别: 敏感' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '移除筛选 操作者: admin' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '移除筛选 动作 ID: act_001' })).toBeInTheDocument()

    // Persistent header refresh button reloads data
    const callsBeforeRefresh = fetchMock.mock.calls.length
    fireEvent.click(screen.getByRole('button', { name: '刷新' }))
    await waitFor(() => expect(fetchMock.mock.calls.length).toBeGreaterThan(callsBeforeRefresh))
    await waitFor(() => expect(screen.getAllByText('Tokyo Edge').length).toBeGreaterThan(0))

    // Removing single chip updates URL and refetches
    fireEvent.click(screen.getByRole('button', { name: '移除筛选 操作者: admin' }))
    await waitFor(() => expect(screen.getByLabelText('当前查询参数')).not.toHaveTextContent('actor=admin'))
    await waitFor(() => expect(screen.getAllByText('Tokyo Edge').length).toBeGreaterThan(0))

    // Clear-all button resets all filters
    fireEvent.click(screen.getByRole('button', { name: '清空筛选' }))
    await waitFor(() => expect(screen.getByLabelText('当前查询参数')).toHaveTextContent(''))
    await waitFor(() => expect(screen.getAllByText('Tokyo Edge').length).toBeGreaterThan(0))
  })

  it('does not infer confirmation from sensitivity level and only reports explicit sensitive rejection reasons', async () => {
    const unrejectedSensitive = auditAction({
      id: 'act_sens_ok',
      action_id: 'act_sens_ok',
      command_id: 'restart_agent',
      sensitivity: 'sensitive',
      outcome: 'queued',
      events: [
        { audit_id: 'aud_1', event_type: 'queued', source: 'web', occurred_at: '2026-07-12T10:00:00Z' },
      ],
    })
    const rejectedSensitive = auditAction({
      id: 'act_sens_rej',
      action_id: 'act_sens_rej',
      command_id: 'restart_agent',
      sensitivity: 'sensitive',
      outcome: 'rejected',
      started_at: '2026-07-12T09:50:00Z',
      events: [
        {
          audit_id: 'aud_2',
          event_type: 'rejected',
          source: 'web',
          rejection_reason: 'sensitive_confirmation_required',
          occurred_at: '2026-07-12T09:50:00Z',
        },
      ],
    })
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(mockJSONResponse({ items: [unrejectedSensitive, rejectedSensitive] })))
    renderPage()

    const list = await screen.findByRole('listbox', { name: /命令审计记录列表/ })
    expect(within(list).getAllByRole('option')).toHaveLength(2)
    const detail = screen.getByRole('complementary', { name: '选中命令详情' })
    expect(within(detail).getByText('敏感')).toBeInTheDocument()
    expect(within(detail).queryByText(/已确认/)).not.toBeInTheDocument()
    expect(within(detail).queryByText('确认情况')).not.toBeInTheDocument()

    fireEvent.click(within(list).getAllByRole('option')[1]!)
    expect(within(detail).getByText('拒绝原因')).toBeInTheDocument()
    expect(within(detail).getByText('缺少敏感命令确认')).toBeInTheDocument()
  })
})
