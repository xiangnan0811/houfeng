import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { Link, MemoryRouter, Route, Routes, useLocation, type InitialEntry } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import * as authContext from '../lib/auth-context'
import { formatPercent } from '../lib/format'
import { MonitoringComparePage } from './MonitoringComparePage'
import { MonitoringDetailPage } from './MonitoringDetailPage'
import { MonitoringCompareMetrics } from './monitoring-compare/MonitoringCompareMetrics'

function mockJSONResponse(body: unknown, status = 200) {
  return {
    ok: status >= 200 && status < 300,
    status,
    text: async () => JSON.stringify(body),
  } as Response
}

function monitoringInstanceRecord(monitoringInstanceId: string, displayName: string, overrides: Partial<Record<string, unknown>> = {}) {
  return {
    monitoring_instance_id: monitoringInstanceId,
    display_name: displayName,
    group: 'edge',
    region: 'ap-northeast-1',
    city: 'Tokyo',
    provider: 'Vultr',
    lifecycle_status: '已接入',
    monitoring_status: '启用',
    binding_status: '已绑定',
    labels: ['edge'],
    note: '',
    current_health_status: '正常',
    last_heartbeat_at: '2026-05-15T08:05:00Z', last_trusted_online_at: '2026-05-15T08:05:00Z',
    current_active_incident_count: 0,
    current_primary_issue_summary: '',
    created_at: '2026-05-15T08:00:00Z',
    updated_at: '2026-05-15T08:05:00Z',
    ...overrides,
  }
}

function hostSample(monitoringInstanceId: string) {
  return {
    monitoring_instance_id: monitoringInstanceId,
    observed_at: '2026-05-15T08:05:00Z',
    received_at: '2026-05-15T08:05:02Z',
    agent_version: 'dev',
    fingerprint: `${monitoringInstanceId}-fingerprint`,
    cpu_usage_pct: 22,
    load_1: 0.2,
    load_5: 0.3,
    load_15: 0.4,
    mem_used_pct: 48,
    mem_available_bytes: 2147483648,
    mem_total_bytes: 8589934592,
    swap_used_pct: 0,
    disk_used_pct: 51,
    disk_total_bytes: 107374182400,
    inode_used_pct: 12,
    net_in_bytes_per_sec: 1024,
    net_out_bytes_per_sec: 2048,
    cpu_iowait_pct: 0.5,
    cpu_steal_pct: 0.1,
    disk_read_bytes_per_sec: 3072,
    disk_write_bytes_per_sec: 4096,
    disk_busy_pct: 3,
    uptime_seconds: 7200,
    maintenance_context: false,
    is_backfilled: false,
    sync_batch_id: `${monitoringInstanceId}-sync`,
  }
}

function runtimeFacts(monitoringInstanceId: string) {
  const sample = hostSample(monitoringInstanceId)
  return {
    monitoring_instance_id: monitoringInstanceId,
    latest_host_sample: sample,
    window: {
      key: '24h',
      started_at: '2026-05-14T08:05:00Z',
      ended_at: '2026-05-15T08:05:00Z',
      bucket_count: 288,
      available_started_at: sample.observed_at,
      available_ended_at: sample.observed_at,
      sample_count: 1,
    },
    host_metric_points: [
      {
        observed_at: sample.observed_at,
        sample_count: 1,
        cpu_usage_pct: sample.cpu_usage_pct,
        mem_used_pct: sample.mem_used_pct,
        disk_used_pct: sample.disk_used_pct,
        inode_used_pct: sample.inode_used_pct,
        load_1: sample.load_1,
        load_5: sample.load_5,
        load_15: sample.load_15,
        cpu_iowait_pct: sample.cpu_iowait_pct,
        net_in_bytes_per_sec: sample.net_in_bytes_per_sec,
        net_out_bytes_per_sec: sample.net_out_bytes_per_sec,
      },
    ],
  }
}

function renderMonitoringCompare(initialEntry: InitialEntry = '/monitoring/compare') {
  render(
    <MemoryRouter initialEntries={[initialEntry]}>
      <Routes>
        <Route path="/monitoring/compare" element={<MonitoringComparePage />} />
        <Route path="/monitoring" element={<div>monitoring route</div>} />
        <Route path="/monitoring/:monitoringInstanceId" element={<div>monitoring detail route</div>} />
      </Routes>
    </MemoryRouter>,
  )
}

