import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { resolveThresholds } from '../../config/thresholds'
import { withHostEventPoints } from '../../lib/hostEventPoints'
import type { HostMetricPoint, TelemetryWindow } from '../../lib/types'
import { MonitoringDetailObservations } from './MonitoringDetailObservations'
import { durationLabel, heartbeatStats } from './metricHistory'
import { baselineAt, clock } from './trendModel'

const fetchBaseline = vi.hoisted(() => vi.fn())
vi.mock('../../lib/api', () => ({ getMonitoringInstanceBaseline: fetchBaseline }))

vi.mock('../../lib/auth-context', () => ({
  useAuth: () => ({ loading: false, status: 'anonymous', user: null }),
}))

function lane(name: string) {
  return screen.getByRole('slider', { name }).closest<HTMLElement>('.tb-lane')!
}

function openStats() {
  fireEvent.click(screen.getByRole('button', { name: '归档与心跳' }))
  return within(screen.getByRole('dialog', { name: '归档与心跳统计' }))
}

const start = '2026-01-01T00:00:00Z'
const peak = '2026-01-01T00:01:09Z'
const next = '2026-01-01T00:08:45Z'
const window = {
  key: '90d', started_at: start, ended_at: '2026-04-01T00:00:00Z', bucket_count: 360,
  available_started_at: peak, available_ended_at: next, sample_count: 10,
}

function entry(bucket_at: string, payload: Partial<TelemetryWindow['payload']>): TelemetryWindow {
  return { kind: 'host', bucket_at, span_seconds: 300, payload: {
    First: bucket_at, Last: bucket_at, N: 1, Maintenance: 0, Backfilled: 0, Points: null, Events: null, Stats: null,
    Gaps: 0, MaxGapMS: 0, Partial: false, ...payload,
  } }
}

function point(observed_at: string, cpu_usage_pct: number | null, mem_used_pct: number | null): HostMetricPoint {
  return { observed_at, sample_count: 1, precision_seconds: 300, cpu_usage_pct, mem_used_pct,
    cpu_iowait_pct: null, disk_used_pct: null, inode_used_pct: null, load_5: null, net_in_bytes_per_sec: null, net_out_bytes_per_sec: null }
}

function rawPoint(observed_at: string, cpu_usage_pct: number | null, mem_used_pct: number | null, sample_count = 1): HostMetricPoint {
  return { observed_at, sample_count, cpu_usage_pct, mem_used_pct,
    cpu_iowait_pct: null, disk_used_pct: null, inode_used_pct: null, load_5: null, net_in_bytes_per_sec: null, net_out_bytes_per_sec: null }
}

type BaselinePayload = {
  monitoring_instance_id: string
  read_at: string
  host_metric_points: HostMetricPoint[]
}

function baselineResponse(instanceId: string, readAt: string, host_metric_points: HostMetricPoint[]): BaselinePayload {
  return { monitoring_instance_id: instanceId, read_at: readAt, host_metric_points }
}

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason?: unknown) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

function subpaths(d: string | null | undefined) {
  const result: Array<Array<{ cmd: 'M' | 'L'; x: number; y: number }>> = []
  for (const match of (d ?? '').matchAll(/([ML])(-?\d+(?:\.\d+)?) (-?\d+(?:\.\d+)?)/g)) {
    const cmd = match[1] as 'M' | 'L'
    const pt = { cmd, x: Number(match[2]), y: Number(match[3]) }
    if (cmd === 'M' || !result.length) result.push([pt])
    else result[result.length - 1]!.push(pt)
  }
  return result
}

const props = {
  instanceId: 'mi_001',
  window, timeWindow: '90d' as const, metricPoints: [point(peak, 98, 12), point(next, 8, 91)],
  sample: null, networkSample: null, thresholds: null, loading: false, error: null, onRetryThresholds: () => {},
}

