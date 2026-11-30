import { Modal, TabPanel, Tabs, Badge, DataTable } from '../../../components/atoms'
import { PageState as PageStateView } from '../../../components/PageState'
import type {
  AssetDecisionEvidenceAssessment,
  AssetDecisionFollowupStatus,
  AssetDecisionRecordDetail,
  AssetDecisionRecordMember,
  AssetDecisionRecordStatus,
} from '../../../lib/types'
import {
  ASSET_DECISION_DETAIL_PREVIEW_LIMIT,
  READBACK_STATUS_LABELS,
  RECORD_STATUS_OPTIONS,
} from '../constants'
import {
  readbackStatusTone,
  recordCoverSummary,
  recordCoverMeta,
  recordSourceLabel,
  recordSourceDetail,
} from '../formatters'
import { parseComparisonInsight } from '../utils'
import {
  renderDetailCommand,
  renderDetailPanel,
} from '../renderHelpers'
import type { RecordDetailPanel, RecordFollowupDraft } from '../types'
import { RecordExecutionBoard } from '../components/RecordExecutionBoard'
import { RecordFollowupRows } from '../components/RecordFollowupRows'
import { createRecordMemberColumns } from '../tableColumns'

type RecordDetailState = {
  loading: boolean
  error: string | null
  detail: AssetDecisionRecordDetail | null
}

type RecordDetailModalProps = {
  open: boolean
  /** 页面级写入反馈（保存、状态、跟进）；在记录弹窗打开时保持可见。 */
  decisionNotice?: string | null
  /** 只属于当前 `record_id` 的指引（复核成员、来源快照）；由页面按记录 ID 筛选后传入。 */
  recordNotice?: string | null
  recordDetailState: RecordDetailState
  recordDetailPanel: RecordDetailPanel
  recordPatchError: string | null
  recordPatchStatus: AssetDecisionRecordStatus
  recordPatching: boolean
  selectedRecordAssessment: AssetDecisionEvidenceAssessment | null
  followupDrafts: Readonly<Record<string, RecordFollowupDraft>>
  followupSaving: Readonly<Record<string, boolean>>
  followupEditingMemberID: string | null
  onClose: () => void
  onSetRecordDetailPanel: (panel: RecordDetailPanel) => void
  onPatchRecordStatus: () => void
  onSetRecordPatchStatus: (status: AssetDecisionRecordStatus) => void
  onOpenRecordSource: (detail: AssetDecisionRecordDetail) => void
  onUpdateFollowupDraft: (vpsID: string, patch: Partial<RecordFollowupDraft>) => void
  onEditFollowupMember: (vpsID: string | null) => void
  onSaveFollowup: (member: AssetDecisionRecordMember, nextStatus?: AssetDecisionFollowupStatus) => void
  onReviewRecord: (member: AssetDecisionRecordMember) => void
}

