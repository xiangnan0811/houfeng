import AxeBuilder from '@axe-core/playwright'
import type { Page } from '@playwright/test'

import { expect, test } from './fixtures'
import { apiRouteKey, type ApiFixtureProfile } from './fixtures/contracts'
import { authenticatedProfile, authenticatedUser, recordDetailProfile, recordSearchProfile } from './fixtures/profiles'
import { expectNoDocumentOverflow } from './support/geometry'

const POLICY_KEY = apiRouteKey('GET', '/api/settings/record-trash')
const POLICY_PUT_KEY = apiRouteKey('PUT', '/api/settings/record-trash')
const RECORD_POLICY_KEY = apiRouteKey('GET', '/api/settings/record-trash?record_id=rec_e2e001')
const RECORD_KEY = apiRouteKey('GET', '/api/records/rec_e2e001')
const TRASH_SEARCH_KEY = apiRouteKey('GET', '/api/records/search?lifecycle=trashed')
const POLICY_BODY_KEYS = ['version', 'retention_days', 'capacity_bytes'] as const
const NO_STORE = { 'Cache-Control': 'private, no-store' }

const ACTIVE_POLICY = {
  version: 3,
  retention_days: 30,
  capacity_bytes: 1_000_000_000,
  status: 'active',
  first_enabled_at: '2026-12-01T02:00:00Z',
  managed_bytes: 824_500_000,
  protected_bytes: 63_200_000,
  total_bytes: 887_700_000,
  protected_count: 4,
  pending_count: 2,
  physical_released_bytes: 151_000_000,
  next_expiry_at: '2026-12-19T06:30:00Z',
}

const DISABLED_POLICY = {
  ...ACTIVE_POLICY,
  status: 'disabled',
  first_enabled_at: null,
  physical_released_bytes: null,
  next_expiry_at: null,
}

const VIEWPORTS = [
  { name: 'desktop', width: 1440, height: 1000 },
  { name: 'mobile', width: 390, height: 844 },
] as const

/** 当前有效的主管理员：只有它会读取回收站策略。 */
function supervisorProfile(routes: ApiFixtureProfile): ApiFixtureProfile {
  return {
    ...authenticatedProfile(),
    ...routes,
    [apiRouteKey('GET', '/api/auth/me')]: {
      status: 200,
      body: { ...authenticatedUser(), management_capabilities: { access: true } },
    },
  }
}

async function useDarkTheme(page: Page) {
  await page.addInitScript(() => {
    localStorage.setItem('houfeng.theme.mode', 'dark')
  })
}

function trashedRecordBody() {
  const body = recordDetailProfile()[RECORD_KEY]!.body as Record<string, unknown>
  return {
    ...body,
    lifecycle: 'trashed',
    trashed_at: '2026-12-11T03:00:00Z',
    lock_version: 5,
    capabilities: {
      read: true, update: false, draft: false, archive: false, restore: false,
      permanent_delete: false, trash: false, restore_from_trash: true,
    },
  }
}

