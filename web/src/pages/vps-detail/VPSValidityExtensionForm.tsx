import { type FormEvent } from 'react'

import { Input, Select } from '../../components/atoms'
import {
  COMMON_CURRENCY_OPTIONS,
  CUSTOM_OPTION_VALUE,
  VALIDITY_EXTENSION_SOURCE_OPTIONS,
} from '../../lib/assetOptions'
import { Icon } from '../../ui'
import { formatDate, formatMoney } from '../../lib/format'
import type { SubscriptionRecord, VPSAssetDetail } from '../../lib/types'
import type { ValidityExtensionDraftState } from './types'
import { VPSFormSection } from './VPSDetailDialog'

function localToday(): string {
  const today = new Date()
  return `${today.getFullYear()}-${String(today.getMonth() + 1).padStart(2, '0')}-${String(today.getDate()).padStart(2, '0')}`
}
const shift = (date: string, days: number) => new Date(Date.parse(`${date}T00:00:00Z`) + days * 86400000).toISOString().slice(0, 10)

type VPSValidityExtensionFormProps = {
  formId: string
  detail: VPSAssetDetail
  activeSubscription: SubscriptionRecord | null
  draft: ValidityExtensionDraftState
  submitting: boolean
  onDraftChange: (draft: ValidityExtensionDraftState) => void
  onFeedbackClear: () => void
  onSubmit: (event: FormEvent<HTMLFormElement>) => void
}

export function VPSValidityExtensionForm({
  formId,
  detail,
  activeSubscription,
  draft,
  submitting,
  onDraftChange,
  onFeedbackClear,
  onSubmit,
}: VPSValidityExtensionFormProps) {
  function update<K extends keyof ValidityExtensionDraftState>(key: K, value: ValidityExtensionDraftState[K]) {
    onDraftChange({ ...draft, [key]: value })
    onFeedbackClear()
  }

  const current = detail.validity_mode === 'fixed' ? detail.expires_at?.slice(0, 10) : undefined
  const base = current ?? localToday()
  const added = current && draft.extendTo ? Math.round((Date.parse(draft.extendTo) - Date.parse(current)) / 86400000) : null

  return (
    <form id={formId} className="as-form" onSubmit={onSubmit} aria-busy={submitting}>
      <div className="as-shift">
        <div><small>当前有效期</small><strong>{detail.validity_mode === 'unlimited' ? '无固定期限' : detail.validity_mode === 'fixed' ? formatDate(detail.expires_at?.slice(0, 10)) : '未知'}</strong></div>
        <Icon name="arrowRight" size={18} />
        <div className={draft.extendTo ? 'is-set' : undefined}><small>延长至</small><strong>{draft.extendTo || '未选择'}</strong></div>
        {added !== null ? <em>{added > 0 ? `+${added} 天` : '不晚于当前到期日'}</em> : null}
        <p>
          {activeSubscription ? `账单 ${formatMoney(activeSubscription.price, activeSubscription.currency)}，续费日 ${formatDate(activeSubscription.renew_at?.slice(0, 10))}。` : '未记录生效中的订阅，仍可单独更新。'}
          {activeSubscription?.renew_at && draft.extendTo && activeSubscription.renew_at.slice(0, 10) !== draft.extendTo ? '两个日期不同，请分别核对。' : null}
        </p>
      </div>

      <VPSFormSection title="期限">
        <Input
          label="延长至日期"
          type="date"
          value={draft.extendTo}
          disabled={submitting}
          onChange={(event) => update('extendTo', event.target.value)}
          required
        />
        <div className="as-quick" role="group" aria-label="快速延长">
          {[7, 30, 90, 365].map((days) => <button key={days} type="button" disabled={submitting} onClick={() => update('extendTo', shift(base, days))}>+{days} 天</button>)}
        </div>
        <Select label="来源类型" value={draft.sourceType} disabled={submitting} onChange={(event) => update('sourceType', event.target.value)}>
          {VALIDITY_EXTENSION_SOURCE_OPTIONS.map((option) => (
            <option key={option.value} value={option.value}>{option.label}</option>
          ))}
          <option value={CUSTOM_OPTION_VALUE}>自定义来源</option>
        </Select>
        {draft.sourceType === CUSTOM_OPTION_VALUE ? (
          <Input
            label="自定义来源"
            disabled={submitting}
            value={draft.customSourceType}
            onChange={(event) => update('customSourceType', event.target.value)}
          />
        ) : null}
        <div className="is-wide"><Input
          label="延长原因"
          disabled={submitting}
          value={draft.reason}
          onChange={(event) => update('reason', event.target.value)}
          placeholder="例如：机房故障补偿 7 天"
          required
        /></div>
      </VPSFormSection>
      <VPSFormSection title="费用">
        <Input
          label="延长费用"
          disabled={submitting}
          type="number"
          min="0"
          step="0.01"
          value={draft.fee}
          onChange={(event) => update('fee', event.target.value)}
        />
        <Select label="费用币种" value={draft.currency} disabled={submitting} onChange={(event) => update('currency', event.target.value)}>
          {COMMON_CURRENCY_OPTIONS.map((option) => (
            <option key={option.value} value={option.value}>{option.label}</option>
          ))}
          <option value={CUSTOM_OPTION_VALUE}>自定义币种</option>
        </Select>
        {draft.currency === CUSTOM_OPTION_VALUE ? (
          <Input
            label="自定义币种"
            disabled={submitting}
            value={draft.customCurrency}
            onChange={(event) => update('customCurrency', event.target.value)}
            placeholder="例如：JPY"
          />
        ) : null}
      </VPSFormSection>
    </form>
  )
}
