import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { Link, MemoryRouter, Route, Routes, useLocation } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { VPSPage } from './VPSPage'

function LocationProbe() {
  const location = useLocation()
  return (
    <span data-testid="location" data-state={JSON.stringify(location.state)}>
      {location.pathname}{location.search}
    </span>
  )
}

function mockJSONResponse(body: unknown, status = 200) {
  return {
    ok: status >= 200 && status < 300,
    status,
    text: async () => JSON.stringify(body),
  } as Response
}

const provider = {
  provider_id: 'pv_001',
  name: 'Hetzner',
  website: '',
  panel_url: '',
  account_hint: '',
  country: 'DE',
  note: '',
  rating: null,
  labels: [],
  created_at: '2026-05-09T08:00:00Z',
  updated_at: '2026-05-09T08:00:00Z',
}

const vps = {
  vps_id: 'vps_001',
  display_name: 'Tokyo Edge',
  provider_id: 'pv_001',
  provider_name: 'Hetzner',
  product_name: 'cx22',
  order_ref: 'ord-1',
  country: 'JP',
  region: 'Kanto',
  city: 'Tokyo',
  datacenter: 'nrt',
  ipv4: '192.0.2.1',
  ipv6: '',
  ssh_host: '192.0.2.1',
  ssh_port: 22,
  ssh_user: 'root',
  os_name: 'Debian',
  virtualization: 'kvm',
  lifecycle_status: 'active',
  usage_tags: ['自定义应用'],
  renewal_decision: 'keep',
  importance: 'normal',
  labels: ['edge'],
  note: '',
  active_monitoring_instance_link_count: 1,
  running_monitoring_instance_count: 0,
  running_target_count: 0,
  ip_quality_summary: {
    vps_id: 'vps_001',
    observed_at: '2026-06-08T12:00:00Z',
    ip_address: '192.0.2.1',
    ip_version: 4,
    status: 'success',
    risk_level: 'low',
    use_region_code: 'JP',
    use_region_name: 'Japan',
    asn: 'AS64500',
    organization: 'Example Transit',
    stale: false,
    ambiguous: false,
    assignment_mode: 'link',
    provider_count: 2,
    unlockable_count: 1,
  },
  created_at: '2026-05-09T08:00:00Z',
  updated_at: '2026-05-09T08:00:00Z',
  archived_at: null,
}

const missingFactsVPS = {
  ...vps,
  vps_id: 'vps_missing',
  display_name: 'Osaka Missing',
  provider_id: null,
  provider_name: '',
  product_name: '',
  country: '',
  region: '',
  city: '',
  ipv4: '',
  ssh_host: '',
  usage_tags: ['unknown'],
  renewal_decision: 'unreviewed',
  active_monitoring_instance_link_count: 0,
  running_monitoring_instance_count: 0,
  running_target_count: 0,
  ip_quality_summary: null,
}

const subscription = {
  subscription_id: 'sub_001',
  vps_id: 'vps_001',
  price: 12,
  currency: 'USD',
  billing_cycle: 'monthly',
  billing_months: 1,
  monthly_price: 12,
  started_at: '2026-05-01',
  renew_at: '2026-05-20',
  auto_renew: true,
  auto_renew_cancelled: false,
  status: 'active',
  payment_method: 'card',
  note: '',
  created_at: '2026-05-09T08:00:00Z',
  updated_at: '2026-05-09T08:00:00Z',
}