for (const viewport of VIEWPORTS) {
  test(`supervisor edits trash retention in decimal MB at ${viewport.name} width`, async ({ api, page }, testInfo) => {
    await useDarkTheme(page)
    const profile = supervisorProfile({
      [POLICY_KEY]: { status: 200, body: ACTIVE_POLICY, headers: NO_STORE },
      [POLICY_PUT_KEY]: {
        status: 200,
        body: { ...ACTIVE_POLICY, version: 4, retention_days: 14, capacity_bytes: 2_000_000_000 },
        headers: NO_STORE,
        expectedBodyKeys: POLICY_BODY_KEYS,
      },
    })
    api.useProfile(profile)
    await page.setViewportSize({ width: viewport.width, height: viewport.height })
    await page.goto('/settings?tab=record-trash')

    await expect(page.getByRole('tab', { name: '回收站' })).toHaveAttribute('aria-selected', 'true')
    await expect(page.getByText('自动清理运行中')).toBeVisible()
    const facts = page.getByLabel('回收站规则与占用')
    await expect(facts.getByText('824.5 MB')).toBeVisible()
    await expect(facts.getByRole('progressbar', { name: '可管理占用比例' })).toHaveJSProperty('value', 82.5)
    await expect(facts.getByText('最早到期')).toBeVisible()
    await expectNoDocumentOverflow(page)
    // `.main` 是滚动容器，fullPage 只截到视口；表单另行滚动后截图。
    await page.screenshot({ path: testInfo.outputPath(`settings-active-${viewport.name}.png`), fullPage: true })
    await expect(page.getByRole('tab', { name: '回收站' })).toBeInViewport()
    await page.getByRole('button', { name: '保存规则' }).scrollIntoViewIfNeeded()
    await expect(page.getByLabel('保留天数')).toBeInViewport()
    await page.screenshot({ path: testInfo.outputPath(`settings-form-${viewport.name}.png`) })

    const axe = await new AxeBuilder({ page }).include('.record-trash-settings').analyze()
    expect(axe.violations.map((violation) => violation.id)).toEqual([])

    // 键盘：天数 → Tab → 容量 → Enter 提交。
    const days = page.getByLabel('保留天数')
    await days.focus()
    await days.fill('14')
    await page.keyboard.press('Tab')
    await expect(page.getByLabel('容量上限')).toBeFocused()
    await page.keyboard.press('ControlOrMeta+A')
    await page.keyboard.type('2000')
    await expect(page.getByText('有未保存的修改')).toBeVisible()
    const saved = page.waitForRequest((request) => request.method() === 'PUT' && new URL(request.url()).pathname === '/api/settings/record-trash')
    await page.keyboard.press('Enter')
    expect((await saved).postDataJSON()).toEqual({ version: 3, retention_days: 14, capacity_bytes: 2_000_000_000 })
    await expect(page.getByRole('status').filter({ hasText: '回收站规则已保存' })).toBeVisible()
    await expect(page.getByLabel('容量上限')).toHaveValue('2000')
    await expect(page.getByText('有未保存的修改')).toHaveCount(0)
  })
}

test('a stale rule version re-reads the server rule instead of overwriting it', async ({ api, page }) => {
  await useDarkTheme(page)
  const initial = supervisorProfile({
    [POLICY_KEY]: { status: 200, body: ACTIVE_POLICY, headers: NO_STORE },
    [POLICY_PUT_KEY]: { status: 409, body: { error: 'record_trash_conflict' }, headers: NO_STORE, expectedBodyKeys: POLICY_BODY_KEYS },
  })
  api.useProfile(initial)
  await page.goto('/settings?tab=record-trash')
  await page.getByLabel('保留天数').fill('7')
  await page.getByLabel('保留天数').blur()
  await expect(page.getByLabel('保留天数')).toHaveValue('7')

  api.useProfile({ ...initial, [POLICY_KEY]: { status: 200, body: { ...ACTIVE_POLICY, version: 6, retention_days: 90 }, headers: NO_STORE } })
  await page.getByRole('button', { name: '保存规则' }).click()

  await expect(page.getByRole('alert')).toContainText('规则已被其他会话修改')
  await expect(page.getByLabel('保留天数')).toHaveValue('90')
  await expect(page.getByRole('alert')).toContainText('已载入最新规则')
  await expect(page.getByRole('button', { name: '保存规则' })).toBeEnabled()
  expect(api.requestCount('PUT', '/api/settings/record-trash')).toBe(1)
  expect(api.requestCount('GET', '/api/settings/record-trash')).toBe(2)
})

