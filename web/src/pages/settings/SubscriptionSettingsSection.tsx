import { visualAttrs } from '../../ui/visualAttrs'
import { type FormEvent, useEffect, useId, useRef, useState } from 'react'

import { SegmentedControl } from '../../components/atoms'
import { PageState } from '../../components/PageState'
import { getSubscriptionCostSettings, listSubscriptionMonthlyBudgets, updateSubscriptionCostSettings } from '../../lib/api'
import type { SubscriptionCostSettings, SubscriptionMonthlyBudgetRecord } from '../../lib/types'
import { ExchangeRateNoticeBody } from '../subscriptions/ExchangeRateNoticeBody'
import { useExchangeRateRefresh } from '../subscriptions/useExchangeRateRefresh'
import { Panel } from '../../ui'
import { Message, UnitInput } from './parts'
import { SubscriptionBudgetSection } from './SubscriptionBudgetSection'
import { buildSettingsInput, describeError, INITIAL_SETTINGS_DRAFT, type SettingsDraft, settingsToDraft } from './subscriptionSettingsModel'

type LoadState = {
  loading: boolean
  error: string | null
  settings: SubscriptionCostSettings | null
  monthlyBudgets: SubscriptionMonthlyBudgetRecord[]
}

const INITIAL_STATE: LoadState = { loading: true, error: null, settings: null, monthlyBudgets: [] }
const PROVIDERS = [{ value: 'frankfurter', label: 'Frankfurter' }, { value: 'fixer', label: 'Fixer' }]

/** 到期前的提醒时刻，随输入即时更新。 */
function ReminderLine({ offsets, lead }: { offsets: string; lead: string }) {
  const max = Number.parseInt(lead, 10)
  if (!Number.isInteger(max) || max <= 0) return null
  const days = [...new Set(offsets.split(',').map((item) => Number.parseInt(item.trim(), 10)).filter((day) => Number.isInteger(day) && day >= 0 && day <= max))]
  return (
    <div className="st-reminders" role="img" aria-label={days.length > 0 ? `到期前 ${days.join('、')} 天提醒` : '没有有效的提醒'}>
      <span className="st-reminders__edge">{max} 天前</span>
      <span className="st-reminders__line">{days.map((day) => <i key={day} {...visualAttrs({ left: `${(1 - day / max) * 100}%` })}><b>{day === 0 ? '当天' : day}</b></i>)}</span>
      <span className="st-reminders__edge">到期日</span>
    </div>
  )
}

