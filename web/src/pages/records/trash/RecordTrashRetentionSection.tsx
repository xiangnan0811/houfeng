import { useId } from 'react'

import { Button, Timestamp } from '../../../components/atoms'
import type { RecordTrashPolicyStatus, RecordTrashRecordRetention } from '../../../lib/types'
import {
  RECORD_TRASH_CLEANUP_UNKNOWN,
  RECORD_TRASH_STATE_COPY,
  recordTrashCapacityPressure,
  recordTrashCleanupActive,
  recordTrashCleanupEstimate,
} from './recordTrashPresentation'
import { useRecordTrashPolicy } from './useRecordTrashPolicy'

/** 只显示服务端给出的最早自动清理时间；没有时明确为未知，不用保留期满时间代替。 */
function expiryText(status: RecordTrashPolicyStatus, record: RecordTrashRecordRetention) {
  const estimate = recordTrashCleanupEstimate(status, record)
  if (estimate.kind === 'protected') return '不参与自动清理'
  if (estimate.kind === 'inactive') return RECORD_TRASH_STATE_COPY[status.status].label
  return estimate.kind === 'known' ? <Timestamp value={estimate.at} mode="both" /> : RECORD_TRASH_CLEANUP_UNKNOWN
}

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
  const headingId = useId()
  const { load, reload } = useRecordTrashPolicy({ recordId, refreshKey })
  if (load.phase === 'forbidden') return null
  const status = load.phase === 'ready' ? load.status : null
  const record = status?.record ?? null

  return (
    <section className="record-section record-trash-retention" aria-labelledby={headingId} aria-busy={load.phase === 'loading'}>
      <h2 className="record-section__title" id={headingId}>回收站保留</h2>
      {load.phase === 'loading' ? <p className="record-muted" role="status">正在读取保留信息…</p> : null}
      {load.phase === 'error' ? (
        <>
          <p className="record-muted" role="alert">{load.message}</p>
          <div className="record-section__actions">
            <Button size="sm" variant="secondary" onClick={reload}>重试</Button>
          </div>
        </>
      ) : null}
      {status && !record ? <p className="record-muted">暂无这条记录的保留详情。</p> : null}
      {status && record ? (
        <>
          <dl className="record-trash-facts record-trash-facts--stacked" aria-label="这条记录的回收站保留">
            <div className="record-trash-facts__item">
              <dt>移入回收站</dt>
              <dd><Timestamp value={record.trashed_at} mode="both" /></dd>
            </div>
            <div className="record-trash-facts__item">
              <dt>保护</dt>
              <dd>{record.protected ? '受保护' : '未受保护'}</dd>
            </div>
            <div className="record-trash-facts__item">
              <dt>保留期限</dt>
              <dd>
                <span>{record.overdue ? '已到期' : '未到期'}</span>
                {/* 保留期满只是期限事实，不是清理时间；自动清理未运行或受保护时不显示。 */}
                {recordTrashCleanupActive(status) && !record.protected && record.expected_expiry_at ? (
                  <> · 期满 <Timestamp value={record.expected_expiry_at} mode="absolute" /></>
                ) : null}
              </dd>
            </div>
            {record.grace_until ? (
              <div className="record-trash-facts__item">
                <dt>宽限期至</dt>
                <dd><Timestamp value={record.grace_until} mode="both" /></dd>
              </div>
            ) : null}
            <div className="record-trash-facts__item">
              <dt>预计清理</dt>
              <dd>{expiryText(status, record)}</dd>
            </div>
          </dl>
          <p className="record-muted">{expiryNote(status, record)}</p>
        </>
      ) : null}
    </section>
  )
}