test('a failed re-read after a conflict keeps saving locked until a current rule arrives', async ({ api, page }) => {
  const initial = supervisorProfile({
    [POLICY_KEY]: { status: 200, body: ACTIVE_POLICY, headers: NO_STORE },
    [POLICY_PUT_KEY]: { status: 409, body: { error: 'record_trash_conflict' }, headers: NO_STORE, expectedBodyKeys: POLICY_BODY_KEYS },
  })
  api.useProfile(initial)
  await page.goto('/settings?tab=record-trash')
  await page.getByLabel('保留天数').fill('7')

  api.useProfile({ ...initial, [POLICY_KEY]: { status: 503, body: { error: 'unavailable' }, headers: NO_STORE } })
  await page.getByRole('button', { name: '保存规则' }).click()

  await expect(page.getByText('规则已被其他会话修改，最新规则读取失败。重新读取成功前不能保存。')).toBeVisible()
  await expect(page.getByText(/已载入最新规则/)).toHaveCount(0)
  await expect(page.getByRole('button', { name: '保存规则' })).toBeDisabled()

  api.useProfile({ ...initial, [POLICY_KEY]: { status: 200, body: { ...ACTIVE_POLICY, version: 6, retention_days: 90 }, headers: NO_STORE } })
  await page.getByRole('button', { name: '重试' }).click()
  await expect(page.getByText('规则已被其他会话修改，已载入最新规则，请确认后再保存。')).toBeVisible()
  await expect(page.getByLabel('保留天数')).toHaveValue('90')
  await expect(page.getByRole('button', { name: '保存规则' })).toBeEnabled()
  expect(api.requestCount('PUT', '/api/settings/record-trash')).toBe(1)
})

test('blocked over-capacity policy and protected record render their states', async ({ api, page }, testInfo) => {
  await useDarkTheme(page)
  const blocked = { ...ACTIVE_POLICY, status: 'blocked', managed_bytes: 1_240_000_000, next_expiry_at: null }
  api.useProfile(supervisorProfile({
    ...recordDetailProfile(),
    [POLICY_KEY]: { status: 200, body: blocked, headers: NO_STORE },
    [RECORD_KEY]: { status: 200, body: trashedRecordBody() },
    [RECORD_POLICY_KEY]: {
      status: 200,
      headers: NO_STORE,
      body: { ...blocked, record: { trashed_at: '2026-12-11T03:00:00Z', protected: true, expected_expiry_at: null } },
    },
  }))
  await page.goto('/settings?tab=record-trash')
  await expect(page.getByText('自动清理已暂停')).toBeVisible()
  const facts = page.getByLabel('回收站规则与占用')
  await expect(facts.getByText('已超出上限')).toBeVisible()
  await expect(facts.getByText('最早到期')).toHaveCount(0)
  await page.locator('.record-trash-settings').screenshot({ path: testInfo.outputPath('settings-blocked-over-capacity.png') })

  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto('/records/rec_e2e001')
  const retention = page.getByRole('region', { name: '回收站保留' })
  await expect(retention.getByText('受保护', { exact: true })).toBeVisible()
  await expect(retention.getByText('预计清理').locator('xpath=following-sibling::dd')).toHaveText('不参与自动清理')
  await retention.scrollIntoViewIfNeeded()
  await expectNoDocumentOverflow(page)
  await retention.screenshot({ path: testInfo.outputPath('record-retention-protected-mobile.png') })
})

test('invalid capacity stays local and is announced on the field', async ({ api, page }) => {
  api.useProfile(supervisorProfile({ [POLICY_KEY]: { status: 200, body: ACTIVE_POLICY, headers: NO_STORE } }))
  await page.goto('/settings?tab=record-trash')
  const capacity = page.getByLabel('容量上限')
  await capacity.fill('0.5')
  await page.getByRole('button', { name: '保存规则' }).click()
  await expect(capacity).toHaveAttribute('aria-invalid', 'true')
  await expect(capacity).toBeFocused()
  await expect(capacity).toHaveAccessibleDescription(/整数 MB/)
  expect(api.requestCount('PUT', '/api/settings/record-trash')).toBe(0)
})

