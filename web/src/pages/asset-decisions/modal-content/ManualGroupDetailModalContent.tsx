import { useMemo } from 'react'

import { ActionConfirmationModal } from '../../../components/ActionConfirmationModal'
import { Button, DataTable, Modal, TabPanel, Tabs, type DataTableColumn } from '../../../components/atoms'
import { formatMoney, formatOptional } from '../../../lib/format'
import type {
  AssetDecisionManualGroupDetail,
  AssetDecisionManualGroupMember,
  AssetDecisionRecordStatus,
  AssetDecisionSuggestedAction,
  AssetDecisionSuggestedRole,
  VPSAssetRecord,
} from '../../../lib/types'
import { vpsLocationLabel } from '../../assetPageUtils'
import {
  ACTION_LABELS,
  ACTION_OPTIONS,
  MANUAL_GROUP_SCENARIO_LABELS,
  MANUAL_GROUP_SCENARIO_OPTIONS,
  MANUAL_GROUP_STATUS_LABELS,
  RECORD_STATUS_OPTIONS,
  ROLE_LABELS,
  ROLE_OPTIONS,
} from '../constants'
import { compactDecisionText, compactVPSOptionLabel, memberActionTone } from '../formatters'
import { manualIntentMismatch } from '../renderHelpers'
import { isRetiringAction } from '../costModel'
import type {
  FormSubmitEvent,
  ManualDetailPanel,
  ManualDetailState,
  ManualGroupProgress,
  ManualMemberAddDraft,
  RecordDraft,
  RecordMemberDraft,
} from '../types'
import {
  BeforeAfterCostRuler,
  SheetTradeoffMemberList,
  type TradeoffMemberInfo,
} from '../components/DecisionSheetParts'
import { Meter, Notice, State } from '../../../ui'

type VpsCatalogState = { loading: boolean; error: string | null }

type ManualGroupDetailModalProps = {
  open: boolean
  manualDetailState: ManualDetailState
  manualDetailPanel: ManualDetailPanel
  manualGroupProgress: ManualGroupProgress | null
  manualGroupError: string | null
  manualGroupSaving: boolean
  templateSaving: boolean
  manualMemberSaving: Record<string, boolean>
  pendingManualMemberRemoval: AssetDecisionManualGroupMember | null
  manualMemberAddDraft: ManualMemberAddDraft
  manualMemberAddAdvanced: boolean
  vpsCatalogState: VpsCatalogState
  manualMemberCandidateRows: VPSAssetRecord[]
  recordDraft: RecordDraft | null
  recordDraftEditingMemberID: string | null
  recordSaving: boolean
  recordSaveError: string | null
  manualMemberColumns: DataTableColumn<AssetDecisionManualGroupMember>[]
  peakLoadByVPS?: ReadonlyMap<string, number | null>
  onClose: () => void
  onSelectManualDetailPanel: (panel: ManualDetailPanel) => void
  onStartManualRecordSave: (detail: AssetDecisionManualGroupDetail) => void
  onSubmitRecordSave: (event: FormSubmitEvent) => void
  onCancelRecordSave: () => void
  onSubmitManualGroupPatch: (event: FormSubmitEvent) => void
  onSaveManualGroupAsTemplate: (detail: AssetDecisionManualGroupDetail) => void
  onSubmitManualMemberAdd: (event: FormSubmitEvent) => void
  onRequestManualMemberRemoval: (member: AssetDecisionManualGroupMember) => void
  onCancelManualMemberRemoval: () => void
  onDeleteManualMember: (member: AssetDecisionManualGroupMember) => void
  onUpdateMemberAddDraft: (patch: Partial<ManualMemberAddDraft>) => void
  onSetManualMemberAddAdvancedVisible: (visible: boolean) => void
  onUpdateRecordDraft: (patch: Partial<Pick<RecordDraft, 'title' | 'goal' | 'status'>>) => void
  onUpdateRecordDraftMember: (vpsID: string, patch: Partial<RecordMemberDraft>) => void
  onEditRecordDraftMember: (vpsID: string | null) => void
}

function manualMemberBase(m: AssetDecisionManualGroupMember): number | null {
  const val = m.primary_subscription?.monthly_price_base
  return val != null && Number.isFinite(val) ? val : null
}

function manualMemberCost(m: AssetDecisionManualGroupMember): string {
  const sub = m.primary_subscription
  if (!sub) return '无订阅'
  if (sub.monthly_price_base != null && Number.isFinite(sub.monthly_price_base)) {
    return `${formatMoney(sub.monthly_price_base, sub.base_currency || 'CNY')}/月`
  }
  return `${formatMoney(sub.monthly_price, sub.currency)}/月`
}

