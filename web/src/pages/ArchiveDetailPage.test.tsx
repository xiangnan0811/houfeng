import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { StrictMode } from 'react'
import { createMemoryRouter, MemoryRouter, Route, RouterProvider, Routes, useLocation } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { ArchiveDetailPage } from './ArchiveDetailPage'
import type { SubscriptionRecord, VPSAssetRecord, VPSTimeline } from '../lib/types'

function mockJSONResponse(body: unknown, status = 200) {
  return {
    ok: status >= 200 && status < 300,
    status,
    text: async () => JSON.stringify(body),
  } as Response
}

function stubArchiveFetch(fetchArchive: (url: string, init?: RequestInit) => Promise<Response>) {
  vi.stubGlobal('fetch', (url: string, init?: RequestInit) => {
    if (/\/(followups|service-associations|domain-associations)$/.test(url) || url === '/api/services' || url === '/api/domains') {
      return Promise.resolve(mockJSONResponse([]))
    }
    return fetchArchive(url, init)
  })
}

const archivedVPS: VPSAssetRecord = {
  vps_id: 'vps_archived',
  display_name: 'Tokyo Retired',
  provider_id: 'pv_001',
  provider_name: 'Hetzner',
  product_name: 'cx22',
  order_ref: 'ord-archived',
  country: 'JP',
  region: 'Kanto',
  city: 'Tokyo',
  datacenter: 'nrt',
  ipv4: '192.0.2.44',
  ipv6: '2001:db8::44',
  ssh_host: '192.0.2.44',
  ssh_port: 22,
  ssh_user: 'root',
  os_name: 'Debian',
  virtualization: 'kvm',
  lifecycle_status: 'archived',
  usage_tags: ['闲置'],
  renewal_decision: 'cancel',
  importance: 'normal',
  labels: ['retired'],
  note: 'provider quality evidence',
  active_monitoring_instance_link_count: 0,
  running_monitoring_instance_count: 0,
  running_target_count: 0,
  created_at: '2026-01-01T08:00:00Z',
  updated_at: '2026-05-09T08:00:00Z',
  archived_at: '2026-05-09T08:00:00Z',
}

const subscription: SubscriptionRecord = {
  subscription_id: 'sub_archived',
  vps_id: 'vps_archived',
  price: 24,
  currency: 'USD',
  billing_cycle: 'monthly',
  billing_months: 1,
  billing_period_unit: 'month',
  billing_period_length: 1,
  monthly_price: 24,
  started_at: '2026-01-01',
  renew_at: '2026-05-01',
  auto_renew: false,
  auto_renew_cancelled: true,
  renewal_mode: 'auto_cancelled',
  status: 'cancelled',
  payment_method: 'card',
  note: 'cancelled after outage',
  created_at: '2026-01-01T08:00:00Z',
  updated_at: '2026-05-09T08:00:00Z',
}

const archiveReview = {
  vps: archivedVPS,
  subscriptions: [{
    record: subscription,
    role: 'inactive',
    recommended_action: 'read_only_history',
    message: '历史订阅只读保留。',
  }],
  monitoring_instance_links: [{
    monitoring_instance_id: 'mi_archived',
    display_name: 'Tokyo Agent History',
    group: 'legacy',
    region: 'Kanto',
    city: 'Tokyo',
    provider: 'Hetzner',
    lifecycle_status: '已退役',
    monitoring_status: '暂停',
    binding_status: '已绑定',
    current_health_status: '关注',
    last_heartbeat_at: '2026-05-08T08:00:00Z',
    last_sync_at: '2026-05-08T08:05:00Z',
    current_active_incident_count: 0,
    current_primary_issue_summary: 'historical packet loss',
    linked_at: '2026-01-02T08:00:00Z',
    note: 'agent history',
  }],
  services: [{
    service_id: 'svc_archived',
    vps_id: 'vps_archived',
    target_id: 'tg_archived',
    name: 'Legacy API',
    service_type: 'api',
    status: 'retired',
    url: 'https://legacy.example.test',
    port: 443,
    labels: ['legacy'],
    note: 'retired endpoint',
    created_at: '2026-01-02T08:00:00Z',
    updated_at: '2026-05-09T08:00:00Z',
  }],
  domains: [{
    domain_id: 'dom_archived',
    vps_id: 'vps_archived',
    service_id: 'svc_archived',
    target_id: 'tg_archived',
    domain_name: 'legacy.example.test',
    purpose: 'legacy api',
    status: 'retired',
    registrar: 'Cloudflare',
    expires_at: '2026-09-01',
    auto_renew: false,
    https_enabled: true,
    labels: ['legacy'],
    note: 'retired domain',
    created_at: '2026-01-02T08:00:00Z',
    updated_at: '2026-05-09T08:00:00Z',
  }],
  target_links: [{
    target_id: 'tg_archived',
    name: 'Legacy API Target',
    run_status: '已归档',
    service_ids: ['svc_archived'],
    domain_ids: ['dom_archived'],
    last_linked_at: '2026-05-09T08:00:00Z',
  }],
  warnings: [],
  blockers: ['VPS 已归档，只能在归档详情页只读查看或执行受控恢复。'],
  blocker_details: [],
  eligible: false,
}