export function SubscriptionSettingsSection() {
  const [state, setState] = useState<LoadState>(INITIAL_STATE)
  const [reloadKey, setReloadKey] = useState(0)
  const [budgetsError, setBudgetsError] = useState<string | null>(null)
  // 预算列表刷新可能重叠：只采纳最新一次请求的成功或失败，卸载后丢弃。
  const budgetsRequestRef = useRef(0)
  useEffect(() => () => { budgetsRequestRef.current += 1 }, [])
  const [draft, setDraft] = useState<SettingsDraft>(INITIAL_SETTINGS_DRAFT)
  const [submitting, setSubmitting] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [notice, setNotice] = useState<string | null>(null)
  const fixerHintId = useId()
  const rateRefresh = useExchangeRateRefresh(() => {})

  useEffect(() => {
    let cancelled = false
    Promise.all([getSubscriptionCostSettings(), listSubscriptionMonthlyBudgets()])
      .then(([settings, monthlyBudgets]) => {
        if (cancelled) return
        setState({ loading: false, error: null, settings, monthlyBudgets })
        setDraft(settingsToDraft(settings))
      })
      .catch((err: unknown) => {
        if (cancelled) return
        setState({ ...INITIAL_STATE, loading: false, error: describeError(err, '加载订阅配置失败') })
      })
    return () => { cancelled = true }
  }, [reloadKey])

  function patch(next: Partial<SettingsDraft>) {
    setDraft((current) => ({ ...current, ...next }))
    setError(null)
    setNotice(null)
  }

  // 预算写入后只刷新预算列表，不触碰成本卡的未保存草稿；刷新失败保留现有列表并局部提示。
  function reloadBudgets() {
    budgetsRequestRef.current += 1
    const request = budgetsRequestRef.current
    listSubscriptionMonthlyBudgets()
      .then((monthlyBudgets) => {
        if (request !== budgetsRequestRef.current) return
        setBudgetsError(null)
        setState((current) => ({ ...current, monthlyBudgets }))
      })
      .catch((err: unknown) => {
        if (request !== budgetsRequestRef.current) return
        setBudgetsError(describeError(err, '刷新月预算失败'))
      })
  }

  async function handleSave(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setError(null)
    setNotice(null)
    let input
    try {
      input = buildSettingsInput(draft)
    } catch (err: unknown) {
      setError(describeError(err, '订阅设置无效'))
      return
    }
    setSubmitting(true)
    try {
      const updated = await updateSubscriptionCostSettings(input)
      setState((current) => ({ ...current, settings: updated }))
      setDraft(settingsToDraft(updated))
      setNotice('订阅成本设置已保存')
      rateRefresh.readStatus()
    } catch (err: unknown) {
      setError(describeError(err, '保存订阅设置失败'))
    } finally {
      setSubmitting(false)
    }
  }

  if (state.loading) return <PageState kind="loading" title="正在加载订阅配置…" surface="empty" compact />
  if (state.error) {
    return (
      <PageState
        kind="error"
        title="订阅配置不可用"
        description={state.error}
        action={<button type="button" className="btn sm secondary" onClick={() => setReloadKey((key) => key + 1)}>重试</button>}
        surface="empty"
        compact
      />
    )
  }

  const fixerConfigured = Boolean(state.settings?.fixer_configured)
  const dirty = JSON.stringify(draft) !== JSON.stringify(settingsToDraft(state.settings))
  return (
    <div className="st-stack">
      <form onSubmit={handleSave} noValidate>
        <Panel
          title="成本基准与汇率"
          action={(
            <>
              {rateRefresh.notice ? <ExchangeRateNoticeBody notice={rateRefresh.notice} className={`st-rate st-rate--${rateRefresh.notice.tone === 'error' ? 'error' : 'success'}`} /> : null}
              {rateRefresh.statusUnavailable ? <button type="button" className="btn sm secondary" onClick={rateRefresh.readStatus}>重试读取</button> : null}
              <button type="button" className="btn sm secondary" onClick={rateRefresh.refresh} disabled={rateRefresh.refreshing}>{rateRefresh.buttonLabel}</button>
            </>
          )}
        >
          <div className="st-cost">
            <label className="st-field st-field--currency"><span>基准货币</span><input className="input" aria-label="基准货币" maxLength={3} autoComplete="off" value={draft.baseCurrency} onChange={(event) => patch({ baseCurrency: event.target.value })} /></label>
            <div className="st-field"><span>汇率来源</span>
              <SegmentedControl
                label="汇率来源"
                value={draft.provider}
                onChange={(provider) => patch({ provider })}
                items={PROVIDERS.some((item) => item.value === draft.provider) ? PROVIDERS : [...PROVIDERS, { value: draft.provider, label: draft.provider }]}
              />
            </div>
            {/* Fixer key 只在选择 Fixer 时需要；留空不修改已配置的 key。 */}
            {draft.provider === 'fixer' ? (
              <label className="st-field st-field--grow"><span>Fixer key{fixerConfigured ? <em id={fixerHintId}>已配置</em> : null}</span>
                <input className="input" aria-label="Fixer key" aria-describedby={fixerConfigured ? fixerHintId : undefined} type="password" autoComplete="off" value={draft.fixerApiKey} placeholder={fixerConfigured ? (state.settings?.fixer_masked_summary || '留空则不修改') : '输入 Fixer API key'} onChange={(event) => patch({ fixerApiKey: event.target.value })} />
              </label>
            ) : null}
            <label className="st-field"><span>汇率过期</span><UnitInput wide unit="小时" aria-label="汇率过期小时" value={draft.staleHours} onChange={(event) => patch({ staleHours: event.target.value })} /></label>
          </div>
          <div className="st-cost st-cost--reminders">
            <label className="st-field"><span>提前提醒</span><UnitInput wide unit="天" aria-label="提前提醒天数" inputMode="text" value={draft.reminderOffsets} onChange={(event) => patch({ reminderOffsets: event.target.value })} /></label>
            <label className="st-field"><span>最远提前</span><UnitInput wide unit="天" aria-label="最远提前天数" value={draft.maxLeadDays} onChange={(event) => patch({ maxLeadDays: event.target.value })} /></label>
            <ReminderLine offsets={draft.reminderOffsets} lead={draft.maxLeadDays} />
          </div>
          <footer className="st-panel__foot">
            {error ? <Message tone="error">{error}</Message> : notice ? <Message tone="success">{notice}</Message> : null}
            {dirty ? <button type="button" className="btn ghost" disabled={submitting} onClick={() => patch(settingsToDraft(state.settings))}>放弃修改</button> : null}
            <button className={dirty ? 'btn primary' : 'btn secondary'} type="submit" disabled={submitting}>{submitting ? '保存中…' : '保存订阅配置'}</button>
          </footer>
        </Panel>
      </form>
      <SubscriptionBudgetSection budgets={state.monthlyBudgets} budgetsError={budgetsError} baseCurrency={state.settings?.base_currency ?? draft.baseCurrency} onSaved={reloadBudgets} />
    </div>
  )
}
