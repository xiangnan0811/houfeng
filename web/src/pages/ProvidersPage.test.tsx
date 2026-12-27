import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter, useLocation } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { ProvidersPage } from './ProvidersPage'
import { buildProviderInput } from './ProvidersPageModel'
import type { ProviderRecord, SubscriptionRecord, VPSAssetRecord } from '../lib/types'

function mockJSONResponse(body: unknown, status = 200) {
  return {
    ok: status >= 200 && status < 300,
    status,
    text: async () => JSON.stringify(body),
  } as Response
}

function provider(overrides: Partial<ProviderRecord> = {}): ProviderRecord {
  return {
    provider_id: 'pv_001',
    name: 'Hetzner',
    website: 'https://hetzner.com',
    panel_url: 'https://console.hetzner.cloud',
    account_hint: 'main',
    country: 'DE',
    note: '',
    rating: 5,
    labels: ['core'],
    created_at: '2026-05-09T08:00:00Z',
    updated_at: '2026-05-09T08:00:00Z',
    ...overrides,
  }
}

function vps(overrides: Partial<VPSAssetRecord> = {}): VPSAssetRecord {
  return {
    vps_id: 'vps_001',
    display_name: 'Tokyo Edge',
    provider_id: 'pv_001',
    provider_name: 'Hetzner',
    product_name: '',
    order_ref: '',
    country: 'JP',
    region: 'Tokyo',
    city: 'Tokyo',
    datacenter: '',
    ipv4: '',
    ipv6: '',
    ssh_host: '',
    ssh_port: 22,
    ssh_user: '',
    os_name: '',
    virtualization: '',
    lifecycle_status: 'active',
    usage_status: 'in_use',
    renewal_decision: 'keep',
    importance: 'normal',
    labels: [],
    note: '',
    active_monitoring_instance_link_count: 1,
    created_at: '2026-05-09T08:00:00Z',
    updated_at: '2026-05-09T08:00:00Z',
    ...overrides,
  }
}

function subscription(overrides: Partial<SubscriptionRecord> = {}): SubscriptionRecord {
  return {
    subscription_id: 'sub_001',
    vps_id: 'vps_001',
    price: 12,
    currency: 'USD',
    billing_cycle: 'monthly',
    billing_months: 1,
    monthly_price: 12,
    started_at: null,
    renew_at: '2026-07-01',
    auto_renew: false,
    auto_renew_cancelled: false,
    status: 'active',
    payment_method: '',
    note: '',
    monthly_price_base: 84,
    yearly_price_base: 1008,
    base_currency: 'CNY',
    created_at: '2026-05-09T08:00:00Z',
    updated_at: '2026-05-09T08:00:00Z',
    ...overrides,
  }
}

function LocationProbe() {
  const location = useLocation()
  return <span data-testid="location">{location.pathname}{location.search}</span>
}

function renderProvidersPage(initialEntry = '/providers') {
  return render(
    <MemoryRouter initialEntries={[initialEntry]}>
      <LocationProbe />
      <ProvidersPage />
    </MemoryRouter>,
  )
}

