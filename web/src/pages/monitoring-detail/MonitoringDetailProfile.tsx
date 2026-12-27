import type { ReactNode } from 'react'
import { Link, useLocation } from 'react-router-dom'

import { Hostname, Timestamp } from '../../components/atoms'
import { Button } from '../../components/atoms/Button'
import type { HostSample, MonitoringInstanceRecord, VPSSummary } from '../../lib/types'
import { useCopyToClipboard } from '../../lib/useCopyToClipboard'
import { Facts, Icon, Panel, State, toneOf } from '../../ui'
import { formatSampledUptime } from '../monitoring/monitoringHelpers'
import type { HeartbeatFreshness } from '../monitoring/types'
import { MonitoringInstancePhases } from './MonitoringInstancePhases'
import { formatMonitoringInstanceLocation, formatMonitoringInstanceProvider } from './monitoringDetailHelpers'
import type { OnlineEvidenceStatus } from './types'

type Props = {
  monitoringInstance: MonitoringInstanceRecord
  readOnly: boolean
  linkedVPS: VPSSummary[]
  linkedVPSLoading: boolean
  linkedVPSLoaded: boolean
  linkedVPSError: string | null
  onRetryLinkedVPS: () => void
  returnVPSId: string | null
  heartbeatFreshness?: HeartbeatFreshness | undefined
  waitingForHeartbeat?: boolean | undefined
  onlineEvidenceStatus?: OnlineEvidenceStatus | undefined
  snapshotReadAt: Date | null
  sample: HostSample | null
  onEditMetadata: () => void
}

function heartbeatText(
  freshness: HeartbeatFreshness | undefined,
  snapshotReadAt: Date | null,
  fallbackAt: string | undefined,
  waiting: boolean,
): ReactNode {
  if (freshness?.kind === 'missing') return waiting ? '尚无' : '未收到心跳'
  if (freshness?.kind === 'invalid') return '时间无效'
  const at = freshness && 'at' in freshness ? freshness.at : fallbackAt
  if (!at) return '—'
  return (
    <>
      {snapshotReadAt ? <Timestamp value={at} mode="relative" now={snapshotReadAt} /> : <Timestamp value={at} mode="absolute" />}
      {!waiting && freshness?.kind === 'stale' ? <span className="md-stale"> · 心跳过期</span> : null}
      {freshness?.kind === 'policy-unavailable' ? ' · 策略不可用' : null}
    </>
  )
}

function LinkedVPSBlock({
  linkedVPS,
  loading,
  loaded,
  error,
  returnVPSId,
  onRetry,
}: {
  linkedVPS: VPSSummary[]
  loading: boolean
  loaded: boolean
  error: string | null
  returnVPSId: string | null
  onRetry: () => void
}) {
  const { state } = useLocation()
  const sourceReachable =
    !loading &&
    !error &&
    loaded &&
    linkedVPS.length === 1 &&
    Boolean(linkedVPS[0]?.vps_id) &&
    linkedVPS[0]?.vps_id === returnVPSId

  const returnLink =
    returnVPSId && !sourceReachable ? (
      <Link className="btn sm ghost" to={`/vps/${encodeURIComponent(returnVPSId)}`} state={state}>
        返回来源 VPS
      </Link>
    ) : null

  if ((loading && !loaded) || (!loaded && !error)) {
    return (
      <div className="md-vps is-none" data-testid="linked-vps-loading">
        <Icon name="server" size={16} />
        <span>关联 VPS 加载中…</span>
        {returnLink}
      </div>
    )
  }

  if (error) {
    return (
      <div className="md-vps is-none" data-testid="linked-vps-error">
        <Icon name="alert" size={16} />
        <span>关联 VPS 未同步</span>
        <Button variant="ghost" size="sm" onClick={onRetry}>重试</Button>
        {returnLink}
      </div>
    )
  }

  if (linkedVPS.length === 0) {
    return (
      <div className="md-vps is-none" data-testid="linked-vps-unlinked">
        <Icon name="unlink" size={16} />
        <span>
          <Link className="text-link" to="/vps?view=unlinked">未关联 VPS</Link>
        </span>
        {returnLink}
      </div>
    )
  }

  if (linkedVPS.length === 1) {
    const vps = linkedVPS[0]
    if (!vps?.vps_id || !vps.display_name) {
      return (
        <div className="md-vps is-none" data-testid="linked-vps-error">
          <Icon name="alert" size={16} />
          <span>关联 VPS 未同步</span>
          <Button variant="ghost" size="sm" onClick={onRetry}>重试</Button>
          {returnLink}
        </div>
      )
    }
    return (
      <div className="md-vps" data-testid="linked-vps-single">
        <Icon name="server" size={16} />
        <span>
          <Link to={`/vps/${encodeURIComponent(vps.vps_id)}`} state={state}>{vps.display_name}</Link>
        </span>
        {returnLink ?? <Icon name="right" size={14} className="md-vps__arrow" />}
      </div>
    )
  }

  const linkable = linkedVPS.slice(0, 2).filter((v): v is VPSSummary => Boolean(v?.vps_id && v.display_name))
  return (
    <div className="md-vps" data-testid="linked-vps-many">
      <Icon name="server" size={16} />
      <span>
        <div>
          {linkable.map((vps, index) => (
            <span key={vps.vps_id}>
              {index > 0 ? ' · ' : null}
              <Link to={`/vps/${encodeURIComponent(vps.vps_id)}`} state={state}>{vps.display_name}</Link>
            </span>
          ))}
        </div>
        <small>共关联 {linkedVPS.length} 台 VPS</small>
      </span>
      {returnLink}
    </div>
  )
}

