import { vpsAssetFixture } from '../src/pages/dashboard/dashboardTestFixtures'
import { expect, test } from './fixtures'
import { apiRouteKey } from './fixtures/contracts'
import { coreRouteProfile } from './fixtures/profiles'
import { expectMinTouchTarget, expectNoDocumentOverflow } from './support/geometry'

function compactProfile() {
  const base = coreRouteProfile('/vps')
  const subscriptions = base[apiRouteKey('GET', '/api/subscriptions?sort=renew_at&order=asc')]!
  return {
    ...base,
    [apiRouteKey('GET', '/api/vps')]: {
      status: 200,
      body: [
        // 已逾期、已决定不续费且自动续费未核对：提示必须留在紧凑卡片上。
        vpsAssetFixture({
          renewal_decision: 'cancel', auto_renew_check: 'unchecked', product_name: '2C4G', os_name: 'Debian 12', virtualization: 'KVM',
          // 心跳已越过失联阈值：紧凑卡片隐藏监控列后，展开区仍要能看到“失联”。
          current_monitoring: {
            monitoring_instance_id: 'mi_001', lifecycle_status: '已接入', monitoring_status: '启用', binding_status: '已绑定',
            current_health_status: '正常', last_trusted_online_at: '2026-05-09T08:00:00Z', heartbeat_stale: true,
          },
        }),
        vpsAssetFixture({ vps_id: 'vps_002', display_name: 'Osaka Spare', active_monitoring_instance_link_count: 0, product_name: '', os_name: '', virtualization: '' }),
      ],
    },
    [apiRouteKey('GET', '/api/subscriptions?sort=renew_at&order=asc')]: subscriptions,
  }
}

test('the VPS table view collapses each machine into a compact card on a phone and keeps details behind the expand', async ({ api, page }) => {
  api.useProfile(compactProfile())
  await page.setViewportSize({ width: 390, height: 900 })
  await page.goto('/vps?workspace=workbench')

  const rows = page.locator('.vps-workbench__row')
  const row = rows.first()
  await expect(row).toBeVisible()
  expect((await row.boundingBox())!.height).toBeLessThanOrEqual(160)
  await expect(row.locator('.vps-workbench__kicker').first()).toBeHidden()
  await expect(row.locator('td').nth(1)).toBeHidden()
  await expect(row.locator('td').nth(4)).toBeHidden()
  // 状态与续费并排；逾期、自动续费核对提示与续费价留在卡片上。
  const status = (await row.locator('td').nth(2).boundingBox())!
  const renewal = (await row.locator('td').nth(3).boundingBox())!
  expect(Math.abs(status.y - renewal.y)).toBeLessThan(2)
  const renewalCell = row.locator('td').nth(3)
  await expect(renewalCell.getByText(/已逾期/)).toBeVisible()
  await expect(renewalCell.getByText('自动续费待核对')).toBeVisible()
  await expect(renewalCell.locator('.vps-workbench__compact-only')).toBeVisible()
  await expect(renewalCell.locator('.vps-workbench__compact-only')).toHaveText(/USD.* · 月付|USD.* · /)
  await expectNoDocumentOverflow(page)

  await row.locator('.vps-workbench__name').click()
  const accordion = page.locator('.vps-workbench__accordion').first()
  for (const label of ['位置', '规格', '用途', '监控状态', '监控实例', 'IP 质量']) {
    await expect(accordion.getByText(label, { exact: true })).toBeVisible()
  }
  const compactFacts = accordion.locator('dd.vps-workbench__compact-only')
  await expect(compactFacts.first()).toBeVisible()
  await expect(compactFacts.first()).toHaveText(/2C4G\s*·\s*Debian 12\s*·\s*KVM/)
  await expect(compactFacts.last()).toBeVisible()
  await expect(compactFacts.last()).toHaveText('监控 失联')

  await rows.nth(1).locator('.vps-workbench__name').click()
  const spare = page.locator('.vps-workbench__accordion').first()
  await expect(spare).toContainText('未关联')
  // 规格为空时弱化显示，与位置缺失等空事实一致。
  await expect(spare.locator('dd.vps-workbench__compact-only')).toHaveClass(/vps-quiet-fact/)
  await expect(spare.locator('dd.vps-workbench__compact-only')).toHaveText('规格未填写')
})

test('the expanded row does not repeat the spec or monitoring state on desktop where the row already shows them', async ({ api, page }) => {
  api.useProfile(compactProfile())
  await page.setViewportSize({ width: 1440, height: 900 })
  await page.goto('/vps?workspace=workbench')
  await page.locator('.vps-workbench__row').first().locator('.vps-workbench__name').click()
  const accordion = page.locator('.vps-workbench__accordion').first()
  await expect(accordion.getByText('规格', { exact: true })).toBeHidden()
  await expect(accordion.getByText('监控状态', { exact: true })).toBeHidden()
  // 宽屏下状态在行内的监控与证据列。
  await expect(page.locator('.vps-workbench__row').first().locator('td').nth(4).getByText('监控 失联')).toBeVisible()
})

for (const workspace of ['workbench', 'ledger'] as const) {
  test(`the direct VPS detail link keeps a touch-sized hit area in the ${workspace} view on a phone`, async ({ api, page }) => {
    api.useProfile(compactProfile())
    await page.setViewportSize({ width: 390, height: 900 })
    await page.goto(`/vps?workspace=${workspace}`)
    const link = page.getByRole('link', { name: '查看 Tokyo Edge 详情', exact: true })
    await link.scrollIntoViewIfNeeded()
    await expect(link).toHaveAttribute('href', /^\/vps\/vps_001(?:[?#]|$)/u)
    await expectMinTouchTarget(link)
    // 命中区中心落在链接自身，而不是旁边的行选择按钮。
    expect(await link.evaluate((element) => {
      const rect = element.getBoundingClientRect()
      const hit = document.elementFromPoint(rect.x + rect.width / 2, rect.y + rect.height / 2)
      return !!hit && element.contains(hit)
    })).toBe(true)
    await expectNoDocumentOverflow(page)
  })
}
