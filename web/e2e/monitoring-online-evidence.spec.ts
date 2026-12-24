import { test, expect } from './fixtures'
import { apiRouteKey, type ApiFixtureProfile } from './fixtures/contracts'
import { coreRouteProfile, monitoringInstanceDetailProfile } from './fixtures/profiles'
import { expectNoDocumentOverflow } from './support/geometry'

const INSTANCE = 'mi_001'
const START = Date.parse('2026-08-20T09:00:00Z')
const iso = (ms: number) => new Date(ms).toISOString()

function sample(at: number, cpu = 12) {
  return {
    monitoring_instance_id: INSTANCE, observed_at: iso(at), received_at: iso(at),
    agent_version: 'dev', fingerprint: 'fp-e2e', sync_batch_id: `sync-${at}`,
    cpu_usage_pct: cpu, cpu_rates_valid: true, cpu_iowait_pct: 1, cpu_steal_pct: 0,
    load_1: 0.2, load_5: 0.3, load_15: 0.4, mem_used_pct: 40,
    mem_available_bytes: 1024, mem_total_bytes: 2048, swap_used_pct: 0,
    disk_used_pct: 30, disk_total_bytes: 4096, inode_used_pct: 5,
    net_in_bytes_per_sec: 0, net_out_bytes_per_sec: 0, network_rates_valid: true,
    disk_read_bytes_per_sec: 0, disk_write_bytes_per_sec: 0, disk_busy_pct: 0,
    uptime_seconds: 3600, maintenance_context: false, is_backfilled: false,
  }
}

function bucket(at: number, sampleCount: number, rate: number, scope: 'legacy' | 'uplink') {
  return {
    observed_at: iso(at), sample_count: sampleCount,
    cpu_usage_pct: 12, cpu_iowait_pct: 1, mem_used_pct: 40, disk_used_pct: 30, inode_used_pct: 5,
    load_1: 0.2, load_5: 0.3, load_15: 0.4, swap_used_pct: 0, disk_busy_pct: 0,
    net_in_bytes_per_sec: rate, net_out_bytes_per_sec: rate, network_rate_scope: scope,
    disk_read_bytes_per_sec: 0, disk_write_bytes_per_sec: 0,
  }
}

function profile(window: 'realtime' | '24h'): ApiFixtureProfile {
  const base = monitoringInstanceDetailProfile(INSTANCE)
  const key = apiRouteKey('GET', `/api/monitoring-instances/${INSTANCE}/runtime-facts?window=${window}`)
  const facts = base[key]!.body as Record<string, unknown>
  return {
    ...base,
    [key]: { status: 200, body: {
      ...facts,
      latest_host_sample: sample(START),
      recent_host_samples: window === 'realtime' ? [sample(START)] : [],
    } },
  }
}

function evidence(readAt: number, heartbeatAt: number | null = readAt) {
  return {
    type: 'online_evidence', monitoring_instance_id: INSTANCE,
    last_trusted_online_at: heartbeatAt === null ? null : iso(heartbeatAt), read_at: iso(readAt),
  }
}

const listPath = '/api/monitoring-instances'
const recordPath = `${listPath}/${INSTANCE}`
const recordKey = apiRouteKey('GET', recordPath)

function reconnectRecord() {
  const record = monitoringInstanceDetailProfile(INSTANCE)[recordKey]!.body as Record<string, unknown>
  return {
    ...record,
    last_trusted_online_at: iso(START - 300000), heartbeat_reconnect_until: iso(START + 60000),
    current_health_status: '告警', current_active_incident_count: 1, current_primary_issue_summary: '磁盘空间不足',
  }
}

