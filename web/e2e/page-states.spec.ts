import type {
  DashboardOverview,
  ProviderRecord,
  SubscriptionOverview,
  VPSAssetRecord,
} from '../src/lib/types'
import {
  dashboardOverviewFixture,
  subscriptionOverviewFixture,
  vpsAssetFixture,
} from '../src/pages/dashboard/dashboardTestFixtures'

import { apiRouteKey } from './fixtures/contracts'
import { expect, test } from './fixtures'
import {
  authenticatedProfile,
  dashboardProfile,
  comparisonWorkbenchHref,
  comparisonWorkbenchProfile,
  subjectActivityFixture,
  subjectActivityProfile,
  vpsOverviewFixture,
  vpsOverviewPartialFixture,
  vpsOverviewProfile,
} from './fixtures/profiles'

function controlledPromise(): { promise: Promise<void>; resolve: () => void } {
  let resolvePromise: (() => void) | undefined
  const promise = new Promise<void>((resolve) => {
    resolvePromise = resolve
  })
  return {
    promise,
    resolve: () => {
      if (!resolvePromise) throw new Error('controlled promise was not initialized')
      resolvePromise()
    },
  }
}

function dashboardStateOverview(
  overrides: Parameters<typeof dashboardOverviewFixture>[0] = {},
) {
  // These page states describe monitoring and maintenance, not stale probes.
  return dashboardOverviewFixture({ stale_target_count: 0, ...overrides })
}

function dashboardStateProfile(options: {
  overview?: DashboardOverview
  vps?: readonly VPSAssetRecord[]
  vpsStatus?: number
  subscription?: SubscriptionOverview
  dashboardWaitFor?: Promise<void>
} = {}) {
  return authenticatedProfile({
    ...dashboardProfile(),
    [apiRouteKey('GET', '/api/dashboard')]: {
      status: 200,
      body: options.overview ?? dashboardStateOverview(),
      ...(options.dashboardWaitFor ? { waitFor: options.dashboardWaitFor } : {}),
    },
    [apiRouteKey('GET', '/api/vps')]: {
      status: options.vpsStatus ?? 200,
      body: (options.vpsStatus ?? 200) >= 400
        ? { error: 'VPS inventory unavailable' }
        : options.vps ?? [vpsAssetFixture()],
    },
    [apiRouteKey('GET', '/api/subscriptions/overview')]: {
      status: 200,
      body: options.subscription ?? subscriptionOverviewFixture(),
    },
  })
}

const PROVIDER = {
  provider_id: 'pv_state',
  name: 'State Test Cloud',
  website: '',
  panel_url: '',
  account_hint: '',
  country: 'JP',
  note: '',
  rating: null,
  labels: [],
  created_at: '2026-07-01T00:00:00Z',
  updated_at: '2026-07-10T06:00:00Z',
} satisfies ProviderRecord

function providersStateProfile(options: {
  providers?: readonly ProviderRecord[]
  status?: number
  waitFor?: Promise<void>
} = {}) {
  const status = options.status ?? 200
  return authenticatedProfile({
    [apiRouteKey('GET', '/api/providers')]: {
      status,
      body: status >= 400
        ? { error: 'provider directory unavailable' }
        : options.providers ?? [],
      ...(options.waitFor ? { waitFor: options.waitFor } : {}),
    },
    [apiRouteKey('GET', '/api/vps')]: { status: 200, body: [] },
    [apiRouteKey('GET', '/api/subscriptions')]: { status: 200, body: [] },
  })
}

