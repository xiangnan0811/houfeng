import { subscriptionOverviewFixture, vpsAssetFixture } from '../src/pages/dashboard/dashboardTestFixtures'
import { apiRouteKey } from './fixtures/contracts'
import { coreRouteProfile, dashboardPopulatedProfile } from './fixtures/profiles'
import { expect, test } from './fixtures'
import { expectMainDocumentCsp } from './support/diagnostics'
import { expectLocatorNotClipped, expectMinTouchTarget, expectNoDocumentOverflow } from './support/geometry'

const VIEWPORTS = [
  { name: 'desktop', width: 1440, height: 1000 },
  { name: 'tablet', width: 1024, height: 768 },
  { name: 'mobile', width: 390, height: 900 },
] as const

const CORE_ROUTES = [
  { name: 'Dashboard', path: '/', workflow: { role: 'link', name: '核对 VPS 库存' } },
  { name: 'VPS', path: '/vps', workflow: { role: 'link', name: '进入组合决策' } },
  { name: 'Asset Decisions', path: '/asset-decisions', workflow: { role: 'button', name: '更多资产决策工具' } },
  { name: 'Monitoring', path: '/monitoring', workflow: { role: 'link', name: '从未关联 VPS 接入' } },
  { name: 'Targets', path: '/targets', workflow: { role: 'button', name: '新建目标' } },
  { name: 'Events', path: '/events', workflow: { role: 'button', name: '筛选' } },
  { name: 'Command Audit', path: '/command-audit', workflow: { role: 'button', name: '筛选' } },
  { name: 'Record Inbox', path: '/record-inbox', workflow: { role: 'button', name: '查看“评论提及”的对象' } },
  { name: 'Providers', path: '/providers', workflow: { role: 'button', name: '新建服务商' } },
  { name: 'Subscriptions', path: '/subscriptions', workflow: { role: 'button', name: '新建订阅' } },
  { name: 'Settings', path: '/settings', workflow: { role: 'tab', name: '监控策略' } },
] as const

for (const viewport of VIEWPORTS) {
  for (const route of CORE_ROUTES) {
    test(`${route.name} renders its primary workflow at ${viewport.width}x${viewport.height}`, async ({
      api,
      page,
    }) => {
      await page.setViewportSize({ width: viewport.width, height: viewport.height })
      api.useProfile(coreRouteProfile(route.path))

      const response = await page.goto(route.path)

      expectMainDocumentCsp(response)
      await expect(page).toHaveURL((url) => url.pathname === route.path)
      const main = page.locator('main#main-content')
      await expect(main).toBeVisible()
      await expect(main).not.toBeEmpty()
      await expect(page.getByRole('heading', { level: 1 })).toBeVisible()

      const compactInventory = route.path === '/vps' && viewport.width === 390
      if (compactInventory) await page.getByRole('button', {name:'更多操作',exact:true}).click()
      const workflow = page.getByRole(compactInventory ? 'menuitem' : route.workflow.role, {
        name: route.workflow.name,
        exact: true,
      })
      await expect(workflow).toBeVisible()
      await workflow.scrollIntoViewIfNeeded()
      await page.evaluate(() => document.fonts.ready)
      await expectLocatorNotClipped(workflow)
      await expectNoDocumentOverflow(page)
    })
  }
}

