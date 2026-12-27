import { useMemo } from 'react'
import { Link } from 'react-router-dom'

import { Button, DataTable, Modal, TabPanel, Tabs, type DataTableColumn } from '../../../components/atoms'
import { AssetDecisionWorkPanel, type AssetDecisionDraft } from '../../../components/AssetDecisionWorkPanel'
import { formatMoney, formatOptional } from '../../../lib/format'
import type {
  AssetDecisionGroupDetail,
  AssetDecisionGroupMember,
  AssetDecisionRecordStatus,
  VPSAssetRecord,
} from '../../../lib/types'
import { vpsLocationLabel } from '../../assetPageUtils'
import { ACTION_LABELS, RECORD_STATUS_OPTIONS, ROLE_LABELS } from '../constants'
import { compactGroupJudgement, memberActionTone } from '../formatters'
import { isRetiringAction } from '../costModel'
import { vpsWorkbenchPath } from '../paths'
import type {
  DetailState,
  FormSubmitEvent,
  GroupDetailPanel,
  RecordDraft,
  RecordMemberDraft,
} from '../types'
import {
  BeforeAfterCostRuler,
  SheetTradeoffMemberList,
  type TradeoffMemberInfo,
} from '../components/DecisionSheetParts'
import { Icon, Meter, Notice, State } from '../../../ui'

type GroupDetailModalProps = {
  open: boolean
  detailState: DetailState
  groupDetailPanel: GroupDetailPanel
  recordDraft: RecordDraft | null
  recordDraftEditingMemberID: string | null
  recordSaving: boolean
  recordSaveError: string | null
  manualGroupCreating: boolean
  manualGroupError: string | null
  selectedVPS: VPSAssetRecord | null
  decisionDraft: AssetDecisionDraft
  decisionSubmitting: boolean
  decisionError: string | null
  memberColumns: DataTableColumn<AssetDecisionGroupMember>[]
  peakLoadByVPS?: ReadonlyMap<string, number | null>
  onClose: () => void
  onSetGroupDetailPanel: (panel: GroupDetailPanel) => void
  onUpdateRecordDraft: (patch: Partial<Pick<RecordDraft, 'title' | 'goal' | 'status'>>) => void
  onUpdateRecordDraftMember: (vpsID: string, patch: Partial<RecordMemberDraft>) => void
  onEditRecordDraftMember: (vpsID: string | null) => void
  onStartRecordSave: (detail: AssetDecisionGroupDetail) => void
  onSubmitRecordSave: (event: FormSubmitEvent) => void
  onCancelRecordSave: () => void
  onCreateManualGroupFromAuto: (detail: AssetDecisionGroupDetail) => void
  onSelectVPS: (vps: VPSAssetRecord) => void
  onCloseDecisionDrawer: () => void
  onSubmitDecision: () => void
  onUpdateDecisionDraft: (draft: AssetDecisionDraft) => void
}

function memberMonthlyBase(member: AssetDecisionGroupMember): number | null {
  const val = member.primary_subscription?.monthly_price_base
  return val != null && Number.isFinite(val) ? val : null
}

function memberCostText(member: AssetDecisionGroupMember): string {
  const sub = member.primary_subscription
  if (!sub) return '无订阅'
  if (sub.monthly_price_base != null && Number.isFinite(sub.monthly_price_base)) {
    return `${formatMoney(sub.monthly_price_base, sub.base_currency || 'CNY')}/月`
  }
  return `${formatMoney(sub.monthly_price, sub.currency)}/月`
}

