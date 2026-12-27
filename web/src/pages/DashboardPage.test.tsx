import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import * as authContext from '../lib/auth-context'
import { targetObservationFixture } from '../lib/targetObservationFixture'
import { DashboardSummaryProvider } from '../lib/dashboardSummary-context'
import { DashboardPage } from './DashboardPage'
import {
  dashboardGroupSummaryFixture,
  dashboardOverviewFixture,
  subscriptionOverviewFixture,
  vpsAssetFixture,
} from './dashboard/dashboardTestFixtures'
import type { DashboardOverview, SubscriptionOverview, VPSAssetRecord } from '../lib/types'

function mockJSONResponse(body: unknown, status = 200) {
  return {
    ok: status >= 200 && status < 300,
    status,
    json: async () => body,
    text: async () => JSON.stringify(body),
  } as Response
}

type ResponseFixture<T> = {
  body: T
  status?: number
}

type DashboardResponses = {
  dashboard?: ResponseFixture<DashboardOverview | { error: string }>
  vps?: ResponseFixture<VPSAssetRecord[] | { error: string }>
  subscription?: ResponseFixture<SubscriptionOverview | { error: string }>
  recordTrash?: ResponseFixture<unknown>
}

function mockSession(manager: boolean) {
  vi.spyOn(authContext, 'useAuth').mockReturnValue({
    user: {
      user_id: 'u1',
      username: 'admin',
      role: 'admin',
      display_name: '',
      runtime_capabilities: { records: true, comparison: false, portability: false },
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

const RECORD_TRASH_ATTENTION = {
  version: 4,
  retention_days: 30,
  capacity_bytes: 1_000_000,
  status: 'active',
  first_enabled_at: '2026-12-01T00:00:00Z',
  managed_bytes: 2_000_000,
  protected_bytes: 0,
  total_bytes: 2_000_000,
  protected_count: 0,
  pending_count: 0,
  physical_released_bytes: null,
  next_expiry_at: null,
  supported: true,
  enabled: true,
  enabled_at: '2026-12-01T00:00:00Z',
  observed_at: '2026-12-15T00:00:00Z',
  earliest_cleanup_at: new Date(Date.now() + 3 * 3_600_000).toISOString(),
  attention_cleanup_at: new Date(Date.now() + 3 * 3_600_000).toISOString(),
  total_count: 5,
  overdue_count: 2,
  over_capacity_bytes: 1_000_000,
  grace_count: 5,
  attention_count: 3,
}

function renderDashboard(responses: DashboardResponses = {}) {
  const dashboard = responses.dashboard ?? {
    body: dashboardOverviewFixture(),
    status: 200,
  }
  const vps = responses.vps ?? {
    body: [vpsAssetFixture()],
    status: 200,
  }
  const subscription = responses.subscription ?? {
    body: subscriptionOverviewFixture(),
    status: 200,
  }
  const fetchMock = vi.fn((input: RequestInfo | URL) => {
    const url = String(input)
    if (url === '/api/dashboard') {
      return Promise.resolve(mockJSONResponse(dashboard.body, dashboard.status))
    }
    if (url === '/api/vps') {
      return Promise.resolve(mockJSONResponse(vps.body, vps.status))
    }
    if (url === '/api/subscriptions/overview') {
      return Promise.resolve(mockJSONResponse(subscription.body, subscription.status))
    }
    if (url === '/api/settings/record-trash' && responses.recordTrash) {
      return Promise.resolve(mockJSONResponse(responses.recordTrash.body, responses.recordTrash.status))
    }
    return Promise.resolve(mockJSONResponse({ error: `unhandled ${url}` }, 404))
  })
  vi.stubGlobal('fetch', fetchMock)

  return {
    fetchMock,
    ...render(
      <MemoryRouter>
        <DashboardPage />
      </MemoryRouter>,
    ),
  }
}

async function primaryAction() {
  await screen.findByRole('heading', { name: '工作台' })
  const head = document.querySelector('.hf-head') as HTMLElement
  expect(head).not.toBeNull()
  const links = within(head).getAllByRole('link')
  expect(links).toHaveLength(1)
  return links[0]
}

describe('DashboardPage record trash warning', () => {
  afterEach(() => {
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
  })

  it('warns a supervisor when grace items still need attention without blocking the dashboard', async () => {
    mockSession(true)
    renderDashboard({ recordTrash: { body: RECORD_TRASH_ATTENTION } })

    const warning = await screen.findByTestId('record-trash-dashboard-warning')
    expect(warning).toHaveTextContent('回收站 3 条记录在宽限期内')
    expect(warning).toHaveTextContent('3 小时后')
    expect(warning.querySelector('[data-tone="critical"]')).not.toBeNull()
    expect(within(warning).getByRole('link', { name: '查看回收站' })).toHaveAttribute('href', '/records/trash?filter=grace')
    expect(await screen.findByRole('heading', { name: '工作台' })).toBeInTheDocument()
  })

  it('rates urgency by the attention records, not by an unrelated earlier cleanup', async () => {
    mockSession(true)
    renderDashboard({
      recordTrash: {
        body: {
          ...RECORD_TRASH_ATTENTION,
          earliest_cleanup_at: new Date(Date.now() + 3_600_000).toISOString(),
          attention_cleanup_at: new Date(Date.now() + 3 * 24 * 3_600_000).toISOString(),
        },
      },
    })

    const warning = await screen.findByTestId('record-trash-dashboard-warning')
    expect(warning).toHaveTextContent('3 天后')
    expect(warning.querySelector('[data-tone="alert"]')).not.toBeNull()
    expect(warning.querySelector('[data-tone="critical"]')).toBeNull()
  })

  it('keeps the count but promises no time or urgency while cleanup is paused', async () => {
    mockSession(true)
    renderDashboard({ recordTrash: { body: { ...RECORD_TRASH_ATTENTION, status: 'blocked' } } })

    const warning = await screen.findByTestId('record-trash-dashboard-warning')
    expect(warning).toHaveTextContent('回收站 3 条记录在宽限期内')
    expect(warning).toHaveTextContent('自动清理已暂停，暂不删除')
    expect(warning).not.toHaveTextContent('起会被永久删除')
    expect(warning.querySelector('time')).toBeNull()
    expect(warning.querySelector('[data-tone="alert"]')).not.toBeNull()
  })

  it.each([
    ['automatic cleanup disabled', { ...RECORD_TRASH_ATTENTION, enabled: false, status: 'disabled' }],
    ['no remaining attention', { ...RECORD_TRASH_ATTENTION, attention_count: 0 }],
  ])('stays quiet when %s', async (_label, body) => {
    mockSession(true)
    const { fetchMock } = renderDashboard({ recordTrash: { body } })

    await screen.findByRole('heading', { name: '工作台' })
    await waitFor(() => expect(fetchMock.mock.calls.some(([url]) => String(url) === '/api/settings/record-trash')).toBe(true))
    expect(screen.queryByTestId('record-trash-dashboard-warning')).not.toBeInTheDocument()
  })

  it('does not read the trash policy for a non-supervisor', async () => {
    mockSession(false)
    const { fetchMock } = renderDashboard({ recordTrash: { body: RECORD_TRASH_ATTENTION } })

    await screen.findByRole('heading', { name: '工作台' })
    expect(fetchMock.mock.calls.some(([url]) => String(url).startsWith('/api/settings/record-trash'))).toBe(false)
  })
})

describe('DashboardPage', () => {
  beforeEach(() => {
    mockSession(false)
  })

  afterEach(() => {
    vi.useRealTimers()
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
    Object.defineProperty(document, 'visibilityState', {
      configurable: true,
      value: 'visible',
    })
  })

  it.each([
    {
      name: 'onboarding',
      overview: dashboardOverviewFixture({
        total_monitoring_instance_count: 0,
        total_target_count: 0,
      }),
      vps: [] as VPSAssetRecord[],
      label: '创建第一台 VPS',
      href: '/vps?create=1',
      heading: '建立第一条资产与观测链路',
    },
    {
      name: 'critical',
      overview: dashboardOverviewFixture({
        abnormal_monitoring_instance_count: 2,
        severe_monitoring_instance_count: 1,
      }),
      vps: [vpsAssetFixture()],
      label: '处理严重异常',
      href: '/events?severity=严重',
      heading: '严重异常需要立即处理',
    },
    {
      name: 'abnormal',
      overview: dashboardOverviewFixture({
        abnormal_monitoring_instance_count: 1,
      }),
      vps: [vpsAssetFixture()],
      label: '处理观测异常',
      href: '/monitoring?abnormal=1',
      heading: '观测异常需要处理',
    },
    {
      name: 'maintenance',
      overview: dashboardOverviewFixture({
        maintenance_monitoring_instance_count: 1,
      }),
      vps: [vpsAssetFixture()],
      label: '查看维护事件',
      href: '/events?maintenance_only=1',
      heading: '维护对象正在观察',
    },
    {
      name: 'stable',
      overview: dashboardOverviewFixture(),
      vps: [vpsAssetFixture()],
      label: '核对 VPS 库存',
      href: '/vps',
      heading: '当前没有紧急处理项',
    },
  ])('renders the $name mode with one primary action', async ({ name, overview, vps, label, href, heading }) => {
    renderDashboard({ dashboard: { body: overview }, vps: { body: vps } })

    expect(screen.getByText('正在加载工作台…')).toBeInTheDocument()
    expect(await screen.findByRole('heading', { name: '工作台' })).toBeInTheDocument()
    const action = await primaryAction()
    expect(action).toHaveAttribute('href', href)
    expect(action).toHaveTextContent(label)
    if (name === 'onboarding') {
      expect(screen.getByRole('heading', { name: '从第一台机器开始' })).toBeInTheDocument()
    } else if (name === 'maintenance' || name === 'stable') {
      expect(screen.getByText(heading)).toBeInTheDocument()
    }
    expect(screen.queryByText('最近事件摘要')).not.toBeInTheDocument()
    expect(screen.queryByText('系统快捷入口')).not.toBeInTheDocument()
    expect(screen.queryByText('资产总览')).not.toBeInTheDocument()
    expect(screen.queryByText('14天内续费')).not.toBeInTheDocument()
  })

  it('shows abnormal=2 and severe=1 without double-counting severe instances', async () => {
    renderDashboard({
      dashboard: {
        body: dashboardOverviewFixture({
          abnormal_monitoring_instance_count: 2,
          severe_monitoring_instance_count: 1,
        }),
      },
    })

    const queue = await screen.findByRole('heading', { name: /需要关注/ })
    const queueSection = queue.closest('section')!
    expect(within(queueSection).getByTitle('严重 1 已包含在异常总数内')).toBeInTheDocument()
    expect(within(queueSection).getByRole('link', { name: /异常主机 2/ })).toHaveAttribute('href', '/monitoring?abnormal=1')
    expect(within(queueSection).queryByRole('link', { name: /异常主机 3/ })).not.toBeInTheDocument()

    const summaryToggle = await screen.findByText('数据来源与核对口径')
    const disclosure = summaryToggle.closest('details')!
    await waitFor(() => expect(disclosure).not.toHaveAttribute('open'))
    fireEvent.click(summaryToggle)
    expect(disclosure).toHaveAttribute('open')
    expect(within(disclosure).getByText(/工作台摘要生成于/)).toBeInTheDocument()
    expect(within(disclosure).getByText(/严重已包含在异常总数内/)).toBeInTheDocument()
  })

  it('keeps VPS failure local and never presents false onboarding', async () => {
    renderDashboard({
      dashboard: {
        body: dashboardOverviewFixture({
          total_monitoring_instance_count: 0,
          total_target_count: 0,
        }),
      },
      vps: { body: { error: 'VPS unavailable' }, status: 503 },
    })

    expect(await screen.findByText(/VPS 清单读取失败，相关数字待确认/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '重试局部数据' })).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: '创建第一台 VPS' })).not.toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: '从第一台机器开始' })).not.toBeInTheDocument()
    expect(screen.getByText('关联覆盖不可用')).toBeInTheDocument()
    expect(screen.getByText('部分事实待确认')).toBeInTheDocument()
  })

  it('retries only supporting resources after a local failure', async () => {
    let vpsAttempts = 0
    const fetchMock = vi.fn((input: RequestInfo | URL) => {
      const url = String(input)
      if (url === '/api/dashboard') {
        return Promise.resolve(mockJSONResponse(dashboardOverviewFixture({
          total_monitoring_instance_count: 0,
          total_target_count: 0,
        })))
      }
      if (url === '/api/vps') {
        vpsAttempts += 1
        return Promise.resolve(
          vpsAttempts === 1
            ? mockJSONResponse({ error: 'VPS unavailable' }, 503)
            : mockJSONResponse([]),
        )
      }
      if (url === '/api/subscriptions/overview') {
        return Promise.resolve(mockJSONResponse(subscriptionOverviewFixture()))
      }
      return Promise.resolve(mockJSONResponse({ error: `unhandled ${url}` }, 404))
    })
    vi.stubGlobal('fetch', fetchMock)
    render(
      <MemoryRouter>
        <DashboardPage />
      </MemoryRouter>,
    )

    fireEvent.click(await screen.findByRole('button', { name: '重试局部数据' }))

    expect(await screen.findByRole('link', { name: '创建第一台 VPS' })).toHaveAttribute('href', '/vps?create=1')
    expect(fetchMock.mock.calls.filter(([url]) => String(url) === '/api/dashboard')).toHaveLength(1)
    expect(fetchMock.mock.calls.filter(([url]) => String(url) === '/api/vps')).toHaveLength(2)
  })

  it('labels subscription failure and its lower-precision dashboard fallback', async () => {
    renderDashboard({
      dashboard: {
        body: dashboardOverviewFixture({
          asset_summary: {
            renewal_due_30d_vps_count: 2,
            cost_by_currency: [
              { currency: 'USD', monthly_total: 42.5, yearly_total: 510 },
            ],
          },
        }),
      },
      subscription: {
        body: { error: 'subscription overview unavailable' },
        status: 503,
      },
    })

    expect(await screen.findByText(/订阅摘要读取失败，相关数字待确认/)).toBeInTheDocument()
    expect(screen.getByText(/续费队列暂不可用：subscription overview unavailable/)).toBeInTheDocument()
    expect(screen.getByText(/Dashboard 聚合摘要/)).toBeInTheDocument()
  })

  it('does not label a stable observability mode with asset attention as anomaly-free', async () => {
    renderDashboard({
      dashboard: {
        body: dashboardOverviewFixture({
          asset_summary: { unreviewed_vps_count: 2 },
        }),
      },
    })

    expect(await primaryAction()).toHaveAttribute(
      'href',
      '/asset-decisions?view=needs_decision&renew_within_days=30',
    )
    expect(screen.queryByText('摘要无异常')).not.toBeInTheDocument()
    expect(screen.getByText('资产判断等待核对')).toBeInTheDocument()
  })

  it('renders a retryable full-page error only for the dashboard request', async () => {
    renderDashboard({
      dashboard: { body: { error: 'dashboard unavailable' }, status: 503 },
    })

    expect(await screen.findByRole('heading', { name: '工作台不可用' })).toBeInTheDocument()
    expect(screen.getByText('dashboard unavailable')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '重试' })).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: '今日第一步' })).not.toBeInTheDocument()
  })

  it('shows the highest-priority abnormal objects as direct detail links', async () => {
    renderDashboard({
      dashboard: {
        body: dashboardOverviewFixture({
          abnormal_monitoring_instance_count: 1,
          abnormal_target_count: 1,
          severe_target_count: 1,
          abnormal_monitoring_instances: [{
            monitoring_instance_id: 'mi_001',
            display_name: 'Tokyo Edge',
            group: 'edge',
            region: 'ap-northeast-1',
            city: 'Tokyo',
            provider: 'aws',
            lifecycle_status: '在用',
            monitoring_status: '启用',
            current_health_status: '告警',
            last_heartbeat_at: '2026-07-10T06:20:00Z',
            current_active_incident_count: 2,
            current_primary_issue_summary: '磁盘使用率 92%',
          }],
          abnormal_targets: [{
            target_id: 'tg_001',
            name: 'Payments API',
            target_type: 'service',
            host: 'pay.example.com',
            base_port: 443,
            run_status: '启用',
            group: 'prod',
            current_health_status: '严重',
            observation_freshness: targetObservationFixture({
              target_id: 'tg_001',
              run_status: '启用',
              lifecycle_status: 'active',
              evaluated_at: '2026-07-10T06:25:00Z',
              last_failure_at: '2026-07-10T06:22:00Z',
            }),
            last_failure_at: '2026-07-10T06:22:00Z',
            current_active_incident_count: 1,
            current_primary_issue_summary: 'HTTPS 探测连续失败',
          }],
        }),
      },
    })

    const queue = await screen.findByRole('list', { name: '最高优先级异常对象' })
    const links = within(queue).getAllByRole('link')
    expect(links[0]).toHaveAttribute('href', '/targets/tg_001')
    expect(within(queue).getByRole('link', { name: /Payments API/ })).toHaveAttribute('href', '/targets/tg_001')
    expect(within(queue).getByRole('link', { name: /Tokyo Edge/ })).toHaveAttribute('href', '/monitoring/mi_001')
  })

  it('requests dashboard, VPS, and subscription overview independently', async () => {
    const { fetchMock } = renderDashboard()

    await waitFor(() => expect(screen.getByRole('heading', { name: '工作台' })).toBeInTheDocument())
    expect(fetchMock.mock.calls.map(([url]) => String(url))).toEqual(expect.arrayContaining([
      '/api/dashboard',
      '/api/vps',
      '/api/subscriptions/overview',
    ]))
  })

  it('previews bounded renewals and recent activity beside the fixed three judgements', async () => {
    const renewals = Array.from({ length: 7 }, (_, index) => ({
      subscription_id: `sub_${index}`,
      vps_id: `vps_${index}`,
      vps_display_name: `VPS ${index}`,
      display_name: `Plan ${index}`,
      provider_name: 'Example Cloud',
      renew_at: `2099-0${index + 1}-01`,
      monthly_price_base: 20,
      base_currency: 'CNY',
      currency: 'USD',
      renewal_decision: 'keep',
      lifecycle_status: 'active',
      exchange_rate_status: 'fresh' as const,
    }))
    renderDashboard({
      dashboard: {
        body: dashboardOverviewFixture({
          recent_events: Array.from({ length: 6 }, (_, index) => ({
            event_id: `ev_${index}`,
            incident_id: `inc_${index}`,
            incident_class: 'heartbeat',
            object_type: 'monitoring_instance' as const,
            object_id: 'mi_001',
            event_type: 'incident_started' as const,
            severity: '告警' as const,
            summary: `Tokyo Edge 事件 ${index}`,
            created_at: `2026-07-10T0${index}:00:00Z`,
          })),
        }),
      },
      subscription: { body: subscriptionOverviewFixture({ upcoming_renewals: renewals }) },
    })

    const renewalList = await screen.findByRole('list', { name: '即将续费的订阅' })
    const renewalLinks = within(renewalList).getAllByRole('link')
    expect(renewalLinks).toHaveLength(3)
    expect(renewalLinks[0]).toHaveAttribute('href', '/vps/vps_0')
    expect(renewalLinks[0]).toHaveTextContent('Plan 0')
    expect(screen.getByRole('link', { name: /7 笔/ })).toHaveAttribute('href', '/subscriptions?view=details')

    const activityHeading = screen.getByRole('heading', { name: '最近动态' })
    const activityList = within(activityHeading.closest('section')!).getByRole('list')
    expect(within(activityList).getAllByRole('listitem')).toHaveLength(5)
    expect(within(activityList).getAllByRole('listitem')[0]).toHaveTextContent('Tokyo Edge 事件 5')
    expect(screen.getByRole('link', { name: '事件流' })).toHaveAttribute('href', '/events')
  })

  it('exposes the 24h incident trend total in the activity tide instrument', async () => {
    renderDashboard({
      dashboard: {
        body: dashboardOverviewFixture({
          new_incident_trend_24h: Array.from({ length: 24 }, (_, index) => (index === 3 || index === 20 ? 1 : 0)),
        }),
      },
    })

    expect(await screen.findByRole('img', { name: /近 24 小时新增异常 2 次/ })).toBeInTheDocument()
    expect(screen.getByText('新增 2')).toBeInTheDocument()
  })

  it('labels a renewal queue at the backend cap as a lower bound', async () => {
    const renewals = Array.from({ length: 12 }, (_, index) => ({
      subscription_id: `sub_${index}`,
      vps_id: `vps_${index}`,
      vps_display_name: `VPS ${index}`,
      display_name: `Plan ${index}`,
      provider_name: 'Example Cloud',
      renew_at: `2099-01-${String(index + 1).padStart(2, '0')}`,
      monthly_price_base: 20,
      base_currency: 'CNY',
      currency: 'USD',
      renewal_decision: 'keep',
      lifecycle_status: 'active',
      exchange_rate_status: 'fresh' as const,
    }))
    renderDashboard({ subscription: { body: subscriptionOverviewFixture({ upcoming_renewals: renewals }) } })

    expect(await screen.findByRole('link', { name: /至少 12 笔/ })).toBeInTheDocument()
    const list = within(screen.getByRole('list', { name: '即将续费的订阅' }))
    expect(list.getAllByRole('link')).toHaveLength(3)
    fireEvent.click(screen.getByRole('button', { name: '再看 2 笔' }))
    expect(list.getAllByRole('link')).toHaveLength(5)
    expect(list.getAllByRole('link')[4]).toHaveTextContent('1 月 5 日')
    fireEvent.click(screen.getByRole('button', { name: '收起续费预览' }))
    expect(list.getAllByRole('link')).toHaveLength(3)
  })

  it('states monitoring coverage of active VPS in the workbench footer and provenance with its own source', async () => {
    renderDashboard({
      vps: {
        body: [
          vpsAssetFixture({ vps_id: 'vps_a', active_monitoring_instance_link_count: 1 }),
          vpsAssetFixture({ vps_id: 'vps_b', active_monitoring_instance_link_count: 0 }),
          vpsAssetFixture({ vps_id: 'vps_c', active_monitoring_instance_link_count: 0 }),
          vpsAssetFixture({ vps_id: 'vps_old', lifecycle_status: 'archived', active_monitoring_instance_link_count: 0 }),
        ],
        status: 200,
      },
    })
    const link = await screen.findByRole('link', { name: '在用 VPS 中 1/3 台已关联监控实例' })
    expect(link).toHaveAttribute('href', '/vps?workspace=workbench&view=unlinked')
    const disclosure = screen.getByText('数据来源与核对口径').closest('details')!
    fireEvent.click(screen.getByText('数据来源与核对口径'))
    expect(disclosure).toHaveTextContent('监控覆盖：在用 VPS 中 1/3 台已关联监控实例')
    expect(disclosure).toHaveTextContent('来源：VPS 清单')
    expect(within(disclosure).getByRole('link', { name: '查看未关联' })).toHaveAttribute('href', '/vps?workspace=workbench&view=unlinked')
  })

  it('degrades monitoring coverage when the VPS list fails instead of showing 0/M', async () => {
    renderDashboard({ vps: { body: { error: 'vps unavailable' }, status: 503 } })
    expect(await screen.findByText('关联覆盖不可用')).toBeInTheDocument()
    const disclosure = screen.getByText('数据来源与核对口径').closest('details')!
    fireEvent.click(screen.getByText('数据来源与核对口径'))
    expect(within(disclosure).getByText('监控覆盖暂不可用：VPS 清单读取失败。')).toBeInTheDocument()
    expect(within(disclosure).queryByRole('link', { name: '查看未关联' })).not.toBeInTheDocument()
  })

  it('places attention queue, fleet dial, activity, and renewals in workbench reading order', async () => {
    renderDashboard()
    const queue = await screen.findByRole('heading', { name: /需要关注/ })
    const fleet = screen.getByRole('heading', { name: '主机状态' })
    const activity = screen.getByRole('heading', { name: '最近动态' })
    const renewals = screen.getByRole('heading', { name: '即将续费' })
    expect(queue.compareDocumentPosition(fleet) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(fleet.compareDocumentPosition(activity) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(activity.compareDocumentPosition(renewals) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  })

  it('shortens the zero-anomaly wording on screen but keeps the full sentence for screen readers', async () => {
    renderDashboard({ dashboard: { body: dashboardOverviewFixture({ total_monitoring_instance_count: 1, notification_status: { feishu_configured: true } }), status: 200 } })
    const queue = await screen.findByRole('heading', { name: /需要关注/ })
    const signal = queue.closest('section')!.querySelector('.wb-zero')!
    expect(signal).toHaveTextContent('运行异常 0')
    expect(within(signal as HTMLElement).getByText('当前运行异常计数为 0')).toHaveClass('visually-hidden')
    expect(document.body).not.toHaveTextContent('系统正常')
  })

  it('warns when monitored objects have no notification channel', async () => {
    renderDashboard({ dashboard: { body: dashboardOverviewFixture({ total_monitoring_instance_count: 1 }), status: 200 } })
    expect(await screen.findByText(/未配置通知渠道.*不会推送/)).toBeInTheDocument()
    expect(screen.getByRole('link', { name: '配置通知' })).toHaveAttribute('href', '/settings?tab=notification')
  })

  it('omits the notification warning once a channel is configured', async () => {
    renderDashboard({
      dashboard: {
        body: dashboardOverviewFixture({ total_monitoring_instance_count: 1, notification_status: { feishu_configured: true } }),
        status: 200,
      },
    })
    await screen.findByRole('heading', { name: '工作台' })
    expect(screen.queryByText(/未配置通知渠道/)).not.toBeInTheDocument()
  })

  it('lists overdue renewals above the 90-day window and links the full queue', async () => {
    renderDashboard({
      subscription: {
        body: subscriptionOverviewFixture({
          snapshot_generated_at: '2026-10-09T08:00:00Z',
          upcoming_renewals: [],
          overdue_renewal_count: 4,
          overdue_renewals: [{
            subscription_id: 'sub_late',
            vps_id: 'vps_late',
            vps_display_name: 'ams-mail-08',
            display_name: '',
            provider_name: 'Example Cloud',
            renew_at: '2026-10-01',
            monthly_price_base: 20,
            base_currency: 'CNY',
            currency: 'USD',
            renewal_decision: 'keep',
            lifecycle_status: 'active',
            exchange_rate_status: 'fresh',
          }],
        }),
      },
    })

    const renewalList = await screen.findByRole('list', { name: '即将续费的订阅' })
    expect(within(renewalList).getByRole('link')).toHaveTextContent('逾期 8 天')
    expect(within(renewalList).getByRole('link')).toHaveAttribute('href', '/vps/vps_late')
    expect(screen.getByRole('link', { name: /已逾期 4 笔/ })).toHaveAttribute('href', '/subscriptions')
    expect(screen.getByText('未来 90 天内没有待续费的订阅。')).toBeInTheDocument()
  })

  it('labels renewal days as estimated when the subscription snapshot time is invalid', async () => {
    renderDashboard({
      subscription: {
        body: subscriptionOverviewFixture({
          snapshot_generated_at: 'invalid',
          upcoming_renewals: [{
            subscription_id: 'sub_1',
            vps_id: 'vps_1',
            vps_display_name: 'VPS 1',
            display_name: 'Plan 1',
            provider_name: 'Example Cloud',
            renew_at: '2099-01-01',
            monthly_price_base: 20,
            base_currency: 'CNY',
            currency: 'USD',
            renewal_decision: 'keep',
            lifecycle_status: 'active',
            exchange_rate_status: 'fresh',
          }],
        }),
      },
    })

    expect(await screen.findByText('天数按接收时间估算')).toBeInTheDocument()
  })

  it('keeps the renewal preview honest when the subscription overview fails', async () => {
    renderDashboard({
      subscription: { body: { error: 'subscription unavailable' }, status: 503 },
    })

    expect(await screen.findByText(/续费队列暂不可用/)).toBeInTheDocument()
    expect(screen.queryByRole('list', { name: '即将续费的订阅' })).not.toBeInTheDocument()
    expect(screen.queryByText(/内没有待续费的订阅/)).not.toBeInTheDocument()
  })

  it('links stale targets separately from abnormal counts and keeps the group', async () => {
    renderDashboard({
      dashboard: {
        body: dashboardOverviewFixture({
          abnormal_target_count: 2,
          stale_target_count: 2,
          group_summaries: [
            dashboardGroupSummaryFixture({ group: 'edge', stale_target_count: 2 }),
            dashboardGroupSummaryFixture({ group: '未分组', stale_target_count: 0 }),
          ],
        }),
      },
    })

    const queueHeading = await screen.findByRole('heading', { name: /需要关注/ })
    const queue = queueHeading.closest('section')!
    expect(within(queue).getByRole('link', { name: /异常入口 2/ })).toBeInTheDocument()
    expect(within(queue).queryByRole('link', { name: /异常入口 4/ })).not.toBeInTheDocument()
    expect(within(queue).getByRole('link', { name: '观测过期 2' })).toHaveAttribute('href', '/targets?view=stale')
    expect(within(queue).getByRole('link', { name: 'edge 观测过期 2' })).toHaveAttribute('href', '/targets?view=stale&group=edge')
    expect(within(queue).queryByRole('link', { name: /未分组/ })).not.toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: '按 Group 分布' })).not.toBeInTheDocument()
  })

  it('keeps the last dashboard snapshot when a later read fails', async () => {
    let dashboardCalls = 0
    const fetchMock = vi.fn((input: RequestInfo | URL) => {
      const url = String(input)
      if (url === '/api/dashboard') {
        dashboardCalls += 1
        if (dashboardCalls === 1) {
          return Promise.resolve(mockJSONResponse(dashboardOverviewFixture({
            abnormal_target_count: 2,
            stale_target_count: 3,
            snapshot_generated_at: '2026-07-10T06:25:00Z',
          })))
        }
        return Promise.resolve(mockJSONResponse({ error: 'dashboard unavailable' }, 503))
      }
      if (url === '/api/vps') return Promise.resolve(mockJSONResponse([vpsAssetFixture()]))
      if (url === '/api/subscriptions/overview') return Promise.resolve(mockJSONResponse(subscriptionOverviewFixture()))
      return Promise.resolve(mockJSONResponse({ error: `unhandled ${url}` }, 404))
    })
    vi.stubGlobal('fetch', fetchMock)
    render(
      <MemoryRouter>
        <DashboardPage />
      </MemoryRouter>,
    )

    expect(await screen.findByRole('link', { name: '观测过期 3' })).toBeInTheDocument()
    fireEvent(window, new Event('focus'))
    await waitFor(() => expect(screen.getByText(/更新失败，显示/)).toBeInTheDocument())
    expect(screen.getByRole('link', { name: /异常入口 2/ })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: '观测过期 3' })).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: '工作台不可用' })).not.toBeInTheDocument()
  })

  it('clears the dashboard after an authorization or not-found refresh', async () => {
    let dashboardCalls = 0
    const fetchMock = vi.fn((input: RequestInfo | URL) => {
      const url = String(input)
      if (url === '/api/dashboard') {
        dashboardCalls += 1
        if (dashboardCalls === 1) {
          return Promise.resolve(mockJSONResponse(dashboardOverviewFixture({ stale_target_count: 2 })))
        }
        return Promise.resolve(mockJSONResponse({ error: 'missing' }, 404))
      }
      if (url === '/api/vps') return Promise.resolve(mockJSONResponse([vpsAssetFixture()]))
      if (url === '/api/subscriptions/overview') return Promise.resolve(mockJSONResponse(subscriptionOverviewFixture()))
      return Promise.resolve(mockJSONResponse({ error: `unhandled ${url}` }, 404))
    })
    vi.stubGlobal('fetch', fetchMock)
    render(
      <MemoryRouter>
        <DashboardPage />
      </MemoryRouter>,
    )

    expect(await screen.findByRole('link', { name: '观测过期 2' })).toBeInTheDocument()
    fireEvent(window, new Event('focus'))
    expect(await screen.findByRole('heading', { name: '工作台不可用' })).toBeInTheDocument()
    expect(screen.getByText('工作台不存在')).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: /观测过期/ })).not.toBeInTheDocument()
    expect(screen.queryByText(/更新失败，显示/)).not.toBeInTheDocument()
  })

  it('refreshes the visible dashboard every 30 seconds and skips the hidden interval', async () => {
    vi.useFakeTimers()
    let dashboardCalls = 0
    const fetchMock = vi.fn((input: RequestInfo | URL) => {
      const url = String(input)
      if (url === '/api/dashboard') {
        dashboardCalls += 1
        return Promise.resolve(mockJSONResponse(dashboardOverviewFixture({
          stale_target_count: dashboardCalls,
        })))
      }
      if (url === '/api/vps') return Promise.resolve(mockJSONResponse([vpsAssetFixture()]))
      if (url === '/api/subscriptions/overview') return Promise.resolve(mockJSONResponse(subscriptionOverviewFixture()))
      return Promise.resolve(mockJSONResponse({ error: `unhandled ${url}` }, 404))
    })
    vi.stubGlobal('fetch', fetchMock)
    render(
      <MemoryRouter>
        <DashboardPage />
      </MemoryRouter>,
    )
    await act(async () => {})
    expect(dashboardCalls).toBe(1)

    await act(async () => {
      vi.advanceTimersByTime(30_000)
    })
    expect(dashboardCalls).toBe(2)

    Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'hidden' })
    fireEvent(document, new Event('visibilitychange'))
    fireEvent(window, new Event('focus'))
    await act(async () => {
      vi.advanceTimersByTime(30_000)
    })
    expect(dashboardCalls).toBe(2)
  })

  it('does not apply a dashboard response after the page unmounts', async () => {
    let resolveDashboard: (response: Response) => void = () => {}
    const pending = new Promise<Response>((resolve) => {
      resolveDashboard = resolve
    })
    const fetchMock = vi.fn((input: RequestInfo | URL) => {
      const url = String(input)
      if (url === '/api/dashboard') return pending
      if (url === '/api/vps') return Promise.resolve(mockJSONResponse([vpsAssetFixture()]))
      if (url === '/api/subscriptions/overview') return Promise.resolve(mockJSONResponse(subscriptionOverviewFixture()))
      return Promise.resolve(mockJSONResponse({ error: `unhandled ${url}` }, 404))
    })
    vi.stubGlobal('fetch', fetchMock)
    const view = render(
      <MemoryRouter>
        <DashboardPage />
      </MemoryRouter>,
    )
    view.unmount()
    resolveDashboard(mockJSONResponse(dashboardOverviewFixture({
      abnormal_target_count: 9,
      stale_target_count: 9,
    })))
    await act(async () => {})
    expect(screen.queryByRole('heading', { name: '工作台' })).not.toBeInTheDocument()
    expect(screen.queryByRole('link', { name: /观测过期/ })).not.toBeInTheDocument()
  })

  it('surfaces stale subscription exchange rates in the provenance summary', async () => {
    renderDashboard({
      subscription: {
        body: subscriptionOverviewFixture({ current_stale_rate_count: 1 }),
      },
    })

    const summaryToggle = await screen.findByText('数据来源与核对口径')
    fireEvent.click(summaryToggle)
    expect(summaryToggle.closest('details')).toHaveTextContent(/汇率过期 1 项/)
  })

  it('reuses shared DashboardSummaryProvider state without calling /api/dashboard and maps refresh/fatal errors', async () => {
    const fetchMock = vi.fn((input: RequestInfo | URL) => {
      const url = String(input)
      if (url === '/api/vps') return Promise.resolve(mockJSONResponse([vpsAssetFixture()]))
      if (url === '/api/subscriptions/overview') return Promise.resolve(mockJSONResponse(subscriptionOverviewFixture()))
      return Promise.resolve(mockJSONResponse({ error: `unexpected ${url}` }, 500))
    })
    vi.stubGlobal('fetch', fetchMock)

    const retryOverview = vi.fn()
    const overview = dashboardOverviewFixture({ abnormal_target_count: 1 })
    const view = render(
      <MemoryRouter>
        <DashboardSummaryProvider
          summary={{ status: 'success', overview, error: null }}
          loadedAt="2026-07-10T06:26:00Z"
          retryOverview={retryOverview}
        >
          <DashboardPage />
        </DashboardSummaryProvider>
      </MemoryRouter>,
    )

    expect(await screen.findByRole('link', { name: '处理观测异常' })).toBeInTheDocument()
    expect(fetchMock.mock.calls.filter(([url]) => String(url) === '/api/dashboard')).toHaveLength(0)

    view.rerender(
      <MemoryRouter>
        <DashboardSummaryProvider
          summary={{ status: 'error', overview, error: 'refresh failed' }}
          loadedAt="2026-07-10T06:26:00Z"
          retryOverview={retryOverview}
        >
          <DashboardPage />
        </DashboardSummaryProvider>
      </MemoryRouter>,
    )
    expect(screen.getByText(/更新失败，显示/)).toBeInTheDocument()

    view.rerender(
      <MemoryRouter>
        <DashboardSummaryProvider
          summary={{ status: 'error', overview: null, error: 'summary unavailable' }}
          loadedAt={null}
          retryOverview={retryOverview}
        >
          <DashboardPage />
        </DashboardSummaryProvider>
      </MemoryRouter>,
    )
    expect(screen.getByRole('heading', { name: '工作台不可用' })).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '重试' }))
    expect(retryOverview).toHaveBeenCalledTimes(1)
  })

  it('keeps :port intact inside attention meta, avoids zero-filling target sparkline gaps, and shows refresh notice on failure', async () => {
    const cleanOverview = dashboardOverviewFixture({
      abnormal_target_count: 1,
      abnormal_targets: [
        {
          target_id: 'tg_port',
          name: 'api.edge.houfeng.invalid',
          target_type: 'service',
          host: 'api.edge.houfeng.invalid',
          base_port: 443,
          run_status: '启用',
          group: 'edge',
          current_health_status: '告警',
          observation_freshness: targetObservationFixture({
            target_id: 'tg_port',
            run_status: '启用',
            lifecycle_status: 'active',
            evaluated_at: '2026-07-10T06:24:00Z',
            last_failure_at: '2026-07-10T06:22:00Z',
          }),
          last_failure_at: '2026-07-10T06:22:00Z',
          current_active_incident_count: 1,
          current_primary_issue_summary: 'TLS 超时',
        },
      ],
    })
    const fetchMock = vi.fn((input: RequestInfo | URL) => {
      const url = String(input)
      if (url === '/api/vps') return Promise.resolve(mockJSONResponse([vpsAssetFixture()]))
      if (url === '/api/subscriptions/overview') return Promise.resolve(mockJSONResponse(subscriptionOverviewFixture()))
      if (url.startsWith('/api/targets/sparklines')) {
        return Promise.resolve(mockJSONResponse({
          targets: { tg_port: { latency: [120, 0, 0] } },
          bucket_presence: { tg_port: { latency: [true, false, false] } },
        }))
      }
      return Promise.resolve(mockJSONResponse({ error: `unexpected ${url}` }, 404))
    })
    vi.stubGlobal('fetch', fetchMock)

    const { rerender } = render(
      <MemoryRouter>
        <DashboardSummaryProvider
          summary={{ status: 'success', overview: cleanOverview, error: null }}
          loadedAt="2026-07-10T06:26:00Z"
          retryOverview={vi.fn()}
        >
          <DashboardPage />
        </DashboardSummaryProvider>
      </MemoryRouter>,
    )

    const issueLink = await screen.findByRole('link', { name: /api\.edge\.houfeng\.invalid/ })
    expect(within(issueLink).getByTitle('api.edge.houfeng.invalid:443')).toBeInTheDocument()
    // Trailing gap with bucket_presence=false must not render 0 ms from zero-filled backend float64 slices.
    expect(issueLink).not.toHaveTextContent('0 ms')
    expect(issueLink).not.toHaveTextContent('0ms')

    rerender(
      <MemoryRouter>
        <DashboardSummaryProvider
          summary={{ status: 'error', overview: cleanOverview, error: 'refresh timed out' }}
          loadedAt="2026-07-10T06:26:00Z"
          retryOverview={vi.fn()}
        >
          <DashboardPage />
        </DashboardSummaryProvider>
      </MemoryRouter>,
    )
    expect(screen.getByText(/更新失败，显示/)).toBeInTheDocument()
  })

  it('expires old dial readings, keeps maintenance separate, and recovers on an explicit refresh', async () => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date('2026-07-10T06:30:00Z'))
    mockSession(false)
    let hostStatus = 200
    const alarmTime = Date.now() + 70_000
    vi.stubGlobal('fetch', vi.fn((input: RequestInfo | URL) => {
      const path = String(input)
      const host = { monitoring_instance_id: 'edge', display_name: 'Edge', monitoring_status: '启用', lifecycle_status: '已接入', binding_status: '已绑定', current_health_status: '正常', last_trusted_online_at: new Date().toISOString() }
      const alarmAt = Date.now() >= alarmTime ? new Date(alarmTime).toISOString() : undefined
      if (path === '/api/dashboard') return Promise.resolve(mockJSONResponse(dashboardOverviewFixture({
        snapshot_generated_at: alarmAt ?? new Date().toISOString(),
        ...(alarmAt ? {
          abnormal_monitoring_instance_count: 1,
          abnormal_monitoring_instances: [{ ...host, monitoring_instance_id: 'quiet', display_name: 'Quiet', group: '', region: '', city: '', provider: '', current_health_status: '告警', last_heartbeat_at: alarmAt, current_active_incident_count: 1, current_primary_issue_summary: '磁盘告警' }],
        } : {}),
      })))
      if (path === '/api/monitoring-instances') return Promise.resolve(mockJSONResponse([host, { ...host, monitoring_instance_id: 'quiet', display_name: 'Quiet', monitoring_status: '维护中' }], hostStatus))
      if (path.startsWith('/api/monitoring-instances/sparklines')) return Promise.resolve(mockJSONResponse({ monitoring_instances: { edge: { cpu_usage_pct: [42] } } }))
      if (path === '/api/settings') return Promise.resolve(mockJSONResponse({ incident_defaults: { heartbeat_interval_seconds: 10, stale_threshold_intervals: 3 } }))
      if (path === '/api/vps') return Promise.resolve(mockJSONResponse([vpsAssetFixture()]))
      if (path === '/api/subscriptions/overview') return Promise.resolve(mockJSONResponse(subscriptionOverviewFixture()))
      return Promise.resolve(mockJSONResponse({ targets: {} }))
    }))
    render(<MemoryRouter><DashboardPage /></MemoryRouter>)
    await act(async () => {})
    expect(screen.getByRole('link', { name: /Edge，正常.*42.0%/ })).toBeInTheDocument()
    await act(async () => { await vi.advanceTimersByTimeAsync(60_000) })
    expect(screen.getByRole('link', { name: /Edge，未知（心跳过期）.*当前占用未知/ })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: /Quiet，维护中/ })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: '0正常' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: '1心跳过期' })).toBeInTheDocument()
    await act(async () => { await vi.advanceTimersByTimeAsync(30_000) })
    expect(screen.getByRole('link', { name: /Quiet，告警/ })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: '0维护或暂停' })).toBeInTheDocument()
    const refresh = () => act(async () => { fireEvent.click(screen.getByRole('button', { name: '刷新工作台' })) })
    await refresh()
    expect(screen.getByRole('link', { name: /Quiet，维护中/ })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: /Edge，正常.*42.0%/ })).toBeInTheDocument()
    hostStatus = 503
    await refresh()
    expect(screen.getByText('主机清单暂不可用')).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: /Edge，正常/ })).toBeNull()
  })

  it('does not refetch auxiliary fleet/settings/trash requests on every 30s dashboard overview poll', async () => {
    vi.useFakeTimers()
    mockSession(true)
    let dashboardCalls = 0
    const counts = { hosts: 0, hostSpark: 0, targetSpark: 0, settings: 0, trash: 0 }
    const fetchMock = vi.fn((input: RequestInfo | URL) => {
      const url = String(input)
      if (url === '/api/dashboard') {
        dashboardCalls += 1
        return Promise.resolve(mockJSONResponse(dashboardOverviewFixture({
          snapshot_generated_at: `2026-07-10T06:${String(20 + dashboardCalls).padStart(2, '0')}:00Z`,
        })))
      }
      if (url === '/api/vps') return Promise.resolve(mockJSONResponse([vpsAssetFixture()]))
      if (url === '/api/subscriptions/overview') return Promise.resolve(mockJSONResponse(subscriptionOverviewFixture()))
      if (url === '/api/monitoring-instances') {
        counts.hosts += 1
        return Promise.resolve(mockJSONResponse([]))
      }
      if (url.startsWith('/api/monitoring-instances/sparklines')) {
        counts.hostSpark += 1
        return Promise.resolve(mockJSONResponse({ monitoring_instances: {} }))
      }
      if (url.startsWith('/api/targets/sparklines')) {
        counts.targetSpark += 1
        return Promise.resolve(mockJSONResponse({ targets: {} }))
      }
      if (url === '/api/settings') {
        counts.settings += 1
        return Promise.resolve(mockJSONResponse({ incident_defaults: {} }))
      }
      if (url === '/api/settings/record-trash') {
        counts.trash += 1
        return Promise.resolve(mockJSONResponse({ ...RECORD_TRASH_ATTENTION, enabled: false, status: 'disabled' }))
      }
      return Promise.resolve(mockJSONResponse({}, 404))
    })
    vi.stubGlobal('fetch', fetchMock)
    render(
      <MemoryRouter>
        <DashboardPage />
      </MemoryRouter>,
    )
    await act(async () => {})
    expect(dashboardCalls).toBe(1)
    expect(counts).toEqual({ hosts: 1, hostSpark: 1, targetSpark: 1, settings: 1, trash: 1 })

    await act(async () => { vi.advanceTimersByTime(30_000) })
    await act(async () => { vi.advanceTimersByTime(30_000) })
    expect(dashboardCalls).toBe(3)
    expect(counts).toEqual({ hosts: 1, hostSpark: 1, targetSpark: 1, settings: 1, trash: 1 })
  })
})
