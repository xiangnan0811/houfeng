import { ActionConfirmationModal } from '../../../components/ActionConfirmationModal'
import { Button, Modal, TabPanel, Tabs } from '../../../components/atoms'
import type { AssetDecisionScenarioTemplateStatus } from '../../../lib/types'
import {
  ACTION_LABELS,
  MANUAL_GROUP_SCENARIO_LABELS,
  RENEWAL_WINDOWS,
  ROLE_LABELS,
  SCENARIO_TEMPLATE_STATUS_LABELS,
} from '../constants'
import { parseRenewalWindow } from '../utils'
import type {
  FormSubmitEvent,
  TemplateDetailPanel,
  TemplateDetailState,
  TemplateManualGroupDraft,
} from '../types'
import { Facts, Notice, State } from '../../../ui'

type TemplateDetailModalProps = {
  open: boolean
  templateDetailState: TemplateDetailState
  templateDetailPanel: TemplateDetailPanel
  templateError: string | null
  templateSaving: boolean
  pendingTemplateStatus: AssetDecisionScenarioTemplateStatus | null
  templateManualDraft: TemplateManualGroupDraft
  onClose: () => void
  onSetTemplateDetailPanel: (panel: TemplateDetailPanel) => void
  onRequestTemplateStatusUpdate: (status: AssetDecisionScenarioTemplateStatus) => void
  onCancelTemplateStatusUpdate: () => void
  onUpdateTemplateStatus: (status: AssetDecisionScenarioTemplateStatus) => void
  onSubmitTemplateManualGroup: (event: FormSubmitEvent) => void
  onUpdateTemplateManualDraft: (patch: Partial<TemplateManualGroupDraft>) => void
}

