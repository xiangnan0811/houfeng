import AxeBuilder from '@axe-core/playwright'
import type { Page } from '@playwright/test'

import { expect, test } from './fixtures'
import { apiRouteKey, type ApiFixtureProfile } from './fixtures/contracts'
import { coreRouteProfile, monitoringInstanceDetailProfile } from './fixtures/profiles'
import { expectNoDocumentOverflow } from './support/geometry'

const CENTER_KEY = 'Q2VudGVyLXB1YmxpYy1rZXktZml4dHVyZS0wMDAwMDA'
const SETUP_COMMAND = 'curl -fsSL https://center.example.invalid/api/agent/install.sh | sudo bash -s -- --enable-online-upgrades-existing --upgrade-setup-stdin'
const RELEASES = {
  center_public_key: CENTER_KEY,
  releases: [{
    version: 'v1.30.0',
    revision: 2,
    queue_format: 2,
    compatibility: 1,
    min_updater: 1,
    assets: { amd64: { sha256: 'a'.repeat(64), size: 1024 }, arm64: { sha256: 'b'.repeat(64), size: 1024 } },
  }],
}

function listRecord(id: string, name: string) {
  return {
    monitoring_instance_id: id,
    display_name: name,
    group: 'edge',
    region: 'ap-northeast-1',
    city: 'Tokyo',
    provider: 'Example Cloud',
    lifecycle_status: '已接入',
    monitoring_status: '启用',
    binding_status: '已绑定',
    labels: [],
    note: '',
    current_health_status: '正常',
    last_heartbeat_at: '2026-08-20T08:59:00Z',
    current_active_incident_count: 0,
    current_primary_issue_summary: '',
    created_at: '2026-08-01T00:00:00Z',
    updated_at: '2026-08-20T09:00:00Z',
  }
}

function target(id: string, name: string, wave: number, state: string, extra: Record<string, unknown> = {}) {
  return {
    instance_id: id,
    name,
    current_version: 'v1.29.1',
    observed_version: state === 'succeeded' ? 'v1.30.0' : 'v1.29.1',
    arch: 'amd64',
    target_digest: 'c'.repeat(64),
    rollback_version: 'v1.29.1',
    wave,
    state,
    reason: '',
    attempt_id: '',
    live_sequence: null,
    batch_sequence: null,
    confirmed_at: null,
    allowed_actions: [],
    action_requires_reason: [],
    action_reasons: {},
    ...extra,
  }
}

function previewTarget(id: string, name: string, wave: number) {
  return {
    instance_id: id,
    name,
    current_version: 'v1.29.1',
    arch: 'amd64',
    target_digest: 'c'.repeat(64),
    rollback_version: 'v1.29.1',
    eligible: true,
    reason: '',
    wave,
  }
}

function batch(revision: number, wave: number, canaryState: string, secondState: string) {
  return {
    id: 'batch_e2e',
    version: 'v1.30.0',
    state: 'running',
    revision,
    wave,
    wave_size: 1,
    created_at: '2026-08-20T09:00:00Z',
    allowed_actions: canaryState === 'succeeded' && secondState === 'pending' ? ['pause', 'cancel', 'release_wave'] : ['pause', 'cancel'],
    action_requires_reason: ['cancel'],
    action_reasons: {},
    targets: [
      target('mi_001', 'Tokyo Edge', 1, canaryState, canaryState === 'succeeded'
        ? { attempt_id: 'attempt-tokyo-0001', live_sequence: 42, batch_sequence: 7, confirmed_at: '2026-08-20T09:05:00Z' }
        : { attempt_id: 'attempt-tokyo-0001' }),
      target('mi_002', 'Osaka Edge', 2, secondState),
    ],
    audit: [
      { at: '2026-08-20T09:00:00Z', actor: 'operator', action: 'create' },
      ...(wave > 1 ? [{ at: '2026-08-20T09:06:00Z', actor: 'operator', action: 'release_wave' }] : []),
    ],
  }
}

const SELECTION_KEYS = ['instance_ids', 'version', 'canary_ids', 'wave_size']