export function GroupDetailModal({
  open,
  detailState,
  groupDetailPanel,
  recordDraft,
  recordDraftEditingMemberID,
  recordSaving,
  recordSaveError,
  manualGroupCreating,
  manualGroupError,
  selectedVPS,
  decisionDraft,
  decisionSubmitting,
  decisionError,
  memberColumns,
  peakLoadByVPS,
  onClose,
  onSetGroupDetailPanel,
  onUpdateRecordDraft,
  onUpdateRecordDraftMember,
  onEditRecordDraftMember,
  onStartRecordSave,
  onSubmitRecordSave,
  onCancelRecordSave,
  onCreateManualGroupFromAuto,
  onSelectVPS,
  onCloseDecisionDrawer,
  onSubmitDecision,
  onUpdateDecisionDraft,
}: GroupDetailModalProps) {
  const detail = detailState.detail

  const costStats = useMemo(() => {
    if (!detail) return null
    let currentMonthly = 0
    let afterMonthly = 0
    let hasAnyCost = false
    let missingRateCount = 0
    let afterCount = detail.members.length

    for (const m of detail.members) {
      const action = recordDraft?.members[m.vps.vps_id]?.decidedAction ?? m.suggested_action
      const retiring = isRetiringAction(action)
      if (retiring) afterCount -= 1
      const base = memberMonthlyBase(m)
      if (base != null) {
        hasAnyCost = true
        currentMonthly += base
        if (!retiring) afterMonthly += base
      } else {
        missingRateCount += 1
      }
    }
    return {
      currentMonthly: hasAnyCost ? currentMonthly : null,
      afterMonthly: hasAnyCost ? afterMonthly : null,
      currentCount: detail.members.length,
      afterCount,
      currency: detail.base_currency || 'CNY',
      missingRateCount,
    }
  }, [detail, recordDraft])

  const tradeoffMembers: TradeoffMemberInfo[] = useMemo(() => {
    if (!detail) return []
    return detail.members.map((m) => ({
      vpsID: m.vps.vps_id,
      displayName: m.vps.display_name || m.vps.vps_id,
      monthlyBase: memberMonthlyBase(m),
      currencyLabel: memberCostText(m),
      peakLoad: peakLoadByVPS?.get(m.vps.vps_id) ?? null,
      fallbackRole: m.suggested_role,
      fallbackAction: m.suggested_action,
      meta: [formatOptional(m.vps.provider_name), vpsLocationLabel(m.vps)].filter(Boolean).join(' · '),
    }))
  }, [detail, peakLoadByVPS])

  const footer = detail ? (
    groupDetailPanel === 'save' && recordDraft ? (
      <div className="ad-sheet-footer">
        <span className="ad-sheet-footer__summary hf-clip">
          {compactGroupJudgement(detail)}
        </span>
        <div className="ad-sheet-footer__btns">
          <Button variant="secondary" size="md" disabled={recordSaving} onClick={onCancelRecordSave}>
            取消
          </Button>
          <Button type="submit" form="ad-group-save-form" variant="primary" size="md" disabled={recordSaving}>
            {recordSaving ? '保存中…' : '保存决定'}
          </Button>
        </div>
      </div>
    ) : groupDetailPanel === 'vps' ? null : (
      <div className="ad-sheet-footer">
        <span className="ad-sheet-footer__summary hf-clip">
          {compactGroupJudgement(detail)}
        </span>
        <div className="ad-sheet-footer__btns">
          <Button
            variant="secondary"
            size="md"
            disabled={manualGroupCreating}
            onClick={() => onCreateManualGroupFromAuto(detail)}
          >
            {manualGroupCreating ? '创建中…' : '转为自定义组合'}
          </Button>
          <Button
            variant="primary"
            size="md"
            onClick={() => onStartRecordSave(detail)}
          >
            保存组合决定
          </Button>
        </div>
      </div>
    )
  ) : undefined

  return (
    <Modal
      open={open}
      onClose={onClose}
      title={detail?.title ?? '决策组详情'}
      ariaLabel="资产决策组详情"
      size="xl"
      contentClassName="hf-sheet ad-sheet"
      footer={footer}
    >
      {detailState.loading ? (
        <div className="ad-sheet-state" role="status">正在加载决策组详情…</div>
      ) : detailState.error ? (
        <div className="ad-sheet-state" role="alert">决策组详情不可用：{detailState.error}</div>
      ) : detail ? (
        <div className="ad-sheet-body">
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
            label="决策组详情分区"
            idBase="asset-group-detail"
            items={[
              { value: 'overview', label: '概览' },
              { value: 'members', label: '成员', count: detail.members.length },
              { value: 'save', label: '取舍与保存' },
              { value: 'raw', label: '完整明细' },
              ...(groupDetailPanel === 'vps' ? [{ value: 'vps' as const, label: '单台处理' }] : []),
            ]}
            value={groupDetailPanel}
            onChange={(value) => {
              if (value === 'save') {
                onStartRecordSave(detail)
                return
              }
              onSetGroupDetailPanel(value as GroupDetailPanel)
            }}
          />

          <TabPanel idBase="asset-group-detail" value={groupDetailPanel} className="ad-sheet-panel">
            {manualGroupError ? <Notice tone="critical">{manualGroupError}</Notice> : null}

            {groupDetailPanel === 'overview' ? (
              <div className="ad-overview-block">
                <div className="ad-overview-lead">
                  <strong>{compactGroupJudgement(detail)}</strong>
                  <span className="hf-dim">{detail.scope_label} · {detail.member_count} 台 VPS</span>
                </div>
                {detail.decision_recommendation?.summary ? (
                  <p className="ad-overview-sub">{detail.decision_recommendation.summary}</p>
                ) : null}
                {detail.comparison_insight?.summary ? (
                  <p className="ad-overview-sub">{detail.comparison_insight.summary}</p>
                ) : null}
                <div className="ad-overview-rows">
                  {detail.members.map((member) => {
                    const load = peakLoadByVPS?.get(member.vps.vps_id) ?? null
                    return (
                      <div key={member.vps.vps_id} className="ad-member-row">
                        <div className="ad-member-row__id">
                          <strong className="hf-clip">{member.vps.display_name || member.vps.vps_id}</strong>
                          <span className="hf-dim hf-clip">
                            {[formatOptional(member.vps.provider_name), vpsLocationLabel(member.vps)].filter(Boolean).join(' · ')}
                          </span>
                        </div>
                        <div className="ad-member-row__load">
                          <Meter value={load} max={100} tone={load != null && load >= 85 ? 'alert' : undefined} />
                          <span className="mono hf-dim">{load != null ? `${load.toFixed(0)}%` : '—'}</span>
                        </div>
                        <span className="mono ad-member-row__cost">{memberCostText(member)}</span>
                        <State tone={memberActionTone(member.suggested_action)}>
                          {ROLE_LABELS[member.suggested_role]} · {ACTION_LABELS[member.suggested_action]}
                        </State>
                        <div className="ad-member-row__act">
                          {member.suggested_action === 'open_archive_preview' ? (
                            <Link className="btn sm ghost" to={vpsWorkbenchPath(member.vps.vps_id, 'archive')}>
                              归档预览
                            </Link>
                          ) : (
                            <Button variant="ghost" size="sm" onClick={() => onSelectVPS(member.vps)}>
                              处理
                            </Button>
                          )}
                        </div>
                      </div>
                    )
                  })}
                </div>
              </div>
            ) : null}

            {groupDetailPanel === 'members' ? (
              <div className="ad-overview-rows">
                {detail.members.map((member) => {
                  const load = peakLoadByVPS?.get(member.vps.vps_id) ?? null
                  return (
                    <div key={member.vps.vps_id} className="ad-member-row">
                      <div className="ad-member-row__id">
                        <strong className="hf-clip">{member.vps.display_name || member.vps.vps_id}</strong>
                        <span className="hf-dim hf-clip">
                          {member.comparison_insight?.summary || member.decision_recommendation?.summary || vpsLocationLabel(member.vps)}
                        </span>
                      </div>
                      <div className="ad-member-row__load">
                        <Meter value={load} max={100} tone={load != null && load >= 85 ? 'alert' : undefined} />
                        <span className="mono hf-dim">{load != null ? `${load.toFixed(0)}%` : '—'}</span>
                      </div>
                      <span className="mono ad-member-row__cost">{memberCostText(member)}</span>
                      <State tone={memberActionTone(member.suggested_action)}>
                        {ACTION_LABELS[member.suggested_action]}
                      </State>
                      <div className="ad-member-row__act">
                        {member.suggested_action === 'open_archive_preview' ? (
                          <Link className="btn sm ghost" to={vpsWorkbenchPath(member.vps.vps_id, 'archive')}>
                            结束使用并归档
                          </Link>
                        ) : (
                          <Button variant="ghost" size="sm" onClick={() => onSelectVPS(member.vps)}>
                            处理
                          </Button>
                        )}
                      </div>
                    </div>
                  )
                })}
                <div className="ad-sheet-inline-foot">
                  <Button variant="ghost" size="sm" onClick={() => onSetGroupDetailPanel('raw')}>
                    查看完整明细表
                    <Icon name="arrowRight" size={13} />
                  </Button>
                </div>
              </div>
            ) : null}

            {groupDetailPanel === 'save' && recordDraft ? (
              <form id="ad-group-save-form" className="ad-save-form" onSubmit={onSubmitRecordSave}>
                {recordSaveError ? <Notice tone="critical">{recordSaveError}</Notice> : null}
                <div className="ad-save-fields">
                  <label className="input-field">
                    <span className="input-field__label">决定标题</span>
                    <input
                      className="input"
                      value={recordDraft.title}
                      onChange={(e) => onUpdateRecordDraft({ title: e.target.value })}
                    />
                  </label>
                  <label className="input-field">
                    <span className="input-field__label">状态</span>
                    <select
                      className="input"
                      value={recordDraft.status}
                      onChange={(e) => onUpdateRecordDraft({ status: e.target.value as AssetDecisionRecordStatus })}
                    >
                      {RECORD_STATUS_OPTIONS.map((opt) => (
                        <option key={opt.value} value={opt.value}>{opt.label}</option>
                      ))}
                    </select>
                  </label>
                  <label className="input-field is-wide">
                    <span className="input-field__label">组合结论 / 目标</span>
                    <textarea
                      className="input"
                      rows={2}
                      value={recordDraft.goal}
                      onChange={(e) => onUpdateRecordDraft({ goal: e.target.value })}
                    />
                  </label>
                </div>

                <SheetTradeoffMemberList
                  members={tradeoffMembers}
                  draft={recordDraft}
                  editingMemberID={recordDraftEditingMemberID}
                  onEditMember={onEditRecordDraftMember}
                  onUpdateMember={onUpdateRecordDraftMember}
                />
              </form>
            ) : null}

            {groupDetailPanel === 'raw' ? (
              <div className="ad-raw-table" role="region" aria-label="决策组成员对比" tabIndex={0}>
                <DataTable
                  columns={memberColumns}
                  rows={detail.members}
                  rowKey={(member) => member.vps.vps_id}
                />
              </div>
            ) : null}

            {groupDetailPanel === 'vps' && selectedVPS ? (
              <div className="ad-vps-inline">
                <AssetDecisionWorkPanel
                  surface="drawer"
                  selectedVPS={selectedVPS}
                  decisionDraft={decisionDraft}
                  submitting={decisionSubmitting}
                  error={decisionError}
                  notice={null}
                  onDraftChange={onUpdateDecisionDraft}
                  onSubmit={(event) => {
                    event.preventDefault()
                    onSubmitDecision()
                  }}
                  onCancel={onCloseDecisionDrawer}
                />
              </div>
            ) : null}
          </TabPanel>
        </div>
      ) : null}
    </Modal>
  )
}
