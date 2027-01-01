import { fireEvent, render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import type { ActiveIncidentRecord, HostSample, MonitoringInstanceRecord } from '../../lib/types'
import { MonitoringDetailNotices } from './MonitoringDetailNotices'

const noop = vi.fn()

function instance(overrides: Partial<MonitoringInstanceRecord> = {}): MonitoringInstanceRecord {
  return {
    monitoring_instance_id: 'mi_001',
    display_name: 'Tokyo Edge',
    group: 'edge',
    region: 'ap-northeast-1',
    city: 'Tokyo',
    provider: 'Vultr',
    lifecycle_status: '已接入',
    monitoring_status: '启用',
    binding_status: '已绑定',
    labels: [],
    note: '',
    current_health_status: '正常',
    last_heartbeat_at: '2026-04-24T09:00:00Z', last_trusted_online_at: '2026-04-24T09:00:00Z',
    last_sync_at: '2026-04-24T09:05:00Z',
    current_active_incident_count: 0,
    current_primary_issue_summary: '',
    created_at: '2026-04-20T00:00:00Z',
    updated_at: '2026-04-24T09:05:00Z',
    metadata_updated_at: '2026-04-24T09:05:00Z',
    ...overrides,
  }
}

function sample(overrides: Partial<HostSample> = {}): HostSample {
  return {
    monitoring_instance_id: 'mi_001',
    observed_at: '2026-04-24T09:00:00Z',
    received_at: '2026-04-24T09:00:01Z',
    agent_version: 'dev',
    fingerprint: 'fp',
    cpu_usage_pct: 10,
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
    cpu_iowait_pct: 1,
    cpu_steal_pct: 0,
    disk_read_bytes_per_sec: 0,
    disk_write_bytes_per_sec: 0,
    disk_busy_pct: 0,
    uptime_seconds: 3600,
    maintenance_context: false,
    is_backfilled: false,
    sync_batch_id: 's',
    ...overrides,
  }
}

function renderNotices(
  overrides: Partial<Parameters<typeof MonitoringDetailNotices>[0]> = {},
) {
  return render(
    <MonitoringDetailNotices
      monitoringInstance={instance()}
      incidents={[]}
      incidentsError={null}
      incidentsLoaded
      incidentsRetrying={false}
      onRetryIncidents={noop}
      runtimeError={null}
      runtimeFactsError={null}
      runtimeFactsLoading={false}
      hasRetainedRuntimeFacts={false}
      onRetryRuntimeFacts={noop}
      bindingConflictLoading={false}
      bindingConflictError={null}
      onRetryBindingConflict={noop}
      onOpenBindingConflict={noop}
      onOpenIncidentHistory={noop}
      snapshotReadAt={new Date('2026-04-24T10:00:00Z')}
      sample={sample()}
      {...overrides}
    />,
  )
}

describe('MonitoringDetailNotices', () => {
  it('keeps the incident action inside the notice well, next to the copy', () => {
    const incidents: ActiveIncidentRecord[] = [{
      incident_id: 'inc_1',
      incident_class: 'resource_threshold',
      object_type: 'monitoring_instance',
      object_id: 'mi_001',
      severity: '严重',
      started_at: '2026-04-24T08:00:00Z',
      last_evaluated_at: '2026-04-24T10:00:00Z',
      source_summary: '磁盘使用率持续超过阈值',
    }]
    const { container } = renderNotices({
      monitoringInstance: instance({
        current_health_status: '严重',
        current_active_incident_count: 2,
        current_primary_issue_summary: '磁盘使用率持续超过阈值',
      }),
      incidents,
    })
    const notice = container.querySelector('.hf-notice[data-tone="critical"]')
    expect(notice).not.toBeNull()
    expect(notice).toHaveAttribute('role', 'alert')
    expect(notice).toHaveTextContent('磁盘使用率持续超过阈值')
    expect(notice).toHaveTextContent('活跃 2')
    expect(notice).toContainElement(screen.getByRole('button', { name: '查看事件' }))
    expect(container.querySelector('.text-link')).toBeNull()
  })

  it('does not add a second stale strip when the incident is monitoring_instance_heartbeat_missing', () => {
    const summary = '最近 12 个心跳周期未收到心跳。同期 Center 曾出现接收异常，原因待确认。'
    renderNotices({
      monitoringInstance: instance({
        current_health_status: '告警',
        current_active_incident_count: 1,
        current_primary_issue_summary: summary,
      }),
      incidents: [{
        incident_id: 'inc_hb',
        incident_class: 'monitoring_instance_heartbeat_missing',
        object_type: 'monitoring_instance',
        object_id: 'mi_001',
        severity: '告警',
        started_at: '2026-04-24T09:00:00Z',
        last_evaluated_at: '2026-04-24T10:00:00Z',
        source_summary: summary,
      }],
      heartbeatFreshness: { kind: 'stale', at: '2026-04-24T09:00:00Z' },
    })
    expect(screen.getByText(summary)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '查看事件' })).toBeInTheDocument()
    expect(screen.queryByText('心跳过期')).not.toBeInTheDocument()
  })

  it.each([
    '最近 12 个心跳周期未收到心跳。同期 Center 接收检查正常，请检查该 Agent 及网络。',
    '最近 12 个心跳周期未收到心跳。Center 接收证据不足，原因待确认。',
    '最近 12 个心跳周期未收到心跳。同期 Center 曾出现接收异常，接收检查已恢复。',
  ])('preserves backend heartbeat evidence summary verbatim: %s', (summary) => {
    renderNotices({
      monitoringInstance: instance({
        current_health_status: '严重',
        current_active_incident_count: 1,
        current_primary_issue_summary: '',
      }),
      incidents: [{
        incident_id: 'inc_hb',
        incident_class: 'monitoring_instance_heartbeat_missing',
        object_type: 'monitoring_instance',
        object_id: 'mi_001',
        severity: '严重',
        started_at: '2026-04-24T09:00:00Z',
        last_evaluated_at: '2026-04-24T10:00:00Z',
        source_summary: summary,
      }],
      heartbeatFreshness: { kind: 'missing' },
      sample: null,
    })
    expect(screen.getByText(summary)).toBeInTheDocument()
    expect(screen.queryByText('还没有来自这台主机的心跳')).not.toBeInTheDocument()
    expect(screen.queryByText('心跳过期')).not.toBeInTheDocument()
  })

  it('recognizes monitoring_instance_heartbeat_missing by class even without heartbeat prose', () => {
    renderNotices({
      monitoringInstance: instance({
        current_health_status: '告警',
        current_active_incident_count: 1,
        current_primary_issue_summary: '最近周期未收到上报',
      }),
      incidents: [{
        incident_id: 'inc_hb',
        incident_class: 'monitoring_instance_heartbeat_missing',
        object_type: 'monitoring_instance',
        object_id: 'mi_001',
        severity: '告警',
        started_at: '2026-04-24T09:00:00Z',
        last_evaluated_at: '2026-04-24T10:00:00Z',
        source_summary: '最近周期未收到上报',
      }],
      heartbeatFreshness: { kind: 'stale', at: '2026-04-24T09:00:00Z' },
    })
    expect(screen.getByText('最近周期未收到上报')).toBeInTheDocument()
    expect(screen.queryByText('心跳过期')).not.toBeInTheDocument()
  })

  it('does not treat prose or legacy heartbeat_stale class as monitoring_instance_heartbeat_missing', () => {
    const first = renderNotices({
      monitoringInstance: instance({
        current_health_status: '告警',
        current_active_incident_count: 1,
        current_primary_issue_summary: '业务心跳检查接口超时',
      }),
      incidents: [{
        incident_id: 'inc_app',
        incident_class: 'monitoring_instance_resource_pressure',
        object_type: 'monitoring_instance',
        object_id: 'mi_001',
        severity: '告警',
        started_at: '2026-04-24T09:00:00Z',
        last_evaluated_at: '2026-04-24T10:00:00Z',
        source_summary: '业务心跳检查接口超时',
      }],
      heartbeatFreshness: { kind: 'stale', at: '2026-04-24T09:00:00Z' },
    })
    expect(screen.getByText('业务心跳检查接口超时')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '另有 1 条' }))
    expect(screen.getByText('心跳过期')).toBeInTheDocument()
    first.unmount()

    renderNotices({
      monitoringInstance: instance({
        current_health_status: '告警',
        current_active_incident_count: 1,
        current_primary_issue_summary: '心跳超时',
      }),
      incidents: [{
        incident_id: 'inc_legacy',
        incident_class: 'heartbeat_stale',
        object_type: 'monitoring_instance',
        object_id: 'mi_001',
        severity: '告警',
        started_at: '2026-04-24T09:00:00Z',
        last_evaluated_at: '2026-04-24T10:00:00Z',
        source_summary: '心跳超时',
      }],
      heartbeatFreshness: { kind: 'stale', at: '2026-04-24T09:00:00Z' },
    })
    expect(screen.getByText('心跳超时')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '另有 1 条' }))
    expect(screen.getByText('心跳过期')).toBeInTheDocument()
  })

  it('keeps another primary issue ahead when heartbeat missing is also active', () => {
    renderNotices({
      monitoringInstance: instance({
        current_health_status: '严重',
        current_active_incident_count: 2,
        current_primary_issue_summary: '磁盘使用率持续超过阈值',
      }),
      incidents: [
        {
          incident_id: 'inc_disk',
          incident_class: 'monitoring_instance_disk_pressure',
          object_type: 'monitoring_instance',
          object_id: 'mi_001',
          severity: '严重',
          started_at: '2026-04-24T08:00:00Z',
          last_evaluated_at: '2026-04-24T10:00:00Z',
          source_summary: '磁盘使用率持续超过阈值',
        },
        {
          incident_id: 'inc_hb',
          incident_class: 'monitoring_instance_heartbeat_missing',
          object_type: 'monitoring_instance',
          object_id: 'mi_001',
          severity: '告警',
          started_at: '2026-04-24T09:00:00Z',
          last_evaluated_at: '2026-04-24T10:00:00Z',
          source_summary: '最近 12 个心跳周期未收到心跳。Center 接收证据不足，原因待确认。',
        },
      ],
      heartbeatFreshness: { kind: 'stale', at: '2026-04-24T09:00:00Z' },
    })
    expect(screen.getByText('磁盘使用率持续超过阈值')).toBeInTheDocument()
    expect(screen.getByRole('alert')).toHaveTextContent('活跃 2')
    expect(screen.queryByRole('button', { name: /另有/ })).not.toBeInTheDocument()
    expect(screen.queryByText('心跳过期')).not.toBeInTheDocument()
  })

  it('preserves reconnect waiting and maintenance notices alongside heartbeat missing state', () => {
    const waiting = renderNotices({
      waitingForHeartbeat: true,
      heartbeatFreshness: { kind: 'stale', at: '2026-04-24T09:00:00Z' },
    })
    expect(screen.getByText('等待重新连接')).toBeInTheDocument()
    expect(screen.queryByText('心跳过期')).not.toBeInTheDocument()
    waiting.unmount()

    renderNotices({
      monitoringInstance: instance({
        monitoring_status: '维护中',
        current_health_status: '告警',
        current_active_incident_count: 1,
        current_primary_issue_summary: '最近 12 个心跳周期未收到心跳。同期 Center 曾出现接收异常，原因待确认。',
      }),
      incidents: [{
        incident_id: 'inc_hb',
        incident_class: 'monitoring_instance_heartbeat_missing',
        object_type: 'monitoring_instance',
        object_id: 'mi_001',
        severity: '告警',
        started_at: '2026-04-24T09:00:00Z',
        last_evaluated_at: '2026-04-24T10:00:00Z',
        source_summary: '最近 12 个心跳周期未收到心跳。同期 Center 曾出现接收异常，原因待确认。',
      }],
      heartbeatFreshness: { kind: 'stale', at: '2026-04-24T09:00:00Z' },
    })
    expect(screen.getByText('最近 12 个心跳周期未收到心跳。同期 Center 曾出现接收异常，原因待确认。')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '另有 1 条' }))
    expect(screen.getByText('维护中')).toBeInTheDocument()
    expect(screen.getByText('观测继续，异常通知已抑制')).toBeInTheDocument()
    expect(screen.queryByText('心跳过期')).not.toBeInTheDocument()
  })

  it('raises stale heartbeat into its own notice when no incident exists', () => {
    const { container } = renderNotices({
      heartbeatFreshness: { kind: 'stale', at: '2026-04-24T09:30:00Z' },
      sample: sample({ observed_at: '2026-04-24T04:00:00Z' }),
    })
    const notice = container.querySelector('.hf-notice[data-tone="stale"]')
    expect(notice).toHaveTextContent('心跳过期')
    expect(notice).toHaveTextContent('下方读数停在那一刻')
    expect(screen.queryByRole('button', { name: '查看事件' })).not.toBeInTheDocument()
  })

  it('does not invent a missing-heartbeat notice for a never-bound instance', () => {
    const { container } = renderNotices({
      monitoringInstance: instance({
        binding_status: '未绑定',
        lifecycle_status: '待接入',
      }),
      heartbeatFreshness: { kind: 'missing' },
      sample: null,
    })
    expect(container.querySelector('.hf-notice')).toBeNull()
  })

  it('surfaces maintenance and pause as their own wells', () => {
    const maintenance = renderNotices({
      monitoringInstance: instance({ monitoring_status: '维护中' }),
    })
    expect(maintenance.container.querySelector('.hf-notice[data-tone="maintenance"]')).toHaveTextContent('观测继续，异常通知已抑制')
    maintenance.unmount()

    const paused = renderNotices({
      monitoringInstance: instance({ monitoring_status: '暂停' }),
    })
    expect(paused.container.querySelector('.hf-notice[data-tone="idle"]')).toHaveTextContent('监控已暂停')
  })

  it('keeps the binding-conflict action inside the notice well', () => {
    const { container } = renderNotices({
      monitoringInstance: instance({ binding_status: '指纹变更待确认' }),
    })
    const notice = container.querySelector('.hf-notice[data-tone="alert"]')
    expect(notice).toHaveTextContent('绑定冲突待确认')
    expect(notice).toContainElement(screen.getByRole('button', { name: '处置绑定冲突' }))
  })
})