function listProfile(): ApiFixtureProfile {
  return {
    ...coreRouteProfile('/monitoring'),
    [apiRouteKey('GET', '/api/monitoring-instances')]: {
      status: 200,
      body: [listRecord('mi_001', 'Tokyo Edge'), listRecord('mi_002', 'Osaka Edge')],
    },
    [apiRouteKey('GET', '/api/agent-upgrades/releases')]: { status: 200, body: RELEASES },
    [apiRouteKey('POST', '/api/agent-upgrades/preview')]: {
      status: 200,
      expectedBodyKeys: SELECTION_KEYS,
      body: {
        digest: 'preview-digest-0001',
        version: 'v1.30.0',
        canary_ids: ['mi_001'],
        wave_size: 1,
        targets: [
          previewTarget('mi_001', 'Tokyo Edge', 1),
          previewTarget('mi_002', 'Osaka Edge', 2),
        ],
      },
    },
    [apiRouteKey('POST', '/api/agent-upgrades/batches')]: {
      status: 200,
      expectedBodyKeys: [...SELECTION_KEYS, 'preview_digest'],
      body: batch(1, 1, 'issued', 'pending'),
    },
    [apiRouteKey('GET', '/api/agent-upgrades/batches/batch_e2e')]: { status: 200, body: batch(1, 1, 'issued', 'pending') },
  }
}

async function expectNoSeriousAxeViolations(page: Page) {
  const result = await new AxeBuilder({ page }).analyze()
  const serious = result.violations
    .filter((violation) => violation.impact === 'serious' || violation.impact === 'critical')
    .map((violation) => ({ id: violation.id, targets: violation.nodes.map((node) => node.target.join(' ')) }))
  expect(serious).toEqual([])
}

test('operator plans a canary upgrade from the monitoring list and manually releases the next wave', async ({ api, page }) => {
  const idempotencyKeys: string[] = []
  page.on('request', (request) => {
    if (request.method() === 'POST' && request.url().includes('/api/agent-upgrades/batches')) {
      idempotencyKeys.push(request.headers()['idempotency-key'] ?? '')
    }
  })
  api.useProfile(listProfile())
  await page.goto('/monitoring')
  await page.getByRole('checkbox', { name: '选择 Tokyo Edge' }).check()
  await page.getByRole('checkbox', { name: '选择 Osaka Edge' }).check()
  await page.getByRole('button', { name: '批量操作' }).click()
  await page.getByRole('menuitem', { name: '在线升级 agent…' }).click()

  const dialog = page.getByRole('dialog', { name: '在线升级 agent' })
  await expect(dialog.getByRole('radio', { name: /v1\.30\.0/ })).toBeChecked()
  await expect(dialog.getByRole('checkbox', { name: '金丝雀 Tokyo Edge' })).toBeChecked()
  await expect(dialog.getByRole('button', { name: '创建升级批次' })).toBeDisabled()
  await dialog.getByRole('button', { name: '生成预览' }).click()
  await expect(dialog.getByText('第 1 波 · 金丝雀')).toBeVisible()
  await expect(dialog.getByText('第 2 波', { exact: true })).toBeVisible()
  await expectNoDocumentOverflow(page)
  await expectNoSeriousAxeViolations(page)
  await dialog.getByRole('button', { name: '创建升级批次' }).click()

  await expect(page).toHaveURL(/\/monitoring\/upgrades\/batch_e2e$/)
  await expect(page.getByRole('heading', { name: '升级到 v1.30.0' })).toBeVisible()
  const canaryWave = page.locator('.up-wave-col[aria-label="第 1 波 · 金丝雀"]')
  await expect(canaryWave).toContainText('Tokyo Edge')
  await expect(canaryWave.getByText('已下发', { exact: true })).toBeVisible()
  await expect(page.getByRole('button', { name: /放行第 2 波/ })).toHaveCount(0)
  expect(idempotencyKeys).toHaveLength(1)
  expect(idempotencyKeys[0]).toMatch(/^[0-9a-f-]{36}$/)

  // Canary verified: Center reports wave 1 succeeded and the next wave pending.
  api.useProfile({
    ...listProfile(),
    [apiRouteKey('GET', '/api/agent-upgrades/batches/batch_e2e')]: { status: 200, body: batch(2, 1, 'succeeded', 'pending') },
    [apiRouteKey('POST', '/api/agent-upgrades/batches/batch_e2e/actions')]: {
      status: 200,
      expectedBodyKeys: ['action', 'revision'],
      body: batch(3, 2, 'succeeded', 'authorized'),
    },
  })
  await page.getByRole('button', { name: '刷新' }).click()
  await expect(canaryWave.locator('.up-wave-col__ratio')).toHaveText('1/1')
  await expect(canaryWave).toContainText('已确认')
  await page.getByRole('button', { name: '放行第 2 波' }).click()
  const confirm = page.getByRole('alertdialog', { name: '放行第 2 波' })
  await expect(confirm.getByText('修订')).toBeVisible()
  await confirm.getByRole('button', { name: '确认' }).click()
  await expect(confirm).toHaveCount(0)
  await expect(page.getByText('已授权', { exact: true })).toBeVisible()
  expect(api.requestCount('POST', '/api/agent-upgrades/batches/batch_e2e/actions')).toBe(1)

  // The batch is persisted server-side: a reload and the history list both return to it.
  api.useProfile({
    ...listProfile(),
    [apiRouteKey('GET', '/api/agent-upgrades/batches/batch_e2e')]: { status: 200, body: batch(3, 2, 'succeeded', 'authorized') },
    [apiRouteKey('GET', '/api/agent-upgrades/batches')]: { status: 200, body: { batches: [batch(3, 2, 'succeeded', 'authorized')] } },
  })
  await page.reload()
  await expect(page.getByText('放行下一波', { exact: true })).toBeVisible()
  await expectNoSeriousAxeViolations(page)
  await page.setViewportSize({ width: 390, height: 900 })
  await expectNoDocumentOverflow(page)
  const waveResults = page.locator('.up-track-scroll')
  await waveResults.focus()
  await expect(waveResults).toBeFocused()
  await waveResults.press('ArrowRight')
  await expect.poll(() => waveResults.evaluate((node) => node.scrollLeft)).toBeGreaterThan(0)
  await page.setViewportSize({ width: 1440, height: 1000 })
  await page.getByRole('button', { name: '批次操作' }).click()
  await page.getByRole('menuitem', { name: '升级记录列表' }).click()
  await expect(page).toHaveURL(/\/monitoring\/upgrades$/)
  await expect(page.getByRole('heading', { name: 'Agent 升级记录' })).toBeVisible()
  await page.getByRole('listitem').getByRole('link', { name: /v1\.30\.0/ }).click()
  await expect(page).toHaveURL(/\/monitoring\/upgrades\/batch_e2e$/)
})

