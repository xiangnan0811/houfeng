import type { FormEvent } from 'react'
import { Icon, Notice, type IconName, type Tone } from '../../ui'

import { Button } from '../../components/atoms'
import type { ApiFieldError } from '../../lib/apiRequest'
import { VPS_RENEWAL_DECISION_LABELS, type VPSAssetDetail, type VPSRenewalDecision } from '../../lib/types'
import type { DecisionDraftState } from './types'
import { RENEWAL_DECISION_OPTIONS } from './vpsDetailOptions'
import './VPSDialogs.css'

type VPSRenewalDecisionFormProps = {
  formId: string
  detail: VPSAssetDetail
  draft: DecisionDraftState
  submitting: boolean
  fieldErrors?: ApiFieldError[]
  onDraftChange: (draft: DecisionDraftState) => void
  onFeedbackClear: () => void
  onEditFacts?: () => void
  onSubmit: (event: FormEvent<HTMLFormElement>) => void
}

const LOOK: Record<VPSRenewalDecision, { icon: IconName; tone: Tone }> = {
  unreviewed: { icon: 'clock', tone: 'notice' },
  keep: { icon: 'ok', tone: 'ok' },
  cancel: { icon: 'unlink', tone: 'critical' },
}

export function VPSRenewalDecisionForm({ formId, detail, draft, submitting, fieldErrors = [], onDraftChange, onFeedbackClear, onEditFacts, onSubmit }: VPSRenewalDecisionFormProps) {
  const error = fieldErrors.find((item) => item.field === 'renewal_decision')?.message
  const verified = ['disabled', 'never_enabled', 'unsupported'].includes(detail.auto_renew_check ?? 'unchecked')
  const update = (patch: Partial<DecisionDraftState>) => { onDraftChange({ ...draft, ...patch }); onFeedbackClear() }

  return (
    <form id={formId} className="as-form" onSubmit={onSubmit}>
      <fieldset className="as-choice" disabled={submitting} aria-describedby={error ? `${formId}-error` : undefined}>
        <legend>{detail.display_name} 的续费决策</legend>
        <div role="radiogroup" aria-label="续费决策">
          {RENEWAL_DECISION_OPTIONS.map(([value, label]) => (
            <label key={value} data-tone={LOOK[value].tone}>
              <input type="radio" name="renewal-decision" value={value} aria-label={label} checked={draft.renewalDecision === value} onChange={() => update({ renewalDecision: value })} />
              <Icon name={LOOK[value].icon} size={20} />
              <strong>{label}</strong>
              <small>{value === detail.renewal_decision ? '当前' : draft.renewalDecision === value ? `由「${VPS_RENEWAL_DECISION_LABELS[detail.renewal_decision]}」改为此项` : '\u00a0'}</small>
            </label>
          ))}
        </div>
      </fieldset>
      {error ? <p id={`${formId}-error`} className="input-field__error" role="alert">{error}</p> : null}
      {draft.renewalDecision === 'cancel' ? (
        <Notice tone={verified ? 'ok' : 'alert'} action={onEditFacts ? <Button type="button" variant="ghost" size="sm" disabled={submitting} onClick={onEditFacts}>核对自动续费</Button> : undefined}>
          {verified ? '已核对服务商不会自动续费。' : '保存后不会替你关闭服务商的自动续费，核对完成前会保留提醒。'}
        </Notice>
      ) : null}
      <label className="input-field">
        <span className="input-field__label">决策理由</span>
        <textarea className="input" aria-label="决策理由" value={draft.reason} disabled={submitting} rows={3} placeholder="例如：价格上涨，迁移到首尔监控实例" onChange={(event) => update({ reason: event.target.value })} />
      </label>
      <label className="input-field as-form__half">
        <span className="input-field__label">复核日期</span>
        <input className="input" type="date" value={draft.reviewAt ?? ''} disabled={submitting} onChange={(event) => update({ reviewAt: event.target.value })} />
      </label>
    </form>
  )
}
