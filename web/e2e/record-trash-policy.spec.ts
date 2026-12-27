import AxeBuilder from '@axe-core/playwright'
import type { Page } from '@playwright/test'

import { expect, test } from './fixtures'
import { apiRouteKey, type ApiFixtureProfile } from './fixtures/contracts'
import { authenticatedProfile, authenticatedUser, recordDetailProfile, recordSearchProfile } from './fixtures/profiles'
import { expectNoDocumentOverflow } from './support/geometry'

const POLICY_KEY = apiRouteKey('GET', '/api/settings/record-trash')
const POLICY_PUT_KEY = apiRouteKey('PUT', '/api/settings/record-trash')
const ACTIVATION_PUT_KEY = apiRouteKey('PUT', '/api/settings/record-trash/activation')
const RECORD_POLICY_KEY = apiRouteKey('GET', '/api/settings/record-trash?record_id=rec_e2e001')
const TRASH_ITEMS_KEY = apiRouteKey('GET', '/api/settings/record-trash/items')
const RECORD_KEY = apiRouteKey('GET', '/api/records/rec_e2e001')
const TRASH_SEARCH_KEY = apiRouteKey('GET', '/api/records/search?lifecycle=trashed')
const POLICY_BODY_KEYS = ['version', 'retention_days', 'capacity_bytes'] as const
const ACTIVATION_BODY_KEYS = ['version', 'enabled', 'acknowledged'] as const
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
  supported: true,
  enabled: true,
  enabled_at: '2026-12-01T02:00:00Z',
  observed_at: '2026-12-14T04:00:00Z',
  earliest_cleanup_at: '2026-12-19T06:30:00Z',
  attention_cleanup_at: null,
  total_count: 12,
  overdue_count: 0,
  over_capacity_bytes: 0,
  grace_count: 0,
  attention_count: 0,
}

const DISABLED_POLICY = {
  ...ACTIVE_POLICY,
  status: 'disabled',
  enabled: false,
  enabled_at: null,
  earliest_cleanup_at: null,
  attention_cleanup_at: null,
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
    const facts = page.getByRole('region', { name: '回收站', exact: true })
    await expect(facts.getByText('824.5 MB')).toBeVisible()
    await expect(facts.getByRole('meter', { name: '可管理占用比例' })).toHaveAttribute('aria-valuenow', '82.5')
    await expect(facts.getByText('最早到期')).toBeVisible()
    await expectNoDocumentOverflow(page)
    // `.main` 是滚动容器，fullPage 只截到视口；表单另行滚动后截图。
    await page.screenshot({ path: testInfo.outputPath(`settings-active-${viewport.name}.png`), fullPage: true })
    await expect(page.getByRole('tab', { name: '回收站' })).toBeInViewport()
    await page.getByRole('button', { name: '保存规则' }).scrollIntoViewIfNeeded()
    await expect(page.getByLabel('保留天数')).toBeInViewport()
    await page.screenshot({ path: testInfo.outputPath(`settings-form-${viewport.name}.png`) })

    const axe = await new AxeBuilder({ page }).include('.st-content').analyze()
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
      body: { ...blocked, record: { trashed_at: '2026-12-11T03:00:00Z', protected: true, expected_expiry_at: null, grace_until: null, overdue: false, earliest_cleanup_at: null } },
    },
  }))
  await page.goto('/settings?tab=record-trash')
  await expect(page.getByText('自动清理已暂停')).toBeVisible()
  const facts = page.getByRole('region', { name: '回收站', exact: true })
  await expect(facts.getByText('已超出上限')).toBeVisible()
  await expect(facts.getByText('最早到期')).toHaveCount(0)
  // 暂停时即使响应仍带有日期也不承诺清理时间。
  await expect(facts.getByText('最早可能自动清理')).toHaveCount(0)
  await page.locator('.st-content').screenshot({ path: testInfo.outputPath('settings-blocked-over-capacity.png') })

  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto('/records/rec_e2e001')
  const retention = page.getByRole('region', { name: '回收站保留' })
  await expect(retention.getByText('受保护', { exact: true })).toBeVisible()
  await expect(retention.getByText('预计清理').locator('xpath=following-sibling::dd')).toHaveText('不参与自动清理')
  await retention.scrollIntoViewIfNeeded()
  await expectNoDocumentOverflow(page)
  await retention.screenshot({ path: testInfo.outputPath('record-retention-protected-mobile.png') })
})

