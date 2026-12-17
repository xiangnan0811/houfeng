import { Timestamp } from '../../../components/atoms'
import type { RecordDeletionPreview, RecordDeletionScope, RecordSurvivingCopyKind } from '../../../lib/types'
import './RecordTrash.css'

const RECORD_DELETION_SCOPE_LABELS: Record<RecordDeletionScope, string> = {
  record_core: '正文与修订',
  record_attachments: '附件',
  record_evidence: '证据快照',
  record_markdown_client: '编辑器在线缓存',
  record_search: '搜索索引',
  record_activity_projection: '活动时间线',
  record_comparison: '横向比较',
  record_collaboration: '评论、行动与通知',
  record_portability: '导入导出任务',
}

const SURVIVING_COPY_LABELS: Record<RecordSurvivingCopyKind, string> = {
  other_record: '其他记录仍引用的相同内容',
  delivered_export: '已下载的导出文件',
  delivered_notification: '已送达的通知',
  offline_browser_buffer: '浏览器离线草稿缓冲',
  possible_external_delivery: '可能已投递到外部的副本',
}

/** 所有永久删除入口共用的“仅在线”说明：不承诺清除备份、下载、外部或离线副本，也不提供恢复期。 */
export function RecordDeletionOnlineOnlyNotice() {
  return (
    <p className="record-deletion-disclosure__warning">
      永久删除只清除在线系统中的数据，无法撤销，也不能从回收站恢复。已下载的文件、已送达的通知、外部投递、浏览器离线副本和备份可能仍然保留。
    </p>
  )
}

/** 预览披露：在线删除范围、可能保留的副本与备份情况。未知数量如实显示“未知”。 */
export function RecordDeletionDisclosure({ preview, title }: { preview: RecordDeletionPreview; title?: string }) {
  const backup = preview.backup_inventory
  const copies = preview.surviving_copies.filter((copy) => copy.count_status === 'unknown' || copy.copy_count > 0)
  return (
    <div className="record-deletion-disclosure" aria-label={title ? `${title} 的删除预览` : '删除预览'} role="group">
      <div className="record-deletion-disclosure__block">
        <span className="record-deletion-disclosure__label">将在线删除</span>
        <ul className="record-deletion-disclosure__scopes">
          {preview.online_purge_scopes.map((scope) => <li key={scope}>{RECORD_DELETION_SCOPE_LABELS[scope]}</li>)}
        </ul>
      </div>
      <div className="record-deletion-disclosure__block">
        <span className="record-deletion-disclosure__label">可能保留</span>
        {copies.length === 0 ? (
          <p className="record-deletion-disclosure__text">未发现其他在线副本。</p>
        ) : (
          <ul className="record-deletion-disclosure__copies">
            {copies.map((copy) => (
              <li key={`${copy.scope}:${copy.kind}`}>
                {SURVIVING_COPY_LABELS[copy.kind]}（{RECORD_DELETION_SCOPE_LABELS[copy.scope]}）：
                {copy.count_status === 'known' ? `${copy.copy_count} 份` : '数量未知'}
              </li>
            ))}
          </ul>
        )}
      </div>
      <div className="record-deletion-disclosure__block">
        <span className="record-deletion-disclosure__label">备份</span>
        {backup.availability === 'unavailable' ? (
          <p className="record-deletion-disclosure__text">无法确认备份中是否仍有副本；备份不会因本次删除而清除。</p>
        ) : (
          <p className="record-deletion-disclosure__text">
            {backup.managed_backup.retained_copy_count === 0
              ? '托管备份中没有这条记录的副本。'
              : <>托管备份中仍有 {backup.managed_backup.retained_copy_count} 份副本，最长保留 {backup.managed_backup.maximum_retention_days} 天
                {backup.managed_backup.latest_expires_at ? <>，最晚 <Timestamp value={backup.managed_backup.latest_expires_at} mode="absolute" /> 过期</> : null}。</>}
          </p>
        )}
      </div>
      <p className="record-deletion-disclosure__expiry">
        预览有效至 <Timestamp value={preview.expires_at} mode="absolute" />，过期后需重新获取预览。
      </p>
    </div>
  )
}