test('instance detail prepares online upgrades with a setup command and opens its upgrade history', async ({ api, page }) => {
  const base = monitoringInstanceDetailProfile('mi_001')
  api.useProfile({
    ...base,
    [apiRouteKey('POST', '/api/agent-upgrades/hosts/mi_001/setup-command')]: {
      status: 200,
      expectNoBody: true,
      body: { command: SETUP_COMMAND, expires_at: '2099-01-01T00:10:00Z' },
    },
    [apiRouteKey('GET', '/api/agent-upgrades/batches?instance_id=mi_001')]: { status: 200, body: { batches: [] } },
  })
  await api.allowRuntimeStream('mi_001')
  await page.goto('/monitoring/mi_001')
  await expect(page.getByRole('heading', { name: 'Tokyo Monitor', exact: true })).toBeVisible()
  await page.setViewportSize({ width: 390, height: 844 })

  await page.getByRole('button', { name: '管理' }).click()
  const menu = page.getByRole('menu', { name: '管理' })
  await expect(menu).toBeVisible()
  await expect.poll(async () => {
    const bounds = await menu.boundingBox()
    const content = await page.getByRole('main').boundingBox()
    return Boolean(bounds && content && bounds.x >= content.x && bounds.x + bounds.width <= 390 && bounds.y >= 0 && bounds.y + bounds.height <= 844)
  }).toBe(true)
  await page.keyboard.press('End')
  await expect(menu.getByRole('menuitem', { name: '退役' })).toBeFocused()
  await page.getByRole('menuitem', { name: '准备在线升级…' }).click()
  const dialog = page.getByRole('dialog', { name: '准备在线升级 · Tokyo Monitor' })
  await expect(dialog.getByRole('textbox')).toHaveCount(0)
  expect(api.requestCount('POST', '/api/agent-upgrades/hosts/mi_001/setup-command')).toBe(0)
  await dialog.getByRole('button', { name: '生成准备命令' }).click()
  await expect(dialog.getByText(SETUP_COMMAND)).toBeVisible()
  expect(api.requestCount('POST', '/api/agent-upgrades/hosts/mi_001/setup-command')).toBe(1)
  await expect(dialog.getByRole('button', { name: '复制准备命令' })).toBeVisible()
  await expectNoDocumentOverflow(page)
  await expectNoSeriousAxeViolations(page)
  await dialog.getByRole('button', { name: '已保存，隐藏命令' }).click()
  await expect(dialog.getByText(SETUP_COMMAND)).toHaveCount(0)
  await expect(dialog.getByRole('button', { name: '重新展开命令' })).toBeFocused()
  await page.keyboard.press('Enter')
  await expect(dialog.getByRole('button', { name: '复制准备命令' })).toBeFocused()
  await dialog.getByRole('button', { name: '完成' }).click()
  await expect(dialog).toBeHidden()
  await expect(page.getByRole('button', { name: '管理' })).toBeFocused()

  await page.getByRole('button', { name: '管理' }).click()
  await page.getByRole('menuitem', { name: '查看升级记录' }).click()
  await expect(page).toHaveURL(/\/monitoring\/upgrades\?instance_id=mi_001$/)
  await expect(page.getByText('该监控实例还没有升级批次。')).toBeVisible()
})

