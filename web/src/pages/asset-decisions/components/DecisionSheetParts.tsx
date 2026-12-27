import { visualAttrs } from '../../../ui/visualAttrs'
import { useState } from 'react'

import { Button, SegmentedControl } from '../../../components/atoms'
import { formatMoney } from '../../../lib/format'
import type {
  AssetDecisionFollowupStatus,
  AssetDecisionRecordMember,
  AssetDecisionSuggestedAction,
  AssetDecisionSuggestedRole,
} from '../../../lib/types'
import {
  ACTION_OPTIONS,
  FOLLOWUP_STATUS_LABELS,
  ROLE_LABELS,
  ROLE_OPTIONS,
} from '../constants'
import type { RecordDraft, RecordFollowupDraft, RecordMemberDraft } from '../types'
import { cx, Icon, Meter, State, type Tone } from '../../../ui'

export type TradeoffMemberInfo = {
  vpsID: string
  displayName: string
  monthlyBase: number | null
  currencyLabel: string
  peakLoad: number | null
  fallbackRole: AssetDecisionSuggestedRole
  fallbackAction: AssetDecisionSuggestedAction
  meta?: string
}

/** 顶部“现在 → 执行后”对照尺：两条等高横条对比月费合计与台数变化。 */
export function BeforeAfterCostRuler({
  currentMonthly,
  afterMonthly,
  currentCount,
  afterCount,
  currency = 'CNY',
  missingRateCount = 0,
}: {
  currentMonthly: number | null
  afterMonthly: number | null
  currentCount: number
  afterCount: number
  currency?: string
  missingRateCount?: number
}) {
  const hasCost = currentMonthly != null && afterMonthly != null && Number.isFinite(currentMonthly) && Number.isFinite(afterMonthly)
  const maxVal = hasCost ? Math.max(currentMonthly!, afterMonthly!, 1) : 1
  const delta = hasCost ? afterMonthly! - currentMonthly! : null
  const deltaText = delta == null
    ? '费用待核对'
    : Math.abs(delta) < 0.01
      ? (missingRateCount > 0 ? '已知月费不变' : '月费不变')
      : `${delta < 0 ? '-' : '+'}${formatMoney(Math.abs(delta), currency)}/月`
  const saving = delta != null && delta < -0.01

  return (
    <section className="ad-ruler" aria-label="现在与执行后对照">
      <div className="ad-ruler__bars">
        <div className="ad-ruler__row">
          <span className="ad-ruler__label">现在</span>
          <div className="ad-ruler__track">
            <i className="ad-ruler__bar is-now" {...visualAttrs({ width: hasCost ? `${Math.max(currentMonthly! > 0 ? 4 : 0, (currentMonthly! / maxVal) * 100)}%` : '0%' })} />
          </div>
          <span className="ad-ruler__val mono">
            {hasCost ? `${formatMoney(currentMonthly!, currency)}/月` : '—'}
          </span>
        </div>
        <div className="ad-ruler__row">
          <span className="ad-ruler__label">执行后</span>
          <div className="ad-ruler__track">
            <i
              className={cx('ad-ruler__bar', saving ? 'is-saving' : 'is-after')}
              {...visualAttrs({ width: hasCost ? `${Math.max(afterMonthly! > 0 ? 4 : 0, (afterMonthly! / maxVal) * 100)}%` : '0%' })}
            />
          </div>
          <span className="ad-ruler__val mono">
            {hasCost ? `${formatMoney(afterMonthly!, currency)}/月` : '—'}
          </span>
        </div>
      </div>

      <div className="ad-ruler__delta">
        <strong className={cx('mono ad-ruler__diff', saving && 'is-saving')}>{deltaText}</strong>
        <span className="ad-ruler__count mono">
          {currentCount} 台 → {afterCount} 台
          {missingRateCount > 0 ? ` · ${missingRateCount} 台金额待核对，金额仅计已知部分` : ''}
        </span>
      </div>
    </section>
  )
}

type QuickActionChoice = 'keep' | 'cancel' | 'migrate' | 'review'

const QUICK_ACTION_ITEMS: ReadonlyArray<{ value: QuickActionChoice; label: string }> = [
  { value: 'keep', label: '保留' },
  { value: 'cancel', label: '结束' },
  { value: 'migrate', label: '迁移' },
  { value: 'review', label: '待定' },
]

function actionToQuickChoice(action: AssetDecisionSuggestedAction): QuickActionChoice {
  if (action === 'keep' || action === 'observe') return 'keep'
  if (action === 'cancel' || action === 'open_archive_preview') return 'cancel'
  if (action === 'migrate') return 'migrate'
  return 'review'
}

