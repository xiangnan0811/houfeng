import { useDisplayClock } from '../hooks/useDisplayClock'
import { Facts, Panel } from '../../../ui'

import { Button } from '../../../components/atoms'
import type { RecordTrashPolicyStatus, RecordTrashRecordRetention } from '../../../lib/types'
import {
  RECORD_TRASH_STATE_COPY,
  RECORD_TRASH_CLEANUP_UNKNOWN,
  recordTrashCapacityPressure,
  recordTrashCleanupActive,
  recordTrashCleanupEstimate,
  recordTrashEstimateUrgency,
} from './recordTrashPresentation'
import { Moment } from '../RecordSearchParts'
import { CleanupCountdown } from './RecordTrashCountdown'
import { useRecordTrashPolicy } from './useRecordTrashPolicy'

function expiryNote(status: RecordTrashPolicyStatus, record: RecordTrashRecordRetention): string {
  if (record.protected) return '这条记录含受保护的历史数据，自动清理不会删除它。'
  if (!recordTrashCleanupActive(status)) return RECORD_TRASH_STATE_COPY[status.status].description
  const grace = record.grace_until ? '启用自动清理时获得的宽限期结束前不会被自动删除。' : ''
  if (recordTrashCapacityPressure(status)) {
    const capacity = status.over_capacity_bytes === null ? '暂时无法确认回收站占用。' : '回收站当前超出容量上限。'
    if (record.earliest_cleanup_at) return `${grace}${capacity}按容量清理时，这条记录可能在保留期满前被删除。`
    return `${grace}${capacity}较早的记录被清理后如果仍超出上限，这条记录可能接着被清理，因此无法确定具体时间。`
  }
  if (!record.earliest_cleanup_at) return `${grace}暂时无法确定这条记录的自动清理时间，实际可能早于保留期满。`
  if (grace) return `${grace}之后按保留期限或容量上限处理。`
  return '按保留期限计算；回收站超出容量上限时，最早移入的记录可能提前清理（移入至少 24 小时后）。'
}

/**
 * 回收站记录的保留详情。调用方只在当前账号可管理且记录位于回收站时渲染；
 * 服务端按当前记录授权决定是否返回 record，未返回时不推测。
 */
export function RecordTrashRetentionSection({ recordId, refreshKey }: { recordId: string; refreshKey: string }) {
  const { load, reload } = useRecordTrashPolicy({ recordId, refreshKey })
  const nowMs = useDisplayClock()
  if (load.phase === 'forbidden') return null
  const status = load.phase === 'ready' ? load.status : null
  const record = status?.record ?? null

  const estimate = status && record ? recordTrashCleanupEstimate(status, record) : null
  return (
    <Panel title="回收站保留" className="rt-retention">
      {load.phase === 'loading' ? <p className="hf-dim" role="status">正在读取保留信息…</p> : null}
      {load.phase === 'error' ? (
        <div className="rt-message is-error"><p role="alert">{load.message}</p><Button size="sm" variant="secondary" onClick={reload}>重试</Button></div>
      ) : null}
      {status && !record ? <p className="hf-dim">暂无这条记录的保留详情。</p> : null}
      {status && record && estimate ? (
        <>
          <CleanupCountdown estimate={estimate} urgency={recordTrashEstimateUrgency(estimate, nowMs)} since={record.trashed_at} graceUntil={null} nowMs={nowMs} />
          <Facts columns={2} items={[
            { label: '移入回收站', value: <Moment value={record.trashed_at} /> },
            { label: '保护', value: record.protected ? '受保护' : '未受保护' },
            { label: '预计清理', value: estimate.kind === 'protected' ? '不参与自动清理' : estimate.kind === 'inactive' ? RECORD_TRASH_STATE_COPY[status.status].label : estimate.kind === 'known' ? <Moment value={estimate.at} /> : RECORD_TRASH_CLEANUP_UNKNOWN },
            { label: '保留期限', value: <>{record.overdue ? '已到期' : '未到期'}{recordTrashCleanupActive(status) && !record.protected && record.expected_expiry_at ? <> · 期满 <Moment value={record.expected_expiry_at} /></> : null}</> },
            record.grace_until ? { label: '宽限期至', value: <Moment value={record.grace_until} /> } : null,
          ]} />
          <p className="hf-note">{expiryNote(status, record)}</p>
        </>
      ) : null}
    </Panel>
  )
}