export function MonitoringDetailProfile({
  monitoringInstance,
  readOnly,
  linkedVPS,
  linkedVPSLoading,
  linkedVPSLoaded,
  linkedVPSError,
  onRetryLinkedVPS,
  returnVPSId,
  heartbeatFreshness,
  waitingForHeartbeat = false,
  onlineEvidenceStatus,
  snapshotReadAt,
  sample,
  onEditMetadata,
}: Props) {
  const { copy, copied } = useCopyToClipboard()
  const retired = monitoringInstance.lifecycle_status === '已退役'
  const provider = formatMonitoringInstanceProvider(monitoringInstance.provider)
  const locationText = formatMonitoringInstanceLocation(monitoringInstance.region, monitoringInstance.city)
  const labels = Array.isArray(monitoringInstance.labels) ? monitoringInstance.labels : []
  const note = (monitoringInstance.note ?? '').trim()

  return (
    <Panel
      title="实例资料"
      action={
        readOnly || retired ? null : (
          <Button variant="ghost" size="sm" onClick={onEditMetadata}>
            <Icon name="edit" size={14} />
            编辑资料
          </Button>
        )
      }
    >
      <LinkedVPSBlock
        linkedVPS={linkedVPS}
        loading={linkedVPSLoading}
        loaded={linkedVPSLoaded}
        error={linkedVPSError}
        returnVPSId={returnVPSId}
        onRetry={onRetryLinkedVPS}
      />

      <Facts
        columns={2}
        items={[
          {
            label: '生命周期 / 绑定',
            value: (
              <span className="md-fact-inline">
                <State tone={toneOf(monitoringInstance.lifecycle_status)}>{monitoringInstance.lifecycle_status}</State>
                <span className="hf-dim">{monitoringInstance.binding_status}</span>
              </span>
            ),
          },
          {
            label: '运行控制',
            value: (
              <State tone={toneOf(monitoringInstance.monitoring_status)}>
                {monitoringInstance.monitoring_status}
              </State>
            ),
          },
          {
            label: waitingForHeartbeat ? '上次可信心跳' : '在线证据',
            value: (
              <span>
                {heartbeatText(
                  heartbeatFreshness,
                  snapshotReadAt,
                  monitoringInstance.last_trusted_online_at ?? undefined,
                  waitingForHeartbeat,
                )}
                {onlineEvidenceStatus && onlineEvidenceStatus !== 'current' ? (
                  <small className="hf-dim"> · 待确认</small>
                ) : null}
              </span>
            ),
          },
          {
            label: '最近采样 / 运行',
            value: sample ? (
              <span>
                {snapshotReadAt ? (
                  <Timestamp value={sample.observed_at} mode="relative" now={snapshotReadAt} />
                ) : (
                  <Timestamp value={sample.observed_at} mode="absolute" />
                )}
                <small className="hf-dim"> · {formatSampledUptime(sample.uptime_seconds)}</small>
              </span>
            ) : (
              <span className="hf-dim">尚无样本</span>
            ),
          },
          provider ? { label: '服务商', value: provider } : null,
          locationText ? { label: '位置', value: locationText } : null,
          { label: '分组', value: monitoringInstance.group || '—' },
          {
            label: '标签',
            value: labels.length > 0 ? labels.join(' · ') : '—',
          },
          {
            label: 'ID',
            value: (
              <button
                type="button"
                className="md-copy"
                onClick={() => void copy(monitoringInstance.monitoring_instance_id)}
                aria-label={`复制监控实例 ID ${monitoringInstance.monitoring_instance_id}`}
              >
                <Hostname truncate maxChars={20}>{monitoringInstance.monitoring_instance_id}</Hostname>
                <Icon name={copied ? 'check' : 'copy'} size={13} />
              </button>
            ),
          },
          sample?.agent_version
            ? { label: 'Agent 版本', value: <span className="mono md-ver">{sample.agent_version.split('+')[0]}</span> }
            : null,
          note ? { label: '备注', wide: true, value: <span className="md-note">{note}</span> } : null,
        ]}
      />

      <div className="md-phases-wrap">
        <MonitoringInstancePhases
          key={monitoringInstance.monitoring_instance_id}
          monitoringInstanceId={monitoringInstance.monitoring_instance_id}
          refreshKey={monitoringInstance.updated_at}
        />
      </div>
    </Panel>
  )
}
