import { useState, type ReactNode } from 'react'

import { Button } from '../../components/atoms/Button'
import { MonoDigits, Timestamp } from '../../components/atoms/Mono'
import { formatElapsedSince } from '../../lib/format'
import type { ActiveIncidentRecord, HostSample, MonitoringInstanceRecord } from '../../lib/types'
import { Notice, type Tone } from '../../ui'
import { HEARTBEAT_RECONNECT_DETAIL, HEARTBEAT_RECONNECT_LABEL } from '../monitoring/heartbeatFreshness'
import type { HeartbeatFreshness } from '../monitoring/types'
import { MONITORING_INSTANCE_BINDING_CONFLICT_STATUS } from './monitoringDetailConstants'
import type { OnlineEvidenceStatus } from './types'

type Props = {
  monitoringInstance: MonitoringInstanceRecord
  incidents: ActiveIncidentRecord[]
  incidentsError: string | null
  incidentsLoaded: boolean
  incidentsRetrying: boolean
  onRetryIncidents: () => void
  runtimeError: string | null
  runtimeFactsError: string | null
  runtimeFactsLoading: boolean
  hasRetainedRuntimeFacts: boolean
  onRetryRuntimeFacts: () => void
  bindingConflictLoading: boolean
  bindingConflictError: string | null
  onRetryBindingConflict: () => void
  onOpenBindingConflict: () => void
  onOpenIncidentHistory: () => void
  heartbeatFreshness?: HeartbeatFreshness | undefined
  waitingForHeartbeat?: boolean | undefined
  reconnectError?: string | null | undefined
  onlineEvidenceStatus?: OnlineEvidenceStatus | undefined
  onRetryOnlineEvidence?: (() => void) | undefined
  snapshotReadAt: Date | null
  sample: HostSample | null
}

function earliestIncident(incidents: ActiveIncidentRecord[]): ActiveIncidentRecord | null {
  return [...incidents].sort((a, b) => Date.parse(a.started_at) - Date.parse(b.started_at))[0] ?? null
}

function incidentTone(status: string, fallback?: string): Tone {
  const value = status === '严重' || status === '告警' || status === '关注' ? status : fallback
  if (value === '严重') return 'critical'
  if (value === '关注') return 'notice'
  return 'alert'
}

function coversHeartbeat(summary: string, incidents: ActiveIncidentRecord[]): boolean {
  if (/心跳/.test(summary)) return true
  return incidents.some(
    incident => incident.incident_class === 'heartbeat_stale' || /心跳/.test(incident.source_summary || ''),
  )
}

function relativeStamp(value: string | undefined, now: Date | null): ReactNode {
  if (!value) return '尚无'
  return now ? <Timestamp value={value} mode="relative" now={now} /> : <Timestamp value={value} mode="absolute" />
}