test('monitoring settings distinguish host cadence from probe and alarm timing', async ({ page, api }) => {
  api.useProfile(coreRouteProfile('/settings'))
  await page.goto('/settings')
  await page.getByRole('tab', { name: '监控策略' }).click()
  await expect(page.getByLabel('失联计算周期秒数')).toHaveValue('5')
  await expect(page.getByLabel('失联判定阈值')).toHaveValue('12')
  const host = page.getByLabel('当前监控实例主机样本频率')
  await expect(host).toHaveValue('5s')
  await expect(host.locator('option:checked')).toHaveText('3 秒')
  await expect(page.getByLabel('TCP 默认频率').locator('option:checked')).toHaveText('5 秒')
  await expectNoDocumentOverflow(page)
  await page.setViewportSize({ width: 390, height: 900 })
  await page.getByLabel('探测原始层保留天数').scrollIntoViewIfNeeded()
  await expect(page.getByText(/72 小时主机和心跳明细/)).toBeVisible()
  await expect(page.getByLabel('旧部署实时心跳保留天数')).toBeEditable()
  await expectNoDocumentOverflow(page)
})

test('archive comparison carries the selected history range to both panels and detail links', async ({ page, api }) => {
  const secondID = 'mi_002'
  const both = { ...monitoringInstanceDetailProfile(INSTANCE), ...monitoringInstanceDetailProfile(secondID) }
  for (const id of [INSTANCE, secondID]) {
    const path = `/api/monitoring-instances/${id}/runtime-facts`
    const at = START - 90 * 86400000
    both[apiRouteKey('GET', `${path}?window=1y`)] = { status: 200, body: {
      monitoring_instance_id: id, read_at: iso(START), latest_host_sample: null,
      window: { key: '1y', started_at: iso(START - 365 * 86400000), ended_at: iso(START), bucket_count: 730,
        available_started_at: iso(at), available_ended_at: iso(at), sample_count: 1 },
      host_metric_points: [{ ...bucket(at, 1, 500, 'uplink'), precision_seconds: 3600 }],
      heartbeat_history: [],
    } }
  }
  api.useProfile(both)
  await page.goto(`/monitoring/compare?id=${INSTANCE}&id=${secondID}`)
  await expect(page.getByText('该窗口没有样本')).toHaveCount(2)
  await page.getByRole('button', { name: '1y' }).click()
  await expect(page.getByRole('group', { name: '近 1y 资源趋势' })).toHaveCount(2)
  await expect(page.getByText('归档精度 1 小时 · 实采点')).toHaveCount(2)
  await expect(page.getByRole('link', { name: 'Tokyo Monitor' }).first()).toHaveAttribute('href', `/monitoring/${INSTANCE}?window=1y`)
  await page.getByRole('img', { name: 'CPU 使用率近 1y趋势' }).first().hover()
  await expect(page.locator('.metric-chart__tooltip-time')).toHaveCount(8)
  await expectNoDocumentOverflow(page)
  await page.setViewportSize({ width: 390, height: 900 })
  await expectNoDocumentOverflow(page)
})
test('archive history keeps real samples aligned and exposes heartbeat gaps on desktop and mobile', async ({ page, api }) => {
  const base = profile('24h')
  const first = iso(START - 80 * 86400000)
  const second = iso(START - 60 * 86400000)
  const payload = {
    First: first, Last: second, N: 8, Backfilled: 2, Maintenance: 1, MaxGapMS: 0, Gaps: 0, Partial: true,
    Events: [{ At: first, Values: { cpu_usage_pct: 96, mem_used_pct: 22 } }],
    Points: [{ At: second, Values: { cpu_usage_pct: 15, mem_used_pct: 87 } }],
    Stats: { cpu_usage_pct: { N: 8, Sum: 216, Min: 15, Max: 96, MinAt: second, MaxAt: first } },
  }
  api.useProfile({ ...base, [apiRouteKey('GET', `${recordPath}/runtime-facts?window=90d`)]: {
    status: 200, body: {
      monitoring_instance_id: INSTANCE, read_at: iso(START), latest_host_sample: sample(START),
      window: { key: '90d', started_at: iso(START - 90 * 86400000), ended_at: iso(START), bucket_count: 90,
        available_started_at: first, available_ended_at: second, sample_count: 8 },
      host_metric_points: payload.Points.map(({ At, Values }) => ({ ...bucket(Date.parse(At), 1, 1000, 'uplink'), ...Values, precision_seconds: 3600 })),
      history_windows: [{ kind: 'host', bucket_at: first, span_seconds: 3600, payload }],
      heartbeat_history: [{ kind: 'heartbeat', bucket_at: first, span_seconds: 3600,
        payload: { ...payload, Points: null, Events: null, Stats: null, MaxGapMS: 31000, Gaps: 1 } }],
    },
  } })
  await api.allowRuntimeStream(INSTANCE)
  await page.goto(`/monitoring/${INSTANCE}`)
  await page.getByRole('button', { name: '90d' }).click()
  await expect(page.getByText('归档覆盖不完整')).toBeVisible()
  await api.assertRuntimeStreamConnected(INSTANCE, false)
  await page.getByText(/归档统计 · 8/).click()
  await page.getByRole('button', { name: /CPU 使用率峰值/ }).press('Enter')
  const memory = page.getByRole('region', { name: '内存使用率' })
  await expect(memory.locator('.metric-chart__tooltip-value')).toContainText('22.0%')
  const heartbeat = page.getByRole('region', { name: '心跳历史' })
  await expect(heartbeat.getByText('最长间隔 31 秒', { exact: true })).toBeVisible()
  await expectNoDocumentOverflow(page)
  await page.setViewportSize({ width: 390, height: 900 })
  await expect(page.getByRole('group', { name: '观测时间窗口' }).getByRole('button', { name: '全部' })).toBeVisible()
  await expectNoDocumentOverflow(page)
  await page.getByRole('button', { name: '24h' }).click()
  await expect(page.getByText('该窗口没有样本')).toBeVisible()
  await expect(heartbeat).toHaveCount(0)
})
test('narrow monitoring list preserves active issues and rechecks only the list until Center clears grace', async ({ page, api }) => {
  await page.setViewportSize({ width: 390, height: 900 })
  await page.clock.install({ time: new Date(START) })
  const base = coreRouteProfile('/monitoring')
  const key = apiRouteKey('GET', listPath)
  const waiting = reconnectRecord()
  api.useProfile({ ...base, [key]: { status: 200, body: [waiting] } })
  await page.goto('/monitoring')
  const row = page.getByRole('row', { name: /Tokyo Monitor/ })
  await expect(row.getByText('等待重新连接')).toBeVisible()
  await expect(page.getByText(/Center 刚刚恢复/)).toBeVisible()
  await expect(row).toContainText('5 分钟前')
  await expect(row).toContainText('磁盘空间不足')
  await expect(row).not.toContainText(/正常|失联|数据陈旧/)
  await expectNoDocumentOverflow(page)
  const live = { ...waiting, last_trusted_online_at: iso(START + 5000), heartbeat_reconnect_until: null }
  api.useProfile({ ...base, [key]: { status: 200, body: [live] } })
  await page.clock.fastForward(5000)
  await expect(row).toContainText('刚刚')
  await expect(row.getByText('等待重新连接')).toHaveCount(0)
  await expect(row).toContainText('磁盘空间不足')
  await page.clock.fastForward(10000)
  expect(api.requestCount('GET', listPath)).toBe(2)
  expect(api.requestCount('GET', `${listPath}/runtime-summaries`)).toBe(1)
})

