import { cx, Icon, SearchField, Views } from '../../ui'

import { Button } from '../../components/atoms'
import { FilterChip, FilterMultiSelect } from '../../components/filters'
import type { RecordStatusGroup, RecordType } from '../../lib/types'
import { labelOptions, RECORD_SORT_LABELS, RECORD_STATUS_GROUP_LABELS, RECORD_TYPE_LABELS } from './recordLabels'
import { fullTime } from './recordSearchPresentation'
import { recordSearchFilterChips, recordSearchFilterKey, withFilter, type RecordSearchFilterChip, type RecordSearchFilters } from './searchFilterModel'

/* Named shortcuts over the same query the filters write, so a view is always a shareable link. */
const VIEWS = {
  all: ['全部', {}],
  open: ['未完结', { status_group: ['pending', 'in_progress', 'waiting', 'verification'] }],
  late: ['跟进逾期', { follow_up: 'overdue' }],
  todo: ['有待办', { action: 'open' }],
  archived: ['已归档', { lifecycle: ['archived'] }],
} as const satisfies Record<string, readonly [string, unknown]>
type View = keyof typeof VIEWS
const viewFilters = (view: View) => VIEWS[view][1] as unknown as RecordSearchFilters

function narrowingKey(filters: RecordSearchFilters) {
  const rest = { ...filters }
  delete rest.q
  delete rest.sort
  delete rest.limit
  delete rest.subject
  return recordSearchFilterKey(rest)
}
function activeView(filters: RecordSearchFilters): View | '' {
  const key = narrowingKey(filters)
  return (Object.keys(VIEWS) as View[]).find((view) => narrowingKey(viewFilters(view)) === key) ?? ''
}

const RANGE_WORDS = { occurred_from: ['发生于', '之后'], occurred_to: ['发生于', '之前'], updated_from: ['更新于', '之后'], updated_to: ['更新于', '之前'] } as const
function chipLabel(chip: RecordSearchFilterChip, filters: RecordSearchFilters) {
  const words = RANGE_WORDS[chip.key as keyof typeof RANGE_WORDS]
  const at = words && filters[chip.key as keyof typeof RANGE_WORDS]
  return at ? `${words[0]} ${fullTime(at)} ${words[1]}` : chip.label
}

type RecordSearchFilterPanelProps = {
  filters: RecordSearchFilters
  keyword: string
  onKeyword: (value: string) => void
  onSubmit: () => void
  onComposing: (composing: boolean) => void
  onChange: (next: RecordSearchFilters) => void
  onClear: () => void
  onOpenAdvanced: () => void
}

export function RecordSearchFilterPanel({ filters, keyword, onKeyword, onSubmit, onComposing, onChange, onClear, onOpenAdvanced }: RecordSearchFilterPanelProps) {
  const view = activeView(filters)
  // A view already names its own filters; repeating them as chips would say the same thing twice.
  const chips = recordSearchFilterChips(filters).filter((chip) => !view || chip.key.startsWith('subject:'))
  const hasAdvanced = !view && Boolean(
    filters.lifecycle?.length || filters.status?.length || filters.follow_up || filters.action
    || filters.tag?.length || filters.owner?.length || filters.participant?.length
    || filters.occurred_from || filters.occurred_to || filters.updated_from || filters.updated_to,
  )
  const { q, sort, limit, subject } = filters
  const ascending = sort === 'updated_at_asc'

  return (
    <>
      <div className="hf-toolbar rs-toolbar" role="search" aria-label="筛选运维记录" onCompositionStart={() => onComposing(true)} onCompositionEnd={() => onComposing(false)}>
        <Views label="记录视图" value={view} items={(Object.keys(VIEWS) as View[]).map((value) => ({ value, label: VIEWS[value][0] }))}
          onChange={(next) => next && onChange({ ...(q && { q }), ...(sort && { sort }), ...(limit && { limit }), ...(subject && { subject }), ...viewFilters(next) })} />
        <span className="hf-spring" />
        <SearchField label="关键词" placeholder="标题或正文" value={keyword} onChange={onKeyword} onSubmit={onSubmit} />
        <FilterMultiSelect label="类型" values={filters.type ?? []} options={labelOptions(RECORD_TYPE_LABELS)}
          onChange={(values) => onChange(withFilter(filters, 'type', values.length ? values as RecordType[] : undefined))} />
        <FilterMultiSelect label="状态" values={filters.status_group ?? []} options={labelOptions(RECORD_STATUS_GROUP_LABELS)}
          onChange={(values) => onChange(withFilter(filters, 'status_group', values.length ? values as RecordStatusGroup[] : undefined))} />
        <Button variant="ghost" className={cx('is-icon', hasAdvanced && 'rs-filter-active')} aria-label="高级筛选" title="高级筛选" onClick={onOpenAdvanced}><Icon name="filter" /></Button>
        <Button variant="ghost" className="is-icon" aria-label={`排序：${RECORD_SORT_LABELS[ascending ? 'updated_at_asc' : 'updated_at_desc']}`} title={RECORD_SORT_LABELS[ascending ? 'updated_at_asc' : 'updated_at_desc']}
          onClick={() => onChange(withFilter(filters, 'sort', ascending ? undefined : 'updated_at_asc'))}><Icon name={ascending ? 'arrowUp' : 'arrowDown'} /></Button>
      </div>
      {chips.length ? (
        <div className="rs-chips" aria-label="已选筛选">
          {chips.map((chip) => <FilterChip key={chip.key} label={chipLabel(chip, filters)} onRemove={() => onChange(chip.next)} />)}
          <button type="button" className="filter-bar__clear" onClick={onClear}>清空所有</button>
        </div>
      ) : null}
    </>
  )
}
