import { settingsSubscriptionsProfile } from './fixtures/settingsProfiles'
import AxeBuilder from '@axe-core/playwright'
import type { AssetDecisionScenarioTemplateDetail } from '../src/lib/types'

import { expect, test } from './fixtures'
import {
  comparisonWorkbenchHref,
  comparisonWorkbenchProfile,
  coreRouteProfile,
  dashboardProfile,
  subjectActivityProfile,
  vpsOverviewPartialFixture,
  vpsOverviewProfile,
} from './fixtures/profiles'
import { apiRouteKey } from './fixtures/contracts'
import { expectNoDocumentOverflow } from './support/geometry'

const AXE_SURFACES = [
  { name: 'AppShell and Dashboard', path: '/', heading: /^工作台$/ },
  { name: 'Settings', path: '/settings', heading: /^系统设置$/ },
  { name: 'VPS', path: '/vps', heading: /^VPS 资产$/ },
  { name: 'Asset Decisions', path: '/asset-decisions', heading: /^资产决策$/ },
  { name: 'Command Audit', path: '/command-audit', heading: /^命令审计$/ },
  { name: 'Record Inbox', path: '/record-inbox', heading: /^运维记录 · 协作通知$/ },
] as const

// 每个运行时主题类都要过同一套对比度门禁（观测台浅色回退候风浅色，已被覆盖）。
const AXE_THEMES = [
  { preset: 'houfeng', mode: 'dark' },
  { preset: 'houfeng', mode: 'light' },
  { preset: 'precision', mode: 'dark' },
  { preset: 'precision', mode: 'light' },
  { preset: 'observatory', mode: 'dark' },
] as const

for (const theme of AXE_THEMES) for (const surface of AXE_SURFACES) {
  test(`${surface.name} has no serious or critical axe violations in ${theme.preset}-${theme.mode}`, async ({ api, page }) => {
    api.useProfile(coreRouteProfile(surface.path))
    await page.emulateMedia({ reducedMotion: 'reduce' })
    await page.addInitScript(({ preset, mode }) => {
      localStorage.setItem('houfeng.theme.preset', preset)
      localStorage.setItem('houfeng.theme.mode', mode)
    }, theme)
    await page.goto(surface.path)
    await expect(page.locator('html')).toHaveClass(`theme-${theme.preset}-${theme.mode}`)
    await expect(page.getByRole('heading', { name: surface.heading })).toBeVisible()
    await page.evaluate(() => document.fonts.ready)

    const result = await new AxeBuilder({ page }).analyze()
    const blocking = result.violations
      .filter((violation) => violation.impact === 'serious' || violation.impact === 'critical')
      .map((violation) => ({
        id: violation.id,
        impact: violation.impact,
        description: violation.description,
        targets: violation.nodes.map((node) => node.target),
      }))

    expect(blocking, JSON.stringify(blocking, null, 2)).toEqual([])
  })
}

