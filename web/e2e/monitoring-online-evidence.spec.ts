import type { Page } from '@playwright/test'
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
  const key = apiRouteKey('GET', `/api/monitoring-instances/${INSTANCE}/runtime-facts?window=${window}${window === 'realtime' ? '' : '&projection=detail'}`)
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

const profileFacts = (page: Page) => page.getByRole('region', { name: '实例资料' })
const heartbeatFact = (page: Page) => profileFacts(page).locator('dt').filter({ hasText: /^(上次可信心跳|在线证据)$/ }).locator('..')
const sampleFact = (page: Page) => profileFacts(page).locator('dt').filter({ hasText: '最近采样 / 运行' }).locator('..')
const networkLane = (page: Page) => page.locator('.tb-lane[data-lane="net"]')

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
  const host = page.getByRole('radiogroup', { name: '主机样本频率' })
  await expect(host.getByRole('radio', { name: '主机样本频率 3 秒' })).toBeChecked()
  await expect(page.getByRole('radiogroup', { name: 'TCP 默认频率' }).getByRole('radio', { name: 'TCP 默认频率 5 秒' })).toBeChecked()
  await expectNoDocumentOverflow(page)
  await page.setViewportSize({ width: 390, height: 900 })
  await page.getByLabel('探测原始层保留天数').scrollIntoViewIfNeeded()
  await expect(page.getByText('72 小时内保留明细', { exact: false })).toHaveCount(2)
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
  await expect(page.getByText('该窗口没有样本')).toHaveCount(4)
  await page.getByRole('button', { name: '1y' }).click()
  await expect(page.getByRole('slider', { name: /双主机对比曲线/ })).toHaveCount(4)
  await expect(page.getByText('归档精度 1 小时', { exact: false })).toBeVisible()
  await expect(page.getByRole('link', { name: 'Tokyo Monitor' }).first()).toHaveAttribute('href', `/monitoring/${INSTANCE}?window=1y`)
  await page.getByRole('slider', { name: /CPU.*双主机对比曲线/ }).hover()
  await expect(page.locator('.cmp-head-legend')).toHaveAttribute('data-actual-a', /.+/)
  await expect(page.locator('.cmp-head-legend')).toHaveAttribute('data-actual-b', /.+/)
  await expectNoDocumentOverflow(page)
  await page.setViewportSize({ width: 390, height: 900 })
  await expect.poll(() => page.locator('.cmp-obj__name').evaluateAll(nodes => nodes.filter(node => node.clientWidth >= 80).length)).toBe(2)
  const plot = page.getByRole('slider', { name: /CPU.*双主机对比曲线/ })
  await expect.poll(() => plot.evaluate(node => node.clientWidth)).toBeGreaterThan(200)
  await page.evaluate(() => document.fonts.ready)
  for (const width of [390, 320, 768, 1024, 1440]) {
    await page.setViewportSize({ width, height: 900 })
    const axis = page.locator('.cmp-axis')
    await expect(axis.locator('time').first()).toBeVisible()
    await expect(axis.locator('time').last()).toBeVisible()
    const ticks = await axis.locator('time:visible').evaluateAll(nodes => nodes.map(node => node.getBoundingClientRect()))
    expect(ticks.length).toBeGreaterThanOrEqual(3)
    for (let i = 1; i < ticks.length; i++) expect(ticks[i]!.left).toBeGreaterThanOrEqual(ticks[i - 1]!.right)
    await expectNoDocumentOverflow(page)
  }
})
test.describe('trend inspection', () => {
  test.use({ hasTouch: true })
  for (const [width, height] of [[390, 900], [390, 390], [390, 320], [320, 640]] as const) {
    test(`all eighteen readings stay visible and clear of the point at ${width}x${height}`, async ({ page, api }) => {
      await page.setViewportSize({ width, height })
      const base = profile('24h')
      const key = apiRouteKey('GET', `${recordPath}/runtime-facts?window=24h&projection=detail`)
      const points = [
        { ...bucket(START - 86400000, 1, 10, 'uplink'), disk_await_ms: 4.2, disk_queue_depth: 1.5, io_psi_some_pct: null, io_psi_full_pct: 0.3 },
        { ...bucket(START - 43200000, 1, 0, 'uplink'), mem_used_pct: 50, cpu_usage_pct: null, disk_await_ms: 0, disk_queue_depth: null, io_psi_some_pct: 12.5, io_psi_full_pct: 0 },
        { ...bucket(START, 1, 20, 'uplink'), disk_await_ms: null, disk_queue_depth: 0, io_psi_some_pct: 0, io_psi_full_pct: null },
      ]
      api.useProfile({ ...base, [key]: { status: 200, body: { ...base[key]!.body as object, host_metric_points: points,
        window: { key: '24h', started_at: points[0]!.observed_at, ended_at: iso(START), bucket_count: 288,
          available_started_at: points[0]!.observed_at, available_ended_at: iso(START), sample_count: 3 } } } })
      await api.allowRuntimeStream(INSTANCE)
      await page.goto(`/monitoring/${INSTANCE}`)
      for (const enlarged of [false, true]) {
        if (enlarged) await page.getByRole('button', { name: '放大 内存使用率' }).click()
        const plot = page.getByRole('slider', { name: enlarged ? '内存使用率 放大曲线' : '内存使用率', exact: true })
        await plot.evaluate(el => el.scrollIntoView({ block: 'center' }))
        await plot.tap()
        const tip = plot.locator('.tb-tip-all')
        await expect(tip.locator('[data-resource]')).toHaveCount(11)
        await expect(tip.locator('[data-field]')).toHaveCount(18)
        await expect(tip.locator('[data-field="cpu_usage_pct"]')).toHaveText('—')
        await expect(tip.locator('[data-field="mem_used_pct"]')).toContainText('50.0%')
        await expect(tip.locator('[data-field="net_in_bytes_per_sec"]')).toContainText('0 B/s')
        await expect(tip.locator('[data-field="disk_await_ms"]')).toHaveText(/^0(?:\.0+)?\s*ms$/)
        await expect(tip.locator('[data-field="disk_queue_depth"]')).toHaveText('—')
        const psiRow = tip.locator('[data-resource]').filter({ has: page.locator('[data-field="io_psi_some_pct"]') })
        await expect(psiRow).toHaveCount(1)
        await expect(psiRow.locator('[data-field]')).toHaveCount(2)
        await expect(psiRow.locator('[data-field="io_psi_some_pct"]')).toContainText('12.50%')
        await expect(psiRow.locator('[data-field="io_psi_full_pct"]')).toContainText('0.00%')
        await expect.poll(() => plot.evaluate(el => {
          const panel = el.querySelector('.tb-tip-all')!
          const surfaces = panel.classList.contains('is-split') ? [...panel.children] : [panel]
          const dot = el.querySelector('.tb-cursor em')!.getBoundingClientRect()
          const bounds = el.closest('.modal-body, .hf-scroll')!.getBoundingClientRect()
          const visible = [...panel.querySelectorAll('[data-field], time')].every(field => {
            const r = field.getBoundingClientRect()
            return r.left >= 0 && r.right <= innerWidth && r.top >= Math.max(0, bounds.top) && r.bottom <= Math.min(innerHeight, bounds.bottom)
          })
          const clear = surfaces.every(surface => {
            const box = surface.getBoundingClientRect()
            return box.bottom <= dot.top || box.top >= dot.bottom || box.right <= dot.left || box.left >= dot.right
          })
          return { visible, clear, dotVisible: dot.top >= bounds.top && dot.bottom <= bounds.bottom }
        })).toEqual({ visible: true, clear: true, dotVisible: true })
        await plot.tap()
        await expect(tip).toHaveCount(0)
        await plot.press('Home')
        await expect(tip.locator('[data-field="cpu_usage_pct"]')).toHaveText('12.0%')
        await expect(tip.locator('[data-field="disk_await_ms"]')).toHaveText(/^4\.20?\s*ms$/)
        await expect(tip.locator('[data-field="disk_queue_depth"]')).toHaveText(/^1\.50?\s*个$/)
        await expect(tip.locator('[data-field="io_psi_some_pct"]')).toContainText('—')
        await expect(tip.locator('[data-field="io_psi_full_pct"]')).toContainText('0.30%')
        await plot.press('Escape')
        await expect(tip).toHaveCount(0)
        await expect(plot).toBeVisible()
        await expectNoDocumentOverflow(page)
      }
    })
  }
  test('all lanes share scale, coincident baseline and near-point interactions', async ({ page, api }) => {
    const base = profile('24h')
    const key = apiRouteKey('GET', `${recordPath}/runtime-facts?window=24h&projection=detail`)
    const points = Array.from({ length: 288 }, (_, i) => bucket(START - (288 - i) * 300000, 1, 1000, 'uplink'))
    const facts = base[key]!.body as Record<string, unknown>
    const history = Array.from({ length: 720 }, (_, i) => bucket(START - (720 - i) * 3600000, 1, 1000, 'uplink'))
    api.useProfile({ ...base, [key]: { status: 200, body: { ...facts, host_metric_points: points,
      window: { key: '24h', started_at: iso(START - 86400000), ended_at: iso(START), bucket_count: 288,
        available_started_at: points[0]!.observed_at, available_ended_at: points.at(-1)!.observed_at, sample_count: 288 } } },
      [apiRouteKey('GET', `${recordPath}/runtime-facts?window=30d&projection=baseline`)]: { status: 200, body: {
        monitoring_instance_id: INSTANCE, read_at: iso(START), host_metric_points: history } },
    })
    await api.allowRuntimeStream(INSTANCE)
    await page.goto(`/monitoring/${INSTANCE}`)
    const region = page.getByRole('region', { name: '资源趋势' })
    await region.getByRole('button', { name: '七日基线' }).click()
    await expect(region.locator('.tb-lane .tb-base')).toHaveCount(8)
    const plot = region.getByRole('slider', { name: '内存使用率' })
    const tip = plot.locator('.tb-tip')
    await plot.hover({ position: { x: 5, y: 10 } })
    await expect(tip).toContainText('交换 0.0%')
    await expect(tip).toContainText('基线 40.0%')
    await expect(tip).not.toHaveClass(/is-left/)
    await plot.press('End')
    await expect(tip).toHaveClass(/is-left/)
    await plot.press('Escape')
    await plot.tap({ position: { x: 10, y: 10 } })
    await expect(tip).toBeVisible()
    await plot.tap({ position: { x: 10, y: 10 } })
    await expect(tip).toHaveCount(0)
    for (const button of await region.getByRole('button', { name: /^放大 / }).all()) {
      await region.getByRole('button', { name: '局部刻度' }).click()
      await button.click()
      const dialog = page.getByRole('dialog')
      await expect(dialog.getByRole('button', { name: '局部刻度' })).toHaveAttribute('aria-pressed', 'true')
      await expect(dialog.locator('.tb-base')).toHaveCSS('stroke-dasharray', /4px.*5\.5px/)
      await expect(dialog).toContainText('与主线重合')
      await dialog.getByRole('button', { name: '完整刻度' }).click()
      await page.keyboard.press('Escape')
      await expect(region.getByRole('button', { name: '完整刻度' })).toHaveAttribute('aria-pressed', 'true')
    }
  })
})

