import type { Locator } from '@playwright/test'

import type { TargetRecord, TargetSparklinesResponse } from '../src/lib/types'
import { vpsAssetFixture } from '../src/pages/dashboard/dashboardTestFixtures'
import { expect, test } from './fixtures'
import { apiRouteKey } from './fixtures/contracts'
import { coreRouteProfile } from './fixtures/profiles'
import { expectNoDocumentOverflow } from './support/geometry'

async function overflowX(region: Locator) {
  return region.evaluate((element) => element.scrollWidth - element.clientWidth)
}

test('provider and audit workspaces reflow without hiding row actions', async ({api,page})=>{
  for(const route of ['/providers','/command-audit'] as const){
    api.useProfile(coreRouteProfile(route));await page.goto(route)
    const region=route==='/providers'?page.getByRole('region',{name:'服务商目录'}):page.getByRole('listbox',{name:/命令审计记录列表/})
    const action=route==='/providers'?region.getByRole('button',{name:/编辑服务商/}).first():region.getByRole('option').first()
    for(const width of [1440,390,1440]){
      await page.setViewportSize({width,height:900});await expect(region).toBeVisible();await page.evaluate(()=>document.fonts.ready)
      await expect.poll(() => overflowX(region)).toBeLessThanOrEqual(1)
      await action.focus();await expect(action).toBeFocused();await expect(action).toBeInViewport()
      await expectNoDocumentOverflow(page)
    }
  }
})

test('provider directory header merges counts into quick-view pills without repeating a separate summary bar', async ({ api, page }) => {
  api.useProfile(coreRouteProfile('/providers'))
  await page.setViewportSize({ width: 1440, height: 900 })
  await page.goto('/providers')
  await expect(page.getByLabel('服务商目录摘要')).toHaveCount(0)
  await expect(page.locator('.hf-head .badge')).toHaveCount(0)
  const tabs = page.getByRole('group', { name: '服务商视图' })
  await expect(tabs).toBeVisible()
  await expect(tabs).toContainText('全部')
  const search = page.getByRole('searchbox', { name: '搜索服务商' })
  const [tabsBox, searchBox] = await Promise.all([tabs.boundingBox(), search.boundingBox()])
  // 视图切换与搜索同一行。
  expect(Math.abs((tabsBox!.y + tabsBox!.height / 2) - (searchBox!.y + searchBox!.height / 2))).toBeLessThanOrEqual(2)

  await page.setViewportSize({ width: 390, height: 900 })
  await expectNoDocumentOverflow(page)
})

test('record inbox marks unread items and shows old timestamps once', async ({ api, page }) => {
  api.useProfile(coreRouteProfile('/record-inbox'))
  await page.setViewportSize({ width: 1440, height: 900 })
  await page.goto('/record-inbox')
  const item = page.getByRole('group', { name: '记录通知' }).getByRole('listitem').first()
  await expect(item).toHaveClass(/is-unread/)
  const signal = item.locator('time')
  expect(await signal.evaluate((element) => getComputedStyle(element,'::before').backgroundColor)).not.toBe('rgba(0, 0, 0, 0)')
  // 夹具事件早于相对时间范围（30 天），relative 已退回绝对日期：只显示一次，不出现“日期 · 日期”。
  await page.clock.setFixedTime(new Date('2026-09-29T04:00:00Z'))
  await page.reload()
  const timestamp = page.getByRole('group', { name: '记录通知' }).getByRole('listitem').first().locator('time')
  await expect(timestamp).toHaveAttribute('datetime','2026-08-17T09:30:00Z')
  await expect(timestamp).toHaveText('17:30')
  await expect(page.getByRole('button', { name: '查看“评论提及”的对象' })).toBeVisible()
})

test('ledger directory attention text keeps the warning colour', async ({ api, page }) => {
  api.useProfile({
    ...coreRouteProfile('/vps'),
    [apiRouteKey('GET', '/api/vps')]: {
      status: 200,
      body: [vpsAssetFixture({ renewal_decision: 'cancel', auto_renew_check: 'unchecked' })],
    },
  })
  await page.setViewportSize({ width: 1440, height: 900 })
  await page.goto('/vps?workspace=ledger')
  const attention = page.locator('.inv-slot .inv-attention .hf-state')
  await expect(attention).toHaveText('自动续费待核对')
  const [warn, line] = await Promise.all([
    attention.evaluate((element) => getComputedStyle(element).color),
    page.locator('.inv-slot__name').first().evaluate((element) => getComputedStyle(element).color),
  ])
  expect(warn).not.toBe(line)
  const expected = await page.evaluate(() => {
    const probe = document.createElement('span')
    probe.style.color = 'var(--t-alert)'
    document.body.append(probe)
    const color = getComputedStyle(probe).color
    probe.remove()
    return color
  })
  expect(warn).toBe(expected)
})

