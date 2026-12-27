import AxeBuilder from '@axe-core/playwright'
import type { Page } from '@playwright/test'

import { expect, test } from './fixtures'
import { apiRouteKey, type ApiFixtureProfile } from './fixtures/contracts'
import { authenticatedProfile, authenticatedUser } from './fixtures/profiles'
import { expectNoDocumentOverflow } from './support/geometry'

const STATUS_KEY = apiRouteKey('GET', '/api/settings/backups')
const POLICY_PUT_KEY = apiRouteKey('PUT', '/api/settings/backups')
const RUN_KEY = apiRouteKey('POST', '/api/settings/backups/run')
const NO_STORE = { 'Cache-Control': 'private, no-store' }

const STATUS = {
  policy: { enabled: true, time: '04:00', keep: 3 },
  running: false,
  pending: false,
  next_at: '2099-12-20T20:00:00Z',
  error: '',
  archives: [
    { id: 'houfeng-20991219T020000Z-manual-3f9a1c2d4e5b6a70.age', kind: 'manual', created_at: '2099-12-19T02:00:00Z', bytes: 48_234_112, sha256: '9c1e'.repeat(16) },
    { id: 'houfeng-20991218T200000Z-identity-1b2c3d4e5f607182.age', kind: 'identity', created_at: '2099-12-18T20:10:00Z', bytes: 47_998_004, sha256: '5ab0'.repeat(16) },
    { id: 'houfeng-20991218T200000Z-daily-0a1b2c3d4e5f6071.age', kind: 'daily', created_at: '2099-12-18T20:00:00Z', bytes: 47_901_232, sha256: 'e7d2'.repeat(16) },
  ],
}

const VIEWPORTS = [
  { name: 'desktop', width: 1440, height: 1000 },
  { name: 'mobile', width: 390, height: 844 },
] as const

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

for (const viewport of VIEWPORTS) {
  test(`supervisor manages backups and prepares a restore at ${viewport.name} width`, async ({ api, page }, testInfo) => {
    await useDarkTheme(page)
    api.useProfile(supervisorProfile({
      [STATUS_KEY]: { status: 200, body: STATUS, headers: NO_STORE },
      [POLICY_PUT_KEY]: {
        status: 200,
        body: { ...STATUS, policy: { enabled: true, time: '03:30', keep: 7 } },
        headers: NO_STORE,
        expectedBodyKeys: ['enabled', 'time', 'keep'],
      },
      [RUN_KEY]: { status: 202, body: { ...STATUS, pending: true }, headers: NO_STORE, expectedBodyKeys: [] },
    }))
    await page.setViewportSize({ width: viewport.width, height: viewport.height })
    await page.goto('/settings?tab=backup')

    await expect(page.getByRole('tab', { name: '备份与恢复' })).toHaveAttribute('aria-selected', 'true')
    await expect(page.getByText('自动备份已启用')).toBeVisible()
    await expect(page.getByRole('region', { name: '数据备份' }).getByText('3 份 · 137.5 MB')).toBeVisible()
    await expectNoDocumentOverflow(page)
    // 右对齐列的表头与数值对齐。
    expect(await page.getByRole('columnheader', { name: '大小' }).evaluate((node) => getComputedStyle(node).textAlign)).toBe('right')
    await page.screenshot({ path: testInfo.outputPath(`backup-status-${viewport.name}.png`) })

    const axe = await new AxeBuilder({ page }).include('.st-content').analyze()
    expect(axe.violations.map((violation) => violation.id)).toEqual([])

    await page.getByLabel('每池保留份数').fill('7')
    await page.getByLabel('执行时间（北京时间）').fill('03:30')
    const saved = page.waitForRequest((request) => request.method() === 'PUT' && new URL(request.url()).pathname === '/api/settings/backups')
    await page.getByRole('button', { name: '保存策略' }).click()
    expect((await saved).postDataJSON()).toEqual({ enabled: true, time: '03:30', keep: 7 })
    await expect(page.getByRole('status').filter({ hasText: '备份策略已保存' })).toBeVisible()
    await page.screenshot({ path: testInfo.outputPath(`backup-policy-${viewport.name}.png`) })

    await page.getByRole('button', { name: '立即备份' }).click()
    await expect(page.getByRole('button', { name: '已在排队' })).toBeDisabled()

    const daily = STATUS.archives[2]!
    await page.getByRole('button', { name: `用 ${daily.id} 恢复` }).click()
    await expect(page.getByLabel('恢复使用的备份')).toHaveValue(daily.id)
    // 完整文件名与摘要都要在窄屏内换行显示，不能被裁切。
    const restore = page.getByRole('dialog', { name: '灾难恢复向导' })
    for (const text of [daily.id, daily.sha256]) {
      const fact = restore.getByText(text, { exact: true })
      await expect(fact).toBeVisible()
      expect(await fact.evaluate((node) => node.scrollWidth <= node.clientWidth)).toBe(true)
    }
    await restore.getByRole('button', { name: '下一步：填写目标目录' }).click()
    await page.getByLabel('新项目目录').fill('/srv/houfeng')
    await page.getByLabel('归档目录').fill('/srv/houfeng.backups/export')
    await restore.getByRole('button', { name: '下一步：取得恢复程序' }).click()
    const wizardCommand = page.getByLabel('恢复向导启动命令', { exact: true })
    await expect(wizardCommand).toHaveText(
      './houfeng-restore wizard --project-directory /srv/houfeng --archive-directory /srv/houfeng.backups/export',
    )
    await expect(page.getByLabel('取得恢复程序命令', { exact: true })).toContainText('/srv/houfeng.backups/export/recovery-images')
    await expectNoDocumentOverflow(page)
    // 步骤切换有淡入动画，等它结束再测静止状态的对比度。
    await restore.evaluate((node) => Promise.all(node.getAnimations({ subtree: true }).map((animation) => animation.finished)))
    const guideAxe = await new AxeBuilder({ page }).include('.modal-content').analyze()
    expect(guideAxe.violations.map((violation) => violation.id)).toEqual([])
    await wizardCommand.scrollIntoViewIfNeeded()
    await page.screenshot({ path: testInfo.outputPath(`backup-restore-${viewport.name}.png`) })
  })
}

test('an unconfigured host service shows setup guidance instead of fake status', async ({ api, page }, testInfo) => {
  await useDarkTheme(page)
  api.useProfile(supervisorProfile({
    [STATUS_KEY]: { status: 503, body: { error: '备份服务不可用', code: 'backup_service_unavailable' }, headers: NO_STORE },
  }))
  await page.goto('/settings?tab=backup')

  await expect(page.getByRole('heading', { name: '宿主机备份服务未就绪' })).toBeVisible()
  await expect(page.getByRole('button', { name: '立即备份' })).toHaveCount(0)
  await page.screenshot({ path: testInfo.outputPath('backup-unavailable.png') })
  const axe = await new AxeBuilder({ page }).include('.st-content').analyze()
  expect(axe.violations.map((violation) => violation.id)).toEqual([])

  // 服务不可用时仍能按导入文件的路径查看恢复指引。
  await page.getByRole('button', { name: '灾难恢复向导' }).click()
  await expect(page.getByRole('dialog', { name: '灾难恢复向导' }).getByText(/从异地副本（例如 Xirang）或离线介质取回/)).toBeVisible()
})
