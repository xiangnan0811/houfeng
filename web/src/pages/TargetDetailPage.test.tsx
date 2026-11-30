import { StrictMode } from 'react'
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter, Route, Routes, useNavigate } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { TargetDetailPage } from './TargetDetailPage'

function mockJSONResponse(body: unknown, status = 200) {
  return {
    ok: status >= 200 && status < 300,
    status,
    json: async () => body,
    text: async () => JSON.stringify(body),
  } as Response
}

function withEmptyLifecycleReview(fetchMock: (input: RequestInfo | URL, init?: RequestInit) => Promise<Response> | Response) {
  return vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = typeof input === 'string' ? input : 'url' in input ? input.url : String(input)
    if (url.includes('/lifecycle-review')) {
      return mockJSONResponse({ dependency_impacts: [], preview_digest: 'tg-digest' })
    }
    return fetchMock(input, init)
  })
}
function deferredResponse() {
  let resolve!: (response: Response) => void
  let reject!: (error?: unknown) => void
  const promise = new Promise<Response>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

function probeActionButton(action: string, probeItemId = 'pb_001') {
  return screen.getByRole('button', {
    name: new RegExp(`^${action} 探测项 ${probeItemId}\\b`),
  })
}

function TargetDetailTestHarness() {
  const navigate = useNavigate()

  return (
    <>
      <button type="button" onClick={() => navigate('/targets/tg_002')}>
        switch target
      </button>
      <Routes>
        <Route path="/targets/:targetId" element={<TargetDetailPage />} />
      </Routes>
    </>
  )
}

describe('TargetDetailPage', () => {
  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('renders probe items with latest runtime observations', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockJSONResponse({
          target_id: 'tg_001',
          name: 'Blog',
          target_type: 'service',
          host: 'blog.example.com',
          base_port: 443,
          execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
          run_status: '启用',
          labels: ['公开'],
          note: '',
          current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
          current_active_incident_count: 0,
          last_success_at: '2026-04-24T09:00:00Z',
          last_failure_at: '2026-04-24T08:30:00Z',
          current_primary_issue_summary: '',
          created_at: '2026-04-20T00:00:00Z',
          updated_at: '2026-04-24T09:05:00Z',
        }),
      )
      .mockResolvedValueOnce(
        mockJSONResponse([
          {
            probe_item_id: 'pb_001',
            target_id: 'tg_001',
            probe_kind: 'http',
            enabled: true,
            frequency_tier: '1m',
            timeout_seconds: 5,
            config: { path: '/healthz', method: 'GET' },
            created_at: '2026-04-20T00:00:00Z',
            updated_at: '2026-04-24T09:05:00Z',
          },
        ]),
      )
      .mockResolvedValueOnce(
        mockJSONResponse({
          target_id: 'tg_001',
          latest_probe_observations: [
            {
              monitoring_instance_id: 'mi_001',
              target_id: 'tg_001',
              probe_item_id: 'pb_001',
              probe_kind: 'http',
              observed_at: '2026-04-24T09:05:00Z',
              received_at: '2026-04-24T09:05:01Z',
              agent_version: 'dev',
              fingerprint: 'fp-001',
              result_kind: 'success',
              latency_ms: 83,
              http_status: 200,
              tls_expiry_days: null,
              maintenance_context: false,
              is_backfilled: false,
              sync_batch_id: 'sync-001',
            },
          ],
        }),
      )
      .mockResolvedValueOnce(
        mockJSONResponse([
          {
            incident_id: 'inc_001',
            incident_class: 'target_probe_failure',
            object_type: 'target',
            object_id: 'tg_001',
            severity: '严重',
            started_at: '2026-04-24T08:58:00Z',
            last_evaluated_at: '2026-04-24T09:05:00Z',
            source_summary: 'HTTP 探测在多个监控实例上失败',
          },
        ]),
      )
      .mockResolvedValueOnce(
        mockJSONResponse([
          {
            event_id: 'evt_001',
            incident_id: 'inc_001',
            incident_class: 'target_probe_failure',
            object_type: 'target',
            object_id: 'tg_001',
            event_type: 'incident_started',
            severity: '严重',
            summary: 'HTTPS 探测连续失败',
            created_at: '2026-04-24T09:05:00Z',
          },
        ]),
      )
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/targets/tg_001']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Blog' })).toBeInTheDocument(),
    )
    const header = screen.getByRole('banner', { name: '目标身份与操作' })
    expect(header).not.toHaveTextContent('正常')
    expect(screen.queryByText('最近成功')).not.toBeInTheDocument()
    expect(screen.queryByRole('region', { name: '目标判断摘要' })).not.toBeInTheDocument()
    expect(screen.queryByText('保持观察')).not.toBeInTheDocument()
    expect(screen.getByRole('heading', { name: '近期延迟' }).closest('section')).toHaveClass('monitoring-detail-section')
    expect(screen.getByRole('button', { name: '资料维护' })).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: '探测项' }).closest('section')).toHaveClass('monitoring-detail-section')
    expect(screen.queryByRole('heading', { name: '当前异常' })).not.toBeInTheDocument()
    expect(screen.getByRole('heading', { name: '近期事件' }).closest('section')).toHaveClass('monitoring-detail-section')
    expect(screen.getByText('HTTP')).toBeInTheDocument()
    expect(screen.getByText('83 ms')).toBeInTheDocument()
    expect(screen.getByText('200')).toBeInTheDocument()
    expect(screen.queryByText('目标尚未配置探测项')).not.toBeInTheDocument()
    expect(screen.queryByText('事件与 incident 仍由后续切片接入，这里先保留版位。')).not.toBeInTheDocument()
    expect(document.querySelector('.watchtower-danger')).toBeNull()

    expect(fetchMock).toHaveBeenNthCalledWith(1, '/api/targets/tg_001', {
      headers: { Accept: 'application/json' },
      cache: 'no-store',
        credentials: 'include',
    })
    expect(fetchMock).toHaveBeenNthCalledWith(2, '/api/targets/tg_001/probe-items', {
      headers: { Accept: 'application/json' },
      cache: 'no-store',
        credentials: 'include',
    })
    expect(fetchMock).toHaveBeenNthCalledWith(3, '/api/targets/tg_001/runtime-facts?window=24h', {
      headers: { Accept: 'application/json' },
      cache: 'no-store',
        credentials: 'include',
    })
    expect(fetchMock).toHaveBeenNthCalledWith(
      4,
      '/api/incidents?object_type=target&object_id=tg_001',
      {
        headers: { Accept: 'application/json' },
        cache: 'no-store',
        credentials: 'include',
      },
    )
    expect(fetchMock).toHaveBeenNthCalledWith(
      5,
      '/api/events?object_type=target&object_id=tg_001',
      {
        headers: { Accept: 'application/json' },
        cache: 'no-store',
        credentials: 'include',
      },
    )
  })


  it('renders recent latency trends grouped by probe item', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(
          mockJSONResponse({
            target_id: 'tg_trend',
            name: 'Trend Target',
            target_type: 'service',
            host: 'trend.example.com',
            base_port: 443,
            execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
            run_status: '启用',
            labels: [],
            note: '',
            current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
            current_active_incident_count: 0,
            current_primary_issue_summary: '',
            created_at: '2026-04-20T00:00:00Z',
            updated_at: '2026-04-24T09:05:00Z',
          }),
        )
        .mockResolvedValueOnce(
          mockJSONResponse([
            {
              probe_item_id: 'pb_http',
              target_id: 'tg_trend',
              probe_kind: 'http',
              enabled: true,
              frequency_tier: '1m',
              timeout_seconds: 5,
              config: { path: '/healthz', method: 'GET' },
              created_at: '2026-04-20T00:00:00Z',
              updated_at: '2026-04-24T09:05:00Z',
            },
          ]),
        )
        .mockResolvedValueOnce(
          mockJSONResponse({
            target_id: 'tg_trend',
            latest_probe_observations: [],
            recent_probe_observations: [
              {
                monitoring_instance_id: 'mi_001',
                target_id: 'tg_trend',
                probe_item_id: 'pb_http',
                probe_kind: 'http',
                observed_at: '2026-04-24T09:05:00Z',
                received_at: '2026-04-24T09:05:01Z',
                agent_version: 'dev',
                fingerprint: 'fp-001',
                result_kind: 'success',
                latency_ms: 80,
                http_status: 200,
                tls_expiry_days: null,
                maintenance_context: false,
                is_backfilled: false,
                sync_batch_id: 'sync-001',
              },
              {
                monitoring_instance_id: 'mi_002',
                target_id: 'tg_trend',
                probe_item_id: 'pb_http',
                probe_kind: 'http',
                observed_at: '2026-04-24T09:10:00Z',
                received_at: '2026-04-24T09:10:01Z',
                agent_version: 'dev',
                fingerprint: 'fp-002',
                result_kind: 'success',
                latency_ms: 120,
                http_status: 200,
                tls_expiry_days: null,
                maintenance_context: false,
                is_backfilled: false,
                sync_batch_id: 'sync-002',
              },
              {
                monitoring_instance_id: 'mi_002',
                target_id: 'tg_trend',
                probe_item_id: 'pb_http',
                probe_kind: 'http',
                observed_at: '2026-04-24T09:11:00Z',
                received_at: '2026-04-24T09:11:01Z',
                agent_version: 'dev',
                fingerprint: 'fp-002',
                result_kind: 'timeout',
                latency_ms: null,
                http_status: null,
                tls_expiry_days: null,
                error_code: 'timeout',
                error_summary: 'timeout',
                maintenance_context: false,
                is_backfilled: false,
                sync_batch_id: 'sync-003',
              },
            ],
          }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([])),
    )

    render(
      <MemoryRouter initialEntries={['/targets/tg_trend']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Trend Target' })).toBeInTheDocument(),
    )

    // watchtower metric-card heading shows kind label "HTTP · <config summary>"
    const trendCardHeading = screen
      .getAllByRole('heading')
      .find((heading) => /^HTTP · /.test(heading.textContent ?? ''))
    expect(trendCardHeading).toBeDefined()
    // latest latency 120 ms appears in metric-card head; mean 100 ms appears in stats
    expect(screen.getAllByText('120 ms').length).toBeGreaterThan(0)
    expect(screen.getByText('100 ms')).toBeInTheDocument()
    expect(screen.getByText('平均')).toBeInTheDocument()
    expect(screen.getByText('最大')).toBeInTheDocument()
    expect(screen.getByText('样本数')).toBeInTheDocument()
    expect(screen.getByText('覆盖监控实例')).toBeInTheDocument()
  })

  it('renders an empty state when no recent latency samples are available', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(
          mockJSONResponse({
            target_id: 'tg_empty',
            name: 'Empty Trend Target',
            target_type: 'service',
            host: 'empty.example.com',
            execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
            run_status: '启用',
            labels: [],
            note: '',
            current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
            current_active_incident_count: 0,
            current_primary_issue_summary: '',
            created_at: '2026-04-20T00:00:00Z',
            updated_at: '2026-04-24T09:05:00Z',
          }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(
          mockJSONResponse({
            target_id: 'tg_empty',
            latest_probe_observations: [],
            recent_probe_observations: [],
          }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([])),
    )

    render(
      <MemoryRouter initialEntries={['/targets/tg_empty']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Empty Trend Target' })).toBeInTheDocument(),
    )

    expect(
      screen.getByRole('heading', { name: '近 24h 尚未配置探测' }),
    ).toBeInTheDocument()
    expect(
      screen.getByText('添加至少一种探测项后才会产生延迟样本。'),
    ).toBeInTheDocument()
  })

  it('renders probe, incident, and event empty states when the target has no related records', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(
          mockJSONResponse({
            target_id: 'tg_002',
            name: 'Cache',
            target_type: 'service',
            host: 'cache.example.com',
            execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
            run_status: '启用',
            labels: [],
            note: '',
            current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
            current_active_incident_count: 0,
            current_primary_issue_summary: '',
            created_at: '2026-04-20T00:00:00Z',
            updated_at: '2026-04-24T09:05:00Z',
          }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(
          mockJSONResponse({
            target_id: 'tg_002',
            latest_probe_observations: [],
          }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([])),
    )

    render(
      <MemoryRouter initialEntries={['/targets/tg_002']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByText('目标尚未配置探测项')).toBeInTheDocument(),
    )
    expect(screen.getByText('请为该入口添加至少一种观测方式。')).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: '当前异常' })).not.toBeInTheDocument()
    expect(screen.queryByText('未发现活跃异常')).not.toBeInTheDocument()
    expect(screen.getByRole('heading', { name: '近期事件' })).toBeInTheDocument()
    expect(screen.getByText('未发现新的状态变更事件')).toBeInTheDocument()
  })

  it('creates an HTTP 探测项 from the empty state and appends it to the list', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockJSONResponse({
          target_id: 'tg_002',
          name: 'Cache',
          target_type: 'service',
          host: 'cache.example.com',
          base_port: 443,
          execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
          run_status: '启用',
          labels: [],
          note: '',
          current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
          current_active_incident_count: 0,
          current_primary_issue_summary: '',
          created_at: '2026-04-20T00:00:00Z',
          updated_at: '2026-04-24T09:05:00Z',
        }),
      )
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(
        mockJSONResponse({ target_id: 'tg_002', latest_probe_observations: [] }),
      )
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(
        mockJSONResponse(
          {
            probe_item_id: 'pb_new',
            target_id: 'tg_002',
            probe_kind: 'http',
            enabled: true,
            frequency_tier: '1m',
            timeout_seconds: 5,
            config: {
              scheme: 'https',
              path: '/healthz',
              method: 'GET',
              expected_status_range: [200, 299],
            },
            created_at: '2026-04-27T09:00:00Z',
            updated_at: '2026-04-27T09:00:00Z',
          },
          201,
        ),
      )
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/targets/tg_002']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByText('目标尚未配置探测项')).toBeInTheDocument(),
    )

    // 对话框底部有显式“取消”，关闭后可重新打开。
    fireEvent.click(screen.getAllByRole('button', { name: '添加探测项' })[0]!)
    fireEvent.click(within(screen.getByRole('dialog', { name: '探测项表单' })).getByRole('button', { name: '取消' }))
    expect(screen.queryByRole('dialog', { name: '探测项表单' })).not.toBeInTheDocument()

    fireEvent.click(screen.getAllByRole('button', { name: '添加探测项' })[0]!)
    expect(screen.getByRole('dialog', { name: '探测项表单' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '创建探测项' })).toBeInTheDocument()
    fireEvent.change(screen.getByLabelText('探测项类型'), {
      target: { value: 'http' },
    })
    fireEvent.change(screen.getByLabelText('HTTP 协议'), {
      target: { value: 'https' },
    })
    fireEvent.change(screen.getByLabelText('HTTP 路径'), {
      target: { value: '/healthz' },
    })
    fireEvent.change(screen.getByLabelText('HTTP 方法'), {
      target: { value: 'GET' },
    })
    fireEvent.change(screen.getByLabelText('期望状态码起点'), {
      target: { value: '200' },
    })
    fireEvent.change(screen.getByLabelText('期望状态码终点'), {
      target: { value: '299' },
    })
    fireEvent.change(screen.getByLabelText('超时秒数'), {
      target: { value: '5' },
    })
    fireEvent.change(screen.getByLabelText('频率档位'), {
      target: { value: '1m' },
    })
    fireEvent.click(screen.getByRole('button', { name: '创建探测项' }))

    await waitFor(() => expect(screen.getByText('HTTP')).toBeInTheDocument())
    expect(screen.queryByRole('dialog', { name: '探测项表单' })).not.toBeInTheDocument()
    expect(fetchMock).toHaveBeenNthCalledWith(6, '/api/targets/tg_002/probe-items', {
      method: 'POST',
      headers: {
        Accept: 'application/json',
        'Content-Type': 'application/json',
      },
      cache: 'no-store',
        credentials: 'include',
      body: JSON.stringify({
        probe_kind: 'http',
        enabled: true,
        frequency_tier: '1m',
        timeout_seconds: 5,
        config: {
          scheme: 'https',
          path: '/healthz',
          method: 'GET',
          expected_status_range: [200, 299],
        },
      }),
    })
  })

  it('defaults a created TLS 探测项 frequency to 6h after switching the probe kind', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockJSONResponse({
          target_id: 'tg_002',
          name: 'Cache',
          target_type: 'service',
          host: 'cache.example.com',
          base_port: 443,
          execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
          run_status: '启用',
          labels: [],
          note: '',
          current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
          current_active_incident_count: 0,
          current_primary_issue_summary: '',
          created_at: '2026-04-20T00:00:00Z',
          updated_at: '2026-04-24T09:05:00Z',
        }),
      )
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(
        mockJSONResponse({ target_id: 'tg_002', latest_probe_observations: [] }),
      )
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(
        mockJSONResponse(
          {
            probe_item_id: 'pb_tls',
            target_id: 'tg_002',
            probe_kind: 'tls',
            enabled: true,
            frequency_tier: '6h',
            timeout_seconds: 5,
            config: {
              port: 443,
              expiry_warning_days: 14,
            },
            created_at: '2026-04-27T09:00:00Z',
            updated_at: '2026-04-27T09:00:00Z',
          },
          201,
        ),
      )
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/targets/tg_002']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByText('目标尚未配置探测项')).toBeInTheDocument(),
    )

    fireEvent.click(screen.getAllByRole('button', { name: '添加探测项' })[0]!)
    fireEvent.change(screen.getByLabelText('探测项类型'), {
      target: { value: 'tls' },
    })
    expect(screen.getByLabelText('频率档位')).toHaveValue('6h')
    fireEvent.change(screen.getByLabelText('端口'), {
      target: { value: '443' },
    })
    fireEvent.change(screen.getByLabelText('证书预警天数'), {
      target: { value: '14' },
    })
    fireEvent.change(screen.getByLabelText('超时秒数'), {
      target: { value: '5' },
    })
    fireEvent.click(screen.getByRole('button', { name: '创建探测项' }))

    await waitFor(() => expect(screen.getByText('TLS')).toBeInTheDocument())
    expect(fetchMock).toHaveBeenNthCalledWith(6, '/api/targets/tg_002/probe-items', {
      method: 'POST',
      headers: {
        Accept: 'application/json',
        'Content-Type': 'application/json',
      },
      cache: 'no-store',
        credentials: 'include',
      body: JSON.stringify({
        probe_kind: 'tls',
        enabled: true,
        frequency_tier: '6h',
        timeout_seconds: 5,
        config: {
          port: 443,
          expiry_warning_days: 14,
        },
      }),
    })
  })

  it('keeps HTTP and TCP create-mode frequency defaults at 5m when switching probe kinds', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(
          mockJSONResponse({
            target_id: 'tg_002',
            name: 'Cache',
            target_type: 'service',
            host: 'cache.example.com',
            base_port: 443,
            execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
            run_status: '启用',
            labels: [],
            note: '',
            current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
            current_active_incident_count: 0,
            current_primary_issue_summary: '',
            created_at: '2026-04-20T00:00:00Z',
            updated_at: '2026-04-24T09:05:00Z',
          }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(
          mockJSONResponse({ target_id: 'tg_002', latest_probe_observations: [] }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([])),
    )

    render(
      <MemoryRouter initialEntries={['/targets/tg_002']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByText('目标尚未配置探测项')).toBeInTheDocument(),
    )

    fireEvent.click(screen.getAllByRole('button', { name: '添加探测项' })[0]!)
    expect(screen.getByLabelText('频率档位')).toHaveValue('5s')

    fireEvent.change(screen.getByLabelText('探测项类型'), {
      target: { value: 'tls' },
    })
    expect(screen.getByLabelText('频率档位')).toHaveValue('6h')

    fireEvent.change(screen.getByLabelText('探测项类型'), {
      target: { value: 'http' },
    })
    expect(screen.getByLabelText('频率档位')).toHaveValue('5s')

    fireEvent.change(screen.getByLabelText('探测项类型'), {
      target: { value: 'tcp' },
    })
    expect(screen.getByLabelText('频率档位')).toHaveValue('5s')
  })

  it('resets 探测项 drawer drafts and validation errors when cancelled', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockJSONResponse({
          target_id: 'tg_002',
          name: 'Cache',
          target_type: 'service',
          host: 'cache.example.com',
          base_port: 443,
          execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
          run_status: '启用',
          labels: [],
          note: '',
          current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
          current_active_incident_count: 0,
          current_primary_issue_summary: '',
          created_at: '2026-04-20T00:00:00Z',
          updated_at: '2026-04-24T09:05:00Z',
        }),
      )
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(
        mockJSONResponse({ target_id: 'tg_002', latest_probe_observations: [] }),
      )
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/targets/tg_002']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getAllByRole('button', { name: '添加探测项' })[0]!).toBeInTheDocument(),
    )

    fireEvent.click(screen.getAllByRole('button', { name: '添加探测项' })[0]!)
    expect(screen.getByRole('dialog', { name: '探测项表单' })).toBeInTheDocument()
    fireEvent.change(screen.getByLabelText('端口'), { target: { value: '' } })
    fireEvent.click(screen.getByRole('button', { name: '创建探测项' }))
    const openDrawer = screen.getByRole('dialog', { name: '探测项表单' })
    expect(within(openDrawer).getByText('端口必须为正整数。')).toBeInTheDocument()

    fireEvent.click(within(openDrawer).getByRole('button', { name: '关闭' }))
    expect(screen.queryByRole('dialog', { name: '探测项表单' })).not.toBeInTheDocument()
    expect(fetchMock).toHaveBeenCalledTimes(5)

    fireEvent.click(screen.getAllByRole('button', { name: '添加探测项' })[0]!)
    expect(screen.getByRole('dialog', { name: '探测项表单' })).toBeInTheDocument()
    expect(screen.queryByText('端口必须为正整数。')).not.toBeInTheDocument()
    expect(screen.getByLabelText('端口')).toHaveValue('443')
    expect(screen.getByLabelText('探测项类型')).toHaveValue('tcp')
  })

  it('keeps 探测项 creation validation errors inside the probe drawer', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockJSONResponse({
          target_id: 'tg_002',
          name: 'Cache',
          target_type: 'service',
          host: 'cache.example.com',
          execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
          run_status: '启用',
          labels: [],
          note: '',
          current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
          current_active_incident_count: 0,
          current_primary_issue_summary: '',
          created_at: '2026-04-20T00:00:00Z',
          updated_at: '2026-04-24T09:05:00Z',
        }),
      )
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(
        mockJSONResponse({ target_id: 'tg_002', latest_probe_observations: [] }),
      )
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/targets/tg_002']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(
        screen.getAllByRole('button', { name: '添加探测项' })[0]!,
      ).toBeInTheDocument(),
    )

    fireEvent.click(screen.getAllByRole('button', { name: '添加探测项' })[0]!)
    fireEvent.change(screen.getByLabelText('端口'), { target: { value: '' } })
    fireEvent.click(screen.getByRole('button', { name: '创建探测项' }))

    const drawer = screen.getByRole('dialog', { name: '探测项表单' })
    expect(within(drawer).getByText('端口必须为正整数。')).toBeInTheDocument()
    expect(screen.getByText('目标尚未配置探测项')).toBeInTheDocument()
    expect(fetchMock).toHaveBeenCalledTimes(5)
  })

  it('edits an existing 探测项 and replaces the row after save', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockJSONResponse({
          target_id: 'tg_001',
          name: 'Blog',
          target_type: 'service',
          host: 'blog.example.com',
          base_port: 443,
          execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
          run_status: '启用',
          labels: [],
          note: '',
          current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
          current_active_incident_count: 0,
          current_primary_issue_summary: '',
          created_at: '2026-04-20T00:00:00Z',
          updated_at: '2026-04-24T09:05:00Z',
        }),
      )
      .mockResolvedValueOnce(
        mockJSONResponse([
          {
            probe_item_id: 'pb_001',
            target_id: 'tg_001',
            probe_kind: 'http',
            enabled: true,
            frequency_tier: '1m',
            timeout_seconds: 5,
            config: {
              scheme: 'https',
              path: '/healthz',
              method: 'GET',
              expected_status_range: [200, 299],
            },
            created_at: '2026-04-21T00:00:00Z',
            updated_at: '2026-04-21T00:00:00Z',
          },
        ]),
      )
      .mockResolvedValueOnce(
        mockJSONResponse({ target_id: 'tg_001', latest_probe_observations: [] }),
      )
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(
        mockJSONResponse({
          probe_item_id: 'pb_001',
          target_id: 'tg_001',
          probe_kind: 'http',
          enabled: true,
          frequency_tier: '5m',
          timeout_seconds: 8,
          config: {
            scheme: 'https',
            path: '/ready',
            method: 'HEAD',
            expected_status_range: [200, 204],
          },
          created_at: '2026-04-21T00:00:00Z',
          updated_at: '2026-04-27T10:00:00Z',
        }),
      )
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/targets/tg_001']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByText('HTTP')).toBeInTheDocument())

    fireEvent.click(probeActionButton('编辑'))
    const drawer = screen.getByRole('dialog', { name: '探测项表单' })
    expect(drawer).toBeInTheDocument()
    expect(within(drawer).getByText('探测项编辑')).toBeInTheDocument()
    expect(within(drawer).getByRole('heading', { name: /编辑探测项/ })).toBeInTheDocument()
    expect(screen.getByLabelText('HTTP 路径')).toHaveValue('/healthz')

    fireEvent.change(screen.getByLabelText('HTTP 路径'), { target: { value: '/ready' } })
    fireEvent.change(screen.getByLabelText('HTTP 方法'), { target: { value: 'HEAD' } })
    fireEvent.change(screen.getByLabelText('期望状态码终点'), { target: { value: '204' } })
    fireEvent.change(screen.getByLabelText('超时秒数'), { target: { value: '8' } })
    fireEvent.change(screen.getByLabelText('频率档位'), { target: { value: '5m' } })
    fireEvent.click(screen.getByRole('button', { name: '保存探测项' }))

    await waitFor(() =>
      expect(screen.queryByRole('heading', { name: /编辑探测项/ })).not.toBeInTheDocument(),
    )
    expect(screen.getAllByText(/path: \/ready/).length).toBeGreaterThan(0)
    expect(fetchMock).toHaveBeenNthCalledWith(6, '/api/targets/tg_001/probe-items/pb_001', {
      method: 'PUT',
      headers: {
        Accept: 'application/json',
        'Content-Type': 'application/json',
      },
      cache: 'no-store',
        credentials: 'include',
      body: JSON.stringify({
        probe_kind: 'http',
        enabled: true,
        frequency_tier: '5m',
        timeout_seconds: 8,
        config: {
          scheme: 'https',
          path: '/ready',
          method: 'HEAD',
          expected_status_range: [200, 204],
        },
      }),
    })
  })

  it('surfaces a 409 探测项 save error under StrictMode instead of staying on 正在保存', async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const raw = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
      const path = raw.replace(/^https?:\/\/[^/]+/, '').split('?')[0]
      const method = (init?.method ?? (typeof input === 'object' && 'method' in input ? input.method : 'GET')).toUpperCase()
      if (method === 'PUT' && path === '/api/targets/tg_001/probe-items/pb_001') {
        return mockJSONResponse({ error: '合成写入拒绝' }, 409)
      }
      if (method === 'GET' && path === '/api/targets/tg_001') {
        return mockJSONResponse({
          target_id: 'tg_001',
          name: 'Blog',
          target_type: 'service',
          host: 'blog.example.com',
          base_port: 443,
          execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
          run_status: '启用',
          labels: [],
          note: '',
          current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
          current_active_incident_count: 0,
          current_primary_issue_summary: '',
          created_at: '2026-04-20T00:00:00Z',
          updated_at: '2026-04-24T09:05:00Z',
        })
      }
      if (method === 'GET' && path === '/api/targets/tg_001/probe-items') {
        return mockJSONResponse([
          {
            probe_item_id: 'pb_001',
            target_id: 'tg_001',
            probe_kind: 'http',
            enabled: true,
            frequency_tier: '1m',
            timeout_seconds: 5,
            config: {
              scheme: 'https',
              path: '/healthz',
              method: 'GET',
              expected_status_range: [200, 299],
            },
            created_at: '2026-04-21T00:00:00Z',
            updated_at: '2026-04-21T00:00:00Z',
          },
        ])
      }
      if (method === 'GET' && path === '/api/targets/tg_001/runtime-facts') {
        return mockJSONResponse({ target_id: 'tg_001', latest_probe_observations: [] })
      }
      if (method === 'GET') {
        return mockJSONResponse([])
      }
      return mockJSONResponse({ error: `unexpected ${method} ${path}` }, 500)
    })
    vi.stubGlobal('fetch', fetchMock)

    render(
      <StrictMode>
        <MemoryRouter initialEntries={['/targets/tg_001']}>
          <Routes>
            <Route path="/targets/:targetId" element={<TargetDetailPage />} />
          </Routes>
        </MemoryRouter>
      </StrictMode>,
    )

    await waitFor(() => {
      expect(screen.queryByText('目标详情不可用')).not.toBeInTheDocument()
      expect(screen.getByRole('heading', { name: 'Blog' })).toBeInTheDocument()
      expect(screen.getByText('HTTP')).toBeInTheDocument()
    })

    fireEvent.click(probeActionButton('编辑'))
    const drawer = await screen.findByRole('dialog', { name: '探测项表单' })
    expect(within(drawer).getByRole('button', { name: '保存探测项' })).toBeEnabled()
    fireEvent.change(screen.getByLabelText('HTTP 路径'), { target: { value: '/stale' } })
    fireEvent.click(screen.getByRole('button', { name: '保存探测项' }))

    await waitFor(() =>
      expect(fetchMock).toHaveBeenCalledWith(
        '/api/targets/tg_001/probe-items/pb_001',
        expect.objectContaining({ method: 'PUT' }),
      ),
    )
    await waitFor(() => expect(within(drawer).getByRole('alert')).toHaveTextContent('合成写入拒绝'))
    expect(screen.getByRole('button', { name: '保存探测项' })).toBeEnabled()
    expect(screen.queryByRole('button', { name: '正在保存...' })).not.toBeInTheDocument()
  })

  it('preserves the stored frequency tier in edit mode when the probe kind changes', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(
          mockJSONResponse({
            target_id: 'tg_001',
            name: 'Blog',
            target_type: 'service',
            host: 'blog.example.com',
            base_port: 443,
            execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
            run_status: '启用',
            labels: [],
            note: '',
            current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
            current_active_incident_count: 0,
            current_primary_issue_summary: '',
            created_at: '2026-04-20T00:00:00Z',
            updated_at: '2026-04-24T09:05:00Z',
          }),
        )
        .mockResolvedValueOnce(
          mockJSONResponse([
            {
              probe_item_id: 'pb_001',
              target_id: 'tg_001',
              probe_kind: 'http',
              enabled: true,
              frequency_tier: '15m',
              timeout_seconds: 5,
              config: {
                scheme: 'https',
                path: '/healthz',
                method: 'GET',
                expected_status_range: [200, 299],
              },
              created_at: '2026-04-21T00:00:00Z',
              updated_at: '2026-04-21T00:00:00Z',
            },
          ]),
        )
        .mockResolvedValueOnce(
          mockJSONResponse({ target_id: 'tg_001', latest_probe_observations: [] }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([])),
    )

    render(
      <MemoryRouter initialEntries={['/targets/tg_001']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByText('HTTP')).toBeInTheDocument())

    fireEvent.click(probeActionButton('编辑'))
    expect(screen.getByRole('heading', { name: /编辑探测项/ })).toBeInTheDocument()
    expect(screen.getByLabelText('频率档位')).toHaveValue('15m')

    fireEvent.change(screen.getByLabelText('探测项类型'), {
      target: { value: 'tls' },
    })
    expect(screen.getByLabelText('频率档位')).toHaveValue('15m')

    fireEvent.change(screen.getByLabelText('探测项类型'), {
      target: { value: 'tcp' },
    })
    expect(screen.getByLabelText('频率档位')).toHaveValue('15m')
  })

  it('blocks edit when an existing 探测项 contains unsupported config fields', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockJSONResponse({
          target_id: 'tg_001',
          name: 'Blog',
          target_type: 'service',
          host: 'blog.example.com',
          base_port: 443,
          execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
          run_status: '启用',
          labels: [],
          note: '',
          current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
          current_active_incident_count: 0,
          current_primary_issue_summary: '',
          created_at: '2026-04-20T00:00:00Z',
          updated_at: '2026-04-24T09:05:00Z',
        }),
      )
      .mockResolvedValueOnce(
        mockJSONResponse([
          {
            probe_item_id: 'pb_001',
            target_id: 'tg_001',
            probe_kind: 'http',
            enabled: true,
            frequency_tier: '1m',
            timeout_seconds: 5,
            config: {
              scheme: 'https',
              path: '/healthz',
              method: 'GET',
              expected_status_range: [200, 299],
              headers: { 'X-Probe': 'houfeng' },
            },
            created_at: '2026-04-21T00:00:00Z',
            updated_at: '2026-04-21T00:00:00Z',
          },
        ]),
      )
      .mockResolvedValueOnce(
        mockJSONResponse({ target_id: 'tg_001', latest_probe_observations: [] }),
      )
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/targets/tg_001']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByText('HTTP')).toBeInTheDocument())

    fireEvent.click(probeActionButton('编辑'))

    expect(
      screen.getByText('探测项包含当前 V1 表单不支持的配置字段，不能安全编辑。'),
    ).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: /编辑探测项/ })).not.toBeInTheDocument()
    expect(fetchMock).toHaveBeenCalledTimes(5)
  })

  it('keeps row 探测项 actions disabled while a form save is pending', async () => {
    const saveResponse = deferredResponse()
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockJSONResponse({
          target_id: 'tg_001',
          name: 'Blog',
          target_type: 'service',
          host: 'blog.example.com',
          base_port: 443,
          execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
          run_status: '启用',
          labels: [],
          note: '',
          current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
          current_active_incident_count: 0,
          current_primary_issue_summary: '',
          created_at: '2026-04-20T00:00:00Z',
          updated_at: '2026-04-24T09:05:00Z',
        }),
      )
      .mockResolvedValueOnce(
        mockJSONResponse([
          {
            probe_item_id: 'pb_001',
            target_id: 'tg_001',
            probe_kind: 'http',
            enabled: true,
            frequency_tier: '1m',
            timeout_seconds: 5,
            config: {
              scheme: 'https',
              path: '/healthz',
              method: 'GET',
              expected_status_range: [200, 299],
            },
            created_at: '2026-04-21T00:00:00Z',
            updated_at: '2026-04-21T00:00:00Z',
          },
        ]),
      )
      .mockResolvedValueOnce(
        mockJSONResponse({ target_id: 'tg_001', latest_probe_observations: [] }),
      )
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockImplementationOnce(() => saveResponse.promise)
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/targets/tg_001']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByText('HTTP')).toBeInTheDocument())

    fireEvent.click(probeActionButton('编辑'))
    fireEvent.change(screen.getByLabelText('HTTP 路径'), { target: { value: '/ready' } })
    fireEvent.click(screen.getByRole('button', { name: '保存探测项' }))

    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(6))

    const pendingDrawer = screen.getByRole('dialog', { name: '探测项表单' })
    expect(within(pendingDrawer).getByRole('button', { name: '正在保存…' })).toBeDisabled()
    expect(screen.getAllByRole('button', { name: '添加探测项' })[0]!).toBeDisabled()
    expect(probeActionButton('编辑')).toBeDisabled()
    expect(probeActionButton('停用')).toBeDisabled()
    expect(probeActionButton('删除')).toBeDisabled()

    fireEvent.click(within(pendingDrawer).getByRole('button', { name: '关闭' }))
    expect(screen.getByRole('dialog', { name: '探测项表单' })).toBeInTheDocument()
    fireEvent.keyDown(document, { key: 'Escape' })
    expect(screen.getByRole('dialog', { name: '探测项表单' })).toBeInTheDocument()
    const overlay = document.body.querySelector('.modal-overlay')
    expect(overlay).not.toBeNull()
    fireEvent.click(overlay!)
    expect(screen.getByRole('dialog', { name: '探测项表单' })).toBeInTheDocument()

    saveResponse.resolve(
      mockJSONResponse({
        probe_item_id: 'pb_001',
        target_id: 'tg_001',
        probe_kind: 'http',
        enabled: true,
        frequency_tier: '1m',
        timeout_seconds: 5,
        config: {
          scheme: 'https',
          path: '/ready',
          method: 'GET',
          expected_status_range: [200, 299],
        },
        created_at: '2026-04-21T00:00:00Z',
        updated_at: '2026-04-27T10:00:00Z',
      }),
    )

    await waitFor(() =>
      expect(screen.queryByRole('heading', { name: /编辑探测项/ })).not.toBeInTheDocument(),
    )
    expect(screen.queryByRole('dialog', { name: '探测项表单' })).not.toBeInTheDocument()
    expect(screen.getAllByRole('button', { name: '添加探测项' })[0]!).not.toBeDisabled()
  })

  it('serializes row 探测项 mutations across multiple rows', async () => {
    const rowUpdate = deferredResponse()
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockJSONResponse({
          target_id: 'tg_001',
          name: 'Blog',
          target_type: 'service',
          host: 'blog.example.com',
          base_port: 443,
          execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
          run_status: '启用',
          labels: [],
          note: '',
          current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
          current_active_incident_count: 0,
          current_primary_issue_summary: '',
          created_at: '2026-04-20T00:00:00Z',
          updated_at: '2026-04-24T09:05:00Z',
        }),
      )
      .mockResolvedValueOnce(
        mockJSONResponse([
          {
            probe_item_id: 'pb_001',
            target_id: 'tg_001',
            probe_kind: 'http',
            enabled: true,
            frequency_tier: '1m',
            timeout_seconds: 5,
            config: {
              scheme: 'https',
              path: '/healthz',
              method: 'GET',
              expected_status_range: [200, 299],
            },
            created_at: '2026-04-21T00:00:00Z',
            updated_at: '2026-04-21T00:00:00Z',
          },
          {
            probe_item_id: 'pb_002',
            target_id: 'tg_001',
            probe_kind: 'tcp',
            enabled: true,
            frequency_tier: '5m',
            timeout_seconds: 3,
            config: { port: 443 },
            created_at: '2026-04-21T00:00:00Z',
            updated_at: '2026-04-21T00:00:00Z',
          },
        ]),
      )
      .mockResolvedValueOnce(
        mockJSONResponse({ target_id: 'tg_001', latest_probe_observations: [] }),
      )
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockImplementationOnce(() => rowUpdate.promise)
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/targets/tg_001']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByText('HTTP')).toBeInTheDocument())
    expect(screen.getByText('TCP')).toBeInTheDocument()

    fireEvent.click(probeActionButton('停用', 'pb_001'))

    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(6))
    expect(probeActionButton('编辑', 'pb_001')).toBeDisabled()
    expect(probeActionButton('停用', 'pb_001')).toBeDisabled()
    expect(probeActionButton('删除', 'pb_001')).toBeDisabled()
    expect(probeActionButton('编辑', 'pb_002')).toBeDisabled()
    expect(probeActionButton('停用', 'pb_002')).toBeDisabled()
    expect(probeActionButton('删除', 'pb_002')).toBeDisabled()

    fireEvent.click(probeActionButton('停用', 'pb_002'))
    expect(fetchMock).toHaveBeenCalledTimes(6)

    rowUpdate.resolve(
      mockJSONResponse({
        probe_item_id: 'pb_001',
        target_id: 'tg_001',
        probe_kind: 'http',
        enabled: false,
        frequency_tier: '1m',
        timeout_seconds: 5,
        config: {
          scheme: 'https',
          path: '/healthz',
          method: 'GET',
          expected_status_range: [200, 299],
        },
        created_at: '2026-04-21T00:00:00Z',
        updated_at: '2026-04-27T10:00:00Z',
      }),
    )

    await waitFor(() => expect(probeActionButton('启用', 'pb_001')).toBeEnabled())
    expect(probeActionButton('停用', 'pb_002')).toBeEnabled()
  })

  it('disables a 探测项 with a full update and preserves the existing config', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockJSONResponse({
          target_id: 'tg_001',
          name: 'Blog',
          target_type: 'service',
          host: 'blog.example.com',
          base_port: 443,
          execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
          run_status: '启用',
          labels: [],
          note: '',
          current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
          current_active_incident_count: 0,
          current_primary_issue_summary: '',
          created_at: '2026-04-20T00:00:00Z',
          updated_at: '2026-04-24T09:05:00Z',
        }),
      )
      .mockResolvedValueOnce(
        mockJSONResponse([
          {
            probe_item_id: 'pb_001',
            target_id: 'tg_001',
            probe_kind: 'http',
            enabled: true,
            frequency_tier: '1m',
            timeout_seconds: 5,
            config: {
              scheme: 'https',
              path: '/healthz',
              method: 'GET',
              expected_status_range: [200, 299],
            },
            created_at: '2026-04-21T00:00:00Z',
            updated_at: '2026-04-21T00:00:00Z',
          },
        ]),
      )
      .mockResolvedValueOnce(
        mockJSONResponse({ target_id: 'tg_001', latest_probe_observations: [] }),
      )
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(
        mockJSONResponse({
          probe_item_id: 'pb_001',
          target_id: 'tg_001',
          probe_kind: 'http',
          enabled: false,
          frequency_tier: '1m',
          timeout_seconds: 5,
          config: {
            scheme: 'https',
            path: '/healthz',
            method: 'GET',
            expected_status_range: [200, 299],
          },
          created_at: '2026-04-21T00:00:00Z',
          updated_at: '2026-04-27T10:00:00Z',
        }),
      )
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/targets/tg_001']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByText('HTTP')).toBeInTheDocument())

    fireEvent.click(probeActionButton('停用'))

    await waitFor(() => expect(screen.getAllByText('已停用').length).toBeGreaterThan(0))
    expect(fetchMock).toHaveBeenNthCalledWith(6, '/api/targets/tg_001/probe-items/pb_001', {
      method: 'PUT',
      headers: {
        Accept: 'application/json',
        'Content-Type': 'application/json',
      },
      cache: 'no-store',
        credentials: 'include',
      body: JSON.stringify({
        probe_kind: 'http',
        enabled: false,
        frequency_tier: '1m',
        timeout_seconds: 5,
        config: {
          scheme: 'https',
          path: '/healthz',
          method: 'GET',
          expected_status_range: [200, 299],
        },
      }),
    })
  })

  it('uses an inline stateful confirmation before deleting a 探测项', async () => {
    const confirmSpy = vi.spyOn(window, 'confirm').mockReturnValue(true)
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockJSONResponse({
          target_id: 'tg_001',
          name: 'Blog',
          target_type: 'service',
          host: 'blog.example.com',
          base_port: 443,
          execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
          run_status: '启用',
          labels: [],
          note: '',
          current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
          current_active_incident_count: 0,
          current_primary_issue_summary: '',
          created_at: '2026-04-20T00:00:00Z',
          updated_at: '2026-04-24T09:05:00Z',
        }),
      )
      .mockResolvedValueOnce(
        mockJSONResponse([
          {
            probe_item_id: 'pb_001',
            target_id: 'tg_001',
            probe_kind: 'tcp',
            enabled: true,
            frequency_tier: '5m',
            timeout_seconds: 3,
            config: { port: 443 },
            created_at: '2026-04-21T00:00:00Z',
            updated_at: '2026-04-21T00:00:00Z',
          },
        ]),
      )
      .mockResolvedValueOnce(
        mockJSONResponse({ target_id: 'tg_001', latest_probe_observations: [] }),
      )
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse({}, 204))
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/targets/tg_001']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByText('TCP')).toBeInTheDocument())

    fireEvent.click(probeActionButton('删除'))

    const confirmation = screen.getByRole('alertdialog', { name: '确认删除探测项' })
    expect(confirmation).toBeInTheDocument()
    expect(within(confirmation).getByText('port: 443')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '取消' }))
    await waitFor(() => expect(probeActionButton('删除')).toHaveFocus())
    expect(fetchMock).toHaveBeenCalledTimes(5)

    fireEvent.click(probeActionButton('删除'))
    fireEvent.click(screen.getByRole('button', { name: '确认删除探测项' }))

    expect(confirmSpy).not.toHaveBeenCalled()
    await waitFor(() =>
      expect(screen.getByText('目标尚未配置探测项')).toBeInTheDocument(),
    )
    await waitFor(() =>
      expect(screen.getAllByRole('button', { name: '添加探测项' })[0]!).toHaveFocus(),
    )
    expect(fetchMock).toHaveBeenNthCalledWith(6, '/api/targets/tg_001/probe-items/pb_001', {
      method: 'DELETE',
      headers: { Accept: 'application/json' },
      cache: 'no-store',
        credentials: 'include',
    })
  })

  it('keeps 探测项 errors local and leaves delete confirmation visible when delete fails', async () => {
    const confirmSpy = vi.spyOn(window, 'confirm').mockReturnValue(true)
    const target = {
      target_id: 'tg_001',
      name: 'Blog',
      target_type: 'service',
      host: 'blog.example.com',
      base_port: 443,
      execution_monitoring_instance_labels: ['edge'],
      enabled_probe_count: 1,
      matching_executor_count: 1,
      run_status: '启用',
      labels: [],
      note: '',
      current_health_status: '正常',
      observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
      current_active_incident_count: 0,
      current_primary_issue_summary: '',
      created_at: '2026-04-20T00:00:00Z',
      updated_at: '2026-04-24T09:05:00Z',
    }
    let targetReads = 0
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === 'string' ? input : 'url' in input ? input.url : String(input)
      const method = init?.method ?? 'GET'
      if (method === 'PUT' && url.includes('/probe-items/')) {
        return mockJSONResponse({ error: 'update failed' }, 503)
      }
      if (method === 'DELETE' && url.includes('/probe-items/')) {
        return mockJSONResponse({ error: 'delete failed' }, 503)
      }
      if (url.includes('/probe-items')) {
        return mockJSONResponse([
          {
            probe_item_id: 'pb_001',
            target_id: 'tg_001',
            probe_kind: 'tcp',
            enabled: true,
            frequency_tier: '5m',
            timeout_seconds: 3,
            config: { port: 443 },
            created_at: '2026-04-21T00:00:00Z',
            updated_at: '2026-04-21T00:00:00Z',
          },
        ])
      }
      if (url.includes('/runtime-facts')) {
        return mockJSONResponse({ target_id: 'tg_001', latest_probe_observations: [] })
      }
      if (url === '/api/targets/tg_001') {
        targetReads += 1
        return mockJSONResponse(target)
      }
      return mockJSONResponse([])
    })
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/targets/tg_001']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Blog' })).toBeInTheDocument(),
    )

    fireEvent.click(probeActionButton('停用'))
    await waitFor(() => expect(screen.getByText('update failed')).toBeInTheDocument())
    expect(screen.getByRole('heading', { name: 'Blog' })).toBeInTheDocument()

    const readsBeforeDelete = targetReads
    fireEvent.click(probeActionButton('删除'))
    fireEvent.click(screen.getByRole('button', { name: '确认删除探测项' }))

    expect(confirmSpy).not.toHaveBeenCalled()
    await waitFor(() => expect(targetReads).toBeGreaterThan(readsBeforeDelete))
    await waitFor(() => expect(screen.getByText('delete failed')).toBeInTheDocument())
    expect(screen.getByRole('alertdialog', { name: '确认删除探测项' })).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: 'Blog' })).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: '探测项' })).toBeInTheDocument()
  })

  it('prevents opening a 探测项 delete confirmation while a runtime confirmation is active', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(
          mockJSONResponse({
            target_id: 'tg_001',
            name: 'Blog',
            target_type: 'service',
            host: 'blog.example.com',
            base_port: 443,
            execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
            run_status: '启用',
            labels: [],
            note: '',
            current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
            current_active_incident_count: 0,
            current_primary_issue_summary: '',
            created_at: '2026-04-20T00:00:00Z',
            updated_at: '2026-04-24T09:05:00Z',
          }),
        )
        .mockResolvedValueOnce(
          mockJSONResponse([
            {
              probe_item_id: 'pb_001',
              target_id: 'tg_001',
              probe_kind: 'tcp',
              enabled: true,
              frequency_tier: '5m',
              timeout_seconds: 3,
              config: { port: 443 },
              created_at: '2026-04-21T00:00:00Z',
              updated_at: '2026-04-21T00:00:00Z',
            },
          ]),
        )
        .mockResolvedValueOnce(
          mockJSONResponse({ target_id: 'tg_001', latest_probe_observations: [] }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([])),
    )

    render(
      <MemoryRouter initialEntries={['/targets/tg_001']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByText('TCP')).toBeInTheDocument())

    fireEvent.click(screen.getByRole('button', { name: '暂停' }))

    expect(screen.getByRole('alertdialog', { name: '确认暂停目标监控' })).toBeInTheDocument()
    expect(probeActionButton('删除')).toBeDisabled()
    fireEvent.click(probeActionButton('删除'))
    expect(screen.queryByRole('alertdialog', { name: '确认删除探测项' })).not.toBeInTheDocument()
  })

  it('prevents opening a runtime confirmation while a 探测项 delete confirmation is active', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(
          mockJSONResponse({
            target_id: 'tg_001',
            name: 'Blog',
            target_type: 'service',
            host: 'blog.example.com',
            base_port: 443,
            execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
            run_status: '启用',
            labels: [],
            note: '',
            current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
            current_active_incident_count: 0,
            current_primary_issue_summary: '',
            created_at: '2026-04-20T00:00:00Z',
            updated_at: '2026-04-24T09:05:00Z',
          }),
        )
        .mockResolvedValueOnce(
          mockJSONResponse([
            {
              probe_item_id: 'pb_001',
              target_id: 'tg_001',
              probe_kind: 'tcp',
              enabled: true,
              frequency_tier: '5m',
              timeout_seconds: 3,
              config: { port: 443 },
              created_at: '2026-04-21T00:00:00Z',
              updated_at: '2026-04-21T00:00:00Z',
            },
          ]),
        )
        .mockResolvedValueOnce(
          mockJSONResponse({ target_id: 'tg_001', latest_probe_observations: [] }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([])),
    )

    render(
      <MemoryRouter initialEntries={['/targets/tg_001']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByText('TCP')).toBeInTheDocument())

    fireEvent.click(probeActionButton('删除'))

    expect(screen.getByRole('alertdialog', { name: '确认删除探测项' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '暂停' })).toBeDisabled()
    fireEvent.click(screen.getByRole('button', { name: '资料维护' }))
    expect(screen.getByRole('button', { name: '退役' })).toBeDisabled()
    fireEvent.click(screen.getByRole('button', { name: '暂停' }))
    expect(screen.queryByRole('alertdialog', { name: '确认暂停目标监控' })).not.toBeInTheDocument()
  })

  it('ignores stale 探测项 save results after switching to another target route', async () => {
    const tg001Target = deferredResponse()
    const tg001ProbeItems = deferredResponse()
    const tg001Runtime = deferredResponse()
    const tg001Incidents = deferredResponse()
    const tg001Events = deferredResponse()
    const staleSave = deferredResponse()
    const tg002Target = deferredResponse()
    const tg002ProbeItems = deferredResponse()
    const tg002Runtime = deferredResponse()
    const tg002Incidents = deferredResponse()
    const tg002Events = deferredResponse()

    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockImplementationOnce(() => tg001Target.promise)
        .mockImplementationOnce(() => tg001ProbeItems.promise)
        .mockImplementationOnce(() => tg001Runtime.promise)
        .mockImplementationOnce(() => tg001Incidents.promise)
        .mockImplementationOnce(() => tg001Events.promise)
        .mockImplementationOnce(() => staleSave.promise)
        .mockImplementationOnce(() => tg002Target.promise)
        .mockImplementationOnce(() => tg002ProbeItems.promise)
        .mockImplementationOnce(() => tg002Runtime.promise)
        .mockImplementationOnce(() => tg002Incidents.promise)
        .mockImplementationOnce(() => tg002Events.promise),
    )

    render(
      <MemoryRouter initialEntries={['/targets/tg_001']}>
        <TargetDetailTestHarness />
      </MemoryRouter>,
    )

    tg001Target.resolve(
      mockJSONResponse({
        target_id: 'tg_001',
        name: 'Blog',
        target_type: 'service',
        host: 'blog.example.com',
        base_port: 443,
        execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
        run_status: '启用',
        labels: [],
        note: '',
        current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
        current_active_incident_count: 0,
        current_primary_issue_summary: '',
        created_at: '2026-04-20T00:00:00Z',
        updated_at: '2026-04-24T09:05:00Z',
      }),
    )
    tg001ProbeItems.resolve(
      mockJSONResponse([
        {
          probe_item_id: 'pb_001',
          target_id: 'tg_001',
          probe_kind: 'http',
          enabled: true,
          frequency_tier: '1m',
          timeout_seconds: 5,
          config: {
            scheme: 'https',
            path: '/healthz',
            method: 'GET',
            expected_status_range: [200, 299],
          },
          created_at: '2026-04-21T00:00:00Z',
          updated_at: '2026-04-21T00:00:00Z',
        },
      ]),
    )
    tg001Runtime.resolve(
      mockJSONResponse({ target_id: 'tg_001', latest_probe_observations: [] }),
    )
    tg001Incidents.resolve(mockJSONResponse([]))
    tg001Events.resolve(mockJSONResponse([]))

    await waitFor(() => expect(screen.getByText('HTTP')).toBeInTheDocument())

    fireEvent.click(probeActionButton('编辑'))
    fireEvent.change(screen.getByLabelText('HTTP 路径'), { target: { value: '/stale' } })
    fireEvent.click(screen.getByRole('button', { name: '保存探测项' }))

    await waitFor(() => expect(fetch).toHaveBeenCalledTimes(6))

    fireEvent.click(screen.getByRole('button', { name: 'switch target' }))

    await waitFor(() => expect(fetch).toHaveBeenCalledTimes(11))

    tg002Target.resolve(
      mockJSONResponse({
        target_id: 'tg_002',
        name: 'Cache',
        target_type: 'service',
        host: 'cache.example.com',
        execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
        run_status: '启用',
        labels: [],
        note: '',
        current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
        current_active_incident_count: 0,
        current_primary_issue_summary: '',
        created_at: '2026-04-20T00:00:00Z',
        updated_at: '2026-04-24T10:05:00Z',
      }),
    )
    tg002ProbeItems.resolve(
      mockJSONResponse([
        {
          probe_item_id: 'pb_002',
          target_id: 'tg_002',
          probe_kind: 'tcp',
          enabled: true,
          frequency_tier: '5m',
          timeout_seconds: 3,
          config: { port: 6379 },
          created_at: '2026-04-21T00:00:00Z',
          updated_at: '2026-04-24T10:05:00Z',
        },
      ]),
    )
    tg002Runtime.resolve(
      mockJSONResponse({ target_id: 'tg_002', latest_probe_observations: [] }),
    )
    tg002Incidents.resolve(mockJSONResponse([]))
    tg002Events.resolve(mockJSONResponse([]))

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Cache' })).toBeInTheDocument(),
    )

    staleSave.resolve(
      mockJSONResponse({
        probe_item_id: 'pb_001',
        target_id: 'tg_001',
        probe_kind: 'http',
        enabled: true,
        frequency_tier: '1m',
        timeout_seconds: 5,
        config: {
          scheme: 'https',
          path: '/stale',
          method: 'GET',
          expected_status_range: [200, 299],
        },
        created_at: '2026-04-21T00:00:00Z',
        updated_at: '2026-04-27T10:00:00Z',
      }),
    )

    await waitFor(() =>
      expect(screen.queryByRole('heading', { name: /编辑探测项/ })).not.toBeInTheDocument(),
    )
    expect(screen.getByText('Cache')).toBeInTheDocument()
    expect(screen.getByText('TCP')).toBeInTheDocument()
    expect(screen.queryByText('/stale')).not.toBeInTheDocument()
    expect(screen.queryByText('update failed')).not.toBeInTheDocument()
  })

  it('keeps target details visible when incidents and events fail to load', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(
          mockJSONResponse({
            target_id: 'tg_003',
            name: 'Payments',
            target_type: 'service',
            host: 'pay.example.com',
            base_port: 443,
            execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
            run_status: '启用',
            labels: ['core'],
            note: '',
            current_health_status: '告警',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
            current_active_incident_count: 1,
            last_success_at: '2026-04-24T09:00:00Z',
            last_failure_at: '2026-04-24T09:04:00Z',
            current_primary_issue_summary: 'HTTP 探测失败',
            created_at: '2026-04-20T00:00:00Z',
            updated_at: '2026-04-24T09:05:00Z',
          }),
        )
        .mockResolvedValueOnce(
          mockJSONResponse([
            {
              probe_item_id: 'pb_003',
              target_id: 'tg_003',
              probe_kind: 'http',
              enabled: true,
              frequency_tier: '1m',
              timeout_seconds: 5,
              config: { path: '/healthz', method: 'GET' },
              created_at: '2026-04-20T00:00:00Z',
              updated_at: '2026-04-24T09:05:00Z',
            },
          ]),
        )
        .mockResolvedValueOnce(
          mockJSONResponse({
            target_id: 'tg_003',
            latest_probe_observations: [
              {
                monitoring_instance_id: 'mi_003',
                target_id: 'tg_003',
                probe_item_id: 'pb_003',
                probe_kind: 'http',
                observed_at: '2026-04-24T09:05:00Z',
                received_at: '2026-04-24T09:05:01Z',
                agent_version: 'dev',
                fingerprint: 'fp-003',
                result_kind: 'failure',
                latency_ms: 1200,
                http_status: 503,
                tls_expiry_days: null,
                error_summary: 'origin timeout',
                maintenance_context: false,
                is_backfilled: false,
                sync_batch_id: 'sync-003',
              },
            ],
          }),
        )
        .mockResolvedValueOnce(
          mockJSONResponse({ error: 'incidents unavailable' }, 503),
        )
        .mockResolvedValueOnce(mockJSONResponse({ error: 'events unavailable' }, 503)),
    )

    render(
      <MemoryRouter initialEntries={['/targets/tg_003']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Payments' })).toBeInTheDocument(),
    )

    expect(screen.getByRole('heading', { name: '探测项' })).toBeInTheDocument()
    expect(screen.getByText('origin timeout')).toBeInTheDocument()
    expect(screen.getByText('活跃异常暂不可用')).toBeInTheDocument()
    expect(screen.getByText('incidents unavailable')).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: '相关事件暂不可用' })).toBeInTheDocument()
    expect(screen.getAllByText('events unavailable')[0]).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '重试加载活跃异常' })).toBeEnabled()
    expect(screen.getByRole('button', { name: '重试加载相关事件' })).toBeEnabled()
    expect(screen.getAllByText('HTTP 探测失败')[0]).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: '活跃异常暂不可用' })).not.toBeInTheDocument()
    expect(
      screen.queryByRole('heading', { name: '目标详情不可用' }),
    ).not.toBeInTheDocument()
  })

  it('shows the new route core data without stale activity while route-specific requests are still in flight', async () => {
    const tg001Target = deferredResponse()
    const tg001ProbeItems = deferredResponse()
    const tg001Runtime = deferredResponse()
    const tg001Incidents = deferredResponse()
    const tg001Events = deferredResponse()
    const tg002Target = deferredResponse()
    const tg002ProbeItems = deferredResponse()
    const tg002Runtime = deferredResponse()
    const tg002Incidents = deferredResponse()
    const tg002Events = deferredResponse()

    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockImplementationOnce(() => tg001Target.promise)
        .mockImplementationOnce(() => tg001ProbeItems.promise)
        .mockImplementationOnce(() => tg001Runtime.promise)
        .mockImplementationOnce(() => tg001Incidents.promise)
        .mockImplementationOnce(() => tg001Events.promise)
        .mockImplementationOnce(() => tg002Target.promise)
        .mockImplementationOnce(() => tg002ProbeItems.promise)
        .mockImplementationOnce(() => tg002Runtime.promise)
        .mockImplementationOnce(() => tg002Incidents.promise)
        .mockImplementationOnce(() => tg002Events.promise),
    )

    render(
      <MemoryRouter initialEntries={['/targets/tg_001']}>
        <TargetDetailTestHarness />
      </MemoryRouter>,
    )

    fireEvent.click(screen.getByRole('button', { name: 'switch target' }))

    await waitFor(() => expect(fetch).toHaveBeenCalledTimes(10))

    tg002Target.resolve(
      mockJSONResponse({
        target_id: 'tg_002',
        name: 'Cache',
        target_type: 'service',
        host: 'cache.example.com',
        execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
        run_status: '启用',
        labels: ['infra'],
        note: '',
        current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
        current_active_incident_count: 0,
        last_success_at: '2026-04-24T10:00:00Z',
        last_failure_at: '2026-04-24T08:00:00Z',
        current_primary_issue_summary: '',
        created_at: '2026-04-20T00:00:00Z',
        updated_at: '2026-04-24T10:05:00Z',
      }),
    )
    tg002ProbeItems.resolve(
      mockJSONResponse([
        {
          probe_item_id: 'pb_002',
          target_id: 'tg_002',
          probe_kind: 'tcp',
          enabled: true,
          frequency_tier: '5m',
          timeout_seconds: 3,
          config: { port: 6379 },
          created_at: '2026-04-20T00:00:00Z',
          updated_at: '2026-04-24T10:05:00Z',
        },
      ]),
    )
    tg002Runtime.resolve(
      mockJSONResponse({
        target_id: 'tg_002',
        latest_probe_observations: [
          {
            monitoring_instance_id: 'mi_002',
            target_id: 'tg_002',
            probe_item_id: 'pb_002',
            probe_kind: 'tcp',
            observed_at: '2026-04-24T10:05:00Z',
            received_at: '2026-04-24T10:05:01Z',
            agent_version: 'dev',
            fingerprint: 'fp-002',
            result_kind: 'success',
            latency_ms: 32,
            http_status: null,
            tls_expiry_days: null,
            maintenance_context: false,
            is_backfilled: false,
            sync_batch_id: 'sync-002',
          },
        ],
      }),
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Cache' })).toBeInTheDocument(),
    )
    expect(screen.getByRole('heading', { name: '探测项' })).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'Blog' })).not.toBeInTheDocument()

    tg001Target.resolve(
      mockJSONResponse({
        target_id: 'tg_001',
        name: 'Blog',
        target_type: 'service',
        host: 'blog.example.com',
        base_port: 443,
        execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
        run_status: '启用',
        labels: ['public'],
        note: '',
        current_health_status: '严重',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
        current_active_incident_count: 1,
        last_success_at: '2026-04-24T09:00:00Z',
        last_failure_at: '2026-04-24T09:04:00Z',
        current_primary_issue_summary: '旧目标异常',
        created_at: '2026-04-20T00:00:00Z',
        updated_at: '2026-04-24T09:05:00Z',
      }),
    )
    tg001ProbeItems.resolve(
      mockJSONResponse([
        {
          probe_item_id: 'pb_old',
          target_id: 'tg_001',
          probe_kind: 'http',
          enabled: true,
          frequency_tier: '1m',
          timeout_seconds: 5,
          config: { path: '/old' },
          created_at: '2026-04-20T00:00:00Z',
          updated_at: '2026-04-24T09:05:00Z',
        },
      ]),
    )
    tg001Runtime.resolve(
      mockJSONResponse({
        target_id: 'tg_001',
        latest_probe_observations: [],
      }),
    )
    tg001Incidents.resolve(
      mockJSONResponse([
        {
          incident_id: 'inc_old',
          incident_class: 'target_probe_failure',
          object_type: 'target',
          object_id: 'tg_001',
          severity: '严重',
          started_at: '2026-04-24T09:00:00Z',
          last_evaluated_at: '2026-04-24T09:05:00Z',
          source_summary: '旧目标异常摘要',
        },
      ]),
    )
    tg001Events.resolve(
      mockJSONResponse([
        {
          event_id: 'evt_old',
          incident_id: 'inc_old',
          incident_class: 'target_probe_failure',
          object_type: 'target',
          object_id: 'tg_001',
          event_type: 'incident_started',
          severity: '严重',
          summary: '旧目标事件',
          created_at: '2026-04-24T09:05:00Z',
        },
      ]),
    )

    tg002Incidents.resolve(
      mockJSONResponse([
        {
          incident_id: 'inc_new',
          incident_class: 'target_probe_failure',
          object_type: 'target',
          object_id: 'tg_002',
          severity: '关注',
          started_at: '2026-04-24T10:00:00Z',
          last_evaluated_at: '2026-04-24T10:05:00Z',
          source_summary: '新目标异常摘要',
        },
      ]),
    )
    tg002Events.resolve(
      mockJSONResponse([
        {
          event_id: 'evt_new',
          incident_id: 'inc_new',
          incident_class: 'target_probe_failure',
          object_type: 'target',
          object_id: 'tg_002',
          event_type: 'incident_started',
          severity: '关注',
          summary: '新目标事件',
          created_at: '2026-04-24T10:05:00Z',
        },
      ]),
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Cache' })).toBeInTheDocument(),
    )
    expect(screen.queryByText('旧目标异常摘要')).not.toBeInTheDocument()
    expect(screen.queryByText('旧目标事件')).not.toBeInTheDocument()
  })

  it('renders runtime controls and restores archived targets to paused from the detail page', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockJSONResponse({
          target_id: 'tg_archived',
          name: 'Legacy API',
          target_type: 'service',
          host: 'legacy.example.com',
          execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
          lifecycle_status: 'retired', run_status: '暂停',
          labels: ['legacy'],
          note: '',
          current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
          current_active_incident_count: 0,
          last_success_at: '2026-04-24T09:00:00Z',
          last_failure_at: '2026-04-24T08:30:00Z',
          current_primary_issue_summary: '',
          created_at: '2026-04-20T00:00:00Z',
          updated_at: '2026-04-24T09:05:00Z',
        }),
      )
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(
        mockJSONResponse({
          target_id: 'tg_archived',
          latest_probe_observations: [],
        }),
      )
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(
        mockJSONResponse({
          target_id: 'tg_archived',
          name: 'Legacy API',
          target_type: 'service',
          host: 'legacy.example.com',
          execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
          run_status: '暂停',
          labels: ['legacy'],
          note: '',
          current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
          current_active_incident_count: 0,
          last_success_at: '2026-04-24T09:00:00Z',
          last_failure_at: '2026-04-24T08:30:00Z',
          current_primary_issue_summary: '',
          created_at: '2026-04-20T00:00:00Z',
          updated_at: '2026-04-24T09:15:00Z',
        }),
      )
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/targets/tg_archived']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Legacy API' })).toBeInTheDocument(),
    )

    fireEvent.click(screen.getByRole('button', { name: '资料维护' }))
    fireEvent.click(screen.getByRole('button', { name: '恢复到暂停' }))

    await waitFor(() =>
      expect(screen.getByRole('button', { name: '恢复' })).toBeInTheDocument(),
    )
    expect(fetchMock).toHaveBeenNthCalledWith(6, '/api/targets/tg_archived/runtime/restore-to-paused', {
      method: 'POST',
      headers: { Accept: 'application/json' },
      cache: 'no-store',
        credentials: 'include',
    })
  })

  it('uses an inline stateful confirmation before pausing a target from the detail page', async () => {
    const confirmMock = vi.spyOn(window, 'confirm').mockReturnValue(true)
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockJSONResponse({
          target_id: 'tg_pause',
          name: 'Blog',
          target_type: 'service',
          host: 'blog.example.com',
          base_port: 443,
          execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
          run_status: '启用',
          labels: ['public'],
          note: '',
          current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
          current_active_incident_count: 0,
          last_success_at: '2026-04-24T09:00:00Z',
          last_failure_at: '2026-04-24T08:30:00Z',
          current_primary_issue_summary: '',
          created_at: '2026-04-20T00:00:00Z',
          updated_at: '2026-04-24T09:05:00Z',
        }),
      )
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(
        mockJSONResponse({
          target_id: 'tg_pause',
          latest_probe_observations: [],
        }),
      )
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(
        mockJSONResponse({
          target_id: 'tg_pause',
          name: 'Blog',
          target_type: 'service',
          host: 'blog.example.com',
          base_port: 443,
          execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
          run_status: '暂停',
          labels: ['public'],
          note: '',
          current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
          current_active_incident_count: 0,
          last_success_at: '2026-04-24T09:00:00Z',
          last_failure_at: '2026-04-24T08:30:00Z',
          current_primary_issue_summary: '',
          created_at: '2026-04-20T00:00:00Z',
          updated_at: '2026-04-24T09:20:00Z',
        }),
      )
    vi.stubGlobal('fetch', withEmptyLifecycleReview(fetchMock))

    render(
      <MemoryRouter initialEntries={['/targets/tg_pause']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Blog' })).toBeInTheDocument(),
    )

    fireEvent.click(screen.getByRole('button', { name: '暂停' }))

    expect(screen.getByRole('alertdialog', { name: '确认暂停目标监控' })).toBeInTheDocument()
    expect(screen.getByText('当前：目标运行状态为启用。')).toBeInTheDocument()
    expect(screen.getByText('操作后：目标运行状态变为暂停。')).toBeInTheDocument()
    expect(
      screen.getByText('会停止该目标下所有探测项的执行，不再产生新的入口探测记录。'),
    ).toBeInTheDocument()
    expect(screen.getByText('不会删除历史事件、观测记录或探测项配置。')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '取消' }))
    await waitFor(() => expect(screen.getByRole('button', { name: '暂停' })).toHaveFocus())
    expect(fetchMock).toHaveBeenCalledTimes(5)

    fireEvent.click(screen.getByRole('button', { name: '暂停' }))
    await waitFor(() => expect(screen.getByRole('button', { name: '确认暂停目标' })).toBeEnabled())
    fireEvent.click(screen.getByRole('button', { name: '确认暂停目标' }))

    expect(confirmMock).not.toHaveBeenCalled()
    await waitFor(() => expect(screen.getByRole('button', { name: '恢复' })).toBeInTheDocument())
    await waitFor(() => expect(screen.getByRole('button', { name: '恢复' })).toHaveFocus())
    expect(fetchMock).toHaveBeenNthCalledWith(6, '/api/targets/tg_pause/runtime/pause', {
      method: 'POST',
      headers: { Accept: 'application/json', 'Content-Type': 'application/json' },
      body: JSON.stringify({ preview_digest: 'tg-digest', confirm_shared_impact: false }),
      cache: 'no-store',
      credentials: 'include',
    })
  })

  it('keeps the pause confirmation visible and local error when pause fails on the detail page', async () => {
    const confirmMock = vi.spyOn(window, 'confirm').mockReturnValue(true)
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockJSONResponse({
          target_id: 'tg_pause_fail',
          name: 'Blog',
          target_type: 'service',
          host: 'blog.example.com',
          base_port: 443,
          execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
          run_status: '启用',
          labels: ['public'],
          note: '',
          current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
          current_active_incident_count: 0,
          last_success_at: '2026-04-24T09:00:00Z',
          last_failure_at: '2026-04-24T08:30:00Z',
          current_primary_issue_summary: '',
          created_at: '2026-04-20T00:00:00Z',
          updated_at: '2026-04-24T09:05:00Z',
        }),
      )
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse({ target_id: 'tg_pause_fail', latest_probe_observations: [] }))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse({ error: 'pause failed' }, 409))
    vi.stubGlobal('fetch', withEmptyLifecycleReview(fetchMock))

    render(
      <MemoryRouter initialEntries={['/targets/tg_pause_fail']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByText('Blog')).toBeInTheDocument())

    fireEvent.click(screen.getByRole('button', { name: '暂停' }))
    await waitFor(() => expect(screen.getByRole('button', { name: '确认暂停目标' })).toBeEnabled())
    fireEvent.click(screen.getByRole('button', { name: '确认暂停目标' }))

    expect(confirmMock).not.toHaveBeenCalled()
    await waitFor(() => expect(screen.getByText('pause failed')).toBeInTheDocument())
    expect(screen.getByRole('alertdialog', { name: '确认暂停目标监控' })).toBeInTheDocument()
    expect(fetchMock).toHaveBeenNthCalledWith(6, '/api/targets/tg_pause_fail/runtime/pause', {
      method: 'POST',
      headers: { Accept: 'application/json', 'Content-Type': 'application/json' },
      body: JSON.stringify({ preview_digest: 'tg-digest', confirm_shared_impact: false }),
      cache: 'no-store',
      credentials: 'include',
    })
  })

  it('uses an inline stateful confirmation before archiving from the detail page', async () => {
    const nativeFocus = HTMLElement.prototype.focus
    vi.spyOn(HTMLElement.prototype, 'focus').mockImplementation(function (
      this: HTMLElement,
      options?: FocusOptions,
    ) {
      if (!this.closest('[inert]')) nativeFocus.call(this, options)
    })
    const confirmMock = vi.spyOn(window, 'confirm').mockReturnValue(true)
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockJSONResponse({
          target_id: 'tg_archive',
          name: 'Blog',
          target_type: 'service',
          host: 'blog.example.com',
          base_port: 443,
          execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
          run_status: '启用',
          labels: ['public'],
          note: '',
          current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
          current_active_incident_count: 0,
          last_success_at: '2026-04-24T09:00:00Z',
          last_failure_at: '2026-04-24T08:30:00Z',
          current_primary_issue_summary: '',
          created_at: '2026-04-20T00:00:00Z',
          updated_at: '2026-04-24T09:05:00Z',
        }),
      )
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(
        mockJSONResponse({
          target_id: 'tg_archive',
          latest_probe_observations: [],
        }),
      )
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(
        mockJSONResponse({
          target_id: 'tg_archive',
          name: 'Blog',
          target_type: 'service',
          host: 'blog.example.com',
          base_port: 443,
          execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
          lifecycle_status: 'retired', run_status: '暂停',
          labels: ['public'],
          note: '',
          current_active_incident_count: 0,
          observation_freshness: { state: 'inactive', evaluated_at: '2026-04-24T09:20:00Z', enabled_probe_count: 1, fresh_probe_count: 0, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
          last_success_at: '2026-04-24T09:00:00Z',
          last_failure_at: '2026-04-24T08:30:00Z',
          current_primary_issue_summary: '',
          created_at: '2026-04-20T00:00:00Z',
          updated_at: '2026-04-24T09:20:00Z',
        }),
      )
    vi.stubGlobal('fetch', withEmptyLifecycleReview(fetchMock))

    render(
      <MemoryRouter initialEntries={['/targets/tg_archive']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Blog' })).toBeInTheDocument(),
    )

    fireEvent.click(screen.getByRole('button', { name: '资料维护' }))
    fireEvent.click(screen.getByRole('button', { name: '退役' }))

    expect(screen.getByRole('alertdialog', { name: '确认退役目标' })).toBeInTheDocument()
    expect(screen.getByText('当前：目标仍在当前工作集中。')).toBeInTheDocument()
    expect(screen.getByText('操作后：目标退出当前工作集，生命周期变为已退役，运行控制保持暂停。')).toBeInTheDocument()
    expect(screen.getByText('退役后不会继续作为活跃目标参与观测、异常判定或通知。')).toBeInTheDocument()
    expect(
      screen.getByText('不会删除历史事件、观测记录或探测项配置。后续可恢复到暂停。'),
    ).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '取消' }))
    await waitFor(() => expect(screen.getByRole('button', { name: '退役' })).toHaveFocus())
    expect(fetchMock).toHaveBeenCalledTimes(5)

    fireEvent.click(screen.getByRole('button', { name: '退役' }))
    await waitFor(() => expect(screen.getByRole('button', { name: '确认退役' })).toBeEnabled())
    fireEvent.click(screen.getByRole('button', { name: '确认退役' }))

    expect(confirmMock).not.toHaveBeenCalled()
    await waitFor(() =>
      expect(screen.getByRole('button', { name: '恢复到暂停' })).toBeInTheDocument(),
    )
    await waitFor(() => expect(screen.getByRole('button', { name: '恢复到暂停' })).toHaveFocus())
    expect(fetchMock).toHaveBeenNthCalledWith(6, '/api/targets/tg_archive/runtime/archive', {
      method: 'POST',
      headers: { Accept: 'application/json', 'Content-Type': 'application/json' },
      body: JSON.stringify({ preview_digest: 'tg-digest', confirm_shared_impact: false }),
      cache: 'no-store',
      credentials: 'include',
    })
  })

  it('keeps the archive confirmation visible and local error when archive fails on the detail page', async () => {
    const confirmMock = vi.spyOn(window, 'confirm').mockReturnValue(true)
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockJSONResponse({
          target_id: 'tg_archive_fail',
          name: 'Blog',
          target_type: 'service',
          host: 'blog.example.com',
          base_port: 443,
          execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
          run_status: '启用',
          labels: ['public'],
          note: '',
          current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
          current_active_incident_count: 0,
          last_success_at: '2026-04-24T09:00:00Z',
          last_failure_at: '2026-04-24T08:30:00Z',
          current_primary_issue_summary: '',
          created_at: '2026-04-20T00:00:00Z',
          updated_at: '2026-04-24T09:05:00Z',
        }),
      )
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse({ target_id: 'tg_archive_fail', latest_probe_observations: [] }))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse({ error: 'archive failed' }, 409))
    vi.stubGlobal('fetch', withEmptyLifecycleReview(fetchMock))

    render(
      <MemoryRouter initialEntries={['/targets/tg_archive_fail']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByText('Blog')).toBeInTheDocument())

    fireEvent.click(screen.getByRole('button', { name: '资料维护' }))
    fireEvent.click(screen.getByRole('button', { name: '退役' }))
    await waitFor(() => expect(screen.getByRole('button', { name: '确认退役' })).toBeEnabled())
    fireEvent.click(screen.getByRole('button', { name: '确认退役' }))

    expect(confirmMock).not.toHaveBeenCalled()
    await waitFor(() => expect(screen.getByText('archive failed')).toBeInTheDocument())
    expect(screen.getByRole('alertdialog', { name: '确认退役目标' })).toBeInTheDocument()
    expect(fetchMock).toHaveBeenNthCalledWith(6, '/api/targets/tg_archive_fail/runtime/archive', {
      method: 'POST',
      headers: { Accept: 'application/json', 'Content-Type': 'application/json' },
      body: JSON.stringify({ preview_digest: 'tg-digest', confirm_shared_impact: false }),
      cache: 'no-store',
      credentials: 'include',
    })
  })

  it('ignores a stale confirmed pause action after switching to a different target route', async () => {
    const pauseAction = deferredResponse()

    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(
          mockJSONResponse({
            target_id: 'tg_001',
            name: 'Blog',
            target_type: 'service',
            host: 'blog.example.com',
            base_port: 443,
            execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
            run_status: '启用',
            labels: ['public'],
            note: '',
            current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
            current_active_incident_count: 0,
            last_success_at: '2026-04-24T09:00:00Z',
            last_failure_at: '2026-04-24T08:30:00Z',
            current_primary_issue_summary: '',
            created_at: '2026-04-20T00:00:00Z',
            updated_at: '2026-04-24T09:05:00Z',
          }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(
          mockJSONResponse({
            target_id: 'tg_001',
            latest_probe_observations: [],
          }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockImplementationOnce(() => pauseAction.promise)
        .mockResolvedValueOnce(
          mockJSONResponse({
            target_id: 'tg_002',
            name: 'Cache',
            target_type: 'service',
            host: 'cache.example.com',
            execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
            run_status: '暂停',
            labels: ['infra'],
            note: '',
            current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
            current_active_incident_count: 0,
            last_success_at: '2026-04-24T10:00:00Z',
            last_failure_at: '2026-04-24T08:00:00Z',
            current_primary_issue_summary: '',
            created_at: '2026-04-20T00:00:00Z',
            updated_at: '2026-04-24T10:05:00Z',
          }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(
          mockJSONResponse({
            target_id: 'tg_002',
            latest_probe_observations: [],
          }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([])),
    )

    render(
      <MemoryRouter initialEntries={['/targets/tg_001']}>
        <TargetDetailTestHarness />
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByRole('heading', { name: 'Blog' })).toBeInTheDocument())

    fireEvent.click(screen.getByRole('button', { name: '暂停' }))
    fireEvent.click(screen.getByRole('button', { name: '确认暂停目标' }))
    fireEvent.click(screen.getByRole('button', { name: 'switch target' }))

    await waitFor(() => expect(screen.getByRole('heading', { name: 'Cache' })).toBeInTheDocument())

    pauseAction.resolve(mockJSONResponse({ error: 'pause failed' }, 409))

    await waitFor(() => expect(screen.getByRole('heading', { name: 'Cache' })).toBeInTheDocument())
    expect(screen.queryByText('pause failed')).not.toBeInTheDocument()
    expect(screen.queryByRole('alertdialog', { name: '确认暂停目标监控' })).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: '恢复' })).not.toHaveFocus()
    fireEvent.click(screen.getByRole('button', { name: '资料维护' }))
    expect(screen.getByRole('button', { name: '退役' })).not.toHaveFocus()
  })

  it('ignores a stale confirmed archive action after switching to a different target route', async () => {
    const archiveAction = deferredResponse()

    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(
          mockJSONResponse({
            target_id: 'tg_001',
            name: 'Blog',
            target_type: 'service',
            host: 'blog.example.com',
            base_port: 443,
            execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
            run_status: '启用',
            labels: ['public'],
            note: '',
            current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
            current_active_incident_count: 0,
            last_success_at: '2026-04-24T09:00:00Z',
            last_failure_at: '2026-04-24T08:30:00Z',
            current_primary_issue_summary: '',
            created_at: '2026-04-20T00:00:00Z',
            updated_at: '2026-04-24T09:05:00Z',
          }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(
          mockJSONResponse({
            target_id: 'tg_001',
            latest_probe_observations: [],
          }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockImplementationOnce(() => archiveAction.promise)
        .mockResolvedValueOnce(
          mockJSONResponse({
            target_id: 'tg_002',
            name: 'Cache',
            target_type: 'service',
            host: 'cache.example.com',
            execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
            run_status: '暂停',
            labels: ['infra'],
            note: '',
            current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
            current_active_incident_count: 0,
            last_success_at: '2026-04-24T10:00:00Z',
            last_failure_at: '2026-04-24T08:00:00Z',
            current_primary_issue_summary: '',
            created_at: '2026-04-20T00:00:00Z',
            updated_at: '2026-04-24T10:05:00Z',
          }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(
          mockJSONResponse({
            target_id: 'tg_002',
            latest_probe_observations: [],
          }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([])),
    )

    render(
      <MemoryRouter initialEntries={['/targets/tg_001']}>
        <TargetDetailTestHarness />
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByRole('heading', { name: 'Blog' })).toBeInTheDocument())

    fireEvent.click(screen.getByRole('button', { name: '资料维护' }))
    fireEvent.click(screen.getByRole('button', { name: '退役' }))
    fireEvent.click(screen.getByRole('button', { name: '确认退役' }))
    fireEvent.click(screen.getByRole('button', { name: 'switch target' }))

    await waitFor(() => expect(screen.getByRole('heading', { name: 'Cache' })).toBeInTheDocument())

    archiveAction.resolve(mockJSONResponse({ error: 'archive failed' }, 409))

    await waitFor(() => expect(screen.getByRole('heading', { name: 'Cache' })).toBeInTheDocument())
    expect(screen.queryByText('archive failed')).not.toBeInTheDocument()
    expect(screen.queryByRole('alertdialog', { name: '确认退役目标' })).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: '恢复' })).not.toHaveFocus()
    fireEvent.click(screen.getByRole('button', { name: '资料维护' }))
    expect(screen.getByRole('button', { name: '退役' })).not.toHaveFocus()
  })

  it('ignores a stale confirmed 探测项 delete after switching to a different target route', async () => {
    const deleteAction = deferredResponse()

    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(
          mockJSONResponse({
            target_id: 'tg_001',
            name: 'Blog',
            target_type: 'service',
            host: 'blog.example.com',
            base_port: 443,
            execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
            run_status: '启用',
            labels: [],
            note: '',
            current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
            current_active_incident_count: 0,
            current_primary_issue_summary: '',
            created_at: '2026-04-20T00:00:00Z',
            updated_at: '2026-04-24T09:05:00Z',
          }),
        )
        .mockResolvedValueOnce(
          mockJSONResponse([
            {
              probe_item_id: 'pb_001',
              target_id: 'tg_001',
              probe_kind: 'tcp',
              enabled: true,
              frequency_tier: '5m',
              timeout_seconds: 3,
              config: { port: 443 },
              created_at: '2026-04-21T00:00:00Z',
              updated_at: '2026-04-21T00:00:00Z',
            },
          ]),
        )
        .mockResolvedValueOnce(
          mockJSONResponse({ target_id: 'tg_001', latest_probe_observations: [] }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockImplementationOnce(() => deleteAction.promise)
        .mockResolvedValueOnce(
          mockJSONResponse({
            target_id: 'tg_002',
            name: 'Cache',
            target_type: 'service',
            host: 'cache.example.com',
            execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
            run_status: '暂停',
            labels: [],
            note: '',
            current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
            current_active_incident_count: 0,
            current_primary_issue_summary: '',
            created_at: '2026-04-20T00:00:00Z',
            updated_at: '2026-04-24T10:05:00Z',
          }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(
          mockJSONResponse({ target_id: 'tg_002', latest_probe_observations: [] }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([])),
    )

    render(
      <MemoryRouter initialEntries={['/targets/tg_001']}>
        <TargetDetailTestHarness />
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByText('TCP')).toBeInTheDocument())

    fireEvent.click(probeActionButton('删除'))
    fireEvent.click(screen.getByRole('button', { name: '确认删除探测项' }))
    fireEvent.click(screen.getByRole('button', { name: 'switch target' }))

    await waitFor(() => expect(screen.getByRole('heading', { name: 'Cache' })).toBeInTheDocument())

    deleteAction.resolve(mockJSONResponse({ error: 'delete failed' }, 503))

    await waitFor(() => expect(screen.getByRole('heading', { name: 'Cache' })).toBeInTheDocument())
    expect(screen.queryByText('delete failed')).not.toBeInTheDocument()
    expect(screen.queryByRole('alertdialog', { name: '确认删除探测项' })).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: '恢复' })).not.toHaveFocus()
    fireEvent.click(screen.getByRole('button', { name: '资料维护' }))
    expect(screen.getByRole('button', { name: '退役' })).not.toHaveFocus()
    expect(screen.getAllByRole('button', { name: '添加探测项' })[0]!).not.toHaveFocus()
  })

  it('ignores a stale runtime-action error after switching to a different target route', async () => {
    const runtimeAction = deferredResponse()

    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(
          mockJSONResponse({
            target_id: 'tg_001',
            name: 'Blog',
            target_type: 'service',
            host: 'blog.example.com',
            base_port: 443,
            execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
            run_status: '启用',
            labels: ['public'],
            note: '',
            current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
            current_active_incident_count: 0,
            last_success_at: '2026-04-24T09:00:00Z',
            last_failure_at: '2026-04-24T08:30:00Z',
            current_primary_issue_summary: '',
            created_at: '2026-04-20T00:00:00Z',
            updated_at: '2026-04-24T09:05:00Z',
          }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(
          mockJSONResponse({
            target_id: 'tg_001',
            latest_probe_observations: [],
          }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockImplementationOnce(() => runtimeAction.promise)
        .mockResolvedValueOnce(
          mockJSONResponse({
            target_id: 'tg_002',
            name: 'Cache',
            target_type: 'service',
            host: 'cache.example.com',
            execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
            run_status: '暂停',
            labels: ['infra'],
            note: '',
            current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
            current_active_incident_count: 0,
            last_success_at: '2026-04-24T10:00:00Z',
            last_failure_at: '2026-04-24T08:00:00Z',
            current_primary_issue_summary: '',
            created_at: '2026-04-20T00:00:00Z',
            updated_at: '2026-04-24T10:05:00Z',
          }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(
          mockJSONResponse({
            target_id: 'tg_002',
            latest_probe_observations: [],
          }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([])),
    )

    render(
      <MemoryRouter initialEntries={['/targets/tg_001']}>
        <TargetDetailTestHarness />
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Blog' })).toBeInTheDocument(),
    )

    fireEvent.click(screen.getByRole('button', { name: '进入维护' }))
    fireEvent.click(screen.getByRole('button', { name: 'switch target' }))

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Cache' })).toBeInTheDocument(),
    )
    expect(screen.getByRole('button', { name: '恢复' })).toBeEnabled()

    runtimeAction.resolve(mockJSONResponse({ error: 'runtime action failed' }, 409))

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Cache' })).toBeInTheDocument(),
    )
    expect(screen.queryByText('runtime action failed')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: '恢复' })).toBeEnabled()
  })



  it('renders empty note copy with the 备注 label in target detail metadata', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(
          mockJSONResponse({
            target_id: 'tg_001',
            name: 'Blog',
            target_type: 'service',
            host: 'blog.example.com',
            base_port: 443,
            execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
            run_status: '启用',
            labels: ['公开'],
            note: '   ',
            current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
            current_active_incident_count: 0,
            last_success_at: '2026-04-24T09:00:00Z',
            last_failure_at: '2026-04-24T08:30:00Z',
            current_primary_issue_summary: '',
            created_at: '2026-04-20T00:00:00Z',
            updated_at: '2026-04-24T09:05:00Z',
          }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(
          mockJSONResponse({
            target_id: 'tg_001',
            latest_probe_observations: [],
          }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([])),
    )

    render(
      <MemoryRouter initialEntries={['/targets/tg_001']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('button', { name: '资料维护' })).toBeInTheDocument(),
    )

    fireEvent.click(screen.getByRole('button', { name: '资料维护' }))

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: '标签与备注' })).toBeInTheDocument(),
    )

    expect(screen.getByText('备注：暂无备注')).toBeInTheDocument()
  })

  it('edits target labels, group, and note from the detail page', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockJSONResponse({
          target_id: 'tg_001',
          name: 'Blog',
          target_type: 'service',
          host: 'blog.example.com',
          base_port: 443,
          execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
          run_status: '启用',
          group: 'prod',
          labels: ['公开'],
          note: '现网入口',
          current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
          current_active_incident_count: 0,
          last_success_at: '2026-04-24T09:00:00Z',
          last_failure_at: '2026-04-24T08:30:00Z',
          current_primary_issue_summary: '',
          created_at: '2026-04-20T00:00:00Z',
          updated_at: '2026-04-24T09:05:00Z',
        }),
      )
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(
        mockJSONResponse({
          target_id: 'tg_001',
          latest_probe_observations: [],
        }),
      )
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(
        mockJSONResponse({
          target_id: 'tg_001',
          name: 'Blog',
          target_type: 'service',
          host: 'blog.example.com',
          base_port: 443,
          execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
          run_status: '启用',
          group: 'core',
          labels: ['alpha', 'beta'],
          note: '新的备注',
          current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
          current_active_incident_count: 0,
          last_success_at: '2026-04-24T09:00:00Z',
          last_failure_at: '2026-04-24T08:30:00Z',
          current_primary_issue_summary: '',
          created_at: '2026-04-20T00:00:00Z',
          updated_at: '2026-04-24T09:30:00Z',
        }),
      )
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/targets/tg_001']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByRole('heading', { name: 'Blog' })).toBeInTheDocument())

    fireEvent.click(screen.getByRole('button', { name: '资料维护' }))

    expect(screen.getByRole('heading', { name: '标签与备注' })).toBeInTheDocument()
    expect(screen.getByText('Group：prod')).toBeInTheDocument()
    expect(screen.getByText('公开')).toBeInTheDocument()
    expect(screen.getByText('备注：现网入口')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: '编辑标签与备注' }))
    fireEvent.change(screen.getByLabelText('Group'), {
      target: { value: ' core ' },
    })
    fireEvent.change(screen.getByLabelText('标签'), {
      target: { value: 'alpha, beta' },
    })
    fireEvent.change(screen.getByLabelText('备注'), {
      target: { value: '  新的备注  ' },
    })
    fireEvent.click(screen.getByRole('button', { name: '保存标签与备注' }))

    await waitFor(() => expect(screen.getByText('Group：core')).toBeInTheDocument())
    expect(screen.getByText('alpha · beta')).toBeInTheDocument()
    expect(screen.getByText('备注：新的备注')).toBeInTheDocument()
    expect(fetchMock).toHaveBeenNthCalledWith(6, '/api/targets/tg_001', {
      method: 'PATCH',
      headers: {
        Accept: 'application/json',
        'Content-Type': 'application/json',
        'If-Match': '"2026-04-24T09:05:00Z"',
      },
      cache: 'no-store',
      credentials: 'include',
      body: JSON.stringify({
        group: 'core',
        labels: ['alpha', 'beta'],
        note: '新的备注',
      }),
    })
  })

  it('shows a metadata error when target detail label or note update fails', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockJSONResponse({
          target_id: 'tg_001',
          name: 'Blog',
          target_type: 'service',
          host: 'blog.example.com',
          base_port: 443,
          execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
          run_status: '启用',
          labels: ['公开'],
          note: '现网入口',
          current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
          current_active_incident_count: 0,
          last_success_at: '2026-04-24T09:00:00Z',
          last_failure_at: '2026-04-24T08:30:00Z',
          current_primary_issue_summary: '',
          created_at: '2026-04-20T00:00:00Z',
          updated_at: '2026-04-24T09:05:00Z',
        }),
      )
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(
        mockJSONResponse({
          target_id: 'tg_001',
          latest_probe_observations: [],
        }),
      )
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse({ error: 'save failed' }, 409))
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/targets/tg_001']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByRole('button', { name: '资料维护' })).toBeInTheDocument())

    fireEvent.click(screen.getByRole('button', { name: '资料维护' }))
    await waitFor(() => expect(screen.getByRole('button', { name: '编辑标签与备注' })).toBeInTheDocument())

    fireEvent.click(screen.getByRole('button', { name: '编辑标签与备注' }))
    fireEvent.change(screen.getByLabelText('标签'), {
      target: { value: 'alpha, beta' },
    })
    fireEvent.click(screen.getByRole('button', { name: '保存标签与备注' }))

    await waitFor(() =>
      expect(screen.getByRole('alert')).toHaveTextContent('save failed'),
    )
    expect(screen.getByDisplayValue('alpha, beta')).toBeInTheDocument()
  })

  it('ignores a stale metadata save response after switching to a different target route', async () => {
    const metadataAction = deferredResponse()
    const targetTwoResponse = deferredResponse()

    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(
          mockJSONResponse({
            target_id: 'tg_001',
            name: 'Blog',
            target_type: 'service',
            host: 'blog.example.com',
            base_port: 443,
            execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
            run_status: '启用',
            labels: ['公开'],
            note: '现网入口',
            current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
            current_active_incident_count: 0,
            last_success_at: '2026-04-24T09:00:00Z',
            last_failure_at: '2026-04-24T08:30:00Z',
            current_primary_issue_summary: '',
            created_at: '2026-04-20T00:00:00Z',
            updated_at: '2026-04-24T09:05:00Z',
          }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(
          mockJSONResponse({ target_id: 'tg_001', latest_probe_observations: [] }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockImplementationOnce(() => metadataAction.promise)
        .mockImplementationOnce(() => targetTwoResponse.promise)
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(
          mockJSONResponse({ target_id: 'tg_002', latest_probe_observations: [] }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([])),
    )

    render(
      <MemoryRouter initialEntries={['/targets/tg_001']}>
        <TargetDetailTestHarness />
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByRole('button', { name: '资料维护' })).toBeInTheDocument())

    fireEvent.click(screen.getByRole('button', { name: '资料维护' }))
    await waitFor(() => expect(screen.getByRole('button', { name: '编辑标签与备注' })).toBeInTheDocument())

    fireEvent.click(screen.getByRole('button', { name: '编辑标签与备注' }))
    fireEvent.change(screen.getByLabelText('标签'), {
      target: { value: 'alpha, beta' },
    })
    fireEvent.change(screen.getByLabelText('备注'), {
      target: { value: '新的备注' },
    })
    fireEvent.click(screen.getByRole('button', { name: '保存标签与备注' }))
    fireEvent.click(screen.getByRole('button', { name: 'switch target' }))

    metadataAction.resolve(
      mockJSONResponse({
        target_id: 'tg_001',
        name: 'Blog',
        target_type: 'service',
        host: 'blog.example.com',
        base_port: 443,
        execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
        run_status: '启用',
        labels: ['alpha', 'beta'],
        note: '新的备注',
        current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
        current_active_incident_count: 0,
        last_success_at: '2026-04-24T09:00:00Z',
        last_failure_at: '2026-04-24T08:30:00Z',
        current_primary_issue_summary: '',
        created_at: '2026-04-20T00:00:00Z',
        updated_at: '2026-04-24T09:30:00Z',
      }),
    )

    targetTwoResponse.resolve(
      mockJSONResponse({
        target_id: 'tg_002',
        name: 'Cache',
        target_type: 'service',
        host: 'cache.example.com',
        execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
        run_status: '暂停',
        labels: ['内部'],
        note: '缓存入口',
        current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
        current_active_incident_count: 0,
        current_primary_issue_summary: '',
        created_at: '2026-04-20T00:00:00Z',
        updated_at: '2026-04-24T10:05:00Z',
      }),
    )

    await waitFor(() => expect(screen.getByRole('heading', { name: 'Cache' })).toBeInTheDocument())
    expect(screen.queryByText('备注：新的备注')).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '资料维护' }))
    expect(screen.getByText('备注：缓存入口')).toBeInTheDocument()
  })

  it('preserves a successful metadata save across an unrelated target refresh', async () => {
    const metadataAction = deferredResponse()
    const runtimeAction = deferredResponse()
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockJSONResponse({
          target_id: 'tg_001',
          name: 'Blog',
          target_type: 'service',
          host: 'blog.example.com',
          base_port: 443,
          execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
          run_status: '启用',
          labels: ['公开'],
          note: '现网入口',
          current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
          current_active_incident_count: 0,
          last_success_at: '2026-04-24T09:00:00Z',
          last_failure_at: '2026-04-24T08:30:00Z',
          current_primary_issue_summary: '',
          created_at: '2026-04-20T00:00:00Z',
          updated_at: '2026-04-24T09:05:00Z',
        }),
      )
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(
        mockJSONResponse({
          target_id: 'tg_001',
          latest_probe_observations: [],
        }),
      )
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockImplementationOnce(() => metadataAction.promise)
      .mockImplementationOnce(() => runtimeAction.promise)
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/targets/tg_001']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByRole('button', { name: '资料维护' })).toBeInTheDocument())

    fireEvent.click(screen.getByRole('button', { name: '资料维护' }))
    await waitFor(() => expect(screen.getByRole('button', { name: '编辑标签与备注' })).toBeInTheDocument())

    fireEvent.click(screen.getByRole('button', { name: '编辑标签与备注' }))
    fireEvent.change(screen.getByLabelText('标签'), {
      target: { value: 'alpha, beta' },
    })
    fireEvent.change(screen.getByLabelText('备注'), {
      target: { value: '新的备注' },
    })
    fireEvent.click(screen.getByRole('button', { name: '保存标签与备注' }))

    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(6))

    fireEvent.click(screen.getByRole('button', { name: '进入维护' }))
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(7))

    runtimeAction.resolve(
      mockJSONResponse({
        target_id: 'tg_001',
        name: 'Blog',
        target_type: 'service',
        host: 'blog.example.com',
        base_port: 443,
        execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
        run_status: '维护中',
        labels: ['公开'],
        note: '现网入口',
        current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
        current_active_incident_count: 0,
        last_success_at: '2026-04-24T09:00:00Z',
        last_failure_at: '2026-04-24T08:30:00Z',
        current_primary_issue_summary: '',
        created_at: '2026-04-20T00:00:00Z',
        updated_at: '2026-04-24T09:10:00Z',
      }),
    )

    await waitFor(() => expect(screen.getAllByText('维护中').length).toBeGreaterThan(0))

    metadataAction.resolve(
      mockJSONResponse({
        target_id: 'tg_001',
        name: 'Blog',
        target_type: 'service',
        host: 'blog.example.com',
        base_port: 443,
        execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
        run_status: '启用',
        labels: ['alpha', 'beta'],
        note: '新的备注',
        current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
        current_active_incident_count: 0,
        last_success_at: '2026-04-24T09:00:00Z',
        last_failure_at: '2026-04-24T08:30:00Z',
        current_primary_issue_summary: '',
        created_at: '2026-04-20T00:00:00Z',
        updated_at: '2026-04-24T09:12:00Z',
      }),
    )

    await waitFor(() => expect(screen.getByText('alpha · beta')).toBeInTheDocument())
    expect(screen.getByText('备注：新的备注')).toBeInTheDocument()
    expect(screen.getAllByText('维护中').length).toBeGreaterThan(0)
    expect(screen.queryByText('备注：现网入口')).not.toBeInTheDocument()
  })

  it('preserves saved metadata when a later runtime response returns stale labels and note', async () => {
    const metadataAction = deferredResponse()
    const runtimeAction = deferredResponse()
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockJSONResponse({
          target_id: 'tg_001',
          name: 'Blog',
          target_type: 'service',
          host: 'blog.example.com',
          base_port: 443,
          execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
          run_status: '启用',
          labels: ['公开'],
          note: '现网入口',
          current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
          current_active_incident_count: 0,
          last_success_at: '2026-04-24T09:00:00Z',
          last_failure_at: '2026-04-24T08:30:00Z',
          current_primary_issue_summary: '',
          created_at: '2026-04-20T00:00:00Z',
          updated_at: '2026-04-24T09:05:00Z',
        }),
      )
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(
        mockJSONResponse({
          target_id: 'tg_001',
          latest_probe_observations: [],
        }),
      )
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockImplementationOnce(() => metadataAction.promise)
      .mockImplementationOnce(() => runtimeAction.promise)
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/targets/tg_001']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByRole('button', { name: '资料维护' })).toBeInTheDocument())

    fireEvent.click(screen.getByRole('button', { name: '资料维护' }))
    await waitFor(() => expect(screen.getByRole('button', { name: '编辑标签与备注' })).toBeInTheDocument())

    fireEvent.click(screen.getByRole('button', { name: '编辑标签与备注' }))
    fireEvent.change(screen.getByLabelText('标签'), {
      target: { value: 'alpha, beta' },
    })
    fireEvent.change(screen.getByLabelText('备注'), {
      target: { value: '新的备注' },
    })
    fireEvent.click(screen.getByRole('button', { name: '保存标签与备注' }))

    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(6))

    fireEvent.click(screen.getByRole('button', { name: '进入维护' }))
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(7))

    metadataAction.resolve(
      mockJSONResponse({
        target_id: 'tg_001',
        name: 'Blog',
        target_type: 'service',
        host: 'blog.example.com',
        base_port: 443,
        execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
        run_status: '启用',
        labels: ['alpha', 'beta'],
        note: '新的备注',
        current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
        current_active_incident_count: 0,
        last_success_at: '2026-04-24T09:00:00Z',
        last_failure_at: '2026-04-24T08:30:00Z',
        current_primary_issue_summary: '',
        created_at: '2026-04-20T00:00:00Z',
        updated_at: '2026-04-24T09:12:00Z',
      }),
    )

    await waitFor(() => expect(screen.getByText('alpha · beta')).toBeInTheDocument())
    expect(screen.getByText('备注：新的备注')).toBeInTheDocument()

    runtimeAction.resolve(
      mockJSONResponse({
        target_id: 'tg_001',
        name: 'Blog',
        target_type: 'service',
        host: 'blog.example.com',
        base_port: 443,
        execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
        run_status: '维护中',
        labels: ['公开'],
        note: '现网入口',
        current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
        current_active_incident_count: 0,
        last_success_at: '2026-04-24T09:00:00Z',
        last_failure_at: '2026-04-24T08:30:00Z',
        current_primary_issue_summary: '',
        created_at: '2026-04-20T00:00:00Z',
        updated_at: '2026-04-24T09:15:00Z',
      }),
    )

    await waitFor(() => expect(screen.getAllByText('维护中').length).toBeGreaterThan(0))
    expect(screen.getByText('alpha · beta')).toBeInTheDocument()
    expect(screen.queryByText('备注：现网入口')).not.toBeInTheDocument()
  })

  it('does not render the danger zone when current_active_incident_count is 0', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(
          mockJSONResponse({
            target_id: 'tg_dz_no',
            name: 'No Issues',
            target_type: 'service',
            host: 'no-issues.example.com',
            execution_monitoring_instance_labels: ['edge'],
            enabled_probe_count: 0,
            matching_executor_count: 2,
            run_status: '启用',
            labels: [],
            note: '',
            current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
            current_active_incident_count: 0,
            current_primary_issue_summary: '',
            created_at: '2026-04-20T00:00:00Z',
            updated_at: '2026-04-24T09:05:00Z',
          }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(
          mockJSONResponse({ target_id: 'tg_dz_no', latest_probe_observations: [] }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([])),
    )

    render(
      <MemoryRouter initialEntries={['/targets/tg_dz_no']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'No Issues' })).toBeInTheDocument(),
    )

    expect(screen.getByRole('banner', { name: '目标身份与操作' })).not.toHaveTextContent('正常')
    expect(screen.queryByText('未发现活跃异常')).not.toBeInTheDocument()
    expect(document.querySelector('.watchtower-danger')).not.toBeInTheDocument()
    expect(screen.getByText('未配置启用探测项')).toBeInTheDocument()
    expect(screen.getByText('启用探测项')).toBeInTheDocument()
    expect(screen.getByText('可接收实例')).toBeInTheDocument()
    expect(screen.queryByText('缺少执行监控实例标签')).not.toBeInTheDocument()
    expect(screen.queryByText('覆盖缺口')).not.toBeInTheDocument()
  })

  it('renders the danger zone with summary and status badge when active incidents exist', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(
          mockJSONResponse({
            target_id: 'tg_dz_yes',
            name: 'Has Issues',
            target_type: 'service',
            host: 'has-issues.example.com',
            execution_monitoring_instance_labels: [],
          enabled_probe_count: 1,
          matching_executor_count: 1,
            run_status: '启用',
            labels: [],
            note: '',
            current_health_status: '告警',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
            current_active_incident_count: 3,
            current_primary_issue_summary: 'HTTP 探测持续失败',
            created_at: '2026-04-20T00:00:00Z',
            updated_at: '2026-04-24T09:05:00Z',
          }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(
          mockJSONResponse({ target_id: 'tg_dz_yes', latest_probe_observations: [] }),
        )
        .mockResolvedValueOnce(
          mockJSONResponse([
            {
              incident_id: 'inc_dz',
              incident_class: 'target_probe_failure',
              object_type: 'target',
              object_id: 'tg_dz_yes',
              severity: '告警',
              started_at: '2026-04-24T08:00:00Z',
              last_evaluated_at: '2026-04-24T09:00:00Z',
              source_summary: 'HTTP 探测持续失败',
            },
          ]),
        )
        .mockResolvedValue(mockJSONResponse([])),
    )

    render(
      <MemoryRouter initialEntries={['/targets/tg_dz_yes']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Has Issues' })).toBeInTheDocument(),
    )

    const notice = document.querySelector('.observability-notice')
    expect(notice).toBeInTheDocument()
    expect(notice).toHaveTextContent('HTTP 探测持续失败')
    expect(notice).toHaveTextContent('活跃')
    expect(notice).toHaveTextContent('3')
    expect(notice).toHaveTextContent('告警')
    expect(document.querySelector('.watchtower-danger')).toBeNull()
    fireEvent.click(within(notice as HTMLElement).getByRole('button', { name: '查看事件' }))
    const history = await screen.findByRole('dialog', { name: '目标历史抽屉' })
    expect(within(history).getByRole('tab', { name: '历史异常' })).toHaveAttribute('aria-selected', 'true')
  })

  it('keeps 探测项 evidence default-visible while secondary details stay collapsed', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(
          mockJSONResponse({
            target_id: 'tg_collapsed',
            name: 'Collapsed Target',
            target_type: 'service',
            host: 'collapsed.example.com',
            execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
            run_status: '启用',
            labels: ['test'],
            note: '',
            current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
            current_active_incident_count: 0,
            current_primary_issue_summary: '',
            created_at: '2026-04-20T00:00:00Z',
            updated_at: '2026-04-24T09:05:00Z',
          }),
        )
        .mockResolvedValueOnce(
          mockJSONResponse([
            {
              probe_item_id: 'pb_collapsed',
              target_id: 'tg_collapsed',
              probe_kind: 'tcp',
              enabled: true,
              frequency_tier: '5m',
              timeout_seconds: 3,
              config: { port: 443 },
              created_at: '2026-04-20T00:00:00Z',
              updated_at: '2026-04-24T09:05:00Z',
            },
          ]),
        )
        .mockResolvedValueOnce(
          mockJSONResponse({
            target_id: 'tg_collapsed',
            latest_probe_observations: [
              {
                monitoring_instance_id: 'mi_col',
                target_id: 'tg_collapsed',
                probe_item_id: 'pb_collapsed',
                probe_kind: 'tcp',
                observed_at: '2026-04-24T09:05:00Z',
                received_at: '2026-04-24T09:05:01Z',
                agent_version: 'dev',
                fingerprint: 'fp-col',
                result_kind: 'success',
                latency_ms: 10,
                http_status: null,
                tls_expiry_days: null,
                maintenance_context: false,
                is_backfilled: false,
                sync_batch_id: 'sync-col',
              },
            ],
          }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([])),
    )

    render(
      <MemoryRouter initialEntries={['/targets/tg_collapsed']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Collapsed Target' })).toBeInTheDocument(),
    )

    const probeSection = screen.getByRole('heading', { name: '探测项' }).closest('section')
    expect(probeSection).toHaveClass('monitoring-detail-section')
    expect(probeSection).not.toHaveClass('watchtower-secondary')
    expect(within(probeSection as HTMLElement).getByText('TCP')).toBeInTheDocument()
    expect(within(probeSection as HTMLElement).getByText('10 ms')).toBeInTheDocument()
    expect(within(probeSection as HTMLElement).getByText('成功')).toBeInTheDocument()

    expect(screen.getByRole('button', { name: '资料维护' })).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: '标签、备注与生命周期' })).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: '资料维护' }))
    expect(screen.getByRole('heading', { name: '标签、备注与生命周期' })).toBeInTheDocument()

    const secondaryDetails = document.querySelectorAll('details.watchtower-secondary')
    expect(secondaryDetails.length).toBeGreaterThanOrEqual(1)

    for (const details of secondaryDetails) {
      expect(details).toHaveAttribute('open')
    }
  })

  // ── Time window Tabs ──

  it('refetches only runtime facts when the time window changes', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockJSONResponse({
          target_id: 'tg_001',
          name: 'Blog',
          target_type: 'service',
          host: 'blog.example.com',
          base_port: 443,
          execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
          run_status: '启用',
          labels: ['公开'],
          note: '',
          current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
          current_active_incident_count: 0,
          last_success_at: '2026-04-24T09:00:00Z',
          last_failure_at: null,
          current_primary_issue_summary: '',
          created_at: '2026-04-20T00:00:00Z',
          updated_at: '2026-04-24T09:05:00Z',
        }),
      )
      .mockResolvedValueOnce(
        mockJSONResponse([
          {
            probe_item_id: 'pb_7d',
            target_id: 'tg_001',
            probe_kind: 'http',
            enabled: true,
            frequency_tier: '1m',
            timeout_seconds: 5,
            config: { path: '/healthz', method: 'GET' },
            created_at: '2026-04-20T00:00:00Z',
            updated_at: '2026-04-24T09:05:00Z',
          },
        ]),
      )
      .mockResolvedValueOnce(
        mockJSONResponse({
          target_id: 'tg_001',
          latest_probe_observations: [],
        }),
      )
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(
        mockJSONResponse({
          target_id: 'tg_001',
          latest_probe_observations: [],
          recent_probe_observations: [
            {
              monitoring_instance_id: 'mi_7d',
              target_id: 'tg_001',
              probe_item_id: 'pb_7d',
              probe_kind: 'http',
              observed_at: '2026-04-24T10:05:00Z',
              received_at: '2026-04-24T10:05:01Z',
              agent_version: 'dev',
              fingerprint: 'fp-7d',
              result_kind: 'success',
              latency_ms: 95,
              http_status: 200,
              tls_expiry_days: null,
              maintenance_context: false,
              is_backfilled: false,
              sync_batch_id: 'sync-7d',
            },
          ],
        }),
      )
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/targets/tg_001']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Blog' })).toBeInTheDocument(),
    )

    const windowGroup = screen.getByRole('group', { name: '目标观测时间窗口' })
    expect(windowGroup).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '24h' })).toHaveAttribute('aria-pressed', 'true')
    expect(screen.getByRole('button', { name: '7d' })).toHaveAttribute('aria-pressed', 'false')
    expect(screen.getByRole('button', { name: '30d' })).toHaveAttribute('aria-pressed', 'false')
    expect(fetchMock).toHaveBeenCalledTimes(5)

    fireEvent.click(screen.getByRole('button', { name: '7d' }))

    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(6))
    expect(fetchMock).toHaveBeenLastCalledWith('/api/targets/tg_001/runtime-facts?window=7d', {
      headers: { Accept: 'application/json' },
      cache: 'no-store',
      credentials: 'include',
    })
    await waitFor(() => expect(screen.getByRole('button', { name: '7d' })).toHaveAttribute('aria-pressed', 'true'))
    await waitFor(() => expect(screen.getAllByText('95 ms').length).toBeGreaterThan(0))
    expect(screen.getByRole('button', { name: '7d' })).toHaveAttribute('aria-pressed', 'true')
    expect(screen.queryByText('近 7d 暂无可用延迟样本')).not.toBeInTheDocument()
  })

  it('uses loaded events in the history drawer and lazy-loads incidents only on the incidents tab', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockJSONResponse({
          target_id: 'tg_001',
          name: 'Blog',
          target_type: 'service',
          host: 'blog.example.com',
          base_port: 443,
          execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
          run_status: '启用',
          labels: ['公开'],
          note: '',
          current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
          current_active_incident_count: 0,
          last_success_at: '2026-04-24T09:00:00Z',
          last_failure_at: null,
          current_primary_issue_summary: '',
          created_at: '2026-04-20T00:00:00Z',
          updated_at: '2026-04-24T09:05:00Z',
        }),
      )
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(
        mockJSONResponse({
          target_id: 'tg_001',
          latest_probe_observations: [],
        }),
      )
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(
        mockJSONResponse([
          {
            event_id: 'evt_loaded',
            incident_id: 'inc_loaded',
            incident_class: 'target_probe_failure',
            object_type: 'target',
            object_id: 'tg_001',
            event_type: 'incident_started',
            severity: '告警',
            summary: '已加载事件直接进入历史抽屉',
            created_at: '2026-04-24T09:10:00Z',
          },
        ]),
      )
      .mockResolvedValueOnce(
        mockJSONResponse([
          {
            incident_id: 'inc_history',
            incident_class: 'target_probe_failure',
            object_type: 'target',
            object_id: 'tg_001',
            severity: '告警',
            started_at: '2026-04-23T08:00:00Z',
            last_evaluated_at: '2026-04-24T09:00:00Z',
            source_summary: '历史异常首次切换后加载',
          },
        ]),
      )
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/targets/tg_001']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Blog' })).toBeInTheDocument(),
    )
    expect(fetchMock).toHaveBeenCalledTimes(5)

    const firstHistoryButton = screen.getAllByRole('button', { name: '查看历史' })[0]
    if (!firstHistoryButton) throw new Error('target detail must expose history')
    fireEvent.click(firstHistoryButton)

    const drawer = await screen.findByRole('dialog', { name: '目标历史抽屉' })
    const historyTabs = within(drawer).getByRole('tablist', { name: '目标历史类型' })
    const activeHistoryTab = within(historyTabs).getByRole('tab', { selected: true })
    const historyPanel = within(drawer).getByRole('tabpanel')
    expect(activeHistoryTab).toHaveAttribute('aria-controls', historyPanel.id)
    expect(historyPanel).toHaveAttribute('aria-labelledby', activeHistoryTab.id)
    expect(within(drawer).getByText('已加载事件直接进入历史抽屉')).toBeInTheDocument()
    expect(fetchMock).toHaveBeenCalledTimes(5)

    fireEvent.click(within(drawer).getByRole('tab', { name: '历史异常' }))

    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(6))
    expect(fetchMock).toHaveBeenLastCalledWith(
      '/api/incidents?object_type=target&object_id=tg_001&include_resolved=true',
      {
        headers: { Accept: 'application/json' },
        cache: 'no-store',
        credentials: 'include',
      },
    )
    expect(await within(drawer).findByText('历史异常首次切换后加载')).toBeInTheDocument()

    fireEvent.click(within(drawer).getByRole('tab', { name: '事件时间线' }))
    fireEvent.click(within(drawer).getByRole('tab', { name: '历史异常' }))

    expect(fetchMock).toHaveBeenCalledTimes(6)
  })

  it('requires shared-impact review and confirmation before resuming a paused shared target', async () => {
    const targetData = {
      target_id: 'tg_shared_resume',
      name: 'Shared Blog',
      target_type: 'service',
      host: 'blog.example.com',
      base_port: 443,
      execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
      run_status: '暂停',
      labels: ['public'],
      note: '',
      current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
      current_active_incident_count: 0,
      last_success_at: '2026-04-24T09:00:00Z',
      last_failure_at: '2026-04-24T08:30:00Z',
      current_primary_issue_summary: '',
      created_at: '2026-04-20T00:00:00Z',
      updated_at: '2026-04-24T09:20:00Z',
    }
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(mockJSONResponse(targetData))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse({ target_id: 'tg_shared_resume', latest_probe_observations: [] }))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse({ error: 'shared impact confirmation required', code: 'shared_impact_confirmation_required' }, 409))
      .mockResolvedValueOnce(mockJSONResponse({ ...targetData, run_status: '启用' }))
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === 'string' ? input : 'url' in input ? input.url : String(input)
      if (url.includes('/lifecycle-review')) {
        return mockJSONResponse({
          dependency_impacts: [
            {
              object_type: 'target',
              object_id: 'tg_shared_resume',
              vps_id: 'vps_001',
              vps_lifecycle_status: 'active',
              relation_type: 'service',
              relation_id: 'svc_001',
              relation_status: 'active',
              classification: 'current',
            },
            {
              object_type: 'target',
              object_id: 'tg_shared_resume',
              vps_id: 'vps_002',
              vps_lifecycle_status: 'active',
              relation_type: 'service',
              relation_id: 'svc_002',
              relation_status: 'active',
              classification: 'current',
            },
          ],
          preview_digest: 'shared-resume-digest-01',
        })
      }
      return fetchMock(input, init)
    }))

    render(
      <MemoryRouter initialEntries={['/targets/tg_shared_resume']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Shared Blog' })).toBeInTheDocument(),
    )

    fireEvent.click(screen.getByRole('button', { name: '恢复' }))

    // Confirmation dialog with shared impact check must appear
    const dialog = await screen.findByRole('alertdialog', { name: '确认恢复目标监控' })
    expect(dialog).toBeInTheDocument()
    expect(await screen.findByText('共享影响摘要 shared-resume-digest-01')).toBeInTheDocument()
    const checkbox = screen.getByRole('checkbox')
    const confirmBtn = screen.getByRole('button', { name: '确认恢复目标' })
    expect(checkbox).not.toBeChecked()
    expect(confirmBtn).toBeDisabled()

    fireEvent.click(checkbox)
    expect(confirmBtn).toBeEnabled()
    fireEvent.click(confirmBtn)

    await waitFor(() => {
      expect(fetchMock).toHaveBeenCalledWith(
        '/api/targets/tg_shared_resume/runtime/resume',
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify({
            preview_digest: 'shared-resume-digest-01',
            confirm_shared_impact: true,
          }),
        }),
      )
    })
  })

  it('requires shared-impact review and confirmation before restoring an archived shared target', async () => {
    const targetData = {
      target_id: 'tg_shared_restore',
      name: 'Archived Shared Service',
      target_type: 'service',
      host: 'archived.example.com',
      base_port: 443,
      execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
      lifecycle_status: 'retired', run_status: '暂停',
      labels: ['legacy'],
      note: '',
      current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
      current_active_incident_count: 0,
      last_success_at: '2026-04-24T09:00:00Z',
      last_failure_at: '2026-04-24T08:30:00Z',
      current_primary_issue_summary: '',
      created_at: '2026-04-20T00:00:00Z',
      updated_at: '2026-04-24T09:20:00Z',
    }
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(mockJSONResponse(targetData))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse({ target_id: 'tg_shared_restore', latest_probe_observations: [] }))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse({ error: 'shared impact confirmation required', code: 'shared_impact_confirmation_required' }, 409))
      .mockResolvedValueOnce(mockJSONResponse({ ...targetData, run_status: '暂停' }))
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === 'string' ? input : 'url' in input ? input.url : String(input)
      if (url.includes('/lifecycle-review')) {
        return mockJSONResponse({
          dependency_impacts: [
            {
              object_type: 'target',
              object_id: 'tg_shared_restore',
              vps_id: 'vps_001',
              vps_lifecycle_status: 'active',
              relation_type: 'service',
              relation_id: 'svc_001',
              relation_status: 'active',
              classification: 'current',
            },
            {
              object_type: 'target',
              object_id: 'tg_shared_restore',
              vps_id: 'vps_002',
              vps_lifecycle_status: 'active',
              relation_type: 'service',
              relation_id: 'svc_002',
              relation_status: 'active',
              classification: 'current',
            },
          ],
          preview_digest: 'shared-restore-digest-01',
        })
      }
      return fetchMock(input, init)
    }))
    render(
      <MemoryRouter initialEntries={['/targets/tg_shared_restore']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Archived Shared Service' })).toBeInTheDocument(),
    )

    fireEvent.click(screen.getByRole('button', { name: '资料维护' }))
    fireEvent.click(screen.getByRole('button', { name: '恢复到暂停' }))

    // Confirmation dialog with shared impact check must appear
    const dialog = await screen.findByRole('alertdialog', { name: '确认恢复已退役目标' })
    expect(dialog).toBeInTheDocument()
    expect(await screen.findByText('共享影响摘要 shared-restore-digest-01')).toBeInTheDocument()
    const checkbox = screen.getByRole('checkbox')
    const confirmBtn = screen.getByRole('button', { name: '确认恢复到暂停' })
    expect(confirmBtn).toBeDisabled()

    fireEvent.click(checkbox)
    expect(confirmBtn).toBeEnabled()
    fireEvent.click(confirmBtn)

    await waitFor(() => {
      expect(fetchMock).toHaveBeenCalledWith(
        '/api/targets/tg_shared_restore/runtime/restore-to-paused',
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify({
            preview_digest: 'shared-restore-digest-01',
            confirm_shared_impact: true,
          }),
        }),
      )
    })
  })

  it('sends the loaded preview digest when pausing a single-parent target', async () => {
    const targetData = {
      target_id: 'tg_single_pause',
      name: 'Solo Blog',
      target_type: 'service',
      host: 'solo.example.com',
      base_port: 443,
      execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
      run_status: '启用',
      labels: ['public'],
      note: '',
      current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
      current_active_incident_count: 0,
      last_success_at: '2026-04-24T09:00:00Z',
      last_failure_at: '2026-04-24T08:30:00Z',
      current_primary_issue_summary: '',
      created_at: '2026-04-20T00:00:00Z',
      updated_at: '2026-04-24T09:05:00Z',
    }
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(mockJSONResponse(targetData))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse({ target_id: 'tg_single_pause', latest_probe_observations: [] }))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse({ ...targetData, run_status: '暂停' }))
    let finishReview: (response: Response) => void = () => {}
    const review = new Promise<Response>((resolve) => {
      finishReview = resolve
    })
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === 'string' ? input : 'url' in input ? input.url : String(input)
      if (url.includes('/lifecycle-review')) return review
      return fetchMock(input, init)
    }))

    render(
      <MemoryRouter initialEntries={['/targets/tg_single_pause']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByRole('heading', { name: 'Solo Blog' })).toBeInTheDocument())
    fireEvent.click(screen.getByRole('button', { name: '暂停' }))

    const confirm = screen.getByRole('button', { name: '确认暂停目标' })
    expect(confirm).toBeDisabled()
    expect(screen.queryByRole('checkbox')).not.toBeInTheDocument()
    finishReview(mockJSONResponse({
      dependency_impacts: [{
        object_type: 'target',
        object_id: 'tg_single_pause',
        vps_id: 'vps_001',
        vps_lifecycle_status: 'active',
        relation_type: 'service',
        relation_id: 'svc_001',
        relation_status: 'active',
        classification: 'current',
      }],
      preview_digest: 'single-parent-digest',
    }))
    await waitFor(() => expect(confirm).toBeEnabled())
    expect(screen.queryByRole('checkbox')).not.toBeInTheDocument()
    fireEvent.click(confirm)

    await waitFor(() => {
      expect(fetchMock).toHaveBeenCalledWith('/api/targets/tg_single_pause/runtime/pause', expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({
          preview_digest: 'single-parent-digest',
          confirm_shared_impact: false,
        }),
      }))
    })
  })

  it('reloads the review after a stale pause conflict and retries with the new digest', async () => {
    const targetData = {
      target_id: 'tg_stale_pause',
      name: 'Stale Blog',
      target_type: 'service',
      host: 'stale.example.com',
      base_port: 443,
      execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
      run_status: '启用',
      labels: ['public'],
      note: '',
      current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
      current_active_incident_count: 0,
      last_success_at: '2026-04-24T09:00:00Z',
      last_failure_at: '2026-04-24T08:30:00Z',
      current_primary_issue_summary: '',
      created_at: '2026-04-20T00:00:00Z',
      updated_at: '2026-04-24T09:05:00Z',
    }
    const reviewReads: string[] = []
    const pauseBodies: string[] = []
    let finishSecondReview: (response: Response) => void = () => {}
    const secondReview = new Promise<Response>((resolve) => {
      finishSecondReview = resolve
    })
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === 'string' ? input : 'url' in input ? input.url : String(input)
      const method = init?.method ?? 'GET'
      if (url.includes('/lifecycle-review')) {
        reviewReads.push(url)
        if (reviewReads.length === 1) {
          return mockJSONResponse({
            dependency_impacts: [{
              object_type: 'target',
              object_id: 'tg_stale_pause',
              vps_id: 'vps_001',
              vps_lifecycle_status: 'active',
              relation_type: 'service',
              relation_id: 'svc_001',
              relation_status: 'active',
              classification: 'current',
            }],
            preview_digest: 'digest-a',
          })
        }
        return secondReview
      }
      if (url.includes('/runtime/pause') && method === 'POST') {
        pauseBodies.push(String(init?.body ?? ''))
        const body = JSON.parse(String(init?.body ?? '{}')) as { preview_digest?: string }
        if (body.preview_digest === 'digest-a') {
          return mockJSONResponse({ error: 'management review stale', code: 'management_review_stale' }, 409)
        }
        return mockJSONResponse({ ...targetData, run_status: '暂停' })
      }
      if (url.includes('/probe-items') || url.includes('/incidents') || url.includes('/events') || url.includes('/asset-context')) {
        return mockJSONResponse([])
      }
      if (url.includes('/runtime-facts')) {
        return mockJSONResponse({ target_id: 'tg_stale_pause', latest_probe_observations: [] })
      }
      return mockJSONResponse(targetData)
    }))

    render(
      <MemoryRouter initialEntries={['/targets/tg_stale_pause']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByRole('heading', { name: 'Stale Blog' })).toBeInTheDocument())
    fireEvent.click(screen.getByRole('button', { name: '暂停' }))
    const dialog = await screen.findByRole('alertdialog', { name: '确认暂停目标监控' })
    const confirm = within(dialog).getByRole('button', { name: '确认暂停目标' })
    await waitFor(() => expect(confirm).toBeEnabled())
    fireEvent.click(confirm)

    expect(await within(dialog).findByText('影响范围已变化，共享确认已清除，不会自动重新提交。')).toBeInTheDocument()
    await waitFor(() => expect(reviewReads.length).toBeGreaterThan(1))
    expect(within(dialog).queryByRole('checkbox')).not.toBeInTheDocument()
    expect(confirm).toBeDisabled()
    expect(pauseBodies).toEqual([
      JSON.stringify({ preview_digest: 'digest-a', confirm_shared_impact: false }),
    ])

    finishSecondReview(mockJSONResponse({
      dependency_impacts: [{
        object_type: 'target',
        object_id: 'tg_stale_pause',
        vps_id: 'vps_001',
        vps_lifecycle_status: 'active',
        relation_type: 'service',
        relation_id: 'svc_001',
        relation_status: 'active',
        classification: 'current',
      }],
      preview_digest: 'digest-b',
    }))
    await waitFor(() => expect(confirm).toBeEnabled())
    expect(within(dialog).queryByRole('checkbox')).not.toBeInTheDocument()
    fireEvent.click(confirm)

    await waitFor(() => expect(pauseBodies).toEqual([
      JSON.stringify({ preview_digest: 'digest-a', confirm_shared_impact: false }),
      JSON.stringify({ preview_digest: 'digest-b', confirm_shared_impact: false }),
    ]))
  })

  it('reloads the review after a stale archive conflict and retries with the new digest', async () => {
    const targetData = {
      target_id: 'tg_stale_archive',
      name: 'Stale Archive',
      target_type: 'service',
      host: 'archive.example.com',
      base_port: 443,
      execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
      run_status: '启用',
      labels: ['public'],
      note: '',
      current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
      current_active_incident_count: 0,
      last_success_at: '2026-04-24T09:00:00Z',
      last_failure_at: '2026-04-24T08:30:00Z',
      current_primary_issue_summary: '',
      created_at: '2026-04-20T00:00:00Z',
      updated_at: '2026-04-24T09:05:00Z',
    }
    const reviewReads: string[] = []
    const archiveBodies: string[] = []
    let finishSecondReview: (response: Response) => void = () => {}
    const secondReview = new Promise<Response>((resolve) => {
      finishSecondReview = resolve
    })
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === 'string' ? input : 'url' in input ? input.url : String(input)
      const method = init?.method ?? 'GET'
      if (url.includes('/lifecycle-review')) {
        reviewReads.push(url)
        if (reviewReads.length === 1) {
          return mockJSONResponse({
            dependency_impacts: [{
              object_type: 'target',
              object_id: 'tg_stale_archive',
              vps_id: 'vps_001',
              vps_lifecycle_status: 'active',
              relation_type: 'service',
              relation_id: 'svc_001',
              relation_status: 'active',
              classification: 'current',
            }],
            preview_digest: 'digest-a',
          })
        }
        return secondReview
      }
      if (url.includes('/runtime/archive') && method === 'POST') {
        archiveBodies.push(String(init?.body ?? ''))
        const body = JSON.parse(String(init?.body ?? '{}')) as { preview_digest?: string }
        if (body.preview_digest === 'digest-a') {
          return mockJSONResponse({ error: 'management review stale', code: 'management_review_stale' }, 409)
        }
        return mockJSONResponse({ ...targetData, lifecycle_status: 'retired', run_status: '暂停' })
      }
      if (url.includes('/probe-items') || url.includes('/incidents') || url.includes('/events') || url.includes('/asset-context')) {
        return mockJSONResponse([])
      }
      if (url.includes('/runtime-facts')) {
        return mockJSONResponse({ target_id: 'tg_stale_archive', latest_probe_observations: [] })
      }
      return mockJSONResponse(targetData)
    }))

    render(
      <MemoryRouter initialEntries={['/targets/tg_stale_archive']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByRole('heading', { name: 'Stale Archive' })).toBeInTheDocument())
    fireEvent.click(screen.getByRole('button', { name: '资料维护' }))
    fireEvent.click(screen.getByRole('button', { name: '退役' }))
    const dialog = await screen.findByRole('alertdialog', { name: '确认退役目标' })
    const confirm = within(dialog).getByRole('button', { name: '确认退役' })
    await waitFor(() => expect(confirm).toBeEnabled())
    fireEvent.click(confirm)

    expect(await within(dialog).findByText('影响范围已变化，共享确认已清除，不会自动重新提交。')).toBeInTheDocument()
    await waitFor(() => expect(reviewReads.length).toBeGreaterThan(1))
    expect(within(dialog).queryByRole('checkbox')).not.toBeInTheDocument()
    expect(confirm).toBeDisabled()
    expect(archiveBodies).toEqual([
      JSON.stringify({ preview_digest: 'digest-a', confirm_shared_impact: false }),
    ])

    finishSecondReview(mockJSONResponse({
      dependency_impacts: [{
        object_type: 'target',
        object_id: 'tg_stale_archive',
        vps_id: 'vps_001',
        vps_lifecycle_status: 'active',
        relation_type: 'service',
        relation_id: 'svc_001',
        relation_status: 'active',
        classification: 'current',
      }],
      preview_digest: 'digest-b',
    }))
    await waitFor(() => expect(confirm).toBeEnabled())
    fireEvent.click(confirm)

    await waitFor(() => expect(archiveBodies).toEqual([
      JSON.stringify({ preview_digest: 'digest-a', confirm_shared_impact: false }),
      JSON.stringify({ preview_digest: 'digest-b', confirm_shared_impact: false }),
    ]))
  })

  it.each([
    {
      action: 'pause',
      status: '启用',
      dialogName: '确认暂停目标监控',
      confirmName: '确认暂停目标',
      path: '/runtime/pause',
      opensDialogFirst: true,
    },
    {
      action: 'archive',
      status: '启用',
      dialogName: '确认退役目标',
      confirmName: '确认退役',
      path: '/runtime/archive',
      opensDialogFirst: true,
    },
    {
      action: 'resume',
      status: '暂停',
      dialogName: '确认恢复目标监控',
      confirmName: '确认恢复目标',
      path: '/runtime/resume',
      opensDialogFirst: false,
    },
    {
      action: 'enter-maintenance',
      status: '启用',
      dialogName: '确认进入维护模式',
      confirmName: '确认进入维护',
      path: '/runtime/enter-maintenance',
      opensDialogFirst: false,
    },
    {
      action: 'exit-maintenance',
      status: '维护中',
      dialogName: '确认退出维护模式',
      confirmName: '确认退出维护',
      path: '/runtime/exit-maintenance',
      opensDialogFirst: false,
    },
    {
      action: 'restore-to-paused',
      status: '暂停',
      dialogName: '确认恢复已退役目标',
      confirmName: '确认恢复到暂停',
      path: '/runtime/restore-to-paused',
      opensDialogFirst: false,
    },
  ])('refreshes a confirmed $action review after a stale conflict and retries with the new digest', async ({
    action,
    status,
    dialogName,
    confirmName,
    path,
    opensDialogFirst,
  }) => {
    const targetId = `tg_stale_${action}`
    const targetData = {
      target_id: targetId,
      lifecycle_status: action === 'restore-to-paused' ? 'retired' : 'active',
      name: `Stale ${action}`,
      target_type: 'service',
      host: 'stale.example.com',
      base_port: 443,
      execution_monitoring_instance_labels: ['edge'],
          enabled_probe_count: 1,
          matching_executor_count: 1,
      run_status: status,
      labels: ['public'],
      note: '',
      current_health_status: '正常',
          observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
      current_active_incident_count: 0,
      last_success_at: '2026-04-24T09:00:00Z',
      last_failure_at: '2026-04-24T08:30:00Z',
      current_primary_issue_summary: '',
      created_at: '2026-04-20T00:00:00Z',
      updated_at: '2026-04-24T09:05:00Z',
    }
    const sharedImpacts = [
      {
        object_type: 'target',
        object_id: targetId,
        vps_id: 'vps_001',
        vps_lifecycle_status: 'active',
        relation_type: 'service',
        relation_id: 'svc_001',
        relation_status: 'active',
        classification: 'current',
      },
      {
        object_type: 'target',
        object_id: targetId,
        vps_id: 'vps_002',
        vps_lifecycle_status: 'active',
        relation_type: 'service',
        relation_id: 'svc_002',
        relation_status: 'active',
        classification: 'current',
      },
    ]
    const reviewReads: string[] = []
    const actionBodies: string[] = []
    let finishSecondReview: (response: Response) => void = () => {}
    const secondReview = new Promise<Response>((resolve) => {
      finishSecondReview = resolve
    })
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === 'string' ? input : 'url' in input ? input.url : String(input)
      const method = init?.method ?? 'GET'
      if (url.includes('/lifecycle-review')) {
        reviewReads.push(url)
        if (reviewReads.length === 1) {
          return mockJSONResponse({ dependency_impacts: sharedImpacts, preview_digest: 'digest-a' })
        }
        return secondReview
      }
      if (url.includes(path) && method === 'POST') {
        actionBodies.push(String(init?.body ?? ''))
        const body = init?.body ? JSON.parse(String(init.body)) as { preview_digest?: string } : {}
        if (body.preview_digest === 'digest-a') {
          return mockJSONResponse({ error: 'management review stale', code: 'management_review_stale' }, 409)
        }
        if (body.preview_digest === 'digest-b') {
          return mockJSONResponse({ ...targetData, run_status: status === '启用' ? '暂停' : status })
        }
        return mockJSONResponse({
          error: 'shared impact confirmation required',
          code: 'shared_impact_confirmation_required',
        }, 409)
      }
      if (url.includes('/probe-items') || url.includes('/incidents') || url.includes('/events') || url.includes('/asset-context')) {
        return mockJSONResponse([])
      }
      if (url.includes('/runtime-facts')) {
        return mockJSONResponse({ target_id: targetId, latest_probe_observations: [] })
      }
      return mockJSONResponse(targetData)
    }))

    render(
      <MemoryRouter initialEntries={[`/targets/${targetId}`]}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )
    await waitFor(() => expect(screen.getByRole('heading', { name: `Stale ${action}` })).toBeInTheDocument())

    if (action === 'archive') {
      fireEvent.click(screen.getByRole('button', { name: '资料维护' }))
      fireEvent.click(screen.getByRole('button', { name: '退役' }))
    } else if (action === 'restore-to-paused') {
      fireEvent.click(screen.getByRole('button', { name: '资料维护' }))
      fireEvent.click(screen.getByRole('button', { name: '恢复到暂停' }))
    } else if (action === 'resume') {
      fireEvent.click(screen.getByRole('button', { name: '恢复' }))
    } else if (action === 'enter-maintenance') {
      fireEvent.click(screen.getByRole('button', { name: '进入维护' }))
    } else if (action === 'exit-maintenance') {
      fireEvent.click(screen.getByRole('button', { name: '退出维护' }))
    } else {
      fireEvent.click(screen.getByRole('button', { name: '暂停' }))
    }

    const dialog = await screen.findByRole('alertdialog', { name: dialogName })
    const confirm = within(dialog).getByRole('button', { name: confirmName })
    const checkbox = await within(dialog).findByRole('checkbox')
    fireEvent.click(checkbox)
    await waitFor(() => expect(confirm).toBeEnabled())
    fireEvent.click(confirm)

    expect(await within(dialog).findByText('影响范围已变化，共享确认已清除，不会自动重新提交。')).toBeInTheDocument()
    await waitFor(() => expect(reviewReads.length).toBeGreaterThan(1))
    expect(within(dialog).queryByRole('checkbox')).not.toBeInTheDocument()
    expect(confirm).toBeDisabled()
    expect(actionBodies.at(-1)).toBe(JSON.stringify({
      preview_digest: 'digest-a',
      confirm_shared_impact: true,
    }))
    expect(actionBodies.filter((body) => body.includes('digest-b'))).toHaveLength(0)
    if (!opensDialogFirst) {
      expect(actionBodies[0]).toBe('')
    }

    finishSecondReview(mockJSONResponse({
      dependency_impacts: [sharedImpacts[0]],
      preview_digest: 'digest-b',
    }))
    await waitFor(() => expect(confirm).toBeEnabled())
    expect(within(dialog).queryByRole('checkbox')).not.toBeInTheDocument()
    fireEvent.click(confirm)

    await waitFor(() => expect(actionBodies.at(-1)).toBe(JSON.stringify({
      preview_digest: 'digest-b',
      confirm_shared_impact: false,
    })))
    expect(actionBodies.filter((body) => body.includes('digest-b'))).toHaveLength(1)
  })

  it('keeps loadedWindow at 24h on window-switch failure and retries cleanly', async () => {
    const baseTarget = {
      target_id: 'tg_win_err',
      name: 'Window Error Target',
      target_type: 'service',
      host: 'win.example.com',
      base_port: 443,
      execution_monitoring_instance_labels: ['edge'],
      enabled_probe_count: 1,
      matching_executor_count: 1,
      run_status: '启用',
      labels: ['public'],
      note: '',
      current_health_status: '正常',
      observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
      current_active_incident_count: 0,
      last_success_at: '2026-04-24T09:00:00Z',
      last_failure_at: null,
      current_primary_issue_summary: '',
      created_at: '2026-04-20T00:00:00Z',
      updated_at: '2026-04-24T09:05:00Z',
    }
    const probe = {
      probe_item_id: 'pb_win',
      target_id: 'tg_win_err',
      probe_kind: 'http',
      enabled: true,
      frequency_tier: '1m',
      timeout_seconds: 5,
      config: { path: '/healthz', method: 'GET' },
      created_at: '2026-04-20T00:00:00Z',
      updated_at: '2026-04-24T09:05:00Z',
    }
    const obs24 = {
      monitoring_instance_id: 'mi_1',
      target_id: 'tg_win_err',
      probe_item_id: 'pb_win',
      probe_kind: 'http',
      observed_at: '2026-04-24T09:00:00Z',
      received_at: '2026-04-24T09:00:01Z',
      agent_version: 'dev',
      fingerprint: 'fp',
      result_kind: 'success',
      latency_ms: 42,
      http_status: 200,
      tls_expiry_days: null,
      maintenance_context: false,
      is_backfilled: false,
      sync_batch_id: 'sync-24h',
    }
    const obs7d = { ...obs24, latency_ms: 88, sync_batch_id: 'sync-7d' }

    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(mockJSONResponse(baseTarget))
      .mockResolvedValueOnce(mockJSONResponse([probe]))
      .mockResolvedValueOnce(mockJSONResponse({ target_id: 'tg_win_err', latest_probe_observations: [obs24], recent_probe_observations: [obs24] }))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse({ error: 'window timeout' }, 503))
      .mockResolvedValueOnce(mockJSONResponse({ target_id: 'tg_win_err', latest_probe_observations: [obs7d], recent_probe_observations: [obs7d] }))
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/targets/tg_win_err']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByRole('heading', { name: 'Window Error Target' })).toBeInTheDocument())
    expect(screen.getByText(/近 24h 1 样本/)).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: '7d' }))

    await waitFor(() => expect(screen.getByRole('button', { name: '重试切换时间窗口' })).toBeInTheDocument())
    expect(screen.getByRole('button', { name: '24h' })).toHaveAttribute('aria-pressed', 'true')
    expect(screen.getByText(/近 24h 1 样本/)).toBeInTheDocument()
    expect(screen.queryByText(/近 7d 1 样本/)).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: '重试切换时间窗口' }))

    await waitFor(() => expect(screen.getByRole('button', { name: '7d' })).toHaveAttribute('aria-pressed', 'true'))
    expect(screen.getByText(/近 7d 1 样本/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '重试切换时间窗口' })).not.toBeInTheDocument()

    // Now test re-clicking a failed 30d window button directly triggers a retry
    const obs30d = { ...obs24, latency_ms: 99, sync_batch_id: 'sync-30d' }
    fetchMock
      .mockResolvedValueOnce(mockJSONResponse({ error: '30d timeout' }, 503))
      .mockResolvedValueOnce(mockJSONResponse({ target_id: 'tg_win_err', latest_probe_observations: [obs30d], recent_probe_observations: [obs30d] }))

    fireEvent.click(screen.getByRole('button', { name: '30d' }))
    await waitFor(() => expect(screen.getByRole('button', { name: '重试切换时间窗口' })).toBeInTheDocument())
    fireEvent.click(screen.getByRole('button', { name: '30d' }))
    await waitFor(() => expect(screen.getByRole('button', { name: '30d' })).toHaveAttribute('aria-pressed', 'true'))
    expect(screen.getByText(/近 30d 1 样本/)).toBeInTheDocument()
  })

  it('provides a retry action on the projectionRefreshFailedAt notice and clears it on success', async () => {
    const baseTarget = {
      target_id: 'tg_proj_retry',
      name: 'Proj Retry Target',
      target_type: 'service',
      host: 'proj.example.com',
      base_port: 443,
      execution_monitoring_instance_labels: ['edge'],
      enabled_probe_count: 1,
      matching_executor_count: 1,
      run_status: '启用',
      labels: ['public'],
      note: '',
      current_health_status: '正常',
      observation_freshness: { state: 'fresh', evaluated_at: '2026-04-24T09:05:00Z', enabled_probe_count: 1, fresh_probe_count: 1, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
      current_active_incident_count: 0,
      last_success_at: '2026-04-24T09:00:00Z',
      last_failure_at: null,
      current_primary_issue_summary: '',
      created_at: '2026-04-20T00:00:00Z',
      updated_at: '2026-04-24T09:05:00Z',
    }
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(mockJSONResponse(baseTarget))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse({ target_id: 'tg_proj_retry', latest_probe_observations: [] }))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse({ ...baseTarget, run_status: '维护中' }))
      .mockResolvedValueOnce(mockJSONResponse({ error: 'projection unavailable' }, 503))
      .mockResolvedValueOnce(mockJSONResponse({ ...baseTarget, run_status: '维护中' }))
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/targets/tg_proj_retry']}>
        <Routes>
          <Route path="/targets/:targetId" element={<TargetDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByRole('heading', { name: 'Proj Retry Target' })).toBeInTheDocument())
    fireEvent.click(screen.getByRole('button', { name: '进入维护' }))

    await waitFor(() => expect(screen.getByText('更新失败，显示上次结果')).toBeInTheDocument())
    const retryBtn = screen.getByRole('button', { name: '重试刷新目标' })
    fireEvent.click(retryBtn)

    await waitFor(() => expect(screen.queryByText('更新失败，显示上次结果')).not.toBeInTheDocument())
  })
})
