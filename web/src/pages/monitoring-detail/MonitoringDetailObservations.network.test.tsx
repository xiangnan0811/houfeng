import { fireEvent, render, screen, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import type { HostMetricSeriesPoint } from '../../components/monitoring-detail/metricSeries'
import type { HostSample, MonitoringRuntimeWindow } from '../../lib/types'
import { MonitoringDetailObservations } from './MonitoringDetailObservations'

vi.mock('../../lib/auth-context', () => ({
  useAuth: () => ({ loading: false, status: 'anonymous', user: null }),
}))

function point(overrides: Partial<HostMetricSeriesPoint>): HostMetricSeriesPoint {
  return {
    observed_at: '2026-04-24T10:00:00Z',
    sample_count: 1,
    cpu_usage_pct: 10,
    cpu_iowait_pct: 1,
    mem_used_pct: 40,
    disk_used_pct: 30,
    inode_used_pct: 5,
    load_5: 0.2,
    net_in_bytes_per_sec: null,
    net_out_bytes_per_sec: null,
    ...overrides,
  }
}

function rawSample(overrides: Partial<HostSample>): HostSample {
  return {
    monitoring_instance_id: 'mi_001',
    observed_at: '2026-04-24T10:07:00Z',
    received_at: '2026-04-24T10:07:01Z',
    agent_version: 'v1.30.0+houfeng.net-uplink',
    fingerprint: 'fp',
    cpu_usage_pct: 10,
    cpu_rates_valid: true,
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
    cpu_iowait_pct: 1,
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
  available_ended_at: '2026-04-24T10:10:00Z',
  sample_count: 3,
}

function renderNetwork(metricPoints: HostMetricSeriesPoint[], networkSample: HostSample | null, sample: HostSample | null = networkSample) {
  render(
    <MonitoringDetailObservations
      instanceId="mi_001"
      sample={sample}
      networkSample={networkSample}
      metricPoints={metricPoints}
      timeWindow="24h"
      window={runtimeWindow}
      thresholds={null}
      loading={false}
      error={null}
      onRetryThresholds={() => undefined}
    />,
  )
  return screen.getByRole('slider', { name: '网络下行' }).closest('.tb-lane') as HTMLElement
}

function current(network: HTMLElement) {
  return network.querySelector('.hf-readout') as HTMLElement
}

function scopeNote(network: HTMLElement) {
  return network.querySelector('.tb-key > small') as HTMLElement
}

function selectLastBucket(network: HTMLElement) {
  fireEvent.keyDown(within(network).getByRole('slider', { name: '网络下行' }), { key: 'End' })
}

describe('MonitoringDetailObservations network readout', () => {
  it('reads the raw latest sample, not an older valid aggregate in the same bucket; selecting reads the bucket', () => {
    // 10:05 bucket: a valid legacy row and the newer invalid uplink baseline (10:07). SQL keeps the legacy value as history.
    const network = renderNetwork([
      point({ observed_at: '2026-04-24T10:00:00Z' }),
      point({ observed_at: '2026-04-24T10:05:00Z', sample_count: 2, net_in_bytes_per_sec: 20_050_000, net_out_bytes_per_sec: 20_010_000, network_rate_scope: 'legacy' }),
    ], rawSample({ network_rates_valid: false, net_in_bytes_per_sec: 0, net_out_bytes_per_sec: 0 }))
    expect(current(network)).toHaveTextContent('—')
    expect(current(network)).not.toHaveTextContent('MB/s')
    expect(scopeNote(network)).toHaveTextContent('上行 —')
    expect(scopeNote(network)).toHaveTextContent('出口网卡')

    selectLastBucket(network)
    expect(current(network)).toHaveTextContent(/19\.1\s*MB\/s/)
    expect(scopeNote(network)).toHaveTextContent('上行 19.1 MB/s')
    expect(scopeNote(network)).toHaveTextContent('旧版汇总')
  })

  it('shows no current rate without the snapshot raw sample, even when buckets and a retained sample hold rates', () => {
    const retained = rawSample({ net_in_bytes_per_sec: 20_971_520, net_out_bytes_per_sec: 20_971_520 })
    const network = renderNetwork([
      point({ observed_at: '2026-04-24T10:00:00Z', net_in_bytes_per_sec: 18_400_000, net_out_bytes_per_sec: 18_400_000, network_rate_scope: 'legacy' }),
    ], null, retained)
    expect(current(network)).toHaveTextContent('—')
    expect(scopeNote(network)).toHaveTextContent('上行 —')
    expect(scopeNote(network)).not.toHaveTextContent('口径')
  })

  it('keeps a valid raw zero and labels the selected-uplink scope', () => {
    const network = renderNetwork([
      point({ observed_at: '2026-04-24T10:00:00Z', net_in_bytes_per_sec: 18_400_000, net_out_bytes_per_sec: 18_400_000, network_rate_scope: 'legacy' }),
      point({ observed_at: '2026-04-24T10:05:00Z', sample_count: 2, net_in_bytes_per_sec: 9_200_000, net_out_bytes_per_sec: 9_200_000, network_rate_scope: 'legacy' }),
    ], rawSample({ net_in_bytes_per_sec: 0, net_out_bytes_per_sec: 0 }))
    expect(current(network)).toHaveTextContent(/0\s*B\/s/)
    expect(scopeNote(network)).toHaveTextContent('上行 0 B/s')
    expect(scopeNote(network)).toHaveTextContent('出口网卡')
    expect(scopeNote(network)).toHaveAttribute('title', expect.stringContaining('Agent 选定的一个上联接口'))
    selectLastBucket(network)
    expect(scopeNote(network)).toHaveTextContent('旧版汇总')
  })

  it('treats a valid raw rate without an agent version (old payload) as unknown scope', () => {
    const network = renderNetwork([
      point({ observed_at: '2026-04-24T10:00:00Z', net_in_bytes_per_sec: 7_876, net_out_bytes_per_sec: 6_428 }),
    ], rawSample({ agent_version: '', net_in_bytes_per_sec: 7_876, net_out_bytes_per_sec: 6_428 }))
    expect(current(network)).toHaveTextContent(/7\.7\s*KB\/s/)
    expect(scopeNote(network)).toHaveTextContent('未知')
  })

  it('shows the actual latest network snapshot without inventing trend points', () => {
    render(
      <MonitoringDetailObservations
        instanceId="mi_001"
        sample={rawSample({})}
        networkSample={rawSample({})}
        metricPoints={[]}
        timeWindow="24h"
        window={runtimeWindow}
        thresholds={null}
        loading={false}
        error={null}
        onRetryThresholds={() => undefined}
      />,
    )
    const status = screen.getByRole('status')
    expect(status).toHaveTextContent('该窗口没有样本')
    expect(status).toHaveTextContent('最新网络')
    expect(status.querySelector('time')).toHaveAttribute('datetime', '2026-04-24T10:07:00Z')
    expect(status).toHaveTextContent('下行 0 B/s')
    expect(status).toHaveTextContent('上行 0 B/s')
    expect(status).toHaveTextContent('出口网卡')
    expect(screen.queryByRole('slider', { name: '网络下行' })).not.toBeInTheDocument()
  })

  it('does not turn an invalid latest network baseline into zero when history is empty', () => {
    const invalid = rawSample({ network_rates_valid: false })
    render(
      <MonitoringDetailObservations
        instanceId="mi_001"
        sample={invalid}
        networkSample={invalid}
        metricPoints={[]}
        timeWindow="24h"
        window={runtimeWindow}
        thresholds={null}
        loading={false}
        error={null}
        onRetryThresholds={() => undefined}
      />,
    )
    const status = screen.getByRole('status')
    expect(status).toHaveTextContent('该窗口没有样本')
    expect(status).toHaveTextContent('下行 —')
    expect(status).toHaveTextContent('上行 —')
    expect(status).toHaveTextContent('出口网卡')
    expect(status).not.toHaveTextContent('0 B/s')
  })

  it('breaks both lines where the scope changes', () => {
    const network = renderNetwork([
      point({ observed_at: '2026-04-24T10:00:00Z', net_in_bytes_per_sec: 18_400_000, net_out_bytes_per_sec: 18_300_000, network_rate_scope: 'legacy' }),
      point({ observed_at: '2026-04-24T10:05:00Z', net_in_bytes_per_sec: 18_500_000, net_out_bytes_per_sec: 18_200_000, network_rate_scope: 'legacy' }),
      point({ observed_at: '2026-04-24T10:10:00Z', net_in_bytes_per_sec: 7_876, net_out_bytes_per_sec: 6_428, network_rate_scope: 'uplink' }),
      point({ observed_at: '2026-04-24T10:15:00Z', net_in_bytes_per_sec: 8_000, net_out_bytes_per_sec: 6_500, network_rate_scope: 'uplink' }),
    ], rawSample({ net_in_bytes_per_sec: 8_000, net_out_bytes_per_sec: 6_500 }))
    const primary = network.querySelector('path.tb-main')
    const secondary = network.querySelector('path.tb-side')
    expect(primary?.getAttribute('d')?.match(/M/g)).toHaveLength(2)
    expect(secondary?.getAttribute('d')?.match(/M/g)).toHaveLength(2)
  })
})
