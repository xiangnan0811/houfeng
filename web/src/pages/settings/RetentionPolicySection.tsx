import type { SettingsRetentionPolicyForm } from './types'

type RetentionPolicySectionProps = {
  value: SettingsRetentionPolicyForm
  onChange: (patch: Partial<SettingsRetentionPolicyForm>) => void
}

export function RetentionPolicySection({ value, onChange }: RetentionPolicySectionProps) {
  return (
    <>
      <div className="ss-title">数据保留策略</div>
      <div className="ss-desc">新版标准 Compose 部署保留 72 小时主机和心跳明细。之后主机历史按 5 分钟汇总至第 30 天，按小时汇总至第 365 天，再按 UTC 日长期保留。心跳历史按小时长期保留。</div>
      <div className="ss-desc">探测原始数据默认保留 30 天。旧部署的主机和心跳明细也沿用原始层天数，实时心跳留空时跟随原始层，恢复和证据所需的心跳仍按原始层保留。</div>
      <div className="ss-desc">主机和探测共用 UTC 日基线保留天数，默认 365 天。缩短天数会同时清理两类过期基线。事件、通知、生命周期审计、业务历史及 IP 质量报告长期保留。</div>
      <div className="settings-row-group settings-row-group--2">
        <div className="settings-row">
          <span className="sr-label">探测原始层保留</span>
          <span className="sr-value">
            <input
              className="input input--compact"
              aria-label="探测原始层保留天数"
              inputMode="numeric"
              min={30}
              max={365}
              value={value.rawLayerDays}
              onChange={(e) => onChange({ rawLayerDays: e.target.value })}
            /> 天
          </span>
        </div>
        <div className="settings-row">
          <span className="sr-label">旧部署实时心跳保留</span>
          <span className="sr-value">
            <input
              className="input input--compact"
              aria-label="旧部署实时心跳保留天数"
              inputMode="numeric"
              placeholder="跟随原始层"
              value={value.liveHeartbeatDays}
              onChange={(e) => onChange({ liveHeartbeatDays: e.target.value })}
            /> 天
          </span>
        </div>
        <div className="settings-row">
          <span className="sr-label">主机和探测日基线保留</span>
          <span className="sr-value">
            <input
              className="input input--compact"
              aria-label="主机和探测日基线保留天数"
              inputMode="numeric"
              value={value.aggregateLayerDays}
              onChange={(e) => onChange({ aggregateLayerDays: e.target.value })}
            /> 天
          </span>
        </div>
      </div>
    </>
  )
}
