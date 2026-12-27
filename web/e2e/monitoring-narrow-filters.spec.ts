import { expect, test } from './fixtures'
import { coreRouteProfile } from './fixtures/profiles'
import { expectMinTouchTarget, expectNoDocumentOverflow } from './support/geometry'

for(const width of [390,1440]){
  test('monitoring keeps search and filter chips visible at '+width, async ({api,page})=>{
    api.useProfile(coreRouteProfile('/monitoring'))
    await page.setViewportSize({width,height:900})
    await page.goto('/monitoring?health=告警')
    const filters=page.locator('.fl-panel .hf-toolbar')
    const toggle=filters.getByRole('button',{name:'筛选 1'})
    await expect(toggle).toHaveAttribute('aria-expanded','false')
    await expect(filters.getByRole('searchbox',{name:'搜索监控实例'})).toBeVisible()
    await expect(filters.locator('.fl-chips')).toContainText('健康状态: 告警')
    if (width === 390) await expectMinTouchTarget(toggle, 'translateY')
    else expect((await toggle.boundingBox())!.height).toBeGreaterThanOrEqual(32)
    expect((await filters.boundingBox())!.height).toBeLessThanOrEqual(200)
    await toggle.press('Enter')
    const panel=page.getByRole('dialog',{name:'筛选监控实例'})
    await expect(panel).toBeVisible()
    await expect(toggle).toHaveAttribute('aria-expanded','true')
    const fields=panel.locator('fieldset,select')
    await expect(fields).toHaveCount(8)
    for(const control of await fields.all())await expect(control).toBeVisible()
    await expectNoDocumentOverflow(page)
    await page.keyboard.press('Escape')
    await expect(toggle).toBeFocused()
    await expect(toggle).toHaveAttribute('aria-expanded','false')
    await filters.getByRole('button',{name:'移除筛选 健康状态: 告警'}).click()
    await expect(page).not.toHaveURL(/health=/)
    await expect(filters.getByRole('button',{name:'筛选',exact:true})).toBeVisible()
  })
}