/** 成员取舍行：[名称 | 负载小条 | 月费 | 取舍 SegmentedControl 保留/结束/迁移/待定 | 理由输入展开] */
export function SheetTradeoffMemberList({
  members,
  draft,
  editingMemberID,
  onEditMember,
  onUpdateMember,
}: {
  members: readonly TradeoffMemberInfo[]
  draft: Readonly<RecordDraft>
  editingMemberID: string | null
  onEditMember: (vpsID: string | null) => void
  onUpdateMember: (vpsID: string, patch: Partial<RecordMemberDraft>) => void
}) {
  return (
    <div className="ad-tradeoff-list" aria-label="保存决定前的成员取舍">
      {members.map((m) => {
        const md = draft.members[m.vpsID]
        const role = md?.decidedRole ?? m.fallbackRole
        const action = md?.decidedAction ?? m.fallbackAction
        const reason = md?.reason ?? ''
        const quickChoice = actionToQuickChoice(action)
        const expanded = editingMemberID === m.vpsID

        return (
          <div key={m.vpsID} className={cx('ad-tradeoff-item', expanded && 'is-open')}>
            <div className="ad-tradeoff-row">
              <div className="ad-tradeoff-name">
                <strong className="hf-clip">{m.displayName}</strong>
                {m.meta ? <span className="hf-dim hf-clip">{m.meta}</span> : null}
              </div>

              <div className="ad-tradeoff-load" title={m.peakLoad != null ? `分桶均值最高负载 ${m.peakLoad.toFixed(1)}%` : '无负载数据'}>
                <Meter
                  value={m.peakLoad}
                  max={100}
                  tone={m.peakLoad != null && m.peakLoad >= 85 ? 'alert' : undefined}
                />
                <span className="mono hf-dim">{m.peakLoad != null ? `${m.peakLoad.toFixed(0)}%` : '—'}</span>
              </div>

              <span className="ad-tradeoff-cost mono">{m.currencyLabel}</span>

              <div className="ad-tradeoff-seg">
                <SegmentedControl<QuickActionChoice>
                  label={`${m.displayName} 取舍`}
                  items={QUICK_ACTION_ITEMS}
                  value={quickChoice}
                  onChange={(next) => {
                    const nextAction: AssetDecisionSuggestedAction =
                      next === 'keep' ? 'keep' : next === 'cancel' ? 'cancel' : next === 'migrate' ? 'migrate' : 'review'
                    const nextRole: AssetDecisionSuggestedRole =
                      next === 'cancel' ? 'retire_candidate' : next === 'keep' ? (role === 'retire_candidate' ? 'primary_candidate' : role) : role
                    onUpdateMember(m.vpsID, { decidedAction: nextAction, decidedRole: nextRole })
                  }}
                />
              </div>

              <Button
                type="button"
                variant="ghost"
                size="sm"
                aria-expanded={expanded}
                aria-label={`编辑 ${m.displayName} 理由与细项`}
                onClick={() => onEditMember(expanded ? null : m.vpsID)}
              >
                {reason.trim() ? '已填理由' : '理由'}
                <Icon name={expanded ? 'up' : 'down'} size={12} />
              </Button>
            </div>

            {expanded ? (
              <div className="ad-tradeoff-expand">
                <label className="input-field">
                  <span className="input-field__label">角色（当前 {ROLE_LABELS[role]}）</span>
                  <select
                    className="input"
                    aria-label="角色"
                    value={role}
                    onChange={(e) => onUpdateMember(m.vpsID, { decidedRole: e.target.value as AssetDecisionSuggestedRole })}
                  >
                    {ROLE_OPTIONS.map((opt) => (
                      <option key={opt.value} value={opt.value}>{opt.label}</option>
                    ))}
                  </select>
                </label>
                <label className="input-field">
                  <span className="input-field__label">详细动作</span>
                  <select
                    className="input"
                    aria-label="动作"
                    value={action}
                    onChange={(e) => onUpdateMember(m.vpsID, { decidedAction: e.target.value as AssetDecisionSuggestedAction })}
                  >
                    {ACTION_OPTIONS.map((opt) => (
                      <option key={opt.value} value={opt.value}>{opt.label}</option>
                    ))}
                  </select>
                </label>
                <label className="input-field ad-tradeoff-expand__reason">
                  <span className="input-field__label">取舍理由</span>
                  <input
                    className="input"
                    aria-label="理由"
                    placeholder="记录保留、迁移或结束原因…"
                    value={reason}
                    onChange={(e) => onUpdateMember(m.vpsID, { reason: e.target.value })}
                  />
                </label>
              </div>
            ) : null}
          </div>
        )
      })}
    </div>
  )
}