test('trash filter shows the policy summary without promising dates while disabled', async ({ api, page }, testInfo) => {
  await useDarkTheme(page)
  const trashed = trashedRecordBody()
  api.useProfile(supervisorProfile({
    ...recordSearchProfile(),
    [TRASH_SEARCH_KEY]: { status: 200, body: { items: [trashed], generation: 1 } },
    [POLICY_KEY]: { status: 200, body: DISABLED_POLICY, headers: NO_STORE },
  }))
  await page.goto('/records?lifecycle=trashed')

  const summary = page.getByRole('region', { name: '回收站策略' })
  await expect(summary.getByText('自动清理未启用')).toBeVisible()
  await expect(summary.getByText('保存规则不会启用自动清理', { exact: false })).toBeVisible()
  await expect(summary.getByText('最早到期')).toHaveCount(0)
  await expect(summary.getByText('已物理释放').locator('xpath=following-sibling::dd')).toHaveText('未知')
  await expect(page.getByRole('table', { name: '记录搜索结果' })).toBeVisible()
  await expectNoDocumentOverflow(page)
  await page.screenshot({ path: testInfo.outputPath('trash-filter-summary.png'), fullPage: true })

  await page.setViewportSize({ width: 390, height: 844 })
  await expectNoDocumentOverflow(page)
  await page.screenshot({ path: testInfo.outputPath('trash-filter-summary-mobile.png'), fullPage: true })
  await summary.screenshot({ path: testInfo.outputPath('trash-filter-summary-card-mobile.png') })

  await summary.getByRole('link', { name: '调整规则' }).click()
  await expect(page).toHaveURL(/\/settings\?tab=record-trash$/)
  await expect(page.getByRole('heading', { name: '保留规则' })).toBeVisible()
})

test('non-supervisors never read the trash policy from the trash filter', async ({ api, page }) => {
  api.useProfile({
    ...recordSearchProfile(),
    [TRASH_SEARCH_KEY]: { status: 200, body: { items: [trashedRecordBody()], generation: 1 } },
  })
  await page.goto('/records?lifecycle=trashed')
  await expect(page.getByRole('table', { name: '记录搜索结果' })).toBeVisible()
  await expect(page.getByRole('region', { name: '回收站策略' })).toHaveCount(0)
  expect(api.requestCount('GET', '/api/settings/record-trash')).toBe(0)
})

for (const viewport of VIEWPORTS) {
  test(`trashed record detail shows its retention at ${viewport.name} width`, async ({ api, page }, testInfo) => {
    await useDarkTheme(page)
    api.useProfile(supervisorProfile({
      ...recordDetailProfile(),
      [RECORD_KEY]: { status: 200, body: trashedRecordBody() },
      [RECORD_POLICY_KEY]: {
        status: 200,
        headers: NO_STORE,
        body: { ...ACTIVE_POLICY, record: { trashed_at: '2026-12-11T03:00:00Z', protected: false, expected_expiry_at: '2027-01-10T03:00:00Z' } },
      },
    }))
    await page.clock.setFixedTime(new Date('2026-12-14T04:00:00Z'))
    await page.setViewportSize({ width: viewport.width, height: viewport.height })
    await page.goto('/records/rec_e2e001')

    const retention = page.getByRole('region', { name: '回收站保留' })
    await expect(retention.getByText('未受保护')).toBeVisible()
    await expect(retention.getByText('预计清理')).toBeVisible()
    await expect(retention.getByText('预计清理').locator('xpath=following-sibling::dd').locator('.timestamp__abs')).toHaveText('2027/01/10 11:00')
    await expect(retention.getByText('最早移入的记录可能提前清理', { exact: false })).toBeVisible()
    await expect(page.getByRole('button', { name: '从回收站恢复', exact: true })).toBeVisible()
    await expectNoDocumentOverflow(page)
    await retention.scrollIntoViewIfNeeded()
    await page.screenshot({ path: testInfo.outputPath(`record-retention-${viewport.name}.png`), fullPage: true })
    const axe = await new AxeBuilder({ page }).include('.record-trash-retention').analyze()
    expect(axe.violations.map((violation) => violation.id)).toEqual([])
  })
}
