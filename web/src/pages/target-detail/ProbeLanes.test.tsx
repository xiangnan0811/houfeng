import { createRef } from 'react'
import { fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import type { ProbeItemRecord, ProbeObservation, TargetRecord } from '../../lib/types'
import { ProbeLanes } from './ProbeLanes'
import type { TimeWindow } from './types'

const end = '2026-04-24T14:00:00Z'
const target: TargetRecord = {
  target_id: 'tg_coverage', lifecycle_status: 'active', name: 'Coverage', target_type: 'service',
  host: 'example.com', execution_monitoring_instance_labels: ['edge'], run_status: '启用', group: '',
  labels: [], note: '', current_health_status: '正常', current_active_incident_count: 0,
  enabled_probe_count: 2, matching_executor_count: 1, current_primary_issue_summary: '',
  observation_freshness: { state: 'fresh', evaluated_at: end, enabled_probe_count: 2, fresh_probe_count: 2, pending_probe_count: 0, stale_probe_count: 0, probes: [] },
  created_at: end, updated_at: end,
}
const fast: ProbeItemRecord = {
  probe_item_id: 'pb_fast', target_id: target.target_id, probe_kind: 'http', enabled: true,
  frequency_tier: '5s', timeout_seconds: 5, config: { scheme: 'https', method: 'GET', path: '/fast', expected_status_range: [200, 299] }, created_at: end, updated_at: end,
}
const slow: ProbeItemRecord = { ...fast, probe_item_id: 'pb_slow', frequency_tier: '6h', config: { ...fast.config, path: '/slow' } }
function observation(probe: ProbeItemRecord, at: string): ProbeObservation {
  return {
    monitoring_instance_id: 'mi_1', target_id: target.target_id, probe_item_id: probe.probe_item_id,
    probe_kind: probe.probe_kind, observed_at: at, received_at: at, agent_version: 'test',
    fingerprint: at, result_kind: 'success', latency_ms: 20, http_status: 200, tls_expiry_days: null,
    maintenance_context: false, is_backfilled: false, sync_batch_id: 'sync',
  }
}
function renderLanes(window: TimeWindow, recent: ProbeObservation[], latest: ProbeObservation[]) {
  const byProbe = new Map<string, ProbeObservation[]>()
  for (const item of [...recent, ...latest]) byProbe.set(item.probe_item_id, [...(byProbe.get(item.probe_item_id) ?? []), item])
  return render(<ProbeLanes
    target={target} probeItems={[fast, slow]} recentObservations={recent} observationsByProbe={byProbe}
    freshnessByProbe={new Map()} timeWindow={window} onTimeWindowChange={vi.fn()} windowError={null}
    onRetryWindow={undefined} since={null} readOnly actionsDisabled={false} addDisabled={false} mutationError={null}
    pendingConfirmation={null} confirmationDisabled={false} addProbeButtonRef={createRef<HTMLButtonElement>()}
    registerDeleteButtonRef={vi.fn()} onAdd={vi.fn()} onEdit={vi.fn()} onToggle={vi.fn()} onDelete={vi.fn()}
    onConfirmDelete={vi.fn()} onCancelDelete={vi.fn()}
  />)
}

describe('probe sample coverage', () => {
  afterEach(() => { vi.restoreAllMocks(); vi.unstubAllGlobals() })

  it.each([['24h', 288], ['7d', 2016]] as const)('describes the shared %s limit without treating omitted probes as unobserved', (window, limit) => {
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(600)
    vi.stubGlobal('ResizeObserver', class { observe() {} disconnect() {} })
    const start = Date.parse('2026-04-24T09:00:00Z')
    const recent = Array.from({ length: limit }, (_, i) => observation(fast, new Date(start + i * 5000).toISOString()))
    recent[0] = { ...recent[0]!, latency_ms: 0 }
    recent[1] = { ...recent[1]!, result_kind: 'failure', latency_ms: null, maintenance_context: true, is_backfilled: true }
    const oldSlow = { ...observation(slow, '2026-04-01T09:00:00Z'), latency_ms: 999 }
    const { container } = renderLanes(window, recent, [oldSlow])

    expect(screen.getByText(new RegExp(`所有探测项共用最多 ${limit} 条最近观测`))).toHaveTextContent('之前可能未覆盖')
    expect(screen.getByText(new RegExp(`最近返回 ${limit} 条观测，1 条为回填`))).toBeInTheDocument()
    const slowLane = screen.getByRole('region', { name: /^探测项 pb_slow/ })
    expect(within(slowLane).getByText(/已有最近观测，可能受返回上限影响/)).toBeInTheDocument()
    expect(within(slowLane).getByText('999')).toBeInTheDocument()
    expect(within(slowLane).queryByRole('img', { name: /延迟趋势/ })).not.toBeInTheDocument()
    fireEvent.click(within(slowLane).getByRole('button', { name: /^查看明细/ }))
    expect(within(slowLane).getByText('返回样本数量').nextElementSibling).toHaveTextContent('—')
    expect(within(slowLane).getByText('返回样本延迟').nextElementSibling).toHaveTextContent('—')

    const plot = screen.getByRole('img', { name: /返回 .* 条观测/ })
    expect(plot).toHaveAttribute('width', '600')
    expect(within(plot).getByText('返回样本达到上限，此时段可能未覆盖')).toBeInTheDocument()
    expect(container.querySelector('.td-cell.is-uncovered title')).toHaveTextContent('可能未覆盖')
    expect(container.querySelector('.td-cell.is-fail.is-maintenance title')).toHaveTextContent('1 次失败')
    expect(container.querySelector('.td-cell.is-fail.is-maintenance title')).toHaveTextContent('1 条维护上下文，1 条回填')
    expect(plot.querySelector('.td-line')).toBeInTheDocument()
  })

  it('does not claim truncation below the limit and keeps a zero sample distinct from gaps', () => {
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(600)
    vi.stubGlobal('ResizeObserver', class { observe() {} disconnect() {} })
    const zero = { ...observation(fast, '2026-04-24T13:00:00Z'), latency_ms: 0 }
    const oldSlow = observation(slow, '2026-04-01T09:00:00Z')
    const { container } = renderLanes('24h', [zero], [oldSlow])
    expect(screen.queryByText(/可能未覆盖|已达上限/)).not.toBeInTheDocument()
    const slowLane = screen.getByRole('region', { name: /^探测项 pb_slow/ })
    expect(within(slowLane).getByText('所选窗口未返回此探测项的观测；最近观测见明细')).toBeInTheDocument()
    const plot = screen.getByRole('img', { name: /样本平均 0 ms，最高 0 ms/ })
    expect(plot.querySelector('.td-dot')).toBeInTheDocument()
    expect(container.querySelector('.td-cell.is-empty title')).toHaveTextContent('无返回观测')
    expect(container.querySelector('.td-cell:not(.is-empty) title')).toHaveTextContent('1 条返回观测')
  })
})