export function TemplateDetailModal({
  open,
  templateDetailState,
  templateDetailPanel,
  templateError,
  templateSaving,
  pendingTemplateStatus,
  templateManualDraft,
  onClose,
  onSetTemplateDetailPanel,
  onRequestTemplateStatusUpdate,
  onCancelTemplateStatusUpdate,
  onUpdateTemplateStatus,
  onSubmitTemplateManualGroup,
  onUpdateTemplateManualDraft,
}: TemplateDetailModalProps) {
  const detail = templateDetailState.detail

  const footer = detail ? (
    templateDetailPanel === 'create' ? (
      <div className="ad-sheet-footer">
        <span className="ad-sheet-footer__summary">
          {MANUAL_GROUP_SCENARIO_LABELS[detail.scenario]} · 蓝图 {detail.member_count} 台
        </span>
        <div className="ad-sheet-footer__btns">
          <Button variant="secondary" size="md" onClick={() => onSetTemplateDetailPanel('overview')}>
            返回概览
          </Button>
          <Button
            type="submit"
            form="ad-template-create-form"
            variant="primary"
            size="md"
            disabled={templateSaving || detail.status !== 'active'}
          >
            {templateSaving ? '创建中…' : '创建组合'}
          </Button>
        </div>
      </div>
    ) : (
      <div className="ad-sheet-footer">
        <span className="ad-sheet-footer__summary hf-clip">
          {detail.goal || MANUAL_GROUP_SCENARIO_LABELS[detail.scenario]}
        </span>
        <div className="ad-sheet-footer__btns">
          {!detail.builtin ? (
            <Button
              variant="secondary"
              size="md"
              disabled={templateSaving}
              onClick={() => onRequestTemplateStatusUpdate(detail.status === 'active' ? 'archived' : 'active')}
            >
              {detail.status === 'active' ? '归档模板' : '重新启用'}
            </Button>
          ) : null}
          <Button
            variant="primary"
            size="md"
            disabled={detail.status !== 'active'}
            onClick={() => onSetTemplateDetailPanel('create')}
          >
            从模板创建组合
          </Button>
        </div>
      </div>
    )
  ) : undefined

  return (
    <Modal
      open={open}
      onClose={onClose}
      title={detail?.title ?? '场景模板'}
      ariaLabel="资产决策场景模板详情"
      size="xl"
      contentClassName="hf-sheet ad-sheet"
      footer={footer}
    >
      {templateDetailState.loading ? (
        <div className="ad-sheet-state" role="status">正在加载场景模板…</div>
      ) : templateDetailState.error ? (
        <div className="ad-sheet-state" role="alert">场景模板不可用：{templateDetailState.error}</div>
      ) : detail ? (
        <div className="ad-sheet-body">
          {templateError ? <Notice tone="critical">{templateError}</Notice> : null}

          <Tabs
            label="场景模板详情分区"
            idBase="asset-template-detail"
            items={[
              { value: 'overview', label: '概览' },
              { value: 'create', label: '创建组合' },
              { value: 'members', label: '成员蓝图', count: detail.member_count },
              ...(!detail.builtin ? [{ value: 'status' as const, label: '状态' }] : []),
            ]}
            value={templateDetailPanel}
            onChange={(value) => onSetTemplateDetailPanel(value as TemplateDetailPanel)}
          />

          <TabPanel idBase="asset-template-detail" value={templateDetailPanel} className="ad-sheet-panel">
            {templateDetailPanel === 'overview' ? (
              <div className="ad-overview-block">
                <div className="ad-overview-lead">
                  <strong>{detail.goal || '创建组合后细化'}</strong>
                  <State tone={detail.status === 'active' ? 'ok' : 'idle'}>
                    {SCENARIO_TEMPLATE_STATUS_LABELS[detail.status]}
                  </State>
                </div>
                {detail.note ? <p className="ad-overview-sub">{detail.note}</p> : null}
                <Facts
                  columns={3}
                  items={[
                    { label: '场景类型', value: MANUAL_GROUP_SCENARIO_LABELS[detail.scenario] },
                    { label: '来源', value: detail.builtin ? '系统内置' : '自定义模板' },
                    { label: '固定成员蓝图', value: `${detail.member_count} 台` },
                  ]}
                />
              </div>
            ) : null}

            {templateDetailPanel === 'create' ? (
              <form id="ad-template-create-form" className="ad-save-form" onSubmit={onSubmitTemplateManualGroup}>
                <div className="ad-save-fields">
                  <label className="input-field">
                    <span className="input-field__label">新组合标题</span>
                    <input
                      className="input"
                      value={templateManualDraft.title}
                      onChange={(e) => onUpdateTemplateManualDraft({ title: e.target.value })}
                    />
                  </label>
                  <label className="input-field">
                    <span className="input-field__label">续费窗口</span>
                    <select
                      className="input"
                      value={String(templateManualDraft.renewWithinDays)}
                      onChange={(e) => onUpdateTemplateManualDraft({ renewWithinDays: parseRenewalWindow(e.target.value) })}
                    >
                      {RENEWAL_WINDOWS.map((v) => <option key={v} value={v}>未来 {v} 天</option>)}
                    </select>
                  </label>
                  <label className="input-field is-wide">
                    <span className="input-field__label">组合目标</span>
                    <textarea
                      className="input"
                      rows={2}
                      value={templateManualDraft.goal}
                      onChange={(e) => onUpdateTemplateManualDraft({ goal: e.target.value })}
                    />
                  </label>
                  <label className="input-field is-wide">
                    <span className="input-field__label">备注</span>
                    <textarea
                      className="input"
                      rows={2}
                      value={templateManualDraft.note}
                      onChange={(e) => onUpdateTemplateManualDraft({ note: e.target.value })}
                    />
                  </label>
                </div>
              </form>
            ) : null}

            {templateDetailPanel === 'members' ? (
              detail.members.length === 0 ? (
                <p className="hf-dim">该模板未固定成员，创建自定义组合后可按需加入 VPS。</p>
              ) : (
                <div className="ad-overview-rows">
                  {detail.members.map((m, idx) => (
                    <div key={m.member_id || `${m.vps_id}-${m.sort_order}`} className="ad-member-row ad-member-row--rec">
                      <div className="ad-member-row__id">
                        <strong>{m.vps_id ? `成员 ${idx + 1} (${m.vps_id})` : '待补成员'}</strong>
                        <span className="hf-dim">{m.reason || m.note || '沿用模板意图'}</span>
                      </div>
                      <State tone="idle">
                        {ROLE_LABELS[m.intended_role ?? 'observe_candidate']} · {ACTION_LABELS[m.intended_action ?? 'review']}
                      </State>
                    </div>
                  ))}
                </div>
              )
            ) : null}

            {templateDetailPanel === 'status' && !detail.builtin ? (
              <div className="ad-overview-block">
                <Facts
                  columns={2}
                  items={[
                    { label: '当前状态', value: <State tone={detail.status === 'active' ? 'ok' : 'idle'}>{SCENARIO_TEMPLATE_STATUS_LABELS[detail.status]}</State> },
                    { label: '可操作', value: detail.status === 'active' ? '可归档（归档后不再用于新建组合）' : '可重新启用' },
                  ]}
                />
                <div>
                  <Button
                    variant="secondary"
                    size="sm"
                    disabled={templateSaving}
                    onClick={() => onRequestTemplateStatusUpdate(detail.status === 'active' ? 'archived' : 'active')}
                  >
                    {templateSaving ? '更新中…' : detail.status === 'active' ? '归档模板' : '重新启用'}
                  </Button>
                </div>
              </div>
            ) : null}
          </TabPanel>

          <ActionConfirmationModal
            open={pendingTemplateStatus != null}
            title={pendingTemplateStatus === 'archived' ? '确认归档模板' : '确认重新启用模板'}
            current={`模板状态为 ${SCENARIO_TEMPLATE_STATUS_LABELS[detail.status]}`}
            result={pendingTemplateStatus ? `模板状态变为 ${SCENARIO_TEMPLATE_STATUS_LABELS[pendingTemplateStatus]}` : '模板状态保持不变'}
            impact={pendingTemplateStatus === 'archived'
              ? '归档后不能直接从该模板创建新组合。'
              : '重新启用后可继续从该模板创建自定义组合。'}
            unchanged="不会修改已经创建的自定义组合、决策记录或任何 VPS 资产事实。"
            confirmLabel={templateSaving ? '更新中…' : pendingTemplateStatus === 'archived' ? '确认归档模板' : '确认重新启用'}
            disabled={templateSaving}
            onCancel={onCancelTemplateStatusUpdate}
            onConfirm={() => {
              if (pendingTemplateStatus) onUpdateTemplateStatus(pendingTemplateStatus)
            }}
          />
        </div>
      ) : null}
    </Modal>
  )
}
