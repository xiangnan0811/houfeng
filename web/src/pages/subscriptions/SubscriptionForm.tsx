import type { FormEvent } from 'react'
import { Link } from 'react-router-dom'

import { Button, Input, Select } from '../../components/atoms'
import {
  BILLING_PERIOD_UNIT_OPTIONS,
  COMMON_CURRENCY_OPTIONS,
  COMMON_PAYMENT_METHOD_OPTIONS,
  CUSTOM_OPTION_VALUE,
  RENEWAL_MODE_OPTIONS,
} from '../../lib/assetOptions'
import type { BillingPeriodUnit } from '../../lib/types'
import { Amount } from './Amount'
import { formCurrency, type FormState } from './subscriptionFormModel'

/** 与后端 CalculateMonthlyPriceForPeriod 同一折算：天、周按 30 天一个月。 */
const MONTHS_PER_UNIT: Record<BillingPeriodUnit, number> = { day: 1 / 30, week: 7 / 30, month: 1, year: 12 }

function MonthlyPreview({ form, baseCurrency, rateFor }: { form: FormState; baseCurrency: string; rateFor: (currency: string) => number | null }) {
  const price = Number.parseFloat(form.price)
  const months = Number.parseInt(form.billingPeriodLength, 10) * MONTHS_PER_UNIT[form.billingPeriodUnit]
  const currency = formCurrency(form)
  if (!(price >= 0) || !(months > 0) || !/^[A-Z]{3}$/.test(currency)) {
    return <p className="sub-form__preview" data-empty="">填写价格与周期后，在这里折算月成本</p>
  }
  const monthly = price / months
  const rate = currency === baseCurrency ? null : rateFor(currency)
  return (
    <p className="sub-form__preview" role="status">
      <strong><Amount value={monthly} currency={currency} per="月" /></strong>
      <span><Amount value={monthly * 12} currency={currency} per="年" /></span>
      {rate != null ? <span title="按订阅摘要中的汇率估算，以保存后的结果为准">≈ <Amount value={monthly * rate} currency={baseCurrency} per="月" /></span> : null}
    </p>
  )
}

type SubscriptionFormProps = {
  id: string
  form: FormState
  vpsOptions: Array<{ value: string; label: string }>
  vpsDisabled?: boolean
  /** 编辑时账单归属不可更改（后端拒绝改挂），改为给出 VPS 入口。 */
  vpsLink?: string | null
  submitting: boolean
  baseCurrency: string
  rateFor: (currency: string) => number | null
  categories: string[]
  onChange: (form: FormState) => void
  onSubmit: (event: FormEvent<HTMLFormElement>) => void
}

