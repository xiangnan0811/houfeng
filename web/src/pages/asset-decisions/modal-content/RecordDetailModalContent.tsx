import { useMemo } from 'react'

import { Button, DataTable, Modal, TabPanel, Tabs } from '../../../components/atoms'
import type {
  AssetDecisionEvidenceAssessment,
  AssetDecisionFollowupStatus,
  AssetDecisionRecordDetail,
  AssetDecisionRecordMember,
  AssetDecisionRecordStatus,
} from '../../../lib/types'
import {
  ACTION_LABELS,
  READBACK_STATUS_LABELS,
  RECORD_STATUS_LABELS,
  RECORD_STATUS_OPTIONS,
  ROLE_LABELS,
} from '../constants'
import { recordSourceDetail, recordSourceLabel } from '../formatters'
import { parseComparisonInsight } from '../utils'
import { isRetiringAction } from '../costModel'
import { RecordExecutionBoard } from '../components/RecordExecutionBoard'
import { RecordFollowupRows } from '../components/RecordFollowupRows'
import { createRecordMemberColumns } from '../tableColumns'
import type { RecordDetailPanel, RecordFollowupDraft } from '../types'
import {
  BeforeAfterCostRuler,
  SheetInlineFollowupList,
} from '../components/DecisionSheetParts'
import { Facts, Notice, State, type Tone } from '../../../ui'

type RecordDetailState = {
  loading: boolean
  error: string | null
  detail: AssetDecisionRecordDetail | null
}

