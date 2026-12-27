import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { Link, MemoryRouter, Route, Routes, useLocation, useSearchParams } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, onTestFinished, vi } from 'vitest'

import { ApiError } from '../lib/apiRequest'
import * as authContext from '../lib/auth-context'
import * as api from '../lib/api'
import * as recordsApi from '../lib/recordsApi'
import type {
  ArchiveReview,
  SubscriptionRecord,
  VPSAssetDetail,
  VPSOverview,
} from '../lib/types'
import { VPSDetailPage } from './VPSDetailPage'
import { VPSLifecycleWorkspace } from './vps-detail/VPSLifecycleWorkspace'
import { VPSMaintenancePanel } from './vps-detail/VPSMaintenancePanel'


function toCancelOverview(): VPSOverview {
  const overview = overviewFixture()
  return {
    ...overview,
    identity: { ...overview.identity, lifecycle_status: 'active' },
  }
}

function overviewFixture(vpsId = 'vps_001', displayName = '东京边缘'): VPSOverview {
  return {
    generated_at: '2026-08-20T00:00:00Z',
    identity: {
      vps_id: vpsId,
      display_name: displayName,
      provider_name: 'Example',
      product_name: 'VPS',
      country: 'JP',
      region: 'Tokyo',
      city: 'Tokyo',
      datacenter: 'TK1',
      ipv4: '192.0.2.1',
      ipv6: '',
      lifecycle_status: 'active',
      usage_status: 'in_use',
      renewal_decision: 'keep',
      importance: 'high',
      labels: [],
      updated_at: '2026-08-20T00:00:00Z',
    },
    anomalies: [],
    summary: {
      overall: { status: 'healthy', section: { state: 'ready', observed_at: null, last_success_at: null, reason_code: '' } },
      monitoring: { status: '正常', section: { state: 'ready', observed_at: null, last_success_at: null, reason_code: '' } },
      ip_quality: { status: 'low', section: { state: 'ready', observed_at: null, last_success_at: null, reason_code: '' } },
      renewal: { status: 'keep', section: { state: 'ready', observed_at: null, last_success_at: null, reason_code: '' } },
    },
    recent_activity: {
      section: { state: 'ready', observed_at: null, last_success_at: null, reason_code: '' },
      items: [],
    },
    facts: [],
    relations: [],
    capabilities: ['records_v2_read'],
  }
}

function detailFixture(): VPSAssetDetail {
  return {
    vps_id: 'vps_001',
    display_name: '东京边缘',
    provider_id: 'provider_001',
    provider_name: 'Example',
    product_name: 'VPS',
    order_ref: 'order_001',
    country: 'JP',
    region: 'Tokyo',
    city: 'Tokyo',
    datacenter: 'TK1',
    ipv4: '192.0.2.1',
    ipv6: '',
    ssh_host: '192.0.2.1',
    ssh_port: 22,
    ssh_user: 'root',
    os_name: 'Debian',
    virtualization: 'KVM',
    lifecycle_status: 'active',
    usage_status: 'in_use',
    renewal_decision: 'keep',
    importance: 'high',
    labels: ['edge'],
    note: '',
    active_monitoring_instance_link_count: 0,
    created_at: '2026-08-01T00:00:00Z',
    updated_at: '2026-08-20T00:00:00Z',
    monitoring_instance_links: [],
  }
}

function subscriptionFixture(): SubscriptionRecord {
  return {
    subscription_id: 'sub_001',
    vps_id: 'vps_001',
    price: 12.5,
    currency: 'USD',
    billing_cycle: 'monthly',
    billing_months: 1,
    billing_period_unit: 'month',
    billing_period_length: 1,
    monthly_price: 12.5,
    auto_renew: false,
    auto_renew_cancelled: false,
    renewal_mode: 'manual',
    status: 'active',
    payment_method: '',
    note: '',
    created_at: '2026-08-20T00:00:00Z',
    updated_at: '2026-08-20T00:00:00Z',
  }
}

function archiveReviewFixture(): ArchiveReview {
  return {
    vps: detailFixture(),
    subscriptions: [],
    monitoring_instance_links: [],
    services: [],
    domains: [],
    target_links: [],
    warnings: [],
    blockers: [],
    blocker_details: [],
    eligible: true,
  }
}

function deferredOverview() {
  let resolve!: (value: VPSOverview) => void
  let reject!: (reason: unknown) => void
  const promise = new Promise<VPSOverview>((resolvePromise, rejectPromise) => {
    resolve = resolvePromise
    reject = rejectPromise
  })
  return { promise, resolve, reject }
}

function DetailLocationProbe() {
  const location = useLocation()
  const [searchParams, setSearchParams] = useSearchParams()
  return (
    <>
      <span data-testid="detail-location" data-state={JSON.stringify(location.state ?? null)}>{location.pathname}{location.search}</span>
      <button
        type="button"
        onClick={() => {
          const next = new URLSearchParams(searchParams)
          next.set('section', 'facts')
          setSearchParams(next)
        }}
      >
        编辑无关查询
      </button>
    </>
  )
}

function renderDetail({
  initialEntry = '/vps/vps_001',
  nextEntry,
  reactStrictMode = false,
  showLocationProbe = false,
}: {
  initialEntry?: string | { pathname: string; search?: string; state?: unknown }
  nextEntry?: string
  reactStrictMode?: boolean
  showLocationProbe?: boolean
} = {}) {
  return render(
    <MemoryRouter initialEntries={[initialEntry]}>
      {nextEntry ? <Link to={nextEntry}>切换测试 VPS</Link> : null}
      {showLocationProbe ? <DetailLocationProbe /> : null}
      <Routes>
        <Route path="/vps/:vpsId" element={<VPSDetailPage />} />
        <Route path="/archive/:vpsId" element={<div>Archive detail route</div>} />
      </Routes>
    </MemoryRouter>,
    { reactStrictMode },
  )
}