test('a lost activation response re-reads the saved switch instead of claiming the old state', async ({ api, page }) => {
  const initial = supervisorProfile({ [POLICY_KEY]: { status: 200, body: DISABLED_POLICY, headers: NO_STORE } })
  api.useProfile(initial)
  await page.goto('/settings?tab=record-trash')
  const toggle = page.getByRole('switch', { name: '自动清理回收站' })
  await expect(toggle).toHaveAttribute('aria-checked', 'false')

  // 启用已提交但响应丢失：网关返回 502，之后读取到的是已启用的状态。
  api.useProfile({
    ...initial,
    [POLICY_KEY]: { status: 200, body: { ...ACTIVE_POLICY, version: 4 }, headers: NO_STORE },
    [ACTIVATION_PUT_KEY]: { status: 502, body: { error: 'bad gateway' }, headers: NO_STORE, expectedBodyKeys: ACTIVATION_BODY_KEYS },
  })
  await toggle.click()

  await expect(page.getByText(/已重新读取已保存的状态：自动清理当前已启用/)).toBeVisible()
  await expect(page.getByRole('switch', { name: '自动清理回收站' })).toHaveAttribute('aria-checked', 'true')
  await expect(page.getByText('自动清理运行中')).toBeVisible()
  await expect(page.getByText('切换自动清理失败，请重试。')).toHaveCount(0)
  expect(api.requestCount('PUT', '/api/settings/record-trash/activation')).toBe(1)
  expect(api.requestCount('GET', '/api/settings/record-trash')).toBe(2)
})

