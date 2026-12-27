import { apiRouteKey } from './fixtures/contracts'
import { coreRouteProfile, dashboardPopulatedProfile, vpsOverviewProfile } from './fixtures/profiles'
import { expect, test } from './fixtures'
import { expectNoDocumentOverflow } from './support/geometry'

async function sidebarWidth(page: import('@playwright/test').Page) {
  return page.locator('.hf-rail').evaluate((element) => Math.round(element.getBoundingClientRect().width))
}

test('tablet widths start with the collapsed rail and the toggle expands it', async ({ api, page }) => {
  api.useProfile(dashboardPopulatedProfile())
  await page.setViewportSize({ width: 820, height: 1180 })
  await page.goto('/')
  const toggle = page.getByRole('button', { name: '展开侧边栏' })
  await expect(toggle).toHaveAttribute('aria-expanded', 'false')
  expect(await sidebarWidth(page)).toBeLessThanOrEqual(64)
  await toggle.click()
  await expect(page.getByRole('button', { name: '折叠侧边栏' })).toHaveAttribute('aria-expanded', 'true')
  await expect.poll(() => sidebarWidth(page)).toBeGreaterThan(200)
  await expectNoDocumentOverflow(page)
})

test('crossing the tablet breakpoint resets the sidebar to that width default', async ({ api, page }) => {
  api.useProfile(dashboardPopulatedProfile())
  await page.setViewportSize({ width: 820, height: 1180 })
  await page.goto('/')
  await expect(page.getByRole('button', { name: '展开侧边栏' })).toBeVisible()
  expect(await sidebarWidth(page)).toBeLessThanOrEqual(64)

  // 未手动操作：拉到桌面宽度自动展开，再缩回平板自动收起。
  await page.setViewportSize({ width: 1440, height: 900 })
  await expect(page.getByRole('button', { name: '折叠侧边栏' })).toHaveAttribute('aria-expanded', 'true')
  await expect.poll(() => sidebarWidth(page)).toBeGreaterThan(200)
  await page.setViewportSize({ width: 1024, height: 900 })
  await expect(page.getByRole('button', { name: '展开侧边栏' })).toHaveAttribute('aria-expanded', 'false')
  await expect.poll(() => sidebarWidth(page)).toBeLessThanOrEqual(64)
})

test('dashboard keeps host, reason and signal side by side on tablet and desktop',async({api,page})=>{
  api.useProfile(dashboardPopulatedProfile())
  await page.goto('/')
  for(const width of [820,1024,1440]){
    await page.setViewportSize({width,height:1000})
    const row=page.locator('.wb-issue').first()
    const why=row.locator('.wb-why')
    await expect(why).toBeVisible()
    expect((await why.boundingBox())!.width).toBeGreaterThan(150)
    expect(await row.evaluate(el=>el.scrollWidth<=el.clientWidth+1)).toBe(true)
    await page.evaluate(()=>document.fonts.ready)
    await expectNoDocumentOverflow(page)
  }
})

test('VPS directory inspector keeps renewal dates readable on tablets',async({api,page})=>{
  api.useProfile(coreRouteProfile('/vps'));await page.setViewportSize({width:820,height:1180});await page.goto('/vps?workspace=ledger&selected=vps_001')
  const inspector=page.getByRole('region',{name:'VPS 检查器'})
  await expect(inspector.getByRole('heading',{name:'Tokyo Edge'})).toBeVisible()
  for(const toggle of ['展开侧边栏','折叠侧边栏']){
    await page.getByRole('button',{name:toggle}).click()
    await expect(inspector).toContainText(/08-01|8 月 1|08 月 01/)
    expect(await inspector.evaluate(el=>el.scrollWidth<=el.clientWidth+1)).toBe(true)
    await expectNoDocumentOverflow(page)
  }
})

