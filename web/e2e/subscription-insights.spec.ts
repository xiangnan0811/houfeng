import AxeBuilder from '@axe-core/playwright'
import type { Locator, Page } from '@playwright/test'

import type { SubscriptionOverview } from '../src/lib/types'
import { expect, test } from './fixtures'
import { apiRouteKey } from './fixtures/contracts'
import { insightCalendarDate, SUBSCRIPTION_INSIGHTS_NOW, subscriptionInsightsProfile } from './fixtures/profiles'

const WIDTHS = [1440, 1024, 390] as const
const THEMES = [
  { preset: 'houfeng', mode: 'dark' },
  { preset: 'houfeng', mode: 'light' },
  { preset: 'precision', mode: 'dark' },
  { preset: 'precision', mode: 'light' },
  { preset: 'observatory', mode: 'dark' },
] as const

async function openInsights(page: Page) {
  await page.clock.setFixedTime(SUBSCRIPTION_INSIGHTS_NOW)
  await page.goto('/subscriptions?view=insights')
  const insights = page.getByRole('region', { name: '订阅成本洞察' })
  await expect(insights.getByRole('region', { name: '续费队列' })).toBeVisible()
  await page.evaluate(() => document.fonts.ready)
  return insights
}

async function expectRowsReadable(rows: Locator, count: number) {
  await expect(rows).toHaveCount(count)
  for (let index = 0; index < count; index += 1) {
    const row = rows.nth(index)
    await row.scrollIntoViewIfNeeded()
    await expect(row).toBeInViewport({ ratio: 1 })
    const clipped = await row.locator('strong, small, time, .hf-state, .sub-amount').evaluateAll((elements) => elements
      .filter((element) => {
        const box = element.getBoundingClientRect()
        return box.width === 0 || box.height === 0 || element.scrollWidth > element.clientWidth + 1 || element.scrollHeight > element.clientHeight + 1
      })
      .map((element) => element.textContent))
    expect(clipped).toEqual([])
  }
}

for (const width of WIDTHS) {
  test(`subscription insights show every row without clipping at ${width}px`, async ({ api, page }) => {
    api.useProfile(subscriptionInsightsProfile())
    await page.setViewportSize({ width, height: 900 })
    const insights = await openInsights(page)
    await expect(insights).not.toContainText('切换月份')
    await expect(insights).not.toContainText('归档不代表服务商已停止扣费')
    const chart = insights.getByRole('region', { name: /月度成本与预算图表，使用左右箭头键切换月份/ })
    await expect(chart).toBeVisible()
    await expect(insights.getByText('月成本', { exact: false }).first()).toBeVisible()
    await expect(insights.getByText('月预算', { exact: false }).first()).toBeVisible()

    const composition = insights.getByRole('region', { name: '成本构成' })
    const ranking = composition.getByRole('list', { name: '成本构成明细' })
    const rankingRows = ranking.getByRole('listitem')
    await expectRowsReadable(rankingRows, 5)
    await expect(composition.getByRole('img', { name: '月成本构成，总计 CNY 321.00' })).toBeVisible()
    await expect(rankingRows.first()).toContainText('CNY 128.00')
    await expect(rankingRows.first()).toContainText('39.9%')

    const queue = insights.getByRole('region', { name: '续费队列' })
    const rows = queue.getByRole('list', { name: '续费项目' }).getByRole('listitem')
    await expectRowsReadable(rows, 4)
    const first = rows.first().getByRole('button')
    await expect(first.locator('time')).toHaveAttribute('datetime', insightCalendarDate(4))
    await expect(first).toContainText('4 天后')
    await expect(first).toHaveAttribute('data-tone', 'alert')
    await expect(first.locator('.hf-state')).toHaveText('待决定')
    await expect(rows.nth(1)).toContainText('汇率过期')
    await expect(rows.nth(2).locator('.hf-state')).toHaveText('决定不续费')
    await expect(rows.nth(3).getByRole('button')).toHaveAttribute('data-tone', 'maintenance')

    const short = rows.nth(3)
    const when = await short.locator('.sub-queue__when').boundingBox()
    const name = await short.locator('.sub-queue__name').boundingBox()
    if (width >= 1024) expect(Math.abs(when!.y - name!.y)).toBeLessThanOrEqual(4)
    else expect(name!.y).toBeGreaterThan(when!.y + when!.height - 2)

    const archived = insights.getByRole('region', { name: '已归档资产潜在扣费' })
    await expect(archived).toContainText('不计入当前成本')
    await expect(archived.getByRole('link', { name: '核对扣费' })).toHaveAttribute('href', '/archive/vps_009')
    expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBeLessThanOrEqual(0)
  })
}

