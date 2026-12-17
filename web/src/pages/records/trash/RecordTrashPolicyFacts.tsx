import { Timestamp } from '../../../components/atoms'
import type { RecordTrashPolicyStatus } from '../../../lib/types'
import { formatDecimalBytes, formatExactBytes, managedUsagePercent, recordTrashCleanupActive } from './recordTrashPresentation'

function exactTitle(value: number | null): string | undefined {
  return value === null ? undefined : formatExactBytes(value)
}

/** 策略规则与逻辑占用；只有 active 才显示到期与清理时间，未知指标如实显示“未知”。 */
export function RecordTrashPolicyFacts({ status }: { status: RecordTrashPolicyStatus }) {
  const usage = managedUsagePercent(status)
  const active = recordTrashCleanupActive(status)
  const over = status.managed_bytes !== null && status.managed_bytes > status.capacity_bytes
  return (
    <dl className="record-trash-facts" aria-label="回收站规则与占用">
      <div className="record-trash-facts__item">
        <dt>保留规则</dt>
        <dd>{status.retention_days} 天 · 上限 <span title={formatExactBytes(status.capacity_bytes)}>{formatDecimalBytes(status.capacity_bytes)}</span></dd>
      </div>
      <div className="record-trash-facts__item">
        <dt>可管理占用</dt>
        <dd>
          <span title={exactTitle(status.managed_bytes)}>{formatDecimalBytes(status.managed_bytes)}</span>
          {usage !== null ? (
            <>
              <progress
                className={['record-trash-meter', over ? 'record-trash-meter--over' : ''].filter(Boolean).join(' ')}
                aria-label="可管理占用比例"
                max={100}
                value={usage}
              />
              <span className="record-trash-facts__note">{over ? '已超出上限' : `${usage}%`}</span>
            </>
          ) : null}
        </dd>
      </div>
      <div className="record-trash-facts__item">
        <dt>受保护</dt>
        <dd>
          <span title={exactTitle(status.protected_bytes)}>{formatDecimalBytes(status.protected_bytes)}</span>
          {status.protected_count !== null ? ` · ${status.protected_count} 条记录` : ''}
        </dd>
      </div>
      <div className="record-trash-facts__item">
        <dt>回收站合计</dt>
        <dd title={exactTitle(status.total_bytes)}>{formatDecimalBytes(status.total_bytes)}</dd>
      </div>
      <div className="record-trash-facts__item">
        <dt>待物理清理</dt>
        <dd>{status.pending_count === null ? '未知' : `${status.pending_count} 项`}</dd>
      </div>
      <div className="record-trash-facts__item">
        <dt>已物理释放</dt>
        <dd title={exactTitle(status.physical_released_bytes)}>{formatDecimalBytes(status.physical_released_bytes)}</dd>
      </div>
      <div className="record-trash-facts__item">
        <dt>记录数</dt>
        <dd>
          {status.total_count === null ? '未知' : `${status.total_count} 条`}
          {status.overdue_count ? <span className="record-trash-facts__note">其中 {status.overdue_count} 条已到期</span> : null}
        </dd>
      </div>
      {status.enabled ? (
        <div className="record-trash-facts__item">
          <dt>宽限期内</dt>
          <dd>{status.grace_count === null ? '未知' : `${status.grace_count} 条`}</dd>
        </div>
      ) : null}
      {active ? (
        <div className="record-trash-facts__item record-trash-facts__item--wide">
          <dt>最早到期</dt>
          <dd>{status.next_expiry_at ? <Timestamp value={status.next_expiry_at} mode="both" /> : '暂无可清理记录'}</dd>
        </div>
      ) : null}
      {active ? (
        <div className="record-trash-facts__item record-trash-facts__item--wide">
          <dt>最早可能自动清理</dt>
          <dd>{status.earliest_cleanup_at ? <Timestamp value={status.earliest_cleanup_at} mode="both" /> : '暂无'}</dd>
        </div>
      ) : null}
      {status.enabled && status.enabled_at ? (
        <div className="record-trash-facts__item record-trash-facts__item--wide">
          <dt>本次启用</dt>
          <dd><Timestamp value={status.enabled_at} mode="absolute" /></dd>
        </div>
      ) : null}
      {status.first_enabled_at ? (
        <div className="record-trash-facts__item record-trash-facts__item--wide">
          <dt>首次启用</dt>
          <dd><Timestamp value={status.first_enabled_at} mode="absolute" /></dd>
        </div>
      ) : null}
    </dl>
  )
}
