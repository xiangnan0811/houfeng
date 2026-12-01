import AxeBuilder from '@axe-core/playwright'
import type { Page } from '@playwright/test'

import { expect, test } from './fixtures'
import { apiRouteKey, type ApiFixtureProfile } from './fixtures/contracts'
import { coreRouteProfile, monitoringInstanceDetailProfile } from './fixtures/profiles'
import { expectNoDocumentOverflow } from './support/geometry'

const CENTER_KEY = 'Q2VudGVyLXB1YmxpYy1rZXktZml4dHVyZS0wMDAwMDA'
const HOST_KEY = 'SG9zdC11cGRhdGVyLXB1YmxpYy1rZXktZml4dHVyZTA'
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
  await expect(page.getByRole('heading', { name: '第 1 波 · 金丝雀' })).toBeVisible()
  await expect(page.getByText('已下发', { exact: true })).toBeVisible()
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
  await expect(page.getByText('第 1 波 · 金丝雀已全部成功。')).toBeVisible()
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
  const waveResults = page.getByRole('region', { name: '第 1 波 · 金丝雀主机结果' })
  await waveResults.focus()
  await waveResults.press('ArrowRight')
  await expect.poll(() => waveResults.evaluate((node) => node.scrollLeft)).toBeGreaterThan(0)
  await page.setViewportSize({ width: 1440, height: 1000 })
  await page.getByRole('link', { name: '升级记录' }).click()
  await expect(page).toHaveURL(/\/monitoring\/upgrades$/)
  await expect(page.getByRole('heading', { name: 'Agent 升级记录' })).toBeVisible()
  await page.getByRole('link', { name: 'v1.30.0' }).click()
  await expect(page).toHaveURL(/\/monitoring\/upgrades\/batch_e2e$/)
})

test('instance detail pins the host updater key and opens its upgrade history', async ({ api, page }) => {
  const base = monitoringInstanceDetailProfile('mi_001')
  api.useProfile({
    ...base,
    [apiRouteKey('GET', '/api/agent-upgrades/center-key')]: { status: 200, body: { center_public_key: CENTER_KEY } },
    [apiRouteKey('PUT', '/api/agent-upgrades/hosts/mi_001')]: {
      status: 200,
      expectedBodyKeys: ['public_key'],
      body: { center_public_key: CENTER_KEY },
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
  await page.getByRole('menuitem', { name: '登记主机升级公钥…' }).click()
  const dialog = page.getByRole('dialog', { name: '登记主机升级公钥 · Tokyo Monitor' })
  await expect(dialog.getByText(CENTER_KEY)).toBeVisible()
  await dialog.getByLabel('主机升级公钥').fill('not-a-key')
  await dialog.getByRole('button', { name: '登记主机公钥' }).click()
  await expect(dialog.getByText('公钥格式无效：应为 43 个字符的 base64url（32 字节 Ed25519）')).toBeVisible()
  expect(api.requestCount('PUT', '/api/agent-upgrades/hosts/mi_001')).toBe(0)
  await dialog.getByLabel('主机升级公钥').fill(HOST_KEY)
  await dialog.getByRole('button', { name: '登记主机公钥' }).click()
  await expect(dialog.getByText('已登记。Center 收到该主机的签名回报后，才能确认升级资格。')).toBeVisible()
  await dialog.getByRole('button', { name: '关闭', exact: true }).first().click()

  await page.getByRole('button', { name: '管理' }).click()
  await page.getByRole('menuitem', { name: '查看升级记录' }).click()
  await expect(page).toHaveURL(/\/monitoring\/upgrades\?instance_id=mi_001$/)
  await expect(page.getByText('该实例没有升级批次')).toBeVisible()
})
