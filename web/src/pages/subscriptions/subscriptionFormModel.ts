import {
  COMMON_CURRENCY_OPTIONS,
  COMMON_PAYMENT_METHOD_OPTIONS,
  CUSTOM_OPTION_VALUE,
  billingCycleFromPeriod,
  billingMonthsFromPeriod,
  legacyFlagsFromRenewalMode,
  normalizeBillingPeriodUnit,
  normalizeCurrency,
  normalizePaymentMethod,
  normalizeRenewalMode,
  optionSelectValue,
  renewalModeFromLegacy,
} from '../../lib/assetOptions'
import type { BillingPeriodUnit, CreateSubscriptionInput, RenewalMode, SubscriptionRecord } from '../../lib/types'

export type FormState = {
  vpsID: string; price: string; currency: string; customCurrency: string
  billingPeriodUnit: BillingPeriodUnit; billingPeriodLength: string
  startedAt: string; renewAt: string; renewalMode: RenewalMode
  displayName: string; costCategory: string; labels: string
  trialEndsAt: string; endsAt: string
  paymentMethod: string; customPaymentMethod: string; note: string
}

export const INITIAL_FORM: FormState = {
  vpsID: '', price: '', currency: 'USD', customCurrency: '',
  billingPeriodUnit: 'month', billingPeriodLength: '1',
  startedAt: '', renewAt: '', renewalMode: 'manual',
  displayName: '', costCategory: '', labels: '',
  trialEndsAt: '', endsAt: '',
  paymentMethod: '', customPaymentMethod: '', note: '',
}

export function formCurrency(form: FormState): string {
  return normalizeCurrency(form.currency === CUSTOM_OPTION_VALUE ? form.customCurrency : form.currency)
}

export function buildCreateInput(form: FormState): CreateSubscriptionInput {
  if (!form.vpsID.trim()) throw new Error('VPS 不能为空。')
  const price = Number.parseFloat(form.price.trim())
  if (!Number.isFinite(price) || price < 0) throw new Error('价格必须为非负数字。')
  const billingPeriodLength = Number.parseInt(form.billingPeriodLength.trim(), 10)
  if (!Number.isInteger(billingPeriodLength) || billingPeriodLength <= 0) throw new Error('计费周期长度必须大于 0。')
  const billingPeriodUnit = normalizeBillingPeriodUnit(form.billingPeriodUnit)
  const currency = formCurrency(form)
  if (!/^[A-Z]{3}$/.test(currency)) throw new Error('币种必须为 3 位大写代码。')
  const renewalMode = normalizeRenewalMode(form.renewalMode)
  return {
    vps_id: form.vpsID.trim(), price, currency,
    billing_cycle: billingCycleFromPeriod(billingPeriodUnit, billingPeriodLength),
    billing_months: billingMonthsFromPeriod(billingPeriodUnit, billingPeriodLength),
    billing_period_unit: billingPeriodUnit,
    billing_period_length: billingPeriodLength,
    started_at: form.startedAt || null, renew_at: form.renewAt || null,
    ...legacyFlagsFromRenewalMode(renewalMode),
    renewal_mode: renewalMode,
    display_name: form.displayName.trim(),
    cost_category: form.costCategory.trim(),
    labels: form.labels.split(',').map((item) => item.trim()).filter(Boolean),
    trial_ends_at: form.trialEndsAt || null,
    ends_at: form.endsAt || null,
    payment_method: normalizePaymentMethod(form.paymentMethod === CUSTOM_OPTION_VALUE ? form.customPaymentMethod : form.paymentMethod),
    note: form.note.trim(),
  }
}

export function subToForm(s: SubscriptionRecord): FormState {
  const currency = optionSelectValue(s.currency, COMMON_CURRENCY_OPTIONS)
  const paymentMethod = optionSelectValue(s.payment_method, COMMON_PAYMENT_METHOD_OPTIONS)
  return {
    vpsID: s.vps_id, price: String(s.price),
    currency, customCurrency: currency === CUSTOM_OPTION_VALUE ? s.currency : '',
    billingPeriodUnit: normalizeBillingPeriodUnit(s.billing_period_unit),
    billingPeriodLength: String(s.billing_period_length && s.billing_period_length > 0 ? s.billing_period_length : s.billing_months || 1),
    startedAt: s.started_at ?? '', renewAt: s.renew_at ?? '',
    renewalMode: renewalModeFromLegacy(s),
    displayName: s.display_name ?? '',
    costCategory: s.cost_category ?? '',
    labels: (s.labels ?? []).join(', '),
    trialEndsAt: s.trial_ends_at ?? '',
    endsAt: s.ends_at ?? '',
    paymentMethod, customPaymentMethod: paymentMethod === CUSTOM_OPTION_VALUE ? s.payment_method : '',
    note: s.note,
  }
}
