import type { CenterDiagnostics } from '../src/lib/centerDiagnostics'
import { expect, test } from './fixtures'
import { apiRouteKey } from './fixtures/contracts'
import { coreRouteProfile, authenticatedUser } from './fixtures/profiles'
import { expectNoDocumentOverflow } from './support/geometry'

const key = apiRouteKey('GET', '/api/settings/diagnostics')
const at = '2026-12-27T13:30:00Z'
const started = '2026-12-27T12:30:00Z'
const snapshot: CenterDiagnostics = {
  version: 'v1.test', observed_at: at, started_at: started, uptime_seconds: 3600,
  receiver: { status: 'healthy', checked_at: at, healthy_since: started, last_fault: 'sync_capacity_exhausted', last_fault_at: started },
  pool: { max: 12, total: 10, acquired: 8, idle: 2, waits: 16, wait_ms: 812, canceled: 0 },
  sync: {
    window_seconds: 60, requests: 1920, success: 1920, avg_ms: 92, p95_ms: 200, max_ms: 316,
    backfill: 1120, upload_bytes: 10_240_000, backfill_bytes: 7654321, response_bytes: 1942178,
    inflight: 29, peak_inflight: 32, slot_limit: 32, global_limit: 2400, ip_limit: 2400,
    budget_seconds: 60, admitted: 1924, active_agents: 40, active_truncated: false,
    recorded: 1900, exact_duplicate: 17, suppressed: 2, deferred: 1, rate_limited: 0,
    capacity_exhausted: 0, frozen: 0, database_errors: 0, internal_errors: 0, invalid: 0,
    unauthorized: 0, conflicts: 0, stopping: 0, write_errors: 0, release_requests: 3, release_bytes: 27345331, release_write_errors: 0,
  },
  alerts: {
    queued: 8, running: 17, enqueued: 9017, completed: 8992, failed: 4, timed_out: 3, canceled: 0,
    run_measurements: 8991, avg_queue_ms: 124, max_queue_ms: 13500, avg_run_ms: 190, max_run_ms: 11004, evaluation_errors: 0,
    conflicts: 6, retries: 5, exhausted: 1, notification_failures: 0, record_failures: 0, queue_timeouts: 1,
  },
  retention: {
    status: 'success', mode: 'telemetry', last_started_at: started, last_success_at: started, duration_ms: 705, failure: '',
    raw_days: 30, live_days: 7, aggregate_days: 365, compact_only: true, more: true, deleted_heartbeats: 256,
    deleted_hosts: 200, deleted_probes: 0, deleted_buckets: 0, aggregated_hosts: 12, aggregated_probes: 0,
    cleared_outputs: 0, cleanup_status: 'success',
  },
  storage: {
    sampled_at: at, status: 'ok', database_bytes: 255852544, wal_bytes: null, wal_generated_bytes: 309743120, wal_stats_reset_at: started,
    attachment_bytes: null, tables: [{ name: 'monitoring_instance_host_sample_daily_aggregates', table_bytes: 12345, index_bytes: 768, dead_rows: null, last_autovacuum: null }],
    history: [210, 220, 218, 231, 240, 244, 246, 225, 230, 239, 240, 241, 244].map((n, i) => ({ at: new Date(Date.parse(started) + i * 300000).toISOString(), database_bytes: n * 1048576 })), error: '',
  },
  network: { status: 'ok', sampled_at: at, partial: false, interval_seconds: 10, interfaces: [{ name: 'eth0', rx_bytes: 10240, tx_bytes: 20480 }] },
  cache: { available: true, status: 'ok', bytes: 10485760, limit_bytes: 1073741824, hits: 3, misses: 1, last_error: '' },
  filesystem: { total_bytes: 107374182400, available_bytes: 34074419200 },
}
const profile = {
  ...coreRouteProfile('/settings'),
  [apiRouteKey('GET', '/api/auth/me')]: { status: 200, body: { ...authenticatedUser(), management_capabilities: { access: true } } },
  [key]: { status: 200, body: snapshot },
}