test('over capacity, the record detail and trash list say an unknown cleanup time is uncertain', async ({ api, page }, testInfo) => {
  await useDarkTheme(page)
  const pressured = { ...ACTIVE_POLICY, managed_bytes: 1_240_000_000, over_capacity_bytes: 240_000_000 }
  const trashItem = (recordId: string, title: string, trashedAt: string, earliest: string | null) => ({
    record_id: recordId,
    title,
    current_revision_id: `rrv_${recordId}`,
    lock_version: 5,
    authorization_epoch: 1,
    trashed_at: trashedAt,
    logical_bytes: 620_000_000,
    protected: false,
    overdue: false,
    grace_until: null,
    earliest_cleanup_at: earliest,
    suggested: earliest !== null,
  })
  api.useProfile(supervisorProfile({
    ...recordDetailProfile(),
    [POLICY_KEY]: { status: 200, body: pressured, headers: NO_STORE },
    [TRASH_ITEMS_KEY]: {
      status: 200,
      headers: NO_STORE,
      body: {
        items: [
          trashItem('rec_head', '最早移入的大记录', '2026-12-10T03:00:00Z', '2026-12-14T06:00:00Z'),
          trashItem('rec_e2e001', '后移入的大记录', '2026-12-11T03:00:00Z', null),
        ],
      },
    },
    [RECORD_KEY]: { status: 200, body: trashedRecordBody() },
    [RECORD_POLICY_KEY]: {
      status: 200,
      headers: NO_STORE,
      body: {
        ...pressured,
        record: {
          trashed_at: '2026-12-11T03:00:00Z',
          protected: false,
          expected_expiry_at: '2027-01-10T03:00:00Z',
          grace_until: null,
          overdue: false,
          earliest_cleanup_at: null,
        },
      },
    },
  }))
  await page.clock.setFixedTime(new Date('2026-12-14T04:00:00Z'))
  await page.setViewportSize({ width: 390, height: 844 })

  await page.goto('/records/rec_e2e001')
  const retention = page.getByRole('region', { name: '回收站保留' })
  await expect(retention.getByText('预计清理').locator('xpath=following-sibling::dd')).toHaveText('时间无法确定')
  await expect(retention.getByText(/回收站当前超出容量上限/)).toContainText('因此无法确定具体时间')
  await retention.scrollIntoViewIfNeeded()
  await expectNoDocumentOverflow(page)
  await retention.screenshot({ path: testInfo.outputPath('record-retention-capacity-unknown-mobile.png') })

  await page.goto('/records/trash')
  await expect(page.getByTestId('record-trash-capacity-note')).toContainText('后面的记录可能接着被清理，具体时间无法确定')
  const table = page.getByRole('table', { name: '回收站记录' })
  const unknownRow = table.getByRole('row').filter({ has: page.getByRole('link', { name: '后移入的大记录' }) })
  await expect(unknownRow.getByRole('cell', { name: '时间无法确定' })).toBeVisible()
  await expect(unknownRow.getByText(/内清理$/)).toHaveCount(0)
  expect(await table.locator('td time').evaluateAll((nodes) => nodes.length > 0 && nodes.every((node) => node.scrollWidth <= node.clientWidth))).toBe(true)
  const title = unknownRow.getByRole('link', { name: '后移入的大记录' })
  await expect(title).toBeVisible()
  expect(await title.evaluate(link => link.scrollWidth <= link.clientWidth + 1)).toBe(true)
  const moved = await unknownRow.locator('time').first().boundingBox()
  const countdown = await unknownRow.getByRole('cell', { name: '时间无法确定' }).boundingBox()
  expect(moved!.y + moved!.height).toBeLessThanOrEqual(countdown!.y + 1)
  await unknownRow.scrollIntoViewIfNeeded()
  await unknownRow.screenshot({ path: testInfo.outputPath('trash-row-390.png') })
  await expectNoDocumentOverflow(page)
  await page.screenshot({ path: testInfo.outputPath('trash-capacity-unknown-mobile.png'), fullPage: true })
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
  await summary.getByRole('button', { name: '规则与占用' }).click()
  await expect(summary.getByText('保存规则不会启用自动清理', { exact: false })).toBeVisible()
  await expect(summary.getByText('最早到期')).toHaveCount(0)
  await expect(summary.getByText('已物理释放').locator('xpath=following-sibling::dd')).toHaveText('未知')
  await expect(page.getByRole('region', { name: '记录搜索结果' }).getByRole('link', { name: '第三晚 TCP 观测' })).toBeVisible()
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
  await expect(page.getByRole('region', { name: '记录搜索结果' }).getByRole('link', { name: '第三晚 TCP 观测' })).toBeVisible()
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
        body: {
          ...ACTIVE_POLICY,
          record: {
            trashed_at: '2026-12-11T03:00:00Z',
            protected: false,
            expected_expiry_at: '2027-01-10T03:00:00Z',
            grace_until: null,
            overdue: false,
            earliest_cleanup_at: '2027-01-10T03:00:00Z',
          },
        },
      },
    }))
    await page.clock.setFixedTime(new Date('2026-12-14T04:00:00Z'))
    await page.setViewportSize({ width: viewport.width, height: viewport.height })
    await page.goto('/records/rec_e2e001')

    const retention = page.getByRole('region', { name: '回收站保留' })
    await expect(retention.getByText('未受保护')).toBeVisible()
    await expect(retention.getByText('预计清理')).toBeVisible()
    const cleanupTime = retention.getByText('预计清理').locator('xpath=following-sibling::dd').locator('time')
    await expect(cleanupTime).toHaveAttribute('datetime', '2027-01-10T03:00:00Z')
    await expect(cleanupTime).toHaveText('2027-01-10 11:00')
    await expect(retention.getByText('最早移入的记录可能提前清理', { exact: false })).toBeVisible()
    await page.getByRole('button', { name: '更多记录操作' }).click()
    await expect(page.getByRole('menuitem', { name: '从回收站恢复', exact: true })).toBeVisible()
    await page.keyboard.press('Escape')
    await expectNoDocumentOverflow(page)
    await retention.scrollIntoViewIfNeeded()
    await page.screenshot({ path: testInfo.outputPath(`record-retention-${viewport.name}.png`), fullPage: true })
    const axe = await new AxeBuilder({ page }).include('.rt-retention').analyze()
    expect(axe.violations.map((violation) => violation.id)).toEqual([])
  })
}