test('narrow monitoring detail retains last trusted time and exits grace on confirmed live recovery', async ({ page, api }) => {
  await page.setViewportSize({ width: 390, height: 900 })
  await page.clock.install({ time: new Date(START) })
  const base = profile('24h')
  const waiting = reconnectRecord()
  api.useProfile({ ...base, [recordKey]: { status: 200, body: waiting } })
  await api.allowRuntimeStream(INSTANCE)
  await page.goto(`/monitoring/${INSTANCE}`)
  await expect(page.getByText('等待重新连接', { exact: true })).toBeVisible()
  await api.assertRuntimeStreamConnected(INSTANCE, false)
  await api.sendRuntimeStreamMessage(INSTANCE, evidence(START, START - 300000))
  const heartbeat = page.locator('.monitoring-detail-status__heartbeat')
  await expect(heartbeat).toContainText('5 分钟前')
  await expect(heartbeat).not.toContainText('心跳超时')
  await expect(page.getByText(/Center 刚刚恢复/)).toBeVisible()
  await expect(page.getByText('磁盘空间不足')).toBeVisible()
  await expect(page.getByText('可信心跳已超时')).toHaveCount(0)
  await expectNoDocumentOverflow(page)
  const live = { ...waiting, last_trusted_online_at: iso(START + 1000), heartbeat_reconnect_until: null }
  api.useProfile({ ...base, [recordKey]: { status: 200, body: live } })
  await api.sendRuntimeStreamMessage(INSTANCE, evidence(START + 1000))
  await expect(page.getByText('等待重新连接')).toHaveCount(0)
  await expect(heartbeat).toContainText('刚刚')
  await expect(page.getByText('磁盘空间不足')).toBeVisible()
  await page.clock.fastForward(6000)
  expect(api.requestCount('GET', recordPath)).toBe(2)
  expect(api.requestCount('GET', `${recordPath}/runtime-facts?window=24h`)).toBe(1)
  expect(await api.snapshotRuntimeStreamSockets()).toHaveLength(1)
})

