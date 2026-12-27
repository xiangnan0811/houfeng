import AxeBuilder from '@axe-core/playwright'

import { expect, test } from './fixtures'
import { apiRouteKey } from './fixtures/contracts'
import { evidenceSnapshotProfile, recordDetailProfile, subjectActivityPopulatedProfile } from './fixtures/profiles'
import { expectLocatorNotClipped, expectNoDocumentOverflow } from './support/geometry'

const VIEWPORTS = [
  { width: 1440, height: 1000 },
  { width: 1024, height: 768 },
  { width: 390, height: 900 },
] as const

const THEMES = [
  { preset: 'houfeng', mode: 'dark' },
  { preset: 'houfeng', mode: 'light' },
  { preset: 'precision', mode: 'dark' },
  { preset: 'precision', mode: 'light' },
  { preset: 'observatory', mode: 'dark' },
] as const

function activityProfile(options: Parameters<typeof subjectActivityPopulatedProfile>[0] = {}) {
  const recordKey = apiRouteKey('GET', '/api/records/rec_e2e001')
  return {
    ...evidenceSnapshotProfile({ kind: 'monitoring.host' }),
    ...subjectActivityPopulatedProfile(options),
    [recordKey]: recordDetailProfile()[recordKey]!,
  }
}

const SUBJECTS = [
  { kind: 'vps', path: '/vps/vps_001', title: 'Tokyo Edge', kindLabel: 'VPS' },
  { kind: 'monitoring_instance', path: '/monitoring/mi_001', title: 'alpha 主机监控', kindLabel: '监控实例' },
  { kind: 'target', path: '/targets/tg_001', title: 'API 443 入口', kindLabel: '入口探测' },
] as const

for (const viewport of VIEWPORTS) for (const subject of SUBJECTS) {
  test(`${subject.kind} activity header and timeline stay compact at ${viewport.width}x${viewport.height}`, async ({ api, page }) => {
    api.useProfile(activityProfile({ kind: subject.kind }))
    await page.setViewportSize(viewport)
    await page.emulateMedia({ reducedMotion: 'reduce' })
    await page.goto(`${subject.path}/activity`)

    const header = page.getByRole('banner')
    await expect(header.getByRole('heading', { level: 1, name: subject.title })).toBeVisible()
    await expect(header).toContainText(subject.kindLabel)
    await expectLocatorNotClipped(page.getByRole('navigation', { name: '主体局部导航' }).getByRole('link', { name: '概览' }))
    await expectLocatorNotClipped(header.getByRole('link', { name: '新建记录' }))

    const row = page.locator('.ev-spine-item').filter({ hasText: 'TCP 重传率升高' })
    await expect(row).toBeVisible()
    // 按本地日（Asia/Shanghai）分组，每天一张面板。
    await expect(page.locator('.ev-spine-day__head')).toHaveText([/8 月 19 日/, /8 月 18 日/, /8 月 17 日/])
    // V8 将时间放在左侧，并把事件、摘要和回填标记紧凑地放在右侧。
    const clock = await row.locator('.ev-spine-time').boundingBox()
    const title = await row.locator('.ev-spine-title').boundingBox()
    const tag = await row.getByText('回填', { exact: true }).boundingBox()
    if (!clock || !title || !tag) throw new Error('expected timeline row boxes')
    expect(clock.x + clock.width).toBeLessThanOrEqual(title.x)
    expect(clock.y).toBeGreaterThanOrEqual(title.y - 8)
    expect(clock.y).toBeLessThanOrEqual(tag.y)
    expect(tag.y - title.y).toBeLessThan(50)
    await expectNoDocumentOverflow(page)
  })
}

test('evidence view keeps comparison and evidence links on the item line', async ({ api, page }) => {
  api.useProfile(activityProfile({ view: 'evidence' }))
  await page.goto('/vps/vps_001/evidence')
  const row = page.locator('.ev-card').filter({ hasText: '第三晚主机负载' })
  await expect(row.getByRole('link')).toHaveAttribute('href', '/evidence/evs_e2eview')
  await row.getByRole('button', { name: '加入比较' }).click()
  await expect(page.getByRole('region', { name: '证据比较篮' })).toContainText('已选 1 份证据')
  await expect(page.getByRole('region', { name: '证据比较篮' }).getByRole('link', { name: '比较' })).toBeVisible()
})

test('records view lists only record lifecycle items', async ({ api, page }) => {
  api.useProfile(activityProfile({ view: 'records' }))
  await page.goto('/vps/vps_001/records')
  await expect(page.getByRole('region', { name: '主体记录时间线' }).locator('.ev-spine-item')).toHaveCount(2)
  await expect(page.getByText('确认监控告警时间线')).toHaveCount(0)
  await expectNoDocumentOverflow(page)
})

test('header actions wrap left at 720px', async ({ api, page }) => {
  api.useProfile(activityProfile())
  await page.setViewportSize({ width: 720, height: 900 })
  await page.goto('/vps/vps_001/activity')
  const back = page.getByRole('navigation', { name: '主体局部导航' }).getByRole('link', { name: '概览' })
  const title = page.getByRole('banner').getByRole('heading', { level: 1 })
  const backBox = await back.boundingBox()
  const titleBox = await title.boundingBox()
  if (!backBox || !titleBox) throw new Error('expected header boxes')
  expect(backBox.x).toBeLessThan(titleBox.x)
})

test('a degraded source is announced once with its state', async ({ api, page }) => {
  api.useProfile(activityProfile({ degraded: true }))
  await page.goto('/vps/vps_001/activity')
  // 时间线已有条目时仍保留一条完整性播报，来源明细列在旁边。
  await expect(page.locator('.ev-spine-item').filter({ hasText: 'TCP 重传率升高' })).toBeVisible()
  const announcement = page.getByRole('status').filter({ hasText: '部分来源暂不可用' })
  await expect(announcement).toHaveCount(1)
  await expect(announcement).toBeVisible()
  await expect(announcement).toContainText('命令审计：过期')
})

for (const theme of THEMES) for (const target of [
  { kind: 'vps', path: '/vps/vps_001/activity', degraded: true },
  { kind: 'monitoring_instance', path: '/monitoring/mi_001/activity', degraded: false },
  { kind: 'target', path: '/targets/tg_001/activity', degraded: false },
] as const) {
  test(`${target.kind} activity has no serious or critical axe violations in ${theme.preset}-${theme.mode}`, async ({ api, page }) => {
    api.useProfile(activityProfile({ kind: target.kind, degraded: target.degraded }))
    await page.emulateMedia({ reducedMotion: 'reduce' })
    await page.addInitScript(({ preset, mode }) => {
      localStorage.setItem('houfeng.theme.preset', preset)
      localStorage.setItem('houfeng.theme.mode', mode)
    }, theme)
    await page.goto(target.path)
    await expect(page.locator('html')).toHaveClass(`theme-${theme.preset}-${theme.mode}`)
    await expect(page.locator('.ev-spine-item').first()).toBeVisible()
    await page.evaluate(() => document.fonts.ready)
    const result = await new AxeBuilder({ page }).analyze()
    const blocking = result.violations
      .filter((violation) => violation.impact === 'serious' || violation.impact === 'critical')
      .map((violation) => ({ id: violation.id, impact: violation.impact, targets: violation.nodes.map((node) => node.target) }))
    expect(blocking, JSON.stringify(blocking, null, 2)).toEqual([])
  })
}