const timeline: VPSTimeline = {
  vps_id: 'vps_archived',
  renewal_decisions: [{
    decision_id: 'rd_001',
    vps_id: 'vps_archived',
    from_decision: 'keep',
    to_decision: 'cancel',
    reason: 'network quality regression',
    decided_at: '2026-05-01T08:00:00Z',
    created_at: '2026-05-01T08:00:00Z',
  }],
  price_histories: [{
    price_history_id: 'ph_001',
    subscription_id: 'sub_archived',
    vps_id: 'vps_archived',
    from_price: 20,
    to_price: 24,
    from_currency: 'USD',
    to_currency: 'USD',
    from_billing_cycle: 'monthly',
    to_billing_cycle: 'monthly',
    from_billing_months: 1,
    to_billing_months: 1,
    from_monthly_price: 20,
    to_monthly_price: 24,
    from_auto_renew: true,
    to_auto_renew: false,
    from_auto_renew_cancelled: false,
    to_auto_renew_cancelled: true,
    from_status: 'active',
    to_status: 'cancelled',
    changed_at: '2026-05-01T08:00:00Z',
    created_at: '2026-05-01T08:00:00Z',
  }],
  ip_histories: [{
    ip_history_id: 'iph_001',
    vps_id: 'vps_archived',
    from_ipv4: '192.0.2.1',
    to_ipv4: '192.0.2.44',
    from_ipv6: '',
    to_ipv6: '2001:db8::44',
    changed_at: '2026-02-01T08:00:00Z',
    created_at: '2026-02-01T08:00:00Z',
  }],
  spec_snapshots: [{
    snapshot_id: 'spec_001',
    vps_id: 'vps_archived',
    product_name: 'cx22',
    ssh_host: '192.0.2.44',
    ssh_port: 22,
    ssh_user: 'root',
    os_name: 'Debian',
    virtualization: 'kvm',
    captured_at: '2026-03-01T08:00:00Z',
    created_at: '2026-03-01T08:00:00Z',
  }],
  experience_logs: [{
    experience_log_id: 'elog_001',
    vps_id: 'vps_archived',
    category: 'network',
    severity: 'warning',
    summary: '晚高峰网络质量明显下降',
    details: '连续三周 TCP probe 抖动，最终决定不再续费。',
    occurred_at: '2026-04-30T08:00:00Z',
    created_at: '2026-04-30T08:00:00Z',
  }],
}

function PathProbe() {
  const location = useLocation()
  return (
    <div data-testid="path-probe" data-state={JSON.stringify(location.state ?? null)}>
      {location.pathname}
    </div>
  )
}

function LocationStateProbe() {
  const location = useLocation()
  return (
    <div data-testid="location-state" data-state={JSON.stringify(location.state ?? null)}>
      {location.pathname}
    </div>
  )
}