for (const theme of AXE_THEMES) {
  test(`primary and danger buttons keep AA contrast at rest and on hover in ${theme.preset}-${theme.mode}`, async ({ api, page }) => {
    api.useProfile(coreRouteProfile('/settings'))
    await page.emulateMedia({ reducedMotion: 'reduce' })
    await page.addInitScript(({ preset, mode }) => {
      localStorage.setItem('houfeng.theme.preset', preset)
      localStorage.setItem('houfeng.theme.mode', mode)
    }, theme)
    await page.goto('/settings')
    await expect(page.locator('html')).toHaveClass(`theme-${theme.preset}-${theme.mode}`)
    await expect(page.getByRole('heading', { name: /^系统设置$/ })).toBeVisible()
    await page.evaluate(() => document.fonts.ready)

    // 侧栏头像同样是强调色底 + var(--bg) 字，直接检查真实元素的静止与悬停态。
    const avatar = page.locator('.hf-tools .user-avatar')
    for (const state of ['rest', 'hover'] as const) {
      if (state === 'hover') await avatar.hover()
      else await page.mouse.move(0, 0)
      const result = await new AxeBuilder({ page }).include('.hf-tools .user-avatar').withRules(['color-contrast']).analyze()
      expect(result.violations.map((violation) => violation.id), `avatar ${state}`).toEqual([])
      expect(result.passes.map((rule) => rule.id), `avatar ${state}`).toContain('color-contrast')
    }

    // 危险按钮只出现在少数详情流程里，这里在真实页面面板上挂载共享按钮类，直接验证主题令牌组合。
    await page.locator('main#main-content').evaluate((main) => {
      const probe = document.createElement('div')
      probe.className = 'card'
      probe.dataset.contrastProbe = 'true'
      for (const variant of ['primary', 'danger']) {
        const button = document.createElement('button')
        button.type = 'button'
        button.className = `btn md ${variant}`
        button.dataset.variant = variant
        button.textContent = variant === 'primary' ? '保存设置' : '删除目标'
        probe.append(button)
      }
      main.prepend(probe)
    })

    for (const variant of ['primary', 'danger'] as const) {
      const button = page.locator(`[data-contrast-probe] [data-variant="${variant}"]`)
      for (const state of ['rest', 'hover'] as const) {
        if (state === 'hover') await button.hover()
        else await page.mouse.move(0, 0)
        const result = await new AxeBuilder({ page })
          .include(`[data-contrast-probe] [data-variant="${variant}"]`)
          .withRules(['color-contrast'])
          .analyze()
        expect(result.violations.map((violation) => violation.id), `${variant} ${state}`).toEqual([])
        expect(result.passes.map((rule) => rule.id), `${variant} ${state}`).toContain('color-contrast')
      }
    }
  })
}

test('VPS partial freshness has no blocking axe violations and exposes keyboard retry', async ({ api, page }) => {
  api.useProfile(vpsOverviewProfile({ overview: vpsOverviewPartialFixture() }))
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await page.goto('/vps/vps_001')
  await expect(page.getByRole('heading', { name: 'Tokyo Edge' })).toBeVisible()

  const retry = page.getByRole('button', { name: '刷新 概览 IP 质量' })

  await retry.focus()
  await expect(retry).toBeFocused()
  const result = await new AxeBuilder({ page }).analyze()
  const blocking = result.violations
    .filter((violation) => violation.impact === 'serious' || violation.impact === 'critical')
    .map((violation) => ({ id: violation.id, targets: violation.nodes.map((node) => node.target) }))
  expect(blocking, JSON.stringify(blocking, null, 2)).toEqual([])
})

test('Command Audit keeps output metadata-only and owns narrow-screen list navigation and dialog focus', async ({
  api,
  page,
}) => {
  api.useProfile(coreRouteProfile('/command-audit'))
  await page.setViewportSize({ width: 390, height: 900 })
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await page.goto('/command-audit')

  await expect(page.getByRole('heading', { name: '命令审计', exact: true })).toBeVisible()
  const results = page.getByRole('listbox', { name: /命令审计记录列表/ })
  await expect(results).toBeVisible()
  const command = results.getByRole('option').first()
  await command.focus()
  await expect(command).toBeFocused()
  await page.keyboard.press('Enter')
  await expect(command).toHaveAttribute('aria-selected', 'true')
  await expect(page.getByRole('region', { name: '执行阶段脊线' })).toBeVisible()
  await expectNoDocumentOverflow(page)
  for (const forbidden of [
    'COMMAND_AUDIT_STDOUT_SHOULD_NOT_RENDER',
    'COMMAND_AUDIT_STDERR_SHOULD_NOT_RENDER',
    'COMMAND_AUDIT_DETAILS_SHOULD_NOT_RENDER',
    'COMMAND_AUDIT_EVENT_OUTPUT_SHOULD_NOT_RENDER',
    'COMMAND_AUDIT_EVENT_DETAILS_SHOULD_NOT_RENDER',
  ]) {
    await expect(page.getByText(forbidden, { exact: true })).toHaveCount(0)
  }

  const advanced = page.getByRole('button', { name: '筛选', exact:true })
  await advanced.focus()
  await advanced.click()
  const dialog = page.getByRole('dialog', { name: '命令审计高级筛选' })
  await expect(dialog).toBeVisible()
  const close = dialog.getByRole('button', { name: '关闭' })
  await expect(close).toBeFocused()
  const apply = dialog.getByRole('button', { name: '应用筛选' })
  await apply.focus()
  await page.keyboard.press('Tab')
  await expect(close).toBeFocused()
  await page.keyboard.press('Escape')
  await expect(dialog).toHaveCount(0)
  await expect(advanced).toBeFocused()
})