const DASHBOARD_MODES = [
  {
    name: 'critical',
    overview: dashboardStateOverview({
      abnormal_monitoring_instance_count: 2,
      severe_monitoring_instance_count: 1,
    }),
    action: '处理严重异常',
    href: '/events?severity=严重',
  },
  {
    name: 'abnormal',
    overview: dashboardStateOverview({
      abnormal_monitoring_instance_count: 1,
      severe_monitoring_instance_count: 0,
    }),
    action: '处理观测异常',
    href: '/monitoring?abnormal=1',
  },
  {
    name: 'maintenance',
    overview: dashboardStateOverview({
      maintenance_monitoring_instance_count: 1,
    }),
    action: '查看维护事件',
    href: '/events?maintenance_only=1',
  },
  {
    name: 'onboarding',
    overview: dashboardStateOverview({
      total_monitoring_instance_count: 0,
      total_target_count: 0,
    }),
    vps: [],
    action: '创建第一台 VPS',
    href: '/vps?create=1',
  },
  {
    name: 'stable',
    overview: dashboardStateOverview(),
    action: '核对 VPS 库存',
    href: '/vps',
  },
] as const

test('keeps Dashboard loading visible until its controlled response is released', async ({
  api,
  page,
}) => {
  const gate = controlledPromise()
  api.useProfile(dashboardStateProfile({ dashboardWaitFor: gate.promise }))

  await page.goto('/')

  await expect(page.getByRole('heading', { name: '正在加载工作台…' })).toBeVisible()
  gate.resolve()
  await expect(page.getByRole('link', { name: '核对 VPS 库存' })).toBeVisible()
})

for (const mode of DASHBOARD_MODES) {
  test(`renders the Dashboard ${mode.name} command surface`, async ({ api, page }) => {
    api.useProfile(dashboardStateProfile({
      overview: mode.overview,
      ...('vps' in mode ? { vps: mode.vps } : {}),
    }))

    await page.goto('/')

    const action = page.locator('.hf-head__actions').getByRole('link', { name: mode.action, exact: true })
    await expect(action).toBeVisible()
    await expect(action).toHaveAttribute('href', mode.href)
    await expect(page.getByRole('heading',{name:'工作台',level:1})).toBeVisible()
    if (mode.name === 'critical') {
      await expect(page.getByRole('heading',{name:'需要关注 2'})).toBeVisible()
    }
  })
}

test('does not turn a VPS 503 into Dashboard onboarding', async ({ api, page }) => {
  api.useProfile(dashboardStateProfile({
    overview: dashboardStateOverview({
      total_monitoring_instance_count: 0,
      total_target_count: 0,
    }),
    vpsStatus: 503,
  }))

  await page.goto('/')

  await expect(page.getByRole('button',{name:'重试局部数据'})).toBeVisible()
  await expect(page.getByRole('link', { name: '创建第一台 VPS' })).toHaveCount(0)
  await expect(page.getByText(/VPS.*不可用|VPS.*失败|关联覆盖不可用/).first()).toBeVisible()
})

test('Dashboard supporting retry does not reload its successful overview', async ({ api, page }) => {
  api.useProfile(dashboardStateProfile({ vpsStatus: 503 }))
  await page.goto('/')
  await expect(page.getByRole('button', { name: '重试局部数据' })).toBeVisible()

  expect(api.requestCount('GET', '/api/dashboard')).toBe(1)
  expect(api.requestCount('GET', '/api/vps')).toBe(1)
  expect(api.requestCount('GET', '/api/subscriptions/overview')).toBe(1)

  api.useProfile(dashboardStateProfile())
  await page.getByRole('button', { name: '重试局部数据' }).click()
  await expect(page.getByRole('button', { name: '重试局部数据' })).toHaveCount(0)
  await expect(page.getByRole('heading', { name: '主机状态' })).toBeVisible()

  expect(api.requestCount('GET', '/api/dashboard')).toBe(1)
  expect(api.requestCount('GET', '/api/vps')).toBe(2)
  expect(api.requestCount('GET', '/api/subscriptions/overview')).toBe(2)
})

test('renders PageState loading until the provider response gate opens', async ({ api, page }) => {
  const gate = controlledPromise()
  api.useProfile(providersStateProfile({ providers: [PROVIDER], waitFor: gate.promise }))

  await page.goto('/providers')

  await expect(page.getByRole('heading', { name: '正在加载服务商目录…' })).toBeVisible()
  gate.resolve()
  await expect(page.getByText(PROVIDER.name, { exact: true }).first()).toBeVisible()
})