describe('VPSDetailPage gate', () => {
  afterEach(() => {
    vi.restoreAllMocks()
  })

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
    vi.spyOn(api, 'listSubscriptions').mockResolvedValue([])
    vi.spyOn(api, 'listVPSServices').mockResolvedValue([])
    vi.spyOn(api, 'listVPSDomains').mockResolvedValue([])
  })


  it('reuses one pending capability probe through StrictMode effect replay', async () => {
    const probe = deferredOverview()
    const get = vi.spyOn(recordsApi, 'getVPSOverview').mockReturnValue(probe.promise)

    renderDetail({ reactStrictMode: true })

    await waitFor(() => expect(get).toHaveBeenCalledTimes(1))
    probe.resolve(overviewFixture())

    expect(await screen.findByRole('heading', { name: '东京边缘' })).toBeInTheDocument()
    expect(get).toHaveBeenCalledTimes(1)
  })

  it('starts exactly one new gate probe for a StrictMode retry revision', async () => {
    const initial = deferredOverview()
    const retry = deferredOverview()
    const get = vi.spyOn(recordsApi, 'getVPSOverview')
      .mockReturnValueOnce(initial.promise)
      .mockReturnValue(retry.promise)

    renderDetail({ reactStrictMode: true })

    await waitFor(() => expect(get).toHaveBeenCalledTimes(1))
    initial.reject(new TypeError('private initial transport'))
    await screen.findByRole('heading', { name: '无法加载 VPS 概览' })

    fireEvent.click(screen.getByRole('button', { name: '重试' }))

    await waitFor(() => expect(get).toHaveBeenCalledTimes(2))
    retry.resolve(overviewFixture())
    expect(await screen.findByRole('heading', { name: '东京边缘' })).toBeInTheDocument()
    expect(get).toHaveBeenCalledTimes(2)
  })

  it('does not let a resolved A gate mount a duplicate B owner during a route transition', async () => {
    const overviewA = overviewFixture('vps_a', 'A 概览')
    const overviewB = overviewFixture('vps_b', 'B 概览')
    const pendingB = deferredOverview()
    const get = vi.spyOn(recordsApi, 'getVPSOverview').mockImplementation((vpsId) => {
      if (vpsId === 'vps_a') return Promise.resolve(overviewA)
      if (vpsId === 'vps_b') return pendingB.promise
      throw new Error(`unexpected VPS ${vpsId}`)
    })

    renderDetail({ initialEntry: '/vps/vps_a', nextEntry: '/vps/vps_b' })
    expect(await screen.findByRole('heading', { name: 'A 概览' })).toBeInTheDocument()
    expect(get.mock.calls.filter(([vpsId]) => vpsId === 'vps_a')).toHaveLength(1)

    fireEvent.click(screen.getByRole('link', { name: '切换测试 VPS' }))

    expect(screen.queryByRole('heading', { name: 'A 概览' })).not.toBeInTheDocument()
    await waitFor(() => {
      expect(get.mock.calls.filter(([vpsId]) => vpsId === 'vps_b')).toHaveLength(1)
    })

    pendingB.resolve(overviewB)
    expect(await screen.findByRole('heading', { name: 'B 概览' })).toBeInTheDocument()
    expect(get.mock.calls.map(([vpsId]) => vpsId)).toEqual(['vps_a', 'vps_b'])
  })

  it('keeps B visible when an earlier pending A probe settles late', async () => {
    const pendingA = deferredOverview()
    const pendingB = deferredOverview()
    const get = vi.spyOn(recordsApi, 'getVPSOverview').mockImplementation((vpsId) => {
      if (vpsId === 'vps_a') return pendingA.promise
      if (vpsId === 'vps_b') return pendingB.promise
      throw new Error(`unexpected VPS ${vpsId}`)
    })

    renderDetail({ initialEntry: '/vps/vps_a', nextEntry: '/vps/vps_b' })
    await waitFor(() => expect(get).toHaveBeenCalledWith('vps_a'))

    fireEvent.click(screen.getByRole('link', { name: '切换测试 VPS' }))
    await waitFor(() => expect(get).toHaveBeenCalledWith('vps_b'))
    pendingB.resolve(overviewFixture('vps_b', 'B 概览'))
    expect(await screen.findByRole('heading', { name: 'B 概览' })).toBeInTheDocument()

    pendingA.resolve(overviewFixture('vps_a', 'A 概览'))
    await waitFor(() => expect(screen.getByRole('heading', { name: 'B 概览' })).toBeInTheDocument())
    expect(screen.queryByRole('heading', { name: 'A 概览' })).not.toBeInTheDocument()
    expect(get.mock.calls.map(([vpsId]) => vpsId)).toEqual(['vps_a', 'vps_b'])
  })

  it('uses overview composition when records_v2_read is present', async () => {
    const get = vi.spyOn(recordsApi, 'getVPSOverview').mockResolvedValue(overviewFixture())

    renderDetail()

    await waitFor(() => expect(screen.getByRole('heading', { name: '东京边缘' })).toBeInTheDocument())
    expect(screen.getByRole('link', { name: '新建记录' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '管理' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: '概览' })).toHaveAttribute('aria-current', 'page')
    // Gate probe seeds the overview route — no duplicate first-paint fetch.
    expect(get).toHaveBeenCalledTimes(1)
  })

  it('retries a degraded section through the existing full-overview owner', async () => {
    const degraded = overviewFixture()
    degraded.summary.ip_quality.section = {
      state: 'stale',
      observed_at: '2026-08-19T00:00:00Z',
      last_success_at: '2026-08-19T00:00:00Z',
      reason_code: 'ip_quality_stale',
    }
    let resolveRefresh!: (value: VPSOverview) => void
    const refresh = new Promise<VPSOverview>((resolve) => {
      resolveRefresh = resolve
    })
    const get = vi.spyOn(recordsApi, 'getVPSOverview')
      .mockResolvedValueOnce(degraded)
      .mockImplementationOnce(() => refresh)

    renderDetail()

    const retry = await screen.findByRole('button', { name: '刷新 概览 IP 质量' })

    fireEvent.click(retry)

    await waitFor(() => expect(get).toHaveBeenCalledTimes(2))
    expect(get).toHaveBeenNthCalledWith(2, 'vps_001')
    expect(screen.getByRole('heading', { name: '东京边缘' })).toBeInTheDocument()
    expect(retry).toBeDisabled()

    resolveRefresh(overviewFixture())
    await waitFor(() => expect(screen.queryByRole('button', { name: '刷新 概览 IP 质量' })).not.toBeInTheDocument())

    expect(screen.getByRole('heading', { name: '东京边缘' })).toBeInTheDocument()
  })

  it('keeps the overview mounted and resets retry state when a refresh rejects', async () => {
    const degraded = overviewFixture()
    degraded.summary.ip_quality.section = {
      state: 'unavailable',
      observed_at: '2026-08-19T00:00:00Z',
      last_success_at: '2026-08-19T00:00:00Z',
      reason_code: 'ip_quality_unavailable',
    }
    let rejectRefresh!: (reason: unknown) => void
    const refresh = new Promise<VPSOverview>((_resolve, reject) => {
      rejectRefresh = reject
    })
    const get = vi.spyOn(recordsApi, 'getVPSOverview')
      .mockResolvedValueOnce(degraded)
      .mockImplementationOnce(() => refresh)

    renderDetail()

    const retry = await screen.findByRole('button', { name: '重试 概览 IP 质量' })

    fireEvent.click(retry)

    await waitFor(() => expect(get).toHaveBeenCalledTimes(2))
    expect(screen.getByRole('heading', { name: '东京边缘' })).toBeInTheDocument()
    expect(retry).toBeDisabled()

    rejectRefresh(new ApiError(503, 'refresh unavailable', { code: 'overview_unavailable' }))

    await waitFor(() => expect(retry).toBeEnabled())
    expect(screen.getByRole('heading', { name: '东京边缘' })).toBeInTheDocument()
    expect(get).toHaveBeenCalledTimes(2)
  })

  it('moves focus into the management menu and returns it on Escape', async () => {
    vi.spyOn(recordsApi, 'getVPSOverview').mockResolvedValue(overviewFixture())

    renderDetail()

    const manage = await screen.findByRole('button', { name: '管理' })
    manage.focus()
    fireEvent.click(manage)

    const firstItem = screen.getByRole('menuitem', { name: '编辑事实' })
    await waitFor(() => expect(firstItem).toHaveFocus())
    fireEvent.keyDown(document, { key: 'Escape' })

    expect(screen.queryByRole('menu')).not.toBeInTheDocument()
    await waitFor(() => expect(manage).toHaveFocus())
  })

  it('opens the real facts editor from the overview management menu', async () => {
    vi.spyOn(recordsApi, 'getVPSOverview').mockResolvedValue(overviewFixture())
    const getDetail = vi.spyOn(api, 'getVPSAsset').mockResolvedValue(detailFixture())
    vi.spyOn(api, 'listProviders').mockResolvedValue([])

    renderDetail()

    fireEvent.click(await screen.findByRole('button', { name: '管理' }))
    fireEvent.click(screen.getByRole('menuitem', { name: '编辑事实' }))

    expect(await screen.findByRole('dialog', { name: '编辑 VPS 事实' })).toBeInTheDocument()
    expect(screen.getByRole('textbox', { name: 'VPS 名称' })).toHaveValue('东京边缘')
    expect(screen.queryByText('管理面板')).not.toBeInTheDocument()
    expect(getDetail).toHaveBeenCalledWith('vps_001')
  })

  it('retries a failed action-detail read without leaving the panel', async () => {
    vi.spyOn(recordsApi, 'getVPSOverview').mockResolvedValue(overviewFixture())
    const getDetail = vi.spyOn(api, 'getVPSAsset')
      .mockResolvedValueOnce(detailFixture())
      .mockRejectedValueOnce(new ApiError(503, 'detail unavailable'))
      .mockResolvedValueOnce(detailFixture())
    vi.spyOn(api, 'listProviders').mockResolvedValue([])

    renderDetail()
    await waitFor(() => expect(getDetail).toHaveBeenCalledTimes(1))

    fireEvent.click(await screen.findByRole('button', { name: '管理' }))
    fireEvent.click(screen.getByRole('menuitem', { name: '编辑事实' }))

    const dialog = await screen.findByRole('dialog', { name: '编辑 VPS 事实' })
    expect(await within(dialog).findByText('detail unavailable')).toBeInTheDocument()
    fireEvent.click(within(dialog).getByRole('button', { name: '重试加载' }))

    expect(await screen.findByRole('textbox', { name: 'VPS 名称' })).toHaveValue('东京边缘')
    expect(getDetail).toHaveBeenCalledTimes(3)
  })

  it('keeps the overview visible when a successful write is followed by refresh failure', async () => {
    vi.spyOn(recordsApi, 'getVPSOverview')
      .mockResolvedValueOnce(overviewFixture())
      .mockRejectedValueOnce(new ApiError(500, 'refresh failed', { code: 'internal_error' }))
    vi.spyOn(api, 'getVPSAsset').mockResolvedValue(detailFixture())
    vi.spyOn(api, 'listProviders').mockResolvedValue([])
    vi.spyOn(api, 'updateVPSAsset').mockResolvedValue(detailFixture())

    renderDetail()

    fireEvent.click(await screen.findByRole('button', { name: '管理' }))
    fireEvent.click(screen.getByRole('menuitem', { name: '编辑事实' }))
    const nameInput = await screen.findByRole('textbox', { name: 'VPS 名称' })
    fireEvent.change(nameInput, { target: { value: '东京边缘 2' } })
    fireEvent.click(screen.getByRole('button', { name: '保存基础信息' }))

    expect(await screen.findByText(/基础信息已更新，但概览刷新失败/)).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: '东京边缘' })).toBeInTheDocument()
    expect(screen.queryByText('VPS 概览不可用')).not.toBeInTheDocument()
  })

  it('keeps a rejected facts draft open for correction and retry', async () => {
    vi.spyOn(recordsApi, 'getVPSOverview').mockResolvedValue(overviewFixture())
    vi.spyOn(api, 'getVPSAsset').mockResolvedValue(detailFixture())
    vi.spyOn(api, 'listProviders').mockResolvedValue([])
    vi.spyOn(api, 'updateVPSAsset').mockRejectedValue(new ApiError(422, '名称已被占用'))

    renderDetail()

    fireEvent.click(await screen.findByRole('button', { name: '管理' }))
    fireEvent.click(screen.getByRole('menuitem', { name: '编辑事实' }))
    const nameInput = await screen.findByRole('textbox', { name: 'VPS 名称' })
    fireEvent.change(nameInput, { target: { value: '重复名称' } })
    fireEvent.click(screen.getByRole('button', { name: '保存基础信息' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('名称已被占用')
    expect(screen.getByRole('dialog', { name: '编辑 VPS 事实' })).toBeInTheDocument()
    expect(screen.getByRole('textbox', { name: 'VPS 名称' })).toHaveValue('重复名称')
  })

  it('updates the renewal decision from the overview management menu', async () => {
    vi.spyOn(recordsApi, 'getVPSOverview').mockResolvedValue(overviewFixture())
    vi.spyOn(api, 'getVPSAsset').mockResolvedValue(detailFixture())
    const update = vi.spyOn(api, 'updateVPSAsset').mockResolvedValue({
      ...detailFixture(),
      renewal_subscription_linkage: {
        status: 'no_active_subscription',
        candidate_count: 0,
        updated: false,
        message: '未找到 active 订阅。',
      },
    })

    renderDetail()

    fireEvent.click(await screen.findByRole('button', { name: '管理' }))
    fireEvent.click(screen.getByRole('menuitem', { name: '续费决策' }))

    const dialog = await screen.findByRole('dialog', { name: '续费决策' })
    fireEvent.click(within(dialog).getByRole('radio', { name: '决定不续费' }))
    fireEvent.change(screen.getByRole('textbox', { name: '决策理由' }), {
      target: { value: '等待下月价格确认' },
    })
    fireEvent.click(screen.getByRole('button', { name: '保存续费决策' }))

    await waitFor(() => expect(dialog).not.toBeInTheDocument())
    expect(update).toHaveBeenCalledWith('vps_001', {
      renewal_decision: 'cancel',
      renewal_reason: '等待下月价格确认',
      renewal_review_at: null,
    }, { expectedUpdatedAt: '2026-08-20T00:00:00Z' })
    expect(screen.getByRole('status')).toHaveTextContent('续费决策已更新，概览已刷新。未找到 active 订阅。')
    expect(screen.queryByRole('link', { name: '新增订阅' })).not.toBeInTheDocument()
  })

  it('creates a subscription fact from the overview management menu', async () => {
    vi.spyOn(recordsApi, 'getVPSOverview').mockResolvedValue(overviewFixture())
    vi.spyOn(api, 'getVPSAsset').mockResolvedValue(detailFixture())
    const create = vi.spyOn(api, 'createVPSSubscription').mockResolvedValue(subscriptionFixture())

    renderDetail()

    fireEvent.click(await screen.findByRole('button', { name: '管理' }))
    fireEvent.click(screen.getByRole('menuitem', { name: '订阅' }))

    const dialog = await screen.findByRole('dialog', { name: '新增订阅' })
    fireEvent.change(screen.getByRole('spinbutton', { name: '价格' }), {
      target: { value: '12.5' },
    })
    fireEvent.click(screen.getByRole('button', { name: '新增订阅' }))

    await waitFor(() => expect(dialog).not.toBeInTheDocument())
    expect(create).toHaveBeenCalledWith(
      'vps_001',
      expect.objectContaining({
        price: 12.5,
        currency: 'USD',
        billing_period_unit: 'month',
        billing_period_length: 1,
        renewal_mode: 'manual',
      }),
      expect.stringMatching(/^[0-9a-f-]{36}$/i),
    )
    expect(screen.getByRole('status')).toHaveTextContent('订阅已添加，概览已刷新')
  })

  it('offers the VPS expiry as a one-click renewal date without prefilling unknown dates', async () => {
    vi.spyOn(recordsApi, 'getVPSOverview').mockResolvedValue(overviewFixture())
    vi.spyOn(api, 'getVPSAsset').mockResolvedValue({ ...detailFixture(), validity_mode: 'fixed', expires_at: '2026-10-25' })
    const create = vi.spyOn(api, 'createVPSSubscription').mockResolvedValue(subscriptionFixture())

    renderDetail()
    fireEvent.click(await screen.findByRole('button', { name: '管理' }))
    fireEvent.click(screen.getByRole('menuitem', { name: '订阅' }))
    const dialog = await screen.findByRole('dialog', { name: '新增订阅' })
    expect(within(dialog).getByLabelText('续费日期')).toHaveValue('')
    expect(within(dialog).getByLabelText('开始日期')).toHaveValue('')

    fireEvent.click(within(dialog).getByRole('button', { name: '使用 VPS 到期日 2026-10-25' }))
    expect(within(dialog).getByLabelText('续费日期')).toHaveValue('2026-10-25')
    expect(within(dialog).queryByRole('button', { name: /使用 VPS 到期日/ })).not.toBeInTheDocument()
    fireEvent.change(screen.getByRole('spinbutton', { name: '价格' }), { target: { value: '9' } })
    fireEvent.click(screen.getByRole('button', { name: '新增订阅' }))

    await waitFor(() => expect(dialog).not.toBeInTheDocument())
    expect(create).toHaveBeenCalledWith('vps_001', expect.objectContaining({ renew_at: '2026-10-25', started_at: null }), expect.any(String))
    // 成功反馈悬浮在视口底部，关闭对话框后可见。
    expect(screen.getByRole('status')).toHaveClass('asset-operation-feedback--floating')
  })

  it('names a new subscription after the VPS unless the user renames or clears it', async () => {
    vi.spyOn(recordsApi, 'getVPSOverview').mockResolvedValue(overviewFixture())
    const detail = detailFixture()
    vi.spyOn(api, 'getVPSAsset').mockResolvedValue(detail)
    const create = vi.spyOn(api, 'createVPSSubscription').mockResolvedValue(subscriptionFixture())
    const openDialog = async () => {
      fireEvent.click(await screen.findByRole('button', { name: '管理' }))
      fireEvent.click(screen.getByRole('menuitem', { name: '订阅' }))
      return screen.findByRole('dialog', { name: '新增订阅' })
    }
    const submit = async (dialog: HTMLElement) => {
      fireEvent.change(within(dialog).getByRole('spinbutton', { name: '价格' }), { target: { value: '9' } })
      fireEvent.click(within(dialog).getByRole('button', { name: '新增订阅' }))
      await waitFor(() => expect(dialog).not.toBeInTheDocument())
    }

    renderDetail()
    let dialog = await openDialog()
    expect(within(dialog).getByRole('textbox', { name: '订阅名称' })).toHaveValue(detail.display_name)
    await submit(dialog)
    expect(create).toHaveBeenLastCalledWith('vps_001', expect.objectContaining({ display_name: detail.display_name }), expect.any(String))

    dialog = await openDialog()
    fireEvent.change(within(dialog).getByRole('textbox', { name: '订阅名称' }), { target: { value: '  东京 2C4G 年付 ' } })
    await submit(dialog)
    expect(create).toHaveBeenLastCalledWith('vps_001', expect.objectContaining({ display_name: '东京 2C4G 年付' }), expect.any(String))

    dialog = await openDialog()
    fireEvent.change(within(dialog).getByRole('textbox', { name: '订阅名称' }), { target: { value: '' } })
    // 清空后保持为空，不被 VPS 名称填回。
    expect(within(dialog).getByRole('textbox', { name: '订阅名称' })).toHaveValue('')
    await submit(dialog)
    expect(create).toHaveBeenLastCalledWith('vps_001', expect.objectContaining({ display_name: '' }), expect.any(String))
  })

  it('fills the start date with the local today only when the user asks', async () => {
    vi.spyOn(recordsApi, 'getVPSOverview').mockResolvedValue(overviewFixture())
    vi.spyOn(api, 'getVPSAsset').mockResolvedValue(detailFixture())
    const create = vi.spyOn(api, 'createVPSSubscription').mockResolvedValue(subscriptionFixture())
    // 东八区 11 月 1 日凌晨，UTC 仍是 10 月 31 日：必须取本地日历日，不能用 toISOString 截取。
    const originalTZ = process.env.TZ
    process.env.TZ = 'Asia/Shanghai'
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date('2026-10-31T17:30:00Z'))
    const today = '2026-11-01'
    onTestFinished(() => {
      vi.useRealTimers()
      if (originalTZ === undefined) delete process.env.TZ
      else process.env.TZ = originalTZ
    })

    renderDetail()
    fireEvent.click(await screen.findByRole('button', { name: '管理' }))
    fireEvent.click(screen.getByRole('menuitem', { name: '订阅' }))
    const dialog = await screen.findByRole('dialog', { name: '新增订阅' })
    expect(within(dialog).getByLabelText('开始日期')).toHaveValue('')

    fireEvent.click(within(dialog).getByRole('button', { name: '开始日期填今天' }))
    expect(within(dialog).getByLabelText('开始日期')).toHaveValue(today)
    expect(within(dialog).queryByRole('button', { name: '开始日期填今天' })).not.toBeInTheDocument()
    fireEvent.change(screen.getByRole('spinbutton', { name: '价格' }), { target: { value: '9' } })
    fireEvent.click(screen.getByRole('button', { name: '新增订阅' }))

    await waitFor(() => expect(dialog).not.toBeInTheDocument())
    expect(create).toHaveBeenCalledWith('vps_001', expect.objectContaining({ started_at: today, renew_at: null }), expect.any(String))
  })

  it.each(['monitoring', 'monitoring-instance-create'])(
    'opens the monitoring onboarding once for workbench=%s and consumes the query',
    async (workbench) => {
      vi.spyOn(recordsApi, 'getVPSOverview').mockResolvedValue(overviewFixture())
      const getDetail = vi.spyOn(api, 'getVPSAsset').mockResolvedValue(detailFixture())

      renderDetail({
        initialEntry: { pathname: '/vps/vps_001', search: `?workbench=${workbench}`, state: { vpsInventoryHref: '/vps?workspace=workbench&view=unlinked&q=Tokyo&selected=vps_001' } },
        showLocationProbe: true,
      })

      expect(await screen.findByRole('dialog', { name: '接入/升级 agent' })).toBeInTheDocument()
      expect(await screen.findByRole('textbox', { name: '监控实例名称' })).toHaveValue('东京边缘')
      await waitFor(() => expect(screen.getByTestId('detail-location')).not.toHaveTextContent('workbench='))
      expect(screen.getByTestId('detail-location')).toHaveTextContent('/vps/vps_001')
      expect(getDetail).toHaveBeenCalledTimes(2)

      fireEvent.click(screen.getByRole('button', { name: '取消' }))
      await waitFor(() => expect(screen.queryByRole('dialog', { name: '接入/升级 agent' })).not.toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: '编辑无关查询' }))

      await waitFor(() => expect(screen.getByTestId('detail-location')).toHaveTextContent('?section=facts'))
      expect(screen.queryByRole('dialog', { name: '接入/升级 agent' })).not.toBeInTheDocument()
      expect(getDetail).toHaveBeenCalledTimes(2)
    },
  )

  it('consumes a rejected workbench query without opening a panel', async () => {
    vi.spyOn(recordsApi, 'getVPSOverview').mockResolvedValue(overviewFixture())
    const getDetail = vi.spyOn(api, 'getVPSAsset')

    renderDetail({
      initialEntry: '/vps/vps_001?workbench=cancellation',
      showLocationProbe: true,
    })

    expect(await screen.findByRole('heading', { name: '东京边缘' })).toBeInTheDocument()
    await waitFor(() => expect(screen.getByTestId('detail-location')).not.toHaveTextContent('workbench='))
    expect(screen.getByTestId('detail-location')).toHaveTextContent('/vps/vps_001')
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(getDetail).toHaveBeenCalledWith('vps_001')
  })

  it.each([
    { lifecycle: 'archived' as const, capabilities: ['records_v2_read'] },
    { lifecycle: 'archived' as const, capabilities: [] as string[] },
  ])('redirects $lifecycle VPS to archive when capabilities=$capabilities', async ({ lifecycle, capabilities }) => {
    const overview = overviewFixture()
    overview.identity.lifecycle_status = lifecycle
    overview.capabilities = capabilities
    vi.spyOn(recordsApi, 'getVPSOverview').mockResolvedValue(overview)
    const inventoryState = {
      vpsInventoryHref: '/vps?workspace=ledger&q=Tokyo&selected=vps_001',
      extraProvenance: 'keep-me',
    }
    renderDetail({
      initialEntry: { pathname: '/vps/vps_001', state: inventoryState },
      showLocationProbe: true,
    })
    expect(await screen.findByText('Archive detail route')).toBeInTheDocument()
    expect(screen.getByTestId('detail-location')).toHaveTextContent('/archive/vps_001')
    expect(screen.getByTestId('detail-location')).toHaveAttribute('data-state', JSON.stringify(inventoryState))
    expect(screen.queryByRole('button', { name: '管理' })).not.toBeInTheDocument()
    expect(screen.queryByRole('link', { name: '新建记录' })).not.toBeInTheDocument()
    expect(screen.queryByText('Legacy VPS detail shell')).not.toBeInTheDocument()
  })




  it('requires a fresh eligible archive review and exact display-name confirmation', async () => {
    vi.spyOn(recordsApi, 'getVPSOverview').mockResolvedValue(toCancelOverview())
    const review = vi.spyOn(api, 'getVPSArchiveReview').mockResolvedValue(archiveReviewFixture())
    const archive = vi.spyOn(api, 'archiveVPS').mockResolvedValue(archiveReviewFixture())
    const inventoryState = {
      vpsInventoryHref: '/vps?workspace=ledger&q=Tokyo&selected=vps_001',
      extraProvenance: 'keep-me',
    }

    renderDetail({
      initialEntry: { pathname: '/vps/vps_001', state: inventoryState },
      showLocationProbe: true,
    })

    fireEvent.click(await screen.findByRole('button', { name: '管理' }))
    fireEvent.click(screen.getByRole('menuitem', { name: '结束使用并归档' }))

    const dialog = await screen.findByRole('alertdialog', { name: '结束使用并归档' })
    // 弹窗先以加载态出现，等审查结果渲染后再操作确认表单。
    await within(dialog).findByRole('textbox', { name: '归档原因' })
    const confirm = screen.getByRole('button', { name: '结束使用并归档' })
    expect(confirm).toBeDisabled()
    fireEvent.change(screen.getByRole('textbox', { name: '归档原因' }), {
      target: { value: '订阅已结束' },
    })
    fireEvent.change(screen.getByRole('textbox', { name: '输入 VPS 名称确认归档' }), {
      target: { value: '东京边缘' },
    })
    expect(confirm).toBeEnabled()
    fireEvent.click(confirm)

    await waitFor(() => expect(archive).toHaveBeenCalledWith('vps_001', {
      confirmation_name: '东京边缘',
      reason: '订阅已结束',
      preview_digest: '', never_connected_confirmation: false, idempotency_key: expect.any(String),
    }))
    expect(await screen.findByText('Archive detail route')).toBeInTheDocument()
    expect(screen.getByTestId('detail-location')).toHaveAttribute('data-state', JSON.stringify(inventoryState))
    expect(review).toHaveBeenCalledWith('vps_001')
  })

  it('explains an ineligible archive review and keeps confirmation disabled', async () => {
    vi.spyOn(recordsApi, 'getVPSOverview').mockResolvedValue(toCancelOverview())
    vi.spyOn(api, 'getVPSArchiveReview').mockResolvedValue({
      ...archiveReviewFixture(),
      eligible: false,
    })
    const archive = vi.spyOn(api, 'archiveVPS')

    renderDetail()

    fireEvent.click(await screen.findByRole('button', { name: '管理' }))
    fireEvent.click(screen.getByRole('menuitem', { name: '结束使用并归档' }))

    expect(screen.getByRole('button', { name: '结束使用并归档' })).toBeDisabled()
    expect(screen.getByRole('button', { name: '结束使用并归档' })).toBeDisabled()
    expect(archive).not.toHaveBeenCalled()
  })

  it('retries a failed archive review without leaving the confirmation flow', async () => {
    vi.spyOn(recordsApi, 'getVPSOverview').mockResolvedValue(toCancelOverview())
    const review = vi.spyOn(api, 'getVPSArchiveReview')
      .mockRejectedValueOnce(new ApiError(503, 'review unavailable'))
      .mockResolvedValueOnce(archiveReviewFixture())

    renderDetail()

    fireEvent.click(await screen.findByRole('button', { name: '管理' }))
    fireEvent.click(screen.getByRole('menuitem', { name: '结束使用并归档' }))

    expect(await within(screen.getByRole('alertdialog', { name: '结束使用并归档' })).findByText('review unavailable')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '重试加载' }))

    expect(await screen.findByRole('textbox', { name: '输入 VPS 名称确认归档' })).toBeInTheDocument()
    expect(screen.getByRole('alertdialog', { name: '结束使用并归档' })).toBeInTheDocument()
    expect(review).toHaveBeenCalledTimes(2)
  })

  it('preserves inventory state when overview refresh becomes terminal', async () => {
    const active = overviewFixture()
    active.anomalies = [{
      rule_id: 'source.unavailable.v1',
      severity: 'notice',
      title: '判断依据暂不可用',
      source: 'overview',
      primary_action: { id: 'retry_overview', label: '重试概览' },
      secondary_actions: [],
    }]
    const archived = overviewFixture()
    archived.identity.lifecycle_status = 'archived'
    vi.spyOn(recordsApi, 'getVPSOverview')
      .mockResolvedValueOnce(active)
      .mockResolvedValue(archived)
    const inventoryState = {
      vpsInventoryHref: '/vps?workspace=ledger&q=Tokyo&selected=vps_001',
      extraProvenance: 'keep-me',
    }

    renderDetail({
      initialEntry: { pathname: '/vps/vps_001', state: inventoryState },
      showLocationProbe: true,
    })

    expect(await screen.findByRole('heading', { name: '东京边缘' })).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '重试概览' }))

    expect(await screen.findByText('Archive detail route')).toBeInTheDocument()
    expect(screen.getByTestId('detail-location')).toHaveTextContent('/archive/vps_001')
    expect(screen.getByTestId('detail-location')).toHaveAttribute('data-state', JSON.stringify(inventoryState))
  })

  it('keeps inventory state and the archive dialog when archive write fails', async () => {
    vi.spyOn(recordsApi, 'getVPSOverview').mockResolvedValue(toCancelOverview())
    vi.spyOn(api, 'getVPSArchiveReview').mockResolvedValue(archiveReviewFixture())
    vi.spyOn(api, 'archiveVPS').mockRejectedValue(new ApiError(409, 'archive conflict'))
    const inventoryState = {
      vpsInventoryHref: '/vps?workspace=ledger&q=Tokyo&selected=vps_001',
      extraProvenance: 'keep-me',
    }

    renderDetail({
      initialEntry: { pathname: '/vps/vps_001', state: inventoryState },
      showLocationProbe: true,
    })

    fireEvent.click(await screen.findByRole('button', { name: '管理' }))
    fireEvent.click(screen.getByRole('menuitem', { name: '结束使用并归档' }))
    fireEvent.change(await screen.findByRole('textbox', { name: '归档原因' }), {
      target: { value: '订阅已结束' },
    })
    fireEvent.change(screen.getByRole('textbox', { name: '输入 VPS 名称确认归档' }), {
      target: { value: '东京边缘' },
    })
    fireEvent.click(screen.getByRole('button', { name: '结束使用并归档' }))

    expect(await within(screen.getByRole('alertdialog', { name: '结束使用并归档' })).findByText('archive conflict')).toBeInTheDocument()
    expect(screen.getByRole('alertdialog', { name: '结束使用并归档' })).toBeInTheDocument()
    expect(screen.getByTestId('detail-location')).toHaveTextContent('/vps/vps_001')
    expect(screen.getByTestId('detail-location')).toHaveAttribute('data-state', JSON.stringify(inventoryState))
    expect(screen.queryByText('Archive detail route')).not.toBeInTheDocument()
  })

  it('shows overview not-found when identity is missing', async () => {
    vi.spyOn(recordsApi, 'getVPSOverview').mockRejectedValue(
      new ApiError(404, 'private lookup detail', { code: 'resource_not_found' }),
    )

    renderDetail()

    await waitFor(() => expect(screen.getByText('未找到 VPS')).toBeInTheDocument())
    expect(screen.getByText('该 VPS 不存在，或当前账号无权查看。')).toBeInTheDocument()
    expect(screen.queryByText('private lookup detail')).not.toBeInTheDocument()
    expect(screen.queryByText('Legacy VPS detail shell')).not.toBeInTheDocument()
  })

  it('fails closed when overview capabilities are absent', async () => {
    const capabilityOff = overviewFixture()
    capabilityOff.capabilities = []
    const get = vi.spyOn(recordsApi, 'getVPSOverview').mockResolvedValue(capabilityOff)

    renderDetail()

    await waitFor(() => expect(screen.getByText('无法加载 VPS 概览')).toBeInTheDocument())
    expect(get).toHaveBeenCalledTimes(1)
  })

  it('fails closed when overview capability is unavailable', async () => {
    vi.spyOn(recordsApi, 'getVPSOverview').mockRejectedValue(
      new ApiError(503, 'overview unavailable', { code: 'overview_unavailable' }),
    )

    renderDetail()

    await waitFor(() => expect(screen.getByText('无法加载 VPS 概览')).toBeInTheDocument())
    expect(screen.queryByRole('button', { name: '管理' })).not.toBeInTheDocument()
  })

  it('does not silently fall back on overview server errors', async () => {
    vi.spyOn(recordsApi, 'getVPSOverview').mockRejectedValue(
      new ApiError(500, 'boom', { code: 'internal_error' }),
    )

    renderDetail()

    await waitFor(() => expect(screen.getByText('无法加载 VPS 概览')).toBeInTheDocument())
  })

  it.each([
    [
      'typed decoder error',
      new recordsApi.InvalidVPSOverviewResponseError('invalid_shape'),
      'Invalid VPS overview response',
    ],
    ['network error', new TypeError('private network endpoint'), 'private network endpoint'],
    [
      'unknown 503',
      new ApiError(503, 'private upstream timeout', { code: 'upstream_timeout' }),
      'private upstream timeout',
    ],
    [
      'other API error',
      new ApiError(500, 'private database failure', { code: 'internal_error' }),
      'private database failure',
    ],
  ])('shows a safe retryable gate for %s and recovers on the next probe', async (
    _caseName,
    failure,
    rawMessage,
  ) => {
    const get = vi.spyOn(recordsApi, 'getVPSOverview')
      .mockRejectedValueOnce(failure)
      .mockResolvedValueOnce(overviewFixture())

    renderDetail()

    await waitFor(() => expect(screen.getByText('无法加载 VPS 概览')).toBeInTheDocument())
    expect(screen.getByText('VPS 概览请求或响应校验失败，请重试。')).toBeInTheDocument()
    expect(screen.queryByText(rawMessage)).not.toBeInTheDocument()
    expect(screen.queryByText('Legacy VPS detail shell')).not.toBeInTheDocument()
    expect(get).toHaveBeenCalledTimes(1)

    fireEvent.click(screen.getByRole('button', { name: '重试' }))

    await waitFor(() => expect(get).toHaveBeenCalledTimes(2))
    await waitFor(() => expect(screen.getByRole('heading', { name: '东京边缘' })).toBeInTheDocument())
  })

  it('opens the subscription decision section for an asset-scoped hash', async () => {
    vi.spyOn(recordsApi, 'getVPSOverview').mockResolvedValue(overviewFixture())
    renderDetail({ initialEntry: '/vps/vps_001#vps-section-ops' })
    const heading = await screen.findByRole('heading', { name: '订阅与续费' })
    expect(heading.closest('section')).toHaveAttribute('id', 'vps-section-ops')
    expect(within(heading.closest('section')!).getByRole('button', { name: '设置续费决策' })).toBeInTheDocument()
  })

  it('exposes inline section actions and returns focus to the section opener on close', async () => {
    vi.spyOn(recordsApi, 'getVPSOverview').mockResolvedValue(overviewFixture())
    vi.spyOn(api, 'getVPSAsset').mockResolvedValue(detailFixture())
    vi.spyOn(api, 'listProviders').mockResolvedValue([])

    renderDetail()

    expect(await screen.findByRole('heading', { name: '东京边缘' })).toBeInTheDocument()
    const editBtn = await screen.findByRole('button', { name: '编辑资产信息' })
    const decisionBtn = screen.getByRole('button', { name: '设置续费决策' })
    const addSubBtn = await screen.findByRole('button', { name: '为此 VPS 新增订阅' })

    editBtn.focus()
    fireEvent.click(editBtn)
    const factsDialog = await screen.findByRole('dialog', { name: '编辑 VPS 事实' })
    fireEvent.click(within(factsDialog).getByRole('button', { name: '关闭' }))
    await waitFor(() => expect(screen.queryByRole('dialog', { name: '编辑 VPS 事实' })).not.toBeInTheDocument())
    expect(editBtn).toHaveFocus()

    decisionBtn.focus()
    fireEvent.click(decisionBtn)
    const decisionDialog = await screen.findByRole('dialog', { name: '续费决策' })
    fireEvent.click(within(decisionDialog).getByRole('button', { name: '关闭' }))
    await waitFor(() => expect(screen.queryByRole('dialog', { name: '续费决策' })).not.toBeInTheDocument())
    expect(decisionBtn).toHaveFocus()

    addSubBtn.focus()
    fireEvent.click(addSubBtn)
    const subscriptionDialog = await screen.findByRole('dialog', { name: '新增订阅' })
    fireEvent.click(within(subscriptionDialog).getByRole('button', { name: '关闭' }))
    await waitFor(() => expect(screen.queryByRole('dialog', { name: '新增订阅' })).not.toBeInTheDocument())
    expect(addSubBtn).toHaveFocus()
    expect(screen.getByRole('button', { name: '管理' })).not.toHaveFocus()
  })

  it('keeps supported agent onboarding in the relation dialog without link or unlink writes', async () => {
    const linked = {
      monitoring_instance_id: 'mi_001',
      display_name: '东京探针',
      group: 'edge',
      region: 'Tokyo',
      city: 'Tokyo',
      provider: 'Example',
      lifecycle_status: '已接入',
      monitoring_status: '启用',
      binding_status: '已绑定',
      current_health_status: '正常',
      last_heartbeat_at: '2026-08-20T00:00:00Z',
      current_active_incident_count: 0,
      current_primary_issue_summary: '',
      linked_at: '2026-08-01T00:00:00Z',
      note: '',
    }
    vi.spyOn(recordsApi, 'getVPSOverview').mockResolvedValue(overviewFixture())
    vi.spyOn(api, 'getVPSAsset').mockResolvedValue(detailFixture())
    vi.spyOn(api, 'listVPSMonitoringInstances').mockResolvedValue([linked])

    renderDetail()
    fireEvent.click(await screen.findByRole('button', { name: '查看关联状态' }))
    const dialog = await screen.findByRole('dialog', { name: '监控实例' })
    expect(await within(dialog).findByText('东京探针')).toBeInTheDocument()
    await waitFor(() => expect(within(dialog).getByRole('button', { name: '接入/升级 agent' })).toBeEnabled())
    expect(within(dialog).queryByRole('button', { name: '关联已有监控实例' })).not.toBeInTheDocument()
    expect(within(dialog).queryByRole('button', { name: '解除关联' })).not.toBeInTheDocument()
  })

  it('separates active unlink controls from add-link controls in VPSLifecycleWorkspace and supports cancel in VPSMaintenancePanel', async () => {
    vi.spyOn(api, 'listVPSAssociations').mockResolvedValue([
      {
        association_id: 'assoc_1',
        object_id: 'svc_1',
        vps_id: 'vps_001',
        address: '192.0.2.1',
        port: 443,
        started_at: '2026-08-01T00:00:00Z',
        end_reason: '',
        ended_by: '',
        snapshot: {},
      },
    ])
    vi.spyOn(api, 'listAssetServices').mockResolvedValue([{ service_id: 'svc_1', name: '边缘服务' } as never])
    vi.spyOn(api, 'listTargets').mockResolvedValue([])

    const { unmount } = render(<VPSLifecycleWorkspace vpsId="vps_001" kind="service" />)
    const unlink = await screen.findByRole('button', { name: '结束关联' })
    const add = screen.getByRole('button', { name: '关联已有服务' })
    expect(screen.queryByLabelText('结束关联原因')).not.toBeInTheDocument()
    fireEvent.click(unlink)
    expect(screen.getByLabelText('结束关联原因')).toBeInTheDocument()
    expect(add).toBeInTheDocument()
    unmount()

    const onClose = vi.fn()
    render(<VPSMaintenancePanel vpsId="vps_001" onChanged={vi.fn()} onClose={onClose} />)
    fireEvent.click(await screen.findByRole('button', { name: '取消' }))
    expect(onClose).toHaveBeenCalledTimes(1)
  })

  it('closes the production VPS 维护 dialog via Cancel when opened on VPSDetailPage', async () => {
    vi.spyOn(recordsApi, 'getVPSOverview').mockResolvedValue(overviewFixture())
    vi.spyOn(api, 'getVPSAsset').mockResolvedValue(detailFixture())
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      if (url === '/api/vps/vps_001/maintenance-review') {
        return new Response(JSON.stringify({
          vps_id: 'vps_001',
          active_action_id: '',
          preview_digest: 'maint_1',
          resources: [],
        }), { status: 200, headers: { 'Content-Type': 'application/json' } })
      }
      return new Response('{}', { status: 404 })
    }))

    renderDetail({ initialEntry: '/vps/vps_001' })
    const manageBtn = await screen.findByRole('button', { name: '管理' })
    fireEvent.click(manageBtn)
    fireEvent.click(await screen.findByRole('menuitem', { name: 'VPS 维护' }))
    const dialog = await screen.findByRole('dialog', { name: 'VPS 维护' })
    const cancelBtn = await within(dialog).findByRole('button', { name: '取消' })
    fireEvent.click(cancelBtn)
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'VPS 维护' })).not.toBeInTheDocument())
  })
})