test('desktop zoom and selection cover disk latency, queue depth and I/O pressure lanes', async ({ page, api }) => {
  const base = profile('24h')
  const key = apiRouteKey('GET', `${recordPath}/runtime-facts?window=24h&projection=detail`)
  const points = [
    { ...bucket(START - 86400000, 1, 10, 'uplink'), disk_await_ms: 4.2, disk_queue_depth: 1.5, io_psi_some_pct: null, io_psi_full_pct: 0.3 },
    { ...bucket(START - 43200000, 1, 0, 'uplink'), disk_await_ms: 0, disk_queue_depth: null, io_psi_some_pct: 12.5, io_psi_full_pct: 0 },
    { ...bucket(START, 1, 20, 'uplink'), disk_await_ms: null, disk_queue_depth: 0, io_psi_some_pct: 0, io_psi_full_pct: null },
  ]
  api.useProfile({ ...base, [key]: { status: 200, body: { ...base[key]!.body as object, host_metric_points: points,
    window: { key: '24h', started_at: points[0]!.observed_at, ended_at: iso(START), bucket_count: 288,
      available_started_at: points[0]!.observed_at, available_ended_at: iso(START), sample_count: 3 } } } })
  await api.allowRuntimeStream(INSTANCE)
  await page.goto(`/monitoring/${INSTANCE}`)

  const region = page.getByRole('region', { name: '资源趋势' })
  await expect(region.locator('.tb-lane')).toHaveCount(11)
  for (const title of ['磁盘延迟', '队列深度', 'I/O 压力'] as const) {
    await expect(region.getByRole('slider', { name: title, exact: true })).toBeVisible()
    await expect(region.getByRole('button', { name: `放大 ${title}`, exact: true })).toBeVisible()
  }

  const latencyPlot = region.getByRole('slider', { name: '磁盘延迟', exact: true })
  const queueLane = region.locator('.tb-lane').filter({ has: page.getByRole('slider', { name: '队列深度', exact: true }) })
  const psiLane = region.locator('.tb-lane').filter({ has: page.getByRole('slider', { name: 'I/O 压力', exact: true }) })
  await latencyPlot.scrollIntoViewIfNeeded()
  const box = await latencyPlot.boundingBox()
  if (!box) throw new Error('disk latency chart has no layout box')
  await latencyPlot.click({ position: { x: box.width / 2, y: box.height / 2 } })
  await expect(latencyPlot.locator('.tb-tip')).toContainText(/0(?:\.0+)?\s*ms/)
  await expect(queueLane.locator('.hf-readout')).toHaveText('—')
  await expect(psiLane.locator('.hf-readout')).toContainText('12.50%')
  await expect(psiLane.locator('.tb-key > small')).toContainText('0.00%')

  await region.getByRole('button', { name: '放大 磁盘延迟', exact: true }).click()
  const dialog = page.getByRole('dialog')
  const latencyDialogPlot = dialog.getByRole('slider', { name: '磁盘延迟 放大曲线', exact: true })
  const dialogTip = latencyDialogPlot.locator('.tb-tip-all')
  await expect(dialogTip.locator('[data-resource]')).toHaveCount(11)
  await expect(dialogTip.locator('[data-field]')).toHaveCount(18)
  await expect(dialogTip.locator('.tb-tip-row.is-active [data-field="disk_await_ms"]')).toHaveText(/^0(?:\.0+)?\s*ms$/)
  await expect(dialogTip.locator('[data-field="disk_queue_depth"]')).toHaveText('—')
  await expect(dialogTip.locator('[data-field="io_psi_some_pct"]')).toContainText('12.50%')
  await expect(dialogTip.locator('[data-field="io_psi_full_pct"]')).toContainText('0.00%')

  await latencyDialogPlot.press('Home')
  await expect(dialogTip.locator('[data-field="disk_await_ms"]')).toHaveText(/^4\.20?\s*ms$/)
  await expect(dialogTip.locator('[data-field="disk_queue_depth"]')).toHaveText(/^1\.50?\s*个$/)
  await expect(dialogTip.locator('[data-field="io_psi_some_pct"]')).toContainText('—')
  await expect(dialogTip.locator('[data-field="io_psi_full_pct"]')).toContainText('0.30%')

  await latencyDialogPlot.press('End')
  await expect(dialogTip.locator('[data-field="disk_await_ms"]')).toHaveText('—')
  await expect(dialogTip.locator('[data-field="disk_queue_depth"]')).toHaveText(/^0(?:\.0+)?\s*个$/)
  await expect(dialogTip.locator('[data-field="io_psi_some_pct"]')).toContainText('0.00%')
  await expect(dialogTip.locator('[data-field="io_psi_full_pct"]')).toContainText('—')

  await latencyDialogPlot.press('Escape')
  await expect(dialogTip).toHaveCount(0)
  await expect(dialog).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(dialog).toHaveCount(0)

  await region.getByRole('button', { name: '放大 队列深度', exact: true }).click()
  const queueDialogPlot = dialog.getByRole('slider', { name: '队列深度 放大曲线', exact: true })
  await queueDialogPlot.press('Home')
  await expect(queueDialogPlot.locator('.tb-tip-row.is-active [data-field="disk_queue_depth"]')).toHaveText(/^1\.50?\s*个$/)
  await expect(dialog.locator('.tb-dialog__active')).toContainText(/1\.50?\s*个/)
  await queueDialogPlot.press('Escape')
  await expect(queueDialogPlot.locator('.tb-tip-all')).toHaveCount(0)
  await page.keyboard.press('Escape')
  await expect(dialog).toHaveCount(0)

  await region.getByRole('button', { name: '放大 I/O 压力', exact: true }).click()
  const psiDialogPlot = dialog.getByRole('slider', { name: 'I/O 压力 放大曲线', exact: true })
  await psiDialogPlot.press('Home')
  await psiDialogPlot.press('ArrowRight')
  const activePsiRow = psiDialogPlot.locator('.tb-tip-row.is-active')
  await expect(activePsiRow.locator('[data-field]')).toHaveCount(2)
  await expect(activePsiRow.locator('[data-field="io_psi_some_pct"]')).toContainText('12.50%')
  await expect(activePsiRow.locator('[data-field="io_psi_full_pct"]')).toContainText('0.00%')
  await expect.poll(() => psiDialogPlot.evaluate(plot => {
    const tip = plot.querySelector('.tb-tip-all')!.getBoundingClientRect()
    const bounds = plot.getBoundingClientRect()
    return tip.top >= bounds.top && tip.bottom <= bounds.bottom
  })).toBe(true)
  await expect(dialog.locator('.tb-dialog__active')).toContainText('12.50%')
  await expect(dialog.locator('.tb-dialog__active')).toContainText('0.00%')
  await psiDialogPlot.press('Escape')
  await expect(psiDialogPlot.locator('.tb-tip-all')).toHaveCount(0)
  await page.keyboard.press('Escape')
  await expect(dialog).toHaveCount(0)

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
  api.useProfile({ ...base, [apiRouteKey('GET', `${recordPath}/runtime-facts?window=90d&projection=detail`)]: {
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
  await expect(page.getByText('覆盖不完整', { exact: true })).toBeVisible()
  await api.assertRuntimeStreamConnected(INSTANCE, false)
  await page.getByRole('button', { name: '归档与心跳', exact: true }).click()
  await page.getByText(/归档统计 · 8/).click()
  await page.getByRole('button', { name: /CPU 使用率峰值/ }).press('Enter')
  await page.getByRole('dialog', { name: '归档与心跳统计' }).getByRole('button', { name: /关闭/ }).click()
  const memory = page.locator('.tb-lane[data-lane="mem"]')
  await expect(memory.locator('.hf-readout')).toContainText('22.0')
  const heartbeat = page.locator('.tb-beats')
  await expect(heartbeat).toContainText('最长 31 秒')
  await expectNoDocumentOverflow(page)
  await page.setViewportSize({ width: 390, height: 900 })
  await expect(heartbeat.locator('.tb-pulse i').first()).toBeVisible()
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
  await expect(heartbeatFact(page)).toContainText('上次可信心跳')
  const notices = page.locator('.md-notices')
  await notices.getByRole('button', { name: /^另有 .* 条/ }).click()
  await expect(page.getByText('等待重新连接', { exact: true })).toBeVisible()
  await api.assertRuntimeStreamConnected(INSTANCE, false)
  await api.sendRuntimeStreamMessage(INSTANCE, evidence(START, START - 300000))
  const heartbeat = heartbeatFact(page)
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
  expect(api.requestCount('GET', `${recordPath}/runtime-facts?window=24h&projection=detail`)).toBe(1)
  expect(await api.snapshotRuntimeStreamSockets()).toHaveLength(1)
})

test('monitoring detail resumes ordinary timeout display when grace expires without a new heartbeat', async ({ page, api }) => {
  await page.clock.install({ time: new Date(START) })
  const waiting = { ...reconnectRecord(), heartbeat_reconnect_until: iso(START + 8000) }
  api.useProfile({ ...profile('24h'), [recordKey]: { status: 200, body: waiting } })
  await api.allowRuntimeStream(INSTANCE)
  await page.goto(`/monitoring/${INSTANCE}`)
  await expect(heartbeatFact(page)).toContainText('上次可信心跳')
  await page.locator('.md-notices').getByRole('button', { name: /^另有 .* 条/ }).click()
  await expect(page.getByText('等待重新连接', { exact: true })).toBeVisible()
  await api.sendRuntimeStreamMessage(INSTANCE, evidence(START, START - 300000))
  await expect(heartbeatFact(page)).toContainText('5 分钟前')
  await page.clock.fastForward(8000)
  await expect(page.getByText('等待重新连接')).toHaveCount(0)
  await expect(page.locator('.md-notices').getByText('心跳过期', { exact: true })).toBeVisible()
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
  await expect(heartbeatFact(page)).toContainText('刚刚')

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
    await expect(heartbeatFact(page)).toContainText('刚刚')
    await expect(sampleFact(page)).toContainText('刚刚')
    await expect(page.locator('.tb-lane[data-lane="cpu"] .hf-readout')).toContainText(`${12 + day}.0%`)
    await expect(page.locator('.md-notices').getByText('心跳过期', { exact: true })).toHaveCount(0)
  }
  await expect(sampleFact(page)).toContainText('1小时')
  expect(api.requestCount('GET', `/api/monitoring-instances/${INSTANCE}/runtime-facts?window=realtime`)).toBe(1)

  await api.disconnectRuntimeStream(INSTANCE)
  await expect(page.getByText('在线证据更新中断', { exact: true })).toBeVisible()
  await expect(heartbeatFact(page)).toContainText('待确认')
  await expect(page.getByText(/保留上次读取结果/)).toBeVisible()
  await page.clock.fastForward(2000)
  await expect.poll(() => api.snapshotRuntimeStreamSockets()).toHaveLength(2)
  await api.sendRuntimeStreamMessage(INSTANCE, evidence(START + 4 * 86400000 + 2000))
  await expect(page.getByText('在线证据更新中断', { exact: true })).toHaveCount(0)
  await expect(heartbeatFact(page)).toContainText('刚刚')
})

test('historical windows share online evidence and refresh only the selected snapshot', async ({ page, api }) => {
  const base = profile('24h')
  const detailPath = (key: string) => `${recordPath}/runtime-facts?window=${key}&projection=detail`
  const facts = base[apiRouteKey('GET', detailPath('24h'))]!.body as { window: { key: string } }
  const windows = ['7d', '30d', '90d', '1y', 'all']
  const routes = { ...base }
  for (const key of windows) {
    routes[apiRouteKey('GET', detailPath(key))] = { status: 200, body: { ...facts, window: { ...facts.window, key } } }
  }
  api.useProfile(routes)
  await api.allowRuntimeStream(INSTANCE)
  await page.goto(`/monitoring/${INSTANCE}`)
  await expect(page.locator('.tb-empty')).toContainText('该窗口没有样本')
  await api.assertRuntimeStreamConnected(INSTANCE, false)
  await api.sendRuntimeStreamMessage(INSTANCE, evidence(START))
  await expect(heartbeatFact(page)).toContainText('刚刚')
  for (const [index, key] of windows.entries()) {
    await page.getByRole('button', { name: key === 'all' ? '全部' : key, exact: true }).click()
    await expect.poll(() => api.requestCount('GET', detailPath(key))).toBe(1)
    await expect(page.locator('.tb-empty')).toContainText('该窗口没有样本')
    await api.sendRuntimeStreamMessage(INSTANCE, evidence(START + (index + 1) * 1000))
    await expect(heartbeatFact(page)).toContainText('刚刚')
  }
  expect(api.requestCount('GET', recordPath)).toBe(1)
  await page.getByRole('button', { name: '刷新', exact: true }).click()
  await expect.poll(() => api.requestCount('GET', detailPath('all'))).toBe(2)
  await expect.poll(() => api.requestCount('GET', recordPath)).toBe(2)
  expect(await api.snapshotRuntimeStreamSockets()).toHaveLength(1)
  await api.assertRuntimeStreamConnected(INSTANCE, false)
})
test('historical header reaches exact heartbeat timeout and recovers without refetching charts', async ({ page, api }) => {
  api.useProfile(profile('24h'))
  await api.allowRuntimeStream(INSTANCE)
  await page.goto(`/monitoring/${INSTANCE}`)
  await expect(page.getByRole('heading', { name: 'Tokyo Monitor', exact: true })).toBeVisible()
  await api.assertRuntimeStreamConnected(INSTANCE, false)
  const historyBefore = await page.locator('.tb-board svg path').evaluateAll((paths) => paths.map((path) => path.getAttribute('d')))
  await api.sendRuntimeStreamMessage(INSTANCE, evidence(START))
  await api.sendRuntimeStreamMessage(INSTANCE, evidence(START + 59000, START))
  await expect(page.locator('.md-notices').getByText('心跳过期', { exact: true })).toHaveCount(0)
  await api.sendRuntimeStreamMessage(INSTANCE, evidence(START + 60000, START))
  await expect(page.locator('.md-notices').getByText('心跳过期', { exact: true })).toBeVisible()
  await expect(sampleFact(page)).toContainText('1 分钟前')
  await api.sendRuntimeStreamMessage(INSTANCE, evidence(START + 65000))
  await expect(page.locator('.md-notices').getByText('心跳过期', { exact: true })).toHaveCount(0)
  await expect(heartbeatFact(page)).toContainText('刚刚')
  expect(api.requestCount('GET', `/api/monitoring-instances/${INSTANCE}/runtime-facts?window=24h&projection=detail`)).toBe(1)
  expect(await page.locator('.tb-board svg path').evaluateAll((paths) => paths.map((path) => path.getAttribute('d')))).toEqual(historyBefore)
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
  await expect(heartbeatFact(page)).toContainText('刚刚')
  await expect(page.getByText('在线证据自动更新不可用', { exact: true })).toHaveCount(0)
})

test('realtime chart reread failure retains old chart and exposes local retry', async ({ page, api }) => {
  await page.clock.install({ time: new Date(START) })
  const good = profile('realtime')
  api.useProfile(good)
  await api.allowRuntimeStream(INSTANCE)
  await page.goto(`/monitoring/${INSTANCE}?window=realtime`)
  await expect(sampleFact(page)).toBeVisible()
  await api.sendRuntimeStreamMessage(INSTANCE, evidence(START))
  api.useProfile({
    ...good,
    [apiRouteKey('GET', `/api/monitoring-instances/${INSTANCE}/runtime-facts?window=realtime`)]: {
      status: 503, body: { error: 'controlled metrics failure' },
    },
  })
  await api.disconnectRuntimeStream(INSTANCE)
  await page.locator('.md-notices').getByRole('button', { name: /^另有 .* 条/ }).click()
  await expect(page.getByText(/运行指标刷新失败，仍显示上次结果/)).toBeVisible()
  await expect(sampleFact(page)).toContainText('1小时')
  api.useProfile(good)
  await page.getByRole('button', { name: '重试运行指标', exact: true }).click()
  await expect(page.getByText(/运行指标刷新失败，仍显示上次结果/)).toHaveCount(0)
})

test('network readout drops the old rate until the new uplink baseline is usable', async ({ page, api }) => {
  await page.clock.install({ time: new Date(START) })
  api.useProfile(profile('realtime'))
  await api.allowRuntimeStream(INSTANCE)
  await page.goto(`/monitoring/${INSTANCE}?window=realtime`)
  await expect(page.getByRole('heading', { name: 'Tokyo Monitor', exact: true })).toBeVisible()
  await expect.poll(async () => (await api.snapshotRuntimeStreamSockets()).filter((socket) => socket.phase === 'open')).toHaveLength(1)
  await api.assertRuntimeStreamConnected(INSTANCE)
  const network = networkLane(page)
  const value = network.locator('.hf-readout')
  const send = async (offset: number, version: string, rate: number, valid: boolean) => {
    const at = START + offset
    await page.clock.setSystemTime(at)
    await api.sendRuntimeStreamMessage(INSTANCE, {
      type: 'host_sample', monitoring_instance_id: INSTANCE, received_at: iso(at),
      sample: { ...sample(at), agent_version: version, network_rates_valid: valid, net_in_bytes_per_sec: rate },
    })
  }
  await send(5_000, 'v1.29.0', 20 * 1024 * 1024, true)
  await expect(value).toHaveText(/20\.0\s*MB\/s/)
  await expect(network.locator('.tb-key > small')).toContainText('上行 0 B/s')
  await expect(network).toContainText('旧版汇总')
  await send(10_000, 'dev+houfeng.net-uplink', 0, false)
  await expect(value).toHaveText('—')
  await expect(network.locator('.tb-key > small')).toContainText('上行 —')
  await expect(network).toContainText('出口网卡')
  await page.setViewportSize({ width: 390, height: 900 })
  await send(15_000, 'dev+houfeng.net-uplink', 0, true)
  await expect(value).toHaveText(/0\s*B\/s/)
  await expect(network.locator('.tb-key > small')).toContainText('上行 0 B/s')
})

test('default window current network reads the raw latest sample while hover reads the bucket', async ({ page, api }) => {
  const base = profile('24h')
  const key = apiRouteKey('GET', `/api/monitoring-instances/${INSTANCE}/runtime-facts?window=24h&projection=detail`)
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
  const network = networkLane(page)
  const value = network.locator('.hf-readout')
  const scope = network.locator('.tb-key > small')
  await expect(scope).toContainText('出口网卡')
  await expect(value).toHaveText('—')
  await expect(scope).toContainText('上行 —')

  const chart = network.getByRole('slider', { name: '网络下行' })
  const box = await chart.boundingBox()
  if (!box) throw new Error('network chart has no layout box')
  await chart.hover({ position: { x: box.width - 1, y: box.height / 2 } })
  await expect(value).toHaveText(/20\.0\s*MB\/s/)
  await expect(scope).toContainText('上行 20.0 MB/s')
  await expect(scope).toContainText('旧版汇总')

  await page.mouse.move(0, 0)
  await expect(value).toHaveText('—')
  await expect(scope).toContainText('上行 —')
  await expect(scope).toContainText('出口网卡')
})

test('a failed next window does not keep the previous window raw network rate', async ({ page, api }) => {
  api.useProfile({
    ...profile('24h'),
    [apiRouteKey('GET', `/api/monitoring-instances/${INSTANCE}/runtime-facts?window=7d&projection=detail`)]: {
      status: 503, body: { error: 'controlled metrics failure' },
    },
  })
  await api.allowRuntimeStream(INSTANCE)
  await page.goto(`/monitoring/${INSTANCE}`)
  const network = networkLane(page)
  const snapshot = page.locator('.tb-empty')
  await expect(snapshot).toContainText('该窗口没有样本')
  await expect(snapshot).toContainText('最新网络')
  await expect(snapshot).toContainText('下行 0 B/s')
  await expect(snapshot).toContainText('上行 0 B/s')
  await expect(snapshot).toContainText('旧版汇总')
  await expect(network).toHaveCount(0)

  await page.getByRole('button', { name: '7d', exact: true }).click()
  await expect(page.getByRole('button', { name: '重试运行指标', exact: true })).toBeVisible()
  await expect(network).toHaveCount(0)
  await expect(snapshot).not.toContainText('旧版汇总')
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
  const network = networkLane(page)
  const snapshot = page.locator('.tb-empty')
  await expect(snapshot).toContainText('该窗口没有样本')
  await expect(snapshot).toContainText('最新网络')
  await expect(snapshot).toContainText('下行 0 B/s')
  await expect(snapshot).toContainText('上行 0 B/s')
  await expect(snapshot).toContainText('旧版汇总')
  await expect(network).toHaveCount(0)

  await page.getByRole('button', { name: '实时', exact: true }).click()
  await expect(page.getByRole('button', { name: '重试运行指标', exact: true })).toBeVisible()
  await expect.poll(async () => (await api.snapshotRuntimeStreamSockets())
    .filter((socket) => socket.phase === 'open' && !socket.url.includes('include_samples=false'))).toHaveLength(1)
  await expect(page.getByText('等待实时样本', { exact: true })).toBeVisible()
  await expect(network).toHaveCount(0)
  await expect(snapshot).not.toContainText('旧版汇总')

  const value = network.locator('.hf-readout')
  const scope = network.locator('.tb-key > small')
  const at = START + 5_000
  await page.clock.setSystemTime(at)
  await api.sendRuntimeStreamMessage(INSTANCE, {
    type: 'host_sample', monitoring_instance_id: INSTANCE, received_at: iso(at),
    sample: { ...sample(at), agent_version: 'dev+houfeng.net-uplink', net_in_bytes_per_sec: 1024, net_out_bytes_per_sec: 2048 },
  })
  await expect(value).toHaveText(/1\.0\s*KB\/s/)
  await expect(scope).toContainText('上行 2.0 KB/s')
  await expect(scope).toContainText('出口网卡')
})