describe('VPSPage', () => {
  afterEach(() => {
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
    localStorage.clear()
  })

  function mockInventory(rows: unknown[] = [vps, missingFactsVPS], subscriptions: unknown[] = [subscription]) {
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      if (url === '/api/vps' && !init?.method) return mockJSONResponse(rows)
      if (url === '/api/providers') return mockJSONResponse([provider])
      if (url.startsWith('/api/subscriptions?')) return mockJSONResponse(subscriptions)
      throw new Error('Unexpected request: ' + url)
    })
    vi.stubGlobal('fetch', fetchMock)
    return fetchMock
  }

  function mount(entry = '/vps') {
    return render(
      <MemoryRouter initialEntries={[entry]}>
        <LocationProbe />
        <Routes>
          <Route path="/vps" element={<VPSPage />} />
          <Route path="/vps/:vpsId" element={<h1>VPS 管理详情</h1>} />
        </Routes>
      </MemoryRouter>,
    )
  }

  function currentQuery() {
    const location = screen.getByTestId('location').textContent ?? ''
    return new URLSearchParams(location.split('?')[1])
  }

  it.each([
    { name: 'missing subscription', body: [], status: 200, fact: '无订阅', missing: true },
    { name: 'subscription without a renewal date', body: [{ ...subscription, renew_at: '' }], status: 200, fact: '无续费日', missing: false },
    { name: 'subscription request failure', body: { error: 'subscription backend unavailable' }, status: 503, fact: '加载失败', missing: false },
  ])('distinguishes pending renewal evidence from $name in the row and accordion', async ({ body, status, fact, missing }) => {
    let resolveSubscriptions!: (response: Response) => void
    const pending = new Promise<Response>((resolve) => { resolveSubscriptions = resolve })
    const fetchMock = mockInventory([vps], [])
    const original = fetchMock.getMockImplementation()!
    fetchMock.mockImplementation((input, init) => String(input).startsWith('/api/subscriptions?')
      ? pending
      : original(input, init))
    mount('/vps?workspace=workbench')
    fireEvent.click(await screen.findByRole('button', { name: '选择 Tokyo Edge' }))
    const row = screen.getByRole('row', { name: /Tokyo Edge/ })
    const accordion = screen.getByRole('region', { name: 'VPS 快速查看' })
    expect(row).toHaveTextContent(/加载/)
    expect(accordion).toHaveTextContent(/加载/)
    expect(screen.getByRole('button', { name: '缺订阅' })).toBeInTheDocument()

    resolveSubscriptions(mockJSONResponse(body, status))
    await waitFor(() => expect(row).toHaveTextContent(fact))
    expect(accordion).toHaveTextContent(fact)
    expect(screen.getByRole('button', { name: missing ? /缺订阅\s*1/ : '缺订阅' })).toBeInTheDocument()
  })

  it('keeps the selected asset, search, filters and unrelated URL context when switching workspaces', async () => {
    mockInventory()
    mount('/vps?workspace=workbench&provider_id=pv_001&q=Tokyo&selected=vps_001&source=renewals')
    await screen.findByRole('button', { name: '选择 Tokyo Edge' })
    fireEvent.click(screen.getByRole('button', { name: '目录视图' }))
    const inspector = screen.getByRole('region', { name: 'VPS 检查器' })
    expect(within(inspector).getByRole('heading', { name: 'Tokyo Edge' })).toBeInTheDocument()
    expect(screen.getByRole('searchbox', { name: '搜索 VPS' })).toHaveValue('Tokyo')
    expect(screen.queryByRole('button', { name: '选择 Osaka Missing' })).not.toBeInTheDocument()
    expect(currentQuery().get('workspace')).toBe('ledger')
    expect(currentQuery().get('selected')).toBe('vps_001')
    expect(currentQuery().get('source')).toBe('renewals')
    expect(currentQuery().get('provider_id')).toBe('pv_001')
    fireEvent.click(screen.getByRole('button', { name: '筛选' }))
    const drawer = await screen.findByRole('dialog', { name: 'VPS 高级筛选' })
    fireEvent.change(within(drawer).getByLabelText('用途'), { target: { value: '自定义应用' } })
    fireEvent.click(within(drawer).getByRole('button', { name: '应用筛选' }))
    expect(currentQuery().get('q')).toBe('Tokyo')
    expect(currentQuery().get('workspace')).toBe('ledger')
    expect(currentQuery().get('source')).toBe('renewals')
    fireEvent.click(screen.getByRole('button', { name: '表格视图' }))
    expect(screen.getByRole('button', { name: '选择 Tokyo Edge' })).toHaveAttribute('aria-pressed', 'true')
    expect(currentQuery().get('selected')).toBe('vps_001')
    expect(currentQuery().get('usage_tag')).toBe('自定义应用')
  })

  it('remembers the workspace on a later visit while an explicit URL wins over the preference', async () => {
    mockInventory()
    const first = mount()
    expect(await screen.findByRole('button', { name: '目录视图' })).toHaveAttribute('aria-pressed', 'true')
    fireEvent.click(screen.getByRole('button', { name: '表格视图' }))
    first.unmount()
    const second = mount()
    expect(await screen.findByRole('button', { name: '表格视图' })).toHaveAttribute('aria-pressed', 'true')
    second.unmount()
    mount('/vps?workspace=ledger')
    expect(await screen.findByRole('button', { name: '目录视图' })).toHaveAttribute('aria-pressed', 'true')
  })

  it('selects an asset without navigating and keeps canonical monitoring onboarding available in both workspaces', async () => {
    mockInventory()
    mount('/vps?workspace=ledger')
    fireEvent.click(await screen.findByRole('button', { name: '选择 Tokyo Edge' }))
    expect(currentQuery().get('selected')).toBe('vps_001')
    fireEvent.click(screen.getByRole('button', { name: /未关联/ }))
    expect(screen.queryByRole('button', { name: '选择 Tokyo Edge' })).not.toBeInTheDocument()
    fireEvent.click(await screen.findByRole('button', { name: '选择 Osaka Missing' }))
    expect(screen.getByRole('link', { name: '打开 VPS 详情' })).toHaveAttribute('href', '/vps/vps_missing?workbench=monitoring')
    fireEvent.click(screen.getByRole('button', { name: '表格视图' }))
    fireEvent.click(screen.getByRole('button', { name: '选择 Osaka Missing' }))
    const workbenchDetail = screen.getByRole('link', { name: '打开 VPS 详情' })
    expect(workbenchDetail).toHaveAttribute('href', '/vps/vps_missing?workbench=monitoring')
    fireEvent.click(workbenchDetail)
    expect(await screen.findByRole('heading', { name: 'VPS 管理详情' })).toBeInTheDocument()
    expect(currentQuery().get('workbench')).toBe('monitoring')
  })

  it('does not show a stale selected asset when a search has no matches', async () => {
    mockInventory()
    mount('/vps?workspace=ledger&selected=vps_001')
    await screen.findByRole('button', { name: '选择 Tokyo Edge' })
    fireEvent.change(screen.getByRole('searchbox', { name: '搜索 VPS' }), { target: { value: 'no-matching-host' } })
    expect(screen.queryByRole('link', { name: '打开 VPS 详情' })).not.toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'Tokyo Edge' })).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '表格视图' }))
    expect(screen.queryByRole('button', { name: '选择 Tokyo Edge' })).not.toBeInTheDocument()
    expect(screen.getByRole('searchbox', { name: '搜索 VPS' })).toHaveValue('no-matching-host')
  })

  it('keeps inventory usable without treating unavailable subscription evidence as missing', async () => {
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
      if (String(input) === '/api/vps') return mockJSONResponse([missingFactsVPS])
      if (String(input) === '/api/providers') return mockJSONResponse([provider])
      return mockJSONResponse({ error: 'subscription database unavailable' }, 500)
    }))
    mount('/vps?workspace=ledger')
    await screen.findByRole('button', { name: '选择 Osaka Missing' })
    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('subscription database unavailable'))
    fireEvent.click(screen.getByRole('button', { name: '缺订阅' }))
    expect(screen.queryByRole('button', { name: '选择 Osaka Missing' })).not.toBeInTheDocument()
    expect(screen.getByRole('heading', { name: '订阅证据不可用' })).toBeInTheDocument()
    expect(screen.queryByText('当前筛选没有匹配 VPS')).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: /移除筛选 视图/ }))
    expect(await screen.findByRole('button', { name: '选择 Osaka Missing' })).toBeInTheDocument()
  })

  it('waits for subscription evidence before including assets in the missing-subscription view', async () => {
    let resolveSubscriptions!: (value: Response) => void
    const pending = new Promise<Response>((resolve) => { resolveSubscriptions = resolve })
    vi.stubGlobal('fetch', vi.fn((input: RequestInfo | URL) => {
      if (String(input) === '/api/vps') return Promise.resolve(mockJSONResponse([missingFactsVPS]))
      if (String(input) === '/api/providers') return Promise.resolve(mockJSONResponse([provider]))
      return pending
    }))
    mount('/vps?workspace=ledger&view=missing_subscription')
    expect(await screen.findByRole('heading', { name: '正在加载订阅证据…' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '选择 Osaka Missing' })).not.toBeInTheDocument()
    expect(screen.queryByText('当前筛选没有匹配 VPS')).not.toBeInTheDocument()
    expect(screen.queryByText('还没有录入 VPS 资产')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: '缺订阅' })).toBeInTheDocument()
    resolveSubscriptions(mockJSONResponse([]))
    expect(await screen.findByRole('button', { name: '选择 Osaka Missing' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /缺订阅\s*1/ })).toBeInTheDocument()
  })

  it('bases no-renewal attention on provider verification and excludes archived assets', async () => {
    const retiring = { ...vps, lifecycle_status: 'active', renewal_decision: 'cancel', auto_renew_check: 'disabled', active_monitoring_instance_link_count: 2 }
    const running = { ...retiring, vps_id: 'running', display_name: 'Running Target', auto_renew_check: 'unchecked', running_target_count: 1 }
    const cancelled = { ...running, vps_id: 'verified', display_name: 'Verified Target', auto_renew_check: 'never_enabled' }
    const archived = { ...running, vps_id: 'archived', display_name: 'Archived Target', lifecycle_status: 'archived' }
    mockInventory([retiring, running, cancelled, archived], [
      { ...subscription, status: 'cancelled', auto_renew: false, auto_renew_cancelled: true },
      { ...subscription, subscription_id: 'sub_running', vps_id: 'running', status: 'cancelled', auto_renew: false, auto_renew_cancelled: true },
    ])
    mount('/vps?workspace=ledger&view=cancellation_attention')
    expect(await screen.findByRole('button', { name: '选择 Running Target' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '选择 Tokyo Edge' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '选择 Verified Target' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '选择 Archived Target' })).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '表格视图' }))
    expect(screen.getByRole('button', { name: '选择 Running Target' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '选择 Verified Target' })).not.toBeInTheDocument()
  })

  it('does not apply draft filters when the dialog is dismissed', async () => {
    mockInventory()
    mount('/vps?workspace=ledger&view=unlinked&source=onboarding')
    await screen.findByRole('button', { name: '选择 Osaka Missing' })
    fireEvent.click(screen.getByRole('button', { name: '筛选' }))
    const drawer = await screen.findByRole('dialog', { name: 'VPS 高级筛选' })
    fireEvent.change(within(drawer).getByLabelText('生命周期'), { target: { value: 'testing' } })
    fireEvent.keyDown(document, { key: 'Escape' })
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'VPS 高级筛选' })).not.toBeInTheDocument())
    expect(screen.getByRole('button', { name: '选择 Osaka Missing' })).toBeInTheDocument()
    expect(currentQuery().get('lifecycle_status')).toBeNull()
    expect(currentQuery().get('source')).toBe('onboarding')
    fireEvent.click(screen.getByRole('button', { name: '筛选' }))
    const reopened = await screen.findByRole('dialog', { name: 'VPS 高级筛选' })
    expect(within(reopened).getByLabelText('生命周期')).not.toHaveValue('testing')
  })

  it.each(['ledger', 'workbench'])('shows one centered first-use state instead of an empty two-pane %s', async (workspace) => {
    mockInventory([], [])
    const { container } = mount(`/vps?workspace=${workspace}`)
    const empty = (await screen.findByRole('heading', { name: '还没有录入 VPS' })).closest('section')!
    expect(empty).toHaveClass('empty-state', 'page-state--empty')
    expect(empty).toHaveTextContent('点击“创建第一台 VPS”录入后')
    expect(screen.getByRole('button', { name: '创建第一台 VPS' })).toBeInTheDocument()
    expect(container.querySelector('.vps-ledger, .vps-workbench, .vps-inspector')).toBeNull()
  })

  it('shows the current monitoring state in the table with the same wording as the monitoring page', async () => {
    const monitoring = (overrides: Record<string, unknown>) => ({
      monitoring_instance_id: 'mi_001',
      lifecycle_status: '已接入',
      monitoring_status: '启用',
      binding_status: '已绑定',
      current_health_status: '正常',
      last_trusted_online_at: '2026-05-09T08:00:00Z',
      heartbeat_stale: false,
      ...overrides,
    })
    mockInventory([
      { ...vps, active_monitoring_instance_link_count: 1, current_monitoring: monitoring({ current_health_status: '告警' }) },
      { ...missingFactsVPS, vps_id: 'vps_paused', display_name: 'Paused Box', active_monitoring_instance_link_count: 1, current_monitoring: monitoring({ monitoring_status: '暂停' }) },
      { ...missingFactsVPS, vps_id: 'vps_silent', display_name: 'Silent Box', active_monitoring_instance_link_count: 1, current_monitoring: monitoring({ last_trusted_online_at: null, current_health_status: '数据不可用' }) },
      { ...missingFactsVPS, vps_id: 'vps_stale', display_name: 'Stale Box', active_monitoring_instance_link_count: 1, current_monitoring: monitoring({ heartbeat_stale: true }) },
      { ...missingFactsVPS, vps_id: 'vps_stale_paused', display_name: 'Quiet Box', active_monitoring_instance_link_count: 1, current_monitoring: monitoring({ heartbeat_stale: true, monitoring_status: '暂停' }) },
      { ...missingFactsVPS, vps_id: 'vps_fresh_unknown', display_name: 'Fresh Unknown Box', active_monitoring_instance_link_count: 1, current_monitoring: monitoring({ current_health_status: '数据不可用' }) },
      { ...missingFactsVPS, vps_id: 'vps_stale_unknown', display_name: 'Stale Unknown Box', active_monitoring_instance_link_count: 1, current_monitoring: monitoring({ current_health_status: '数据不可用', heartbeat_stale: true }) },
      { ...missingFactsVPS, vps_id: 'vps_none', display_name: 'Bare Box', active_monitoring_instance_link_count: 0 },
    ], [])
    mount('/vps?workspace=workbench')

    const rowFor = async (name: string) => (await screen.findByRole('button', { name: '选择 ' + name })).closest('tr')!
    expect(await rowFor('Tokyo Edge')).toHaveTextContent('监控 告警')
    expect(await rowFor('Paused Box')).toHaveTextContent('监控 暂停')
    // 没有可信在线证据时不推断健康，并与“失联”区分。
    expect(await rowFor('Silent Box')).toHaveTextContent('监控 未收到心跳')
    // 心跳新鲜但健康不可用是未知，过期时明确显示心跳过期。
    expect(await rowFor('Fresh Unknown Box')).toHaveTextContent('监控 未知')
    expect(await rowFor('Stale Unknown Box')).toHaveTextContent('监控 心跳过期')
    // 心跳过期时最后一次健康不代表现在；主动暂停仍显示暂停。
    expect(await rowFor('Stale Box')).toHaveTextContent('监控 心跳过期')
    expect(await rowFor('Stale Box')).not.toHaveTextContent('监控 正常')
    expect(await rowFor('Quiet Box')).toHaveTextContent('监控 暂停')
    expect(await rowFor('Bare Box')).toHaveTextContent('未关联监控')
  })

  it('opens the create dialog directly from the onboarding link and drops the one-shot flag', async () => {
    mockInventory([], [])
    mount('/vps?create=1&workspace=ledger')
    expect(await screen.findByRole('dialog', { name: '添加 VPS' })).toBeInTheDocument()
    await waitFor(() => expect(currentQuery().has('create')).toBe(false))
    expect(currentQuery().get('workspace')).toBe('ledger')
  })

  it('opens the create dialog when create=1 arrives on an already mounted VPS page', async () => {
    mockInventory([], [])
    render(
      <MemoryRouter initialEntries={['/vps?workspace=ledger']}>
        <LocationProbe />
        <Link to="/vps?create=1&workspace=ledger">去创建</Link>
        <Routes>
          <Route path="/vps" element={<VPSPage />} />
        </Routes>
      </MemoryRouter>,
    )
    await screen.findByRole('button', { name: '创建第一台 VPS' })
    expect(screen.queryByRole('dialog', { name: '添加 VPS' })).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('link', { name: '去创建' }))
    expect(await screen.findByRole('dialog', { name: '添加 VPS' })).toBeInTheDocument()
    await waitFor(() => expect(currentQuery().has('create')).toBe(false))
    expect(currentQuery().get('workspace')).toBe('ledger')
  })

  it('creates a VPS through the shared modal and opens its canonical detail with authored inputs', async () => {
    const fetchMock = mockInventory([], [])
    fetchMock.mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input) === '/api/vps' && init?.method === 'POST') return mockJSONResponse({ ...vps, vps_id: 'vps_new' }, 201)
      if (String(input) === '/api/providers') return mockJSONResponse([provider])
      return mockJSONResponse([])
    })
    mount('/vps?workspace=ledger')
    fireEvent.click(await screen.findByRole('button', { name: '创建第一台 VPS' }))
    const modal = await screen.findByRole('dialog', { name: '添加 VPS' })
    fireEvent.change(within(modal).getByLabelText('VPS 名称'), { target: { value: 'Osaka Standby' } })
    fireEvent.change(within(modal).getByLabelText('资产服务商'), { target: { value: 'pv_001' } })
    fireEvent.change(within(modal).getByRole('combobox', { name: '国家 / 地区' }), { target: { value: 'JP' } })
    fireEvent.change(within(modal).getByLabelText('IPv4'), { target: { value: '203.0.113.8' } })
    fireEvent.click(within(modal).getByRole('button', { name: '创建 VPS' }))
    expect(await screen.findByRole('heading', { name: 'VPS 管理详情' })).toBeInTheDocument()
    expect(screen.getByTestId('location')).toHaveTextContent('/vps/vps_new')
    expect(screen.getByTestId('location')).toHaveAttribute(
      'data-state',
      JSON.stringify({ vpsInventoryHref: '/vps?workspace=ledger' }),
    )
    const postCall = fetchMock.mock.calls.find(
      ([input, init]) => String(input) === '/api/vps' && init?.method === 'POST',
    )
    expect(postCall).toBeDefined()
    const payload = JSON.parse(String(postCall?.[1]?.body))
    expect(payload).toMatchObject({
      display_name: 'Osaka Standby',
      provider_id: 'pv_001',
      country: 'JP',
      ipv4: '203.0.113.8',
    })
  })

  it('shows honest provider catalog unavailability in create without blocking unassociated', async () => {
    const fetchMock = mockInventory()
    const original = fetchMock.getMockImplementation()!
    fetchMock.mockImplementation(async (input, init) => {
      if (String(input) === '/api/providers') return mockJSONResponse({ error: 'provider catalog down' }, 503)
      return original(input, init)
    })
    mount('/vps?workspace=ledger')
    fireEvent.click(await screen.findByRole('button', { name: '添加 VPS' }))
    const modal = await screen.findByRole('dialog', { name: '添加 VPS' })
    expect(within(modal).getByText(/服务商不可用：/)).toBeInTheDocument()
    expect(within(modal).getByLabelText('资产服务商')).toHaveValue('')
    expect(within(modal).getByRole('combobox', { name: '资产服务商' })).not.toBeDisabled()
    expect(within(modal).getByRole('button', { name: '新建服务商' })).toBeInTheDocument()
  })

  it('disables the provider catalog in create while providers are still loading', async () => {
    let resolveProviders!: (response: Response) => void
    const pending = new Promise<Response>((resolve) => { resolveProviders = resolve })
    const fetchMock = mockInventory()
    const original = fetchMock.getMockImplementation()!
    fetchMock.mockImplementation((input, init) => (
      String(input) === '/api/providers' ? pending : original(input, init)
    ))
    mount('/vps?workspace=ledger')
    fireEvent.click(await screen.findByRole('button', { name: '添加 VPS' }))
    const modal = await screen.findByRole('dialog', { name: '添加 VPS' })
    expect(within(modal).getByRole('combobox', { name: '资产服务商' })).toBeDisabled()
    expect(within(modal).getByText('正在读取服务商…')).toBeInTheDocument()
    resolveProviders(mockJSONResponse([provider]))
    await waitFor(() => expect(within(modal).getByRole('combobox', { name: '资产服务商' })).not.toBeDisabled())
  })

  it('does not infer healthy observations from stable business facts', async () => {
    mockInventory([
      { ...vps, ip_quality_summary: null },
      { ...vps, vps_id: 'vps_risk', display_name: 'Risky Edge', ip_quality_summary: { ...vps.ip_quality_summary, risk_level: 'high' } },
    ], [])
    mount('/vps?workspace=workbench')
    fireEvent.click(await screen.findByRole('button', { name: '选择 Tokyo Edge' }))
    const first = screen.getByRole('region', { name: 'VPS 快速查看' })
    const firstEvidence = within(first).getByRole('heading', { level: 2, name: '监控与证据' }).closest('section')!
    expect(firstEvidence).toHaveTextContent('未采集')
    expect(firstEvidence).not.toHaveTextContent('正常')

    fireEvent.click(screen.getByRole('button', { name: '选择 Risky Edge' }))
    const second = screen.getByRole('region', { name: 'VPS 快速查看' })
    const secondEvidence = within(second).getByRole('heading', { level: 2, name: '监控与证据' }).closest('section')!
    expect(secondEvidence).toHaveTextContent('高风险')
    expect(secondEvidence).not.toHaveTextContent('正常')
    expect(screen.getAllByRole('region', { name: 'VPS 快速查看' })).toHaveLength(1)
  })

  it('labels partial, failed and stale IP quality reports with the default report family instead of calling them unfinished', async () => {
    const ipSummary = vps.ip_quality_summary
    mockInventory([
      { ...vps, ip_quality_summary: { ...ipSummary, status: 'partial' } },
      { ...vps, vps_id: 'vps_partial_stale', display_name: 'Partial Stale', ip_quality_summary: { ...ipSummary, status: 'partial', stale: true } },
      { ...vps, vps_id: 'vps_success_stale', display_name: 'Success Stale', ip_quality_summary: { ...ipSummary, stale: true } },
      { ...vps, vps_id: 'vps_failure', display_name: 'Failure Edge', ip_quality_summary: { ...ipSummary, status: 'failure' } },
      { ...vps, vps_id: 'vps_v6', display_name: 'IPv6 Only', ip_quality_summary: { ...ipSummary, ip_address: '2001:db8::10', ip_version: 6 } },
      { ...vps, vps_id: 'vps_bad_family', display_name: 'Bad Family', ip_quality_summary: { ...ipSummary, ip_version: 5 } },
    ], [])
    mount('/vps?workspace=workbench')

    const rowFor = async (name: string) => (await screen.findByRole('button', { name: '选择 ' + name })).closest('tr')!
    expect(await rowFor('Tokyo Edge')).toHaveTextContent('IPv4 部分采集')
    expect(await rowFor('Partial Stale')).toHaveTextContent('IPv4 部分采集 · 过期')
    expect(await rowFor('Success Stale')).toHaveTextContent('IPv4 低风险 · 过期')
    expect(await rowFor('Failure Edge')).toHaveTextContent('IPv4 采集失败')
    expect(await rowFor('IPv6 Only')).toHaveTextContent('IPv6 低风险 · JP')
    // 非法族不猜成 IPv4/IPv6。
    expect(await rowFor('Bad Family')).toHaveTextContent('IP 低风险 · JP')
    expect(await rowFor('Bad Family')).not.toHaveTextContent(/IPv[46] 低风险/)
    expect(screen.queryByText(/IP 未完成/)).not.toBeInTheDocument()
  })

  it('does not announce lifecycle or renewal status dots as health states', async () => {
    mockInventory([{ ...vps, renewal_decision: 'cancel' }], [])
    mount('/vps?workspace=workbench&selected=vps_001')
    fireEvent.click(await screen.findByRole('button', { name: '选择 Tokyo Edge' }))
    const list = screen.getByRole('region', { name: 'VPS 清单' })
    expect(within(list).getByText('管理中')).toBeInTheDocument()
    expect(within(list).queryByRole('img', { name: /正常|离线|关注|告警|严重/ })).not.toBeInTheDocument()
  })

  it('writes an overdue renewal out in the table row instead of hiding it in a tooltip', async () => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date('2026-10-09T10:00:00Z'))
    try {
      mockInventory([vps], [{ ...subscription, renew_at: '2026-10-01' }])
      mount('/vps?workspace=workbench')
      await screen.findByRole('button', { name: '选择 Tokyo Edge' })
      const row = screen.getByRole('row', { name: /Tokyo Edge/ })
      await waitFor(() => expect(within(row).getByTitle('2026-10-01')).toBeInTheDocument())
      expect(row).toHaveTextContent('已逾期 8 天')
      expect(within(row).queryByTitle('续费已过期')).not.toBeInTheDocument()
      expect(within(row).queryByRole('img', { name: '告警' })).not.toBeInTheDocument()
    } finally {
      vi.useRealTimers()
    }
  })

  it('decides overdue renewals on the UTC calendar like the backend queue', async () => {
    const originalTZ = process.env.TZ
    // 先切时区再装假时钟，并断言偏移确实生效，避免在 UTC 进程上假通过。
    process.env.TZ = 'Asia/Shanghai'
    vi.useFakeTimers({ toFake: ['Date'] })
    try {
      // 上海 2026-10-09 07:00 = UTC 2026-10-08 23:00：续费日 10-08 在后端仍是“今天”，不是逾期。
      vi.setSystemTime(new Date('2026-10-08T23:00:00Z'))
      expect(new Date().getTimezoneOffset()).toBe(-480)
      expect(new Date().getDate()).toBe(9)
      mockInventory([vps], [{ ...subscription, renew_at: '2026-10-08' }])
      mount('/vps?workspace=workbench')
      await screen.findByRole('button', { name: '选择 Tokyo Edge' })
      const row = screen.getByRole('row', { name: /Tokyo Edge/ })
      await waitFor(() => expect(within(row).getByTitle('2026-10-08')).toBeInTheDocument())
      expect(row).not.toHaveTextContent('已逾期')
      expect(within(row).queryByRole('img', { name: '告警' })).not.toBeInTheDocument()
    } finally {
      vi.useRealTimers()
      if (originalTZ === undefined) delete process.env.TZ
      else process.env.TZ = originalTZ
    }
  })

  it('labels VPS without usage tags instead of rendering an empty usage badge', async () => {
    mockInventory([{ ...vps, usage_tags: [] }], [])
    mount('/vps?workspace=workbench&selected=vps_001')
    fireEvent.click(await screen.findByRole('button', { name: '选择 Tokyo Edge' }))
    const accordion = screen.getByRole('region', { name: 'VPS 快速查看' })
    expect(within(accordion).getByText('未标注用途')).toBeInTheDocument()
  })

  it('opens one inline accordion after the selected workbench row and keeps the selected URL when closed', async () => {
    mockInventory()
    mount('/vps?workspace=workbench&selected=vps_001&source=inventory-flow')
    const pick = await screen.findByRole('button', { name: '选择 Tokyo Edge' })
    expect(pick).toHaveAttribute('aria-pressed', 'true')
    expect(pick).toHaveAttribute('aria-expanded', 'false')
    expect(screen.queryByRole('region', { name: 'VPS 快速查看' })).not.toBeInTheDocument()

    fireEvent.click(pick)
    const accordion = screen.getByRole('region', { name: 'VPS 快速查看' })
    expect(pick).toHaveAttribute('aria-expanded', 'true')
    expect(pick).toHaveAttribute('aria-controls', 'vps-accordion-vps_001')
    expect(accordion).toHaveAttribute('id', 'vps-accordion-vps_001')
    expect(accordion.compareDocumentPosition(pick.closest('tr')!)).toBe(Node.DOCUMENT_POSITION_PRECEDING)
    expect(within(accordion).getByRole('heading', { level: 2, name: '资产身份' }).closest('section')!).toHaveTextContent('192.0.2.1')
    expect(within(accordion).getByRole('heading', { level: 2, name: '经营与续费' }).closest('section')!).toHaveTextContent('自定义应用')
    expect(within(accordion).getByRole('heading', { level: 2, name: '监控与证据' }).closest('section')!).toHaveTextContent('已关联 1 个')
    expect(within(accordion).getByRole('link', { name: '打开 VPS 详情' })).toBeInTheDocument()

    fireEvent.click(pick)
    expect(screen.queryByRole('region', { name: 'VPS 快速查看' })).not.toBeInTheDocument()
    expect(pick).toHaveAttribute('aria-pressed', 'true')
    expect(pick).toHaveAttribute('aria-expanded', 'false')
    expect(currentQuery().get('selected')).toBe('vps_001')
    expect(currentQuery().get('source')).toBe('inventory-flow')

    fireEvent.click(screen.getByRole('button', { name: '选择 Osaka Missing' }))
    const moved = screen.getByRole('region', { name: 'VPS 快速查看' })
    expect(screen.getAllByRole('region', { name: 'VPS 快速查看' })).toHaveLength(1)
    expect(currentQuery().get('selected')).toBe('vps_missing')
    const detailLink = within(moved).getByRole('link', { name: '打开 VPS 详情' })
    expect(detailLink).toHaveAttribute('href', '/vps/vps_missing')
    fireEvent.click(detailLink)
    expect(await screen.findByRole('heading', { name: 'VPS 管理详情' })).toBeInTheDocument()
    expect(screen.getByTestId('location')).toHaveAttribute(
      'data-state',
      JSON.stringify({ vpsInventoryHref: '/vps?workspace=workbench&selected=vps_missing&source=inventory-flow' }),
    )
  })

  it('lets the workbench row toggle the accordion without becoming a tab stop', async () => {
    mockInventory()
    mount('/vps?workspace=workbench')
    const name = await screen.findByRole('button', { name: '选择 Tokyo Edge' })
    expect(name).toHaveTextContent('Tokyo Edge')
    expect(name.tagName).toBe('BUTTON')
    const row = name.closest('tr')!
    expect(row).not.toHaveAttribute('tabindex')
    fireEvent.click(within(row).getAllByRole('cell')[1]!)
    expect(screen.getByRole('region', { name: 'VPS 快速查看' })).toBeInTheDocument()
    expect(currentQuery().get('selected')).toBe('vps_001')
    fireEvent.click(within(row).getAllByRole('cell')[1]!)
    expect(screen.queryByRole('region', { name: 'VPS 快速查看' })).not.toBeInTheDocument()
    expect(currentQuery().get('selected')).toBe('vps_001')
  })

  it('keeps in-progress CJK search text and unknown query params', async () => {
    mockInventory()
    mount('/vps?workspace=workbench&selected=vps_001&source=review')
    const search = await screen.findByRole('searchbox', { name: '搜索 VPS' })
    fireEvent.change(search, { target: { value: '东' } })
    expect(search).toHaveValue('东')
    expect(currentQuery().get('q')).toBe('东')
    expect(currentQuery().get('selected')).toBe('vps_001')
    expect(currentQuery().get('source')).toBe('review')
    fireEvent.change(search, { target: { value: '东京 Tokyo' } })
    expect(search).toHaveValue('东京 Tokyo')
    expect(currentQuery().get('q')).toBe('东京 Tokyo')
    expect(currentQuery().get('source')).toBe('review')
  })

  it('searches arbitrary purposes and displays validity without a subscription', async () => {
    mockInventory([{ ...vps, usage_tags: ['专用构建服务'], validity_mode: 'unlimited' }], [])
    mount('/vps?workspace=ledger&selected=vps_001&q=专用构建服务')
    expect(await screen.findByRole('button', { name: '选择 Tokyo Edge' })).toBeInTheDocument()
    const inspector = screen.getByRole('region', { name: 'VPS 检查器' })
    expect(within(inspector).getByText('VPS 有效期')).toBeInTheDocument()
    expect(within(inspector).getByText('无固定期限')).toBeInTheDocument()
  })

  it('summarizes the visible list without a selection and selects from the renewal schedule', async () => {
    mockInventory()
    mount('/vps?workspace=ledger&source=review')
    await screen.findByRole('button', { name: '选择 Tokyo Edge' })
    const inspector = screen.getByRole('region', { name: 'VPS 检查器' })
    expect(within(inspector).getByRole('heading', { name: '构成' })).toBeInTheDocument()
    const schedule = screen.getByRole('region', { name: '续费时间轴' })
    expect(schedule).toHaveTextContent('2026-05-20')
    expect(schedule).toHaveTextContent('1 台无续费日')
    const intent = within(inspector).getByRole('region', { name: '续费意向' })
    expect(intent).toHaveTextContent('继续续费1')
    expect(intent).toHaveTextContent('待决定1')
    expect(within(inspector).getByRole('region', { name: '用途' })).toHaveTextContent('自定义应用')
    expect(within(inspector).queryByRole('link', { name: '打开 VPS 详情' })).not.toBeInTheDocument()

    fireEvent.click(within(schedule).getByRole('button', { name: /Tokyo Edge/ }))
    expect(currentQuery().get('selected')).toBe('vps_001')
    expect(currentQuery().get('source')).toBe('review')
    expect(within(inspector).getByRole('heading', { name: 'Tokyo Edge' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '选择 Tokyo Edge' })).toHaveAttribute('aria-pressed', 'true')
    for (const group of ['资产身份', '经营与续费', '监控与证据']) {
      expect(within(inspector).getByRole('region', { name: group })).toBeInTheDocument()
    }
    expect(within(inspector).getByRole('link', { name: '打开 VPS 详情' })).toHaveAttribute('href', '/vps/vps_001')
  })

  it('keeps an out-of-filter selection explicit instead of inspecting another asset', async () => {
    mockInventory()
    mount('/vps?workspace=ledger&selected=vps_001&q=Osaka')
    await screen.findByRole('button', { name: '选择 Osaka Missing' })
    const inspector = screen.getByRole('region', { name: 'VPS 检查器' })
    expect(inspector).toHaveTextContent('选中项不在当前筛选结果中')
    expect(within(inspector).getByRole('heading', { name: '构成' })).toBeInTheDocument()
    expect(within(inspector).queryByRole('heading', { name: 'Tokyo Edge' })).not.toBeInTheDocument()
    expect(within(inspector).queryByRole('heading', { name: 'Osaka Missing' })).not.toBeInTheDocument()
    expect(currentQuery().get('selected')).toBe('vps_001')
  })

  it('keeps the out-of-filter notice when the filtered list is empty', async () => {
    mockInventory()
    mount('/vps?workspace=ledger&selected=vps_001&q=no-match')
    const inspector = await screen.findByRole('region', { name: 'VPS 检查器' })
    await waitFor(() => expect(inspector).toHaveTextContent('暂无匹配的 VPS'))
    expect(inspector).toHaveTextContent('选中项不在当前筛选结果中')
    expect(within(inspector).queryByRole('heading', { name: 'Tokyo Edge' })).not.toBeInTheDocument()
  })

  it('schedules only the primary subscription and states an all-undated list once', async () => {
    const expiredEarlier = { ...subscription, subscription_id: 'sub_old', status: 'expired', renew_at: '2026-01-01' }
    mockInventory([vps], [expiredEarlier, subscription])
    const first = mount('/vps?workspace=ledger')
    await screen.findByRole('button', { name: '选择 Tokyo Edge' })
    let schedule = screen.getByRole('region', { name: '续费时间轴' })
    await waitFor(() => expect(schedule).toHaveTextContent('2026-05-20'))
    expect(schedule).not.toHaveTextContent('2026-01-01')
    // 汇总只做计数与日期，不解读金额。
    expect(screen.getByRole('region', { name: 'VPS 检查器' })).not.toHaveTextContent('USD')
    first.unmount()

    mockInventory([vps, missingFactsVPS], [])
    mount('/vps?workspace=ledger')
    await screen.findByRole('button', { name: '选择 Tokyo Edge' })
    schedule = screen.getByRole('region', { name: '续费时间轴' })
    await waitFor(() => expect(schedule).toHaveTextContent('2 台均无续费日'))
    expect(schedule).not.toHaveTextContent('2 台无续费日')
  })

  it('shows loading subscription evidence as pending rather than undated', async () => {
    const fetchMock = mockInventory([vps], [])
    const original = fetchMock.getMockImplementation()!
    fetchMock.mockImplementation((input, init) => String(input).startsWith('/api/subscriptions?')
      ? new Promise<Response>(() => undefined)
      : original(input, init))
    mount('/vps?workspace=ledger')
    await screen.findByRole('button', { name: '选择 Tokyo Edge' })
    const schedule = screen.getByRole('region', { name: '续费时间轴' })
    expect(schedule).toHaveTextContent('订阅加载中…')
    expect(schedule).not.toHaveTextContent('无续费日')
  })

  it('does not present failed subscription evidence as missing renewal dates in the list summary', async () => {
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      if (url === '/api/vps') return mockJSONResponse([vps])
      if (url === '/api/providers') return mockJSONResponse([provider])
      if (url.startsWith('/api/subscriptions?')) return mockJSONResponse({ error: 'subscription backend unavailable' }, 503)
      throw new Error('Unexpected request: ' + url)
    }))
    mount('/vps?workspace=ledger')
    await screen.findByRole('button', { name: '选择 Tokyo Edge' })
    const schedule = screen.getByRole('region', { name: '续费时间轴' })
    await waitFor(() => expect(schedule).toHaveTextContent('订阅加载失败，续费日未知'))
    expect(schedule).not.toHaveTextContent('无续费日')
    expect(within(schedule).queryByRole('button')).not.toBeInTheDocument()
  })

  it('respects hidden selection state in workbench without displaying stale facts', async () => {
    mockInventory()
    mount('/vps?workspace=workbench&selected=vps_001')
    fireEvent.click(await screen.findByRole('button', { name: '选择 Tokyo Edge' }))
    expect(screen.getByRole('region', { name: 'VPS 快速查看' })).toBeInTheDocument()
    fireEvent.change(screen.getByRole('searchbox', { name: '搜索 VPS' }), { target: { value: 'no-match' } })
    expect(screen.queryByRole('region', { name: 'VPS 快速查看' })).not.toBeInTheDocument()
    expect(screen.queryByRole('link', { name: '打开 VPS 详情' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '选择 Tokyo Edge' })).not.toBeInTheDocument()
    expect(currentQuery().get('selected')).toBe('vps_001')
  })
  it('includes unverified no-renewal intent regardless of subscription billing state', async () => {
    mockInventory([{ ...vps, renewal_decision: 'cancel', auto_renew_check: 'unchecked' }], [{ ...subscription, status: 'expired', auto_renew: false, auto_renew_cancelled: true }])
    mount('/vps?workspace=ledger&view=cancellation_attention')
    expect(await screen.findByRole('button', { name: '选择 Tokyo Edge' })).toBeInTheDocument()
  })

  it('keeps VPS inventory usable when providers fail and retries without inventing providers', async () => {
    let providerCalls = 0
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      if (url === '/api/vps') return mockJSONResponse([vps])
      if (url === '/api/providers') {
        providerCalls += 1
        if (providerCalls === 1) return mockJSONResponse({ error: 'provider catalog unavailable' }, 503)
        return mockJSONResponse([provider])
      }
      if (url.startsWith('/api/subscriptions?')) return mockJSONResponse([subscription])
      throw new Error('Unexpected request: ' + url)
    }))
    mount('/vps?workspace=ledger&q=Tokyo&selected=vps_001&source=providers')
    expect(await screen.findByRole('button', { name: '选择 Tokyo Edge' })).toBeInTheDocument()
    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('provider catalog unavailable'))
    fireEvent.click(screen.getByRole('button', { name: '筛选' }))
    const drawer = await screen.findByRole('dialog', { name: 'VPS 高级筛选' })
    expect(within(drawer).queryByRole('option', { name: 'Hetzner' })).not.toBeInTheDocument()
    fireEvent.keyDown(document, { key: 'Escape' })
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'VPS 高级筛选' })).not.toBeInTheDocument())
    fireEvent.click(screen.getByRole('button', { name: '重试' }))
    await waitFor(() => expect(screen.queryByText('provider catalog unavailable')).not.toBeInTheDocument())
    expect(screen.getByRole('button', { name: '选择 Tokyo Edge' })).toBeInTheDocument()
    expect(currentQuery().get('q')).toBe('Tokyo')
    expect(currentQuery().get('selected')).toBe('vps_001')
    expect(currentQuery().get('source')).toBe('providers')
    fireEvent.click(screen.getByRole('button', { name: '筛选' }))
    const reopened = await screen.findByRole('dialog', { name: 'VPS 高级筛选' })
    expect(within(reopened).getByRole('option', { name: 'Hetzner' })).toBeInTheDocument()
  })

  it('retries inventory errors without dropping query, view or selection', async () => {
    let vpsCalls = 0
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      if (url === '/api/vps') {
        vpsCalls += 1
        if (vpsCalls === 1) return mockJSONResponse({ error: 'vps store unavailable' }, 500)
        return mockJSONResponse([missingFactsVPS])
      }
      if (url === '/api/providers') return mockJSONResponse([provider])
      if (url.startsWith('/api/subscriptions?')) return mockJSONResponse([])
      throw new Error('Unexpected request: ' + url)
    }))
    mount('/vps?workspace=workbench&view=unlinked&q=Osaka&selected=vps_missing&source=review')
    expect(await screen.findByRole('heading', { name: 'VPS 库存不可用' })).toBeInTheDocument()
    expect(screen.getByRole('searchbox', { name: '搜索 VPS' })).toHaveValue('Osaka')
    fireEvent.click(within(screen.getByRole('alert')).getByRole('button', { name: '重试' }))
    expect(await screen.findByRole('button', { name: '选择 Osaka Missing' })).toBeInTheDocument()
    expect(screen.getByRole('searchbox', { name: '搜索 VPS' })).toHaveValue('Osaka')
    expect(currentQuery().get('workspace')).toBe('workbench')
    expect(currentQuery().get('view')).toBe('unlinked')
    expect(currentQuery().get('q')).toBe('Osaka')
    expect(currentQuery().get('selected')).toBe('vps_missing')
    expect(currentQuery().get('source')).toBe('review')
  })

  it('retries subscription errors without dropping query, view or selection', async () => {
    let subscriptionCalls = 0
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      if (url === '/api/vps') return mockJSONResponse([vps])
      if (url === '/api/providers') return mockJSONResponse([provider])
      if (url.startsWith('/api/subscriptions?')) {
        subscriptionCalls += 1
        if (subscriptionCalls === 1) return mockJSONResponse({ error: 'subscription database unavailable' }, 500)
        return mockJSONResponse([subscription])
      }
      throw new Error('Unexpected request: ' + url)
    }))
    mount('/vps?workspace=ledger&q=Tokyo&selected=vps_001&source=keep')
    expect(await screen.findByRole('button', { name: '选择 Tokyo Edge' })).toBeInTheDocument()
    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('subscription database unavailable'))
    fireEvent.click(screen.getByRole('button', { name: '重试' }))
    await waitFor(() => expect(screen.queryByText('subscription database unavailable')).not.toBeInTheDocument())
    expect(screen.getByRole('button', { name: '选择 Tokyo Edge' })).toBeInTheDocument()
    expect(screen.getByRole('searchbox', { name: '搜索 VPS' })).toHaveValue('Tokyo')
    expect(currentQuery().get('q')).toBe('Tokyo')
    expect(currentQuery().get('selected')).toBe('vps_001')
    expect(currentQuery().get('source')).toBe('keep')
    expect(currentQuery().get('workspace')).toBe('ledger')
  })

  it('does not treat renewal views as empty while subscription evidence is unavailable', async () => {
    let resolveSubscriptions!: (response: Response) => void
    const pending = new Promise<Response>((resolve) => { resolveSubscriptions = resolve })
    vi.stubGlobal('fetch', vi.fn((input: RequestInfo | URL) => {
      if (String(input) === '/api/vps') return Promise.resolve(mockJSONResponse([vps]))
      if (String(input) === '/api/providers') return Promise.resolve(mockJSONResponse([provider]))
      return pending
    }))
    mount('/vps?workspace=ledger&view=renewal')
    expect(await screen.findByRole('heading', { name: '正在加载订阅证据…' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '30天续费' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '30天续费 0' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '缺订阅 0' })).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: /全部\s*1/ })).toBeInTheDocument()
    expect(screen.queryByText('当前筛选没有匹配 VPS')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '选择 Tokyo Edge' })).not.toBeInTheDocument()
    resolveSubscriptions(mockJSONResponse({ error: 'subscription backend unavailable' }, 503))
    expect(await screen.findByRole('heading', { name: '订阅证据不可用' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '30天续费' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '30天续费 0' })).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: /全部\s*1/ })).toBeInTheDocument()
    expect(screen.queryByText('当前筛选没有匹配 VPS')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '选择 Tokyo Edge' })).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: /全部\s*1/ }))
    expect(await screen.findByRole('button', { name: '选择 Tokyo Edge' })).toBeInTheDocument()
    expect(screen.getByRole('status')).toHaveTextContent('subscription backend unavailable')
  })

  it('exposes direct detail links in both workbench and ledger without conflicting with selection', async () => {
    mockInventory()
    const first = mount('/vps?workspace=workbench')
    const workbenchLink = await screen.findByRole('link', { name: '查看 Tokyo Edge 详情' })
    expect(workbenchLink).toHaveAttribute('href', '/vps/vps_001')
    expect(screen.getByRole('row', { name: /Tokyo Edge/ }).querySelector('.inv-row__price')).toHaveTextContent('USD 12.00 · 每 1 个月')
    fireEvent.click(workbenchLink)
    expect(await screen.findByRole('heading', { name: 'VPS 管理详情' })).toBeInTheDocument()
    expect(screen.getByTestId('location')).toHaveAttribute(
      'data-state',
      JSON.stringify({ vpsInventoryHref: '/vps?workspace=workbench' }),
    )
    first.unmount()

    mount('/vps?workspace=ledger')
    const ledgerLink = await screen.findByRole('link', { name: '查看 Tokyo Edge 详情' })
    expect(ledgerLink).toHaveAttribute('href', '/vps/vps_001')
    expect(screen.getByRole('button', { name: '选择 Tokyo Edge' }).contains(ledgerLink)).toBe(false)
    fireEvent.click(ledgerLink)
    expect(await screen.findByRole('heading', { name: 'VPS 管理详情' })).toBeInTheDocument()
  })

  it('switches grouping mode, syncs URL query, sorts groups deterministically, and omits redundant provider meta', async () => {
    const hetznerKeep = { ...vps, vps_id: 'vps_keep', display_name: 'Alpha Keep', renewal_decision: 'keep' }
    const hetznerUnreviewed = { ...vps, vps_id: 'vps_unreviewed', display_name: 'Zulu Unreviewed', renewal_decision: 'unreviewed' }
    mockInventory([hetznerKeep, hetznerUnreviewed, missingFactsVPS], [subscription])
    mount('/vps?workspace=workbench')

    await screen.findByRole('button', { name: '选择 Alpha Keep' })
    expect(currentQuery().has('group')).toBe(false)
    expect(screen.getByRole('button', { name: '平铺' })).toHaveAttribute('aria-pressed', 'true')

    fireEvent.click(screen.getByRole('button', { name: '按厂商' }))
    expect(currentQuery().get('group')).toBe('provider')
    const groupHeaders = Array.from(document.querySelectorAll('.inv-group-row th'))
    expect(groupHeaders).toHaveLength(2)
    expect(groupHeaders[0]).toHaveAttribute('scope', 'rowgroup')
    expect(groupHeaders[0]?.textContent).toContain('Hetzner')
    expect(groupHeaders[1]?.textContent).toContain('未指定服务商')
    const workbenchNames = Array.from(document.querySelectorAll('.inv-name__text')).map((el) => el.textContent)
    // Hetzner sorts before 未指定服务商; within Hetzner, unreviewed ranks above keep.
    expect(workbenchNames).toEqual(['Zulu Unreviewed', 'Alpha Keep', 'Osaka Missing'])
    const keepRowMeta = screen.getByRole('button', { name: '选择 Alpha Keep' }).closest('tr')!.querySelector('.inv-sub')
    expect(keepRowMeta?.textContent).not.toContain('Hetzner')

    fireEvent.click(screen.getByRole('button', { name: '目录视图' }))
    fireEvent.click(screen.getByRole('button', { name: '按地区' }))
    expect(currentQuery().get('group')).toBe('region')
    const groupHeads = Array.from(document.querySelectorAll('.inv-rack__head')).map((el) => el.textContent)
    expect(groupHeads).toHaveLength(2)
    expect(groupHeads[0]).toContain('JP · Kanto')
    expect(groupHeads[1]).toContain('位置缺失')

    fireEvent.click(screen.getByRole('button', { name: '平铺' }))
    expect(currentQuery().has('group')).toBe(false)
    expect(document.querySelectorAll('.inv-rack__head')).toHaveLength(0)
  })

  it('keeps same-named regions in different countries in separate groups', async () => {
    mockInventory([
      { ...vps, vps_id: 'jp_edge', display_name: 'Japan Edge', country: 'JP', region: 'Central' },
      { ...vps, vps_id: 'us_edge', display_name: 'US Edge', country: 'US', region: 'Central' },
    ], [])
    mount('/vps?workspace=workbench&group=region')
    await screen.findByRole('button', { name: '选择 Japan Edge' })
    const groups = Array.from(document.querySelectorAll('.inv-group-row th')).map((item) => item.textContent)
    expect(groups).toEqual([expect.stringContaining('JP · Central'), expect.stringContaining('US · Central')])
  })

  it('uses unified missing-facts chip label matching the quick view button', async () => {
    mockInventory()
    mount('/vps?workspace=ledger')
    const missingBtn = await screen.findByRole('button', { name: /缺信息/ })
    fireEvent.click(missingBtn)
    expect(screen.getByRole('button', { name: '移除筛选 视图: 缺信息' })).toBeInTheDocument()
  })

  it('lists an asset with only an inactive subscription under 缺订阅 while keeping its historical billing', async () => {
    const inactiveOnly = { ...vps, vps_id: 'vps_inactive', display_name: 'Inactive Billing' }
    mockInventory(
      [vps, inactiveOnly],
      [subscription, { ...subscription, subscription_id: 'sub_old', vps_id: 'vps_inactive', status: 'cancelled' }],
    )
    mount('/vps?workspace=workbench&view=missing_subscription')

    expect(await screen.findByRole('button', { name: '选择 Inactive Billing' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '选择 Tokyo Edge' })).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: /缺订阅\s*1/ })).toBeInTheDocument()
    const row = screen.getByRole('row', { name: /Inactive Billing/ })
    expect(row).not.toHaveTextContent('无订阅')
    expect(row.querySelector('.inv-row__price')).toHaveTextContent('USD 12.00')
  })

  it('names provider groups from the provider catalog for known IDs and keeps compatibility names otherwise', async () => {
    const importedA = { ...vps, vps_id: 'vps_a', display_name: 'Alpha', provider_name: 'Imported Old Name' }
    const importedB = { ...vps, vps_id: 'vps_b', display_name: 'Bravo', provider_name: 'Another Import' }
    const unresolved = { ...vps, vps_id: 'vps_c', display_name: 'Charlie', provider_id: null, provider_name: 'Legacy Host' }
    mockInventory([importedA, importedB, unresolved], [])
    mount('/vps?workspace=workbench&group=provider&q=Alpha')

    await screen.findByRole('button', { name: '选择 Alpha' })
    let headers = Array.from(document.querySelectorAll('.inv-group-row th')).map((el) => el.textContent)
    expect(headers).toEqual([expect.stringContaining('Hetzner')])

    fireEvent.change(screen.getByRole('searchbox', { name: '搜索 VPS' }), { target: { value: '' } })
    await screen.findByRole('button', { name: '选择 Charlie' })
    headers = Array.from(document.querySelectorAll('.inv-group-row th')).map((el) => el.textContent)
    expect(headers).toEqual([expect.stringContaining('Hetzner'), expect.stringContaining('Legacy Host')])
    expect(headers[0]).toContain('2 台')

    const search = screen.getByRole('searchbox', { name: '搜索 VPS' })
    fireEvent.change(search, { target: { value: 'hetzner' } })
    expect(currentQuery().get('q')).toBe('hetzner')
    expect(screen.getByRole('button', { name: '选择 Alpha' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '选择 Bravo' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '选择 Charlie' })).not.toBeInTheDocument()
    expect(document.querySelector('.inv-group-row th')).toHaveTextContent('Hetzner')

    fireEvent.change(search, { target: { value: 'Imported Old Name' } })
    expect(screen.getByRole('button', { name: '选择 Alpha' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '选择 Bravo' })).not.toBeInTheDocument()

    fireEvent.change(search, { target: { value: 'Legacy Host' } })
    expect(screen.getByRole('button', { name: '选择 Charlie' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '选择 Alpha' })).not.toBeInTheDocument()
  })

})