export function SubscriptionForm({ id, form, vpsOptions, vpsDisabled, vpsLink, submitting, baseCurrency, rateFor, categories, onChange, onSubmit }: SubscriptionFormProps) {
  function update<K extends keyof FormState>(key: K, value: FormState[K]) {
    onChange({ ...form, [key]: value })
  }
  const text = (key: 'price' | 'billingPeriodLength' | 'customCurrency' | 'startedAt' | 'renewAt' | 'trialEndsAt' | 'endsAt' | 'displayName' | 'costCategory' | 'labels' | 'customPaymentMethod' | 'note') => ({
    value: form[key],
    disabled: submitting,
    onChange: (event: { target: { value: string } }) => update(key, event.target.value),
  })

  return (
    <form id={id} className="sub-form" onSubmit={onSubmit} aria-busy={submitting}>
      <section className="sub-form__group" aria-label="归属">
        <div className="sub-form__wide sub-form__owner">
          <Select
            label="VPS"
            value={form.vpsID}
            disabled={Boolean(vpsDisabled) || Boolean(vpsLink) || submitting}
            onChange={(event) => update('vpsID', event.target.value)}
            required
          >
            <option value="">选择 VPS</option>
            {vpsOptions.map((option) => <option key={option.value} value={option.value}>{option.label}</option>)}
          </Select>
          {vpsLink ? <Link className="btn secondary" to={vpsLink}>打开关联 VPS</Link> : null}
        </div>
        {vpsLink ? <p className="sub-form__wide hf-note">账单归属不能更改，换机器请为新 VPS 新建订阅。</p> : null}
        <div className="sub-form__wide">
          <Input label="展示名" {...text('displayName')} placeholder="留空则显示 VPS 名称" />
        </div>
      </section>

      <section className="sub-form__group sub-form__group--bill" aria-labelledby={`${id}-bill`}>
        <h4 id={`${id}-bill`}>账单</h4>
        <Input label="价格" type="number" min="0" step="0.01" {...text('price')} required />
        <Select label="币种" value={form.currency} disabled={submitting} onChange={(event) => update('currency', event.target.value)} required>
          {COMMON_CURRENCY_OPTIONS.map((option) => <option key={option.value} value={option.value}>{option.label}</option>)}
          <option value={CUSTOM_OPTION_VALUE}>自定义币种</option>
        </Select>
        <Input label="计费周期长度" type="number" min="1" {...text('billingPeriodLength')} required />
        <Select label="计费周期单位" value={form.billingPeriodUnit} disabled={submitting} onChange={(event) => update('billingPeriodUnit', event.target.value as BillingPeriodUnit)}>
          {BILLING_PERIOD_UNIT_OPTIONS.map((option) => <option key={option.value} value={option.value}>{option.label}</option>)}
        </Select>
        {form.currency === CUSTOM_OPTION_VALUE ? (
          <div className="sub-form__wide"><Input label="自定义币种" {...text('customCurrency')} placeholder="例如：JPY" required /></div>
        ) : null}
        <MonthlyPreview form={form} baseCurrency={baseCurrency} rateFor={rateFor} />
      </section>

      <section className="sub-form__group" aria-labelledby={`${id}-renew`}>
        <h4 id={`${id}-renew`}>续费与期限</h4>
        <div className="sub-form__modes" role="radiogroup" aria-label="续费方式">
          {RENEWAL_MODE_OPTIONS.map((option) => (
            <label key={option.value}>
              <input
                type="radio"
                name={`${id}-renewal-mode`}
                value={option.value}
                aria-label={option.label}
                checked={form.renewalMode === option.value}
                disabled={submitting}
                onChange={() => update('renewalMode', option.value)}
              />
              {option.label}
            </label>
          ))}
        </div>
        <Input label="续费日期" type="date" {...text('renewAt')} />
        <Input label="开始日期" type="date" {...text('startedAt')} />
        <Input label="试用结束" type="date" {...text('trialEndsAt')} />
        <Input label="固定期结束" type="date" {...text('endsAt')} />
      </section>

      <section className="sub-form__group" aria-labelledby={`${id}-file`}>
        <h4 id={`${id}-file`}>付款与归类</h4>
        <Select label="支付方式" value={form.paymentMethod} disabled={submitting} onChange={(event) => update('paymentMethod', event.target.value)}>
          <option value="">未记录</option>
          {COMMON_PAYMENT_METHOD_OPTIONS.map((option) => <option key={option.value} value={option.value}>{option.label}</option>)}
          <option value={CUSTOM_OPTION_VALUE}>自定义支付方式</option>
        </Select>
        <Input label="分类" {...text('costCategory')} list={`${id}-categories`} placeholder="例如：网络" />
        <datalist id={`${id}-categories`}>{categories.map((category) => <option key={category} value={category} />)}</datalist>
        {form.paymentMethod === CUSTOM_OPTION_VALUE ? (
          <div className="sub-form__wide"><Input label="自定义支付方式" {...text('customPaymentMethod')} /></div>
        ) : null}
        <div className="sub-form__wide"><Input label="标签" {...text('labels')} placeholder="用逗号分隔" /></div>
        <div className="sub-form__wide"><Input label="备注" {...text('note')} /></div>
      </section>
    </form>
  )
}

/** 错误放在常驻页脚，长表单滚动到任何位置都看得到。 */
export function SubscriptionFormFooter({ formId, submitting, submitLabel, submittingLabel, error, onCancel }: {
  formId: string
  submitting: boolean
  submitLabel: string
  submittingLabel: string
  error: string | null
  onCancel: () => void
}) {
  return (
    <>
      {error ? <p className="sub-form__error" role="alert">{error}</p> : null}
      <Button type="button" variant="secondary" disabled={submitting} onClick={onCancel}>取消</Button>
      <Button type="submit" form={formId} disabled={submitting}>{submitting ? submittingLabel : submitLabel}</Button>
    </>
  )
}
