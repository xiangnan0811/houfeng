import { type InputHTMLAttributes, type ReactNode, useId } from 'react'

import { FREQUENCY_TIER_OPTIONS, frequencyTierLabel, isFrequencyTier } from './overrideRulesModel'

export function Message({ tone, children }: { tone: 'error' | 'success' | 'notice'; children: ReactNode }) {
  return <p className={`st-msg st-msg--${tone}`} role={tone === 'error' ? 'alert' : 'status'}>{children}</p>
}

/** 数字输入与单位合成一个控件，单位不再单独占一列。 */
export function UnitInput({ unit, invalid, wide, ...rest }: InputHTMLAttributes<HTMLInputElement> & { unit: string; invalid?: boolean; wide?: boolean }) {
  return (
    <span className={['st-unit', invalid && 'is-invalid', wide && 'is-wide', rest.readOnly && 'is-readonly'].filter(Boolean).join(' ')}>
      <input autoComplete="off" inputMode="numeric" aria-invalid={invalid ? true : undefined} {...rest} />
      <span aria-hidden="true">{unit}</span>
    </span>
  )
}

/** 频率档位一次点选。inherit 传入时在最前面多一档“继承”，值为 null。 */
export function TierPicker({ label, kind, value, inherit, onChange }: {
  label: string
  kind: 'host' | 'probe'
  value: string | null
  inherit?: string
  onChange: (value: string | null) => void
}) {
  const name = useId()
  const choices: { value: string | null; label: string }[] = [
    ...(inherit === undefined ? [] : [{ value: null, label: inherit }]),
    ...FREQUENCY_TIER_OPTIONS.map((tier) => ({ value: tier.value as string, label: frequencyTierLabel(tier.value, kind) })),
    ...(value !== null && !isFrequencyTier(value) ? [{ value, label: value }] : []),
  ]
  return (
    <div className="st-tiers" role="radiogroup" aria-label={label}>
      {choices.map((choice) => (
        <label key={choice.value ?? 'inherit'} className={choice.value === null ? 'st-tier st-tier--inherit' : 'st-tier'}>
          <input type="radio" name={name} checked={choice.value === value} aria-label={`${label} ${choice.label}`} onChange={() => onChange(choice.value)} />
          <span>{choice.label}</span>
        </label>
      ))}
    </div>
  )
}

const PARTS = { year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hourCycle: 'h23' } as const
const LOCAL = new Intl.DateTimeFormat('en-CA', PARTS)
const BEIJING = new Intl.DateTimeFormat('en-CA', { ...PARTS, timeZone: 'Asia/Shanghai' })

/** 同年只写月日，完整时间放在 title。备份计划按北京时间执行，beijing 让时间不随浏览器时区变化。 */
export function ShortTime({ value, beijing = false }: { value: string; beijing?: boolean }) {
  const format = beijing ? BEIJING : LOCAL
  const full = format.format(new Date(value)).replace(',', '')
  const year = format.format(new Date()).slice(0, 5)
  return <time dateTime={value} title={beijing ? `${full} 北京时间` : full}>{full.startsWith(year) ? full.slice(5) : full}</time>
}
