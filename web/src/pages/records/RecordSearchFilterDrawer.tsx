import { type ReactNode, useId, useState } from 'react'
import { Icon } from '../../ui'

import { Button, Input, Modal } from '../../components/atoms'
import type { RecordStatusGroup } from '../../lib/types'
import {
  labelOptions,
  RECORD_ACTION_LABELS,
  RECORD_FOLLOW_UP_LABELS,
  RECORD_LIFECYCLE_LABELS,
  RECORD_STATUS_GROUP_LABELS,
  RECORD_TYPE_LABELS,
} from './recordLabels'
import { ProgressMark } from './RecordSearchParts'
import { RECORD_TYPE_ICONS } from './recordSearchPresentation'
import { formatFilterValueList, parseFilterValueList, withFilter, type RecordSearchFilters } from './searchFilterModel'

type RecordSearchFilterDrawerProps = {
  open: boolean
  filters: RecordSearchFilters
  onChange: (next: RecordSearchFilters) => void
  onApply: () => void
  onReset: () => void
  onClose: () => void
}

/**
 * `datetime-local` speaks local wall-clock with no zone, while the filter state
 * and the server speak RFC3339 instants.
 */
function instantFromLocalInput(value: string): string | undefined {
  const parsed = new Date(value.trim())
  return Number.isNaN(parsed.getTime()) ? undefined : parsed.toISOString()
}
function localInputFromInstant(value: string | undefined): string {
  const parsed = new Date(value ?? '')
  if (Number.isNaN(parsed.getTime())) return ''
  return new Date(parsed.getTime() - parsed.getTimezoneOffset() * 60_000).toISOString().slice(0, 16)
}

/** Several values of one dimension. */
function Picks<V extends string>({ legend, hint, options, values, icon, onChange }: {
  legend: string
  hint?: string | undefined
  options: { value: V; label: string }[]
  values: readonly V[] | undefined
  icon?: (value: V) => ReactNode
  onChange: (next: V[] | undefined) => void
}) {
  const chosen = values ?? []
  return (
    <fieldset className="rs-picks">
      <legend>{legend}{hint ? <span className="rs-picks__hint">{hint}</span> : null}</legend>
      <div>{options.map(({ value, label }) => (
        <label key={value}>
          <input type="checkbox" className="visually-hidden" checked={chosen.includes(value)}
            onChange={(event) => { const next = event.target.checked ? [...chosen, value] : chosen.filter((item) => item !== value); onChange(next.length ? next : undefined) }} />
          {icon?.(value)}{label}
        </label>
      ))}</div>
    </fieldset>
  )
}

/** One value or none. */
function Choice<V extends string>({ legend, options, value, onChange }: {
  legend: string
  options: { value: V; label: string }[]
  value: V | undefined
  onChange: (next: V | undefined) => void
}) {
  const name = useId()
  return (
    <fieldset className="rs-picks is-single">
      <legend>{legend}</legend>
      <div>{[{ value: '' as const, label: '不限' }, ...options].map((option) => (
        <label key={option.value}>
          <input type="radio" name={name} className="visually-hidden" checked={(value ?? '') === option.value} onChange={() => onChange(option.value || undefined)} />
          {option.label}
        </label>
      ))}</div>
    </fieldset>
  )
}

/** Keeps separators while typing; the query only ever sees the parsed list. */
function ListInput({ label, placeholder, values, onChange }: { label: string; placeholder: string; values: readonly string[] | undefined; onChange: (next: string[] | undefined) => void }) {
  const [text, setText] = useState(formatFilterValueList(values))
  const shown = formatFilterValueList(parseFilterValueList(text)) === formatFilterValueList(values) ? text : formatFilterValueList(values)
  return <Input label={label} placeholder={placeholder} value={shown} onChange={(event) => { setText(event.target.value); onChange(parseFilterValueList(event.target.value)) }} />
}

const PRESETS = [[1, '24 小时'], [7, '7 天'], [30, '30 天']] as const