test('monitoring detail resumes ordinary timeout display when grace expires without a new heartbeat', async ({ page, api }) => {
  await page.clock.install({ time: new Date(START) })
  const waiting = { ...reconnectRecord(), heartbeat_reconnect_until: iso(START + 8000) }
  api.useProfile({ ...profile('24h'), [recordKey]: { status: 200, body: waiting } })
  await api.allowRuntimeStream(INSTANCE)
  await page.goto(`/monitoring/${INSTANCE}`)
  await expect(page.getByText('等待重新连接', { exact: true })).toBeVisible()
  await api.sendRuntimeStreamMessage(INSTANCE, evidence(START, START - 300000))
  await expect(page.locator('.monitoring-detail-status__heartbeat')).toContainText('5 分钟前')
  await page.clock.fastForward(8000)
  await expect(page.getByText('等待重新连接')).toHaveCount(0)
  await expect(page.getByText('可信心跳已超时')).toBeVisible()
  await expect(page.getByText('磁盘空间不足')).toBeVisible()
})

test('four-day controlled stay keeps trusted header fresh and realtime samples moving', async ({ page, api }) => {
  await page.clock.install({ time: new Date(START) })
  api.useProfile(profile('realtime'))
  await api.allowRuntimeStream(INSTANCE)
  await page.goto(`/monitoring/${INSTANCE}?window=realtime`)
  await expect(page.getByRole('heading', { name: 'Tokyo Monitor', exact: true })).toBeVisible()
  await expect.poll(() => api.snapshotRuntimeStreamSockets()).toHaveLength(1)
  await api.assertRuntimeStreamConnected(INSTANCE)
  await api.sendRuntimeStreamMessage(INSTANCE, evidence(START))
  await expect(page.locator('.monitoring-detail-status__heartbeat')).toContainText('刚刚')

  // Move the wall clock in controlled checkpoints, preserving a live evidence
  // stream at each checkpoint. This is accelerated browser evidence, not a
  // claim that a four-day physical soak was performed.
  for (let day = 1; day <= 4; day += 1) {
    const at = START + day * 24 * 60 * 60 * 1000
    await page.clock.setSystemTime(at)
    await api.sendRuntimeStreamMessage(INSTANCE, evidence(at))
    await api.sendRuntimeStreamMessage(INSTANCE, {
      type: 'host_sample', monitoring_instance_id: INSTANCE,
      sample: sample(at, 12 + day), received_at: iso(at),
    })
    await expect(page.locator('.monitoring-detail-status__heartbeat')).toContainText('刚刚')
    await expect(page.locator('.monitoring-detail-status__sample')).toContainText('刚刚')
    await expect(page.locator('.monitoring-detail-chart--cpu .monitoring-detail-chart__value')).toContainText(`${12 + day}.0%`)
    await expect(page.getByText('可信心跳已超时', { exact: true })).toHaveCount(0)
  }
  await expect(page.locator('.monitoring-detail-status__sample')).toContainText('1小时')
  expect(api.requestCount('GET', `/api/monitoring-instances/${INSTANCE}/runtime-facts?window=realtime`)).toBe(1)

  await api.disconnectRuntimeStream(INSTANCE)
  await expect(page.getByText('在线证据更新中断', { exact: true })).toBeVisible()
  await expect(page.locator('.monitoring-detail-status__heartbeat')).toContainText('上次读取结果')
  await page.clock.fastForward(2000)
  await expect.poll(() => api.snapshotRuntimeStreamSockets()).toHaveLength(2)
  await api.sendRuntimeStreamMessage(INSTANCE, evidence(START + 4 * 86400000 + 2000))
  await expect(page.getByText('在线证据更新中断', { exact: true })).toHaveCount(0)
  await expect(page.locator('.monitoring-detail-status__heartbeat')).toContainText('刚刚')
})

