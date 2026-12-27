import { visualAttrs } from '../../../ui/visualAttrs'
import { Facts, Icon, Readout, type Fact } from '../../../ui'

import type { RecordTrashItem, RecordTrashPolicyStatus } from '../../../lib/types'
import { Moment } from '../RecordSearchParts'
import { formatDecimalBytes, formatExactBytes, managedUsagePercent, recordTrashCleanupActive } from './recordTrashPresentation'
import './RecordTrash.css'

const exact = (value: number | null) => value === null ? undefined : formatExactBytes(value)
const count = (value: number | null, unit = '条') => value === null ? '未知' : `${value} ${unit}`

/** 容量占用与保留规则；只有 active 才显示到期与清理时间，未知指标如实显示“未知”。传入 items 时，占用条按记录分段。 */
export function RecordTrashPolicyFacts({ status, items }: { status: RecordTrashPolicyStatus; items?: readonly RecordTrashItem[] | undefined }) {
  const usage = managedUsagePercent(status)
  const active = recordTrashCleanupActive(status)
  const over = status.managed_bytes !== null && status.managed_bytes > status.capacity_bytes
  const [value, unit] = formatDecimalBytes(status.managed_bytes).split(' ')
  const segments = items?.filter((item) => !item.protected).toSorted((a, b) => b.logical_bytes - a.logical_bytes)
  const known = segments?.reduce((sum, item) => sum + item.logical_bytes, 0) ?? 0
  const scale = Math.max(status.capacity_bytes, status.managed_bytes ?? 0)
  const facts: Fact[] = [
    { label: '保留', value: `${status.retention_days} 天` },
    { label: '记录', value: <>{count(status.total_count)}{status.overdue_count ? <small>{status.overdue_count} 条已到期</small> : null}</> },
    { label: '受保护', value: <span title={exact(status.protected_bytes)}>{formatDecimalBytes(status.protected_bytes)}{status.protected_count !== null ? <small>{status.protected_count} 条</small> : null}</span> },
    active && { label: '最早可能清理', value: status.earliest_cleanup_at ? <Moment value={status.earliest_cleanup_at} /> : '暂无' },
  ]
  const more: Fact[] = [
    { label: '回收站合计', value: <span title={exact(status.total_bytes)}>{formatDecimalBytes(status.total_bytes)}</span> },
    { label: '超出容量', value: status.over_capacity_bytes === null ? '未知' : status.over_capacity_bytes === 0 ? '未超出' : formatDecimalBytes(status.over_capacity_bytes) },
    { label: '待物理清理', value: count(status.pending_count, '项') },
    { label: '已物理释放', value: <span title={exact(status.physical_released_bytes)}>{formatDecimalBytes(status.physical_released_bytes)}</span> },
    status.enabled && { label: '宽限期内', value: count(status.grace_count) },
    active && { label: '最早到期', value: status.next_expiry_at ? <Moment value={status.next_expiry_at} /> : '暂无' },
    status.enabled && status.enabled_at && { label: '本次启用', value: <Moment value={status.enabled_at} /> },
    status.first_enabled_at && { label: '首次启用', value: <Moment value={status.first_enabled_at} /> },
  ]
  return (
    <div className="rt-facts" role="group" aria-label="回收站规则与占用">
      <div className="rt-capacity" title={exact(status.managed_bytes)}>
        <Readout value={value} unit={unit} {...(over ? { tone: 'alert' as const } : {})} />
        <span>上限 {formatDecimalBytes(status.capacity_bytes)}{usage === null ? null : <em>{over ? '已超出' : `${usage}%`}</em>}</span>
        <div className={over ? 'is-over' : undefined} role="progressbar" aria-label="可管理占用比例" aria-valuemin={0} aria-valuemax={100} aria-valuenow={usage ?? undefined}>
          {segments?.length && known === status.managed_bytes
            ? segments.map((item) => <i key={item.record_id} title={`${item.title || item.record_id} · ${formatDecimalBytes(item.logical_bytes)}`} {...visualAttrs({ width: `${item.logical_bytes / scale * 100}%` })} />)
            : usage === null ? null : <i {...visualAttrs({ width: `${usage}%` })} />}
          {over ? <b {...visualAttrs({ left: `${status.capacity_bytes / scale * 100}%` })} /> : null}
        </div>
      </div>
      <Facts items={facts} />
      <details><summary>全部统计<Icon name="down" size={12} /></summary><Facts items={more} /></details>
    </div>
  )
}
