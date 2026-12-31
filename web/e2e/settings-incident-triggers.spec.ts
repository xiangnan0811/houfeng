import AxeBuilder from '@axe-core/playwright'

import type { SettingsRecord } from '../src/lib/types'
import { expect, test } from './fixtures'
import { apiRouteKey } from './fixtures/contracts'
import { coreRouteProfile } from './fixtures/profiles'
import { expectNoDocumentOverflow } from './support/geometry'

const SETTINGS_KEY = apiRouteKey('GET', '/api/settings')

for (const { width, mode } of [{ width: 1440, mode: 'dark' }, { width: 1024, mode: 'light' }, { width: 768, mode: 'dark' }, { width: 390, mode: 'light' }] as const) {
  test(`incident triggers stay readable without overflow at ${width}px in ${mode}`, async ({ api, page }, testInfo) => {
    api.useProfile(coreRouteProfile('/settings'))
    await page.addInitScript((value) => localStorage.setItem('houfeng.theme.mode', value), mode)
    await page.emulateMedia({ reducedMotion: 'reduce' })
    await page.setViewportSize({ width, height: 900 })
    await page.goto('/settings?tab=monitoring')

    const panel = page.getByRole('region', { name: '触发条件', exact: true })
    await expect(panel).toBeVisible()
    for (const name of ['资源压力', '探测失败', 'TLS 证书到期', '主机趋势劣化', '目标延迟趋势']) {
      await expect(panel.getByRole('region', { name })).toBeVisible()
    }
    await expect(panel.getByText(/升级和协调恢复无需先恢复默认/)).toBeVisible()
    // 单位和数值共用一个控件，窄列下默认值仍须完整可见。
    for (const input of await panel.getByRole('textbox').all()) {
      expect(await input.evaluate((element) => element.scrollWidth <= element.clientWidth), await input.getAttribute('aria-label') ?? '').toBe(true)
    }
    await expectNoDocumentOverflow(page)

    const result = await new AxeBuilder({ page }).include('#st-triggers').analyze()
    expect(result.violations.filter(({ impact }) => impact === 'serious' || impact === 'critical')).toEqual([])
    for (const name of ['资源压力', '主机趋势劣化']) {
      const group = panel.getByRole('region', { name })
      await group.evaluate((element) => element.scrollIntoView({ block: 'center', behavior: 'instant' }))
      await testInfo.attach(`incident-triggers-${width}-${mode}-${name}`, { body: await group.screenshot(), contentType: 'image/png' })
    }
  })
}

test('customizing a trigger warns before saving, sends only the edited leaves and can be reset', async ({ api, page }) => {
  const profile = coreRouteProfile('/settings')
  const settings = profile[SETTINGS_KEY]!.body as SettingsRecord
  const triggers = settings.incident_defaults.triggers!
  api.useProfile({
    ...profile,
    [apiRouteKey('PUT', '/api/settings')]: {
      status: 200,
      expectedBodyKeys: ['feishu', 'host_sample_frequency_tier', 'probe_frequency_defaults', 'incident_defaults', 'override_rules', 'retention_policy', 'ip_quality_settings'],
      body: {
        ...settings,
        settings_source: 'database',
        incident_defaults: { ...settings.incident_defaults, triggers: { ...triggers, resource: { ...triggers.resource, swap_enabled: false, swap_warning_pct: 35 } } },
      },
    },
  })
  await page.setViewportSize({ width: 1440, height: 900 })
  await page.goto('/settings?tab=monitoring')

  await page.getByLabel('Swap 关注阈值').fill('35')
  await page.keyboard.press('Shift+Tab')
  await expect(page.getByRole('switch', { name: '启用 Swap 触发条件' })).toBeFocused()
  await page.keyboard.press('Space')
  await expect(page.getByLabel('Swap 关注阈值')).toHaveValue('35')
  await expect(page.getByText(/当前填写的是自定义值/)).toBeVisible()

  const request = page.waitForRequest((candidate) => candidate.method() === 'PUT' && new URL(candidate.url()).pathname === '/api/settings')
  await page.getByRole('button', { name: '保存设置' }).click()
  const body = (await request).postDataJSON() as { incident_defaults: { triggers?: unknown } }
  expect(body.incident_defaults.triggers).toEqual({ resource: { swap_enabled: false, swap_warning_pct: 35 } })
  await expect(page.getByText('设置已保存', { exact: true })).toBeVisible()

  await page.getByRole('button', { name: '恢复默认触发条件' }).click()
  await expect(page.getByRole('switch', { name: '启用 Swap 触发条件' })).toBeFocused()
  await expect(page.getByRole('switch', { name: '启用 Swap 触发条件' })).toBeChecked()
  await expect(page.getByLabel('Swap 关注阈值')).toHaveValue('10')
  await expect(page.getByText('有未保存的修改')).toBeVisible()
})
