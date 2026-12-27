import AxeBuilder from '@axe-core/playwright'

import { expect, test } from './fixtures'
import { apiRouteKey, type ApiRouteKey } from './fixtures/contracts'
import { coreRouteProfile } from './fixtures/profiles'
import { expectLocatorNotClipped, expectNoDocumentOverflow } from './support/geometry'

const INBOX_LIST_PATH = '/api/record-notifications?limit=100'

test('record inbox remains keyboard-operable, touch-reachable, and closed at 390px', async ({ api, page }) => {
  const active = coreRouteProfile('/record-inbox')
  const dismissKey = (Object.keys(active) as ApiRouteKey[])
    .find((key) => /^PUT \/api\/record-notifications\/[^/]+\/dismiss$/u.test(key))
  if (!dismissKey) throw new Error('record inbox fixture must declare its dismiss route')
  const dismissPath = dismissKey.slice('PUT '.length)
  // 移除请求停在 fixture 服务端，直到测试把列表切换为移除后的状态，读回顺序因此确定。
  let acknowledgeDismiss!: () => void
  const dismissAcknowledged = new Promise<void>((resolve) => { acknowledgeDismiss = resolve })
  api.useProfile({ ...active, [dismissKey]: { ...active[dismissKey]!, waitFor: dismissAcknowledged } })
  await page.setViewportSize({ width: 390, height: 900 })
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await page.goto('/record-inbox')

  await expect(page.getByRole('heading', { name: /协作通知/ })).toBeVisible()
  const inspect = page.getByRole('button', { name: '查看“评论提及”的对象' })
  await inspect.scrollIntoViewIfNeeded()
  await expectLocatorNotClipped(inspect)
  await inspect.focus()
  await page.keyboard.press('Enter')
  await expect(page.getByRole('status').filter({ hasText: '评论 rcm_e2e001' })).toBeVisible()

  const read = page.getByRole('button', { name: '标记“评论提及”为已读' })
  await read.scrollIntoViewIfNeeded()
  await read.click()
  await expect(page.getByRole('button', { name: '标记“评论提及”为未读' })).toBeVisible()

  const listReadsBeforeDismiss = api.requestCount('GET', INBOX_LIST_PATH)
  expect(listReadsBeforeDismiss).toBeGreaterThan(0)
  const dismiss = page.getByRole('button', { name: '移除“评论提及”' })
  await dismiss.click()
  await expect.poll(() => api.requestCount('PUT', dismissPath)).toBe(1)
  // 服务端已接受移除：之后的列表读回不再包含该通知。
  api.useProfile({ ...active, [apiRouteKey('GET', INBOX_LIST_PATH)]: { status: 200, body: { items: [] } } })
  acknowledgeDismiss()

  await expect(page.getByRole('heading', { name: '当前没有待处理通知' })).toBeVisible()
  await expect(dismiss).toHaveCount(0)
  expect(api.requestCount('GET', INBOX_LIST_PATH)).toBe(listReadsBeforeDismiss + 1)
  expect(api.requestCount('PUT', dismissPath)).toBe(1)
  await expectNoDocumentOverflow(page)
})

test('record inbox mobile state has no serious or critical accessibility violations', async ({ api, page }) => {
  api.useProfile(coreRouteProfile('/record-inbox'))
  await page.setViewportSize({ width: 390, height: 900 })
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await page.goto('/record-inbox')
  await expect(page.getByRole('heading', { name: /协作通知/ })).toBeVisible()

  const result = await new AxeBuilder({ page }).analyze()
  expect(result.violations.filter((violation) => (
    violation.impact === 'serious' || violation.impact === 'critical'
  )).map((violation) => ({
    id: violation.id,
    impact: violation.impact,
    targets: violation.nodes.map((node) => node.target),
  }))).toEqual([])
})