test('narrow headers and settings keep labels separate from controls',async({api,page})=>{
  api.useProfile({...coreRouteProfile('/vps'),...coreRouteProfile('/settings'),...coreRouteProfile('/monitoring')})
  for(const [route,name,width] of [['vps','VPS 资产',390],['settings','系统设置',390],['monitoring','监控',720]] as const){
    await page.setViewportSize({width,height:900});await page.goto('/'+route)
    const title=page.getByRole('heading',{level:1,name,exact:true});await expect(title).toBeVisible()
    expect(await title.evaluate(el=>el.scrollWidth<=el.clientWidth+1)).toBe(true)
    if(route==='settings'){
      const group=page.getByRole('group',{name:'主题风格'})
      await expect(group.getByRole('button')).toHaveCount(3)
      for(const option of await group.getByRole('button').all())expect(await option.evaluate(el=>el.scrollWidth<=el.clientWidth+1)).toBe(true)
    }
    await expectNoDocumentOverflow(page)
  }
})

test('narrow shell search expands on tap, keeps results tappable, and gives the breadcrumb the freed width', async ({ api, page }) => {
  api.useProfile({
    ...coreRouteProfile('/vps'),
    [apiRouteKey('GET', '/api/monitoring-instances')]: { status: 200, body: [] },
    [apiRouteKey('GET', '/api/targets')]: { status: 200, body: [] },
    [apiRouteKey('GET', '/api/records/search?q=Tokyo&lifecycle=active&lifecycle=archived&limit=4')]: { status: 200, body: { items: [], generation: 1 } },
    ...vpsOverviewProfile(),
  })
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto('/vps')
  const input = page.getByRole('combobox', { name: '全局搜索' })
  const trigger=page.getByRole('button',{name:'全局搜索'})
  const rest=await trigger.boundingBox();expect(rest!.width).toBeGreaterThanOrEqual(44);expect(rest!.width).toBeLessThanOrEqual(48)
  await trigger.click();await expect(input).toBeFocused();expect((await input.boundingBox())!.width).toBeGreaterThan(240)
  await input.fill('Tokyo');await input.press('Enter')
  const option=page.getByRole('option',{name:/Tokyo Edge/}).first();await expect(option).toBeVisible()
  await page.getByRole('dialog', { name: '搜索面板' }).evaluate(async panel => {
    await Promise.all(panel.getAnimations().map(animation => animation.finished))
  })
  const box = await option.boundingBox()
  expect(box!.height).toBeGreaterThanOrEqual(44)
  expect(box!.x + box!.width).toBeLessThanOrEqual(390)
  await option.click();await expect(page).toHaveURL(/vps_001/)
  const crumb=page.getByRole('link',{name:'返回 VPS 列表'});await expect(crumb).toBeVisible()
  expect(await crumb.evaluate(el=>el.scrollWidth<=el.clientWidth+1)).toBe(true)
  await trigger.click();await expect(input).toBeFocused();await page.mouse.click(3,700);await expect(input).toHaveCount(0)
  await expectNoDocumentOverflow(page)
})

test('narrow search restores the trigger on Escape and focuses the destination after a tap',async({api,page})=>{
  api.useProfile({...coreRouteProfile('/'),...coreRouteProfile('/monitoring')})
  await page.setViewportSize({width:390,height:844});await page.goto('/')
  const open=page.getByRole('button',{name:'全局搜索'});await open.click()
  const quick=page.getByRole('navigation',{name:'快捷导航'});await page.keyboard.press('Tab')
  await expect(quick.getByRole('link',{name:'工作台'})).toBeFocused();await page.keyboard.press('Escape');await expect(open).toBeFocused()
  await page.keyboard.press('ArrowDown');await quick.getByRole('link',{name:'监控',exact:true}).click()
  await expect(page).toHaveURL(/\/monitoring$/);await expect(quick).toHaveCount(0);await expect(page.getByRole('main')).toBeFocused();await expectNoDocumentOverflow(page)
})