test('skip link moves real keyboard focus to the main landmark', async ({ api, page }) => {
  api.useProfile(dashboardProfile())
  await page.goto('/')
  await expect(page.getByRole('heading', { name: '工作台', exact: true })).toBeVisible()

  await page.keyboard.press('Tab')
  const skipLink = page.getByRole('link', { name: '跳到主内容' })
  await expect(skipLink).toBeFocused()
  await page.keyboard.press('Enter')

  await expect(page.locator('main#main-content')).toBeFocused()
})

test('Settings tabs keep one tab stop and move focus only after the panel commits', async ({
  api,
  page,
}) => {
  api.useProfile({...coreRouteProfile('/settings'),...settingsSubscriptionsProfile()})
  await page.goto('/settings')

  const tablist = page.getByRole('tablist', { name: '系统设置分区' })
  const appearance = tablist.getByRole('tab', { name: '外观' })
  const notification = tablist.getByRole('tab', { name: '通知' })
  const advanced = tablist.getByRole('tab', { name: '订阅' })
  await expect(appearance).toHaveAttribute('tabindex', '0')
  await expect(tablist.getByRole('tab', { selected: false })).toHaveCount(4)

  await appearance.focus()
  await page.keyboard.press('ArrowRight')
  await expect(notification).toBeFocused()
  await expect(notification).toHaveAttribute('aria-selected', 'true')
  await expect(appearance).toHaveAttribute('tabindex', '-1')

  const panelID = await notification.getAttribute('aria-controls')
  if (!panelID) throw new Error('selected Settings tab must own a tabpanel id')
  const panel = page.locator(`#${panelID}`)
  await expect(panel).toHaveAttribute('role', 'tabpanel')
  await expect(panel).toHaveAttribute('aria-labelledby', await notification.getAttribute('id') ?? '')

  await page.keyboard.press('End')
  await expect(advanced).toBeFocused()
  await expect(advanced).toHaveAttribute('aria-selected', 'true')
  await page.keyboard.press('Home')
  await expect(appearance).toBeFocused()
  await page.keyboard.press('ArrowLeft')
  await expect(advanced).toBeFocused()
})

test('user menu supports arrow navigation, Escape restore, and native Tab exit', async ({
  api,
  page,
}) => {
  api.useProfile(dashboardProfile())
  await page.goto('/')

  const trigger = page.getByRole('button', { name: 'e2e-admin 用户菜单' })
  await trigger.focus()
  await page.keyboard.press('ArrowDown')
  const menu = page.getByRole('menu')
  const changePassword = menu.getByRole('menuitem', { name: '修改密码' })
  const logout = menu.getByRole('menuitem', { name: '退出登录' })
  await expect(changePassword).toBeFocused()

  await page.keyboard.press('ArrowDown')
  await expect(logout).toBeFocused()
  await page.keyboard.press('Escape')
  await expect(menu).toHaveCount(0)
  await expect(trigger).toBeFocused()

  await page.keyboard.press('ArrowDown')
  await expect(changePassword).toBeFocused()
  await page.keyboard.press('Tab')
  await expect(menu).toHaveCount(0)
  await expect(trigger).not.toBeFocused()
  await expect(page.locator('body')).not.toBeFocused()
})

test('sidebar account menu supports arrow navigation, Escape restore, and native Tab exit', async ({
  api,
  page,
}) => {
  api.useProfile(dashboardProfile())
  await page.goto('/')

  const trigger = page.locator('.hf-tools').getByRole('button', { name: 'e2e-admin 用户菜单', exact: true })
  await expect(trigger).toHaveAttribute('aria-expanded', 'false')
  await trigger.focus()
  await page.keyboard.press('ArrowDown')
  const menu = page.getByRole('menu', { name: 'e2e-admin 用户菜单', exact: true })
  const changePassword = menu.getByRole('menuitem', { name: '修改密码', exact: true })
  const logout = menu.getByRole('menuitem', { name: '退出登录', exact: true })
  await expect(trigger).toHaveAttribute('aria-expanded', 'true')
  await expect(changePassword).toBeFocused()

  await page.keyboard.press('ArrowDown')
  await expect(logout).toBeFocused()
  await page.keyboard.press('Escape')
  await expect(menu).toHaveCount(0)
  await expect(trigger).toBeFocused()

  await page.keyboard.press('ArrowUp')
  await expect(logout).toBeFocused()
  await page.keyboard.press('Tab')
  await expect(menu).toHaveCount(0)
  await expect(trigger).toHaveAttribute('aria-expanded', 'false')
  await expect(trigger).not.toBeFocused()
  await expect(page.locator('body')).not.toBeFocused()
  expect(await page.evaluate(() => Boolean(document.activeElement?.closest('.user-chip')))).toBe(false)
})