describe('archive and heartbeat histories', () => {
  beforeEach(() => {
    fetchBaseline.mockReset()
  })

  it('tracks the 30d snapshot through retry and empty buckets without another request', () => {
    const retry = vi.fn()
    const current = { ...props, timeWindow: '30d' as const, metricPoints: [rawPoint(start, 0, 0, 0)], onRetryRuntimeFacts: retry }
    const { rerender } = render(<MonitoringDetailObservations {...current} loading />)
    fireEvent.click(screen.getByRole('button', { name: '七日基线' }))
    expect(screen.getByText('读取基线…')).toBeVisible()
    rerender(<MonitoringDetailObservations {...current} error="timeout" />)
    fireEvent.click(screen.getByRole('button', { name: '重试' }))
    expect(retry).toHaveBeenCalledOnce()
    rerender(<MonitoringDetailObservations {...current} />)
    expect(screen.getByText('无七日基线数据')).toBeVisible()
    expect(fetchBaseline).not.toHaveBeenCalled()
  })

  it.each([1, 5, 15])('respects the configured %i minute realtime tier for sparse curves and silence', minutes => {
    const hostPeriodMs = minutes * 60000
    const latest = Date.parse(start)
    const view = (gap: number) => <MonitoringDetailObservations {...props} timeWindow="realtime" hostPeriodMs={hostPeriodMs}
      snapshotReadAt={new Date(latest + hostPeriodMs * 0.9)}
      metricPoints={[rawPoint(new Date(latest - gap).toISOString(), 10, 20), rawPoint(start, 11, 21)]} />
    const { container, rerender } = render(view(hostPeriodMs))
    expect(subpaths(lane('CPU 使用率').querySelector('.tb-main')?.getAttribute('d'))).toHaveLength(1)
    expect(container.querySelector('.tb-silence')).toBeNull()
    rerender(view(40 * 60000))
    expect(subpaths(lane('CPU 使用率').querySelector('.tb-main')?.getAttribute('d'))).toHaveLength(2)
  })

  it.each([3, 5, 2400])('distinguishes a sparse realtime gap of %i seconds from continuous samples', seconds => {
    const points = [rawPoint(start, 20, 30), rawPoint(new Date(Date.parse(start) + seconds * 1000).toISOString(), 21, 31)]
    render(<MonitoringDetailObservations {...props} timeWindow="realtime" metricPoints={points} />)
    expect(subpaths(lane('CPU 使用率').querySelector('.tb-main')?.getAttribute('d'))).toHaveLength(seconds === 2400 ? 2 : 1)
  })

  it.each([
    ['realtime', 1, 720], ['24h', 24, 288], ['7d', 168, 336],
    ['30d', 720, 720], ['90d', 2160, 720], ['1y', 8760, 730],
  ] as const)('keeps all eight %s tails continuous after gaps and archives', (key, hours, count) => {
    const end = Date.parse(start)
    const step = hours * 3600000 / count
    const tail = Math.min(count - 3, 72 * 3600000 / step)
    const at = (offset: number) => new Date(end - offset * step).toISOString()
    const make = (offset: number): HostMetricPoint => ({ ...rawPoint(at(offset), 22, 30), disk_used_pct: 9, inode_used_pct: 4,
      load_5: 1, cpu_iowait_pct: 2, net_in_bytes_per_sec: 10, disk_read_bytes_per_sec: 12, network_rate_scope: 'uplink' })
    const archives = hours > 72 ? Array.from({ length: 20 }, (_, i) => ({ ...make(tail + (20 - i) / 20), precision_seconds: 300 })) : []
    const metricPoints = [make(tail + 3), { ...make(tail + 2), sample_count: 0 }, ...archives,
      ...Array.from({ length: tail }, (_, i) => make(tail - i))]
    const range = { ...window, key, started_at: at(count), ended_at: at(0), bucket_count: count, available_started_at: metricPoints[0]!.observed_at }
    const { container } = render(<MonitoringDetailObservations {...props} timeWindow={key} window={range} metricPoints={metricPoints} />)
    const lines = container.querySelectorAll('.tb-lane .tb-main')
    expect(lines).toHaveLength(8)
    for (const line of lines) expect(subpaths(line.getAttribute('d')).map(seg => seg.length)).toEqual([1, archives.length + tail])
    expect(container.querySelector('.tb-silence')).toBeNull()
  })

  it.each([[5, 5], [25, 20]])('shows effective IOWait notice at floor %i without moving the alert midpoint', (floor, warning) => {
    const thresholds = resolveThresholds({ iowait_warning_pct: 20, iowait_critical_pct: 50, triggers: { resource: { iowait_notice_floor_pct: floor } } })
    render(<MonitoringDetailObservations {...props} thresholds={thresholds} metricPoints={[{ ...point(start, 9, 22), cpu_iowait_pct: 8 }]} />)
    fireEvent.click(screen.getByRole('button', { name: '放大 I/O 等待' }))
    expect(screen.getByRole('dialog')).toHaveTextContent(`关注 ≥ ${warning}%，告警 ≥ 35%，严重 ≥ 50%`)
  })

  it('requires four distinct sampled days for the seven-day median, even across long outages', () => {
    const at = Date.parse(start)
    const days = [1, 3, 5, 7].map(day => ({ ...point(start, day, 12), t: at - day * 86400000 })).reverse()
    expect(baselineAt(days.slice(1), at, 'cpu_usage_pct')).toBeNull()
    expect(baselineAt(days, at, 'cpu_usage_pct')).toBe(4)
    days[0]!.sample_count = 0
    expect(baselineAt(days, at, 'cpu_usage_pct')).toBeNull()
  })

  it('picks the nearest valid reading within ±30m even when closer samples are invalid, preserves zeros, and excludes points outside 30m', () => {
    const at = Date.parse('2026-02-01T12:00:00Z')
    const day = 86_400_000
    const min = 60_000
    const pt = (t: number, cpu_usage_pct: number | null, sample_count = 1) => ({
      ...point(new Date(t).toISOString(), cpu_usage_pct, 12),
      sample_count,
      t,
    })

    // Dense 5-minute archive on day -6 (2h away from target) must not shrink the ±30m tolerance on other days.
    const denseDay = Array.from({ length: 20 }, (_, i) => pt(at - 6 * day + 2 * 3_600_000 + i * 5 * min, 90))
    const history = [
      ...denseDay,
      // Day -5: exact -30m boundary is included (value 10).
      pt(at - 5 * day - 30 * min, 10),
      // Day -4: invalid nearest (+1m, sample_count=0 decoy 99), invalid next (-5m, null), valid 0 (+12m), farther valid (+25m).
      pt(at - 4 * day - 5 * min, null),
      pt(at - 4 * day + 1 * min, 99, 0),
      pt(at - 4 * day + 12 * min, 0),
      pt(at - 4 * day + 25 * min, 80),
      // Day -3: invalid nearest (-1m, sample_count=0), closer valid on the left (-8m, value 20), farther valid on the right (+10m, value 70).
      pt(at - 3 * day - 8 * min, 20),
      pt(at - 3 * day - 1 * min, 95, 0),
      pt(at - 3 * day + 10 * min, 70),
      // Day -2: only invalid inside ±30m and valid just outside at +30m+1ms -> excluded.
      pt(at - 2 * day, null),
      pt(at - 2 * day + 30 * min + 1, 60),
      // Day -1: closer -30m-1ms excluded; exact +30m valid 0 included.
      pt(at - 1 * day - 30 * min - 1, 50),
      pt(at - 1 * day + 30 * min, 0),
    ].sort((a, b) => a.t - b.t)

    // Included days: -5 (10), -4 (0), -3 (20), -1 (0) -> sorted [0, 0, 10, 20] -> median 5.
    expect(baselineAt(history, at, 'cpu_usage_pct')).toBe(5)
    // Dropping day -5 leaves only 3 valid days; day -2's +30m+1ms point must not rescue it.
    expect(baselineAt(history.filter(p => p.t !== at - 5 * day - 30 * min), at, 'cpu_usage_pct')).toBeNull()
    // Four zero-valued days produce a valid 0 baseline rather than null.
    expect(baselineAt([4, 3, 2, 1].map(d => pt(at - d * day, 0)), at, 'cpu_usage_pct')).toBe(0)
  })

  it('loads the baseline on demand, offers retry, and does not carry a pin to another host', async () => {
    fetchBaseline.mockRejectedValueOnce(new Error('offline')).mockResolvedValueOnce(baselineResponse('mi_001', start, []))
    const { rerender } = render(<MonitoringDetailObservations {...props} />)
    const cpu = screen.getByRole('slider', { name: 'CPU 使用率' })
    fireEvent.keyDown(cpu, { key: 'Home' })
    expect(cpu.getAttribute('aria-valuetext')).toMatch(/98\.0%/)
    expect(fetchBaseline).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('button', { name: '七日基线' }))
    expect(await screen.findByText(/七日基线读取失败/)).toBeVisible()
    expect(fetchBaseline).toHaveBeenCalledWith('mi_001', expect.any(AbortSignal))
    fireEvent.click(screen.getByRole('button', { name: '重试' }))
    expect(await screen.findByText('无七日基线数据')).toBeVisible()
    rerender(<MonitoringDetailObservations {...props} instanceId="mi_002" timeWindow="30d" />)
    expect(cpu.getAttribute('aria-valuetext')).toMatch(/最新/)
    expect(screen.getByText(/同期样本不足/)).toBeVisible()
    expect(fetchBaseline).toHaveBeenCalledTimes(2)
  })

  it('aborts stale baseline requests and ignores their late outcomes on host switch, 30d switch, or unmount', async () => {
    const firstReq = deferred<BaselinePayload>()
    const secondReq = deferred<BaselinePayload>()
    const thirdReq = deferred<BaselinePayload>()
    const fourthReq = deferred<BaselinePayload>()
    fetchBaseline
      .mockReturnValueOnce(firstReq.promise)
      .mockReturnValueOnce(secondReq.promise)
      .mockReturnValueOnce(thirdReq.promise)
      .mockReturnValueOnce(fourthReq.promise)

    const { rerender, unmount } = render(<MonitoringDetailObservations {...props} />)
    fireEvent.click(screen.getByRole('button', { name: '七日基线' }))
    const signal1 = fetchBaseline.mock.calls[0]?.[1] as AbortSignal
    expect(fetchBaseline).toHaveBeenNthCalledWith(1, 'mi_001', expect.any(AbortSignal))
    expect(signal1.aborted).toBe(false)

    rerender(<MonitoringDetailObservations {...props} instanceId="mi_002" />)
    const signal2 = fetchBaseline.mock.calls[1]?.[1] as AbortSignal
    expect(signal1.aborted).toBe(true)
    expect(fetchBaseline).toHaveBeenNthCalledWith(2, 'mi_002', expect.any(AbortSignal))
    expect(signal2.aborted).toBe(false)

    await act(async () => {
      secondReq.resolve(baselineResponse('mi_002', next, []))
    })
    expect(await screen.findByText('无七日基线数据')).toBeVisible()

    const staleHistory = [4, 3, 2, 1].flatMap(d => [
      point(new Date(Date.parse(peak) - d * 86_400_000).toISOString(), 42, 20),
      point(new Date(Date.parse(next) - d * 86_400_000).toISOString(), 42, 20),
    ])
    await act(async () => {
      firstReq.resolve(baselineResponse('mi_001', next, staleHistory))
    })
    expect(screen.getByText('无七日基线数据')).toBeVisible()
    expect(lane('CPU 使用率').querySelector('path.tb-base')).toBeNull()

    rerender(<MonitoringDetailObservations {...props} instanceId="mi_003" />)
    const signal3 = fetchBaseline.mock.calls[2]?.[1] as AbortSignal
    expect(signal3.aborted).toBe(false)
    rerender(<MonitoringDetailObservations {...props} instanceId="mi_003" timeWindow="30d" />)
    expect(signal3.aborted).toBe(true)
    expect(fetchBaseline).toHaveBeenCalledTimes(3)
    await act(async () => {
      thirdReq.reject(new Error('late stale failure'))
    })
    expect(screen.queryByText(/七日基线读取失败/)).not.toBeInTheDocument()
    expect(screen.getByText(/同期样本不足/)).toBeVisible()

    rerender(<MonitoringDetailObservations {...props} instanceId="mi_004" timeWindow="90d" />)
    const signal4 = fetchBaseline.mock.calls[3]?.[1] as AbortSignal
    expect(signal4.aborted).toBe(false)
    unmount()
    expect(signal4.aborted).toBe(true)
  })

  it('shares scale mode and baseline toggle bidirectionally between main lanes and zoom dialog', async () => {
    const t0 = '2026-01-10T00:00:00Z'
    const t1 = '2026-01-10T01:00:00Z'
    const narrowPoints = [point(t0, 40, 20), point(t1, 50, 22)]
    const narrowWindow = {
      key: '24h', started_at: t0, ended_at: t1, bucket_count: 2,
      available_started_at: t0, available_ended_at: t1, sample_count: 2,
    }
    fetchBaseline.mockResolvedValueOnce(baselineResponse('mi_001', t1, []))
    render(<MonitoringDetailObservations {...props} timeWindow="24h" window={narrowWindow} metricPoints={narrowPoints} />)

    const region = screen.getByRole('region', { name: '资源趋势' })
    const mainScaleGroup = within(region).getByRole('group', { name: '纵轴范围' })
    const mainFull = within(mainScaleGroup).getByRole('button', { name: '完整刻度' })
    const mainLocal = within(mainScaleGroup).getByRole('button', { name: '局部刻度' })
    const mainBaseline = within(region).getByRole('button', { name: '七日基线' })

    expect(mainFull).toHaveAttribute('aria-pressed', 'true')
    expect(mainLocal).toHaveAttribute('aria-pressed', 'false')
    expect(lane('CPU 使用率').querySelector('.tb-scale')).toHaveTextContent(/100(\.0)?%/)

    fireEvent.click(mainLocal)
    fireEvent.click(mainBaseline)
    expect(mainLocal).toHaveAttribute('aria-pressed', 'true')
    expect(mainBaseline).toHaveAttribute('aria-pressed', 'true')
    expect(lane('CPU 使用率').querySelector('.tb-scale')?.textContent).not.toMatch(/100(\.0)?%/)
    expect(lane('CPU 使用率').querySelector('.tb-scale')).toHaveTextContent(/5[12](\.\d)?%/)
    expect(await within(region).findByText('无七日基线数据')).toBeVisible()
    expect(fetchBaseline).toHaveBeenCalledWith('mi_001', expect.any(AbortSignal))

    fireEvent.click(within(region).getByRole('button', { name: '放大 CPU 使用率' }))
    const dialog = screen.getByRole('dialog', { name: 'CPU 使用率' })
    const dialogScaleGroup = within(dialog).getByRole('group', { name: '纵轴范围' })
    const dialogFull = within(dialogScaleGroup).getByRole('button', { name: '完整刻度' })
    const dialogLocal = within(dialogScaleGroup).getByRole('button', { name: '局部刻度' })
    const dialogBaseline = within(dialog).getByRole('button', { name: '七日基线' })

    expect(dialogLocal).toHaveAttribute('aria-pressed', 'true')
    expect(dialogFull).toHaveAttribute('aria-pressed', 'false')
    expect(dialogBaseline).toHaveAttribute('aria-pressed', 'true')
    expect(dialog.querySelector('.tb-dialog__scale')).toHaveTextContent('51.6%')
    expect(dialog.querySelector('.tb-dialog__scale')).toHaveTextContent('38.4%')

    fireEvent.click(dialogFull)
    fireEvent.click(dialogBaseline)
    expect(dialogFull).toHaveAttribute('aria-pressed', 'true')
    expect(dialogBaseline).toHaveAttribute('aria-pressed', 'false')
    expect(dialog.querySelector('.tb-dialog__scale')).toHaveTextContent('100.0%')
    expect(dialog.querySelector('.tb-dialog__scale')).toHaveTextContent('0.0%')

    fireEvent.click(within(dialog).getByRole('button', { name: '关闭' }))
    expect(mainFull).toHaveAttribute('aria-pressed', 'true')
    expect(mainLocal).toHaveAttribute('aria-pressed', 'false')
    expect(mainBaseline).toHaveAttribute('aria-pressed', 'false')
    expect(lane('CPU 使用率').querySelector('.tb-scale')).toHaveTextContent(/100(\.0)?%/)
  })

  it('shows .tb-tip readings across keyboard, click positioning, and Escape unlock with linked cursors', () => {
    const t0 = '2026-01-10T00:00:00Z'
    const t1 = '2026-01-10T01:00:00Z'
    const t2 = '2026-01-10T02:00:00Z'
    const seriesPoints: HostMetricPoint[] = [
      { ...point(t0, 20, 12), swap_used_pct: 5 },
      { ...point(t1, 55, 48), swap_used_pct: 15, disk_used_pct: 69 },
      { ...point(t2, 80, 91), swap_used_pct: 25, cpu_iowait_pct: 0, load_1: 1, load_5: 2, load_15: 3 },
    ]
    const seriesWindow = {
      key: '24h', started_at: t0, ended_at: t2, bucket_count: 3,
      available_started_at: t0, available_ended_at: t2, sample_count: 3,
    }
    render(<MonitoringDetailObservations {...props} timeWindow="24h" window={seriesWindow} metricPoints={seriesPoints} />)

    const region = screen.getByRole('region', { name: '资源趋势' })
    expect(region.querySelector('.tb-tip')).toBeNull()

    const memLane = lane('内存使用率')
    const memSlider = within(memLane).getByRole('slider', { name: '内存使用率' })
    fireEvent.keyDown(memSlider, { key: 'Home' })
    expect(region.querySelectorAll('.tb-cursor')).toHaveLength(8)
    expect(region.querySelectorAll('.tb-tip')).toHaveLength(8)
    expect(region.querySelectorAll('.tb-tip time')).toHaveLength(1)
    expect(lane('CPU 使用率').querySelector('.tb-tip')).toHaveTextContent('20.0%')
    const memTip = memLane.querySelector('.tb-tip')
    expect(memTip).toHaveTextContent(clock(Date.parse(t0)))
    expect(memTip).toHaveTextContent('12.0%')
    expect(memTip).toHaveTextContent('5.0%')
    expect(memTip).not.toHaveTextContent('基线')

    fireEvent.keyDown(memSlider, { key: 'ArrowRight' })
    expect(memLane.querySelector('.tb-tip')).toHaveTextContent(clock(Date.parse(t1)))
    expect(memLane.querySelector('.tb-tip')).toHaveTextContent('48.0%')
    expect(memLane.querySelector('.tb-tip')).toHaveTextContent('15.0%')
    expect(lane('CPU 使用率').querySelector('.tb-tip')).toHaveTextContent('55.0%')
    expect(lane('磁盘使用率').querySelector('.tb-tip')).toHaveTextContent('69.0%')

    fireEvent.keyDown(memSlider, { key: 'Escape' })
    expect(region.querySelector('.tb-cursor')).toBeNull()
    expect(region.querySelector('.tb-tip')).toBeNull()

    const cpuLane = lane('CPU 使用率')
    const cpuPlot = within(cpuLane).getByRole('slider', { name: 'CPU 使用率' })
    cpuPlot.getBoundingClientRect = () => new DOMRect(0, 0, 400, 100)
    fireEvent.click(cpuPlot, { clientX: 200, clientY: 50 })
    expect(region.querySelectorAll('.tb-cursor')).toHaveLength(8)
    expect(cpuLane.querySelector('.tb-tip')).toHaveTextContent(clock(Date.parse(t1)))
    expect(cpuLane.querySelector('.tb-tip')).toHaveTextContent('55.0%')

    fireEvent.click(within(region).getByRole('button', { name: '放大 内存使用率' }))
    const dialog = screen.getByRole('dialog', { name: '内存使用率' })
    const dialogPlot = within(dialog).getByRole('slider', { name: '内存使用率 放大曲线' })
    dialogPlot.getBoundingClientRect = () => new DOMRect(0, 0, 400, 200)
    expect(dialogPlot.querySelector('[data-resource="cpu"]')).toHaveTextContent('55.0%')
    fireEvent.click(dialogPlot, { clientX: 400, clientY: 100 })
    const dialogTip = dialog.querySelector('.tb-tip')
    expect(dialogTip).toHaveTextContent(clock(Date.parse(t2)))
    expect(dialogTip).toHaveTextContent('91.0%')
    expect(dialogTip).toHaveTextContent('25.0%')
    expect(dialogTip!.querySelectorAll('[data-resource]')).toHaveLength(8)
    expect(dialogTip!.querySelectorAll('[data-field]')).toHaveLength(14)
    expect(dialogTip!.querySelector('[data-resource="cpu"]')).toHaveTextContent('80.0%')
    expect(dialogTip!.querySelector('[data-resource="disk"]')).toHaveTextContent('—')
    expect(dialogTip!.querySelector('[data-field="cpu_iowait_pct"]')).toHaveTextContent('0.0%')
    expect(dialogTip!.querySelector('[data-resource="load"]')).toHaveTextContent(/5 分钟 2\.00.*1 分 1\.00.*15 分 3\.00/)
    fireEvent.click(dialogPlot, { clientX: 400, clientY: 100 })
    expect(dialog.querySelector('.tb-tip')).toBeNull()
    fireEvent.keyDown(dialogPlot, { key: 'Home' })
    expect(dialogPlot.querySelector('[data-resource="cpu"]')).toHaveTextContent('20.0%')
    fireEvent.keyDown(dialogPlot, { key: 'Escape' })
    expect(dialog.querySelector('.tb-tip')).toBeNull()
    expect(dialog).toBeVisible()
  })

  it('reports insufficient baseline samples when history is non-empty but covers fewer than four days', async () => {
    const t0 = '2026-01-10T00:00:00Z'
    const t1 = '2026-01-10T01:00:00Z'
    const baseMs = Date.parse(t0)
    const threeDays = [3, 2, 1].map(day => point(new Date(baseMs - day * 86_400_000).toISOString(), 12, 40))
    const seriesWindow = {
      key: '24h', started_at: t0, ended_at: t1, bucket_count: 2,
      available_started_at: t0, available_ended_at: t1, sample_count: 2,
    }
    fetchBaseline.mockResolvedValueOnce(baselineResponse('mi_001', t1, threeDays))
    render(<MonitoringDetailObservations {...props} timeWindow="24h" window={seriesWindow} metricPoints={[point(t0, 20, 40), point(t1, 30, 50)]} />)

    fireEvent.click(screen.getByRole('button', { name: '七日基线' }))
    expect(await screen.findByText(/同期样本不足/)).toBeVisible()
    expect(screen.queryByText('无七日基线数据')).not.toBeInTheDocument()

    const cpuLane = lane('CPU 使用率')
    expect(cpuLane.querySelector('path.tb-base')?.getAttribute('d') || '').toBe('')

    fireEvent.keyDown(within(cpuLane).getByRole('slider', { name: 'CPU 使用率' }), { key: 'Home' })
    expect(cpuLane.querySelector('.tb-tip')).toHaveTextContent('基线 —')

    fireEvent.click(screen.getByRole('button', { name: '放大 CPU 使用率' }))
    const dialog = screen.getByRole('dialog', { name: 'CPU 使用率' })
    expect(dialog.querySelector('.tb-tip')).toHaveTextContent('基线 —')
  })

  it('draws the dashed baseline path and readout even when the baseline coincides with the series', async () => {
    const times = ['2026-01-10T00:00:00Z', '2026-01-10T01:00:00Z', '2026-01-10T02:00:00Z']
    const currentPoints = times.map(t => point(t, 12, 50))
    const historyPoints = [4, 3, 2, 1].flatMap(day =>
      times.map(t => point(new Date(Date.parse(t) - day * 86_400_000).toISOString(), 12, 50)),
    )
    const seriesWindow = {
      key: '24h', started_at: times[0]!, ended_at: times[2]!, bucket_count: 3,
      available_started_at: times[0]!, available_ended_at: times[2]!, sample_count: 3,
    }
    fetchBaseline.mockResolvedValueOnce(baselineResponse('mi_001', times[2]!, historyPoints))
    render(<MonitoringDetailObservations {...props} timeWindow="24h" window={seriesWindow} metricPoints={currentPoints} />)

    fireEvent.click(screen.getByRole('button', { name: '七日基线' }))
    const cpuLane = lane('CPU 使用率')
    await waitFor(() => expect(cpuLane.querySelector('path.tb-base')?.getAttribute('d')).toMatch(/^M.*L/))
    expect(screen.queryByText(/同期样本不足/)).not.toBeInTheDocument()
    expect(screen.queryByText('无七日基线数据')).not.toBeInTheDocument()

    fireEvent.keyDown(within(cpuLane).getByRole('slider', { name: 'CPU 使用率' }), { key: 'Home' })
    const tip = cpuLane.querySelector('.tb-tip')
    expect(tip).toHaveTextContent('12.0%')
    expect(tip).toHaveTextContent('基线 12.0%')

    fireEvent.click(screen.getByRole('button', { name: '放大 CPU 使用率' }))
    const dialog = screen.getByRole('dialog', { name: 'CPU 使用率' })
    expect(dialog.querySelector('path.tb-base')?.getAttribute('d')).toMatch(/^M.*L/)
    expect(dialog.querySelector('.tb-tip')).toHaveTextContent('基线 12.0%')
  })

  it('joins continuous sparse raw buckets after dense archives while breaking on empty, null, and long gaps in main, zoom, and baseline views', () => {
    const end = Date.parse('2026-02-01T00:00:00Z')
    const hour = 3_600_000
    const day = 86_400_000
    const min = 60_000
    const tailOffsets = [-8, -6, -4, -2, 0]

    // Four prior days matching the final five 2h raw buckets (days -5..-2 so day -1 stays clear before the tail).
    // In 30d view these loaded points also supply the baseline with no separate projection request.
    const priorDays = [5, 4, 3, 2].flatMap(d =>
      tailOffsets.map(h => rawPoint(new Date(end - d * day + h * hour).toISOString(), 10 + d * 5, 30)),
    )
    // 50 dense 5m archived samples ending at end - 28h keep global median cadence at 5m.
    const denseArchive = Array.from({ length: 50 }, (_, i) =>
      point(new Date(end - 28 * hour - (49 - i) * 5 * min).toISOString(), 35, 40),
    )
    const rawTail = [
      // Long 12h outage after denseArchive (6x the 2h 30d bucket width).
      rawPoint(new Date(end - 16 * hour).toISOString(), 42, 40),
      // Real empty bucket with decoy values must be cleared and break the line.
      rawPoint(new Date(end - 14 * hour).toISOString(), 99, 99, 0),
      rawPoint(new Date(end - 12 * hour).toISOString(), 44, 40),
      // Null metric value inside a sampled bucket must also break the line.
      rawPoint(new Date(end - 10 * hour).toISOString(), null, 40),
      // Five consecutive sparse 2h raw buckets matching the 30d bucket width (720h / 360 = 2h).
      ...tailOffsets.map((h, i) => rawPoint(new Date(end + h * hour).toISOString(), 46 + i * 2, 45)),
    ]

    const metricPoints = [...priorDays, ...denseArchive, ...rawTail]
    const mixedWindow = {
      key: '30d',
      started_at: new Date(end - 30 * day).toISOString(),
      ended_at: new Date(end).toISOString(),
      bucket_count: 360,
      available_started_at: metricPoints[0]!.observed_at,
      available_ended_at: new Date(end).toISOString(),
      sample_count: metricPoints.length - 1,
    }
    const axisStart = Date.parse(mixedWindow.available_started_at)
    const axisEnd = Date.parse(mixedWindow.ended_at)
    const expectedX = (t: number) => ((t - axisStart) / (axisEnd - axisStart)) * 1000
    const expectedTailX = tailOffsets.map(h => expectedX(end + h * hour))

    render(<MonitoringDetailObservations {...props} timeWindow="30d" window={mixedWindow} metricPoints={metricPoints} />)
    fireEvent.click(screen.getByRole('button', { name: '七日基线' }))

    expect(fetchBaseline).not.toHaveBeenCalled()
    expect(screen.queryByText(/同期样本不足/)).not.toBeInTheDocument()
    expect(screen.queryByText('无七日基线数据')).not.toBeInTheDocument()

    const assertMixedPaths = (root: ParentNode) => {
      const mainPaths = subpaths(root.querySelector('path.tb-main')?.getAttribute('d'))
      expect(mainPaths.length).toBeGreaterThanOrEqual(4)
      const [archiveSeg, beforeEmpty, beforeNull, tailSeg] = mainPaths.slice(-4)

      expect(archiveSeg!.length).toBe(50)
      expect(archiveSeg!.at(-1)!.x).toBeCloseTo(expectedX(end - 28 * hour), 1)
      expect(beforeEmpty!.length).toBe(1)
      expect(beforeEmpty![0]!.x).toBeCloseTo(expectedX(end - 16 * hour), 1)
      expect(beforeNull!.length).toBe(1)
      expect(beforeNull![0]!.x).toBeCloseTo(expectedX(end - 12 * hour), 1)
      expect(mainPaths.flat().every(p => p.y > 40)).toBe(true)

      expect(tailSeg!.map(p => p.cmd)).toEqual(['M', 'L', 'L', 'L', 'L'])
      tailSeg!.forEach((p, i) => {
        expect(p.x).toBeCloseTo(expectedTailX[i]!, 1)
        expect(p.y).toBeCloseTo(100 - (46 + i * 2), 1)
      })

      const tailBase = subpaths(root.querySelector('path.tb-base')?.getAttribute('d')).at(-1)!
      expect(tailBase.map(p => p.cmd)).toEqual(['M', 'L', 'L', 'L', 'L'])
      // The dense archive at -32h through -28h supplies a fifth day for the first three points.
      tailBase.forEach((p, i) => {
        expect(p.x).toBeCloseTo(expectedTailX[i]!, 1)
        expect(p.y).toBeCloseTo(100 - (i < 3 ? 30 : 27.5), 1)
      })
    }

    const cpuLane = lane('CPU 使用率')
    assertMixedPaths(cpuLane)

    fireEvent.keyDown(within(cpuLane).getByRole('slider', { name: 'CPU 使用率' }), { key: 'End' })
    expect(cpuLane.querySelector('.tb-tip')).toHaveTextContent('54.0%')
    expect(cpuLane.querySelector('.tb-tip')).toHaveTextContent('基线 27.5%')

    fireEvent.click(screen.getByRole('button', { name: '放大 CPU 使用率' }))
    const dialog = screen.getByRole('dialog', { name: 'CPU 使用率' })
    assertMixedPaths(dialog)
    expect(dialog).toHaveTextContent('显示点均值')
    expect(dialog).toHaveTextContent(`${metricPoints.length - 2} 个显示点`)
    expect(dialog).not.toHaveTextContent('最高桶均值')
    expect(dialog.querySelector('.tb-tip')).toHaveTextContent('基线 27.5%')
  })

  it('keeps long gaps readable and replay-only counts nonnegative', () => {
    expect(durationLabel(3665.123)).toBe('1 小时 1 分钟 5.123 秒')
    render(<MonitoringDetailObservations {...props} heartbeatHistory={[{ ...entry(start, { N: 3, Backfilled: 3 }), kind: 'heartbeat' }]} />)
    const history = within(openStats().getByRole('region', { name: '心跳历史' }))
    expect(history.getAllByText('实时 0 次')).toHaveLength(2)
    expect(within(history.getByRole('img')).queryByText(/^-\d/)).not.toBeInTheDocument()
  })
  it('keeps the archived observation distinct from a raw average with the same timestamp', () => {
    const historyWindows = [entry(start, {
      Points: [{ At: peak, Values: { cpu_usage_pct: 0, mem_used_pct: 12 } }],
      Stats: { cpu_usage_pct: { N: 1, Sum: 0, Min: 0, Max: 0, MinAt: peak, MaxAt: peak } },
    })]
    render(<MonitoringDetailObservations {...props} metricPoints={[rawPoint(peak, 91, 90), point(peak, 0, 12), point(next, 30, 31)]} historyWindows={historyWindows} />)
    const slider = screen.getByRole('slider', { name: 'CPU 使用率' })
    fireEvent.keyDown(slider, { key: 'Home' })
    expect(slider).toHaveTextContent('91.0%')
    fireEvent.keyDown(slider, { key: 'ArrowRight' })
    expect(slider).toHaveAttribute('aria-valuenow', '1')
    expect(lane('内存使用率').querySelector('.tb-tip')).toHaveTextContent('12.0%')
    fireEvent.keyDown(slider, { key: 'ArrowRight' })
    expect(slider).toHaveTextContent('30.0%')
    fireEvent.keyDown(slider, { key: 'ArrowLeft' })
    fireEvent.click(slider, { clientX: 0 })
    expect(slider.querySelector('.tb-tip')).toBeNull()
    fireEvent.keyDown(slider, { key: 'Home' })
    const stats = openStats()
    fireEvent.click(stats.getByText(/归档统计 · 1/))
    const select = stats.getByRole('button', { name: /CPU 使用率峰值/ })
    expect(select).toHaveAttribute('aria-pressed', 'false')
    fireEvent.click(select)
    expect(select).toHaveAttribute('aria-pressed', 'true')
    expect(slider).toHaveAttribute('aria-valuenow', '1')
    expect(stats.getByRole('row', { name: /CPU 使用率/ }).lastElementChild).toHaveTextContent('0.0%')
    fireEvent.keyDown(document, { key: 'Escape' })
    fireEvent.click(screen.getByRole('button', { name: '放大 CPU 使用率' }))
    const zoom = screen.getByRole('slider', { name: 'CPU 使用率 放大曲线' })
    expect(zoom.querySelector('[data-resource="cpu"]')).toHaveTextContent('0.0%')
    fireEvent.click(zoom, { clientX: 0 })
    expect(zoom.querySelector('.tb-tip')).toBeNull()
  })

  it('keeps real CPU peak and simultaneous memory together, and weights by valid count', () => {
    const first = entry(start, {
      N: 2, Partial: true,
      Points: [{ At: peak, Values: { cpu_usage_pct: 98, mem_used_pct: 12, cpu_steal_pct: 4 }, Backfilled: true }],
      Stats: { cpu_usage_pct: { N: 1, Sum: 98, Min: 98, Max: 98, MinAt: peak, MaxAt: peak } },
    })
    const second = entry(next, {
      N: 8, Points: [{ At: next, Values: { cpu_usage_pct: 8, mem_used_pct: 91 } }],
      Stats: {
        cpu_usage_pct: { N: 8, Sum: 64, Min: 8, Max: 8, MinAt: next, MaxAt: next },
        mem_used_pct: { N: 8, Sum: 720, Min: 89, Max: 91, MinAt: next, MaxAt: next },
      },
    })
    render(<MonitoringDetailObservations {...props} historyWindows={[first, { ...second, approximate: true }]} />)
    const cpu = lane('CPU 使用率')
    const memory = lane('内存使用率')
    const stats = openStats()
    expect(screen.getByText('归档覆盖不完整')).toBeVisible()
    expect(screen.getByText(/归档分桶时间近似/)).toBeVisible()
    fireEvent.click(screen.getByText(/归档统计 · 10/))
    expect(screen.getByRole('cell', { name: '18.0%' })).toBeVisible()
    const select = screen.getByRole('button', { name: /CPU 使用率峰值/ })
    fireEvent.click(select)
    expect(cpu.querySelector('.hf-readout')).toHaveTextContent('98.0%')
    expect(cpu).toHaveTextContent('4.0%')
    expect(memory.querySelector('.hf-readout')).toHaveTextContent('12.0%')
    expect(memory.querySelector('[role=slider]')?.getAttribute('aria-valuetext')?.split('，')[0]).toEqual(cpu.querySelector('[role=slider]')?.getAttribute('aria-valuetext')?.split('，')[0])
    expect(stats.getByText(/实采 · 5 分钟归档 · 回填/)).toBeVisible()
    fireEvent.click(select)
    expect(memory.querySelector('.hf-readout')).toHaveTextContent('—')
    expect(select).toHaveAttribute('aria-pressed', 'false')
  })

  it('clears selected peaks without remounting the charts or reviving the selection on return', () => {
    const historyWindows = [entry(start, {
      Points: [{ At: peak, Values: { cpu_usage_pct: 98, mem_used_pct: 12 } }],
      Stats: { cpu_usage_pct: { N: 1, Sum: 98, Min: 98, Max: 98, MinAt: peak, MaxAt: peak } },
    })]
    const { rerender } = render(<MonitoringDetailObservations {...props} historyWindows={historyWindows} />)
    const network = lane('网络下行')
    const cpu = lane('CPU 使用率')
    openStats()
    fireEvent.click(screen.getByText(/归档统计 · 1/))
    fireEvent.click(screen.getByRole('button', { name: /CPU 使用率峰值/ }))
    expect(cpu.querySelector('.hf-readout')).toHaveTextContent('98.0%')
    rerender(<MonitoringDetailObservations {...props} timeWindow="1y" window={{ ...window, key: '1y' }} historyWindows={historyWindows} />)
    expect(network).toBeInTheDocument()
    expect(cpu.querySelector('.tb-cursor')).toBeNull()
    expect(screen.queryByText(/选中 ·|· 选中/)).not.toBeInTheDocument()
    rerender(<MonitoringDetailObservations {...props} historyWindows={historyWindows} />)
    expect(screen.getByRole('button', { name: /CPU 使用率峰值/ })).toHaveAttribute('aria-pressed', 'false')
    expect(cpu.querySelector('.hf-readout')).toHaveTextContent(/^—$/)
  })

  it('links an event snapshot to its peak and sums only covered transfer estimates', () => {
    const stat = { N: 1, Sum: 100, Min: 100, Max: 100, MinAt: peak, MaxAt: peak }
    const first = entry(start, {
      Events: [{ At: peak, Values: { net_in_bytes_per_sec: 100, mem_used_pct: 12 } }],
      Stats: {
        net_in_bytes_per_sec: { ...stat, EstimatedBytes: 300, CoveredSeconds: 3 },
        net_out_bytes_per_sec: { ...stat, EstimatedBytes: 0, CoveredSeconds: 0 },
        disk_read_bytes_per_sec: { ...stat, Sum: 0, Min: 0, Max: 0, CoveredSeconds: 4 },
      },
    })
    const second = entry(next, { Stats: { net_in_bytes_per_sec: { ...stat, EstimatedBytes: 600, CoveredSeconds: 6 } } })
    const projected = withHostEventPoints({ monitoring_instance_id: 'mi_001', latest_host_sample: null,
      history_windows: [first, second], host_metric_points: [point(next, 8, 91)] })
    render(<MonitoringDetailObservations {...props} metricPoints={projected.host_metric_points!} historyWindows={[first, second]} />)
    const network = lane('网络下行')
    const cpu = lane('CPU 使用率')
    const stats = openStats()
    fireEvent.click(screen.getByText(/归档统计 · 2/))
    expect(screen.getByText('网络下行估算 900 B · 覆盖 9 秒')).toBeVisible()
    expect(screen.queryByText(/网络上行估算/)).not.toBeInTheDocument()
    expect(screen.getByText('磁盘读估算 0 B · 覆盖 4 秒')).toBeVisible()
    fireEvent.click(screen.getByRole('button', { name: /网络下行峰值/ }))
    expect(stats.getByText(/实采 · 5 分钟归档 · 事件/)).toBeVisible()
    expect(network.querySelector('.hf-readout')).toHaveTextContent(/100\s*B\/s/)
    expect(cpu.querySelector('.hf-readout')).toHaveTextContent('—')
  })
  it('keeps partial snapshots visible and separates absent heartbeat history from no records', () => {
    const incomplete = { ...props, window: { ...window, sample_count: 0 } }
    const { rerender } = render(<MonitoringDetailObservations {...incomplete} />)
    expect(screen.queryByText('该窗口没有样本')).not.toBeInTheDocument()
    openStats()
    expect(screen.queryByRole('region', { name: '心跳历史' })).not.toBeInTheDocument()
    rerender(<MonitoringDetailObservations {...incomplete} heartbeatHistory={[]} />)
    expect(screen.getByText('该窗口没有心跳记录')).toBeVisible()
  })

  it('keeps replay separate from live receipts and breaks the chart across missing buckets', () => {
    const rows = [
      entry(start, { N: 3, LiveFirst: start, LiveLast: peak, Gaps: 1, MaxGapMS: 66000 }),
      entry('2026-01-01T06:00:00Z', { N: 2, Backfilled: 2 }),
      entry('2026-01-02T00:00:00Z', { N: 1, LiveFirst: '2026-01-02T00:01:09Z', LiveLast: '2026-01-02T00:01:09Z', Partial: true }),
    ].map((row) => ({ ...row, kind: 'heartbeat' as const, span_seconds: 3600 }))
    render(<MonitoringDetailObservations {...props} heartbeatHistory={rows} />)
    const history = within(openStats().getByRole('region', { name: '心跳历史' }))
    expect(history.getByText('实时 4 次')).toBeVisible()
    expect(history.getByText('回填 2 次')).toBeVisible()
    expect(history.getByText('缺口 2 次')).toBeVisible()
    expect(history.getByText('最长间隔 1 天')).toBeVisible()
    expect(history.getByRole('img').querySelectorAll('polyline')).toHaveLength(2)
    expect(heartbeatStats(rows, window).samples[2]?.value).toBeNull()
    expect(heartbeatStats([entry(start, { LiveFirst: start, LiveLast: start }),
      entry(next, { LiveFirst: '2026-01-01T00:00:10.010001Z', LiveLast: next })]).gaps).toBe(1)
    expect(heartbeatStats([entry(start, { LiveFirst: start, LiveLast: start }),
      entry(next, { LiveFirst: '2026-01-01T00:00:10.010Z', LiveLast: next })]).gaps).toBe(0)
  })
})