test('provider search keeps every keystroke and the caret during continuous typing', async ({ api, page }) => {
  api.useProfile(coreRouteProfile('/providers'))
  await page.goto('/providers')
  const search = page.getByRole('searchbox', { name: '搜索服务商', exact: true })
  await search.click()
  await search.pressSequentially('Cloud')
  await search.press('Home')
  await search.pressSequentially('Example ')
  await expect(search).toHaveValue('Example Cloud')
  await expect(page).toHaveURL((url) => url.pathname === '/providers' && url.searchParams.get('q') === 'Example Cloud')
  await expect(search).toBeFocused()
  expect(await search.evaluate((input: HTMLInputElement) => input.selectionStart)).toBe('Example '.length)
})

const TARGET_SPARKLINES_KEY = apiRouteKey('GET', '/api/targets/sparklines?metrics=latency&window=24h&downsample=24')

function targetFixture(overrides: Partial<TargetRecord> = {}): TargetRecord {
  return {
    target_id: 'tg_001',
    lifecycle_status: 'active',
    name: 'API 443 入口',
    target_type: 'service',
    host: 'api.example.invalid',
    base_port: 443,
    execution_monitoring_instance_labels: ['jp'],
    run_status: '启用',
    group: 'edge',
    labels: ['api'],
    note: '',
    current_health_status: '正常',
    current_active_incident_count: 0,
    enabled_probe_count: 0,
    observation_freshness: {
      state: 'unobserved',
      evaluated_at: '2026-08-20T09:00:00Z',
      enabled_probe_count: 0,
      fresh_probe_count: 0,
      pending_probe_count: 0,
      stale_probe_count: 0,
      probes: [],
    },
    matching_executor_count: 1,
    current_primary_issue_summary: '',
    created_at: '2026-08-01T00:00:00Z',
    updated_at: '2026-08-20T09:00:00Z',
    ...overrides,
  }
}

function targetDetailRoutes(target: TargetRecord) {
  const id = target.target_id
  return {
    [apiRouteKey('GET', `/api/targets/${id}`)]: { status: 200, body: target },
    [apiRouteKey('GET', `/api/targets/${id}/probe-items`)]: { status: 200, body: [] },
    [apiRouteKey('GET', `/api/targets/${id}/runtime-facts?window=24h`)]: {
      status: 200,
      body: { target_id: id, latest_probe_observations: [], recent_probe_observations: [] },
    },
    [apiRouteKey('GET', `/api/incidents?object_type=target&object_id=${id}`)]: { status: 200, body: [] },
    [apiRouteKey('GET', `/api/events?object_type=target&object_id=${id}`)]: { status: 200, body: { items: [] } },
  }
}

test('target search keeps continuous typing and the detail breadcrumb returns to the filtered list', async ({ api, page }) => {
  const target = targetFixture()
  api.useProfile({
    ...coreRouteProfile('/targets'),
    [apiRouteKey('GET', '/api/targets')]: { status: 200, body: [target] },
    ...targetDetailRoutes(target),
  })
  await page.goto('/targets')
  const search = page.getByRole('searchbox', { name: '搜索目标', exact: true })
  await search.click()
  await search.pressSequentially('443')
  await search.press('Home')
  await search.pressSequentially('API ')
  await expect(search).toHaveValue('API 443')
  await expect(search).toBeFocused()
  expect(await search.evaluate((input: HTMLInputElement) => input.selectionStart)).toBe('API '.length)
  await expect(page).toHaveURL((url) => url.pathname === '/targets' && url.searchParams.get('q') === 'API 443')

  await page.getByRole('link', { name: target.name, exact: true }).click()
  await expect(page).toHaveURL((url) => url.pathname === `/targets/${target.target_id}`)
  const back = page.locator('.hf-head').getByRole('link', { name: '返回入口探测列表', exact: true })
  await expect(back).toHaveAttribute('href', /^\/targets\?/u)
  await back.click()
  await expect(page).toHaveURL((url) => url.pathname === '/targets' && url.searchParams.get('q') === 'API 443')
  await expect(page.getByRole('searchbox', { name: '搜索目标', exact: true })).toHaveValue('API 443')

  // 直接打开详情没有来源列表，回退到不带筛选的清单。
  await page.goto(`/targets/${target.target_id}`)
  await expect(back).toHaveAttribute('href', '/targets')
})

