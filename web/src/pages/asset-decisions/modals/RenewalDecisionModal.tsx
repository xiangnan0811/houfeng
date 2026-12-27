import type { FormEvent } from 'react'

import { Button, Modal, SegmentedControl } from '../../../components/atoms'
import {
  VPS_RENEWAL_DECISION_LABELS,
  type VPSAssetRecord,
  type VPSRenewalDecision,
} from '../../../lib/types'
import { renewalLabel } from '../../assetPageUtils'
import { Notice, State, toneOf } from '../../../ui'

export type AssetDecisionDraft = {
  renewalDecision: VPSRenewalDecision
  reason: string
}

type RenewalDecisionModalProps = {
  open: boolean
  selectedVPS: VPSAssetRecord | null
  decisionDraft: AssetDecisionDraft
  submitting: boolean
  error: string | null
  onUpdateDraft: (draft: AssetDecisionDraft) => void
  onSubmitDecision: () => void
  onClose: () => void
}

const RENEWAL_ITEMS: ReadonlyArray<{ value: VPSRenewalDecision; label: string }> = (
  Object.entries(VPS_RENEWAL_DECISION_LABELS) as Array<[VPSRenewalDecision, string]>
).map(([value, label]) => ({ value, label }))

export function RenewalDecisionModal({
  open,
  selectedVPS,
  decisionDraft,
  submitting,
  error,
  onUpdateDraft,
  onSubmitDecision,
  onClose,
}: RenewalDecisionModalProps) {
  function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    onSubmitDecision()
  }

  const currentLabel = selectedVPS ? renewalLabel(selectedVPS.renewal_decision) : ''

  return (
    <Modal
      open={open}
      onClose={onClose}
      title={selectedVPS ? `处理 ${selectedVPS.display_name}` : '处理续费决策'}
      ariaLabel="续费决策处理"
      contentClassName="hf-sheet"
      size="md"
      footer={
        selectedVPS ? (
          <>
            <Button type="button" variant="secondary" disabled={submitting} onClick={onClose}>
              取消
            </Button>
            <Button type="submit" form="ad-renewal-decision-form" variant="primary" disabled={submitting}>
              {submitting ? '保存中…' : '保存续费决策'}
            </Button>
          </>
        ) : undefined
      }
    >
      {selectedVPS ? (
        <form id="ad-renewal-decision-form" className="ad-renewal-form" onSubmit={handleSubmit}>
          <div className="ad-renewal-head">
            <div>
              <strong>{selectedVPS.display_name}</strong>
              <span className="hf-dim">
                {' · '}{selectedVPS.provider_name || '服务商未记录'}
                {selectedVPS.city ? ` · ${selectedVPS.city}` : ''}
              </span>
            </div>
            <State tone={selectedVPS.renewal_decision === 'cancel' ? 'critical' : selectedVPS.renewal_decision === 'unreviewed' ? 'alert' : toneOf(currentLabel)}>
              当前：{currentLabel}
            </State>
          </div>

          <div className="input-field">
            <span className="input-field__label">续费决策</span>
            <SegmentedControl<VPSRenewalDecision>
              label="续费决策"
              items={RENEWAL_ITEMS}
              value={decisionDraft.renewalDecision}
              onChange={(next) => onUpdateDraft({ ...decisionDraft, renewalDecision: next })}
            />
          </div>

          <label className="input-field">
            <span className="input-field__label">决策理由</span>
            <textarea
              className="input"
              rows={4}
              placeholder="记录保留、取消或待复核依据…"
              value={decisionDraft.reason}
              disabled={submitting}
              onChange={(event) => onUpdateDraft({ ...decisionDraft, reason: event.target.value })}
            />
          </label>

          {decisionDraft.renewalDecision === 'cancel' ? (
            <Notice tone="alert">
              标记为不续费后，请同步核对服务商后台的自动续费开关，避免继续扣费。
            </Notice>
          ) : null}

          {error ? <Notice tone="critical">{error}</Notice> : null}
        </form>
      ) : (
        <p className="hf-dim">请先选择一台 VPS。</p>
      )}
    </Modal>
  )
}