describe('disk latency, queue depth and I/O pressure trends', () => {
  type DiskReadings = Partial<Pick<HostMetricPoint, 'disk_await_ms' | 'disk_queue_depth' | 'io_psi_some_pct' | 'io_psi_full_pct'>>

  const diskLanes = ['磁盘延迟', '队列深度', 'I/O 压力']
  const t0 = Date.parse('2026-01-10T00:00:00Z')
  const hourly = (i: number) => new Date(t0 + i * 3_600_000).toISOString()
  const sampled = (i: number, readings: DiskReadings, sample_count = 1): HostMetricPoint =>
    ({ ...rawPoint(hourly(i), 20 + new Date(hourly(i)).getUTCHours(), 40, sample_count), ...readings })
  function view(metricPoints: HostMetricPoint[]) {
    const last = metricPoints.length - 1
    const range = {
      key: '24h', started_at: hourly(0), ended_at: hourly(last), bucket_count: last,
      available_started_at: hourly(0), available_ended_at: hourly(last), sample_count: last + 1,
    }
    return <MonitoringDetailObservations {...props} timeWindow="24h" window={range} metricPoints={metricPoints} />
  }
  const trends = () => screen.getByRole('region', { name: '资源趋势' })
  const field = (root: ParentNode, name: string) => root.querySelector(`[data-field="${name}"]`)

  function openZoom(title: string) {
    fireEvent.click(screen.getByRole('button', { name: `放大 ${title}` }))
    const dialog = screen.getByRole('dialog', { name: title })
    return { dialog, plot: within(dialog).getByRole('slider', { name: `${title} 放大曲线` }) }
  }

  beforeEach(() => {
    fetchBaseline.mockReset()
  })

  it('reads all 11 groups and 18 series at the selected moment in the lanes and the zoom', () => {
    const others: Partial<HostMetricPoint> = {
      swap_used_pct: 5, disk_used_pct: 69, inode_used_pct: 4, load_1: 1, load_5: 2, load_15: 3,
      cpu_iowait_pct: 6, disk_busy_pct: 30, net_in_bytes_per_sec: 100, net_out_bytes_per_sec: 200,
      disk_read_bytes_per_sec: 300, disk_write_bytes_per_sec: 400, network_rate_scope: 'uplink',
    }
    render(view([
      { ...sampled(0, { disk_await_ms: 12.34, disk_queue_depth: 1.25, io_psi_some_pct: 7.5, io_psi_full_pct: 2.5 }), ...others },
      { ...sampled(1, { disk_await_ms: 45.67, disk_queue_depth: 3.75, io_psi_some_pct: 18.5, io_psi_full_pct: 9.5 }), ...others },
    ]))
    expect(within(trends()).getAllByRole('slider')).toHaveLength(11)

    // Selecting in an existing lane must move the new lanes to the same moment.
    fireEvent.keyDown(screen.getByRole('slider', { name: 'CPU 使用率' }), { key: 'Home' })
    expect(trends().querySelectorAll('.tb-cursor')).toHaveLength(11)
    expect(trends().querySelectorAll('.tb-tip')).toHaveLength(11)
    expect(trends().querySelectorAll('.tb-tip time')).toHaveLength(1)
    expect(lane('磁盘延迟').querySelector('.tb-tip')).toHaveTextContent(/12\.34\s*ms/)
    expect(lane('队列深度').querySelector('.tb-tip')).toHaveTextContent(/1\.25\s*个/)
    expect(lane('I/O 压力').querySelector('.tb-tip')).toHaveTextContent(/some 7\.50%.*full 2\.50%/)
    expect(screen.getByRole('slider', { name: 'I/O 压力' }).getAttribute('aria-valuetext')).toMatch(/some 7\.50%.*full 2\.50%/)

    const { dialog, plot } = openZoom('磁盘延迟')
    fireEvent.keyDown(plot, { key: 'End' })
    const tip = dialog.querySelector('.tb-tip-all')!
    const fields = [...tip.querySelectorAll('[data-field]')]
    expect(tip.querySelectorAll('[data-resource]')).toHaveLength(11)
    expect(new Set(fields.map(el => el.getAttribute('data-field'))).size).toBe(18)
    expect(fields).toHaveLength(18)
    for (const el of fields) expect(el).not.toHaveTextContent('—')
    expect(field(tip, 'cpu_usage_pct')).toHaveTextContent('21.0%')
    expect(field(tip, 'disk_await_ms')).toHaveTextContent(/45\.67\s*ms/)
    expect(field(tip, 'disk_queue_depth')).toHaveTextContent(/3\.75\s*个/)
    expect(field(tip, 'io_psi_some_pct')).toHaveTextContent('18.50%')
    expect(field(tip, 'io_psi_full_pct')).toHaveTextContent('9.50%')
    expect(field(tip, 'io_psi_some_pct')!.closest('[data-resource]')).toBe(field(tip, 'io_psi_full_pct')!.closest('[data-resource]'))
  })

  it('draws real zeros but breaks each series only where its own reading is missing', () => {
    const values = { disk_await_ms: 8, disk_queue_depth: 2, io_psi_some_pct: 6, io_psi_full_pct: 3 }
    render(view([
      sampled(0, { disk_await_ms: 0, disk_queue_depth: 0, io_psi_some_pct: 0, io_psi_full_pct: 0 }),
      // An idle disk completes no requests: latency is unknown while the queue is truly empty.
      sampled(1, { disk_await_ms: null, disk_queue_depth: 0, io_psi_some_pct: 0 }),
      // An empty bucket must not expose whatever its counters contain.
      sampled(2, { disk_await_ms: 99, disk_queue_depth: 99, io_psi_some_pct: 99, io_psi_full_pct: 99 }, 0),
      sampled(3, values),
      sampled(4, values),
    ]))
    const segments = (title: string, path: string) => subpaths(lane(title).querySelector(path)?.getAttribute('d'))
    const await_ = segments('磁盘延迟', '.tb-main')
    const queue = segments('队列深度', '.tb-main')
    const some = segments('I/O 压力', '.tb-main')
    const full = segments('I/O 压力', '.tb-side')
    expect(await_.map(s => s.length)).toEqual([1, 2])
    expect(queue.map(s => s.length)).toEqual([2, 2])
    expect(some.map(s => s.length)).toEqual([2, 2])
    expect(full.map(s => s.length)).toEqual([1, 2])
    for (const zeros of [await_[0]!, queue[0]!, some[0]!, full[0]!]) for (const p of zeros) expect(p.y).toBeCloseTo(100, 1)

    const { dialog, plot } = openZoom('磁盘延迟')
    const reading = (name: string) => field(dialog.querySelector('.tb-tip-all')!, name)
    fireEvent.keyDown(plot, { key: 'Home' })
    expect(reading('disk_await_ms')).toHaveTextContent(/(^|[^\d.])0(\.0+)?\s*ms$/)
    expect(reading('disk_queue_depth')).toHaveTextContent(/(^|[^\d.])0(\.0+)?\s*个$/)
    expect(reading('io_psi_some_pct')).toHaveTextContent(/(^|[^\d.])0\.00%$/)
    expect(reading('io_psi_full_pct')).toHaveTextContent(/(^|[^\d.])0\.00%$/)
    fireEvent.keyDown(plot, { key: 'ArrowRight' })
    expect(reading('disk_await_ms')).toHaveTextContent(/—$/)
    expect(reading('disk_queue_depth')).toHaveTextContent(/(^|[^\d.])0(\.0+)?\s*个$/)
    expect(reading('io_psi_some_pct')).toHaveTextContent(/(^|[^\d.])0\.00%$/)
    expect(reading('io_psi_full_pct')).toHaveTextContent(/—$/)
    fireEvent.keyDown(plot, { key: 'ArrowRight' })
    for (const name of Object.keys(values)) expect(reading(name)).toHaveTextContent(/—$/)
  })

  it('selects an archived event with its own readings instead of the raw bucket at the same timestamp', () => {
    const history = entry(start, {
      Events: [{ At: peak, Values: { cpu_usage_pct: 98, disk_await_ms: 12.5, disk_queue_depth: 0, io_psi_some_pct: 7.5 } }],
      Stats: { disk_await_ms: { N: 1, Sum: 12.5, Min: 12.5, Max: 12.5, MinAt: peak, MaxAt: peak } },
    })
    const projected = withHostEventPoints({
      monitoring_instance_id: 'mi_001', latest_host_sample: null, history_windows: [history],
      host_metric_points: [
        { ...rawPoint(peak, 50, 50), disk_await_ms: 77, disk_queue_depth: 77, io_psi_some_pct: 77, io_psi_full_pct: 77 },
        point(next, 8, 91),
      ],
    })
    render(<MonitoringDetailObservations {...props} metricPoints={projected.host_metric_points!} historyWindows={[history]} />)
    const stats = openStats()
    fireEvent.click(stats.getByText(/归档统计 · 1/))
    fireEvent.click(stats.getByRole('button', { name: /延迟.*峰值/ }))
    expect(stats.getByRole('row', { name: /延迟/ }).lastElementChild).toHaveTextContent(/^12\.50?\s*ms$/)
    expect(stats.getByText(/实采 · 5 分钟归档 · 事件/)).toBeVisible()
    fireEvent.keyDown(document, { key: 'Escape' })

    const { dialog } = openZoom('I/O 压力')
    const tip = dialog.querySelector('.tb-tip-all')!
    expect(tip.querySelector('time')).toHaveAttribute('datetime', peak)
    expect(field(tip, 'cpu_usage_pct')).toHaveTextContent('98.0%')
    expect(field(tip, 'disk_await_ms')).toHaveTextContent(/12\.50?\s*ms/)
    expect(field(tip, 'disk_queue_depth')).toHaveTextContent(/(^|[^\d.])0(\.0+)?\s*个$/)
    expect(field(tip, 'io_psi_some_pct')).toHaveTextContent('7.50%')
    expect(field(tip, 'io_psi_full_pct')).toHaveTextContent(/—$/)
  })

  it('draws each baseline from its own valid days, keeping zero distinct from too few samples', async () => {
    const history = [4, 3, 2, 1].flatMap(day => [0, 1].map(i =>
      sampled(i - day * 24, { disk_await_ms: day * 10, disk_queue_depth: day === 4 ? null : 2, io_psi_some_pct: 0 }),
    ))
    fetchBaseline.mockResolvedValueOnce(baselineResponse('mi_001', hourly(1), history))
    const current = { disk_await_ms: 12.5, disk_queue_depth: 1.5, io_psi_some_pct: 7.5, io_psi_full_pct: 2.5 }
    render(view([sampled(0, current), sampled(1, current)]))
    fireEvent.click(screen.getByRole('button', { name: '七日基线' }))
    await waitFor(() => expect(lane('磁盘延迟').querySelector('path.tb-base')?.getAttribute('d')).toMatch(/^M.*L/))
    expect(lane('I/O 压力').querySelector('path.tb-base')?.getAttribute('d')).toMatch(/^M.*L/)
    expect(lane('队列深度').querySelector('path.tb-base')?.getAttribute('d') ?? '').toBe('')

    fireEvent.keyDown(screen.getByRole('slider', { name: '磁盘延迟' }), { key: 'Home' })
    expect(lane('磁盘延迟').querySelector('.tb-tip')).toHaveTextContent(/基线 25(\.0+)?\s*ms/)
    expect(lane('队列深度').querySelector('.tb-tip')).toHaveTextContent('基线 —')
    expect(lane('I/O 压力').querySelector('.tb-tip')).toHaveTextContent('基线 0.00%')
  })

  it('reports no latency baseline when history predates the metric while other baselines still draw', async () => {
    const history = [4, 3, 2, 1].flatMap(day => [0, 1].map(i => sampled(i - day * 24, {})))
    fetchBaseline.mockResolvedValueOnce(baselineResponse('mi_001', hourly(1), history))
    render(view([sampled(0, { disk_await_ms: 12.5 }), sampled(1, { disk_await_ms: 12.5 })]))
    fireEvent.click(screen.getByRole('button', { name: '七日基线' }))
    await waitFor(() => expect(lane('CPU 使用率').querySelector('path.tb-base')?.getAttribute('d')).toMatch(/^M.*L/))
    const { dialog } = openZoom('磁盘延迟')
    expect(within(dialog).getByText('无七日基线数据')).toBeVisible()
    expect(dialog.querySelector('path.tb-base')?.getAttribute('d') ?? '').toBe('')
  })

  it.each<[string, HostMetricPoint[]]>([
    ['omits the fields', [sampled(0, {}), sampled(1, {})]],
    ['reports null', [0, 1].map(i => sampled(i, { disk_await_ms: null, disk_queue_depth: null, io_psi_some_pct: null, io_psi_full_pct: null }))],
    ['has them only in an empty bucket', [sampled(0, {}), sampled(1, { disk_await_ms: 0, disk_queue_depth: 0, io_psi_some_pct: 0, io_psi_full_pct: 0 }, 0)]],
  ])('keeps 8 groups and 14 series when an old agent %s, then adds all three groups after an upgrade', (_, metricPoints) => {
    const { rerender } = render(view(metricPoints))
    expect(within(trends()).getAllByRole('slider')).toHaveLength(8)
    for (const title of diskLanes) expect(screen.queryByRole('slider', { name: title })).not.toBeInTheDocument()

    const legacy = openZoom('CPU 使用率')
    fireEvent.keyDown(legacy.plot, { key: 'Home' })
    expect(legacy.dialog.querySelectorAll('.tb-tip-all [data-resource]')).toHaveLength(8)
    expect(legacy.dialog.querySelectorAll('.tb-tip-all [data-field]')).toHaveLength(14)
    fireEvent.click(within(legacy.dialog).getByRole('button', { name: '关闭' }))

    // A single real zero anywhere in the window is enough to prove support.
    rerender(view([sampled(0, {}), sampled(1, { io_psi_full_pct: 0 })]))
    expect(within(trends()).getAllByRole('slider')).toHaveLength(11)
    for (const title of diskLanes) expect(screen.getByRole('slider', { name: title })).toBeVisible()
    const upgraded = openZoom('CPU 使用率')
    fireEvent.keyDown(upgraded.plot, { key: 'Home' })
    const tip = upgraded.dialog.querySelector('.tb-tip-all')!
    expect(tip.querySelectorAll('[data-resource]')).toHaveLength(11)
    expect(tip.querySelectorAll('[data-field]')).toHaveLength(18)
    expect(field(tip, 'cpu_usage_pct')).toHaveTextContent('20.0%')
    expect(field(tip, 'io_psi_full_pct')).toHaveTextContent(/—$/)
  })
})