test('subscription insights ranking keeps one row per subscription and renewal rows open details', async ({ api, page }) => {
  api.useProfile(subscriptionInsightsProfile())
  await page.setViewportSize({ width: 1440, height: 900 })
  const insights = await openInsights(page)
  const chart = insights.getByRole('region', { name: /月度成本与预算图表/ })
  await chart.focus()
  const current = await chart.getAttribute('aria-label')
  await page.keyboard.press('ArrowLeft')
  await expect(chart).not.toHaveAttribute('aria-label', current!)
  await page.keyboard.press('End')
  await expect(chart).toHaveAttribute('aria-label', current!)
  const ranking = insights.getByRole('list', { name: '成本构成明细' })
  await expect(ranking.getByRole('button')).toHaveCount(5)
  await expect(ranking.getByRole('button').first()).toContainText('CNY 128.00')
  await expect(ranking.getByRole('button').first()).toContainText('39.9%')
  const dimensions = insights.getByRole('group', { name: '构成维度' })
  await dimensions.getByRole('button', { name: '服务商' }).click()
  await expect(dimensions.getByRole('button', { name: '服务商' })).toHaveAttribute('aria-pressed', 'true')
  await expect(ranking.getByRole('listitem')).toHaveCount(4)
  await dimensions.getByRole('button', { name: '订阅', exact: true }).click()
  await expect(ranking.getByRole('button')).toHaveCount(5)

  const firstRenewal = insights.getByRole('list', { name: '续费项目' }).getByRole('button').first()
  await firstRenewal.focus()
  await page.keyboard.press('Enter')
  await expect(page).toHaveURL(/view=details/)
  await expect(page).toHaveURL(/vps_id=vps_003/)
})

for (const width of [1440, 390]) {
  test(`long renewal and cost lists remain completely readable at ${width}px`, async ({ api, page }) => {
    const profile = subscriptionInsightsProfile()
    const key = apiRouteKey('GET', '/api/subscriptions/overview')
    const response = profile[key]!
    const original = response.body as SubscriptionOverview
    const renewals = Array.from({ length: 12 }, (_, index) => ({
      ...original.upcoming_renewals[0]!,
      subscription_id: `sub_long_${index}`,
      vps_id: `vps_long_${index}`,
      display_name: `很长的订阅名称 ${index} 带有备份与监控服务`,
      vps_display_name: `很长的资产名称 ${index}`,
    }))
    const costs = Array.from({ length: 15 }, (_, index) => ({
      ...original.vps_costs[0]!,
      subscription_id: `sub_cost_${index}`,
      vps_id: `vps_cost_${index}`,
      display_name: `很长的成本订阅名称 ${index} 带有备份与监控服务`,
    }))
    api.useProfile({ ...profile, [key]: { ...response, body: { ...original, active_subscription_count: 15, upcoming_renewals: renewals, vps_costs: costs } } })
    await page.setViewportSize({ width, height: 900 })
    const insights = await openInsights(page)
    const queue = insights.getByRole('list', { name: '续费项目' })
    const costsList = insights.getByRole('list', { name: '成本构成明细' })
    await expectRowsReadable(queue.getByRole('listitem'), 12)
    await expectRowsReadable(costsList.getByRole('listitem'), 15)
    await expect(queue.getByRole('button').last()).toContainText('很长的资产名称 11')
    await expect(costsList.getByRole('button').last()).toContainText('很长的成本订阅名称 14')
    for (const list of [queue, costsList]) {
      await list.focus()
      await expect(list).toBeFocused()
      await list.press('Home')
      await expect.poll(() => list.evaluate(element => element.scrollTop)).toBe(0)
      await list.press('End')
      await expect.poll(() => list.evaluate(element => element.scrollTop)).toBeGreaterThan(0)
      await expect(list.getByRole('listitem').last()).toBeInViewport({ ratio: 1 })
    }
    expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBeLessThanOrEqual(0)
  })
}

for (const theme of THEMES) {
  test(`subscription insights have no serious or critical axe violations in ${theme.preset}-${theme.mode}`, async ({ api, page }) => {
    api.useProfile(subscriptionInsightsProfile())
    await page.emulateMedia({ reducedMotion: 'reduce' })
    await page.addInitScript(({ preset, mode }) => {
      localStorage.setItem('houfeng.theme.preset', preset)
      localStorage.setItem('houfeng.theme.mode', mode)
    }, theme)
    await page.setViewportSize({ width: 1440, height: 900 })
    await openInsights(page)
    await expect(page.locator('html')).toHaveClass(`theme-${theme.preset}-${theme.mode}`)
    const result = await new AxeBuilder({ page }).analyze()
    const blocking = result.violations
      .filter((violation) => violation.impact === 'serious' || violation.impact === 'critical')
      .map((violation) => ({ id: violation.id, impact: violation.impact, targets: violation.nodes.map((node) => node.target) }))
    expect(blocking, JSON.stringify(blocking, null, 2)).toEqual([])
  })
}