test('historical header reaches exact heartbeat timeout and recovers without refetching charts', async ({ page, api }) => {
  api.useProfile(profile('24h'))
  await api.allowRuntimeStream(INSTANCE)
  await page.goto(`/monitoring/${INSTANCE}`)
  await expect(page.getByRole('heading', { name: 'Tokyo Monitor', exact: true })).toBeVisible()
  await api.assertRuntimeStreamConnected(INSTANCE, false)
  const historyBefore = await page.locator('.monitoring-detail-charts').innerHTML()
  await api.sendRuntimeStreamMessage(INSTANCE, evidence(START))
  await api.sendRuntimeStreamMessage(INSTANCE, evidence(START + 59000, START))
  await expect(page.getByText('可信心跳已超时', { exact: true })).toHaveCount(0)
  await api.sendRuntimeStreamMessage(INSTANCE, evidence(START + 60000, START))
  await expect(page.getByText('可信心跳已超时', { exact: true })).toBeVisible()
  await expect(page.locator('.monitoring-detail-status__sample')).toContainText('1 分钟前')
  await api.sendRuntimeStreamMessage(INSTANCE, evidence(START + 65000))
  await expect(page.getByText('可信心跳已超时', { exact: true })).toHaveCount(0)
  await expect(page.locator('.monitoring-detail-status__heartbeat')).toContainText('刚刚')
  expect(api.requestCount('GET', `/api/monitoring-instances/${INSTANCE}/runtime-facts?window=24h`)).toBe(1)
  expect(await page.locator('.monitoring-detail-charts').innerHTML()).toBe(historyBefore)
  await page.getByRole('button', { name: '实时', exact: true }).click()
  await expect.poll(() => api.snapshotRuntimeStreamSockets()).toHaveLength(2)
  await api.assertRuntimeStreamConnected(INSTANCE)
  const sockets = await api.snapshotRuntimeStreamSockets()
  expect(sockets.filter((socket) => socket.phase === 'open')).toHaveLength(1)
})

test('initial stream without evidence stops automatic reconnect and offers manual retry', async ({ page, api }) => {
  await page.clock.install({ time: new Date(START) })
  api.useProfile(profile('24h'))
  await api.allowRuntimeStream(INSTANCE)
  await page.goto(`/monitoring/${INSTANCE}`)
  await expect(page.getByRole('heading', { name: 'Tokyo Monitor', exact: true })).toBeVisible()
  await api.assertRuntimeStreamConnected(INSTANCE, false)
  await page.clock.fastForward(15000)
  await expect(page.getByText('在线证据自动更新不可用', { exact: true })).toBeVisible()
  await page.clock.fastForward(30000)
  expect(await api.snapshotRuntimeStreamSockets()).toHaveLength(1)
  api.useProfile({ ...profile('24h'), [recordKey]: { status: 200, body: reconnectRecord() } })
  await page.getByRole('button', { name: '重试在线证据', exact: true }).click()
  await expect.poll(() => api.snapshotRuntimeStreamSockets()).toHaveLength(2)
  await api.sendRuntimeStreamMessage(INSTANCE, evidence(START + 45000, START - 300000))
  await expect(page.getByText('等待重新连接', { exact: true })).toBeVisible()
  api.useProfile(profile('24h'))
  await api.sendRuntimeStreamMessage(INSTANCE, evidence(START + 50000))
  await expect(page.getByText('等待重新连接')).toHaveCount(0)
  await expect(page.locator('.monitoring-detail-status__heartbeat')).toContainText('刚刚')
  await expect(page.getByText('在线证据自动更新不可用', { exact: true })).toHaveCount(0)
})