function stubInitialLoad({
  providers = [provider()],
  vpsAssets = [vps()],
  subscriptions = [subscription()],
  vpsStatus = 200,
  subscriptionsStatus = 200,
}: {
  providers?: unknown[]
  vpsAssets?: unknown[]
  subscriptions?: unknown[]
  vpsStatus?: number
  subscriptionsStatus?: number
} = {}) {
  const fetchMock = vi
    .fn()
    .mockImplementation((url: string) => {
      if (url === '/api/providers') return Promise.resolve(mockJSONResponse(providers))
      if (url === '/api/vps') {
        return Promise.resolve(
          mockJSONResponse(vpsStatus >= 400 ? { error: 'vps unavailable' } : vpsAssets, vpsStatus),
        )
      }
      if (url === '/api/subscriptions') {
        return Promise.resolve(
          mockJSONResponse(
            subscriptionsStatus >= 400 ? { error: 'subscriptions unavailable' } : subscriptions,
            subscriptionsStatus,
          ),
        )
      }
      return Promise.reject(new Error(`unhandled ${url}`))
    })
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

describe('ProvidersPage', () => {
  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('keeps provider operations usable while asset context is still loading', async () => {
    let resolveVPS!: (response: Response) => void
    const vpsResponse = new Promise<Response>((resolve) => { resolveVPS = resolve })
    vi.stubGlobal('fetch', vi.fn((url: string) => {
      if (url === '/api/providers') return Promise.resolve(mockJSONResponse([provider()]))
      if (url === '/api/vps') return vpsResponse
      if (url === '/api/subscriptions') return Promise.resolve(mockJSONResponse([subscription()]))
      return Promise.reject(new Error(`unhandled ${url}`))
    }))
    renderProvidersPage('/providers?view=with-assets')

    expect(await screen.findByRole('button', { name: '编辑服务商 Hetzner' })).toBeInTheDocument()
    expect(screen.getByRole('status')).toHaveTextContent('正在加载 VPS 和订阅上下文')
    expect(screen.queryByText('没有机器')).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '编辑服务商 Hetzner' }))
    expect(screen.getByRole('dialog', { name: '编辑服务商表单' })).toBeInTheDocument()
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: '取消' }))

    await act(async () => { resolveVPS(mockJSONResponse([vps()])) })
    expect(await screen.findByRole('link', { name: '查看 Hetzner VPS' })).toBeInTheDocument()
    expect(screen.queryByText('正在加载 VPS 和订阅上下文…')).not.toBeInTheDocument()
  })

  it('preserves a provider created while the directory request is pending', async () => {
    let resolveProviders!: (response: Response) => void
    const providerResponse = new Promise<Response>((resolve) => { resolveProviders = resolve })
    const created = provider({ provider_id: 'pv_002', name: 'Vultr' })
    vi.stubGlobal('fetch', vi.fn((url: string, init?: RequestInit) => {
      if (url === '/api/providers' && init?.method === 'POST') return Promise.resolve(mockJSONResponse(created, 201))
      if (url === '/api/providers') return providerResponse
      if (url === '/api/vps' || url === '/api/subscriptions') return Promise.resolve(mockJSONResponse([]))
      return Promise.reject(new Error(`unhandled ${url}`))
    }))
    renderProvidersPage()

    fireEvent.click(screen.getByRole('button', { name: /新建服务商/ }))
    const dialog = screen.getByRole('dialog', { name: '新建服务商表单' })
    fireEvent.change(within(dialog).getByLabelText('服务商名称'), { target: { value: 'Vultr' } })
    fireEvent.click(within(dialog).getByRole('button', { name: '创建' }))
    await waitFor(() => expect(screen.queryByRole('dialog', { name: '新建服务商表单' })).not.toBeInTheDocument())
    await act(async () => { resolveProviders(mockJSONResponse([provider()])) })
    expect(await screen.findByRole('button', { name: '编辑服务商 Vultr' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '编辑服务商 Hetzner' })).toBeInTheDocument()
  })

  it('distinguishes wholly unknown spending from a known zero in the distribution', async () => {
    stubInitialLoad({ subscriptions: [subscription({ monthly_price_base: null, yearly_price_base: null })] })
    const { unmount } = renderProvidersPage()
    const chart = await screen.findByRole('region', { name: '月费与机器在各服务商的分布' })
    expect(within(chart).getByText('金额待核对')).toBeInTheDocument()
    expect(within(chart).queryByText('0.00')).not.toBeInTheDocument()
    unmount()

    stubInitialLoad({ subscriptions: [subscription({ monthly_price_base: 0, yearly_price_base: 0 })] })
    renderProvidersPage()
    const zeroChart = await screen.findByRole('region', { name: '月费与机器在各服务商的分布' })
    expect(within(zeroChart).getByText('0.00')).toBeInTheDocument()
    expect(within(zeroChart).queryByText('金额待核对')).not.toBeInTheDocument()
  })

  it('renders provider directory context from providers, VPS, and subscriptions', async () => {
    const providerNote = '关键生产服务商，账单入口跟实际续费日期需要人工核对。'
    const providers = [
      provider({ note: providerNote }),
      provider({
        provider_id: 'pv_002',
        name: 'Vultr',
        panel_url: '',
        account_hint: '',
        country: '',
        rating: null,
        labels: ['edge'],
      }),
    ]
    const fetchMock = stubInitialLoad({
      providers,
      vpsAssets: [
        vps(),
        vps({ vps_id: 'vps_002', display_name: 'Backup Edge', provider_id: 'pv_001' }),
      ],
      subscriptions: [
        subscription(),
        subscription({ subscription_id: 'sub_002', vps_id: 'vps_002', monthly_price_base: 21, yearly_price_base: 252, base_currency: 'CNY' }),
      ],
    })

    renderProvidersPage()

    const viewGroup = await screen.findByRole('group', { name: '服务商视图' })
    await within(viewGroup).findByRole('button', { name: /有资产\s*1/ })
    expect(screen.getByRole('heading', { name: '服务商' })).toBeInTheDocument()
    expect(within(viewGroup).getByRole('button', { name: /全部\s*2/ })).toBeInTheDocument()
    expect(within(viewGroup).getByRole('button', { name: /有资产\s*1/ })).toBeInTheDocument()
    expect(within(viewGroup).getByRole('button', { name: /多账号/ })).toBeInTheDocument()
    expect(within(viewGroup).getByRole('button', { name: /待补资料\s*1/ })).toBeInTheDocument()
    expect(within(viewGroup).getByRole('button', { name: /未评分\s*1/ })).toBeInTheDocument()
    expect(screen.getByRole('searchbox', { name: '搜索服务商' })).toBeInTheDocument()
    const directory = screen.getByRole('region', { name: '服务商目录' })
    const hetznerRow = within(directory).getByRole('button', { name: '编辑服务商 Hetzner' }).closest('li')!
    expect(within(hetznerRow).getByText(providerNote)).toHaveAttribute('title', providerNote)
    expect(within(hetznerRow).getByRole('link', { name: '查看 Hetzner VPS' })).toHaveAttribute('href', '/vps?provider_id=pv_001')
    expect(within(hetznerRow).getByRole('link', { name: '查看 Hetzner 订阅' })).toHaveAttribute('href', '/subscriptions?provider_id=pv_001&view=details')
    expect(within(hetznerRow).getByText('105.00')).toBeInTheDocument()
    expect(within(hetznerRow).getByRole('link', { name: '打开官网 Hetzner' })).toHaveAttribute('href', 'https://hetzner.com')
    expect(within(hetznerRow).getByRole('link', { name: '打开面板 Hetzner' })).toHaveAttribute('href', 'https://console.hetzner.cloud')
    fireEvent.click(within(hetznerRow).getByRole('button', { name: 'Hetzner 更多' }))
    expect(screen.getByRole('menuitem', { name: '查看 Hetzner 服务商组合决策' })).toHaveAttribute('href', '/asset-decisions?view=provider&renew_within_days=30&provider_id=pv_001')
    expect(screen.getByRole('menuitem', { name: '在 LET 搜索 Hetzner 外部口碑' })).toHaveAttribute('href', 'https://lowendtalk.com/search?Search=Hetzner')
    expect(screen.getByRole('menuitem', { name: '在 Trustpilot 搜索 Hetzner 外部口碑' })).toHaveAttribute('href', 'https://www.trustpilot.com/search?query=Hetzner')
    expect(screen.getByRole('menuitem', { name: '在 VPSBenchmarks 搜索 Hetzner 外部口碑' })).toHaveAttribute('href', 'https://www.vpsbenchmarks.com/search?search=Hetzner')
    expect(fetchMock).toHaveBeenCalledTimes(3)
  })

  it('keeps asset context to counts when subscription costs are not safely folded', async () => {
    stubInitialLoad({
      subscriptions: [subscription({ monthly_price_base: null, base_currency: 'CNY' })],
    })

    renderProvidersPage()

    const directory = await screen.findByRole('region', { name: '服务商目录' })
    await within(directory).findByRole('link', { name: '查看 Hetzner VPS' })
    const row = within(directory).getByRole('button', { name: '编辑服务商 Hetzner' }).closest('li')!
    expect(within(row).getByText('1 台')).toBeInTheDocument()
    expect(within(row).getByText('金额待核对')).toBeInTheDocument()
    expect(within(row).getByText('1 笔订阅')).toBeInTheDocument()
  })

  it('retries failed context without interrupting provider search and editing', async () => {
    let resolveVPS!: (response: Response) => void
    const vpsRetry = new Promise<Response>((resolve) => { resolveVPS = resolve })
    let vpsCalls = 0
    const fetchMock = vi.fn((url: string) => {
      if (url === '/api/providers') return Promise.resolve(mockJSONResponse([provider(), provider({ provider_id: 'pv_002', name: 'Vultr' })]))
      if (url === '/api/vps') return ++vpsCalls === 1 ? Promise.resolve(mockJSONResponse({ error: 'vps unavailable' }, 500)) : vpsRetry
      if (url === '/api/subscriptions') return Promise.resolve(mockJSONResponse([subscription()]))
      return Promise.reject(new Error(`unhandled ${url}`))
    })
    vi.stubGlobal('fetch', fetchMock)
    renderProvidersPage()

    expect(await screen.findByText(/VPS 上下文不可用：vps unavailable/)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '重试' }))
    expect(screen.getByRole('status')).toHaveTextContent('正在加载 VPS 和订阅上下文')
    expect(fetchMock.mock.calls.filter(([url]) => url === '/api/providers')).toHaveLength(1)
    const directory = screen.getByRole('region', { name: '服务商目录' })
    expect(within(directory).queryByText('没有机器')).not.toBeInTheDocument()
    expect(within(directory).queryByText('没有订阅')).not.toBeInTheDocument()
    expect(within(directory).queryByText('84.00')).not.toBeInTheDocument()
    fireEvent.change(screen.getByRole('searchbox', { name: '搜索服务商' }), { target: { value: 'Hetzner' } })
    expect(within(directory).queryByRole('button', { name: '编辑服务商 Vultr' })).not.toBeInTheDocument()
    fireEvent.click(within(directory).getByRole('button', { name: '编辑服务商 Hetzner' }))
    expect(screen.getByRole('dialog', { name: '编辑服务商表单' })).toBeInTheDocument()
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: '取消' }))

    await act(async () => { resolveVPS(mockJSONResponse([vps()])) })
    expect(await within(directory).findByRole('link', { name: '查看 Hetzner VPS' })).toBeInTheDocument()
    expect(within(directory).getByText('84.00')).toBeInTheDocument()
  })

  it('keeps providers visible when asset context loading fails', async () => {
    stubInitialLoad({
      vpsStatus: 500,
      subscriptionsStatus: 500,
    })

    renderProvidersPage()

    await waitFor(() => expect(screen.getByText('Hetzner')).toBeInTheDocument())
    expect(await screen.findByText(/VPS 上下文不可用：vps unavailable/)).toBeInTheDocument()
    expect(screen.getByText(/订阅上下文不可用：subscriptions unavailable/)).toBeInTheDocument()
    expect(screen.queryByText('资产上下文不可用')).not.toBeInTheDocument()
    expect(screen.queryByRole('link', { name: '查看 Hetzner VPS' })).not.toBeInTheDocument()
  })

  it('filters providers by asset, account, metadata, rating, and search text', async () => {
    stubInitialLoad({
      providers: [
        provider({ labels: ['core'] }),
        provider({
          provider_id: 'pv_002',
          name: 'Vultr',
          panel_url: '',
          account_hint: 'backup, finance, lab',
          country: 'US',
          rating: 2,
          labels: ['edge'],
        }),
        provider({
          provider_id: 'pv_003',
          name: 'Linode',
          panel_url: 'https://cloud.linode.com',
          account_hint: 'lab',
          country: 'SG',
          rating: null,
          labels: ['lab'],
        }),
      ],
      vpsAssets: [
        vps(),
        vps({ vps_id: 'vps_002', provider_id: 'pv_002', provider_name: 'Vultr' }),
      ],
      subscriptions: [],
    })

    renderProvidersPage()

    await screen.findByRole('button', { name: '编辑服务商 Hetzner' })
    const directory = screen.getByRole('region', { name: '服务商目录' })
    fireEvent.click(await screen.findByRole('button', { name: /有资产\s*2/ }))
    expect(screen.getByTestId('location')).toHaveTextContent('/providers?view=with-assets')
    expect(within(directory).getByRole('button', { name: '编辑服务商 Hetzner' })).toBeInTheDocument()
    expect(within(directory).getByRole('button', { name: '编辑服务商 Vultr' })).toBeInTheDocument()
    expect(within(directory).queryByRole('button', { name: '编辑服务商 Linode' })).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: /多账号\s*1/ }))
    expect(screen.getByTestId('location')).toHaveTextContent('/providers?view=multi-account')
    expect(within(directory).getByRole('button', { name: '编辑服务商 Vultr' })).toBeInTheDocument()
    expect(within(directory).getByText(/3 个账号/)).toBeInTheDocument()
    expect(within(directory).queryByRole('button', { name: '编辑服务商 Hetzner' })).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: /待补资料\s*2/ }))
    expect(screen.getByTestId('location')).toHaveTextContent('/providers?view=missing-metadata')
    expect(within(directory).queryByRole('button', { name: '编辑服务商 Hetzner' })).not.toBeInTheDocument()
    expect(within(directory).getByRole('button', { name: '编辑服务商 Vultr' })).toBeInTheDocument()
    expect(within(directory).getByRole('button', { name: '编辑服务商 Linode' })).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: /低评分\s*1/ }))
    expect(screen.getByTestId('location')).toHaveTextContent('/providers?view=low-rating')
    expect(within(directory).getByRole('button', { name: '编辑服务商 Vultr' })).toBeInTheDocument()
    expect(within(directory).queryByRole('button', { name: '编辑服务商 Linode' })).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: /未评分\s*1/ }))
    expect(screen.getByTestId('location')).toHaveTextContent('/providers?view=unrated')
    expect(within(directory).getByRole('button', { name: '编辑服务商 Linode' })).toBeInTheDocument()
    expect(within(directory).queryByRole('button', { name: '编辑服务商 Vultr' })).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: /全部\s*3/ }))
    expect(screen.getByTestId('location')).toHaveTextContent('/providers')
    fireEvent.change(screen.getByLabelText('搜索服务商'), { target: { value: 'lab' } })
    expect(screen.getByTestId('location')).toHaveTextContent('/providers?q=lab')
    expect(within(directory).getByRole('button', { name: '编辑服务商 Vultr' })).toBeInTheDocument()
    expect(within(directory).getByRole('button', { name: '编辑服务商 Linode' })).toBeInTheDocument()
    expect(within(directory).queryByRole('button', { name: '编辑服务商 Hetzner' })).not.toBeInTheDocument()
  })

  it('renders providers and creates a new provider through the API helper path', async () => {
    const created = provider({ provider_id: 'pv_002', name: 'Vultr', rating: 4 })
    const fetchMock = vi
      .fn()
      .mockImplementation((url: string, init?: RequestInit) => {
        if (url === '/api/providers' && init?.method === 'POST') return Promise.resolve(mockJSONResponse(created, 201))
        if (url === '/api/providers') return Promise.resolve(mockJSONResponse([provider()]))
        if (url === '/api/vps') return Promise.resolve(mockJSONResponse([]))
        if (url === '/api/subscriptions') return Promise.resolve(mockJSONResponse([]))
        return Promise.reject(new Error(`unhandled ${url}`))
      })
    vi.stubGlobal('fetch', fetchMock)

    renderProvidersPage()

    await waitFor(() => expect(screen.getByText('Hetzner')).toBeInTheDocument())
    expect(screen.queryByRole('dialog', { name: '新建服务商表单' })).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: /新建服务商/ }))
    const createDialog = screen.getByRole('dialog', { name: '新建服务商表单' })
    expect(createDialog).toBeInTheDocument()
    expect(within(createDialog).getByText('身份')).toBeInTheDocument()
    expect(within(createDialog).getByText('入口')).toBeInTheDocument()
    expect(within(createDialog).getByText('复盘')).toBeInTheDocument()
    expect(within(createDialog).getByText('多个账号用逗号分隔，不要填写密码')).toBeInTheDocument()
    fireEvent.change(within(createDialog).getByLabelText('服务商名称'), { target: { value: 'Vultr' } })
    fireEvent.change(within(createDialog).getByLabelText('网站'), { target: { value: 'https://vultr.com' } })
    fireEvent.change(within(createDialog).getByLabelText('面板地址'), { target: { value: 'https://my.vultr.com' } })
    fireEvent.change(within(createDialog).getByLabelText('账号提示'), { target: { value: 'backup' } })
    fireEvent.change(within(createDialog).getByLabelText('国家 / 地区'), { target: { value: 'US' } })
    fireEvent.click(within(createDialog).getByRole('radio', { name: '4 分' }))
    fireEvent.change(within(createDialog).getByLabelText('标签'), { target: { value: 'edge, edge' } })
    fireEvent.click(within(createDialog).getByRole('button', { name: '创建' }))

    await waitFor(() => expect(screen.getByText('Vultr')).toBeInTheDocument())
    expect(fetchMock).toHaveBeenCalledWith('/api/providers', {
      method: 'POST',
      headers: {
        Accept: 'application/json',
        'Content-Type': 'application/json',
      },
      cache: 'no-store',
      credentials: 'include',
      body: JSON.stringify({
        name: 'Vultr',
        website: 'https://vultr.com',
        panel_url: 'https://my.vultr.com',
        account_hint: 'backup',
        country: 'US',
        rating: 4,
        labels: ['edge'],
        note: '',
      }),
    })
  })

  it('shows provider empty state and resets create draft/errors after drawer cancel', async () => {
    const fetchMock = stubInitialLoad({ providers: [], vpsAssets: [], subscriptions: [] })

    renderProvidersPage()

    await waitFor(() => expect(screen.getByText('尚未记录服务商')).toBeInTheDocument())
    fireEvent.click(screen.getByRole('button', { name: '创建第一个服务商' }))
    const createDialog = screen.getByRole('dialog', { name: '新建服务商表单' })
    fireEvent.click(within(createDialog).getByRole('button', { name: '创建' }))
    expect(screen.getByText('服务商名称不能为空。')).toBeInTheDocument()
    fireEvent.change(within(createDialog).getByLabelText('服务商名称'), { target: { value: 'Draft Provider' } })
    fireEvent.click(within(createDialog).getByRole('button', { name: '取消' }))

    await waitFor(() => expect(screen.queryByRole('dialog', { name: '新建服务商表单' })).not.toBeInTheDocument())
    fireEvent.click(screen.getByRole('button', { name: '创建第一个服务商' }))

    const reopened = screen.getByRole('dialog', { name: '新建服务商表单' })
    expect(within(reopened).queryByText('服务商名称不能为空。')).not.toBeInTheDocument()
    expect(within(reopened).getByLabelText('服务商名称')).toHaveValue('')
    expect(fetchMock).toHaveBeenCalledTimes(3)
  })

  it('keeps invalid provider input local', async () => {
    const fetchMock = stubInitialLoad({ providers: [], vpsAssets: [], subscriptions: [] })

    renderProvidersPage()

    await waitFor(() => expect(screen.getByText('尚未记录服务商')).toBeInTheDocument())
    fireEvent.click(screen.getByRole('button', { name: '创建第一个服务商' }))
    const createDialog = screen.getByRole('dialog', { name: '新建服务商表单' })
    fireEvent.click(within(createDialog).getByRole('button', { name: '创建' }))

    expect(screen.getByText('服务商名称不能为空。')).toBeInTheDocument()
    expect(() => buildProviderInput({ name: 'Invalid Rating', rating: '1.5', website: '', panelURL: '', accountHint: '', country: '', labels: '', note: '' })).toThrow('评分必须为 1 到 5。')
    expect(fetchMock).toHaveBeenCalledTimes(3)
  })

  it('updates an existing provider through PATCH and refreshes the row', async () => {
    const updated = provider({
      name: 'Hetzner Cloud',
      rating: null,
      labels: ['core', 'backup'],
      updated_at: '2026-05-09T09:00:00Z',
    })
    const fetchMock = vi
      .fn()
      .mockImplementation((url: string, init?: RequestInit) => {
        if (url === '/api/providers/pv_001' && init?.method === 'PATCH') return Promise.resolve(mockJSONResponse(updated))
        if (url === '/api/providers') return Promise.resolve(mockJSONResponse([provider()]))
        if (url === '/api/vps') return Promise.resolve(mockJSONResponse([]))
        if (url === '/api/subscriptions') return Promise.resolve(mockJSONResponse([]))
        return Promise.reject(new Error(`unhandled ${url}`))
      })
    vi.stubGlobal('fetch', fetchMock)

    renderProvidersPage()

    await waitFor(() => expect(screen.getByText('Hetzner')).toBeInTheDocument())
    expect(screen.queryByRole('dialog', { name: '编辑服务商表单' })).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '编辑服务商 Hetzner' }))
    const editDialog = screen.getByRole('dialog', { name: '编辑服务商表单' })
    expect(editDialog).toBeInTheDocument()
    fireEvent.change(within(editDialog).getByLabelText('服务商名称'), { target: { value: 'Hetzner Cloud' } })
    fireEvent.click(within(editDialog).getByRole('button', { name: '清除' }))
    fireEvent.change(within(editDialog).getByLabelText('标签'), { target: { value: 'core, backup, core' } })
    fireEvent.click(within(editDialog).getByRole('button', { name: '保存' }))

    await waitFor(() => expect(screen.getByText('Hetzner Cloud')).toBeInTheDocument())
    expect(fetchMock).toHaveBeenCalledWith('/api/providers/pv_001', {
      method: 'PATCH',
      headers: {
        Accept: 'application/json',
        'Content-Type': 'application/json',
      },
      cache: 'no-store',
      credentials: 'include',
      body: JSON.stringify({
        name: 'Hetzner Cloud',
        website: 'https://hetzner.com',
        panel_url: 'https://console.hetzner.cloud',
        account_hint: 'main',
        country: 'DE',
        rating: null,
        labels: ['core', 'backup'],
        note: '',
      }),
    })
  })

  it('shows provider error state with retry action', async () => {
    const fetchMock = vi
      .fn()
      .mockImplementationOnce((url: string) => {
        if (url === '/api/providers') return Promise.resolve(mockJSONResponse({ error: 'database unavailable' }, 500))
        if (url === '/api/vps') return Promise.resolve(mockJSONResponse([]))
        if (url === '/api/subscriptions') return Promise.resolve(mockJSONResponse([]))
        return Promise.reject(new Error(`unhandled ${url}`))
      })
      .mockImplementation((url: string) => {
        if (url === '/api/providers') return Promise.resolve(mockJSONResponse([]))
        if (url === '/api/vps') return Promise.resolve(mockJSONResponse([]))
        if (url === '/api/subscriptions') return Promise.resolve(mockJSONResponse([]))
        return Promise.reject(new Error(`unhandled ${url}`))
      })
    vi.stubGlobal('fetch', fetchMock)

    renderProvidersPage()

    await waitFor(() => expect(screen.getByText('加载失败')).toBeInTheDocument())
    expect(screen.getByText('database unavailable')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '重试' }))

    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(6))
    await waitFor(() => expect(screen.getByText('尚未记录服务商')).toBeInTheDocument())
  })

  it('resets provider edit draft and errors after drawer cancel', async () => {
    const fetchMock = stubInitialLoad()

    renderProvidersPage()

    await screen.findByRole('button', { name: '编辑服务商 Hetzner' })
    fireEvent.click(screen.getByRole('button', { name: '编辑服务商 Hetzner' }))
    const firstEditDialog = screen.getByRole('dialog', { name: '编辑服务商表单' })
    fireEvent.change(within(firstEditDialog).getByLabelText('服务商名称'), { target: { value: '' } })
    fireEvent.click(within(firstEditDialog).getByRole('button', { name: '保存' }))
    await waitFor(() => expect(within(firstEditDialog).getByText('服务商名称不能为空。')).toBeInTheDocument())
    fireEvent.change(within(firstEditDialog).getByLabelText('服务商名称'), { target: { value: 'Draft Hetzner' } })
    fireEvent.click(within(firstEditDialog).getByRole('button', { name: '取消' }))

    await waitFor(() => expect(screen.queryByRole('dialog', { name: '编辑服务商表单' })).not.toBeInTheDocument())
    fireEvent.click(screen.getByRole('button', { name: '编辑服务商 Hetzner' }))

    const editDialog = screen.getByRole('dialog', { name: '编辑服务商表单' })
    expect(within(editDialog).queryByText('服务商名称不能为空。')).not.toBeInTheDocument()
    expect(within(editDialog).getByLabelText('服务商名称')).toHaveValue('Hetzner')
    expect(within(editDialog).getByRole('radio', { name: '5 分' })).toBeChecked()
    expect(fetchMock).toHaveBeenCalledTimes(3)
  })

  it('restores quickView and search query from URL and opens edit dialog from the compact edit button', async () => {
    stubInitialLoad({
      providers: [
        provider({ name: 'Hetzner', rating: 5 }),
        provider({ provider_id: 'pv_002', name: 'Linode', rating: null }),
      ],
    })

    renderProvidersPage('/providers?view=unrated&q=Linode')

    expect(await screen.findByText('Linode')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '编辑服务商 Hetzner' })).not.toBeInTheDocument()
    expect(screen.getByRole('searchbox', { name: '搜索服务商' })).toHaveValue('Linode')
    expect(screen.getByRole('button', { name: /未评分\s*1/ })).toHaveAttribute('aria-pressed', 'true')

    fireEvent.click(screen.getByRole('button', { name: '编辑服务商 Linode' }))
    const editDialog = await screen.findByRole('dialog', { name: '编辑服务商表单' })
    expect(within(editDialog).getByLabelText('服务商名称')).toHaveValue('Linode')
  })

  it('commits each search keystroke synchronously so consecutive input keeps every character', async () => {
    stubInitialLoad({
      providers: [
        provider({ name: 'Hetzner' }),
        provider({ provider_id: 'pv_002', name: 'Linode', rating: null }),
      ],
    })

    renderProvidersPage()
    expect(await screen.findByText('Linode')).toBeInTheDocument()
    const searchBox = screen.getByRole('searchbox', { name: '搜索服务商' })

    for (const value of ['L', 'Li', 'Lin', 'Lino']) {
      fireEvent.change(searchBox, { target: { value } })
      // No waitFor: a transition-deferred URL write would leave the controlled field on the prior value here.
      expect(searchBox).toHaveValue(value)
      expect(screen.getByTestId('location')).toHaveTextContent(`/providers?q=${value}`)
    }
    expect(screen.queryByRole('button', { name: '编辑服务商 Hetzner' })).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: '编辑服务商 Linode' })).toBeInTheDocument()
  })
})