for (const width of [320, 390, 1024, 1440]) {
  test(`Center reports post-ACK pressure and storage at ${width}`, async ({ api, page }, info) => {
    api.useProfile(profile)
    await page.addInitScript(theme => localStorage.setItem('houfeng.theme.mode', theme), [320, 1024].includes(width) ? 'light' : 'dark')
    await page.setViewportSize({ width, height: 900 })
    await page.goto('/settings?tab=diagnostics')
    await expect(page.getByRole('tab', { name: '运行诊断' })).toHaveAttribute('aria-selected', 'true')
    await expect(page.getByText('100.0%')).toBeVisible()
    await expect(page.getByText(/仍有 8 个后台告警任务排队/)).toBeVisible()
    await expect(page.getByText('还有批次待处理')).toBeVisible()
    await expect(page.getByText(/分层保留/)).toBeVisible()
    await expect(page.getByRole('button', { name: '保存设置' })).toHaveCount(0)
    await expectNoDocumentOverflow(page)
    await page.screenshot({ path: info.outputPath(`diagnostics-${width}.png`), fullPage: true })
    const refresh = page.getByRole('button', { name: '刷新诊断' })
    await refresh.press('Enter')
    await expect(refresh).toBeFocused()
    if (width <= 390) expect((await refresh.boundingBox())!.height).toBeGreaterThanOrEqual(44)
    await page.getByText(/扩容参考/).press('Enter')
    await expect(page.getByText(/40 台常态约 800/)).toBeVisible()
    await page.getByText('主要表、索引与自动清理').click()
    await expect(page.getByText('monitoring_instance_host_sample_daily_aggregates')).toBeVisible()
    const table = page.getByRole('region', { name: '主要表占用' })
    await table.focus()
    if (width <= 390) {
      await table.press('ArrowRight')
      await expect.poll(() => table.evaluate(el => el.scrollLeft)).toBeGreaterThan(0)
    }
    await page.getByText('区分磁盘占用来源').click()
    await page.getByRole('region', { name: '数据库与磁盘' }).screenshot({ path: info.outputPath(`storage-${width}.png`) })
    await page.getByText('Center 网卡与计费口径').click()
    await expect(page.getByText(/收 1.0 KB\/s/)).toBeVisible()
    await page.getByRole('region', { name: '应用流量' }).scrollIntoViewIfNeeded()
    await page.screenshot({ path: info.outputPath(`traffic-${width}.png`) })
    expect(await page.locator('.st-diag .hf-panel, .hf-scroll').evaluateAll(nodes => nodes.filter(node => node.scrollWidth > node.clientWidth + 1).map(node => node.className))).toEqual([])
    await expectNoDocumentOverflow(page)
  })
}

test('Center refreshes the visible diagnostic tab and stops after navigation', async ({ api, page }) => {
  api.useProfile(profile)
  await page.clock.install()
  await page.goto('/settings?tab=diagnostics')
  await expect(page.getByText('接收正常')).toBeVisible()
  const count = () => api.requestCount('GET', '/api/settings/diagnostics')
  const initial = count()
  await page.clock.fastForward(30_100)
  await expect.poll(count).toBe(initial + 1)
  await page.getByRole('tab', { name: '外观' }).click()
  await expect(page.getByRole('tab', { name: '外观' })).toHaveAttribute('aria-selected', 'true')
  const before = count()
  await page.clock.fastForward(60_000)
  expect(count()).toBe(before)
})
test('Center manual refresh respects partial samples, restart and loss of access', async ({ api, page }) => {
  api.useProfile(profile)
  await page.goto('/settings?tab=diagnostics')
  await expect(page.getByText('接收正常')).toBeVisible()
  const refresh = page.getByRole('button', { name: '刷新诊断' })
  api.useProfile({ ...profile, [key]: { status: 503, body: { error: 'sensitive upstream text' } } })
  await refresh.click()
  await expect(page.getByRole('alert').filter({ hasText: '上次成功' })).toBeVisible()
  await expect(page.getByText('接收正常')).toBeVisible()
  await expect(page.getByText('sensitive upstream text')).toHaveCount(0)
  api.useProfile({ ...profile, [key]: { status: 200, body: {
    ...snapshot, started_at: at, uptime_seconds: 0,
    sync: { ...snapshot.sync, requests: 0, window_seconds: 0, success: 0 },
    storage: { ...snapshot.storage, status: 'unavailable', sampled_at: null, database_bytes: null, tables: [], history: [] },
    retention: { ...snapshot.retention, mode: 'legacy', more: false, cleanup_status: 'canceled', cleared_outputs: null },
  } } })
  await refresh.click()
  await expect(page.getByText(/Center 已重启/)).toBeVisible()
  await expect(page.getByText('暂无请求')).toBeVisible()
  await expect(page.getByText(/暂时无法采集数据库用量/)).toBeVisible()
  await expect(page.getByText(/旧版保留 · 主机明细 30 天/)).toBeVisible()
  await expect(page.getByText(/命令输出清理已取消/)).toBeVisible()
  api.useProfile({ ...profile, [key]: { status: 403, body: { error: 'forbidden' } } })
  await refresh.click()
  await expect(page.getByRole('heading', { name: '无权查看运行诊断' })).toBeVisible()
  await expect(page.getByText('接收正常')).toHaveCount(0)
})
