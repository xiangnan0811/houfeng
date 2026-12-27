import { EventEmitter, once } from 'node:events'

import { expectMainDocumentCsp } from './support/diagnostics'
import { coreRouteProfile, dashboardPopulatedProfile, dashboardProfile, unauthenticatedProfile } from './fixtures/profiles'
import { apiRouteKey } from './fixtures/contracts'
import { expectNoDocumentOverflow } from './support/geometry'
import { expect, test } from './fixtures'

test('redirects a protected route to login without an authenticated fixture', async ({
  api,
  page,
}) => {
  api.useProfile(unauthenticatedProfile)

  const response = await page.goto('/vps')

  expectMainDocumentCsp(response)
  await expect(page).toHaveURL(/\/login\?next=%2Fvps$/)
  await expect(page.locator('.lg-brand').filter({hasText:'候风'})).toBeVisible()
  await expect(page.getByRole('button', { name: '登录' })).toBeVisible()
})

test('enters the protected dashboard with explicit authenticated fixtures', async ({
  api,
  page,
}) => {
  api.useProfile(dashboardProfile())

  const response = await page.goto('/')

  expectMainDocumentCsp(response)
  await expect(page).toHaveURL('/')
  await expect(page.getByRole('heading', { name: '工作台', exact: true })).toBeVisible()
  await expect(page.getByRole('heading',{level:1,name:'工作台'})).toBeVisible()
})

test('the login wind field remains visible after logging out from VPS on narrow screens', async ({ api, page, diagnostics }) => {
  api.useProfile({
    ...coreRouteProfile('/vps'),
    [apiRouteKey('POST', '/api/auth/logout')]: { status: 204, body: null, expectNoBody: true },
  })
  await page.setViewportSize({ width: 900, height: 900 })
  await page.goto('/vps')
  await expect(page.getByRole('heading', { name: 'VPS 资产' })).toBeVisible()
  await page.getByRole('button', { name: 'e2e-admin 用户菜单' }).click()
  // Chromium reports ERR_ABORTED for intercepted 204 responses even when fetch resolves.
  diagnostics.allowRequestFailure('POST', '/api/auth/logout', 'net::ERR_ABORTED')
  const logout = page.waitForResponse(response =>
    response.request().method() === 'POST' && new URL(response.url()).pathname === '/api/auth/logout')
  await page.getByRole('menuitem', { name: '退出登录' }).click()
  expect((await logout).status()).toBe(204)
  await expect(page).toHaveURL(/\/login(?:\?|$)/)
  await expect(page.getByRole('button', { name: '登录' })).toBeVisible()
  const lines = page.locator('.lg-wind g g path')
  await expect(lines.first()).toBeVisible()
  await page.setViewportSize({ width: 390, height: 844 })
  await expect(lines.first()).toBeVisible()
  await expect(lines.last()).toBeVisible()
  await expectNoDocumentOverflow(page)
})

test('logout failure stays visible while the main content is scrolled on a narrow screen', async ({
  api,
  page,
}) => {
  await page.setViewportSize({ width: 390, height: 600 })
  const logoutGate = new EventEmitter()
  const logoutPending = once(logoutGate, 'release').then(() => undefined)
  api.useProfile({
    ...dashboardPopulatedProfile(),
    [apiRouteKey('POST', '/api/auth/logout')]: {
      status: 503,
      body: { error: '退出服务暂不可用' },
      expectNoBody: true,
      waitFor: logoutPending,
    },
  })

  try {
    await page.goto('/')
    await expect(page.getByRole('heading',{level:1,name:'工作台'})).toBeVisible()
    const main = page.locator('main#main-content')
    await expect.poll(() => main.evaluate((element) => element.scrollHeight - element.clientHeight)).toBeGreaterThan(200)
    await main.evaluate((element) => { element.scrollTop = 200 })
    await expect.poll(() => main.evaluate((element) => element.scrollTop)).toBeGreaterThan(100)

    const trigger = page.getByRole('button', { name: 'e2e-admin 用户菜单' })
    await trigger.focus()
    await page.keyboard.press('ArrowUp')
    await page.keyboard.press('Enter')
    await expect(trigger).toBeFocused()
    const pending = page.getByText('正在退出登录…')
    await expect(pending).toBeInViewport({ ratio: 1 })
    await expect.poll(() => main.evaluate((element) => element.scrollTop)).toBeGreaterThan(100)

    logoutGate.emit('release')
    const alert = page.getByRole('alert')
    const retry = page.getByRole('button', { name: '重试退出' })
    await expect(alert).toHaveText('退出登录失败：退出服务暂不可用。页面仍保持登录，可以重试。')
    await expect(alert).toBeInViewport({ ratio: 1 })
    await expect(retry).toBeInViewport({ ratio: 1 })
    await expect(trigger).toBeFocused()
    await expect.poll(() => main.evaluate((element) => element.scrollTop)).toBeGreaterThan(100)
    await expectNoDocumentOverflow(page)

    await retry.click()
    await expect.poll(() => api.requestCount('POST', '/api/auth/logout')).toBe(2)
    await expect(alert).toBeInViewport({ ratio: 1 })
    await expect(retry).toBeInViewport({ ratio: 1 })
  } finally {
    logoutGate.emit('release')
  }
})