test('VPS preserves continuous search input and selection across workspace changes and history', async ({ api, page }) => {
  api.useProfile({
    ...coreRouteProfile('/vps'),
    'GET /api/vps': { status: 200, body: [{ ...vpsAssetFixture(), display_name: '东京 Tokyo Edge' }] },
  })
  await page.goto('/vps?workspace=ledger&selected=vps_001&source=review')
  const search = page.getByRole('searchbox', { name: '搜索 VPS' })
  await search.pressSequentially('东京 Tokyo')
  await expect(search).toHaveValue('东京 Tokyo')
  // 清单和订阅分别加载，续费日期挂载后才会请求对应字体。
  const waitForTable = async () => {
    const inventory = page.getByRole('region', { name: 'VPS 清单' })
    await expect(inventory.getByRole('button', { name: '选择 东京 Tokyo Edge', exact: true })).toBeVisible()
    await expect(inventory.locator('time[title="2026-08-01"]')).toBeVisible()
    await page.evaluate(() => document.fonts.ready)
  }
  await page.getByRole('button', { name: '表格视图', exact: true }).click()
  await waitForTable()
  await expect(page).toHaveURL(url => url.searchParams.get('q') === '东京 Tokyo' && url.searchParams.get('selected') === 'vps_001' && url.searchParams.get('source') === 'review')
  await page.getByRole('button', { name: '目录视图', exact: true }).click()
  await expect(page.getByRole('region', { name: 'VPS 检查器' }).getByRole('heading', { name: '东京 Tokyo Edge' })).toBeVisible()
  await page.reload()
  await expect(search).toHaveValue('东京 Tokyo')
  await page.goto('/vps?workspace=workbench')
  await expect(page.getByRole('button', { name: '表格视图', exact: true })).toHaveAttribute('aria-pressed', 'true')
  await waitForTable()
  await page.goBack()
  await expect(page.getByRole('button', { name: '目录视图', exact: true })).toHaveAttribute('aria-pressed', 'true')
  await expect(search).toHaveValue('东京 Tokyo')
  await expect(page.getByRole('link', { name: '打开 VPS 详情' })).toHaveAttribute('href', '/vps/vps_001')
})

test('VPS inspector wraps long asset names and notes on both workspaces', async ({ api, page }) => {
  const longNote = 'reference:' + 'long_reference'.repeat(50)
  api.useProfile({
    ...coreRouteProfile('/vps'),
    'GET /api/vps': { status: 200, body: [{ ...vpsAssetFixture(), display_name: 'edge-long-hostname-'.repeat(15), note: longNote }] },
  })
  for (const width of [1440, 390]) {
    await page.setViewportSize({ width, height: 1000 })
    await page.goto('/vps?workspace=ledger&selected=vps_001')
    const ledgerInspector = page.getByRole('region', { name: 'VPS 检查器' })
    await expect(ledgerInspector).toContainText(longNote)
    expect(await ledgerInspector.evaluate(element => element.scrollWidth <= element.clientWidth + 1)).toBe(true)

    await page.goto('/vps?workspace=workbench&selected=vps_001')
    await page.getByRole('button', { name: '选择 ' + 'edge-long-hostname-'.repeat(15), exact: true }).click()
    const quickPeek = page.getByRole('region', { name: 'VPS 快速查看' })
    await expect(quickPeek).toBeVisible()
    expect(await quickPeek.evaluate(element => element.scrollWidth <= element.clientWidth + 1)).toBe(true)
  }
})

test('VPS retains the latest workspace preference through same-page sidebar navigation', async ({ api, page }) => {
  api.useProfile(coreRouteProfile('/vps'))
  await page.goto('/vps?workspace=ledger&q=Tokyo')
  await expect(page.getByRole('button', { name: '目录视图', exact: true })).toHaveAttribute('aria-pressed', 'true')
  await expect(page.getByRole('region', { name: 'VPS 目录' })).toBeVisible()
  await page.evaluate(() => document.fonts.ready)
  await page.reload()
  await page.getByRole('button', { name: '表格视图', exact: true }).click()
  await expect(page.getByRole('button', { name: '表格视图', exact: true })).toHaveAttribute('aria-pressed', 'true')
  await page.getByRole('link', { name: 'VPS', exact: true }).click()
  await expect(page).toHaveURL(url => url.pathname === '/vps' && url.search === '')
  await expect(page.getByRole('searchbox', { name: '搜索 VPS' })).toHaveValue('')
  await expect(page.getByRole('button', { name: '表格视图', exact: true })).toHaveAttribute('aria-pressed', 'true')
})