test('realtime chart reread failure retains old chart and exposes local retry', async ({ page, api }) => {
  await page.clock.install({ time: new Date(START) })
  const good = profile('realtime')
  api.useProfile(good)
  await api.allowRuntimeStream(INSTANCE)
  await page.goto(`/monitoring/${INSTANCE}?window=realtime`)
  await expect(page.locator('.monitoring-detail-status__sample')).toBeVisible()
  await api.sendRuntimeStreamMessage(INSTANCE, evidence(START))
  api.useProfile({
    ...good,
    [apiRouteKey('GET', `/api/monitoring-instances/${INSTANCE}/runtime-facts?window=realtime`)]: {
      status: 503, body: { error: 'controlled metrics failure' },
    },
  })
  await api.disconnectRuntimeStream(INSTANCE)
  await expect(page.getByText(/运行指标刷新失败，仍显示上次已标记窗口/)).toBeVisible()
  await expect(page.locator('.monitoring-detail-status__sample')).toContainText('已运行')
  api.useProfile(good)
  await page.getByRole('button', { name: '重试运行指标', exact: true }).click()
  await expect(page.getByText(/运行指标刷新失败，仍显示上次已标记窗口/)).toHaveCount(0)
})

test('network readout drops the old rate until the new uplink baseline is usable', async ({ page, api }) => {
  await page.clock.install({ time: new Date(START) })
  api.useProfile(profile('realtime'))
  await api.allowRuntimeStream(INSTANCE)
  await page.goto(`/monitoring/${INSTANCE}?window=realtime`)
  await expect(page.getByRole('heading', { name: 'Tokyo Monitor', exact: true })).toBeVisible()
  await expect.poll(async () => (await api.snapshotRuntimeStreamSockets()).filter((socket) => socket.phase === 'open')).toHaveLength(1)
  await api.assertRuntimeStreamConnected(INSTANCE)
  const network = page.locator('.monitoring-detail-chart--network')
  const value = network.locator('.monitoring-detail-chart__value')
  const send = async (offset: number, version: string, rate: number, valid: boolean) => {
    const at = START + offset
    await page.clock.setSystemTime(at)
    await api.sendRuntimeStreamMessage(INSTANCE, {
      type: 'host_sample', monitoring_instance_id: INSTANCE, received_at: iso(at),
      sample: { ...sample(at), agent_version: version, network_rates_valid: valid, net_in_bytes_per_sec: rate },
    })
  }
  await send(5_000, 'v1.29.0', 20 * 1024 * 1024, true)
  await expect(value).toContainText('20.0 MB/s')
  await expect(network).toContainText('旧版汇总')
  await send(10_000, 'dev+houfeng.net-uplink', 0, false)
  await expect(value).toHaveText('↓ — ↑ —')
  await expect(network).toContainText('出口网卡')
  await page.setViewportSize({ width: 390, height: 900 })
  await send(15_000, 'dev+houfeng.net-uplink', 0, true)
  await expect(value).toHaveText('↓ 0 B/s ↑ 0 B/s')
})

