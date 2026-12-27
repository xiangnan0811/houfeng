import type { ReactNode } from 'react'

import { Menu, SearchField } from '../../ui'
import { FilterChip } from '../../components/filters'
import {
  TARGET_HEALTH_STATUS_FILTER_OPTIONS,
  TARGET_RUN_STATUS_FILTER_OPTIONS,
  TARGET_TYPE_OPTIONS,
} from './targetHelpers'
import type { TargetFilterOption, TargetFilterState } from './types'

type FilterKey = 'group' | 'type' | 'run_status' | 'health'

type TargetsFilterPanelProps = {
  views: ReactNode
  searchQuery: string
  filterState: TargetFilterState
  groupOptions: TargetFilterOption[]
  hasActiveFilters: boolean
  onSearchChange: (value: string) => void
  onClearAll: () => void
  onSingleFilterChange: (key: FilterKey, value: string | null) => void
  onRemoveMultiFilter: (key: 'labels' | 'execution_labels', value: string) => void
}

export function TargetsFilterPanel({
  views,
  searchQuery,
  filterState,
  groupOptions,
  hasActiveFilters,
  onSearchChange,
  onClearAll,
  onSingleFilterChange,
  onRemoveMultiFilter,
}: TargetsFilterPanelProps) {
  const dimensions: Array<{ key: FilterKey; label: string; value: string | null; options: ReadonlyArray<TargetFilterOption> }> = [
    { key: 'type', label: '类型', value: filterState.type, options: TARGET_TYPE_OPTIONS },
    { key: 'health', label: '健康', value: filterState.health, options: TARGET_HEALTH_STATUS_FILTER_OPTIONS },
    { key: 'run_status', label: '运行', value: filterState.runStatus, options: TARGET_RUN_STATUS_FILTER_OPTIONS },
    { key: 'group', label: '分组', value: filterState.group, options: groupOptions },
  ]
  return (
    <div className="hf-toolbar tg-toolbar">
      {views}
      <span className="hf-spring" />
      <div className="tg-filters" role="group" aria-label="筛选">
        {dimensions.map(({ key, label, value, options }) => {
          const chosen = options.find((option) => option.value === value)?.label ?? value
          return (
            <span key={key} className={value == null ? undefined : 'is-filtered'}>
              <Menu
                size="sm"
                variant="ghost"
                align="start"
                ariaLabel={`${label} ${chosen ?? '全部'}`}
                label={chosen ?? label}
                groups={[{
                  label,
                  items: [
                    { label: '全部', checked: value == null, onSelect: () => onSingleFilterChange(key, null) },
                    ...options.map((option) => ({
                      label: option.label,
                      checked: option.value === value,
                      onSelect: () => onSingleFilterChange(key, option.value),
                    })),
                  ],
                }]}
              />
            </span>
          )
        })}
      </div>
      <SearchField label="搜索目标" placeholder="名称、主机或标签" value={searchQuery} onChange={onSearchChange} />
      {hasActiveFilters ? (
        <div className="tg-chips">
          {filterState.labels.map((label) => (
            <FilterChip key={`label-${label}`} label={`标签: ${label}`} onRemove={() => onRemoveMultiFilter('labels', label)} />
          ))}
          {filterState.executionLabels.map((label) => (
            <FilterChip key={`exec-label-${label}`} label={`执行标签: ${label}`} onRemove={() => onRemoveMultiFilter('execution_labels', label)} />
          ))}
          <button type="button" className="filter-bar__clear" onClick={onClearAll}>清空所有筛选</button>
        </div>
      ) : null}
    </div>
  )
}