function subscriptionInsightsPopulatedProfile() {
  const costRows = Array.from({ length: 30 }, (_, index) => ({
    subscription_id: `sub_${index}`,
    vps_id: `vps_${index}`,
    vps_display_name: `Edge ${index}`,
    provider_id: `pv_${index % 25}`,
    provider_name: `Provider ${index % 25}`,
    display_name: `Edge ${index} plan`,
    cost_category: index % 3 === 0 ? 'compute' : 'network',
    labels: [],
    price: 10 + index,
    currency: 'CNY',
    monthly_price: 10 + index,
    monthly_price_base: 10 + index,
    yearly_price_base: (10 + index) * 12,
    base_currency: 'CNY',
    exchange_rate_status: 'identity' as const,
    renew_at: '2026-10-01T00:00:00Z',
    status: 'active',
    payment_method: 'card',
    country: 'JP',
    region: 'Kanto',
    lifecycle_status: 'active',
    renewal_decision: 'keep',
    budget_status: 'ok',
  }))
  const breakdown = (count: number, prefix: string) => Array.from({ length: count }, (_, index) => ({
    key: `${prefix}_${index}`,
    label: `${prefix} ${index}`,
    monthly_cost: 100 - index,
    yearly_cost: (100 - index) * 12,
    subscription_count: 1,
  }))
  const profile = coreRouteProfile('/subscriptions')
  return {
    ...profile,
    [apiRouteKey('GET', '/api/subscriptions/overview')]: {
      status: 200,
      body: subscriptionOverviewFixture({
        active_subscription_count: costRows.length,
        vps_costs: costRows,
        upcoming_renewals: costRows.slice(0, 12).map((row) => ({
          subscription_id: row.subscription_id,
          vps_id: row.vps_id,
          vps_display_name: row.vps_display_name,
          display_name: row.display_name,
          provider_name: row.provider_name,
          renew_at: row.renew_at,
          monthly_price_base: row.monthly_price_base,
          yearly_price_base: row.yearly_price_base,
          base_currency: 'CNY',
          currency: 'CNY',
          renewal_decision: 'keep',
          lifecycle_status: 'active',
          exchange_rate_status: 'identity' as const,
        })),
        archived_potential_costs: costRows.slice(0, 2),
        archived_potential_monthly_cost: 21,
      }),
    },
    [apiRouteKey('GET', '/api/subscriptions/statistics?window=year')]: {
      status: 200,
      body: {
        window: 'year',
        base_currency: 'CNY',
        total_monthly_cost: 735,
        total_yearly_cost: 8820,
        provider_breakdown: breakdown(25, 'Provider'),
        currency_breakdown: breakdown(1, 'CNY'),
        category_breakdown: breakdown(3, 'Category'),
        payment_breakdown: breakdown(2, 'Payment'),
        region_breakdown: breakdown(4, 'Region'),
        cost_month_buckets: Array.from({ length: 12 }, (_, index) => ({
          bucket: `2025-${String(index + 1).padStart(2, '0')}`,
          monthly_cost: 600 + index * 12,
          renewal_count: 2,
          budget_limit: 800,
          budget_currency: 'CNY',
          data_insufficient: false,
        })),
        renewal_month_buckets: [],
        budget_statuses: [],
      },
    },
  }
}