export function RecordSearchFilterDrawer({ open, filters, onChange, onApply, onReset, onClose }: RecordSearchFilterDrawerProps) {
  const formId = useId()
  const [resetEpoch, setResetEpoch] = useState(0)

  function handleReset() {
    setResetEpoch((n) => n + 1)
    onReset()
  }

  function range(kind: 'occurred' | 'updated', legend: string) {
    const from = `${kind}_from` as const, to = `${kind}_to` as const
    const inverted = Boolean(filters[from] && filters[to] && Date.parse(filters[from]!) >= Date.parse(filters[to]!))
    return (
      <fieldset className="rs-range">
        <legend>{legend}<span>{PRESETS.map(([days, label]) => (
          <button key={days} type="button" className="btn-text" aria-label={`${legend}近 ${label}`}
            onClick={() => onChange(withFilter(withFilter(filters, from, new Date(Date.now() - days * 86_400_000).toISOString()), to, undefined))}>近 {label}</button>
        ))}</span></legend>
        <div>
          {([[from, `${legend}起`], [to, `${legend}止`]] as const).map(([field, label]) => (
            <Input key={field} label={label} type="datetime-local" value={localInputFromInstant(filters[field])}
              onChange={(event) => onChange(withFilter(filters, field, instantFromLocalInput(event.target.value)))} />
          ))}
        </div>
        {inverted ? <p className="rs-range__warn" role="alert">开始时间须早于结束时间，否则应用时会忽略该时间范围。</p> : null}
      </fieldset>
    )
  }

  return (
    <Modal open={open} onClose={onClose} title="高级筛选" ariaLabel="记录搜索高级筛选" contentClassName="hf-sheet" footer={(
      <>
        <Button variant="ghost" className="rs-sheet__reset" onClick={handleReset}>重置高级筛选</Button>
        <Button variant="secondary" onClick={onClose}>取消</Button>
        <Button type="submit" form={formId}>应用高级筛选</Button>
      </>
    )}>
      <form id={formId} className="rs-sheet" onSubmit={(event) => { event.preventDefault(); onApply() }}>
        <Picks legend="类型" options={labelOptions(RECORD_TYPE_LABELS)} values={filters.type}
          icon={(value) => <Icon name={RECORD_TYPE_ICONS[value]} size={14} />} onChange={(next) => onChange(withFilter(filters, 'type', next))} />
        <Picks legend="状态" options={labelOptions(RECORD_STATUS_GROUP_LABELS)} values={filters.status_group}
          icon={(value: RecordStatusGroup) => <ProgressMark group={value} size={14} />} onChange={(next) => onChange(withFilter(filters, 'status_group', next))} />
        <Picks legend="生命周期" hint={filters.lifecycle?.length ? undefined : '未选时默认在用和已归档'}
          options={labelOptions(RECORD_LIFECYCLE_LABELS)} values={filters.lifecycle}
          onChange={(next) => onChange(withFilter(filters, 'lifecycle', next))} />
        <div className="rs-sheet__pair">
          <Choice legend="跟进状态" options={labelOptions(RECORD_FOLLOW_UP_LABELS)} value={filters.follow_up} onChange={(next) => onChange(withFilter(filters, 'follow_up', next))} />
          <Choice legend="待办状态" options={labelOptions(RECORD_ACTION_LABELS)} value={filters.action} onChange={(next) => onChange(withFilter(filters, 'action', next))} />
        </div>
        {range('updated', '更新时间')}
        {range('occurred', '发生时间')}
        <ListInput key={`tag-${resetEpoch}`} label="标签" placeholder="多个标签用逗号分隔" values={filters.tag} onChange={(next) => onChange(withFilter(filters, 'tag', next))} />
        <div className="rs-sheet__pair">
          <ListInput key={`owner-${resetEpoch}`} label="负责人" placeholder="用户 ID" values={filters.owner} onChange={(next) => onChange(withFilter(filters, 'owner', next))} />
          <ListInput key={`part-${resetEpoch}`} label="参与人" placeholder="用户 ID" values={filters.participant} onChange={(next) => onChange(withFilter(filters, 'participant', next))} />
        </div>
      </form>
    </Modal>
  )
}
