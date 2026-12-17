// Real packaged ordinary Compose acceptance. The host runner provides only a
// loopback tunnel to its network-isolated fixture and keeps credentials private.
import { createRequire } from 'node:module'
import { createInterface } from 'node:readline'
import { mkdirSync } from 'node:fs'
import { join } from 'node:path'

for (const key of ['DEBUG', 'DEBUG_FILE', 'PWDEBUG', 'PW_DEBUG', 'PLAYWRIGHT_DEBUG', 'NODE_OPTIONS']) delete process.env[key]
process.umask(0o077)
const require = createRequire(new URL('../../../web/package.json', import.meta.url))
const { chromium, expect } = require('@playwright/test')
const input = createInterface({ input: process.stdin, crlfDelay: Infinity })
let phase = 'setup'
let lastAPIStatus = null
let browser
try {
  const line = await new Promise((resolve, reject) => {
    input.once('line', resolve)
    input.once('close', () => reject(new Error('missing control')))
  })
  input.close()
  const control = JSON.parse(line)
  const origin = new URL(control.base)
  if (origin.protocol !== 'https:' || origin.hostname !== '127.0.0.1' || !origin.port || origin.pathname !== '/' || origin.search || origin.hash) throw new Error('invalid origin')
  const tmp = process.env.TMPDIR
  const home = join(tmp, 'home')
  const screenshots = join(process.cwd(), 'p8-screenshots')
  mkdirSync(home, { recursive: true, mode: 0o700 })
  mkdirSync(screenshots, { mode: 0o700 })
  browser = await chromium.launch({
    headless: true,
    args: ['--no-proxy-server', '--disable-background-networking', '--disable-quic', '--force-webrtc-ip-handling-policy=disable_non_proxied_udp', '--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1'],
    env: { PATH: process.env.PATH ?? '/usr/bin:/bin', TMPDIR: tmp, HOME: home, XDG_CONFIG_HOME: join(home, 'config'), XDG_CACHE_HOME: join(home, 'cache'), XDG_DATA_HOME: join(home, 'data') },
  })
  const context = await browser.newContext({ ignoreHTTPSErrors: true, serviceWorkers: 'block', viewport: { width: 1440, height: 900 } })
  context.setDefaultTimeout(60_000)
  context.setDefaultNavigationTimeout(60_000)
  await context.route('**/*', async (route) => {
    const url = new URL(route.request().url())
    if (url.origin !== origin.origin) return route.abort('blockedbyclient')
    return route.continue()
  })
  await context.routeWebSocket('**/*', (socket) => {
    const url = new URL(socket.url())
    if (url.protocol !== 'wss:' || url.host !== origin.host) return socket.close()
    socket.connectToServer()
  })
  const page = await context.newPage()
  page.on('response', (response) => {
    if (new URL(response.url()).pathname.startsWith('/api/')) lastAPIStatus = response.status()
  })
  const screenshot = (name) => page.screenshot({
    path: join(screenshots, name),
    fullPage: true,
    mask: [page.locator('input[type="password"], [data-sensitive], [data-secret]')],
  })
  const assertNoPageOverflow = async () => {
    const widths = await page.evaluate(() => ({
      viewport: document.documentElement.clientWidth,
      root: document.documentElement.scrollWidth,
      body: document.body.scrollWidth,
    }))
    expect(widths.root, 'document overflows horizontally').toBeLessThanOrEqual(widths.viewport + 1)
    expect(widths.body, 'body overflows horizontally').toBeLessThanOrEqual(widths.viewport + 1)
  }
  phase = 'login'
  const document = await page.goto(`${origin.origin}/login?next=${encodeURIComponent(`/records/${control.manual}`)}`)
  expect(document?.status()).toBe(200)
  await page.locator('#login-username').fill(control.username)
  await page.locator('#login-password').fill(control.password)
  const login = page.waitForResponse((r) => new URL(r.url()).pathname === '/api/auth/login' && r.request().method() === 'POST')
  await page.locator('form.login-page__card button[type="submit"]').click()
  expect((await login).status()).toBe(200)
  await page.waitForURL((url) => url.pathname === `/records/${control.manual}`)
  expect(await page.locator('script[src]').count()).toBeGreaterThan(0)

  phase = 'manual-delete'
  const manual = page.getByRole('button', { name: '永久删除…', exact: true })
  await expect(manual).toBeEnabled({ timeout: 180_000 })
  await manual.click()
  const manualDialog = page.getByRole('alertdialog', { name: '永久删除记录' })
  await expect(manualDialog).toBeVisible()
  const manualPreviewRequest = page.waitForResponse((r) => new URL(r.url()).pathname === `/api/records/${control.manual}/permanent-delete-preview` && r.request().method() === 'POST')
  await manualDialog.getByRole('button', { name: '获取删除预览', exact: true }).click()
  const manualPreview = await manualPreviewRequest
  expect(manualPreview.status()).toBe(200)
  const manualToken = (await manualPreview.json()).deletion_request_token
  expect(typeof manualToken === 'string' && manualToken.length > 0, 'preview carries a request token').toBe(true)
  await manualDialog.getByRole('checkbox', { name: '我已了解这条记录将从在线系统永久删除' }).check()
  await expect(manualDialog.getByRole('button', { name: '确认永久删除', exact: true })).toBeEnabled({ timeout: 180_000 })
  await screenshot('manual-preview.png')
  const manualRequest = page.waitForResponse((r) => new URL(r.url()).pathname === `/api/records/${control.manual}/permanent-delete` && r.request().method() === 'POST')
  await manualDialog.getByRole('button', { name: '确认永久删除', exact: true }).click()
  const manualResponse = await manualRequest
  expect([200, 202]).toContain(manualResponse.status())
  const operation = await manualResponse.json()
  expect(operation.operation_id).toMatch(/^rpo_[a-z0-9]{1,64}$/)
  // The issuance also delivers this browser's cleanup event: the record content
  // must close while the same dialog keeps polling and shows completion itself.
  phase = 'manual-delete-cleanup'
  await expect(page.locator('article.record-reading')).toHaveCount(0, { timeout: 180_000 })
  await expect(page.getByText('记录不存在', { exact: true })).toBeVisible({ timeout: 180_000 })
  await expect(manualDialog).toBeVisible()
  phase = 'manual-delete-completion'
  await expect(manualDialog.getByRole('status').filter({ hasText: '已从在线系统删除' })).toBeVisible({ timeout: 180_000 })
  await expect(manualDialog.getByRole('button', { name: /^(返回回收站|返回记录列表)$/ })).toBeVisible()
  await screenshot('manual-complete.png')
  const completed = await context.request.get(`${origin.origin}/api/record-deletions/${operation.operation_id}`)
  expect(completed.status()).toBe(200)
  expect((await completed.json()).state).toBe('online_purged')
  phase = 'manual-delete-token'
  expect(page.url().includes(manualToken), 'request token in URL').toBe(false)
  expect(await page.evaluate((token) => ({
    local: JSON.stringify({ ...localStorage }).includes(token),
    session: JSON.stringify({ ...sessionStorage }).includes(token),
    dom: document.documentElement.outerHTML.includes(token),
  }), manualToken)).toEqual({ local: false, session: false, dom: false })

  phase = 'activation'
  await page.goto(`${origin.origin}/settings?tab=record-trash`)
  const toggle = page.getByRole('switch', { name: '自动清理回收站' })
  await expect(toggle).toHaveAttribute('aria-checked', 'false')
  await toggle.click()
  const activation = page.getByRole('alertdialog', { name: '回收站已有需要处理的记录' })
  await expect(activation).toBeVisible()
  await screenshot('activation-dialog.png')
  await activation.getByRole('button', { name: '启用并立即处理建议项', exact: true }).click()
  await page.waitForURL((url) => url.pathname === '/records/trash' && url.searchParams.get('review') === 'activation')
  await expect(page.getByTestId('record-trash-review-banner')).toBeVisible()
  await expect(page.getByRole('heading', { name: '回收站', exact: true })).toBeVisible()
  const table = page.getByRole('table', { name: '回收站记录' })
  const first = table.getByRole('checkbox', { name: '选择 P8 browser overdue one' })
  const second = table.getByRole('checkbox', { name: '选择 P8 browser overdue two' })
  await expect(first).toBeChecked()
  await expect(second).toBeChecked()
  phase = 'trash-desktop-layout'
  await screenshot('trash-desktop.png')
  await assertNoPageOverflow()
  phase = 'trash-mobile-layout'
  await page.setViewportSize({ width: 390, height: 844 })
  await expect(table).toBeVisible()
  await expect(page.getByText('P8 browser overdue one', { exact: true }).filter({ visible: true })).toBeVisible()
  await screenshot('trash-mobile-390.png')
  await assertNoPageOverflow()
  await page.setViewportSize({ width: 1440, height: 900 })
  phase = 'partial-suggested-cleanup'
  await second.uncheck()
  await expect(second).not.toBeChecked()
  await page.getByRole('button', { name: '永久删除所选…', exact: true }).click()
  const review = page.getByRole('alertdialog', { name: '确认永久删除' })
  await expect(review).toBeVisible()
  await review.getByRole('checkbox', { name: '我已了解这些记录将从在线系统永久删除' }).check()
  const batchRequest = page.waitForResponse((r) => new URL(r.url()).pathname === `/api/records/${control.old_one}/permanent-delete` && r.request().method() === 'POST')
  await review.getByRole('button', { name: '确认永久删除 1 条', exact: true }).click()
  const batchResponse = await batchRequest
  expect([200, 202]).toContain(batchResponse.status())
  const batchOperation = await batchResponse.json()
  expect(batchOperation.operation_id).toMatch(/^rpo_[a-z0-9]{1,64}$/)
  await expect.poll(async () => {
    const result = await context.request.get(`${origin.origin}/api/record-deletions/${batchOperation.operation_id}`)
    if (result.status() !== 200) return ''
    return (await result.json()).state
  }, { timeout: 180_000 }).toBe('online_purged')
  await expect(page.getByLabel('处理进度').getByText('已从在线系统删除', { exact: true })).toBeVisible({ timeout: 180_000 })
  await expect.poll(async () => {
    const response = await context.request.get(`${origin.origin}/api/settings/record-trash/items`)
    if (response.status() !== 200) return null
    const items = (await response.json()).items
    return { first: items.some((item) => item.record_id === control.old_one), second: items.some((item) => item.record_id === control.old_two) }
  }, { timeout: 180_000 }).toEqual({ first: false, second: true })

  phase = 'leave-review'
  await page.getByRole('link', { name: '工作台', exact: true }).click()
  const reminder = page.getByRole('alertdialog', { name: '离开前确认' })
  await expect(reminder).toBeVisible()
  await reminder.getByRole('button', { name: '继续处理', exact: true }).click()
  await expect(reminder).toBeHidden()
  await page.getByRole('link', { name: '工作台', exact: true }).click()
  await page.waitForURL((url) => url.pathname === '/')
  await expect(reminder).toBeHidden()
  await expect(page.getByTestId('record-trash-dashboard-warning')).toBeVisible()
  await expect(page.getByRole('link', { name: '查看回收站' })).toBeVisible()
  await screenshot('dashboard.png')
  console.log('PASS real Chromium manual deletion, activation, partial suggested cleanup, leave reminder and overview')
} catch (error) {
  const line = error?.stack?.match(/p8-browser\.mjs:(\d+):\d+/)?.[1] ?? 'unknown'
  const kind = String(error?.name ?? 'Error').replace(/[^A-Za-z0-9_.-]/g, '')
  console.error(`P8_BROWSER_FAILURE phase=${phase} line=${line} class=${kind} last_api_status=${lastAPIStatus ?? 'none'}`)
  process.exitCode = 1
} finally {
  if (browser) await browser.close()
}
