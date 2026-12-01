import { fireEvent, render, screen, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import type { HostMetricSeriesPoint } from '../../components/monitoring-detail/metricSeries'
import type { HostSample, MonitoringRuntimeWindow } from '../../lib/types'
import { MonitoringDetailObservations } from './MonitoringDetailObservations'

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
  return screen.getByRole('region', { name: '网络' })
}

function current(network: HTMLElement) {
  return network.querySelector('.monitoring-detail-chart__current') as HTMLElement
}

function scopeNote(network: HTMLElement) {
  return within(network).getByText('口径').parentElement as HTMLElement
}

function hoverAt(network: HTMLElement, clientX: number) {
  const svg = within(network).getByRole('img', { name: /网络/ })
  svg.getBoundingClientRect = () => ({
    x: 0, y: 0, top: 0, left: 0, right: 360, bottom: 160, width: 360, height: 160, toJSON: () => ({}),
  })
  fireEvent.mouseMove(svg, { clientX, clientY: 40 })
}

describe('MonitoringDetailObservations network readout', () => {
  it('reads the raw latest sample, not an older valid aggregate in the same bucket; hover still reads the bucket', () => {
    // 10:05 bucket: a valid legacy row and the newer invalid uplink baseline (10:07). SQL keeps the legacy value as history.
    const network = renderNetwork([
      point({ observed_at: '2026-04-24T10:00:00Z' }),
      point({ observed_at: '2026-04-24T10:05:00Z', sample_count: 2, net_in_bytes_per_sec: 20_050_000, net_out_bytes_per_sec: 20_010_000, network_rate_scope: 'legacy' }),
    ], rawSample({ network_rates_valid: false, net_in_bytes_per_sec: 0, net_out_bytes_per_sec: 0 }))
    expect(current(network)).toHaveTextContent('↓ — ↑ —')
    expect(current(network)).not.toHaveTextContent('MB/s')
    expect(scopeNote(network)).toHaveTextContent('出口网卡')

    hoverAt(network, 352)
    expect(current(network)).toHaveTextContent('19.1 MB/s')
    expect(scopeNote(network)).toHaveTextContent('旧版汇总')
  })

  it('shows no current rate without the snapshot raw sample, even when buckets and a retained sample hold rates', () => {
    const retained = rawSample({ net_in_bytes_per_sec: 20_971_520, net_out_bytes_per_sec: 20_971_520 })
    const network = renderNetwork([
      point({ observed_at: '2026-04-24T10:00:00Z', net_in_bytes_per_sec: 18_400_000, net_out_bytes_per_sec: 18_400_000, network_rate_scope: 'legacy' }),
    ], null, retained)
    expect(current(network)).toHaveTextContent('↓ — ↑ —')
    expect(scopeNote(network)).toHaveTextContent('—')
  })

  it('keeps a valid raw zero and labels the selected-uplink scope', () => {
    const network = renderNetwork([
      point({ observed_at: '2026-04-24T10:00:00Z', net_in_bytes_per_sec: 18_400_000, net_out_bytes_per_sec: 18_400_000, network_rate_scope: 'legacy' }),
      point({ observed_at: '2026-04-24T10:05:00Z', sample_count: 2, net_in_bytes_per_sec: 9_200_000, net_out_bytes_per_sec: 9_200_000, network_rate_scope: 'legacy' }),
    ], rawSample({ net_in_bytes_per_sec: 0, net_out_bytes_per_sec: 0 }))
    expect(current(network)).toHaveTextContent('↓ 0 B/s ↑ 0 B/s')
    expect(scopeNote(network)).toHaveTextContent('出口网卡')
    expect(network.querySelector('.monitoring-detail-chart__notes')).toHaveAttribute('title', expect.stringContaining('Agent 选定的一个上联接口'))
    expect(within(network).getByRole('heading', { name: /旧版汇总/ })).toBeInTheDocument()
  })

  it('treats a valid raw rate without an agent version (old payload) as unknown scope', () => {
    const network = renderNetwork([
      point({ observed_at: '2026-04-24T10:00:00Z', net_in_bytes_per_sec: 7_876, net_out_bytes_per_sec: 6_428 }),
    ], rawSample({ agent_version: '', net_in_bytes_per_sec: 7_876, net_out_bytes_per_sec: 6_428 }))
    expect(current(network)).toHaveTextContent('7.7 KB/s')
    expect(scopeNote(network)).toHaveTextContent('未知')
  })

  it('breaks both lines where the scope changes', () => {
    const network = renderNetwork([
      point({ observed_at: '2026-04-24T10:00:00Z', net_in_bytes_per_sec: 18_400_000, net_out_bytes_per_sec: 18_300_000, network_rate_scope: 'legacy' }),
      point({ observed_at: '2026-04-24T10:05:00Z', net_in_bytes_per_sec: 18_500_000, net_out_bytes_per_sec: 18_200_000, network_rate_scope: 'legacy' }),
      point({ observed_at: '2026-04-24T10:10:00Z', net_in_bytes_per_sec: 7_876, net_out_bytes_per_sec: 6_428, network_rate_scope: 'uplink' }),
      point({ observed_at: '2026-04-24T10:15:00Z', net_in_bytes_per_sec: 8_000, net_out_bytes_per_sec: 6_500, network_rate_scope: 'uplink' }),
    ], rawSample({ net_in_bytes_per_sec: 8_000, net_out_bytes_per_sec: 6_500 }))
    const secondary = network.querySelectorAll('polyline.metric-chart__line--secondary')
    expect(secondary).toHaveLength(2)
    expect(network.querySelectorAll('polyline:not(.metric-chart__line)')).toHaveLength(2)
  })
})