const PROGRESS_STEPS: ReadonlyArray<{ value: AssetDecisionFollowupStatus; label: string }> = [
  { value: 'todo', label: '未开始' },
  { value: 'in_progress', label: '进行' },
  { value: 'blocked', label: '受阻' },
  { value: 'done', label: '完成' },
]

function readbackTone(status?: string): Tone {
  if (status === 'drift' || status === 'blocked') return 'critical'
  if (status === 'needs_evidence') return 'alert'
  if (status === 'aligned') return 'ok'
  if (status === 'open') return 'notice'
  return 'idle'
}

/** 执行跟进行：每个成员一行进度格（未开始/进行/受阻/完成）+ 备注，保存在行内。 */
export function SheetInlineFollowupList({
  members,
  drafts,
  saving,
  onUpdateDraft,
  onSave,
}: {
  members: readonly AssetDecisionRecordMember[]
  drafts: Readonly<Record<string, RecordFollowupDraft>>
  saving: Readonly<Record<string, boolean>>
  onUpdateDraft: (vpsID: string, patch: Partial<RecordFollowupDraft>) => void
  onSave: (member: AssetDecisionRecordMember, nextStatus?: AssetDecisionFollowupStatus) => void
}) {
  const [expandedSkipped, setExpandedSkipped] = useState<Record<string, boolean>>({})

  if (members.length === 0) {
    return <p className="hf-dim">暂无成员跟进记录。</p>
  }

  return (
    <div className="ad-followups" aria-label="成员执行跟进">
      {members.map((member) => {
        const draft = drafts[member.vps_id] ?? {
          status: member.followup_status,
          note: member.followup_note,
        }
        const isSaving = Boolean(saving[member.vps_id])
        const dirty = draft.status !== member.followup_status || draft.note !== member.followup_note
        const rb = member.execution_readback

        return (
          <form
            key={member.vps_id}
            className="ad-followup-row"
            onSubmit={(e) => {
              e.preventDefault()
              onSave(member)
            }}
          >
            <div className="ad-followup-id">
              <strong className="hf-clip">{member.display_name || member.vps_id}</strong>
              {rb?.status ? (
                <State tone={readbackTone(rb.status)} mark="dot">
                  {rb.summary || FOLLOWUP_STATUS_LABELS[member.followup_status]}
                </State>
              ) : null}
            </div>

            <div className="ad-followup-steps" role="group" aria-label={`${member.display_name || member.vps_id} 进度`}>
              {PROGRESS_STEPS.map((step) => {
                const active = draft.status === step.value
                return (
                  <button
                    key={step.value}
                    type="button"
                    className={cx('ad-step-cell', active && 'is-active', step.value === 'blocked' && active && 'is-blocked')}
                    aria-pressed={active}
                    disabled={isSaving}
                    onClick={() => onUpdateDraft(member.vps_id, { status: step.value })}
                  >
                    {step.label}
                  </button>
                )
              })}
              {draft.status === 'skipped' || expandedSkipped[member.vps_id] ? (
                <button
                  type="button"
                  className={cx('ad-step-cell', draft.status === 'skipped' && 'is-active')}
                  aria-pressed={draft.status === 'skipped'}
                  disabled={isSaving}
                  onClick={() => onUpdateDraft(member.vps_id, { status: 'skipped' })}
                >
                  跳过
                </button>
              ) : (
                <button
                  type="button"
                  className="ad-step-more"
                  title="标记为跳过"
                  onClick={() => {
                    setExpandedSkipped((p) => ({ ...p, [member.vps_id]: true }))
                    onUpdateDraft(member.vps_id, { status: 'skipped' })
                  }}
                >
                  跳过
                </button>
              )}
            </div>

            <input
              className="input ad-followup-note"
              aria-label={`${member.display_name || member.vps_id} 跟进备注`}
              placeholder="备注 / 阻塞原因…"
              value={draft.note}
              disabled={isSaving}
              onChange={(e) => onUpdateDraft(member.vps_id, { note: e.target.value })}
            />

            <Button
              type="submit"
              variant={dirty ? 'primary' : 'ghost'}
              size="sm"
              disabled={isSaving || !dirty}
            >
              {isSaving ? '保存…' : '保存'}
            </Button>
          </form>
        )
      })}
    </div>
  )
}
