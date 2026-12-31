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

  it('renders an empty selection prompt when two monitoring instance IDs are not selected', () => {
    const fetchMock = vi.fn()
    vi.stubGlobal('fetch', fetchMock)

    renderMonitoringCompare('/monitoring/compare?id=mi_a')

    expect(screen.getByText('需要选择两台监控实例，才能在同一时间轴上对比资源趋势与心跳。')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: '去选择主机' })).toHaveAttribute('href', '/monitoring')
    expect(screen.getByRole('link', { name: '返回监控实例列表' })).toHaveAttribute('href', '/monitoring')
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('renders unified dual-host comparison board from monitoring instance and runtime facts', async () => {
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
      .mockResolvedValueOnce(mockJSONResponse({ incident_defaults: {} }))
    vi.stubGlobal('fetch', fetchMock)

    renderMonitoringCompare('/monitoring/compare?id=mi_a&id=mi_b')

    const linkA = await screen.findByRole('link', { name: 'A Tokyo Edge，打开详情' })
    const linkB = await screen.findByRole('link', { name: 'B Osaka Core，打开详情' })
    expect(screen.getByRole('heading', { name: '监控对比' })).toBeInTheDocument()
    expect(screen.getByText('近 24h')).toBeInTheDocument()
    expect(linkA).toHaveAttribute('href', '/monitoring/mi_a')
    expect(linkB).toHaveAttribute('href', '/monitoring/mi_b')
    expect(document.querySelector('.cmp-page')).not.toBeNull()
    expect(linkA).toHaveTextContent('Tokyo')
    expect(linkB).toHaveTextContent('Osaka')
    expect(screen.getByText('心跳超时')).toBeInTheDocument()
    expect(screen.getByText('告警')).toBeInTheDocument()
    expect(screen.getByText('CPU 使用率')).toBeInTheDocument()
    expect(screen.getByText('内存使用率')).toBeInTheDocument()
    expect(screen.getByText('磁盘使用率')).toBeInTheDocument()
    expect(screen.getByText('5 分钟负载')).toBeInTheDocument()
    expect(screen.getByText('桶均值')).toBeInTheDocument()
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

  it('shows an object error state when one side cannot be loaded', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(mockJSONResponse(monitoringInstanceRecord('mi_a', 'Tokyo Edge')))
      .mockResolvedValueOnce(mockJSONResponse(runtimeFacts('mi_a')))
      .mockResolvedValueOnce(mockJSONResponse({ error: 'monitoringInstance not found' }, 404))
      .mockResolvedValueOnce(mockJSONResponse({ error: 'monitoringInstance not found' }, 404))
      .mockResolvedValueOnce(mockJSONResponse({ incident_defaults: {} }))
    vi.stubGlobal('fetch', fetchMock)

    renderMonitoringCompare('/monitoring/compare?id=mi_a&id=mi_missing')

    const errBox = await screen.findByRole('alert', { name: 'B 监控实例不可用' })
    expect(screen.getByRole('heading', { name: '监控对比' })).toBeInTheDocument()
    expect(within(errBox).getByText('监控实例不存在')).toBeInTheDocument()
    expect(within(errBox).getByRole('link', { name: '重选' })).toHaveAttribute('href', '/monitoring')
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
      .mockResolvedValueOnce(mockJSONResponse({ incident_defaults: {} }))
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

    await screen.findByRole('link', { name: 'A Tokyo Edge，打开详情' })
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
      if (path === '/api/monitoring-instances/mi_a/runtime-facts?window=24h&projection=detail') return mockJSONResponse(runtimeFacts('mi_a'))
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

    const linkA = await screen.findByRole('link', { name: 'A Tokyo Edge，打开详情' })
    const linkB = await screen.findByRole('link', { name: 'B Osaka Core，打开详情' })

    expect(linkA).toHaveAttribute('href', '/monitoring/mi_a?return_vps=vps_tokyo_origin')
    expect(linkB).toHaveAttribute('href', '/monitoring/mi_b?return_vps=vps_tokyo_origin')
    expect(linkA.getAttribute('href')).not.toContain('id=')
    expect(linkA.getAttribute('href')).not.toContain('window=')

    fireEvent.click(linkA)

    await waitFor(() => expect(screen.getByRole('link', { name: '返回来源 VPS' })).toBeInTheDocument())
    expect(screen.getByRole('link', { name: '返回来源 VPS' })).toHaveAttribute('href', '/vps/vps_tokyo_origin')
    expect(screen.getByTestId('detail-probe')).toHaveTextContent('/monitoring/mi_a?return_vps=vps_tokyo_origin')
    expect(screen.getByTestId('detail-probe')).not.toHaveTextContent('id=')
    expect(JSON.parse(screen.getByTestId('detail-probe').getAttribute('data-state')!)).toEqual(navState)
    expect(fetchMock).toHaveBeenCalledWith('/api/monitoring-instances/mi_a/runtime-facts?window=24h&projection=detail', {
      signal: expect.any(AbortSignal),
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
    expect(await screen.findByText('近 90d')).toBeInTheDocument()
    await screen.findByRole('link', { name: 'A Tokyo Edge，打开详情' })
    fireEvent.click(screen.getByRole('button', { name: '全部' }))
    expect(await screen.findByText('全部历史')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'A Tokyo Edge，打开详情' })).toHaveAttribute('href', '/monitoring/mi_a?window=all')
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
    const { container } = render(
      <MemoryRouter initialEntries={['/monitoring/compare?id=mi_a&id=mi_b&window=1y']}>
        <Routes>
          <Route path="/monitoring/compare" element={<MonitoringComparePage />} />
        </Routes>
      </MemoryRouter>,
    )
    await screen.findByRole('link', { name: 'A mi_a，打开详情' })
    const cpuRow = container.querySelector('[aria-label="CPU 使用率"]') as HTMLElement
    const memRow = container.querySelector('[aria-label="内存使用率"]') as HTMLElement
    await waitFor(() => {
      const vals = cpuRow.querySelectorAll('.cmp-read-val')
      expect(vals[0]).toHaveTextContent('22.0%')
      expect(vals[1]).toHaveTextContent(/^—$/)
    })
    expect(memRow.querySelectorAll('.cmp-read-val')[0]).toHaveTextContent('48.0%')

    const slider = within(cpuRow).getByRole('slider')
    fireEvent.keyDown(slider, { key: 'End' })
    await waitFor(() => {
      const vals = cpuRow.querySelectorAll('.cmp-read-val')
      expect(vals[0]).toHaveTextContent('98.0%')
      expect(vals[1]).toHaveTextContent('98.0%')
    })
    fireEvent.keyDown(slider, { key: 'Escape' })
    await waitFor(() => {
      const vals = cpuRow.querySelectorAll('.cmp-read-val')
      expect(vals[0]).toHaveTextContent('22.0%')
      expect(vals[1]).toHaveTextContent(/^—$/)
    })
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
  it('shows aligned hover cursor and readout across the compare board', async () => {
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
        .mockResolvedValueOnce(mockJSONResponse(runtimeFacts('mi_b')))
        .mockResolvedValueOnce(mockJSONResponse({ incident_defaults: {} })),
    )
    const { container } = render(
      <MemoryRouter initialEntries={['/monitoring/compare?id=mi_a&id=mi_b']}>
        <Routes>
          <Route path="/monitoring/compare" element={<MonitoringComparePage />} />
        </Routes>
      </MemoryRouter>,
    )
    await screen.findByRole('link', { name: 'A Tokyo Edge，打开详情' })
    await screen.findByRole('link', { name: 'B Osaka Core，打开详情' })
    const slider = await screen.findByRole('slider', { name: /CPU.*双主机对比曲线/ })
    await waitFor(() => expect(Number(slider.getAttribute('aria-valuemax'))).toBeGreaterThan(0))
    fireEvent.keyDown(slider, { key: 'Home' })
    await waitFor(() => expect(container.querySelector('.cmp-cursor')).not.toBeNull())
    expect(slider).toHaveAttribute('aria-valuenow', '0')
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
    expect(screen.getByText('不能将同一台监控实例与自身对比，请选择两台不同的主机。')).toBeInTheDocument()
    expect(fetchMock).not.toHaveBeenCalled()

    renderMonitoringCompare('/monitoring/compare?id=mi_a&id=mi_a&id=mi_b')
    expect(await screen.findByRole('link', { name: 'A Tokyo Edge，打开详情' })).toBeInTheDocument()
    expect(await screen.findByRole('link', { name: 'B Osaka Core，打开详情' })).toBeInTheDocument()
  })

  it('retries identity and runtime independently and keeps loaded facts mounted', async () => {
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

    const { container } = render(
      <MemoryRouter initialEntries={['/monitoring/compare?id=mi_a&id=mi_b']}>
        <Routes>
          <Route path="/monitoring/compare" element={<MonitoringComparePage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => {
      expect(screen.getByRole('link', { name: 'A Tokyo Edge，打开详情' })).toBeInTheDocument()
      expect(screen.getByRole('alert', { name: 'B 监控实例不可用' })).toBeInTheDocument()
    })
    const cpuRow = container.querySelector('[aria-label="CPU 使用率"]') as HTMLElement
    expect(within(cpuRow).getByText('读取失败')).toBeInTheDocument()

    // Runtime retry: the healthy identity stays mounted and is not re-read.
    runtimeAFails = false
    fireEvent.click(within(cpuRow).getByRole('button', { name: '重试' }))
    expect(await within(cpuRow).findByText('读取中…')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'A Tokyo Edge，打开详情' })).toBeInTheDocument()
    await waitFor(() => expect(pendingRuntimeA.release).toBeDefined())
    await act(async () => { pendingRuntimeA.release?.() })
    await waitFor(() => expect(within(cpuRow).getAllByText('22.0%')).toHaveLength(2))
    expect(callCount('/api/monitoring-instances/mi_a')).toBe(1)
    expect(callCount('/api/monitoring-instances/mi_a/runtime-facts?window=24h')).toBe(2)

    // Identity retry: the already loaded runtime snapshot is reused, not re-read.
    identityBFails = false
    const errB = screen.getByRole('alert', { name: 'B 监控实例不可用' })
    fireEvent.click(within(errB).getByRole('button', { name: '重试' }))
    expect(await screen.findByRole('link', { name: 'B Osaka Core，打开详情' })).toBeInTheDocument()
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

    await screen.findByRole('link', { name: 'A Tokyo Edge，打开详情' })

    // Shared load row uses a single Y-axis scale derived from both hosts and updates when secondary lines are toggled.
    const loadRow = container.querySelector('[aria-label="5 分钟负载"]') as HTMLElement
    expect(loadRow).toBeTruthy()
    const topTick = loadRow.querySelector('.cmp-y-tick--top')
    expect(topTick?.textContent).toBeTruthy()
    expect(Number(topTick!.textContent)).toBeGreaterThanOrEqual(10)

    // Moving the shared slider syncs both A and B readouts and applies user settings thresholds.
    const cpuRow = container.querySelector('[aria-label="CPU 使用率"]') as HTMLElement
    expect(within(cpuRow).getByText('告警 70% · 严重 90%')).toBeInTheDocument()
    const slider = within(cpuRow).getByRole('slider')
    fireEvent.keyDown(slider, { key: 'Home' })
    await waitFor(() => {
      const vals = cpuRow.querySelectorAll('.cmp-read-val')
      expect(vals[0]).toHaveTextContent('55.0%')
      expect(vals[1]).toHaveTextContent('66.0%')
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

    const { container } = render(
      <MemoryRouter initialEntries={['/monitoring/compare?id=mi_a&id=mi_b']}>
        <Routes>
          <Route path="/monitoring/compare" element={<MonitoringComparePage />} />
        </Routes>
      </MemoryRouter>,
    )
    await screen.findByRole('link', { name: 'A Tokyo Edge，打开详情' })
    const cpuRow = container.querySelector('[aria-label="CPU 使用率"]') as HTMLElement
    const slider = within(cpuRow).getByRole('slider')
    // Wait until both A and B runtime-facts settle so scopeKey does not reset pinnedAt mid-assertion.
    await waitFor(() => {
      const vals = cpuRow.querySelectorAll('.cmp-read-val')
      expect(vals[0]).toHaveTextContent(formatPercent(22))
      expect(vals[1]).toHaveTextContent(formatPercent(33))
    })

    // 08:00 is outside B's snapshot: B must not show its earliest bucket.
    fireEvent.keyDown(slider, { key: 'Home' })
    await waitFor(() => {
      expect(within(cpuRow).getByText(formatPercent(55))).toBeInTheDocument()
      expect(within(cpuRow).getByText('无对应数据')).toBeInTheDocument()
    })
    expect(within(cpuRow).queryByText(formatPercent(66))).not.toBeInTheDocument()
    expect(screen.getAllByText('无对应数据')).toHaveLength(4)

    // Sorted union: 08:00 (A), 08:04 (B), 08:05 (A -> maps into B's 08:04 bucket), 08:09 (B)
    fireEvent.keyDown(slider, { key: 'ArrowRight' })
    fireEvent.keyDown(slider, { key: 'ArrowRight' })
    await waitFor(() => {
      const vals = cpuRow.querySelectorAll('.cmp-read-val')
      expect(vals[0]).toHaveTextContent(formatPercent(22))
      expect(vals[1]).toHaveTextContent(formatPercent(66))
    })
    const legend = container.querySelector('.cmp-head-legend')!
    expect(legend.getAttribute('data-actual-a')).toBe('2026-05-15T08:05:00Z')
    expect(legend.getAttribute('data-actual-b')).toBe('2026-05-15T08:04:00Z')
    expect(screen.queryByText('无对应数据')).not.toBeInTheDocument()

    fireEvent.keyDown(slider, { key: 'Escape' })
    await waitFor(() => {
      const vals = cpuRow.querySelectorAll('.cmp-read-val')
      expect(vals[0]).toHaveTextContent(formatPercent(22))
      expect(vals[1]).toHaveTextContent(formatPercent(33))
    })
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

    const { container } = render(
      <MemoryRouter initialEntries={['/monitoring/compare?id=mi_a&id=mi_b']}>
        <Routes>
          <Route path="/monitoring/compare" element={<MonitoringComparePage />} />
        </Routes>
      </MemoryRouter>,
    )
    await screen.findByRole('link', { name: 'A Tokyo Edge，打开详情' })
    const cpuRow = container.querySelector('[aria-label="CPU 使用率"]') as HTMLElement
    const slider = within(cpuRow).getByRole('slider')
    await waitFor(() => {
      const vals = cpuRow.querySelectorAll('.cmp-read-val')
      expect(vals[0]).toHaveTextContent(formatPercent(22))
      expect(vals[1]).toHaveTextContent(formatPercent(33))
    })

    // Sorted union: 08:00:00.100100Z (A only), 08:00:00.100900Z (B+A), 08:05:00.100100Z (A+B), 08:05:00.100900Z (B+A)
    fireEvent.keyDown(slider, { key: 'Home' })
    await waitFor(() => {
      expect(within(cpuRow).getByText(formatPercent(55))).toBeInTheDocument()
      expect(within(cpuRow).getByText('无对应数据')).toBeInTheDocument()
    })
    fireEvent.keyDown(slider, { key: 'ArrowRight' })
    await waitFor(() => {
      const vals = cpuRow.querySelectorAll('.cmp-read-val')
      expect(vals[0]).toHaveTextContent(formatPercent(55))
      expect(vals[1]).toHaveTextContent(formatPercent(66))
    })
    fireEvent.keyDown(slider, { key: 'ArrowRight' })
    await waitFor(() => {
      const vals = cpuRow.querySelectorAll('.cmp-read-val')
      expect(vals[0]).toHaveTextContent(formatPercent(22))
      expect(vals[1]).toHaveTextContent(formatPercent(66))
    })
    fireEvent.keyDown(slider, { key: 'ArrowRight' })
    await waitFor(() => {
      const vals = cpuRow.querySelectorAll('.cmp-read-val')
      expect(vals[0]).toHaveTextContent(formatPercent(22))
      expect(vals[1]).toHaveTextContent(formatPercent(33))
    })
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
    expect(await screen.findByRole('link', { name: 'A New Node C，打开详情' })).toBeInTheDocument()
    expect(await screen.findByRole('link', { name: 'B New Node D，打开详情' })).toBeInTheDocument()

    await act(async () => {
      resolveOldA?.(mockJSONResponse(monitoringInstanceRecord('mi_old_a', 'Stale Node A')))
      resolveOldB?.(mockJSONResponse(monitoringInstanceRecord('mi_old_b', 'Stale Node B')))
      resolveOldFactsA?.(mockJSONResponse(runtimeFacts('mi_old_a')))
      resolveOldFactsB?.(mockJSONResponse(runtimeFacts('mi_old_b')))
    })

    expect(screen.getByRole('link', { name: 'A New Node C，打开详情' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'B New Node D，打开详情' })).toBeInTheDocument()
    expect(screen.queryByText(/Stale Node/)).not.toBeInTheDocument()
  })
})