test('Subscription insights size panels to content and scroll only overlong lists', async ({ api, page }) => {
  api.useProfile(subscriptionInsightsPopulatedProfile())
  await page.goto('/subscriptions')
  for (const viewport of [
    { width: 1440, height: 1000 },
    { width: 1024, height: 768 },
    { width: 861, height: 900 },
    { width: 1440, height: 1600 },
    // 窄屏两行排版下，超长列表同样只在上限内局部滚动。
    { width: 390, height: 844 },
  ]) {
    await page.setViewportSize(viewport)
    const insights = page.getByRole('region', { name: '订阅成本洞察' })
    const archived = insights.getByRole('region', { name: '已归档资产潜在扣费' })
    const choices=insights.getByRole('group',{name:'构成维度'})
    await choices.getByRole('button',{name:'服务商'}).click()
    const composition = insights.getByRole('list', { name: '成本构成明细' })
    await expect(archived).toBeVisible()
    await expect(composition).toContainText('Provider 24')
    await expect(insights.locator('.sub-trend__plot')).toBeVisible()
    await page.evaluate(() => document.fonts.ready)

    const measure = () => page.evaluate(() => {
      const box = (selector: string) => document.querySelector(selector)!.getBoundingClientRect()
      return {
        renewalBottom: box('.sub-renewals').bottom,
        archivedTop: box('.sub-insights .sub-archived').top,
        plotHeight: box('.sub-trend__plot').height,
        trendHeight: Math.round(box('.sub-hero__trend').height),
        trendBottom: box('.sub-hero__trend').bottom,
        trendContentBottom: Math.max(box('.sub-trend__readout').bottom, box('.sub-trend__plot').bottom),
      }
    })
    const label = `${viewport.width}x${viewport.height}`
    const before = await measure()
    expect(before.renewalBottom, label).toBeLessThanOrEqual(before.archivedTop + 1)
    expect(before.plotHeight, label).toBeGreaterThanOrEqual(200)
    expect(before.trendContentBottom, label).toBeLessThanOrEqual(before.trendBottom)
    await archived.scrollIntoViewIfNeeded()
    await expect(archived).toBeInViewport()

    // 超出上限的长列表在面板内局部滚动，且可用键盘聚焦。
    const overflows = (element: HTMLElement | SVGElement) => element.scrollHeight > element.clientHeight
    expect(await composition.evaluate(overflows), label).toBe(true)
    await expect(composition).toHaveAttribute('tabindex', '0')
    const renewalQueue = insights.getByRole('list', { name: '续费项目' })
    expect(await renewalQueue.evaluate(overflows), label).toBe(true)
    await expect(renewalQueue).toHaveAttribute('tabindex', '0')

    await choices.getByRole('button',{name:'订阅',exact:true}).click()
    const ranking = composition
    await expect(ranking).toBeVisible()
    expect(await ranking.evaluate(overflows), label).toBe(true)
    // 短列表完整展示，不出现局部滚动。
    await choices.getByRole('button',{name:'分类'}).click()
    await expect(composition).toContainText('Category 2')
    expect(await composition.evaluate(overflows), label).toBe(false)
    // 切换只影响下方面板，趋势面板不跳动。
    await expect.poll(async () => (await measure()).trendHeight).toBe(before.trendHeight)
  }
})

test('Shell search collapses to an icon on narrow screens and expands to a usable field on focus', async ({ api, page }) => {
  api.useProfile({
    ...coreRouteProfile('/'),
    [apiRouteKey('GET', '/api/vps')]: coreRouteProfile('/vps')[apiRouteKey('GET', '/api/vps')]!,
    [apiRouteKey('GET', '/api/targets')]: { status: 200, body: [] },
    [apiRouteKey('GET', '/api/providers')]: { status: 200, body: [] },
    [apiRouteKey('GET', '/api/subscriptions?sort=renew_at&order=asc')]: { status: 200, body: [] },
    [apiRouteKey('GET', '/api/records/search?q=Tokyo&lifecycle=active&lifecycle=archived&limit=4')]: { status: 200, body: { items: [], generation: 1 } },
  })
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto('/')
  const trigger=page.getByRole('button',{name:'全局搜索'})
  await expectMinTouchTarget(trigger)
  await expectLocatorNotClipped(page.getByRole('heading',{name:'工作台',level:1}))
  await trigger.click()
  const input = page.getByRole('combobox',{name:'全局搜索'})
  await expect(input).toBeFocused()
  await expectMinTouchTarget(input, 'translateY')
  expect((await input.boundingBox())!.width).toBeGreaterThan(250)
  await expectNoDocumentOverflow(page)
  await input.fill('Tokyo')
  await page.keyboard.press('Escape')
  await expect(input).toHaveCount(0)
  await expect(trigger).toBeFocused()
  await trigger.click()
  await expect(input).toHaveValue('Tokyo')
  await input.fill('')
  await input.fill('Tokyo')
  await expect(page.getByRole('option', { name: /Tokyo/ }).first()).toBeVisible()
})