type RecordDetailModalProps = {
  open: boolean
  decisionNotice?: string | null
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

function readbackTone(status?: string): Tone {
  if (status === 'drift' || status === 'blocked') return 'critical'
  if (status === 'needs_evidence') return 'alert'
  if (status === 'aligned') return 'ok'
  if (status === 'open') return 'notice'
  return 'idle'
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
  const detail = recordDetailState.detail
  const comparisonSummary = detail ? parseComparisonInsight(detail.evidence_snapshot)?.summary : undefined

  const costStats = useMemo(() => {
    if (!detail) return null
    let currentMonthly = 0
    let afterMonthly = 0
    let hasAnyCost = false
    let missingRateCount = 0
    let afterCount = detail.members.length
    let currency = 'CNY'

    for (const m of detail.members) {
      const retiring = isRetiringAction(m.decided_action)
      if (retiring) afterCount -= 1
      const snap = m.evidence_snapshot as { primary_subscription?: { monthly_price_base?: number; base_currency?: string } } | undefined
      const base = snap?.primary_subscription?.monthly_price_base
      if (typeof base === 'number' && Number.isFinite(base)) {
        hasAnyCost = true
        currentMonthly += base
        if (!retiring) afterMonthly += base
        if (snap?.primary_subscription?.base_currency) currency = snap.primary_subscription.base_currency
      } else {
        missingRateCount += 1
      }
    }
    return {
      currentMonthly: hasAnyCost ? currentMonthly : null,
      afterMonthly: hasAnyCost ? afterMonthly : null,
      currentCount: detail.members.length,
      afterCount,
      currency,
      missingRateCount,
    }
  }, [detail])

  const recordMemberColumns = useMemo(
    () =>
      createRecordMemberColumns({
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
      }),
    [followupDrafts, followupSaving, followupEditingMemberID, onUpdateFollowupDraft, onEditFollowupMember, onSaveFollowup, onSetRecordDetailPanel],
  )

  const statusChanged = detail != null && recordPatchStatus !== detail.status

  const footer = detail ? (
    <div className="ad-sheet-footer">
      <div className="ad-sheet-status-ctrl">
        <label className="ad-sheet-status-label" htmlFor="ad-record-status-select">推进状态</label>
        <select
          id="ad-record-status-select"
          aria-label="推进状态"
          className="input ad-sheet-status-select"
          value={recordPatchStatus}
          onChange={(e) => onSetRecordPatchStatus(e.target.value as AssetDecisionRecordStatus)}
        >
          {RECORD_STATUS_OPTIONS.map((opt) => (
            <option key={opt.value} value={opt.value}>{opt.label}</option>
          ))}
        </select>
      </div>
      <div className="ad-sheet-footer__btns">
        <Button variant="secondary" size="md" onClick={() => onOpenRecordSource(detail)}>
          复核来源
        </Button>
        <Button
          variant="primary"
          size="md"
          disabled={recordPatching || !statusChanged}
          onClick={onPatchRecordStatus}
        >
          {recordPatching ? '保存中…' : '保存状态'}
        </Button>
      </div>
    </div>
  ) : undefined

  return (
    <Modal
      open={open}
      onClose={onClose}
      title={detail?.title ?? '组合决策记录'}
      ariaLabel={detail?.title ?? '组合决策记录'}
      size="xl"
      contentClassName="hf-sheet ad-sheet"
      footer={footer}
    >
      {recordDetailState.loading ? (
        <div className="ad-sheet-state" role="status">正在加载决策记录…</div>
      ) : recordDetailState.error ? (
        <div className="ad-sheet-state" role="alert">决策记录不可用：{recordDetailState.error}</div>
      ) : detail ? (
        <div className="ad-sheet-body">
          {decisionNotice ? <Notice tone="ok">{decisionNotice}</Notice> : null}
          {recordNotice ? <Notice tone="notice">{recordNotice}</Notice> : null}
          {recordPatchError ? <Notice tone="critical">{recordPatchError}</Notice> : null}

          {costStats ? (
            <BeforeAfterCostRuler
              currentMonthly={costStats.currentMonthly}
              afterMonthly={costStats.afterMonthly}
              currentCount={costStats.currentCount}
              afterCount={costStats.afterCount}
              currency={costStats.currency}
              missingRateCount={costStats.missingRateCount}
            />
          ) : null}

          <Tabs
            label="决策记录详情分区"
            idBase="asset-record-detail"
            items={[
              { value: 'overview', label: '概览' },
              { value: 'execution', label: '执行跟进', count: detail.execution_plan?.actionable_count ?? 0 },
              { value: 'members', label: '成员', count: detail.members.length },
              { value: 'source', label: '来源' },
              { value: 'raw', label: '完整明细' },
            ]}
            value={recordDetailPanel}
            onChange={(value) => onSetRecordDetailPanel(value as RecordDetailPanel)}
          />

          <TabPanel idBase="asset-record-detail" value={recordDetailPanel} className="ad-sheet-panel">
            {recordDetailPanel === 'overview' ? (
              <div className="ad-overview-block">
                <div className="ad-overview-lead">
                  <strong>{detail.goal || '组合决策记录'}</strong>
                  <span className="ad-overview-states">
                    <State tone={detail.status === 'completed' ? 'ok' : 'notice'}>
                      {RECORD_STATUS_LABELS[detail.status] ?? detail.status}
                    </State>
                    {detail.execution_readback?.status ? (
                      <State tone={readbackTone(detail.execution_readback.status)}>
                        {READBACK_STATUS_LABELS[detail.execution_readback.status]} · {detail.execution_readback.summary}
                      </State>
                    ) : null}
                  </span>
                </div>
                {selectedRecordAssessment?.summary ? (
                  <p className="ad-overview-sub">{selectedRecordAssessment.summary}</p>
                ) : null}
                <details>
                  <summary>保存时判断依据</summary>
                  <p>{comparisonSummary || '保存时未记录对比洞察'}</p>
                </details>
                <SheetInlineFollowupList
                  members={detail.members}
                  drafts={followupDrafts}
                  saving={followupSaving}
                  onUpdateDraft={onUpdateFollowupDraft}
                  onSave={onSaveFollowup}
                />
              </div>
            ) : null}

            {recordDetailPanel === 'execution' ? (
              <div className="ad-overview-block">
                <SheetInlineFollowupList
                  members={detail.members}
                  drafts={followupDrafts}
                  saving={followupSaving}
                  onUpdateDraft={onUpdateFollowupDraft}
                  onSave={onSaveFollowup}
                />
                <div className="ad-exec-board-wrap">
                  <RecordExecutionBoard
                    detail={detail}
                    followupSaving={followupSaving}
                    onSaveFollowup={onSaveFollowup}
                    onReviewRecord={onReviewRecord}
                  />
                </div>
              </div>
            ) : null}

            {recordDetailPanel === 'members' ? (
              <div className="ad-overview-block">
                <div className="ad-overview-rows">
                  {detail.members.map((m) => (
                    <div key={m.vps_id} className="ad-member-row ad-member-row--rec">
                      <div className="ad-member-row__id">
                        <strong className="hf-clip">{m.display_name || m.vps_id}</strong>
                        <span className="hf-dim hf-clip">{m.reason || m.followup_note || '未填写理由'}</span>
                      </div>
                      <State tone={isRetiringAction(m.decided_action) ? 'critical' : m.decided_action === 'keep' ? 'ok' : 'alert'}>
                        {ROLE_LABELS[m.decided_role]} · {ACTION_LABELS[m.decided_action]}
                      </State>
                      <State tone={readbackTone(m.execution_readback?.status)}>
                        <span>{m.execution_readback?.status ? READBACK_STATUS_LABELS[m.execution_readback.status] : '待核对'}</span>
                        {m.execution_readback?.summary ? ` · ${m.execution_readback.summary}` : null}
                      </State>
                    </div>
                  ))}
                </div>
                <SheetInlineFollowupList
                  members={detail.members}
                  drafts={followupDrafts}
                  saving={followupSaving}
                  onUpdateDraft={onUpdateFollowupDraft}
                  onSave={onSaveFollowup}
                />
              </div>
            ) : null}

            {recordDetailPanel === 'source' ? (
              <div className="ad-overview-block">
                <Facts
                  columns={2}
                  items={[
                    { label: '来源类型', value: recordSourceLabel(detail) },
                    { label: '来源说明', value: recordSourceDetail(detail) },
                    {
                      label: '执行回读',
                      value: (
                        <State tone={readbackTone(detail.execution_readback?.status)}>
                          {detail.execution_readback?.status ? READBACK_STATUS_LABELS[detail.execution_readback.status] : '待核对结果'}
                        </State>
                      ),
                    },
                    { label: '可推进步骤', value: `${detail.execution_plan?.actionable_count ?? 0} 项` },
                  ]}
                />
                <div>
                  <Button variant="secondary" size="sm" onClick={() => onOpenRecordSource(detail)}>
                    打开来源组合
                  </Button>
                </div>
              </div>
            ) : null}

            {recordDetailPanel === 'raw' ? (
              <div className="ad-raw-table" role="region" aria-label="决策记录成员" tabIndex={0}>
                <DataTable
                  columns={recordMemberColumns}
                  rows={detail.members}
                  rowKey={(member) => member.vps_id}
                />
              </div>
            ) : null}
          </TabPanel>
        </div>
      ) : null}
    </Modal>
  )
}
