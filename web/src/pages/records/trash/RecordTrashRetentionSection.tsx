import { useId } from 'react'

import { Button, Timestamp } from '../../../components/atoms'
import type { RecordTrashPolicyStatus, RecordTrashRecordRetention } from '../../../lib/types'
import { RECORD_TRASH_STATE_COPY } from './recordTrashPresentation'
import { useRecordTrashPolicy } from './useRecordTrashPolicy'

function expiryText(status: RecordTrashPolicyStatus, record: RecordTrashRecordRetention) {
  if (record.protected) return '不参与自动清理'
  if (status.status !== 'active') return RECORD_TRASH_STATE_COPY[status.status].label
  return record.expected_expiry_at ? <Timestamp value={record.expected_expiry_at} mode="both" /> : '暂无预计时间'
}

function expiryNote(status: RecordTrashPolicyStatus, record: RecordTrashRecordRetention): string {
  if (record.protected) return '这条记录含受保护的历史数据，自动清理不会删除它。'
  if (status.status === 'active') return '按保留期限计算；回收站超出容量上限时，最早移入的记录可能提前清理。'
  return RECORD_TRASH_STATE_COPY[status.status].description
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