test('global search quick navigation hands focus back to the field on Escape and the shortcut', async ({
  api,
  page,
}) => {
  api.useProfile(dashboardProfile())
  await page.goto('/')

  const input = page.getByRole('button', { name: '全局搜索', exact: true })
  const panel = page.getByRole('dialog', { name: '搜索面板', exact: true })
  const quickNav = panel.getByRole('navigation', { name: '快捷导航', exact: true })
  await input.click()
  await expect(quickNav).toBeVisible()

  // 原生 Tab 进入快捷导航，Escape 关闭面板后焦点回到搜索框，而不是落到 body。
  await page.keyboard.press('Tab')
  await expect(quickNav.getByRole('link', { name: '工作台', exact: true })).toBeFocused()
  await page.keyboard.press('Tab')
  await expect(quickNav.getByRole('link', { name: '监控', exact: true })).toBeFocused()
  await page.keyboard.press('Escape')
  await expect(panel).toHaveCount(0)
  await expect(input).toBeFocused()
  await expect(page).toHaveURL((url) => url.pathname === '/')

  // 快捷键从快捷导航内关闭面板，同样把焦点交回搜索框。
  await page.keyboard.press('ArrowDown')
  await expect(quickNav).toBeVisible()
  await page.keyboard.press('Tab')
  await expect(quickNav.getByRole('link', { name: '工作台', exact: true })).toBeFocused()
  await page.keyboard.press('Control+k')
  await expect(panel).toHaveCount(0)
  await expect(input).toBeFocused()
  await expect(page).toHaveURL((url) => url.pathname === '/')
})

const CUSTOM_TEMPLATE = {
  template_id: 'adt_e2e_primary_standby',
  builtin: false,
  status: 'active',
  scenario: 'primary_standby',
  title: 'E2E 主备模板',
  goal: '验证嵌套弹层焦点合同',
  note: '只用于浏览器 fixture',
  member_count: 0,
  created_at: '2026-07-10T06:00:00Z',
  updated_at: '2026-07-10T06:00:00Z',
  archived_at: null,
  members: [],
} satisfies AssetDecisionScenarioTemplateDetail

