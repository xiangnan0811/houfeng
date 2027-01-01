import { fireEvent, render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { describe, expect, it, vi } from 'vitest'

import type { VPSOverviewAnomaly } from '../../lib/types'
import { VPSOverviewAnomalies } from './VPSOverviewAnomalies'

function anomaly(overrides: Partial<VPSOverviewAnomaly> = {}): VPSOverviewAnomaly {
  return {
    rule_id: 'monitoring.health.abnormal.v1',
    severity: 'critical',
    title: '监控异常',
    source: 'monitoring',
    primary_action: {
      id: 'open_monitoring',
      label: '查看监控',
      route: '/monitoring?abnormal=1',
    },
    secondary_actions: [],
    ...overrides,
  }
}

describe('VPSOverviewAnomalies contract', () => {
  it('keeps healthy query counts at zero', () => {
    const { container, rerender } = render(
      <VPSOverviewAnomalies vpsId="vps_001" anomalies={[]} onCommand={vi.fn()} />,
    )
    expect(container.querySelectorAll('.vps-overview-anomalies').length).toBe(0)
    expect(container.querySelectorAll('[aria-labelledby="vps-overview-anomalies-title"]').length).toBe(0)

    rerender(
      <MemoryRouter>
        <VPSOverviewAnomalies
          vpsId="vps_001"
          anomalies={[anomaly()]}
          onCommand={vi.fn()}
        />
      </MemoryRouter>,
    )
    expect(screen.getByRole('heading', { name: '需要关注' })).toBeInTheDocument()

    rerender(<VPSOverviewAnomalies vpsId="vps_001" anomalies={[]} onCommand={vi.fn()} />)
    expect(container.querySelectorAll('.vps-overview-anomalies').length).toBe(0)
  })

  it('folds heartbeat loss into one agent-lost item and keeps the incident entry', () => {
    render(
      <MemoryRouter>
        <VPSOverviewAnomalies
          vpsId="vps_001"
          heartbeatLostSince="2026-10-09T04:36:59Z"
          anomalies={[
            anomaly({ detail: '最近 875 个心跳周期未收到心跳', primary_action: { id: 'open_monitoring', label: '查看监控', route: '/monitoring/mi_001' } }),
            anomaly({
              rule_id: 'monitoring.incidents.open.v1',
              severity: 'warning',
              title: '存在未关闭事件',
              detail: '最近 875 个心跳周期未收到心跳',
              primary_action: { id: 'open_incidents', label: '查看事件', route: '/events?object_type=monitoring_instance&object_id=mi_001' },
            }),
            anomaly({ rule_id: 'ip_quality.partial.v1', severity: 'notice', title: 'IP 质量采集不完整', source: 'ip_quality', primary_action: null }),
          ]}
          onCommand={vi.fn()}
        />
      </MemoryRouter>,
    )

    expect(screen.getByRole('heading', { name: '心跳过期' })).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: '存在未关闭事件' })).not.toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: '监控异常' })).not.toBeInTheDocument()
    expect(screen.getByText(/此后未收到新的可信实时心跳/)).toBeInTheDocument()
    expect(screen.queryByText(/此后没有新的监控数据/)).not.toBeInTheDocument()
    expect(screen.getByRole('link', { name: '查看监控' })).toHaveAttribute('href', '/monitoring/mi_001')
    expect(screen.getByRole('link', { name: '查看事件' })).toHaveAttribute('href', '/events?object_type=monitoring_instance&object_id=mi_001')
    expect(screen.getByRole('heading', { name: 'IP 质量采集不完整' })).toBeInTheDocument()
  })

  it('keeps backend heartbeat evidence inside the closed diagnostic without inferring a cause', () => {
    const summary = '最近 12 个心跳周期未收到心跳。同期 Center 曾出现接收异常，原因待确认。'
    render(
      <MemoryRouter>
        <VPSOverviewAnomalies
          vpsId="vps_001"
          heartbeatLostSince="2026-10-09T04:36:59Z"
          anomalies={[
            anomaly({ detail: summary, primary_action: { id: 'open_monitoring', label: '查看监控', route: '/monitoring/mi_001' } }),
            anomaly({
              rule_id: 'monitoring.incidents.open.v1',
              severity: 'warning',
              title: '存在未关闭事件',
              detail: summary,
              primary_action: { id: 'open_incidents', label: '查看事件', route: '/events?object_type=monitoring_instance&object_id=mi_001' },
            }),
          ]}
          onCommand={vi.fn()}
        />
      </MemoryRouter>,
    )

    expect(screen.getByRole('heading', { name: '心跳过期' })).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: '存在未关闭事件' })).not.toBeInTheDocument()
    expect(screen.getByText(/此后未收到新的可信实时心跳/)).toBeInTheDocument()
    const details = screen.getByText(summary).closest('details')
    expect(details).not.toBeNull()
    expect(details).not.toHaveAttribute('open')
    expect(screen.getByRole('link', { name: '查看监控' })).toHaveAttribute('href', '/monitoring/mi_001')
    expect(screen.getByRole('link', { name: '查看事件' })).toHaveAttribute('href', '/events?object_type=monitoring_instance&object_id=mi_001')
  })

  it('keeps the raw monitoring anomalies when the heartbeat is not stale', () => {
    render(
      <MemoryRouter>
        <VPSOverviewAnomalies
          vpsId="vps_001"
          anomalies={[
            anomaly(),
            anomaly({ rule_id: 'monitoring.incidents.open.v1', severity: 'warning', title: '存在未关闭事件', primary_action: null }),
          ]}
          onCommand={vi.fn()}
        />
      </MemoryRouter>,
    )
    expect(screen.getByRole('heading', { name: '监控异常' })).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: '存在未关闭事件' })).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: '心跳过期' })).not.toBeInTheDocument()
  })

  it('renders allowlisted routes as links and exact commands as buttons', () => {
    const onCommand = vi.fn()
    render(
      <MemoryRouter>
        <VPSOverviewAnomalies
          vpsId="vps_001"
          anomalies={[
            anomaly(),
            anomaly({
              rule_id: 'renewal.subscription.missing.v1',
              title: '缺少有效订阅',
              primary_action: { id: 'open_subscription', label: '管理订阅' },
            }),
          ]}
          onCommand={onCommand}
        />
      </MemoryRouter>,
    )

    expect(screen.getByRole('link', { name: '查看监控' })).toHaveAttribute(
      'href',
      '/monitoring?abnormal=1',
    )
    fireEvent.click(screen.getByRole('button', { name: '管理订阅' }))
    expect(onCommand).toHaveBeenCalledTimes(1)
    expect(onCommand).toHaveBeenCalledWith('open_subscription')
  })

  it('fails closed when the API route does not exactly match its stable token', () => {
    render(
      <MemoryRouter>
        <VPSOverviewAnomalies
          vpsId="vps_001"
          anomalies={[anomaly({
            primary_action: {
              id: 'open_monitoring',
              label: '恶意监控入口',
              route: '/vps/vps_001',
            },
          })]}
          onCommand={vi.fn()}
        />
      </MemoryRouter>,
    )

    expect(screen.getByText('恶意监控入口')).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: '恶意监控入口' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '恶意监控入口' })).not.toBeInTheDocument()
  })

  it('compacts an unlinked monitoring fact without repeating source chrome', () => {
    const onCommand = vi.fn()
    render(
      <MemoryRouter>
        <VPSOverviewAnomalies
          vpsId="vps_001"
          anomalies={[anomaly({
            rule_id: 'monitoring.unlinked.v1',
            severity: 'notice',
            title: '未关联监控实例',
            source: 'monitoring',
            primary_action: { id: 'open_monitoring_instances', label: '创建并接入 agent' },
          })]}
          onCommand={onCommand}
        />
      </MemoryRouter>,
    )
    expect(screen.getByRole('heading', { name: '需要关注' })).toHaveClass('visually-hidden')
    expect(screen.getByRole('heading', { name: '未关联监控实例' })).toBeInTheDocument()
    expect(screen.queryByText('当前 VPS 没有关联监控实例。')).not.toBeInTheDocument()
    expect(screen.getByText('运行观测缺少心跳、健康与异常证据。')).toBeInTheDocument()
    expect(screen.queryByText('监控', { selector: '.vps-overview-anomalies__source' })).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '创建并接入 agent' }))
    expect(onCommand).toHaveBeenCalledWith('open_monitoring_onboarding')
  })

  it('keeps arbitrary unlinked detail inside a closed diagnostic', () => {
    const raw = '夜班备注已解除 https://ops.example/rebuild'
    render(
      <MemoryRouter>
        <VPSOverviewAnomalies
          vpsId="vps_001"
          anomalies={[anomaly({
            rule_id: 'monitoring.unlinked.v1',
            title: '未关联监控实例',
            detail: raw,
            source: 'monitoring',
            primary_action: { id: 'open_monitoring_instances', label: '创建并接入 agent' },
          })]}
          onCommand={vi.fn()}
        />
      </MemoryRouter>,
    )

    const item = screen.getByRole('heading', { name: '未关联监控实例' }).closest('li')
    const primary = screen.getByText('运行观测缺少心跳、健康与异常证据。')
    expect(item?.contains(primary)).toBe(true)
    expect(primary.closest('details')).toBeNull()
    expect(primary.closest('.as-alert__body')).not.toBeNull()
    const folded = screen.getByText(raw)
    const diagnostic = folded.closest('details')
    expect(diagnostic).not.toBeNull()
    expect(diagnostic).not.toHaveAttribute('open')
    expect(diagnostic?.contains(primary)).toBe(false)
    expect(screen.queryByText(raw, { selector: '.as-alert__body > p' })).not.toBeInTheDocument()
  })

  it('folds an unknown anomaly detail instead of using it as the judgement', () => {
    render(
      <MemoryRouter>
        <VPSOverviewAnomalies
          vpsId="vps_001"
          anomalies={[anomaly({ detail: 'probe timeout', source: 'probe_runtime' })]}
          onCommand={vi.fn()}
        />
      </MemoryRouter>,
    )

    expect(screen.getByRole('heading', { name: '监控异常' })).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: '监控异常' }).closest('li')).not.toHaveTextContent(/^probe timeout/)
    const details = screen.getByText('probe timeout').closest('details')
    expect(details).not.toHaveAttribute('open')
    expect(details).toHaveTextContent('probe_runtime')
    expect(screen.queryByText('probe timeout', { selector: '.as-alert__body > p' })).not.toBeInTheDocument()
  })
})