test('default window current network reads the raw latest sample while hover reads the bucket', async ({ page, api }) => {
  const base = profile('24h')
  const key = apiRouteKey('GET', `/api/monitoring-instances/${INSTANCE}/runtime-facts?window=24h`)
  const facts = base[key]!.body as Record<string, unknown>
  api.useProfile({
    ...base,
    [key]: { status: 200, body: {
      ...facts,
      window: {
        ...(facts.window as Record<string, unknown>),
        available_started_at: iso(START - 600_000), available_ended_at: iso(START - 300_000), sample_count: 3,
      },
      // The last 5-minute bucket keeps an older valid legacy row as history; the newer raw uplink baseline is invalid.
      latest_host_sample: { ...sample(START - 180_000), agent_version: 'dev+houfeng.net-uplink', network_rates_valid: false },
      host_metric_points: [
        bucket(START - 600_000, 1, 10 * 1024 * 1024, 'legacy'),
        bucket(START - 300_000, 2, 20 * 1024 * 1024, 'legacy'),
      ],
    } },
  })
  await api.allowRuntimeStream(INSTANCE)
  await page.goto(`/monitoring/${INSTANCE}`)
  await expect(page.getByRole('heading', { name: 'Tokyo Monitor', exact: true })).toBeVisible()
  const network = page.locator('.monitoring-detail-chart--network')
  const value = network.locator('.monitoring-detail-chart__value')
  const scope = network.locator('.monitoring-detail-chart__notes')
  await expect(scope).toContainText('出口网卡')
  await expect(value).toHaveText('↓ — ↑ —')

  const chart = network.getByRole('img', { name: /网络/ })
  const box = await chart.boundingBox()
  if (!box) throw new Error('network chart has no layout box')
  await chart.hover({ position: { x: box.width - 1, y: box.height / 2 } })
  await expect(value).toHaveText('↓ 20.0 MB/s ↑ 20.0 MB/s')
  await expect(scope).toContainText('旧版汇总')

  await page.mouse.move(0, 0)
  await expect(value).toHaveText('↓ — ↑ —')
  await expect(scope).toContainText('出口网卡')
})

test('a failed next window does not keep the previous window raw network rate', async ({ page, api }) => {
  api.useProfile({
    ...profile('24h'),
    [apiRouteKey('GET', `/api/monitoring-instances/${INSTANCE}/runtime-facts?window=7d`)]: {
      status: 503, body: { error: 'controlled metrics failure' },
    },
  })
  await api.allowRuntimeStream(INSTANCE)
  await page.goto(`/monitoring/${INSTANCE}`)
  const network = page.locator('.monitoring-detail-chart--network')
  const value = network.locator('.monitoring-detail-chart__value')
  const scope = network.locator('.monitoring-detail-chart__notes')
  await expect(scope).toContainText('旧版汇总')
  await expect(value).toHaveText('↓ 0 B/s ↑ 0 B/s')

  await page.getByRole('button', { name: '7d', exact: true }).click()
  await expect(page.getByRole('button', { name: '重试运行指标', exact: true })).toBeVisible()
  await expect(value).toHaveText('↓ — ↑ —')
  await expect(scope).not.toContainText('旧版汇总')
})

test('realtime does not show the historical raw network rate until its own stream sample arrives', async ({ page, api }) => {
  await page.clock.install({ time: new Date(START) })
  api.useProfile({
    ...profile('24h'),
    [apiRouteKey('GET', `/api/monitoring-instances/${INSTANCE}/runtime-facts?window=realtime`)]: {
      status: 503, body: { error: 'controlled metrics failure' },
    },
  })
  await api.allowRuntimeStream(INSTANCE)
  await page.goto(`/monitoring/${INSTANCE}`)
  const network = page.locator('.monitoring-detail-chart--network')
  const value = network.locator('.monitoring-detail-chart__value')
  const scope = network.locator('.monitoring-detail-chart__notes')
  await expect(scope).toContainText('旧版汇总')
  await expect(value).toHaveText('↓ 0 B/s ↑ 0 B/s')

  await page.getByRole('button', { name: '实时', exact: true }).click()
  await expect(page.getByRole('button', { name: '重试运行指标', exact: true })).toBeVisible()
  await expect.poll(async () => (await api.snapshotRuntimeStreamSockets())
    .filter((socket) => socket.phase === 'open' && !socket.url.includes('include_samples=false'))).toHaveLength(1)
  await expect(network.getByText('等待实时样本')).toBeVisible()
  await expect(value).toHaveText('↓ — ↑ —')
  await expect(scope).not.toContainText('旧版汇总')

  const at = START + 5_000
  await page.clock.setSystemTime(at)
  await api.sendRuntimeStreamMessage(INSTANCE, {
    type: 'host_sample', monitoring_instance_id: INSTANCE, received_at: iso(at),
    sample: { ...sample(at), agent_version: 'dev+houfeng.net-uplink', net_in_bytes_per_sec: 1024, net_out_bytes_per_sec: 2048 },
  })
  await expect(value).toHaveText('↓ 1.0 KB/s ↑ 2.0 KB/s')
  await expect(scope).toContainText('出口网卡')
})