describe('ArchiveDetailPage', () => {
  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('renders archived VPS history and allows post-archive follow-up without legacy cancellation controls', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(mockJSONResponse(archiveReview))
      .mockResolvedValueOnce(mockJSONResponse(timeline))
      .mockResolvedValueOnce(mockJSONResponse([subscription]))
    stubArchiveFetch(fetchMock)

    render(
      <MemoryRouter initialEntries={['/archive/vps_archived']}>
        <Routes>
          <Route path="/archive/:vpsId" element={<ArchiveDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByRole('heading', { name: /Tokyo Retired/ })).toBeInTheDocument())


    const userRecords = screen.getByRole('list', { name: '使用记录' })
    expect(within(userRecords).getByText('晚高峰网络质量明显下降')).toBeInTheDocument()
    expect(within(userRecords).getByText('连续三周 TCP probe 抖动，最终决定不再续费。')).toBeInTheDocument()
    const summary = screen.getByLabelText('归档服役生命线')
    expect(within(summary).getByText(/4 个月 \d+ 天/)).toBeInTheDocument()
    expect(within(summary).getByText('USD 24.00/月')).toBeInTheDocument()
    expect(within(summary).getByTitle('自动续费尚未确认关闭')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('tab', { name: /服务与域名/ }))
    expect(screen.getByRole('heading', { name: '服务' })).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: '域名' })).toBeInTheDocument()
    expect(screen.getByText('Legacy API')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('tab', { name: /监控与探测/ }))
    expect(within(screen.getByRole('heading', { name: '历史监控实例' }).closest('section')!).getByText('Tokyo Agent History')).toBeInTheDocument()
    expect(within(screen.getByRole('heading', { name: '历史入口探测' }).closest('section')!).getByText('Legacy API Target')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('tab', { name: /时间线/ }))
    const lifetime = screen.getByRole('tabpanel')
    const entries = within(lifetime).getAllByRole('listitem').map((item) => item.textContent ?? '')
    expect(entries).toHaveLength(4)
    expect(entries[0]).toContain('network quality regression')
    expect(entries[3]).toContain('192.0.2.1')
    expect(screen.getByRole('button', { name: '恢复管理' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /取消\/退役工作台|处理残留|受控归档/ })).not.toBeInTheDocument()

    expect(fetchMock).toHaveBeenNthCalledWith(1, '/api/vps/vps_archived/archive-review', {
      headers: { Accept: 'application/json' },
      cache: 'no-store',
      credentials: 'include',
    })
    expect(fetchMock).toHaveBeenNthCalledWith(2, '/api/vps/vps_archived/timeline', {
      headers: { Accept: 'application/json' },
      cache: 'no-store',
      credentials: 'include',
    })
    expect(fetchMock).toHaveBeenNthCalledWith(3, '/api/subscriptions?vps_id=vps_archived&sort=renew_at&order=asc&asset_scope=all', {
      headers: { Accept: 'application/json' },
      cache: 'no-store',
      credentials: 'include',
    })
  })

  it('redirects non-archived assets away from archive detail', async () => {
    const activeReview = {
      ...archiveReview,
      vps: {
        ...archivedVPS,
        vps_id: 'vps_active',
        display_name: 'Tokyo Active',
        lifecycle_status: 'active',
        archived_at: null,
      },
      blockers: [],
      eligible: true,
    }
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(mockJSONResponse(activeReview))
    stubArchiveFetch(fetchMock)
    const inventoryState = {
      vpsInventoryHref: '/vps?workspace=ledger&q=Tokyo&selected=vps_active',
      extraProvenance: 'keep-me',
    }

    render(
      <MemoryRouter initialEntries={[{ pathname: '/archive/vps_active', state: inventoryState }]}>
        <Routes>
          <Route path="/archive/:vpsId" element={<ArchiveDetailPage />} />
          <Route path="/vps/:vpsId" element={<PathProbe />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByTestId('path-probe')).toHaveTextContent('/vps/vps_active'))
    expect(screen.getByTestId('path-probe')).toHaveAttribute('data-state', JSON.stringify(inventoryState))
    expect(fetchMock).toHaveBeenCalledTimes(1)
    expect(fetchMock).toHaveBeenNthCalledWith(1, '/api/vps/vps_active/archive-review', {
      headers: { Accept: 'application/json' },
      cache: 'no-store',
      credentials: 'include',
    })
  })

  it('restores an archived VPS through the controlled restore API and returns to the VPS detail route', async () => {
    const restored = { ...archivedVPS, lifecycle_status: 'active', usage_tags: ['闲置'], archived_at: null }
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(mockJSONResponse(archiveReview))
      .mockResolvedValueOnce(mockJSONResponse(timeline))
      .mockResolvedValueOnce(mockJSONResponse([subscription]))
      .mockResolvedValueOnce(mockJSONResponse(restored))
    stubArchiveFetch(fetchMock)
    const inventoryState = {
      vpsInventoryHref: '/vps?workspace=ledger&q=Tokyo&selected=vps_archived',
      extraProvenance: 'keep-me',
    }

    render(
      <MemoryRouter initialEntries={[{ pathname: '/archive/vps_archived', state: inventoryState }]}>
        <Routes>
          <Route path="/archive/:vpsId" element={<ArchiveDetailPage />} />
          <Route path="/vps/:vpsId" element={<PathProbe />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByRole('heading', { name: /Tokyo Retired/ })).toBeInTheDocument())
    fireEvent.click(screen.getByRole('button', { name: '恢复管理' }))
    const dialog = screen.getByRole('alertdialog', { name: '确认恢复归档 VPS' })
    expect(within(dialog).getByText('恢复后进入闲置状态，关联订阅、监控、服务、域名和历史记录保持不变。')).toBeInTheDocument()
    fireEvent.change(within(dialog).getByLabelText('恢复原因'), { target: { value: '重新评估用途' } })
    fireEvent.click(within(dialog).getByRole('button', { name: '确认恢复' }))

    await waitFor(() => expect(screen.getByTestId('path-probe')).toHaveTextContent('/vps/vps_archived'))
    expect(screen.getByTestId('path-probe')).toHaveAttribute('data-state', JSON.stringify(inventoryState))
    expect(fetchMock).toHaveBeenCalledWith('/api/vps/vps_archived/restore-from-archive', expect.objectContaining({
      method: 'POST',
      body: JSON.stringify({ reason: '重新评估用途' }),
    }))
  })

  it('keeps review content visible when auxiliary timeline or subscriptions fail and allows independent retry', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(mockJSONResponse(archiveReview))
      .mockResolvedValueOnce(mockJSONResponse({ error: 'timeline timeout' }, 504))
      .mockResolvedValueOnce(mockJSONResponse({ error: 'subscription failure' }, 500))
    stubArchiveFetch(fetchMock)

    render(
      <MemoryRouter initialEntries={['/archive/vps_archived']}>
        <Routes>
          <Route path="/archive/:vpsId" element={<ArchiveDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent('timeline timeout'))
    expect(screen.getByRole('button', { name: '重试' })).toBeInTheDocument()
    fireEvent.click(screen.getByRole('tab', { name: /服务与域名/ }))
    expect(screen.getByText('Legacy API')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('tab', { name: /监控与探测/ }))
    expect(screen.getByText('Tokyo Agent History')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('tab', { name: /账单/ }))
    expect(screen.getByText(/实时账单加载失败/)).toBeInTheDocument()
    const subRegion = screen.getByRole('tabpanel')
    fetchMock.mockResolvedValueOnce(mockJSONResponse([subscription]))
    fireEvent.click(within(subRegion).getByRole('button', { name: '重试' }))
    await waitFor(() => expect(within(subRegion).getByText('USD 24.00/月')).toBeInTheDocument())
    expect(fetchMock).toHaveBeenCalledTimes(4)
    expect(fetchMock).toHaveBeenNthCalledWith(4, '/api/subscriptions?vps_id=vps_archived&sort=renew_at&order=asc&asset_scope=all', {
      headers: { Accept: 'application/json' },
      cache: 'no-store',
      credentials: 'include',
    })
  })

  it('retains review snapshot subscriptions when listSubscriptions fails and only replaces on success', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(mockJSONResponse(archiveReview))
      .mockResolvedValueOnce(mockJSONResponse(timeline))
      .mockResolvedValueOnce(mockJSONResponse({ error: 'network down' }, 503))
    stubArchiveFetch(fetchMock)

    render(
      <MemoryRouter initialEntries={['/archive/vps_archived']}>
        <Routes>
          <Route path="/archive/:vpsId" element={<ArchiveDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByRole('heading', { name: /Tokyo Retired/ })).toBeInTheDocument())
    fireEvent.click(screen.getByRole('tab', { name: /账单/ }))
    // Retains snapshot data
    const subRegion = screen.getByRole('tabpanel')
    expect(within(subRegion).getByText('USD 24.00/月')).toBeInTheDocument()
    expect(screen.getByText(/暂显示归档快照/)).toBeInTheDocument()

    // Successful retry replacing with empty
    fetchMock.mockResolvedValueOnce(mockJSONResponse([]))
    fireEvent.click(within(subRegion).getByRole('button', { name: '重试' }))

    await waitFor(() => expect(within(subRegion).getByText('暂无历史账单')).toBeInTheDocument())
  })

  it('keeps restore modal open on restore failure and allows retry to succeed', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(mockJSONResponse(archiveReview))
      .mockResolvedValueOnce(mockJSONResponse(timeline))
      .mockResolvedValueOnce(mockJSONResponse([subscription]))
      .mockResolvedValueOnce(mockJSONResponse({ error: 'restore conflict' }, 409))
      .mockResolvedValueOnce(mockJSONResponse({ ...archivedVPS, lifecycle_status: 'active', usage_tags: ['闲置'] }))
    stubArchiveFetch(fetchMock)
    const inventoryState = {
      vpsInventoryHref: '/vps?workspace=ledger&q=Tokyo&selected=vps_archived',
      extraProvenance: 'keep-me',
    }

    const { unmount } = render(
      <MemoryRouter initialEntries={[{ pathname: '/archive/vps_archived', state: inventoryState }]}>
        <LocationStateProbe />
        <Routes>
          <Route path="/archive/:vpsId" element={<ArchiveDetailPage />} />
          <Route path="/vps/:vpsId" element={<PathProbe />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByRole('heading', { name: /Tokyo Retired/ })).toBeInTheDocument())
    fireEvent.click(screen.getByRole('button', { name: '恢复管理' }))
    const dialog = screen.getByRole('alertdialog', { name: '确认恢复归档 VPS' })
    const confirmBtn = within(dialog).getByRole('button', { name: '确认恢复' })
    fireEvent.change(within(dialog).getByLabelText('恢复原因'), { target: { value: '重新评估用途' } })

    fireEvent.click(confirmBtn)
    await waitFor(() => expect(within(dialog).getByText('restore conflict')).toBeInTheDocument())
    expect(screen.queryByTestId('path-probe')).not.toBeInTheDocument()
    expect(screen.getByTestId('location-state')).toHaveTextContent('/archive/vps_archived')
    expect(screen.getByTestId('location-state')).toHaveAttribute('data-state', JSON.stringify(inventoryState))

    // Now test retry
    fireEvent.click(confirmBtn)
    await waitFor(() => expect(screen.getByTestId('path-probe')).toHaveTextContent('/vps/vps_archived'))
    expect(screen.getByTestId('path-probe')).toHaveAttribute('data-state', JSON.stringify(inventoryState))
    expect(fetchMock).toHaveBeenCalledTimes(5)

    // Unmount safely without late errors
    unmount()
  })
  it('does not let a pending restore navigate a later visit to the same archive', async () => {
    let finishRestore!: (response: Response) => void
    const pendingRestore = new Promise<Response>((resolve) => { finishRestore = resolve })
    stubArchiveFetch(vi.fn((url: string) => {
      if (url.endsWith('/restore-from-archive')) return pendingRestore
      if (url.endsWith('/archive-review')) return Promise.resolve(mockJSONResponse(archiveReview))
      if (url.endsWith('/timeline')) return Promise.resolve(mockJSONResponse(timeline))
      return Promise.resolve(mockJSONResponse([subscription]))
    }))
    const router = createMemoryRouter([
      { path: '/archive/:vpsId', element: <ArchiveDetailPage /> },
      { path: '/elsewhere', element: <p>Elsewhere</p> },
      { path: '/vps/:vpsId', element: <PathProbe /> },
    ], { initialEntries: ['/archive/vps_archived'] })
    render(<RouterProvider router={router} />)
    await screen.findByRole('button', { name: '恢复管理' })
    fireEvent.click(screen.getByRole('button', { name: '恢复管理' }))
    fireEvent.click(screen.getByRole('button', { name: '确认恢复' }))
    await act(async () => { await router.navigate('/elsewhere') })
    await act(async () => { await router.navigate('/archive/vps_archived') })
    await screen.findByRole('button', { name: '恢复管理' })
    await act(async () => { finishRestore(mockJSONResponse({ ...archivedVPS, lifecycle_status: 'active', usage_tags: ['闲置'] })) })
    expect(router.state.location.pathname).toBe('/archive/vps_archived')
    expect(screen.getByRole('button', { name: '恢复管理' })).toBeInTheDocument()
  })

  it('ignores the obsolete StrictMode review without starting its auxiliary reads', async () => {
    let finishOldReview!: (response: Response) => void
    const oldReview = new Promise<Response>((resolve) => { finishOldReview = resolve })
    let reviews = 0
    const fetchMock = vi.fn((url: string) => {
      if (url.endsWith('/archive-review')) {
        reviews += 1
        return reviews === 1 ? oldReview : Promise.resolve(mockJSONResponse(archiveReview))
      }
      if (url.endsWith('/timeline')) return Promise.resolve(mockJSONResponse(timeline))
      return Promise.resolve(mockJSONResponse([subscription]))
    })
    stubArchiveFetch(fetchMock)
    render(<StrictMode><MemoryRouter initialEntries={['/archive/vps_archived']}>
      <Routes><Route path="/archive/:vpsId" element={<ArchiveDetailPage />} /></Routes>
    </MemoryRouter></StrictMode>)
    await screen.findByRole('button', { name: '恢复管理' })
    await act(async () => { finishOldReview(mockJSONResponse({ ...archiveReview, vps: { ...archivedVPS, display_name: 'obsolete identity' } })) })
    expect(screen.queryByText('obsolete identity')).not.toBeInTheDocument()
    expect(fetchMock.mock.calls.filter(([url]) => url.endsWith('/timeline'))).toHaveLength(1)
  })

})