test('renders the PageState empty surface for an explicit empty provider list', async ({
  api,
  page,
}) => {
  api.useProfile(providersStateProfile())

  await page.goto('/providers')

  await expect(page.getByRole('heading', { name: '尚未记录服务商' })).toBeVisible()
  await expect(page.getByRole('button', { name: '创建第一个服务商' })).toBeVisible()
})

test('retries only the provider page request group after a PageState error', async ({
  api,
  page,
}) => {
  api.useProfile(providersStateProfile({ status: 503 }))
  await page.goto('/providers')
  await expect(page.getByRole('heading', { name: '加载失败' })).toBeVisible()

  expect(api.requestCount('GET', '/api/dashboard')).toBe(1)
  expect(api.requestCount('GET', '/api/providers')).toBe(1)
  expect(api.requestCount('GET', '/api/vps')).toBe(1)
  expect(api.requestCount('GET', '/api/subscriptions')).toBe(1)

  api.useProfile(providersStateProfile({ providers: [PROVIDER] }))
  await page.getByRole('button', { name: '重试' }).click()

  await expect(page.getByText(PROVIDER.name, { exact: true }).first()).toBeVisible()
  expect(api.requestCount('GET', '/api/dashboard')).toBe(1)
  expect(api.requestCount('GET', '/api/providers')).toBe(2)
  expect(api.requestCount('GET', '/api/vps')).toBe(2)
  expect(api.requestCount('GET', '/api/subscriptions')).toBe(2)
})

test('renders the PageState success surface with provider workflow data', async ({
  api,
  page,
}) => {
  api.useProfile(providersStateProfile({ providers: [PROVIDER] }))

  await page.goto('/providers')

  await expect(page.getByText(PROVIDER.name, { exact: true }).first()).toBeVisible()
  await expect(page.getByRole('region', { name: '服务商目录' })).toBeVisible()
})

test('VPS 概览 keeps loading until the overview response is released', async ({
  api,
  page,
}) => {
  const gate = controlledPromise()
  api.useProfile(vpsOverviewProfile({ overviewWaitFor: gate.promise }))

  await page.goto('/vps/vps_001')
  await expect(page.getByRole('heading', { name: /正在(判定|加载)/ })).toBeVisible()
  gate.resolve()
  await expect(page.getByRole('heading', { name: 'Tokyo Edge' })).toBeVisible()
})

test('VPS 概览 rejects an empty 200 response and recovers only after retry', async ({
  api,
  page,
}) => {
  api.useProfile(authenticatedProfile({
    [apiRouteKey('GET', '/api/vps/vps_001/overview')]: {
      status: 200,
      body: {},
    },
  }))

  await page.goto('/vps/vps_001')

  await expect(page.getByRole('heading', { name: '无法加载 VPS 概览' })).toBeVisible()
  await expect(page.getByText('VPS 概览请求或响应校验失败，请重试。')).toBeVisible()
  await expect(page.locator('.vps-detail-page')).toHaveCount(0)
  expect(api.requestCount('GET', '/api/vps/vps_001/overview')).toBe(1)

  api.useProfile(vpsOverviewProfile())
  await page.getByRole('button', { name: '重试' }).click()

  await expect(page.getByRole('heading', { name: 'Tokyo Edge' })).toBeVisible()
  expect(api.requestCount('GET', '/api/vps/vps_001/overview')).toBe(2)
})

test('VPS 概览 healthy surface omits anomaly chrome', async ({ api, page }) => {
  api.useProfile(vpsOverviewProfile({ overview: vpsOverviewFixture({ anomalies: [] }) }))
  await page.goto('/vps/vps_001')
  await expect(page.getByRole('heading', { name: 'Tokyo Edge' })).toBeVisible()
  await expect(page.getByText('需要关注')).toHaveCount(0)
  await expect(page.getByRole('link', { name: '新建记录' })).toBeVisible()
  await expect(page.getByRole('link', { name: '活动', exact: true })).toHaveAttribute('href', '/vps/vps_001/activity')
  await expect(page.getByRole('button', { name: '管理', exact: true })).toBeVisible()
})

