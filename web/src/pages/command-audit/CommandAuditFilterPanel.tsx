import { Button } from '../../components/atoms'
import { FilterChip, FilterSelect } from '../../components/filters'
import { COMMAND_OPTIONS } from '../../config/commands'
import type { CommandAuditFilters } from './types'

const WINDOW_OPTIONS = [
  { value: '24h', label: '最近 24 小时' },
  { value: '7d', label: '最近 7 天' },
  { value: 'all', label: '全部时间' },
  { value: 'custom', label: '自定义时间' },
]

const OUTCOME_OPTIONS = [
  { value: 'rejected', label: '已拒绝' },
  { value: 'queued', label: '已排队' },
  { value: 'dispatched', label: '已派发' },
  { value: 'succeeded', label: '成功' },
  { value: 'failed', label: '失败' },
  { value: 'cancelled', label: '已取消' },
]

const SENSITIVITY_LABELS: Record<Exclude<CommandAuditFilters['sensitivity'], ''>, string> = {
  standard: '标准',
  sensitive: '敏感',
}

type CommandAuditFilterPanelProps = {
  filters: CommandAuditFilters
  appliedFilters?: CommandAuditFilters
  onChange: <K extends keyof CommandAuditFilters>(key: K, value: CommandAuditFilters[K]) => void
  onApply: () => void
  onOpenAdvanced: () => void
  onRemoveFilter?: (key: keyof CommandAuditFilters) => void
  onClearAll?: () => void
}

function hasAnyFilter(filters: CommandAuditFilters): boolean {
  return (
    filters.window !== '30d'
    || filters.monitoring_instance !== ''
    || filters.command_id !== ''
    || filters.outcome !== ''
    || filters.sensitivity !== ''
    || filters.actor !== ''
    || filters.action_id !== ''
  )
}

export function CommandAuditFilterPanel({
  filters,
  appliedFilters,
  onChange,
  onApply,
  onOpenAdvanced,
  onRemoveFilter,
  onClearAll,
}: CommandAuditFilterPanelProps) {
  const commandOptions = COMMAND_OPTIONS.filter((option) => option.value !== '')
  const activeFilters = appliedFilters ?? filters
  const hasActiveApplied = hasAnyFilter(activeFilters)
  const hasActiveAny = hasActiveApplied || hasAnyFilter(filters)
  const windowLabel = WINDOW_OPTIONS.find((opt) => opt.value === activeFilters.window)?.label ?? activeFilters.window
  const commandLabel = commandOptions.find((opt) => opt.value === activeFilters.command_id)?.label ?? activeFilters.command_id
  const outcomeLabel = OUTCOME_OPTIONS.find((opt) => opt.value === activeFilters.outcome)?.label ?? activeFilters.outcome

  return (
    <form
      className="filter-bar filter-bar--stacked monitoring-page__filters command-audit-filter"
      aria-label="命令审计筛选"
      onSubmit={(event) => {
        event.preventDefault()
        onApply()
      }}
    >
      <div className="filter-bar__controls">
        <div className="filter-bar__controls-row">
          <FilterSelect
            label="时间范围"
            value={filters.window === '30d' ? null : filters.window}
            options={WINDOW_OPTIONS}
            placeholder="最近 30 天"
            onChange={(value) => {
              if (value === null) {
                onChange('window', '30d')
                return
              }
              if (
                value === '24h'
                || value === '7d'
                || value === 'all'
                || value === 'custom'
              ) {
                onChange('window', value)
              }
            }}
          />
          <label className={`filter-select${filters.monitoring_instance ? ' is-filtered' : ''}`}>
            <span className="filter-select__label">监控实例</span>
            <input
              className="filter-select__control filter-select__control--text"
              placeholder="名称或稳定 ID"
              value={filters.monitoring_instance}
              onChange={(event) => onChange('monitoring_instance', event.target.value)}
            />
          </label>
          <FilterSelect
            label="命令"
            value={filters.command_id || null}
            options={commandOptions}
            onChange={(value) => onChange('command_id', value ?? '')}
          />
          <FilterSelect
            label="结果"
            value={filters.outcome || null}
            options={OUTCOME_OPTIONS}
            onChange={(value) => onChange('outcome', (value ?? '') as CommandAuditFilters['outcome'])}
          />
          <div className="monitoring-page__trailing-controls command-audit-filter__actions">
            <Button type="submit" size="sm">应用筛选</Button>
            <Button type="button" size="sm" variant="secondary" onClick={onOpenAdvanced}>
              高级筛选
            </Button>
            {onClearAll && hasActiveAny ? (
              <Button type="button" size="sm" variant="ghost" onClick={onClearAll}>
                清空筛选
              </Button>
            ) : null}
          </div>
        </div>
      </div>
      {filters.window === 'custom' ? (
        <div className="filter-bar__controls-row command-audit-filter__custom">
          <label className={`filter-select${filters.started_from ? ' is-filtered' : ''}`}>
            <span className="filter-select__label">开始时间</span>
            <input
              className="filter-select__control filter-select__control--text"
              type="datetime-local"
              value={filters.started_from}
              onChange={(event) => onChange('started_from', event.target.value)}
            />
          </label>
          <label className={`filter-select${filters.started_to ? ' is-filtered' : ''}`}>
            <span className="filter-select__label">结束时间</span>
            <input
              className="filter-select__control filter-select__control--text"
              type="datetime-local"
              value={filters.started_to}
              onChange={(event) => onChange('started_to', event.target.value)}
            />
          </label>
        </div>
      ) : null}
      {hasActiveApplied ? (
        <div className="filter-bar__chips">
          {activeFilters.window !== '30d' ? (
            <FilterChip
              label={
                activeFilters.window === 'custom'
                  ? `时间: ${windowLabel} (${activeFilters.started_from} ~ ${activeFilters.started_to})`
                  : `时间: ${windowLabel}`
              }
              onRemove={() => onRemoveFilter?.('window')}
            />
          ) : null}
          {activeFilters.monitoring_instance ? (
            <FilterChip
              label={`监控实例: ${activeFilters.monitoring_instance}`}
              onRemove={() => onRemoveFilter?.('monitoring_instance')}
            />
          ) : null}
          {activeFilters.command_id ? (
            <FilterChip
              label={`命令: ${commandLabel}`}
              onRemove={() => onRemoveFilter?.('command_id')}
            />
          ) : null}
          {activeFilters.outcome ? (
            <FilterChip
              label={`结果: ${outcomeLabel}`}
              onRemove={() => onRemoveFilter?.('outcome')}
            />
          ) : null}
          {activeFilters.sensitivity ? (
            <FilterChip
              label={`敏感级别: ${SENSITIVITY_LABELS[activeFilters.sensitivity]}`}
              onRemove={() => onRemoveFilter?.('sensitivity')}
            />
          ) : null}
          {activeFilters.actor ? (
            <FilterChip
              label={`操作者: ${activeFilters.actor}`}
              onRemove={() => onRemoveFilter?.('actor')}
            />
          ) : null}
          {activeFilters.action_id ? (
            <FilterChip
              label={`动作 ID: ${activeFilters.action_id}`}
              onRemove={() => onRemoveFilter?.('action_id')}
            />
          ) : null}
        </div>
      ) : null}
    </form>
  )
}
