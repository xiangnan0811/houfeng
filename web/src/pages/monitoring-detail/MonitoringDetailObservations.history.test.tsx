import { fireEvent, render, screen, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import { withHostEventPoints } from '../../lib/hostEventPoints'
import type { HostMetricPoint, TelemetryWindow } from '../../lib/types'
import { MonitoringDetailObservations } from './MonitoringDetailObservations'
import { durationLabel, heartbeatStats } from './metricHistory'
import { baselineAt } from './trendModel'

const fetchBaseline = vi.hoisted(() => vi.fn())
vi.mock('../../lib/api', () => ({ getMonitoringInstanceRuntimeFacts: fetchBaseline }))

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

const props = {
  instanceId: 'mi_001',
  window, timeWindow: '90d' as const, metricPoints: [point(peak, 98, 12), point(next, 8, 91)],
  sample: null, networkSample: null, thresholds: null, loading: false, error: null, onRetryThresholds: () => {},
}

describe('archive and heartbeat histories', () => {
  it('requires four distinct sampled days for the seven-day median, even across long outages', () => {
    const at = Date.parse(start)
    const days = [1, 3, 5, 7].map(day => ({ ...point(start, day, 12), t: at - day * 86400000 })).reverse()
    expect(baselineAt(days.slice(1), at, 'cpu_usage_pct')).toBeNull()
    expect(baselineAt(days, at, 'cpu_usage_pct')).toBe(4)
    days[0]!.sample_count = 0
    expect(baselineAt(days, at, 'cpu_usage_pct')).toBeNull()
  })

  it('loads the baseline on demand, offers retry, and does not carry a pin to another host', async () => {
    fetchBaseline.mockRejectedValueOnce(new Error('offline')).mockResolvedValueOnce({ host_metric_points: [] })
    const { rerender } = render(<MonitoringDetailObservations {...props} />)
    const cpu = screen.getByRole('slider', { name: 'CPU 使用率' })
    fireEvent.keyDown(cpu, { key: 'Home' })
    expect(cpu.getAttribute('aria-valuetext')).toMatch(/98\.0%/)
    expect(fetchBaseline).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('button', { name: '七日基线' }))
    expect(await screen.findByText(/七日基线读取失败/)).toBeVisible()
    expect(fetchBaseline).toHaveBeenCalledWith('mi_001', '30d')
    fireEvent.click(screen.getByRole('button', { name: '重试' }))
    expect(await screen.findByText('无七日基线数据')).toBeVisible()
    rerender(<MonitoringDetailObservations {...props} instanceId="mi_002" timeWindow="30d" />)
    expect(cpu.getAttribute('aria-valuetext')).toMatch(/最新/)
    expect(screen.getByText(/虚线为前七天同期中位数/)).toBeVisible()
    expect(fetchBaseline).toHaveBeenCalledTimes(2)
  })
  it('keeps long gaps readable and replay-only counts nonnegative', () => {
    expect(durationLabel(3665.123)).toBe('1 小时 1 分钟 5.123 秒')
    render(<MonitoringDetailObservations {...props} heartbeatHistory={[{ ...entry(start, { N: 3, Backfilled: 3 }), kind: 'heartbeat' }]} />)
    const history = within(openStats().getByRole('region', { name: '心跳历史' }))
    expect(history.getAllByText('实时 0 次')).toHaveLength(2)
    expect(within(history.getByRole('img')).queryByText(/^-\d/)).not.toBeInTheDocument()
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
