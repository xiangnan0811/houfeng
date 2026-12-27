import { visualAttrs } from '../../ui/visualAttrs'
import { type FormEvent, useLayoutEffect, useRef, useState } from 'react'

import { Modal, SegmentedControl } from '../../components/atoms'
import { PageState } from '../../components/PageState'
import { bulkUpsertSubscriptionMonthlyBudgets, upsertSubscriptionMonthlyBudget } from '../../lib/api'
import { formatMoney } from '../../lib/format'
import type { SubscriptionMonthlyBudgetBulkScope, SubscriptionMonthlyBudgetRecord } from '../../lib/types'
import { Icon, Panel } from '../../ui'
import { Message, UnitInput } from './parts'
import {
  BUDGET_BULK_SCOPE_OPTIONS,
  type BudgetDraft,
  budgetToDraft,
  buildBudgetValues,
  buildMonthlyBudgetInput,
  describeError,
  effectiveBudgetMonth,
  emptyBudgetDraft,
} from './subscriptionSettingsModel'

type Editor = { month: string | null; draft: BudgetDraft; bulk: SubscriptionMonthlyBudgetBulkScope | null }

/** 每月一根柱，刻线是预警位置；点选即可修改该月。后续月份沿用最近一次配置。 */
export function SubscriptionBudgetSection({ budgets, budgetsError, baseCurrency, onSaved }: {
  budgets: SubscriptionMonthlyBudgetRecord[]
  budgetsError: string | null
  baseCurrency: string
  onSaved: () => void
}) {
  const [editor, setEditor] = useState<Editor | null>(null)
  const [submitting, setSubmitting] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [notice, setNotice] = useState<string | null>(null)
  const effective = effectiveBudgetMonth(budgets)
  const top = Math.max(...budgets.map((budget) => budget.monthly_limit), 1)
  const listRef = useRef<HTMLUListElement>(null)

  // 历史月份很多时横向滚动：打开时把当前生效的月份带到中间，之后不再移动列表。
  useLayoutEffect(() => {
    const list = listRef.current
    const item = list?.querySelector('.is-effective')
    if (!list || !item || list.scrollWidth <= list.clientWidth) return
    const listBox = list.getBoundingClientRect(), box = item.getBoundingClientRect()
    list.scrollLeft += box.left + box.width / 2 - listBox.left - listBox.width / 2
  }, [effective])

  function open(next: Editor) {
    setError(null)
    setNotice(null)
    setEditor(next)
  }
  function patch(next: Partial<BudgetDraft>) {
    setError(null)
    setEditor((current) => current && { ...current, draft: { ...current.draft, ...next } })
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!editor || submitting) return
    const { month, draft, bulk } = editor
    setError(null)
    let save: () => Promise<string>
    try {
      if (bulk) {
        const input = { ...buildBudgetValues(draft, baseCurrency), scope: bulk }
        save = async () => {
          const result = await bulkUpsertSubscriptionMonthlyBudgets(input)
          const label = BUDGET_BULK_SCOPE_OPTIONS.find((item) => item.value === result.scope)?.label ?? '历史月预算'
          return `${label}已保存，共覆盖 ${result.records.length} 个月`
        }
      } else {
        // 编辑时月份是行身份，固定写回原月份，不会改写其它月份。
        const target = month ?? draft.month
        const input = buildMonthlyBudgetInput({ ...draft, month: target }, baseCurrency)
        save = async () => {
          await upsertSubscriptionMonthlyBudget(target, input)
          return `${target} 月预算已保存`
        }
      }
    } catch (err: unknown) {
      setError(describeError(err, '预算输入无效'))
      return
    }
    setSubmitting(true)
    try {
      setNotice(await save())
      setEditor(null)
      onSaved()
    } catch (err: unknown) {
      // 写入失败保留草稿与错误，不刷新列表。
      setError(describeError(err, '保存预算失败'))
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <Panel
      title="月预算"
      meta={notice ? <span className="st-ok" role="status">{notice}</span> : '没有单独设置的月份沿用上一次预算'}
      action={<button type="button" className="btn sm secondary" onClick={() => open({ month: null, draft: emptyBudgetDraft(), bulk: null })}><Icon name="plus" size={13} />新增月预算</button>}
    >
      {budgetsError ? <Message tone="error">{budgetsError}</Message> : null}
      {budgets.length === 0 ? <PageState kind="empty" title="尚未配置月预算" surface="empty" compact /> : (
        <ul ref={listRef} className="st-budgets" aria-label="月预算">
          {[...budgets].sort((a, b) => a.budget_month.localeCompare(b.budget_month)).map((budget) => {
            const month = budget.budget_month.slice(0, 7)
            return (
              <li key={budget.budget_month} className={month === effective ? 'is-effective' : undefined}>
                <button type="button" aria-label={`编辑 ${month} 月预算`} onClick={() => open({ month, draft: budgetToDraft(budget), bulk: null })}>
                  <span className="st-budgets__amount">{formatMoney(budget.monthly_limit, budget.base_currency)}</span>
                  <span className="st-budgets__bar" aria-hidden="true"><i {...visualAttrs({ height: `${Math.max(3, budget.monthly_limit / top * 100)}%` })}><b {...visualAttrs({ bottom: `${budget.warning_pct}%` })} /></i></span>
                  <span className="st-budgets__month">{month}</span>
                  <span className="st-budgets__note">{month === effective ? '当前生效，' : ''}预警 {budget.warning_pct}%</span>
                  <span className="st-budgets__note" title={budget.note}>{budget.note}</span>
                </button>
              </li>
            )
          })}
        </ul>
      )}
      <Modal
        open={editor !== null}
        onClose={() => setEditor(null)}
        persistent={submitting}
        size="sm"
        title={editor?.month ? `${editor.month} 月预算` : '新增月预算'}
        footer={(
          <>
            <button type="button" className="btn ghost" disabled={submitting} onClick={() => setEditor(null)}>取消</button>
            <button type="submit" form="st-budget-form" className="btn primary" disabled={submitting}>{submitting ? '保存中…' : editor?.month ? '保存预算' : '添加预算'}</button>
          </>
        )}
      >
        {editor ? (
          <form id="st-budget-form" className="st-form" aria-label={editor.month ? `编辑 ${editor.month} 月预算` : '新增月预算'} noValidate onSubmit={(event) => void submit(event)}>
            {editor.month ? null : (
              <div className="st-field">
                <span>应用到</span>
                <SegmentedControl<string>
                  label="预算应用范围"
                  value={editor.bulk ? 'bulk' : 'month'}
                  onChange={(value) => setEditor({ ...editor, bulk: value === 'bulk' ? 'recent_year' : null })}
                  items={[{ value: 'month', label: '单个月份' }, { value: 'bulk', label: '批量覆盖历史月份' }]}
                />
              </div>
            )}
            {editor.bulk ? (
              <label className="st-field"><span>覆盖范围</span>
                <select className="input" aria-label="覆盖范围" value={editor.bulk} onChange={(event) => setEditor({ ...editor, bulk: event.target.value as SubscriptionMonthlyBudgetBulkScope })}>
                  {BUDGET_BULK_SCOPE_OPTIONS.map((option) => <option key={option.value} value={option.value}>{option.label}</option>)}
                </select>
                <small>范围内已有的预算会被替换。</small>
              </label>
            ) : editor.month ? null : (
              <label className="st-field"><span>月份</span><input className="input" type="month" aria-label="预算月份" value={editor.draft.month} onChange={(event) => patch({ month: event.target.value })} /></label>
            )}
            <div className="st-fields">
              <label className="st-field"><span>月预算</span><UnitInput wide unit={baseCurrency} inputMode="decimal" aria-label={`月预算 ${baseCurrency}`} value={editor.draft.monthlyLimit} onChange={(event) => patch({ monthlyLimit: event.target.value })} /></label>
              <label className="st-field"><span>预警比例</span><UnitInput wide unit="%" aria-label="预警比例" value={editor.draft.warningPct} onChange={(event) => patch({ warningPct: event.target.value })} /></label>
            </div>
            <label className="st-field"><span>备注</span><input className="input" aria-label="备注" value={editor.draft.note} onChange={(event) => patch({ note: event.target.value })} /></label>
            {error ? <Message tone="error">{error}</Message> : null}
          </form>
        ) : null}
      </Modal>
    </Panel>
  )
}
