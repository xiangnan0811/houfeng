import AxeBuilder from '@axe-core/playwright'
import type { Locator, Page } from '@playwright/test'

import { vpsAssetFixture } from '../src/pages/dashboard/dashboardTestFixtures'
import { expect, test } from './fixtures'
import { apiRouteKey } from './fixtures/contracts'
import { recordSearchProfile } from './fixtures/profiles'
import {
  expectLocatorNotClipped,
  expectNoDocumentOverflow,
} from './support/geometry'

function importSearchProfile() {
  return {
    ...recordSearchProfile(),
    [apiRouteKey('GET', '/api/vps')]: {
      status: 200,
      body: [vpsAssetFixture({ display_name: '东京边缘' })],
    },
  }
}

const VIEWPORTS = [
  { name: 'desktop', width: 1440, height: 1000 },
  { name: 'mobile', width: 390, height: 900 },
] as const

async function expectNoBlockingAxe(page: Page): Promise<void> {
  await page.evaluate(() => document.fonts.ready)
  const result = await new AxeBuilder({ page }).analyze()
  const blocking = result.violations
    .filter((violation) => violation.impact === 'serious' || violation.impact === 'critical')
    .map((violation) => ({
      id: violation.id,
      impact: violation.impact,
      targets: violation.nodes.map((node) => node.target),
    }))
  expect(blocking).toEqual([])
}

async function expectOperableControl(locator: Locator, viewportWidth: number): Promise<void> {
  await locator.scrollIntoViewIfNeeded()
  await expectLocatorNotClipped(locator)
  if (viewportWidth === 390) {
    const box = await locator.boundingBox()
    expect(box).not.toBeNull()
    expect.soft(box!.width, `${await locator.getAttribute('aria-label') ?? await locator.textContent()} width`).toBeGreaterThanOrEqual(44)
    expect.soft(box!.height, `${await locator.getAttribute('aria-label') ?? await locator.textContent()} height`).toBeGreaterThanOrEqual(44)
  }
}

for (const viewport of VIEWPORTS) {
  test(`record search import and export stay operable at ${viewport.width}x${viewport.height}`, async ({ api, page }) => {
    api.useProfile(importSearchProfile())
    await page.setViewportSize({ width: viewport.width, height: viewport.height })
    await page.emulateMedia({ reducedMotion: 'reduce' })
    await page.goto('/records')

    await expect(page.getByRole('heading', { name: '运维记录' })).toBeVisible()
    await expect(page.getByRole('dialog', { name: '导入记录' })).toHaveCount(0)
    await expect(page.getByRole('region', { name: '记录导入' })).toHaveCount(0)
    await expect(page.getByRole('region', { name: '记录导出' })).toHaveCount(0)

    const importButton = page.getByRole('button', { name: '导入', exact: true })
    await importButton.scrollIntoViewIfNeeded()
    await expectLocatorNotClipped(importButton)
    await importButton.focus()
    await expect(importButton).toBeFocused()
    await page.keyboard.press('Enter')

    const importDialog = page.getByRole('dialog', { name: '导入记录' })
    await expect(importDialog).toBeVisible()
    const importPanel = importDialog.getByRole('region', { name: '记录导入' })
    await expect(importPanel).toBeVisible()

    const dryRun = importPanel.getByRole('button', { name: '预检导入', exact: true })
    const apply = importPanel.getByRole('button', { name: '确认应用' })
    const kind = importPanel.getByLabel('主体类型')
    await expect(importPanel.getByText('归档内所有记录将关联此主体。')).toBeVisible()
    await expect(kind).toHaveValue('')
    await expect(dryRun).toBeVisible()
    await expect(dryRun).toBeDisabled()
    await expect(apply).toHaveCount(0)

    await importPanel.getByLabel('归档文件').setInputFiles({
      name: 'archive.zip',
      mimeType: 'application/zip',
      buffer: Buffer.from('PK'),
    })
    await expect(dryRun).toBeDisabled()
    await kind.selectOption('vps')
    const subject = importPanel.getByLabel('目标主体')
    await expect(subject).toBeVisible()
    await expect(subject).toHaveValue('')
    await expect(dryRun).toBeDisabled()
    await subject.selectOption({ label: '东京边缘' })
    await expect(importPanel.getByText('vps_001')).toBeVisible()
    await expect(dryRun).toBeEnabled()
    await expect(apply).toHaveCount(0)
    await expectOperableControl(kind, viewport.width)
    await expectOperableControl(subject, viewport.width)
    await expectOperableControl(dryRun, viewport.width)
    await expectNoDocumentOverflow(page)

    await page.keyboard.press('Escape')
    await expect(importDialog).toHaveCount(0)
    await expect(importButton).toBeFocused()

    const exportToggle = page.getByRole('article', { name: '预览 第三晚 TCP 观测' }).getByRole('button', { name: '导出', exact: true })
    await exportToggle.scrollIntoViewIfNeeded()
    await expectLocatorNotClipped(exportToggle)
    await exportToggle.focus()
    await expect(exportToggle).toBeFocused()
    await page.keyboard.press('Enter')

    const exportPanel = page.getByRole('dialog', { name: '导出记录' }).getByRole('region', { name: '记录导出' })
    await expect(exportPanel).toBeVisible()
    await expect(exportPanel.getByText('第三晚 TCP 观测')).toBeVisible()

    const preview = exportPanel.getByRole('button', { name: '预览导出' })
    const download = exportPanel.getByRole('button', { name: '下载' })
    await expect(download).toHaveCount(0)
    await expectOperableControl(preview, viewport.width)
    await preview.focus()
    await page.keyboard.press('Enter')
    await expect(download).toBeEnabled()
    expect(api.requestCount('POST', '/api/record-export-previews')).toBe(1)
    await expectOperableControl(download, viewport.width)
    await expectNoDocumentOverflow(page)
  })
}

test('record search import and export have no serious or critical accessibility violations at 390px', async ({ api, page }) => {
  api.useProfile(importSearchProfile())
  await page.setViewportSize({ width: 390, height: 900 })
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await page.goto('/records')
  await expect(page.getByRole('heading', { name: '运维记录' })).toBeVisible()

  const exportToggle = page.getByRole('article', { name: '预览 第三晚 TCP 观测' }).getByRole('button', { name: '导出', exact: true })
  await exportToggle.click()
  const exportDialog = page.getByRole('dialog', { name: '导出记录' })
  await expect(exportDialog.getByRole('region', { name: '记录导出' })).toBeVisible()
  await expectNoBlockingAxe(page)
  await page.keyboard.press('Escape')
  await expect(exportDialog).toHaveCount(0)

  await page.getByRole('button', { name: '导入', exact: true }).click()
  const importDialog = page.getByRole('dialog', { name: '导入记录' })
  await expect(importDialog).toBeVisible()
  await expect(importDialog.getByRole('region', { name: '记录导入' })).toBeVisible()
  await expect(importDialog.getByRole('button', { name: '预检导入', exact: true })).toBeVisible()
  await expect(importDialog.getByText('归档内所有记录将关联此主体。')).toBeVisible()

  await expectNoBlockingAxe(page)
})