test('VPS 概览 anomaly surface inserts attention before summary', async ({ api, page }) => {
  api.useProfile(vpsOverviewProfile({
    overview: vpsOverviewFixture({
      anomalies: [{
        rule_id: 'renewal.due.soon.v1',
        severity: 'warning',
        title: '续费临期',
        detail: '7 天内到期',
        source: 'subscription',
        primary_action: { id: 'open_renewal_decision', label: '处理续费' },
        secondary_actions: [],
      }],
    }),
  }))
  await page.goto('/vps/vps_001')
  await expect(page.getByRole('heading', { name: '需要关注' })).toBeVisible()
  await expect(page.getByRole('button', { name: '处理续费' })).toBeVisible()
})

test('VPS 概览 keeps independently loaded resources available during partial overview failure', async ({ api, page }) => {
  const partial = vpsOverviewPartialFixture()
  api.useProfile(vpsOverviewProfile({ overview: partial }))
  await page.goto('/vps/vps_001')

  await expect(page.getByRole('heading', { name: 'Tokyo Edge' })).toBeVisible()
  await expect(page.getByRole('listitem', { name: 'IP 质量', exact: true })).toContainText('观测过期')
  await expect(page.getByLabel('续费新鲜度')).toContainText('暂不可用')
  await expect(page.getByText('Overview Gateway', { exact: true })).toBeVisible()
  await expect(page.getByText('edge.example.com', { exact: true })).toBeVisible()

  const refreshGate = controlledPromise()
  api.useProfile(vpsOverviewProfile({ overview: partial, overviewWaitFor: refreshGate.promise }))
  const retry = page.getByRole('button', { name: '刷新 概览 IP 质量' })

  await retry.focus()
  await page.keyboard.press('Enter')

  await expect.poll(() => api.requestCount('GET', '/api/vps/vps_001/overview')).toBe(2)
  await expect(page.getByRole('heading', { name: 'Tokyo Edge' })).toBeVisible()
  await expect(retry).toBeDisabled()
  refreshGate.resolve()
  await expect(retry).toBeEnabled()
})

test('单主体时间线 loading / empty / local-error states', async ({ api, page }) => {
  const gate = controlledPromise()
  api.useProfile(subjectActivityProfile({ activityWaitFor: gate.promise }))
  await page.goto('/vps/vps_001/activity')
  await expect(page.getByText(/正在加载活动/)).toBeVisible()
  gate.resolve()
  await expect(page.getByText('E2E 时间线条目')).toBeVisible()
  await page.waitForLoadState('networkidle')

  api.useProfile(subjectActivityProfile({
    activity: subjectActivityFixture({ items: [] }),
  }))
  await page.goto('/vps/vps_001/activity')
  await expect(page.getByText('还没有与该主体相关的活动')).toBeVisible()
  await page.waitForLoadState('networkidle')

  api.useProfile(subjectActivityProfile({ activityStatus: 503 }))
  await page.goto('/vps/vps_001/activity')
  await expect(page.getByRole('alert').filter({has:page.getByRole('button',{name:'重试'})})).toBeVisible()
})

test('横向比较工作台 keeps loading until the compare gate opens', async ({ api, page }) => {
  const gate = controlledPromise()
  api.useProfile(comparisonWorkbenchProfile({
    mode: 'host-partial',
    compareWaitFor: gate.promise,
  }))
  await page.goto(comparisonWorkbenchHref({
    mode: 'fixed',
    items: [{ snapshot_id: 'evs_cmpleft' }, { snapshot_id: 'evs_cmpright' }],
    baseline: 0,
    alignment: 'actual_coverage',
    tolerance_seconds: 60,
    kind: 'monitoring.host/v1',
    metric: 'cpu_usage_pct',
  }))
  await expect(page.getByText(/正在对齐并计算差异/)).toBeVisible()
  await expect(page.getByRole('button', { name: '取消比较' })).toBeVisible()
  gate.resolve()
  await expect(page.getByRole('button',{name:/可比性检查摘要/})).toBeVisible()
})