function releaseSource(revision: number, policy: Record<string, string> | null, extra: Record<string, unknown> = {}) {
  return {
    revision,
    policy,
    effective: policy ?? { mode: 'direct' },
    capability: 'unknown',
    observed_source: '',
    observed_at: null,
    cache: { available: true, bytes: 0, limit_bytes: 2147483648, hits: 0, misses: 0, last_error: '' },
    ...extra,
  }
}

test('operator saves the global download source from the upgrade history with the keyboard and sees cache health', async ({ api, page }, testInfo) => {
  api.useProfile({
    ...listProfile(),
    [apiRouteKey('GET', '/api/agent-upgrades/batches')]: { status: 200, body: { batches: [] } },
    [apiRouteKey('GET', '/api/agent-upgrades/release-source')]: {
      status: 200,
      body: releaseSource(0, null, {
        cache: { available: false, bytes: 0, limit_bytes: 2147483648, hits: 4, misses: 2, last_error: 'storage_unavailable' },
      }),
    },
    [apiRouteKey('PUT', '/api/agent-upgrades/release-source')]: {
      status: 200,
      expectedBodyKeys: ['policy', 'revision'],
      body: releaseSource(1, { mode: 'center' }, {
        cache: { available: true, bytes: 1048576, limit_bytes: 2147483648, hits: 4, misses: 2, last_error: '' },
        history: [{ revision: 1, actor: 'operator', at: '2026-08-20T09:00:00Z', policy: { mode: 'center' } }],
      }),
    },
  })
  const putBodies: unknown[] = []
  page.on('request', (request) => {
    if (request.method() === 'PUT' && request.url().includes('/api/agent-upgrades/release-source')) putBodies.push(request.postDataJSON())
  })
  await page.goto('/monitoring/upgrades')
  await expect(page.getByText('还没有 Agent 升级批次，可在监控列表勾选主机发起。')).toBeVisible()
  // The closed sheet reads nothing.
  expect(api.requestCount('GET', '/api/agent-upgrades/release-source')).toBe(0)

  const trigger = page.getByRole('button', { name: '下载来源', exact: true })
  await trigger.focus()
  await page.keyboard.press('Enter')
  const sheet = page.getByRole('dialog', { name: '下载来源与 Center 缓存' })
  await expect(sheet).toBeVisible()
  const group = sheet.getByRole('group', { name: '全局下载来源' })
  await expect(sheet.getByText('未保存策略')).toBeVisible()
  await expect(sheet.getByText('主机本地选择（未选择时直连 GitHub）')).toBeVisible()
  await expect(sheet.getByRole('region', { name: 'Center 缓存' })).toContainText('存储不可用')
  await expect(sheet.getByRole('region', { name: 'Center 缓存' })).toContainText('缓存存储不可用')
  for (const radio of await group.getByRole('radio').all()) await expect(radio).not.toBeChecked()
  await expect(page.getByRole('button', { name: '保存下载来源' })).toBeDisabled()
  await expectNoSeriousAxeViolations(page)
  await page.screenshot({ path: testInfo.outputPath('release-source-global-unsaved.png'), fullPage: true })

  await group.getByRole('radio', { name: /直连 GitHub/ }).focus()
  await page.keyboard.press('ArrowDown')
  await expect(group.getByRole('radio', { name: /经 Center 缓存/ })).toBeChecked()
  await page.getByRole('button', { name: '保存下载来源' }).focus()
  await page.keyboard.press('Enter')
  const saved = page.getByText(/已保存（修订 1）/)
  await expect(saved).toBeFocused()
  expect(putBodies).toEqual([{ revision: 0, policy: { mode: 'center' } }])
  await expect(sheet.getByRole('region', { name: 'Center 缓存' })).toContainText('1.0 MB / 2.0 GB')
  await sheet.getByText('最近变更（1）').click()
  await expect(sheet.getByRole('listitem').filter({ hasText: '#1' })).toContainText('operator')
  await group.getByRole('radio', { name: /直连 GitHub/ }).check()
  await sheet.getByRole('button', { name: '撤销修改' }).click()
  await expect(group.getByRole('radio', { name: /经 Center 缓存/ })).toBeFocused()

  await page.setViewportSize({ width: 390, height: 844 })
  await expectNoDocumentOverflow(page)
  await page.screenshot({ path: testInfo.outputPath('release-source-global-mobile.png'), fullPage: true })
})

