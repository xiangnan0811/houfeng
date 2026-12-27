import { Link, useLocation } from 'react-router-dom'
import { Facts, toneOf } from '../../ui'

import { Button, Timestamp } from '../../components/atoms'
import type { VPSMonitoringInstanceSummary } from '../../lib/types'
import {
  monitoringConfigurationLabel, monitoringInstanceDetailHref, monitoringInstanceName,
  monitoringObservedHealthLabel, monitoringProviderLabel, monitoringRegionLabel,
} from './vpsDetailResourcePresentation'
import { VPSObjectCard } from './VPSObjectCard'
import { When } from './VPSWhen'

type Props = {
  vpsId: string
  monitoring: VPSMonitoringInstanceSummary[]
  readOnly?: boolean
  writeBlocked?: boolean
  onCreateMonitoringInstance: () => void
  onUpgradeMonitoringInstance: (monitoringInstance: VPSMonitoringInstanceSummary) => void
}

export function VPSMonitoringInstanceLinksSection({ vpsId, monitoring, readOnly = false, writeBlocked = false, onCreateMonitoringInstance, onUpgradeMonitoringInstance }: Props) {
  const location = useLocation()
  const current = monitoring.filter((item) => item.lifecycle_status !== '已退役')
  const rows = [...current, ...monitoring.filter((item) => item.lifecycle_status === '已退役')]
  return (
    <>
      {!readOnly && current.length === 0 ? (
        <div className="as-tools"><p>{monitoring.length > 0 ? '历史实例均已退役，当前没有监控。' : '尚未关联监控实例'}</p><Button size="sm" disabled={writeBlocked} onClick={onCreateMonitoringInstance}>接入/升级 agent</Button></div>
      ) : monitoring.length === 0 ? <p className="as-empty">尚未关联监控实例</p> : null}
      <ul className="as-objects">
        {rows.map((item) => {
          const health = monitoringObservedHealthLabel(item.current_health_status, item)
          const retired = item.lifecycle_status === '已退役'
          const heartbeat = item.last_trusted_online_at || item.last_heartbeat_at
          return (
            <VPSObjectCard
              key={item.monitoring_instance_id}
              icon="activity"
              name={monitoringInstanceName(item)}
              id={item.monitoring_instance_id}
              tone={retired ? 'idle' : toneOf(health)}
              status={retired ? '已退役' : health}
              actions={(
                <>
                  <Link className="btn sm ghost" to={monitoringInstanceDetailHref(vpsId, item.monitoring_instance_id)} state={location.state}>查看监控实例</Link>
                  {!readOnly ? <Button variant="secondary" size="sm" disabled={writeBlocked} onClick={() => onUpgradeMonitoringInstance(item)}>接入/升级 agent</Button> : null}
                </>
              )}
            >
              <Facts columns={3} items={[
                { label: '生命周期', value: item.lifecycle_status || '待接入' },
                { label: '绑定状态', value: item.binding_status || '未绑定' },
                { label: '监控配置', value: monitoringConfigurationLabel(item.monitoring_status) },
                { label: '最近心跳', value: heartbeat ? <Timestamp value={heartbeat} mode="relative" /> : '尚未收到心跳' },
                { label: '关联时间', value: item.linked_at ? <span className="mono"><When value={item.linked_at} /></span> : '—' },
                retired && item.archived_at && { label: '退役时间', value: <span className="mono"><When value={item.archived_at} /></span> },
                { label: '实例 ID', value: <span className="mono">{item.monitoring_instance_id}</span> },
                { label: '服务商', value: monitoringProviderLabel(item.provider) },
                { label: '区域', value: monitoringRegionLabel(item.region, item.city) },
                item.note.trim() && { label: '关联备注', value: item.note, wide: true },
              ]} />
            </VPSObjectCard>
          )
        })}
      </ul>
    </>
  )
}
