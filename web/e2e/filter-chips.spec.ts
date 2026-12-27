import { coreRouteProfile, recordSearchProfile, subjectActivityProfile } from './fixtures/profiles'
import { expect, test } from './fixtures'
import { expectNoDocumentOverflow } from './support/geometry'

function chipStyle(element: Element) {
  const style = getComputedStyle(element)
  return {
    direction: style.flexDirection,
    border: style.borderTopColor,
    background: style.backgroundColor,
  }
}

test('Monitoring keeps applied filters visible and restores focus from the condition drawer', async ({ api, page }) => {
  api.useProfile(coreRouteProfile('/monitoring'))
  await page.emulateMedia({reducedMotion:'reduce'})
  await page.goto('/monitoring?health=告警&q=tokyo')
  const trigger=page.getByRole('button',{name:'筛选 1',exact:true})
  await expect(trigger).toHaveClass(/fl-on/)
  await expect(page.locator('.fl-chips')).toContainText('健康状态: 告警')
  await expect(page.getByRole('searchbox').first()).toHaveValue('tokyo')
  await trigger.click()
  const sheet=page.getByRole('dialog',{name:'筛选监控实例'})
  const health=sheet.getByRole('button',{name:'告警',exact:true})
  await expect(health).toHaveAttribute('aria-pressed','true')
  await expect(sheet.locator('select,fieldset')).toHaveCount(8)
  const inactive=sheet.getByRole('button',{name:'正常',exact:true})
  expect((await inactive.evaluate(chipStyle)).background).not.toBe((await health.evaluate(chipStyle)).background)
  await inactive.focus()
  await page.keyboard.press('Enter')
  await expect(inactive).toHaveAttribute('aria-pressed','true')
  await page.keyboard.press('Escape')
  await expect(trigger).toBeFocused()
  await expect(page.locator('.fl-chips')).toContainText('正常')
  await expectNoDocumentOverflow(page)
})

test('Event summary stays on the tool row and the drawer displays complete labelled controls', async ({api,page})=>{
  api.useProfile(coreRouteProfile('/events'))
  await page.goto('/events')
  const bar=page.locator('.ev-panel .filter-select').first()
  await expect(bar).toBeVisible()
  await page.getByRole('button',{name:'筛选',exact:true}).click()
  const drawer=page.getByRole('dialog',{name:'事件高级筛选'})
  await expect(drawer.getByLabel('事件时间范围')).toBeVisible()
  await expect(drawer.getByLabel('严重度')).toBeVisible()
  await expectNoDocumentOverflow(page)
})

test('Record and activity filters expose the active selection and support the keyboard', async ({api,page})=>{
  const profile=recordSearchProfile()
  api.useProfile({...profile,'GET /api/records/search?lifecycle=active&lifecycle=archived&type=troubleshooting':profile['GET /api/records/search?lifecycle=active&lifecycle=archived']!})
  await page.goto('/records')
  const recordRow=page.getByRole('search',{name:'筛选运维记录'})
  const chips=recordRow.locator('.filter-multiselect')
  await expect(chips).toHaveCount(2)
  expect(new Set(await chips.evaluateAll(rows=>rows.map(r=>r.getBoundingClientRect().top))).size).toBe(1)
  const type=recordRow.getByRole('button',{name:/类型 全部/})
  await type.press('ArrowDown')
  const group=page.getByRole('group',{name:'类型'})
  await expect(group).toBeVisible()
  const field=group.getByRole('checkbox',{name:'排障'})
  await field.check()
  await field.press('Escape')
  await expect(recordRow.getByRole('button',{name:/类型 已选 1/})).toBeFocused()
  await expect(chips.first()).toHaveClass(/is-filtered/)
  await expectNoDocumentOverflow(page)
  api.useProfile(subjectActivityProfile({}))
  await page.goto('/vps/vps_001/activity')
  const activityChips = page.locator('.subject-activity-filters > .filter-select')
  await expect(activityChips).toHaveCount(3)
  const activityTops = await activityChips.evaluateAll((elements) => elements.map((element) => Math.round(element.getBoundingClientRect().top)))
  expect(new Set(activityTops).size).toBe(1)
  expect(await activityChips.first().evaluate(chipStyle).then((style) => style.direction)).toBe('row')
  await expectNoDocumentOverflow(page)

  // 窄屏不再强制纵向：胶囊按共享规则换行，全部可见且不产生横向溢出。
  await page.setViewportSize({ width: 390, height: 900 })
  for (const chip of await activityChips.all()) await expect(chip).toBeVisible()
  const overflow = await page.locator('.subject-activity-filters').evaluate((element) => element.scrollWidth - element.clientWidth)
  expect(overflow).toBeLessThanOrEqual(1)
  await expectNoDocumentOverflow(page)
})