function DecisionSummary({ text }: { text: string | null | undefined }) {
  if (!text) return null
  const short = compactDecisionText(text, '', 48)
  return short === text ? <span className="hf-dim">{text}</span> : (
    <details>
      <summary className="hf-dim">{short}</summary>
      <p>{text}</p>
    </details>
  )
}

export function ManualGroupDetailModal({
  open,
  manualDetailState,
  manualDetailPanel,
  manualGroupProgress,
  manualGroupError,
  manualGroupSaving,
  templateSaving,
  manualMemberSaving,
  pendingManualMemberRemoval,
  manualMemberAddDraft,
  manualMemberAddAdvanced,
  vpsCatalogState,
  manualMemberCandidateRows,
  recordDraft,
  recordDraftEditingMemberID,
  recordSaving,
  recordSaveError,
  manualMemberColumns,
  peakLoadByVPS,
  onClose,
  onSelectManualDetailPanel,
  onStartManualRecordSave,
  onSubmitRecordSave,
  onCancelRecordSave,
  onSubmitManualGroupPatch,
  onSaveManualGroupAsTemplate,
  onSubmitManualMemberAdd,
  onRequestManualMemberRemoval,
  onCancelManualMemberRemoval,
  onDeleteManualMember,
  onUpdateMemberAddDraft,
  onSetManualMemberAddAdvancedVisible,
  onUpdateRecordDraft,
  onUpdateRecordDraftMember,
  onEditRecordDraftMember,
}: ManualGroupDetailModalProps) {
  const detail = manualDetailState.detail

  const costStats = useMemo(() => {
    if (!detail) return null
    let currentMonthly = 0
    let afterMonthly = 0
    let hasAnyCost = false
    let missingRateCount = 0
    let afterCount = detail.members.length

    for (const m of detail.members) {
      const action = recordDraft?.sourceType === 'manual_group'
        ? (recordDraft.members[m.vps_id]?.decidedAction ?? m.intended_action)
        : m.intended_action
      const retiring = isRetiringAction(action)
      if (retiring) afterCount -= 1
      const base = manualMemberBase(m)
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
      vpsID: m.vps_id,
      displayName: m.current_fact_found ? (m.vps.display_name || m.vps_id) : m.vps_id,
      monthlyBase: manualMemberBase(m),
      currencyLabel: manualMemberCost(m),
      peakLoad: peakLoadByVPS?.get(m.vps_id) ?? null,
      fallbackRole: m.intended_role,
      fallbackAction: m.intended_action,
      meta: m.current_fact_found
        ? [formatOptional(m.vps.provider_name), vpsLocationLabel(m.vps)].filter(Boolean).join(' · ')
        : '当前事实缺失',
    }))
  }, [detail, peakLoadByVPS])

  const footer = detail ? (
    manualDetailPanel === 'save' && recordDraft && recordDraft.sourceType === 'manual_group' ? (
      <div className="ad-sheet-footer">
        <span className="ad-sheet-footer__summary hf-clip">
          {MANUAL_GROUP_SCENARIO_LABELS[detail.scenario]} · {detail.members.length} 台成员
        </span>
        <div className="ad-sheet-footer__btns">
          <Button variant="secondary" size="md" disabled={recordSaving} onClick={onCancelRecordSave}>
            取消
          </Button>
          <Button type="submit" form="ad-manual-save-form" variant="primary" size="md" disabled={recordSaving}>
            {recordSaving ? '保存中…' : '保存决定'}
          </Button>
        </div>
      </div>
    ) : manualDetailPanel === 'edit' ? (
      <div className="ad-sheet-footer">
        <span className="ad-sheet-footer__summary hf-clip">
          {MANUAL_GROUP_STATUS_LABELS[detail.status]} · {MANUAL_GROUP_SCENARIO_LABELS[detail.scenario]}
        </span>
        <div className="ad-sheet-footer__btns">
          <Button variant="secondary" size="md" disabled={templateSaving} onClick={() => onSaveManualGroupAsTemplate(detail)}>
            {templateSaving ? '保存中…' : '另存为模板'}
          </Button>
          <Button type="submit" form="asset-decision-manual-group-form" variant="primary" size="md" disabled={manualGroupSaving}>
            {manualGroupSaving ? '保存中…' : '保存组合'}
          </Button>
        </div>
      </div>
    ) : manualDetailPanel === 'add' ? (
      <div className="ad-sheet-footer">
        <span className="ad-sheet-footer__summary">候选 {manualMemberCandidateRows.length} 台 VPS</span>
        <div className="ad-sheet-footer__btns">
          <Button variant="secondary" size="md" onClick={() => onSelectManualDetailPanel('members')}>返回成员</Button>
          <Button
            type="submit"
            form="ad-manual-add-form"
            variant="primary"
            size="md"
            disabled={manualGroupSaving || vpsCatalogState.loading || !manualMemberAddDraft.vpsID}
          >
            {manualGroupSaving ? '加入中…' : '加入组合'}
          </Button>
        </div>
      </div>
    ) : (
      <div className="ad-sheet-footer">
        <span className="ad-sheet-footer__summary hf-clip">
          {detail.goal || `${MANUAL_GROUP_SCENARIO_LABELS[detail.scenario]} · ${detail.members.length} 台`}
        </span>
        <div className="ad-sheet-footer__btns">
          <Button variant="secondary" size="md" disabled={templateSaving} onClick={() => onSaveManualGroupAsTemplate(detail)}>
            {templateSaving ? '保存中…' : '另存为模板'}
          </Button>
          <Button variant="primary" size="md" onClick={() => onStartManualRecordSave(detail)}>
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
      title={detail?.title ?? '自定义组合详情'}
      ariaLabel="自定义资产组合详情"
      size="xl"
      contentClassName="hf-sheet ad-sheet"
      footer={footer}
    >
      {manualDetailState.loading ? (
        <div className="ad-sheet-state" role="status">正在加载自定义组合详情…</div>
      ) : manualDetailState.error ? (
        <div className="ad-sheet-state" role="alert">自定义组合详情不可用：{manualDetailState.error}</div>
      ) : detail && manualGroupProgress ? (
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
            label="自定义组合详情分区"
            idBase="asset-manual-group-detail"
            items={[
              { value: 'overview', label: '概览' },
              { value: 'members', label: '成员', count: detail.members.length },
              { value: 'save', label: '取舍与保存' },
              { value: 'edit', label: '编辑' },
              { value: 'add', label: '添加成员' },
              { value: 'raw', label: '完整明细' },
            ]}
            value={manualDetailPanel}
            onChange={(value) => {
              if (value === 'save') {
                onStartManualRecordSave(detail)
                return
              }
              onSelectManualDetailPanel(value as ManualDetailPanel)
            }}
          />

          <TabPanel idBase="asset-manual-group-detail" value={manualDetailPanel} className="ad-sheet-panel">
            {manualGroupError ? <Notice tone="critical">{manualGroupError}</Notice> : null}

            {manualDetailPanel === 'overview' ? (
              <div className="ad-overview-block">
                <div className="ad-overview-lead">
                  <strong>{detail.goal || '自定义资产组合'}</strong>
                  <span className="hf-dim">
                    {MANUAL_GROUP_SCENARIO_LABELS[detail.scenario]} · {MANUAL_GROUP_STATUS_LABELS[detail.status]} · 准备度 {manualGroupProgress.readinessLabel}（{manualGroupProgress.doneCount}/{manualGroupProgress.totalCount}）
                  </span>
                </div>
                {detail.note ? <p className="ad-overview-sub">{detail.note}</p> : null}
                <DecisionSummary text={detail.decision_recommendation?.summary} />
                <DecisionSummary text={detail.comparison_insight?.summary} />
                <div className="ad-overview-rows">
                  {detail.members.map((m) => {
                    const load = peakLoadByVPS?.get(m.vps_id) ?? null
                    return (
                      <div key={m.vps_id} className="ad-member-row">
                        <div className="ad-member-row__id">
                          <strong className="hf-clip">{m.current_fact_found ? (m.vps.display_name || m.vps_id) : m.vps_id}</strong>
                          <span className="hf-dim hf-clip">{m.reason || (m.current_fact_found ? vpsLocationLabel(m.vps) : '当前事实缺失')}</span>
                        </div>
                        <div className="ad-member-row__load">
                          <Meter value={load} max={100} tone={load != null && load >= 85 ? 'alert' : undefined} />
                          <span className="mono hf-dim">{load != null ? `${load.toFixed(0)}%` : '—'}</span>
                        </div>
                        <span className="mono ad-member-row__cost">{manualMemberCost(m)}</span>
                        <State tone={memberActionTone(m.intended_action)}>
                          {ROLE_LABELS[m.intended_role]} · {ACTION_LABELS[m.intended_action]}
                        </State>
                        <div className="ad-member-row__act">
                          <Button
                            variant="ghost"
                            size="sm"
                            disabled={Boolean(manualMemberSaving[m.vps_id])}
                            onClick={() => onRequestManualMemberRemoval(m)}
                          >
                            移除
                          </Button>
                        </div>
                      </div>
                    )
                  })}
                </div>
              </div>
            ) : null}

            {manualDetailPanel === 'members' ? (
              <div className="ad-overview-block">
                {detail.members.length === 0 ? <p role="status">暂无可取舍成员</p> : null}
                <div className="ad-overview-rows">
                  {detail.members.map((m) => {
                    const load = peakLoadByVPS?.get(m.vps_id) ?? null
                    const intentMismatch = m.comparison_insight
                      ? manualIntentMismatch(m.intended_action, m.intended_role, m.comparison_insight.lane)
                      : null
                    return (
                      <div key={m.vps_id} className="ad-member-row">
                        <div className="ad-member-row__id">
                          <strong className="hf-clip">{m.current_fact_found ? (m.vps.display_name || m.vps_id) : m.vps_id}</strong>
                          <span className="hf-dim hf-clip">{m.reason || m.note || (m.current_fact_found ? vpsLocationLabel(m.vps) : '当前事实缺失')}</span>
                          <DecisionSummary text={m.comparison_insight?.summary} />
                          <DecisionSummary text={m.decision_recommendation?.summary} />
                        </div>
                        <div className="ad-member-row__load">
                          <Meter value={load} max={100} tone={load != null && load >= 85 ? 'alert' : undefined} />
                          <span className="mono hf-dim">{load != null ? `${load.toFixed(0)}%` : '—'}</span>
                        </div>
                        <span className="mono ad-member-row__cost">{manualMemberCost(m)}</span>
                        <div>
                          <State tone={memberActionTone(m.intended_action)}>{ACTION_LABELS[m.intended_action]}</State>
                          {intentMismatch != null ? (
                            <State tone={intentMismatch ? 'alert' : 'ok'}>{intentMismatch ? '需复核意图' : '意图匹配'}</State>
                          ) : null}
                        </div>
                        <div className="ad-member-row__act">
                          <Button
                            variant="ghost"
                            size="sm"
                            disabled={Boolean(manualMemberSaving[m.vps_id])}
                            onClick={() => onRequestManualMemberRemoval(m)}
                          >
                            移除
                          </Button>
                        </div>
                      </div>
                    )
                  })}
                </div>
                <div className="ad-sheet-inline-foot">
                  <Button variant="secondary" size="sm" onClick={() => onSelectManualDetailPanel('add')}>
                    添加成员
                  </Button>
                </div>
              </div>
            ) : null}

            {manualDetailPanel === 'edit' ? (
              <form id="asset-decision-manual-group-form" className="ad-save-form" onSubmit={onSubmitManualGroupPatch}>
                <div className="ad-save-fields">
                  <label className="input-field">
                    <span className="input-field__label">标题</span>
                    <input className="input" name="title" defaultValue={detail.title} />
                  </label>
                  <label className="input-field">
                    <span className="input-field__label">场景</span>
                    <select className="input" name="scenario" defaultValue={detail.scenario}>
                      {MANUAL_GROUP_SCENARIO_OPTIONS.map((opt) => (
                        <option key={opt.value} value={opt.value}>{opt.label}</option>
                      ))}
                    </select>
                  </label>
                  <label className="input-field">
                    <span className="input-field__label">状态</span>
                    <select className="input" name="status" defaultValue={detail.status}>
                      <option value="active">进行中</option>
                      <option value="archived">已归档</option>
                    </select>
                  </label>
                  <label className="input-field is-wide">
                    <span className="input-field__label">组合目标</span>
                    <textarea className="input" name="goal" rows={2} defaultValue={detail.goal} />
                  </label>
                  <label className="input-field is-wide">
                    <span className="input-field__label">备注</span>
                    <textarea className="input" name="note" rows={2} defaultValue={detail.note} />
                  </label>
                </div>
              </form>
            ) : null}

            {manualDetailPanel === 'add' ? (
              <form id="ad-manual-add-form" className="ad-save-form" onSubmit={onSubmitManualMemberAdd}>
                {vpsCatalogState.error ? <Notice tone="critical">{vpsCatalogState.error}</Notice> : null}
                <div className="ad-save-fields">
                  <label className="input-field is-wide">
                    <span className="input-field__label">选择 VPS</span>
                    <select
                      className="input"
                      value={manualMemberAddDraft.vpsID}
                      onChange={(e) => onUpdateMemberAddDraft({ vpsID: e.target.value })}
                      disabled={vpsCatalogState.loading || Boolean(vpsCatalogState.error)}
                    >
                      <option value="">
                        {vpsCatalogState.loading ? '正在加载 VPS…' : manualMemberCandidateRows.length === 0 ? '暂无可加入 VPS' : '选择 VPS'}
                      </option>
                      {manualMemberCandidateRows.map((vps) => (
                        <option key={vps.vps_id} value={vps.vps_id}>{compactVPSOptionLabel(vps)}</option>
                      ))}
                    </select>
                  </label>
                  <label className="input-field">
                    <span className="input-field__label">拟定角色</span>
                    <select
                      className="input"
                      value={manualMemberAddDraft.intendedRole}
                      onChange={(e) => onUpdateMemberAddDraft({ intendedRole: e.target.value as AssetDecisionSuggestedRole })}
                    >
                      {ROLE_OPTIONS.map((opt) => <option key={opt.value} value={opt.value}>{opt.label}</option>)}
                    </select>
                  </label>
                  <label className="input-field">
                    <span className="input-field__label">拟定动作</span>
                    <select
                      className="input"
                      value={manualMemberAddDraft.intendedAction}
                      onChange={(e) => onUpdateMemberAddDraft({ intendedAction: e.target.value as AssetDecisionSuggestedAction })}
                    >
                      {ACTION_OPTIONS.map((opt) => <option key={opt.value} value={opt.value}>{opt.label}</option>)}
                    </select>
                  </label>
                </div>
                <div>
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    aria-expanded={manualMemberAddAdvanced}
                    onClick={() => onSetManualMemberAddAdvancedVisible(!manualMemberAddAdvanced)}
                  >
                    {manualMemberAddAdvanced ? '收起高级选项' : '高级选项（排序 / 理由 / 备注）'}
                  </Button>
                </div>
                {manualMemberAddAdvanced ? (
                  <div className="ad-save-fields">
                    <label className="input-field">
                      <span className="input-field__label">排序</span>
                      <input
                        className="input"
                        inputMode="numeric"
                        placeholder="自动"
                        value={manualMemberAddDraft.sortOrder}
                        onChange={(e) => onUpdateMemberAddDraft({ sortOrder: e.target.value })}
                      />
                    </label>
                    <label className="input-field">
                      <span className="input-field__label">加入理由</span>
                      <input
                        className="input"
                        placeholder="加入组合的原因"
                        value={manualMemberAddDraft.reason}
                        onChange={(e) => onUpdateMemberAddDraft({ reason: e.target.value })}
                      />
                    </label>
                    <label className="input-field is-wide">
                      <span className="input-field__label">备注</span>
                      <input
                        className="input"
                        placeholder="可选"
                        value={manualMemberAddDraft.note}
                        onChange={(e) => onUpdateMemberAddDraft({ note: e.target.value })}
                      />
                    </label>
                  </div>
                ) : null}
              </form>
            ) : null}

            {manualDetailPanel === 'save' && recordDraft && recordDraft.sourceType === 'manual_group' ? (
              <form id="ad-manual-save-form" className="ad-save-form" onSubmit={onSubmitRecordSave}>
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

            {manualDetailPanel === 'raw' ? (
              <div className="ad-raw-table" role="region" aria-label="自定义组合成员对比" tabIndex={0}>
                <DataTable
                  columns={manualMemberColumns}
                  rows={detail.members}
                  rowKey={(member) => member.vps_id}
                />
              </div>
            ) : null}
          </TabPanel>

          <ActionConfirmationModal
            open={pendingManualMemberRemoval != null}
            title="确认移除组合成员"
            current={pendingManualMemberRemoval
              ? `${pendingManualMemberRemoval.current_fact_found ? pendingManualMemberRemoval.vps.display_name : pendingManualMemberRemoval.vps_id} 在当前组合中`
              : '成员在当前组合中'}
            result="该 VPS 从自定义组合移除"
            impact="会删除这个组合里的成员意图、理由、备注和排序。"
            unchanged="不会修改 VPS、订阅、监控实例、Target 或已保存决策记录。"
            confirmLabel={pendingManualMemberRemoval && manualMemberSaving[pendingManualMemberRemoval.vps_id] ? '移除中…' : '确认移除'}
            disabled={Boolean(pendingManualMemberRemoval && manualMemberSaving[pendingManualMemberRemoval.vps_id])}
            onCancel={onCancelManualMemberRemoval}
            onConfirm={() => {
              if (pendingManualMemberRemoval) onDeleteManualMember(pendingManualMemberRemoval)
            }}
          />
        </div>
      ) : null}
    </Modal>
  )
}