for (const width of [1440, 390]) {
  test(`Sidebar scrolls on a short ${width}px viewport without squeezing any destination`, async ({ api, page }) => {
    api.useProfile(coreRouteProfile('/'))
    await page.setViewportSize({ width, height: 420 })
    await page.goto('/')
    const nav = page.getByRole('navigation', { name: '主导航' })
    await expect(nav.locator('.hf-nav-row > a:first-child')).toHaveCount(13)
    await page.evaluate(() => document.fonts.ready)
    const heights = await nav.locator('.hf-nav-row > a:first-child').evaluateAll((links) => links.map((link) => Math.round(link.getBoundingClientRect().height)))
    expect(Math.min(...heights), `${width}`).toBe(Math.max(...heights))
    expect(await nav.evaluate((element) => element.scrollHeight > element.clientHeight)).toBe(true)
    const settings = nav.getByRole('link', { name: '设置' })
    await nav.getByRole('link', { name: 'Agent 升级' }).focus()
    await page.keyboard.press('Tab')
    await expect(settings).toBeFocused()
    await expect(settings).toBeInViewport()
  })
}

test('Populated dashboard keeps bounded panels and one primary action on desktop widths', async ({ api, page }) => {
  api.useProfile(dashboardPopulatedProfile())
  // 1100px 是两栏布局的最窄视口（≤1100px 侧栏默认收起为图标栏，右栏随之变宽）；1024px 已切换为单栏。
  for (const viewport of [{ width: 1440, height: 1000 }, { width: 1100, height: 800 }, { width: 1024, height: 768 }]) {
    await page.setViewportSize(viewport)
    await page.goto('/')
    await expect(page.getByRole('heading', { level: 1, name: '工作台' })).toBeVisible()
    const queue=page.locator('.wb-queue')
    const activity=page.locator('.wb-activity')
    const renewals=page.locator('.wb-money')
    await expect(renewals.locator('.wb-bill')).toHaveCount(3)
    await expect(activity.getByRole('listitem')).toHaveCount(5)
    await expect(queue.getByRole('list',{name:'最高优先级异常对象'})).toBeVisible()
    await expect(activity.getByRole('link',{name:'事件流'})).toHaveAttribute('href','/events')
    const primary=page.locator('.hf-head__actions a.primary')
    await expect(primary).toHaveCount(1)
    await expect(primary).toHaveAttribute('href','/events?severity=严重')
    await page.evaluate(()=>document.fonts.ready)
    await expectLocatorNotClipped(primary)
    await expectNoDocumentOverflow(page)
    for(const panel of [queue,activity,renewals]){
      expect(await panel.evaluate(element=>element.scrollWidth<=element.clientWidth+1)).toBe(true)
    }
    const first=await queue.boundingBox(),later=await renewals.boundingBox()
    expect(later!.y).toBeGreaterThanOrEqual(first!.y+first!.height-1)
    for(const name of await renewals.locator('.wb-bill strong').all()){
      expect(await name.getAttribute('title')).toBe(await name.textContent())
    }
  }
})

test('Populated dashboard prioritizes the affected objects on a phone', async ({api,page})=>{
  api.useProfile(dashboardPopulatedProfile())
  await page.setViewportSize({width:390,height:900})
  await page.goto('/')
  const queue=page.locator('.wb-queue')
  await expect(queue.getByRole('list')).toBeVisible()
  const first=await queue.boundingBox()
  for(const later of ['.wb-money','.wb-activity']){
    const box=await page.locator(later).boundingBox()
    expect(box!.y).toBeGreaterThanOrEqual(first!.y+first!.height-1)
  }
  await expectNoDocumentOverflow(page)
})