/** 最多占一行：最紧迫的一条直接可读，其余收在后面，保证首屏始终完整露出八条曲线。 */
export function MonitoringDetailNotices({
  monitoringInstance,
  incidents,
  incidentsError,
  incidentsLoaded,
  incidentsRetrying,
  onRetryIncidents,
  runtimeError,
  runtimeFactsError,
  runtimeFactsLoading,
  hasRetainedRuntimeFacts,
  onRetryRuntimeFacts,
  bindingConflictLoading,
  bindingConflictError,
  onRetryBindingConflict,
  onOpenBindingConflict,
  onOpenIncidentHistory,
  heartbeatFreshness,
  onlineEvidenceStatus,
  waitingForHeartbeat,
  reconnectError,
  onRetryOnlineEvidence,
  snapshotReadAt,
  sample,
}: Props) {
  const [expanded, setExpanded] = useState(false)
  const retired = monitoringInstance.lifecycle_status === '已退役' || monitoringInstance.vps_lifecycle_status === 'archived'
  const showBindingConflict = !retired && monitoringInstance.binding_status === MONITORING_INSTANCE_BINDING_CONFLICT_STATUS
  const unbound = monitoringInstance.binding_status === '未绑定'
  const activeIncidentCount = monitoringInstance.current_active_incident_count
  const showActiveIncidents = !retired && (activeIncidentCount > 0 || incidents.length > 0)
  const firstIncident = earliestIncident(incidents)
  const incidentSummary =
    monitoringInstance.current_primary_issue_summary || firstIncident?.source_summary || '存在活跃异常'
  const incidentCount = activeIncidentCount > 0 ? activeIncidentCount : incidents.length
  const heartbeatCovered = showActiveIncidents && coversHeartbeat(incidentSummary, incidents)
  const evidenceCurrent = !waitingForHeartbeat && (onlineEvidenceStatus === undefined || onlineEvidenceStatus === 'current')
  const showStale = evidenceCurrent && !retired && !unbound && heartbeatFreshness?.kind === 'stale' && !heartbeatCovered
  const showMissingHeartbeat = evidenceCurrent && !retired && !unbound && heartbeatFreshness?.kind === 'missing' && !heartbeatCovered
  const showMaintenance = monitoringInstance.monitoring_status === '维护中'
  const showPause = monitoringInstance.monitoring_status === '暂停'
  const evidenceUnavailable = onlineEvidenceStatus === 'unavailable'
  const evidenceInterrupted = onlineEvidenceStatus === 'interrupted'
  const heartbeatAt =
    heartbeatFreshness && 'at' in heartbeatFreshness
      ? heartbeatFreshness.at
      : monitoringInstance.last_trusted_online_at ?? undefined

  const lines: Array<{ key: string; tone: Tone; title: ReactNode; detail?: ReactNode; action?: ReactNode }> = []

  if (showBindingConflict) {
    lines.push({
      key: 'binding-conflict',
      tone: 'alert',
      title: '绑定冲突待确认',
      detail: bindingConflictError || (bindingConflictLoading ? '正在加载…' : undefined),
      action: bindingConflictError ? (
        <Button variant="ghost" size="sm" aria-label="重试加载绑定冲突" onClick={onRetryBindingConflict}>
          重试
        </Button>
      ) : (
        <Button variant="primary" size="sm" disabled={bindingConflictLoading} onClick={onOpenBindingConflict}>
          处置绑定冲突
        </Button>
      ),
    })
  }

  if (runtimeError) {
    lines.push({ key: 'runtime-error', tone: 'critical', title: runtimeError })
  }

  if (showActiveIncidents) {
    lines.push({
      key: 'active-incidents',
      tone: incidentTone(monitoringInstance.current_health_status, firstIncident?.severity),
      title: incidentSummary,
      detail: (
        <>
          活跃 <MonoDigits>{incidentCount}</MonoDigits>
          {firstIncident?.started_at ? (
            <>
              {' · 已持续 '}
              <MonoDigits>{formatElapsedSince(firstIncident.started_at)}</MonoDigits>
            </>
          ) : null}
        </>
      ),
      action: (
        <Button variant="ghost" size="sm" onClick={onOpenIncidentHistory}>
          查看事件
        </Button>
      ),
    })
  }

  if (runtimeFactsError) {
    lines.push({
      key: 'runtime-facts-error',
      tone: 'alert',
      title: hasRetainedRuntimeFacts
        ? `运行指标刷新失败，仍显示上次结果：${runtimeFactsError}`
        : `运行指标不可用：${runtimeFactsError}`,
      action: (
        <Button variant="ghost" size="sm" disabled={runtimeFactsLoading} onClick={onRetryRuntimeFacts}>
          {runtimeFactsLoading ? '重试中…' : '重试运行指标'}
        </Button>
      ),
    })
  }

  if (evidenceUnavailable || evidenceInterrupted) {
    lines.push({
      key: 'online-evidence',
      tone: 'notice',
      title: evidenceUnavailable ? '在线证据自动更新不可用' : '在线证据更新中断',
      detail: snapshotReadAt ? (
        <>
          保留上次读取结果（<Timestamp value={snapshotReadAt.toISOString()} mode="absolute" />），当前在线状态待确认
        </>
      ) : (
        '当前在线状态待确认'
      ),
      action: (
        <Button variant="ghost" size="sm" aria-label="重试在线证据" onClick={onRetryOnlineEvidence}>
          重试在线证据
        </Button>
      ),
    })
  }

  if (waitingForHeartbeat) {
    lines.push({
      key: 'waiting-heartbeat',
      tone: 'notice',
      title: HEARTBEAT_RECONNECT_LABEL,
      detail: HEARTBEAT_RECONNECT_DETAIL,
    })
  }

  if (reconnectError) {
    lines.push({
      key: 'reconnect-error',
      tone: 'notice',
      title: '重连状态未更新，仍显示上次读取结果',
      detail: reconnectError,
    })
  }

  if (showStale) {
    lines.push({
      key: 'stale',
      tone: 'stale',
      title: '心跳过期',
      detail: (
        <>
          末次心跳 {relativeStamp(heartbeatAt, snapshotReadAt)}，末次采样 {sample ? relativeStamp(sample.observed_at, snapshotReadAt) : '尚无'}
          {sample ? '，下方读数停在那一刻' : ''}
        </>
      ),
    })
  }

  if (showMissingHeartbeat) {
    lines.push({
      key: 'missing-heartbeat',
      tone: 'alert',
      title: '还没有来自这台主机的心跳',
      detail: sample ? <>当前样本 {relativeStamp(sample.observed_at, snapshotReadAt)}</> : '当前样本尚无',
    })
  }

  if (showMaintenance) {
    lines.push({
      key: 'maintenance',
      tone: 'maintenance',
      title: '维护中',
      detail: '观测继续，异常通知已抑制',
    })
  }

  if (showPause) {
    lines.push({
      key: 'pause',
      tone: 'idle',
      title: '监控已暂停',
      detail: '不会按在线主机判定或发出通知',
    })
  }

  if (incidentsError && incidentsLoaded) {
    lines.push({
      key: 'incidents-error',
      tone: 'alert',
      title: incidentsError,
      action: (
        <Button
          variant="ghost"
          size="sm"
          aria-label="重试加载活跃异常"
          disabled={incidentsRetrying}
          onClick={onRetryIncidents}
        >
          {incidentsRetrying ? '重试中…' : '重试'}
        </Button>
      ),
    })
  }

  const [first, ...rest] = lines
  if (!first) return null
  const shown = expanded ? lines : [first]

  return (
    <div className="md-notices">
      {shown.map(line => (
        <Notice
          key={line.key}
          tone={line.tone}
          action={
            <>
              {line.action}
              {line === first && rest.length > 0 ? (
                <Button
                  variant="ghost"
                  size="sm"
                  aria-expanded={expanded}
                  onClick={() => setExpanded(v => !v)}
                >
                  {expanded ? '收起' : `另有 ${rest.length} 条`}
                </Button>
              ) : null}
            </>
          }
        >
          <b>{line.title}</b>
          {line.detail ? <span className="md-notices__detail">{line.detail}</span> : null}
        </Notice>
      ))}
    </div>
  )
}
