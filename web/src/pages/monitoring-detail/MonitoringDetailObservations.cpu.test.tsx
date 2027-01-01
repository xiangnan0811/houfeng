import { fireEvent, render, screen, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import type { HostMetricSeriesPoint } from '../../components/monitoring-detail/metricSeries'
import type { HostSample, MonitoringRuntimeWindow } from '../../lib/types'
import { MonitoringDetailObservations } from './MonitoringDetailObservations'

vi.mock('../../lib/auth-context', () => ({
  useAuth: () => ({ loading: false, status: 'anonymous', user: null }),
}))

function lane(name: string) {
  return screen.getByRole('slider', { name }).closest<HTMLElement>('.tb-lane')!
}

function point(overrides: Partial<HostMetricSeriesPoint>): HostMetricSeriesPoint {
  return {
    observed_at: '2026-04-24T10:00:00Z',
    sample_count: 1,
    cpu_usage_pct: null,
    cpu_iowait_pct: null,
    mem_used_pct: 40,
    disk_used_pct: 30,
    inode_used_pct: 5,
    load_5: 0.2,
    load_1: 0.1,
    load_15: 0.3,
    swap_used_pct: 1,
    disk_busy_pct: 9,
    net_in_bytes_per_sec: 100,
    net_out_bytes_per_sec: 100,
    disk_read_bytes_per_sec: 10,
    disk_write_bytes_per_sec: 10,
    ...overrides,
  }
}

function hostSample(overrides: Partial<HostSample> = {}): HostSample {
  return {
    monitoring_instance_id: 'mi_001',
    observed_at: '2026-04-24T10:05:00Z',
    received_at: '2026-04-24T10:05:01Z',
    agent_version: 'dev',
    fingerprint: 'fp',
    cpu_usage_pct: 0,
    cpu_rates_valid: false,
    load_1: 0.1,
    load_5: 0.2,
    load_15: 0.3,
    mem_used_pct: 40,
    mem_available_bytes: 1,
    mem_total_bytes: 2,
    swap_used_pct: 0,
    disk_used_pct: 30,
    disk_total_bytes: 4,
    inode_used_pct: 5,
    net_in_bytes_per_sec: 0,
    net_out_bytes_per_sec: 0,
    network_rates_valid: true,
    cpu_iowait_pct: 0,
    cpu_steal_pct: 0,
    disk_read_bytes_per_sec: 0,
    disk_write_bytes_per_sec: 0,
    disk_busy_pct: 0,
    uptime_seconds: 60,
    maintenance_context: false,
    is_backfilled: false,
    sync_batch_id: 'sync-a',
    ...overrides,
  }
}

const runtimeWindow: MonitoringRuntimeWindow = {
  key: '24h',
  started_at: '2026-04-23T10:00:00Z',
  ended_at: '2026-04-24T12:00:00Z',
  bucket_count: 3,
  available_started_at: '2026-04-24T10:00:00Z',
  available_ended_at: '2026-04-24T10:05:00Z',
  sample_count: 2,
}

function renderObservations(metricPoints: HostMetricSeriesPoint[], sample: HostSample | null = hostSample()) {
  return render(
    <MonitoringDetailObservations
      instanceId="mi_001"
      sample={sample}
      networkSample={sample}
      metricPoints={metricPoints}
      timeWindow="24h"
      window={runtimeWindow}
      thresholds={null}
      loading={false}
      error={null}
      onRetryThresholds={() => undefined}
    />,
  )
}

describe('MonitoringDetailObservations CPU availability', () => {
  const unavailablePoints = [
    point({ observed_at: '2026-04-24T10:00:00Z', cpu_usage_pct: 20, cpu_iowait_pct: 4, mem_used_pct: 30 }),
    point({ observed_at: '2026-04-24T10:05:00Z', cpu_usage_pct: null, cpu_iowait_pct: null, mem_used_pct: 55 }),
    point({
      observed_at: '2026-04-24T10:10:00Z',
      sample_count: 0,
      cpu_usage_pct: null,
      cpu_iowait_pct: null,
      mem_used_pct: null,
      disk_used_pct: null,
      disk_busy_pct: null,
    }),
  ]

  it('reads the latest bound sample across mixed charts and keeps both plotted sources available by keyboard', () => {
    const raw = point({ observed_at: '2026-04-24T10:00:00Z', sample_count: 20, cpu_usage_pct: 44, mem_used_pct: 52 })
    const archived = point({ observed_at: '2026-04-24T10:01:00Z', precision_seconds: 300, cpu_usage_pct: 98, mem_used_pct: 79 })
    const latest = hostSample({ cpu_rates_valid: true, cpu_usage_pct: 22, cpu_iowait_pct: 6, disk_busy_pct: 11,
      disk_await_ms: 2.15, disk_queue_depth: 0, io_psi_some_pct: 0.04, io_psi_full_pct: 0,
      disk_read_bytes_per_sec: 1024, disk_write_bytes_per_sec: 2048 })
    renderObservations([raw, archived], latest)
    const cpu = lane('CPU 使用率')
    const memory = lane('内存使用率')
    expect(cpu.querySelector('.hf-readout')).toHaveTextContent('22.0%')
    expect(memory.querySelector('.hf-readout')).toHaveTextContent('40.0%')
    expect(memory).toHaveTextContent('交换 0.0%')
    expect(lane('I/O 等待')).toHaveTextContent(/6\.0%.*繁忙 11\.0%/)
    expect(lane('磁盘延迟').querySelector('.hf-readout')).toHaveTextContent(/2\.15\s*ms/)
    expect(lane('I/O 压力')).toHaveTextContent(/0\.04%.*full 0\.00%/)
    expect(lane('磁盘读取')).toHaveTextContent(/1\.0\s*KB\/s.*写 2\.0 KB\/s/)
    const plot = within(cpu).getByRole('slider')
    fireEvent.keyDown(plot, { key: 'Home' })
    expect(cpu.querySelector('.hf-readout')).toHaveTextContent('44.0%')
    expect(cpu).not.toHaveTextContent('窃取')
    expect(screen.getByText(/已锁定 .*桶均值/)).toBeVisible()
    expect(lane('磁盘延迟').querySelector('.hf-readout')).toHaveTextContent('—')
    fireEvent.keyDown(plot, { key: 'End' })
    expect(lane('I/O 压力').querySelector('.tb-tip')).toHaveTextContent(/some —.*full —/)
    expect(cpu.querySelector('.hf-readout')).toHaveTextContent('98.0%')
    expect(memory.querySelector('.hf-readout')).toHaveTextContent('79.0%')
    fireEvent.keyDown(plot, { key: 'Escape' })
    expect(cpu.querySelector('.hf-readout')).toHaveTextContent('22.0%')
  })

  it('keeps invalid latest CPU missing even when a same-time replay has a finite CPU rate', () => {
    const latest = hostSample()
    renderObservations([
      point({ observed_at: '2026-04-24T10:00:00Z', cpu_usage_pct: 44 }),
      point({ observed_at: latest.observed_at, precision_seconds: 300, cpu_usage_pct: 98, cpu_iowait_pct: 12 }),
    ], latest)
    for (const name of ['CPU 使用率', 'I/O 等待']) {
      expect(lane(name)).toHaveTextContent('CPU 采样不可用')
      expect(lane(name).querySelector('.hf-readout')).toHaveTextContent('—')
    }
  })

  it('shows the last host row as unavailable instead of an earlier rate or a placeholder zero', () => {
    renderObservations(unavailablePoints)
    const cpu = lane('CPU 使用率')
    expect(cpu).toHaveTextContent('CPU 采样不可用')
    expect(cpu).not.toHaveTextContent('20.0%')
    expect(cpu).not.toHaveTextContent('0.0%')
    expect(cpu).not.toHaveClass('is-hot')
    expect(cpu).not.toHaveTextContent('窃取')

    const iowait = lane('I/O 等待')
    expect(iowait).toHaveTextContent('CPU 采样不可用')
    expect(iowait).toHaveTextContent('9.0%')
    expect(lane('内存使用率')).toHaveTextContent('55.0%')
    expect(screen.queryByText('该窗口没有样本')).not.toBeInTheDocument()
  })

  it('hovers the earlier finite CPU bucket without keeping the unavailable label', () => {
    renderObservations(unavailablePoints)
    const cpu = lane('CPU 使用率')
    const plot = within(cpu).getByRole('slider')
    plot.getBoundingClientRect = () => new DOMRect(0, 0, 360, 160)
    fireEvent.pointerMove(plot, { pointerType: 'mouse', clientX: 0, clientY: 40 })
    expect(cpu).toHaveTextContent('20.0%')
    expect(cpu).not.toHaveTextContent('CPU 采样不可用')
  })

  it('shows a real zero and skips trailing empty buckets', () => {
    renderObservations([
      point({ observed_at: '2026-04-24T10:00:00Z', cpu_usage_pct: 20, cpu_iowait_pct: 4 }),
      point({ observed_at: '2026-04-24T10:05:00Z', cpu_usage_pct: 0, cpu_iowait_pct: 0 }),
      point({ observed_at: '2026-04-24T10:10:00Z', sample_count: 0, cpu_usage_pct: null, cpu_iowait_pct: null, mem_used_pct: null }),
    ], hostSample({ cpu_usage_pct: 0, cpu_iowait_pct: 0, cpu_steal_pct: 0, cpu_rates_valid: true }))
    const cpu = lane('CPU 使用率')
    expect(cpu).toHaveTextContent('0.0%')
    expect(cpu).not.toHaveTextContent('CPU 采样不可用')
    expect(cpu).toHaveTextContent('窃取 0.0%')
  })

  it('keeps a measured disk percentage without inventing free space for an unknown capacity', () => {
    renderObservations([point({ disk_used_pct: 30 })], hostSample({ disk_total_bytes: 0 }))
    const disk = lane('磁盘使用率')
    expect(disk).toHaveTextContent('30.0%')
    expect(disk).not.toHaveTextContent('可用')
    expect(disk).not.toHaveTextContent('共 0 B')
  })

  it('uses the chart empty state when no host row exists', () => {
    renderObservations([
      point({
        observed_at: '2026-04-24T10:00:00Z',
        sample_count: 0,
        cpu_usage_pct: null,
        mem_used_pct: null,
        disk_used_pct: null,
        disk_busy_pct: null,
      }),
    ], null)
    expect(screen.queryByText('CPU 采样不可用')).not.toBeInTheDocument()
    expect(screen.getByRole('status')).toHaveTextContent('该窗口没有样本')
  })
})
