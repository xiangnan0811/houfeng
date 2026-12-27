import AxeBuilder from '@axe-core/playwright'

import { expect, test } from './fixtures'
import { coreRouteProfile } from './fixtures/profiles'
import { expectNoDocumentOverflow } from './support/geometry'

test('theme preset cards preview each palette with its own tokens and switch the theme', async ({ api, page }) => {
  api.useProfile(coreRouteProfile('/settings'))
  await page.setViewportSize({ width: 1440, height: 900 })
  await page.goto('/settings')
  const group = page.getByRole('group', { name: '主题风格' })
  await expect(group).toBeVisible()

  // 三张预览的强调色互不相同，说明各自用自己风格的 token 渲染，而不是当前主题的颜色。
  const accents = await group.locator('.st-console__rail i:first-child').evaluateAll((lines) => lines.map((line) => getComputedStyle(line).backgroundColor))
  expect(accents).toHaveLength(3)
  expect(new Set(accents).size).toBe(3)
  await expect(group.getByRole('button', { name: '观测台' })).toContainText('仅深色')

  await expect(group.getByRole('button', { name: '候风' })).toHaveAttribute('aria-pressed', 'true')
  await group.getByRole('button', { name: '精密' }).click()
  await expect(group.getByRole('button', { name: '精密' })).toHaveAttribute('aria-pressed', 'true')
  await expect(page.locator('html')).toHaveClass(/theme-precision-dark/)

  // 切到浅色后可切换的风格改用浅色预览，仅深色的观测台仍为深色。
  await page.getByRole('group', { name: '主题明暗' }).getByRole('button', { name: '浅色' }).click()
  await expect(group.locator('.st-theme__view.theme-houfeng-light')).toHaveCount(1)
  await expect(group.locator('.st-theme__view.theme-precision-light')).toHaveCount(1)
  await expect(group.locator('.st-theme__view.theme-observatory-dark')).toHaveCount(1)
  await expect(group.getByRole('button', { name: '观测台' })).toHaveAccessibleDescription(/仅深色/)
  await expectNoDocumentOverflow(page)
})

test('asset decision auxiliary badges keep AA contrast while hovered in precision-light', async ({ api, page }) => {
  api.useProfile(coreRouteProfile('/asset-decisions'))
  await page.addInitScript(() => {
    localStorage.setItem('houfeng.theme.preset', 'precision')
    localStorage.setItem('houfeng.theme.mode', 'light')
  })
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await page.setViewportSize({ width: 1440, height: 900 })
  await page.goto('/asset-decisions')
  await page.getByRole('button', { name: '更多资产决策工具' }).click()
  const menu = page.getByRole('menu')
  for (const item of await menu.getByRole('menuitem').all()) {
    await item.hover()
    const result = await new AxeBuilder({ page }).include('[role="menu"]').withRules(['color-contrast']).analyze()
    expect(result.violations.map((violation) => violation.nodes.map((node) => node.target))).toEqual([])
  }
})

test('the quiet asset decision judgement spans the full row at tablet width', async ({ api, page }) => {
  api.useProfile(coreRouteProfile('/asset-decisions'))
  await page.setViewportSize({ width: 768, height: 900 })
  await page.goto('/asset-decisions')
  const summary = page.getByLabel('资产组合决策当前判断')
  await expect(summary.getByText('当前视图暂无组合决策')).toBeVisible()
  await expect(summary.getByRole('button')).toHaveCount(0)
  const summaryBox = await summary.boundingBox()
  expect(summaryBox!.width).toBeGreaterThan(768 * 0.8)
  await expectNoDocumentOverflow(page)
})

test('asset decisions stay quiet without work and render auxiliary entries as one segmented track', async ({ api, page }) => {
  api.useProfile(coreRouteProfile('/asset-decisions'))
  await page.setViewportSize({ width: 1440, height: 900 })
  await page.goto('/asset-decisions')
  const summary = page.getByLabel('资产组合决策当前判断')
  await expect(summary.getByText('当前视图暂无组合决策')).toBeVisible()
  await expect(summary.getByRole('button')).toHaveCount(0)

  await page.getByRole('button', { name: '更多资产决策工具' }).click()
  const menu = page.getByRole('menu')
  for (const label of ['自定义组合', '场景模板', '续费窗口明细', '逐台处理队列']) {
    await expect(menu.getByRole('menuitem', { name: new RegExp(label) })).toBeVisible()
  }
  await menu.getByRole('menuitem', { name: /逐台处理队列/ }).click()
  const drawer = page.getByRole('dialog', { name: '逐台处理队列' })
  await expect(drawer).toBeVisible()
  await expect(drawer.getByRole('heading', { name: '逐台处理', exact: true })).toBeVisible()
  await expectNoDocumentOverflow(page)
})