describe('MonitoringComparePage', () => {
  beforeEach(() => {
    vi.spyOn(authContext, 'useAuth').mockReturnValue({
      user: {
        user_id: 'u1',
        username: 'admin',
        role: 'admin',
        display_name: '',
        runtime_capabilities: { records: true, comparison: true, portability: true },
        management_capabilities: { access: false },
      },
      loading: false,
      status: 'ready',
      error: null,
      login: vi.fn(),
      logout: vi.fn(),
      refresh: vi.fn(),
      retry: vi.fn(),
    })
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('uses a PageState empty state when two monitoring instance IDs are not selected', () => {
    const fetchMock = vi.fn()
    vi.stubGlobal('fetch', fetchMock)

    renderMonitoringCompare('/monitoring/compare?id=mi_a')

    expect(screen.getByRole('heading', { name: '需要选择 2 个监控实例' })).toBeInTheDocument()
    expect(screen.getByText('请先在监控实例列表勾选两个监控实例，再进入 A / B 指标对比。')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: '返回监控实例列表' })).toHaveAttribute('href', '/monitoring')
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('renders named panes, notice wells, and compact tiles from monitoring instance/runtime facts', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(mockJSONResponse(monitoringInstanceRecord('mi_a', 'Tokyo Edge')))
      .mockResolvedValueOnce(mockJSONResponse(runtimeFacts('mi_a')))
      .mockResolvedValueOnce(mockJSONResponse(monitoringInstanceRecord('mi_b', 'Osaka Core', {
        current_health_status: '告警',
        current_primary_issue_summary: '心跳超时',
        group: 'core',
        region: 'ap-northeast-3',
        city: 'Osaka',
        provider: 'AWS',
      })))
      .mockResolvedValueOnce(mockJSONResponse({
        monitoring_instance_id: 'mi_b',
        latest_host_sample: null,
        window: {
          key: '24h',
          started_at: '2026-05-14T08:05:00Z',
          ended_at: '2026-05-15T08:05:00Z',
          bucket_count: 288,
          available_started_at: null,
          available_ended_at: null,
          sample_count: 0,
        },
        host_metric_points: [],
      }))
    vi.stubGlobal('fetch', fetchMock)

    renderMonitoringCompare('/monitoring/compare?id=mi_a&id=mi_b')

    await waitFor(() => expect(screen.getByRole('link', { name: 'Tokyo Edge' })).toBeInTheDocument())
    expect(screen.getByRole('heading', { name: 'Tokyo Edge · Osaka Core' })).toBeInTheDocument()
    expect(screen.getByText('近 24h')).toBeInTheDocument()
    expect(screen.queryByText('判断两个监控实例是否需要深入排查')).not.toBeInTheDocument()
    expect(screen.queryByText('详细趋势仍使用 MonitoringInstanceWatchtowerMetrics')).not.toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'A/B 摘要判断' })).not.toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Tokyo Edge' })).toHaveAttribute('href', '/monitoring/mi_a')
    expect(screen.getByRole('link', { name: 'Osaka Core' })).toHaveAttribute('href', '/monitoring/mi_b')
    expect(screen.queryByRole('link', { name: '监控实例详情' })).not.toBeInTheDocument()
    expect(document.querySelector('.page.monitoring-compare')).not.toBeNull()
    expect(screen.getByText('Tokyo')).toBeInTheDocument()
    expect(screen.getByText('Osaka')).toBeInTheDocument()
    expect(screen.queryByText(/ap-northeast-1/)).not.toBeInTheDocument()
    expect(screen.queryByText(/ap-northeast-3/)).not.toBeInTheDocument()
    expect(screen.queryByText('健康状态')).not.toBeInTheDocument()
    expect(screen.getByText('心跳超时')).toBeInTheDocument()
    expect(document.querySelectorAll('.observability-notice')).toHaveLength(1)
    expect(document.querySelector('.observability-notice__mark')).toHaveTextContent('告警')
    expect(screen.getAllByRole('link', { name: '打开详情' })).toHaveLength(1)
    expect(screen.getByText('该窗口没有样本')).toBeInTheDocument()
    expect(screen.getAllByRole('heading', { name: 'CPU 使用率' })).toHaveLength(2)
    expect(document.querySelectorAll('.monitoring-detail-chart')).toHaveLength(8)
    expect(document.querySelector('.watchtower-metrics')).toBeNull()
    expect(screen.queryByRole('heading', { name: '尚未收到主机样本' })).not.toBeInTheDocument()
    expect(fetchMock).toHaveBeenNthCalledWith(1, '/api/monitoring-instances/mi_a', {
      headers: { Accept: 'application/json' },
      cache: 'no-store',
      credentials: 'include',
    })
    expect(fetchMock).toHaveBeenNthCalledWith(2, '/api/monitoring-instances/mi_a/runtime-facts?window=24h', {
      headers: { Accept: 'application/json' },
      cache: 'no-store',
      credentials: 'include',
    })
    expect(fetchMock).toHaveBeenNthCalledWith(3, '/api/monitoring-instances/mi_b', {
      headers: { Accept: 'application/json' },
      cache: 'no-store',
      credentials: 'include',
    })
    expect(fetchMock).toHaveBeenNthCalledWith(4, '/api/monitoring-instances/mi_b/runtime-facts?window=24h', {
      headers: { Accept: 'application/json' },
      cache: 'no-store',
      credentials: 'include',
    })
  })

  it('shows a PageState error when one side cannot be loaded', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(mockJSONResponse(monitoringInstanceRecord('mi_a', 'Tokyo Edge')))
      .mockResolvedValueOnce(mockJSONResponse(runtimeFacts('mi_a')))
      .mockResolvedValueOnce(mockJSONResponse({ error: 'monitoringInstance not found' }, 404))
      .mockResolvedValueOnce(mockJSONResponse({ error: 'monitoringInstance not found' }, 404))
    vi.stubGlobal('fetch', fetchMock)

    renderMonitoringCompare('/monitoring/compare?id=mi_a&id=mi_missing')

    await waitFor(() => expect(screen.getByRole('heading', { name: 'B 监控实例不可用' })).toBeInTheDocument())
    expect(screen.getByRole('heading', { name: '监控实例对比' })).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: '判断两个监控实例是否需要深入排查' })).not.toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'B 摘要不可用' })).not.toBeInTheDocument()
    expect(screen.getAllByText('监控实例不存在').length).toBeGreaterThan(0)
    expect(screen.getByRole('link', { name: '返回监控实例列表重新选择' })).toHaveAttribute('href', '/monitoring')
  })
  it('preserves listHref and location.state through compare return link', async () => {
    const navState = {
      monitoringListHref: '/monitoring?view=abnormal&selected=mi_a&selected=mi_b&q=Tokyo&sort=name_asc',
      vpsInventoryHref: '/vps?workspace=workbench&selected=vps_001',
      return_vps: 'vps_001',
    }

    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(mockJSONResponse(monitoringInstanceRecord('mi_a', 'Tokyo Edge')))
      .mockResolvedValueOnce(mockJSONResponse(runtimeFacts('mi_a')))
      .mockResolvedValueOnce(mockJSONResponse(monitoringInstanceRecord('mi_b', 'Osaka Core')))
      .mockResolvedValueOnce(mockJSONResponse(runtimeFacts('mi_b')))
    vi.stubGlobal('fetch', fetchMock)

    function ListProbe() {
      const loc = useLocation()
      return (
        <div data-testid="list-probe" data-state={JSON.stringify(loc.state)}>
          {loc.pathname}{loc.search}
        </div>
      )
    }

    render(
      <MemoryRouter
        initialEntries={[{
          pathname: '/monitoring/compare',
          search: '?id=mi_a&id=mi_b',
          state: navState,
        }]}
      >
        <Routes>
          <Route path="/monitoring/compare" element={<MonitoringComparePage />} />
          <Route path="/monitoring" element={<ListProbe />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByRole('link', { name: 'Tokyo Edge' })).toBeInTheDocument())
    const returnLink = screen.getByRole('link', { name: '返回监控实例列表' })
    expect(returnLink).toHaveAttribute(
      'href',
      '/monitoring?view=abnormal&selected=mi_a&selected=mi_b&q=Tokyo&sort=name_asc',
    )
    fireEvent.click(returnLink)

    expect(screen.getByTestId('list-probe')).toHaveTextContent(
      '/monitoring?view=abnormal&selected=mi_a&selected=mi_b&q=Tokyo&sort=name_asc',
    )
    expect(JSON.parse(screen.getByTestId('list-probe').getAttribute('data-state')!)).toEqual(navState)
  })

  it('carries validated return_vps from compare query onto detail links and restores header source VPS', async () => {
    const navState = {
      monitoringListHref: '/monitoring?view=abnormal&selected=mi_a&selected=mi_b&q=Tokyo&sort=name_asc',
      vpsInventoryHref: '/vps?workspace=workbench&selected=vps_001',
      return_vps: 'vps_SHOULD_NOT_USE',
    }

    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const path = String(input)
      if (path === '/api/monitoring-instances/mi_a') return mockJSONResponse(monitoringInstanceRecord('mi_a', 'Tokyo Edge'))
      if (path === '/api/monitoring-instances/mi_b') return mockJSONResponse(monitoringInstanceRecord('mi_b', 'Osaka Core'))
      if (path === '/api/monitoring-instances/mi_a/runtime-facts?window=24h') return mockJSONResponse(runtimeFacts('mi_a'))
      if (path === '/api/monitoring-instances/mi_b/runtime-facts?window=24h') return mockJSONResponse(runtimeFacts('mi_b'))
      if (path === '/api/incidents?object_type=monitoring_instance&object_id=mi_a') return mockJSONResponse([])
      if (path === '/api/events?object_type=monitoring_instance&object_id=mi_a') return mockJSONResponse([])
      if (path === '/api/monitoring-instances/mi_a/vps') return mockJSONResponse([])
      if (path === '/api/settings') {
        return mockJSONResponse({
          incident_defaults: {
            heartbeat_interval_seconds: 30,
            stale_threshold_intervals: 3,
          },
        })
      }
      return mockJSONResponse({ error: `unexpected ${path}` }, 500)
    })
    vi.stubGlobal('fetch', fetchMock)

    function LocationProbe() {
      const loc = useLocation()
      return (
        <div data-testid="detail-probe" data-state={JSON.stringify(loc.state)}>
          {loc.pathname}{loc.search}
        </div>
      )
    }

    render(
      <MemoryRouter
        initialEntries={[{
          pathname: '/monitoring/compare',
          search: '?id=mi_a&id=mi_b&return_vps=vps_tokyo_origin',
          state: navState,
        }]}
      >
        <Routes>
          <Route path="/monitoring/compare" element={<MonitoringComparePage />} />
          <Route
            path="/monitoring/:monitoringInstanceId"
            element={(
              <>
                <LocationProbe />
                <MonitoringDetailPage />
              </>
            )}
          />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByRole('link', { name: 'Tokyo Edge' })).toBeInTheDocument())

    expect(screen.getByRole('link', { name: 'Tokyo Edge' })).toHaveAttribute(
      'href',
      '/monitoring/mi_a?return_vps=vps_tokyo_origin',
    )
    expect(screen.getByRole('link', { name: 'Osaka Core' })).toHaveAttribute(
      'href',
      '/monitoring/mi_b?return_vps=vps_tokyo_origin',
    )
    expect(screen.getByRole('link', { name: 'Tokyo Edge' }).getAttribute('href')).not.toContain('id=')
    expect(screen.getByRole('link', { name: 'Tokyo Edge' }).getAttribute('href')).not.toContain('window=')

    fireEvent.click(screen.getByRole('link', { name: 'Tokyo Edge' }))

    await waitFor(() => expect(screen.getByRole('link', { name: '返回来源 VPS' })).toBeInTheDocument())
    expect(screen.getByRole('link', { name: '返回来源 VPS' })).toHaveAttribute('href', '/vps/vps_tokyo_origin')
    expect(screen.getByTestId('detail-probe')).toHaveTextContent('/monitoring/mi_a?return_vps=vps_tokyo_origin')
    expect(screen.getByTestId('detail-probe')).not.toHaveTextContent('id=')
    expect(JSON.parse(screen.getByTestId('detail-probe').getAttribute('data-state')!)).toEqual(navState)
    expect(fetchMock).toHaveBeenCalledWith('/api/monitoring-instances/mi_a/runtime-facts?window=24h', {
      headers: { Accept: 'application/json' },
      cache: 'no-store',
      credentials: 'include',
    })
  })

  it('requests a new comparison window independently of both identities and preserves it on detail links', async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = new URL(String(input), 'http://localhost')
      const id = url.pathname.split('/')[3] ?? ''
      if (url.pathname.endsWith('/runtime-facts')) {
        const facts = runtimeFacts(id)
        facts.window.key = url.searchParams.get('window') ?? ''
        return mockJSONResponse(facts)
      }
      if (id) return mockJSONResponse(monitoringInstanceRecord(id, id === 'mi_a' ? 'Tokyo Edge' : 'Osaka Core'))
      return mockJSONResponse({})
    })
    vi.stubGlobal('fetch', fetchMock)
    renderMonitoringCompare('/monitoring/compare?id=mi_a&id=mi_b&window=90d')
    expect(await screen.findAllByRole('group', { name: '近 90d 资源趋势' })).toHaveLength(2)
    fireEvent.click(screen.getByRole('button', { name: '全部' }))
    expect(await screen.findAllByRole('group', { name: '全部历史 资源趋势' })).toHaveLength(2)
    expect(screen.getByRole('link', { name: 'Tokyo Edge' })).toHaveAttribute('href', '/monitoring/mi_a?window=all')
    expect(fetchMock.mock.calls.filter(([path]) => String(path).endsWith('/mi_a'))).toHaveLength(1)
    expect(fetchMock.mock.calls.filter(([path]) => String(path).endsWith('?window=all'))).toHaveLength(2)
  })

  it('uses each side’s bound latest sample for mixed history, even with a replay in the last display bucket', async () => {
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
      const url = new URL(String(input), 'http://localhost')
      const id = url.pathname.split('/')[3] ?? ''
      if (url.pathname.endsWith('/runtime-facts')) {
        const facts = runtimeFacts(id)
        const raw = { ...facts.host_metric_points[0]!, observed_at: '2026-05-15T00:00:00Z', sample_count: 9, cpu_usage_pct: 40 }
        return mockJSONResponse({
          ...facts,
          window: { ...facts.window, key: '1y', started_at: '2025-05-15T12:00:00Z', ended_at: '2026-05-15T12:00:00Z', bucket_count: 730 },
          latest_host_sample: id === 'mi_a' ? facts.latest_host_sample : null,
          host_metric_points: [raw, { ...raw, observed_at: '2026-05-15T01:00:00Z', precision_seconds: 300, sample_count: 1, cpu_usage_pct: 98, mem_used_pct: 99 }],
        })
      }
      if (id) return mockJSONResponse(monitoringInstanceRecord(id, id))
      return mockJSONResponse({})
    }))
    renderMonitoringCompare('/monitoring/compare?id=mi_a&id=mi_b&window=1y')
    const paneA = within(await screen.findByRole('region', { name: 'A mi_a' }))
    const paneB = within(await screen.findByRole('region', { name: 'B mi_b' }))
    const cpuA = await paneA.findByRole('article', { name: 'CPU 使用率' })
    const cpuB = await paneB.findByRole('article', { name: 'CPU 使用率' })
    expect(cpuA.querySelector('.monitoring-detail-chart__current')).toHaveTextContent('22.0%')
    expect(paneA.getByRole('article', { name: '内存使用率' }).querySelector('.monitoring-detail-chart__current')).toHaveTextContent('48.0%')
    expect(cpuB.querySelector('.monitoring-detail-chart__current')).toHaveTextContent(/^—$/)
    const svg = within(cpuA).getByRole('img')
    svg.getBoundingClientRect = () => new DOMRect(0, 0, 360, 160)
    fireEvent.mouseMove(svg, { clientX: 359, clientY: 40 })
    expect(cpuA.querySelector('.monitoring-detail-chart__current')).toHaveTextContent('98.0%')
    expect(cpuB.querySelector('.monitoring-detail-chart__current')).toHaveTextContent('98.0%')
    fireEvent.mouseLeave(svg)
    expect(cpuA.querySelector('.monitoring-detail-chart__current')).toHaveTextContent('22.0%')
    expect(cpuB.querySelector('.monitoring-detail-chart__current')).toHaveTextContent(/^—$/)
  })

  it('chooses an actual archive sample from the shared bucket only', () => {
    const facts = runtimeFacts('mi_a')
    const window = { ...facts.window, started_at: '2026-05-15T08:00:00Z', ended_at: '2026-05-15T09:00:00Z', bucket_count: 2 }
    const points = [
      { ...facts.host_metric_points[0]!, precision_seconds: 300, observed_at: '2026-05-15T08:12:03Z', cpu_usage_pct: 34 },
      { ...facts.host_metric_points[0]!, precision_seconds: 300, observed_at: '2026-05-15T08:27:04Z', cpu_usage_pct: 97 },
    ]
    const { rerender } = render(<MonitoringCompareMetrics metricPoints={points} window={window} hoveredAt="2026-05-15T08:27:00Z" />)
    expect(screen.getByRole('article', { name: 'CPU 使用率' })).toHaveTextContent('97.0%')
    rerender(<MonitoringCompareMetrics metricPoints={points} window={window} hoveredAt="2026-05-15T08:30:00Z" />)
    expect(screen.getByRole('article', { name: 'CPU 使用率' })).toHaveTextContent('无对应数据')
  })
  it('keeps local chart tooltips on compare hover', async () => {
    const factsA = runtimeFacts('mi_a')
    const first = factsA.host_metric_points[0]!
    factsA.host_metric_points = [
      { ...first, observed_at: '2026-05-15T08:00:00Z', cpu_usage_pct: 20 },
      { ...first, observed_at: '2026-05-15T08:05:00Z', cpu_usage_pct: 22 },
    ]
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(mockJSONResponse(monitoringInstanceRecord('mi_a', 'Tokyo Edge')))
        .mockResolvedValueOnce(mockJSONResponse(factsA))
        .mockResolvedValueOnce(mockJSONResponse(monitoringInstanceRecord('mi_b', 'Osaka Core')))
        .mockResolvedValueOnce(mockJSONResponse(runtimeFacts('mi_b'))),
    )
    const { container } = render(
      <MemoryRouter initialEntries={['/monitoring/compare?id=mi_a&id=mi_b']}>
        <Routes>
          <Route path="/monitoring/compare" element={<MonitoringComparePage />} />
        </Routes>
      </MemoryRouter>,
    )
    await waitFor(() => expect(screen.getAllByRole('heading', { name: 'CPU 使用率' }).length).toBeGreaterThan(0))
    const svg = container.querySelector('.monitoring-compare-metrics svg')
    expect(svg).toBeTruthy()
    svg!.getBoundingClientRect = () => ({
      x: 0, y: 0, top: 0, left: 0, right: 360, bottom: 160, width: 360, height: 160, toJSON: () => ({}),
    })
    fireEvent.mouseMove(svg!, { clientX: 180 })
    expect(container.querySelector('.monitoring-compare-metrics .metric-chart__tooltip')).not.toBeNull()
  })

  it('rejects self-comparison and deduplicates repeated ids cleanly', async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const path = String(input)
      if (path === '/api/monitoring-instances/mi_a') return mockJSONResponse(monitoringInstanceRecord('mi_a', 'Tokyo Edge'))
      if (path === '/api/monitoring-instances/mi_b') return mockJSONResponse(monitoringInstanceRecord('mi_b', 'Osaka Core'))
      if (path === '/api/monitoring-instances/mi_a/runtime-facts?window=24h') return mockJSONResponse(runtimeFacts('mi_a'))
      if (path === '/api/monitoring-instances/mi_b/runtime-facts?window=24h') return mockJSONResponse(runtimeFacts('mi_b'))
      if (path === '/api/settings') return mockJSONResponse({ incident_defaults: {} })
      return mockJSONResponse({ error: `unexpected ${path}` }, 500)
    })
    vi.stubGlobal('fetch', fetchMock)

    renderMonitoringCompare('/monitoring/compare?id=mi_a&id=mi_a')
    expect(screen.getByRole('heading', { name: '请选择两个不同的监控实例' })).toBeInTheDocument()
    expect(fetchMock).not.toHaveBeenCalled()

    renderMonitoringCompare('/monitoring/compare?id=mi_a&id=mi_a&id=mi_b')
    await waitFor(() => expect(screen.getByRole('heading', { name: 'Tokyo Edge · Osaka Core' })).toBeInTheDocument())
  })

  it('retries identity and runtime independently and keeps loaded pane facts mounted', async () => {
    let runtimeAFails = true
    let identityBFails = true
    const pendingRuntimeA: { release?: () => void } = {}
    const calls: string[] = []
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const path = String(input)
      calls.push(path)
      if (path === '/api/monitoring-instances/mi_a') return mockJSONResponse(monitoringInstanceRecord('mi_a', 'Tokyo Edge'))
      if (path === '/api/monitoring-instances/mi_a/runtime-facts?window=24h') {
        if (runtimeAFails) return mockJSONResponse({ error: 'runtime down' }, 500)
        await new Promise<void>((resolve) => { pendingRuntimeA.release = resolve })
        return mockJSONResponse(runtimeFacts('mi_a'))
      }
      if (path === '/api/monitoring-instances/mi_b') {
        return identityBFails
          ? mockJSONResponse({ error: 'identity down' }, 500)
          : mockJSONResponse(monitoringInstanceRecord('mi_b', 'Osaka Core'))
      }
      if (path === '/api/monitoring-instances/mi_b/runtime-facts?window=24h') return mockJSONResponse(runtimeFacts('mi_b'))
      if (path === '/api/settings') return mockJSONResponse({ incident_defaults: {} })
      return mockJSONResponse({ error: `unexpected ${path}` }, 500)
    })
    vi.stubGlobal('fetch', fetchMock)
    const callCount = (path: string) => calls.filter((call) => call === path).length

    renderMonitoringCompare('/monitoring/compare?id=mi_a&id=mi_b')

    await waitFor(() => {
      expect(screen.getByRole('link', { name: 'Tokyo Edge' })).toBeInTheDocument()
      expect(screen.getByRole('heading', { name: '指标不可用' })).toBeInTheDocument()
      expect(screen.getByRole('heading', { name: 'B 监控实例不可用' })).toBeInTheDocument()
    })
    const paneA = screen.getByRole('region', { name: 'A Tokyo Edge' })
    const paneB = screen.getByRole('region', { name: 'B 监控实例' })

    // Runtime retry: the healthy identity stays mounted and is not re-read.
    runtimeAFails = false
    fireEvent.click(within(paneA).getByRole('button', { name: '重试' }))
    expect(await within(paneA).findByRole('heading', { name: '指标读取中' })).toBeInTheDocument()
    expect(within(paneA).getByRole('link', { name: 'Tokyo Edge' })).toBeInTheDocument()
    await waitFor(() => expect(pendingRuntimeA.release).toBeDefined())
    await act(async () => { pendingRuntimeA.release?.() })
    await waitFor(() => expect(within(paneA).getByRole('heading', { name: 'CPU 使用率' })).toBeInTheDocument())
    expect(callCount('/api/monitoring-instances/mi_a')).toBe(1)
    expect(callCount('/api/monitoring-instances/mi_a/runtime-facts?window=24h')).toBe(2)

    // Identity retry: the already loaded runtime snapshot is reused, not re-read.
    identityBFails = false
    fireEvent.click(within(paneB).getByRole('button', { name: '重试' }))
    await waitFor(() => expect(screen.getByRole('heading', { name: 'Tokyo Edge · Osaka Core' })).toBeInTheDocument())
    const loadedPaneB = screen.getByRole('region', { name: 'B Osaka Core' })
    expect(within(loadedPaneB).getByRole('heading', { name: 'CPU 使用率' })).toBeInTheDocument()
    expect(callCount('/api/monitoring-instances/mi_b')).toBe(2)
    expect(callCount('/api/monitoring-instances/mi_b/runtime-facts?window=24h')).toBe(1)
  })

  it('shares hoveredAt, loadYMax, and user settings thresholds across both panes', async () => {
    const factsA = runtimeFacts('mi_a')
    const firstA = factsA.host_metric_points[0]!
    factsA.window = { ...factsA.window, started_at: '2026-05-15T08:00:00Z', ended_at: '2026-05-15T08:10:00Z', bucket_count: 2 }
    factsA.host_metric_points = [
      { ...firstA, observed_at: '2026-05-15T08:00:00Z', cpu_usage_pct: 55, load_1: 12, load_5: 10, load_15: 8 },
      { ...firstA, observed_at: '2026-05-15T08:05:00Z', cpu_usage_pct: 22, load_1: 1, load_5: 0.3, load_15: 0.4 },
    ]
    const factsB = runtimeFacts('mi_b')
    const firstB = factsB.host_metric_points[0]!
    factsB.window = { ...factsB.window, started_at: '2026-05-15T08:00:00Z', ended_at: '2026-05-15T08:10:00Z', bucket_count: 2 }
    factsB.host_metric_points = [
      { ...firstB, observed_at: '2026-05-15T08:00:00Z', cpu_usage_pct: 66, load_1: 0.5, load_5: 0.4, load_15: 0.3 },
      { ...firstB, observed_at: '2026-05-15T08:05:00Z', cpu_usage_pct: 33, load_1: 0.2, load_5: 0.2, load_15: 0.2 },
    ]

    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
      const path = String(input)
      if (path === '/api/monitoring-instances/mi_a') return mockJSONResponse(monitoringInstanceRecord('mi_a', 'Tokyo Edge'))
      if (path === '/api/monitoring-instances/mi_b') return mockJSONResponse(monitoringInstanceRecord('mi_b', 'Osaka Core'))
      if (path === '/api/monitoring-instances/mi_a/runtime-facts?window=24h') return mockJSONResponse(factsA)
      if (path === '/api/monitoring-instances/mi_b/runtime-facts?window=24h') return mockJSONResponse(factsB)
      if (path === '/api/settings') {
        return mockJSONResponse({
          incident_defaults: {
            cpu_warning_pct: 50,
            cpu_alert_pct: 70,
            cpu_critical_pct: 90,
          },
        })
      }
      return mockJSONResponse({ error: `unexpected ${path}` }, 500)
    }))

    const { container } = render(
      <MemoryRouter initialEntries={['/monitoring/compare?id=mi_a&id=mi_b']}>
        <Routes>
          <Route path="/monitoring/compare" element={<MonitoringComparePage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getAllByRole('heading', { name: '负载' })).toHaveLength(2))

    // Both load charts share the same Y-axis scale derived from max(load_1/5/15) across both panes
    const loadCharts = Array.from(container.querySelectorAll('[aria-label="负载"]'))
    expect(loadCharts).toHaveLength(2)
    const axisLabelsA = Array.from(loadCharts[0]!.querySelectorAll('.metric-chart__axis-text')).map((el) => el.textContent)
    const axisLabelsB = Array.from(loadCharts[1]!.querySelectorAll('.metric-chart__axis-text')).map((el) => el.textContent)
    expect(axisLabelsA).toEqual(axisLabelsB)
    expect(axisLabelsA.length).toBeGreaterThan(0)

    // Hovering pane A syncs tooltip/readout onto pane B
    const cpuSvgA = container.querySelector('.monitoring-compare-pane svg')!
    cpuSvgA.getBoundingClientRect = () => ({
      x: 0, y: 0, top: 0, left: 0, right: 360, bottom: 160, width: 360, height: 160, toJSON: () => ({}),
    })
    fireEvent.mouseMove(cpuSvgA, { clientX: 0 })
    await waitFor(() => {
      expect(container.querySelectorAll('.monitoring-compare-pane .metric-chart__tooltip').length).toBeGreaterThanOrEqual(2)
    })
  })

  it('suppresses the peer readout when the shared hover time is outside its loaded snapshot', async () => {
    const factsA = runtimeFacts('mi_a')
    const firstA = factsA.host_metric_points[0]!
    factsA.window = { ...factsA.window, started_at: '2026-05-15T08:00:00Z', ended_at: '2026-05-15T08:10:00Z', bucket_count: 2 }
    factsA.host_metric_points = [
      { ...firstA, observed_at: '2026-05-15T08:00:00Z', cpu_usage_pct: 55 },
      { ...firstA, observed_at: '2026-05-15T08:05:00Z', cpu_usage_pct: 22 },
    ]
    // B's bucket boundaries are shifted four minutes later than A's.
    const factsB = runtimeFacts('mi_b')
    const firstB = factsB.host_metric_points[0]!
    factsB.window = {
      ...factsB.window,
      started_at: '2026-05-15T08:04:00Z',
      ended_at: '2026-05-15T08:14:00Z',
      bucket_count: 2,
      available_started_at: '2026-05-15T08:05:00Z',
      available_ended_at: '2026-05-15T08:10:00Z',
      sample_count: 2,
    }
    factsB.host_metric_points = [
      { ...firstB, observed_at: '2026-05-15T08:04:00Z', cpu_usage_pct: 66 },
      { ...firstB, observed_at: '2026-05-15T08:09:00Z', cpu_usage_pct: 33 },
    ]

    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
      const path = String(input)
      if (path === '/api/monitoring-instances/mi_a') return mockJSONResponse(monitoringInstanceRecord('mi_a', 'Tokyo Edge'))
      if (path === '/api/monitoring-instances/mi_b') return mockJSONResponse(monitoringInstanceRecord('mi_b', 'Osaka Core'))
      if (path === '/api/monitoring-instances/mi_a/runtime-facts?window=24h') return mockJSONResponse(factsA)
      if (path === '/api/monitoring-instances/mi_b/runtime-facts?window=24h') return mockJSONResponse(factsB)
      if (path === '/api/settings') {
        return mockJSONResponse({ incident_defaults: { cpu_warning_pct: 50, cpu_alert_pct: 70, cpu_critical_pct: 90 } })
      }
      return mockJSONResponse({ error: `unexpected ${path}` }, 500)
    }))

    renderMonitoringCompare('/monitoring/compare?id=mi_a&id=mi_b')
    await waitFor(() => expect(screen.getByRole('heading', { name: 'Tokyo Edge · Osaka Core' })).toBeInTheDocument())

    const paneA = screen.getByRole('region', { name: 'A Tokyo Edge' })
    const paneB = screen.getByRole('region', { name: 'B Osaka Core' })
    const cpuTileA = within(paneA).getByRole('article', { name: 'CPU 使用率' })
    const cpuTileB = within(paneB).getByRole('article', { name: 'CPU 使用率' })
    const svgA = cpuTileA.querySelector('svg')!
    svgA.getBoundingClientRect = () => ({
      x: 0, y: 0, top: 0, left: 0, right: 360, bottom: 160, width: 360, height: 160, toJSON: () => ({}),
    })

    // 08:00 is outside B's snapshot: B must not show its earliest bucket.
    fireEvent.mouseMove(svgA, { clientX: 0 })
    await waitFor(() => expect(cpuTileA.querySelector('.monitoring-detail-chart__current')).toHaveTextContent(formatPercent(55)))
    expect(cpuTileA).toHaveClass('monitoring-detail-chart--notice')
    expect(cpuTileA.querySelector('.metric-chart__tooltip')).not.toBeNull()
    expect(cpuTileB.querySelector('.monitoring-detail-chart__current')).toHaveTextContent('无对应数据')
    expect(cpuTileB.querySelector('.monitoring-detail-chart__current')).not.toHaveTextContent(formatPercent(66))
    expect(cpuTileB.querySelector('.metric-chart__tooltip')).toBeNull()
    expect(within(paneB).getAllByText('无对应数据')).toHaveLength(4)

    // 08:05 lies in B's 08:04 bucket: each pane reads its own bucket.
    fireEvent.mouseMove(svgA, { clientX: 360 })
    await waitFor(() => expect(cpuTileA.querySelector('.monitoring-detail-chart__current')).toHaveTextContent(formatPercent(22)))
    expect(cpuTileB.querySelector('.monitoring-detail-chart__current')).toHaveTextContent(formatPercent(66))
    expect(cpuTileB.querySelector('.metric-chart__tooltip')).not.toBeNull()
    const tooltipTime = (iso: string) => {
      const d = new Date(iso)
      const pad = (value: number) => String(value).padStart(2, '0')
      return `${d.getFullYear()}/${pad(d.getMonth() + 1)}/${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
    }
    expect(cpuTileA.querySelector('.metric-chart__tooltip-time')).toHaveTextContent(tooltipTime('2026-05-15T08:05:00Z'))
    expect(cpuTileB.querySelector('.metric-chart__tooltip-time')).toHaveTextContent(tooltipTime('2026-05-15T08:04:00Z'))
    expect(within(paneB).queryByText('无对应数据')).not.toBeInTheDocument()

    fireEvent.mouseLeave(svgA)
    await waitFor(() => expect(cpuTileB.querySelector('.monitoring-detail-chart__current')).toHaveTextContent(formatPercent(33)))
    expect(cpuTileA.querySelector('.monitoring-detail-chart__current')).toHaveTextContent(formatPercent(22))
  })

  it('uses sub-millisecond window boundaries and offsets for shared hover buckets', async () => {
    const factsA = runtimeFacts('mi_a')
    const firstA = factsA.host_metric_points[0]!
    factsA.window = { ...factsA.window, started_at: '2026-05-15T08:00:00.100100900Z', ended_at: '2026-05-15T08:10:00.100100900Z', bucket_count: 2 }
    factsA.host_metric_points = [
      { ...firstA, observed_at: '2026-05-15T08:00:00.100100Z', cpu_usage_pct: 55 },
      { ...firstA, observed_at: '2026-05-15T08:05:00.100100Z', cpu_usage_pct: 22 },
    ]
    const factsB = runtimeFacts('mi_b')
    const firstB = factsB.host_metric_points[0]!
    factsB.window = { ...factsB.window, started_at: '2026-05-15T10:00:00.100900300+02:00', ended_at: '2026-05-15T10:10:00.100900300+02:00', bucket_count: 2 }
    factsB.host_metric_points = [
      { ...firstB, observed_at: '2026-05-15T08:00:00.100900Z', cpu_usage_pct: 66 },
      { ...firstB, observed_at: '2026-05-15T08:05:00.100900Z', cpu_usage_pct: 33 },
    ]
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
      const path = String(input)
      if (path === '/api/monitoring-instances/mi_a') return mockJSONResponse(monitoringInstanceRecord('mi_a', 'Tokyo Edge'))
      if (path === '/api/monitoring-instances/mi_b') return mockJSONResponse(monitoringInstanceRecord('mi_b', 'Osaka Core'))
      if (path === '/api/monitoring-instances/mi_a/runtime-facts?window=24h') return mockJSONResponse(factsA)
      if (path === '/api/monitoring-instances/mi_b/runtime-facts?window=24h') return mockJSONResponse(factsB)
      if (path === '/api/settings') return mockJSONResponse({})
      return mockJSONResponse({ error: `unexpected ${path}` }, 500)
    }))

    renderMonitoringCompare('/monitoring/compare?id=mi_a&id=mi_b')
    const paneA = await screen.findByRole('region', { name: 'A Tokyo Edge' })
    const paneB = await screen.findByRole('region', { name: 'B Osaka Core' })
    const cpuTileA = await within(paneA).findByRole('article', { name: 'CPU 使用率' })
    const cpuTileB = await within(paneB).findByRole('article', { name: 'CPU 使用率' })
    const svgA = cpuTileA.querySelector('svg')!
    svgA.getBoundingClientRect = () => ({
      x: 0, y: 0, top: 0, left: 0, right: 360, bottom: 160, width: 360, height: 160, toJSON: () => ({}),
    })

    fireEvent.mouseMove(svgA, { clientX: 0 })
    await waitFor(() => expect(cpuTileA.querySelector('.monitoring-detail-chart__current')).toHaveTextContent(formatPercent(55)))
    await waitFor(() => expect(cpuTileB.querySelector('.monitoring-detail-chart__current')).toHaveTextContent('无对应数据'))
    fireEvent.mouseMove(svgA, { clientX: 360 })
    await waitFor(() => expect(cpuTileA.querySelector('.monitoring-detail-chart__current')).toHaveTextContent(formatPercent(22)))
    await waitFor(() => expect(cpuTileB.querySelector('.monitoring-detail-chart__current')).toHaveTextContent(formatPercent(66)))
    const svgB = cpuTileB.querySelector('svg')!
    svgB.getBoundingClientRect = () => ({
      x: 0, y: 0, top: 0, left: 0, right: 360, bottom: 160, width: 360, height: 160, toJSON: () => ({}),
    })
    fireEvent.mouseMove(svgB, { clientX: 0 })
    await waitFor(() => expect(cpuTileB.querySelector('.monitoring-detail-chart__current')).toHaveTextContent(formatPercent(66)))
    expect(cpuTileA.querySelector('.monitoring-detail-chart__current')).toHaveTextContent(formatPercent(55))
    fireEvent.mouseMove(svgB, { clientX: 360 })
    await waitFor(() => expect(cpuTileB.querySelector('.monitoring-detail-chart__current')).toHaveTextContent(formatPercent(33)))
    expect(cpuTileA.querySelector('.monitoring-detail-chart__current')).toHaveTextContent(formatPercent(22))
  })

  it('uses SQL bucket boundaries and the inclusive window end without inventing missing buckets', () => {
    const facts = runtimeFacts('mi_a')
    const point = facts.host_metric_points[0]!
    const window = { ...facts.window, started_at: '2026-05-15T10:00:00.100100900+02:00', ended_at: '2026-05-15T10:00:01.100100900+02:00', bucket_count: 3 }
    const points = [
      { ...point, observed_at: '2026-05-15T08:00:00.100100Z', cpu_usage_pct: 11 },
      { ...point, observed_at: '2026-05-15T08:00:00.433433Z', cpu_usage_pct: 22 },
      { ...point, observed_at: '2026-05-15T08:00:00.766767Z', cpu_usage_pct: 33 },
    ]
    const { rerender } = render(<MonitoringCompareMetrics metricPoints={points} window={window} hoveredAt="2026-05-15T08:00:00.100100Z" />)
    const current = () => screen.getByRole('article', { name: 'CPU 使用率' }).querySelector('.monitoring-detail-chart__current')
    expect(current()).toHaveTextContent(formatPercent(11))
    rerender(<MonitoringCompareMetrics metricPoints={points} window={window} hoveredAt="2026-05-15T08:00:00.433432Z" />)
    expect(current()).toHaveTextContent(formatPercent(11))
    // The second SQL timestamp rounds below its exact fractional boundary.
    rerender(<MonitoringCompareMetrics metricPoints={points} window={window} hoveredAt="2026-05-15T08:00:00.433433Z" />)
    expect(current()).toHaveTextContent(formatPercent(22))
    rerender(<MonitoringCompareMetrics metricPoints={points} window={window} hoveredAt="2026-05-15T08:00:01.100100Z" />)
    expect(current()).toHaveTextContent(formatPercent(33))
    rerender(<MonitoringCompareMetrics metricPoints={points} window={window} hoveredAt="2026-05-15T08:00:01.100101Z" />)
    expect(current()).toHaveTextContent('无对应数据')
    rerender(<MonitoringCompareMetrics metricPoints={[points[0]!, points[2]!]} window={window} hoveredAt="2026-05-15T08:00:00.500000Z" />)
    expect(current()).toHaveTextContent('无对应数据')
    // Older responses without a window retain their bounded nearest-point fallback.
    rerender(<MonitoringCompareMetrics metricPoints={points} hoveredAt="2026-05-15T08:00:00.500000Z" />)
    expect(current()).toHaveTextContent(formatPercent(22))
    rerender(<MonitoringCompareMetrics metricPoints={points} hoveredAt="2026-05-15T08:00:01.100100Z" />)
    expect(current()).toHaveTextContent('无对应数据')

    const narrowWindow = { ...window, ended_at: '2026-05-15T10:00:00.100102+02:00', bucket_count: 2 }
    const adjacentOnly = [{ ...point, observed_at: '2026-05-15T08:00:00.100101Z', cpu_usage_pct: 44 }]
    rerender(<MonitoringCompareMetrics metricPoints={adjacentOnly} window={narrowWindow} hoveredAt="2026-05-15T08:00:00.100100Z" />)
    expect(current()).toHaveTextContent('无对应数据')
  })

  it('ignores out-of-order compare responses after switching compared instance IDs', async () => {
    let resolveOldA: ((res: Response) => void) | null = null
    let resolveOldB: ((res: Response) => void) | null = null
    let resolveOldFactsA: ((res: Response) => void) | null = null
    let resolveOldFactsB: ((res: Response) => void) | null = null

    vi.stubGlobal('fetch', vi.fn((input: RequestInfo | URL) => {
      const path = String(input)
      if (path === '/api/monitoring-instances/mi_old_a') return new Promise<Response>((r) => { resolveOldA = r })
      if (path === '/api/monitoring-instances/mi_old_b') return new Promise<Response>((r) => { resolveOldB = r })
      if (path === '/api/monitoring-instances/mi_old_a/runtime-facts?window=24h') return new Promise<Response>((r) => { resolveOldFactsA = r })
      if (path === '/api/monitoring-instances/mi_old_b/runtime-facts?window=24h') return new Promise<Response>((r) => { resolveOldFactsB = r })
      if (path === '/api/monitoring-instances/mi_new_c') return Promise.resolve(mockJSONResponse(monitoringInstanceRecord('mi_new_c', 'New Node C')))
      if (path === '/api/monitoring-instances/mi_new_d') return Promise.resolve(mockJSONResponse(monitoringInstanceRecord('mi_new_d', 'New Node D')))
      if (path === '/api/monitoring-instances/mi_new_c/runtime-facts?window=24h') return Promise.resolve(mockJSONResponse(runtimeFacts('mi_new_c')))
      if (path === '/api/monitoring-instances/mi_new_d/runtime-facts?window=24h') return Promise.resolve(mockJSONResponse(runtimeFacts('mi_new_d')))
      if (path === '/api/settings') return Promise.resolve(mockJSONResponse({ incident_defaults: {} }))
      return Promise.resolve(mockJSONResponse({ error: `unexpected ${path}` }, 500))
    }))

    render(
      <MemoryRouter initialEntries={['/monitoring/compare?id=mi_old_a&id=mi_old_b']}>
        <Link to="/monitoring/compare?id=mi_new_c&id=mi_new_d">Switch Compare</Link>
        <Routes>
          <Route path="/monitoring/compare" element={<MonitoringComparePage />} />
        </Routes>
      </MemoryRouter>,
    )

    fireEvent.click(screen.getByRole('link', { name: 'Switch Compare' }))
    expect(await screen.findByRole('heading', { name: 'New Node C · New Node D' })).toBeInTheDocument()

    await act(async () => {
      resolveOldA?.(mockJSONResponse(monitoringInstanceRecord('mi_old_a', 'Stale Node A')))
      resolveOldB?.(mockJSONResponse(monitoringInstanceRecord('mi_old_b', 'Stale Node B')))
      resolveOldFactsA?.(mockJSONResponse(runtimeFacts('mi_old_a')))
      resolveOldFactsB?.(mockJSONResponse(runtimeFacts('mi_old_b')))
    })

    expect(screen.getByRole('heading', { name: 'New Node C · New Node D' })).toBeInTheDocument()
    expect(screen.queryByText(/Stale Node/)).not.toBeInTheDocument()
  })
})