export function RecordDetailModal({
  open,
  decisionNotice = null,
  recordNotice = null,
  recordDetailState,
  recordDetailPanel,
  recordPatchError,
  recordPatchStatus,
  recordPatching,
  selectedRecordAssessment,
  followupDrafts,
  followupSaving,
  followupEditingMemberID,
  onClose,
  onSetRecordDetailPanel,
  onPatchRecordStatus,
  onSetRecordPatchStatus,
  onOpenRecordSource,
  onUpdateFollowupDraft,
  onEditFollowupMember,
  onSaveFollowup,
  onReviewRecord,
}: RecordDetailModalProps) {
  const recordMemberColumns = createRecordMemberColumns({
    onRenderFollowupForm: (member) => (
      <RecordFollowupRows
        surface="cell"
        members={[member]}
        drafts={followupDrafts}
        saving={followupSaving}
        editingMemberID={followupEditingMemberID}
        onUpdateDraft={onUpdateFollowupDraft}
        onEditMember={onEditFollowupMember}
        onSave={onSaveFollowup}
        onShowRaw={() => onSetRecordDetailPanel('raw')}
      />
    ),
  })

  return (
    <Modal
      open={open}
      onClose={onClose}
      title={recordDetailState.detail?.title ?? '组合决策记录'}
      ariaLabel={recordDetailState.detail?.title ?? '组合决策记录'}
      size="xl"
      contentClassName="asset-decision-record-modal"
    >
      {decisionNotice && <div className="inline-alert ok" role="status">{decisionNotice}</div>}
      {recordNotice && <div className="inline-alert info" role="status">{recordNotice}</div>}
      {recordDetailState.loading ? (
        <PageStateView kind="loading" title="正在加载决策记录…" surface="empty" compact />
      ) : recordDetailState.error ? (
        <PageStateView
          kind="error"
          title="决策记录不可用"
          surface="empty"
          compact
        />
      ) : recordDetailState.detail ? (
        <div className="asset-decision-detail asset-decision-record-detail">
          <Tabs
            label="决策记录详情分区"
            idBase="asset-record-detail"
            items={[
              { value: 'overview', label: '概览' },
              { value: recordDetailPanel === 'source' ? 'source' : 'execution', label: recordDetailPanel === 'source' ? '来源' : '执行', count: recordDetailState.detail.execution_plan?.actionable_count ?? 0 },
              { value: recordDetailPanel === 'raw' ? 'raw' : 'members', label: recordDetailPanel === 'raw' ? '完整明细' : '成员', count: recordDetailState.detail.members.length },
            ]}
            value={recordDetailPanel}
            onChange={(value) => onSetRecordDetailPanel(value as RecordDetailPanel)}
          />
          <TabPanel
            idBase="asset-record-detail"
            value={recordDetailPanel}
            className="asset-decision-tab-panel"
          >
          {recordDetailPanel === 'overview' && renderDetailCommand({
            ariaLabel: '已保存决定的当前判断',
            title: '当前记录',
            summary: recordCoverSummary(recordDetailState.detail),
            footer: <span className="asset-decision-detail-command__context">{recordCoverMeta(recordDetailState.detail)}</span>,
            assessment: selectedRecordAssessment,
            insight: parseComparisonInsight(recordDetailState.detail.evidence_snapshot),
            chips: [],
            actions: (
              <button className="btn md secondary" type="button" onClick={() => onSetRecordDetailPanel('source')}>
                复核来源
              </button>
            ),
          })}
          {recordPatchError && <div className="inline-alert danger">{recordPatchError}</div>}
          {recordDetailPanel === 'execution' && renderDetailPanel('执行跟进',
            <>
              <form
                className="asset-decision-record-status-form"
                onSubmit={(event) => {
                  event.preventDefault()
                  onPatchRecordStatus()
                }}
              >
                <label className="input-field">
                  <span>推进状态</span>
                  <select
                    aria-label="推进状态"
                    className="input"
                    value={recordPatchStatus}
                    onChange={(event) => onSetRecordPatchStatus(event.target.value as AssetDecisionRecordStatus)}
                  >
                    {RECORD_STATUS_OPTIONS.map((option) => (
                      <option key={option.value} value={option.value}>{option.label}</option>
                    ))}
                  </select>
                </label>
                <button className="btn sm primary" type="submit" disabled={recordPatching || recordPatchStatus === recordDetailState.detail.status}>
                  {recordPatching ? '保存中…' : '更新状态'}
                </button>
              </form>
              <RecordExecutionBoard
                detail={recordDetailState.detail}
                followupSaving={followupSaving}
                onSaveFollowup={onSaveFollowup}
                onReviewRecord={onReviewRecord}
              />
              {recordDetailState.detail.members.length > ASSET_DECISION_DETAIL_PREVIEW_LIMIT && (
                <button className="btn-text sm secondary" type="button" onClick={() => onSetRecordDetailPanel('raw')}>
                  查看完整明细
                </button>
              )}
            </>,
          )}
          {recordDetailPanel === 'source' && renderDetailPanel('来源复核',
            <section className="asset-decision-record-continuity" aria-label="决策记录来源连续性">
              <div>
                <strong>{recordSourceLabel(recordDetailState.detail)}</strong>
                <span>{recordSourceDetail(recordDetailState.detail)}</span>
              </div>
              <div className="asset-decision-record-continuity__state">
                <Badge variant="state" tone={readbackStatusTone(recordDetailState.detail.execution_readback?.status)}>
                  {recordDetailState.detail.execution_readback?.status ? READBACK_STATUS_LABELS[recordDetailState.detail.execution_readback.status] : '等待核对结果'}
                </Badge>
                <Badge variant="count" tone={recordDetailState.detail.execution_plan?.actionable_count > 0 ? 'maintenance' : 'normal'}>
                  可推进 {recordDetailState.detail.execution_plan?.actionable_count ?? 0}
                </Badge>
                <button className="btn sm secondary" type="button" onClick={() => onOpenRecordSource(recordDetailState.detail!)}>
                  复核来源
                </button>
              </div>
            </section>,
          )}
          {recordDetailPanel === 'members' && renderDetailPanel('成员跟进',
            <>
              <RecordFollowupRows
                members={recordDetailState.detail.members}
                drafts={followupDrafts}
                saving={followupSaving}
                editingMemberID={followupEditingMemberID}
                onUpdateDraft={onUpdateFollowupDraft}
                onEditMember={onEditFollowupMember}
                onSave={onSaveFollowup}
                onShowRaw={() => onSetRecordDetailPanel('raw')}
              />
              {recordDetailState.detail.members.length <= ASSET_DECISION_DETAIL_PREVIEW_LIMIT && (
                <div className="asset-operation-actions">
                  <button className="btn-text sm secondary" type="button" onClick={() => onSetRecordDetailPanel('raw')}>
                    查看完整明细
                  </button>
                </div>
              )}
            </>,
          )}
          {recordDetailPanel === 'raw' && renderDetailPanel('完整明细',
            <div className="asset-table-scroll" role="region" aria-label="决策记录成员" tabIndex={0}>
              <DataTable
                className="asset-table asset-decision-record-members-table"
                columns={recordMemberColumns}
                rows={recordDetailState.detail.members}
                rowKey={(member) => member.vps_id}
              />
            </div>,
            true,
          )}
          </TabPanel>
        </div>
      ) : null}
    </Modal>
  )
}