test('instance setup saves a host download source before issuing the preparation command on mobile', async ({ api, page }, testInfo) => {
  const sourcePath = '/api/agent-upgrades/hosts/mi_001/release-source'
  const proxy = { mode: 'proxy', proxy: 'https://mirror.example.com/github' }
  api.useProfile({
    ...monitoringInstanceDetailProfile('mi_001'),
    [apiRouteKey('GET', sourcePath)]: {
      status: 200,
      body: releaseSource(2, null, { capability: 'direct_only', observed_source: 'direct', observed_at: '2026-08-20T08:58:00Z' }),
    },
    [apiRouteKey('PUT', sourcePath)]: {
      status: 200,
      expectedBodyKeys: ['policy', 'revision'],
      body: releaseSource(3, proxy, { capability: 'direct_only', observed_source: 'direct', observed_at: '2026-08-20T08:58:00Z' }),
    },
    [apiRouteKey('POST', '/api/agent-upgrades/hosts/mi_001/setup-command')]: {
      status: 200,
      expectNoBody: true,
      body: { command: SETUP_COMMAND, expires_at: '2099-01-01T00:10:00Z', release_source_revision: 3 },
    },
  })
  const order: string[] = []
  page.on('request', (request) => {
    const url = request.url()
    if (url.includes('/release-source') || url.includes('/setup-command')) order.push(`${request.method()} ${new URL(url).pathname}`)
  })
  await api.allowRuntimeStream('mi_001')
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto('/monitoring/mi_001')
  await expect(page.getByRole('heading', { name: 'Tokyo Monitor', exact: true })).toBeVisible()
  await page.getByRole('button', { name: '管理' }).click()
  await page.getByRole('menuitem', { name: '准备在线升级…' }).click()
  const dialog = page.getByRole('dialog', { name: '准备在线升级 · Tokyo Monitor' })
  await expect(dialog.getByRole('button', { name: /^下载来源/ })).toHaveAttribute('aria-expanded', 'false')
  expect(api.requestCount('GET', sourcePath)).toBe(0)

  await dialog.getByRole('button', { name: /^下载来源/ }).focus()
  await page.keyboard.press('Enter')
  const group = dialog.getByRole('group', { name: '该主机的下载来源' })
  await expect(group.getByRole('radio', { name: /继承全局/ })).toBeChecked()
  await expect(dialog.getByText('仅直连（旧版升级助手）')).toBeVisible()
  await expect(dialog.getByText(/在该主机执行一次本窗口生成的准备命令即可升级助手/)).toBeVisible()
  await expect(dialog.getByText('主机实际使用').locator('xpath=following-sibling::dd')).toContainText('直连 GitHub')

  await group.getByRole('radio', { name: /继承全局/ }).focus()
  for (let step = 0; step < 3; step += 1) await page.keyboard.press('ArrowDown')
  await expect(group.getByRole('radio', { name: /经 HTTPS 代理/ })).toBeChecked()
  await expect(dialog.getByRole('button', { name: '生成准备命令' })).toBeDisabled()
  await page.keyboard.press('Tab')
  await expect(group.getByLabel('代理地址')).toBeFocused()
  await page.keyboard.type(proxy.proxy)
  await expectNoDocumentOverflow(page)
  await expectNoSeriousAxeViolations(page)
  await page.screenshot({ path: testInfo.outputPath('release-source-host-draft-mobile.png'), fullPage: true })

  await dialog.getByRole('button', { name: '保存下载来源' }).focus()
  await page.keyboard.press('Enter')
  await expect(dialog.getByText(/已保存（修订 3）/)).toBeFocused()
  await expect(dialog.getByText(/只能直连 GitHub，不会应用“经代理 https:\/\/mirror\.example\.com\/github”/)).toBeVisible()

  await dialog.getByRole('button', { name: '生成准备命令' }).click()
  await expect(dialog.getByText(SETUP_COMMAND)).toBeVisible()
  expect(order).toEqual([`GET ${sourcePath}`, `PUT ${sourcePath}`, 'POST /api/agent-upgrades/hosts/mi_001/setup-command'])
  await expectNoDocumentOverflow(page)
})