test('nested Modal closes one layer per Escape and preserves focus and body lock', async ({
  api,
  page,
}) => {
  api.useProfile({
    ...coreRouteProfile('/asset-decisions'),
    [apiRouteKey('GET', '/api/asset-decisions/scenario-templates')]: {
      status: 200,
      body: [CUSTOM_TEMPLATE],
    },
    [apiRouteKey('GET', `/api/asset-decisions/scenario-templates/${CUSTOM_TEMPLATE.template_id}`)]: {
      status: 200,
      body: CUSTOM_TEMPLATE,
    },
  })
  await page.goto('/asset-decisions')

  await page.getByRole('button', { name: '更多资产决策工具' }).click()
  await page.getByRole('menuitem', {name:/场景模板/}).click()
  const useTemplate = page.getByRole('button', { name: '使用模板' })
  await expect(useTemplate).toBeVisible()
  await useTemplate.focus()
  await useTemplate.click()

  const parent = page.locator('[role="dialog"][aria-label="资产决策场景模板详情"]')
  await expect(parent).toBeVisible()
  await parent.getByRole('tab', { name: '状态' }).click()
  const archive = parent.getByRole('tabpanel').getByRole('button', { name: '归档模板' })
  await archive.focus()
  await archive.click()

  const child = page.getByRole('alertdialog', { name: '确认归档模板' })
  await expect(child).toBeVisible()
  await expect(parent).toHaveAttribute('aria-hidden', 'true')
  await expect(parent).toHaveAttribute('inert', '')
  await expect.poll(() => page.evaluate(() => document.body.style.overflow)).toBe('hidden')

  const childButtons = child.getByRole('button')
  const firstChildButton = childButtons.first()
  const lastChildButton = childButtons.last()
  await lastChildButton.focus()
  await page.keyboard.press('Tab')
  await expect(firstChildButton).toBeFocused()

  await page.keyboard.press('Escape')
  await expect(child).toHaveCount(0)
  await expect(parent).toBeVisible()
  await expect(parent).not.toHaveAttribute('inert', '')
  await expect(archive).toBeFocused()
  await expect.poll(() => page.evaluate(() => document.body.style.overflow)).toBe('hidden')

  await page.keyboard.press('Escape')
  await expect(parent).toHaveCount(0)
  await expect(useTemplate).toBeFocused()
  const workspace=page.getByRole('dialog',{name:'自定义组合与场景模板'})
  await expect(workspace).toBeVisible()
  await expect.poll(() => page.evaluate(() => document.body.style.overflow)).toBe('hidden')
  await page.keyboard.press('Escape')
  await expect(workspace).toHaveCount(0)
  await expect.poll(() => page.evaluate(() => document.body.style.overflow)).not.toBe('hidden')
  await expect(page).toHaveURL('/asset-decisions')
})

test('VPS 概览 has no serious or critical axe violations', async ({ api, page }) => {
  api.useProfile(vpsOverviewProfile())
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await page.goto('/vps/vps_001')
  await expect(page.getByRole('heading', { name: 'Tokyo Edge' })).toBeVisible()
  await page.evaluate(() => document.fonts.ready)

  const result = await new AxeBuilder({ page }).analyze()
  const blocking = result.violations
    .filter((violation) => violation.impact === 'serious' || violation.impact === 'critical')
    .map((violation) => ({
      id: violation.id,
      impact: violation.impact,
      description: violation.description,
      targets: violation.nodes.map((node) => node.target),
    }))
  expect(blocking, JSON.stringify(blocking, null, 2)).toEqual([])
  await expectNoDocumentOverflow(page)
})

test('单主体时间线 has no serious or critical axe violations', async ({ api, page }) => {
  api.useProfile(subjectActivityProfile())
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await page.goto('/vps/vps_001/activity')
  await expect(page.getByText('E2E 时间线条目')).toBeVisible()
  await page.evaluate(() => document.fonts.ready)

  const result = await new AxeBuilder({ page }).analyze()
  const blocking = result.violations
    .filter((violation) => violation.impact === 'serious' || violation.impact === 'critical')
    .map((violation) => ({
      id: violation.id,
      impact: violation.impact,
      description: violation.description,
      targets: violation.nodes.map((node) => node.target),
    }))
  expect(blocking, JSON.stringify(blocking, null, 2)).toEqual([])
  await expectNoDocumentOverflow(page)
})

test('横向比较工作台 has no serious or critical axe violations', async ({ api, page }) => {
  api.useProfile(comparisonWorkbenchProfile({ mode: 'host-partial' }))
  await page.setViewportSize({ width: 390, height: 900 })
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await page.goto(comparisonWorkbenchHref({
    mode: 'fixed',
    items: [{ snapshot_id: 'evs_cmpleft' }, { snapshot_id: 'evs_cmpright' }],
    baseline: 0,
    alignment: 'actual_coverage',
    tolerance_seconds: 60,
    kind: 'monitoring.host/v1',
    metric: 'cpu_usage_pct',
  }))
  await expect(page.getByRole('button', { name: /可比性检查摘要/ })).toBeVisible()
  await page.evaluate(() => document.fonts.ready)

  const result = await new AxeBuilder({ page }).analyze()
  const blocking = result.violations
    .filter((violation) => violation.impact === 'serious' || violation.impact === 'critical')
    .map((violation) => ({
      id: violation.id,
      impact: violation.impact,
      description: violation.description,
      targets: violation.nodes.map((node) => node.target),
    }))
  expect(blocking, JSON.stringify(blocking, null, 2)).toEqual([])
  await expectNoDocumentOverflow(page)
})