function withoutTypedAttr() {
  const supports = CSS.supports.bind(CSS)
  CSS.supports = (property: string, value?: string) => {
    if (value?.startsWith('attr(')) return false
    return value === undefined ? supports(property) : supports(property, value)
  }
}

test('a slow or unavailable compatibility stylesheet offers a way back to the requested page', async ({ api, page, diagnostics }) => {
  api.useProfile(coreRouteProfile('/targets'))
  await page.addInitScript(withoutTypedAttr)
  let release!: () => void
  const delayed = new Promise<void>(resolve => { release = resolve })
  await page.route(/\/assets\/geometry-[^/]+\.css$/, async route => {
    const path = new URL(route.request().url()).pathname
    diagnostics.allowHttpError('GET', path, 503)
    diagnostics.allowRequestFailure('GET', path, 'net::ERR_ABORTED')
    await delayed
    await route.fulfill({ status: 503, contentType: 'text/css', body: '' })
  }, { times: 1 })
  await page.goto('/targets', { waitUntil: 'domcontentloaded' })
  try {
    await expect(page.getByText('正在加载图表样式')).toBeVisible()
  } finally {
    release()
  }
  await expect(page.getByText('图表样式加载失败')).toBeVisible()
  const retry = page.waitForResponse(/\/assets\/geometry-[^/]+\.css$/)
  await page.getByRole('button', { name: '重新加载' }).click()
  expect((await retry).ok()).toBe(true)
  await expect(page.getByRole('heading', { name: '入口探测' })).toBeVisible()
})

for (const geometry of ['native', 'fallback']) {
  test(`target trends keep measured zero buckets and count missing buckets as gaps (${geometry})`, async ({ api, page }) => {
    if (geometry === 'fallback') await page.addInitScript(withoutTypedAttr)
    const measured = targetFixture()
    const legacy = targetFixture({ target_id: 'tg_002', name: 'Legacy 入口', host: 'legacy.example.invalid' })
    // 服务端把空桶序列化为 0；bucket_presence 区分真实测得的 0 与缺口：
    // 第 5 桶为中间缺口，第 21 桶是最新一次实测 0 ms，末尾两桶尚无采样。
    const latency = Array.from({ length: 24 }, (_, index) => (index === 5 || index >= 21 ? 0 : 20 + index))
    const presence = latency.map((_, index) => index !== 5 && index < 22)
    const sparklines = {
      targets: {
        [measured.target_id]: { latency },
        // 旧响应没有 bucket_presence：0 仍按缺口处理，最新值取最后一个非零桶。
        [legacy.target_id]: { latency: [...Array.from({ length: 22 }, () => 48.5), 0, 0] },
      },
      bucket_presence: { [measured.target_id]: { latency: presence } },
    } satisfies TargetSparklinesResponse
    api.useProfile({
      ...coreRouteProfile('/targets'),
      [apiRouteKey('GET', '/api/targets')]: { status: 200, body: [measured, legacy] },
      [TARGET_SPARKLINES_KEY]: { status: 200, body: sparklines },
    })
    await page.setViewportSize({ width: 1440, height: 900 })
    await page.goto('/targets')

    const measuredTrend = page.getByRole('row').filter({ hasText: measured.name }).locator('td.tg-cell-bars')
    const bars = measuredTrend.getByRole('img').locator('i')
    await expect(bars).toHaveCount(24)
    await expect(bars.nth(5)).toHaveClass(/is-gap/)
    await expect(bars.nth(21)).not.toHaveClass(/is-gap/)
    const [low, peak, measuredZero] = await bars.evaluateAll(nodes =>
      [0, 20, 21].map(index => nodes[index]!.getBoundingClientRect().height) as [number, number, number])
    expect(measuredZero).toBeGreaterThan(0)
    expect(low).toBeGreaterThan(measuredZero)
    expect(peak).toBeGreaterThan(low)
    await expect(measuredTrend.locator('xpath=following-sibling::td[1]')).toHaveAttribute('title',/0\.0 ms/)
    await expect(measuredTrend.getByRole('img', { name:/近 24 小时延迟，0 至 40 ms，3 个采样缺口/ })).toBeVisible()

    const legacyTrend = page.getByRole('row').filter({ hasText: legacy.name }).locator('td.tg-cell-bars')
    await expect(legacyTrend.locator('xpath=following-sibling::td[1]')).toHaveAttribute('title',/48\.5 ms/)
    await expect(legacyTrend.getByRole('img', { name:/近 24 小时延迟，.*2 个采样缺口/ })).toBeVisible()
    expect(api.requestCount('GET', '/api/targets/sparklines?metrics=latency&window=24h&downsample=24')).toBeGreaterThan(0)
  })
}
