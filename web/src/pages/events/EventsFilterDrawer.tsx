import { useId, type FormEvent } from 'react'

import { Modal, SegmentedControl } from '../../components/atoms'
import { FilterChip, FilterSelect, FilterToggle } from '../../components/filters'
import type { StateChangeEventType } from '../../lib/types'
import {
  ALLOWED_EVENT_TYPES,
  EVENT_TYPE_SELECT_OPTIONS,
  INCIDENT_CLASS_OPTIONS,
  OBJECT_TYPE_OPTIONS,
  SEVERITY_OPTIONS,
  TIME_RANGE_TABS,
} from './eventsPageConstants'
import {
  formatWallWithOffset,
  localWallInstants,
  offsetLabel,
  resolveEditedLocalValue,
  toDatetimeLocalValue,
} from './localDateTime'
import type { FilterState, TimeRange } from './types'

type EventsFilterDrawerProps = {
  open: boolean
  filters: FilterState
  onClose: () => void
  onApply: () => void
  onReset: () => void
  onTimeRangeChange: (value: TimeRange) => void
  onFilterChange: <K extends keyof FilterState>(key: K, value: FilterState[K]) => void
}

function isEventTypeValue(value: string | null): value is StateChangeEventType {
  return value !== null && ALLOWED_EVENT_TYPES.has(value as StateChangeEventType)
}

export function EventsFilterDrawer({
  open,
  filters,
  onClose,
  onApply,
  onReset,
  onTimeRangeChange,
  onFilterChange,
}: EventsFilterDrawerProps) {
  const customRange = filters.time_range === 'custom'

  function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    onApply()
  }

  return (
    <Modal open={open} onClose={onClose} title="事件筛选" ariaLabel="事件高级筛选">
      <form className="events-filter-drawer" onSubmit={handleSubmit}>
        <div className="events-filter-drawer__group">
          <span className="events-filter-drawer__label">时间范围</span>
          <SegmentedControl<TimeRange>
            label="事件时间范围"
            value={filters.time_range}
            onChange={onTimeRangeChange}
            items={TIME_RANGE_TABS}
          />
        </div>

        <div className="events-filter-drawer__grid">
          <FilterSelect
            label="对象类型"
            value={filters.object_type || null}
            options={OBJECT_TYPE_OPTIONS}
            onChange={(value) =>
              onFilterChange('object_type', value === 'monitoring_instance' || value === 'target' ? value : '')
            }
          />
          {filters.object_id ? (
            <FilterChip
              label={`对象 ID: ${filters.object_id}`}
              onRemove={() => onFilterChange('object_id', '')}
            />
          ) : null}
          <FilterSelect
            label="严重程度"
            value={filters.severity || null}
            options={SEVERITY_OPTIONS}
            onChange={(value) =>
              onFilterChange(
                'severity',
                value === '关注' || value === '告警' || value === '严重' ? value : '',
              )
            }
          />
          <FilterSelect
            label="事件类型"
            value={filters.event_type || null}
            options={EVENT_TYPE_SELECT_OPTIONS}
            onChange={(value) => onFilterChange('event_type', isEventTypeValue(value) ? value : '')}
          />
          <FilterSelect
            label="异常类别"
            value={filters.incident_class || null}
            options={INCIDENT_CLASS_OPTIONS}
            onChange={(value) => onFilterChange('incident_class', value ?? '')}
          />
          <FilterToggle
            label="仅看通知事件"
            checked={filters.notification_only}
            onChange={(checked) => onFilterChange('notification_only', checked)}
          />
          <FilterToggle
            label="仅看恢复事件"
            checked={filters.recovery_only}
            onChange={(checked) => onFilterChange('recovery_only', checked)}
          />
          <FilterToggle
            label="仅看维护事件"
            checked={filters.maintenance_only}
            onChange={(checked) => onFilterChange('maintenance_only', checked)}
          />
          <FilterToggle
            label="包含补传事件"
            checked={filters.include_backfilled}
            onChange={(checked) => onFilterChange('include_backfilled', checked)}
          />
        </div>

        <div className="events-filter-drawer__fields">
          <label className="events-filter-drawer__field">
            <span className="events-filter-drawer__label">关键词</span>
            <input
              aria-label="关键词"
              placeholder="搜索摘要或异常类别…"
              value={filters.keyword}
              onChange={(e) => onFilterChange('keyword', e.target.value)}
            />
          </label>

          <label className="events-filter-drawer__field">
            <span className="events-filter-drawer__label">标签</span>
            <input
              aria-label="标签"
              placeholder="edge"
              value={filters.label}
              onChange={(e) => onFilterChange('label', e.target.value)}
            />
          </label>

          <LocalDateTimeField
            label="开始时间"
            value={filters.created_from}
            disabled={!customRange}
            onChange={(value) => onFilterChange('created_from', value)}
          />

          <LocalDateTimeField
            label="结束时间"
            value={filters.created_to}
            disabled={!customRange}
            onChange={(value) => onFilterChange('created_to', value)}
          />
        </div>

        <div className="events-filter-drawer__actions">
          <button type="submit" className="btn sm primary">应用筛选</button>
          <button type="button" className="btn sm secondary" onClick={onReset}>重置筛选</button>
          <button type="button" className="btn sm ghost" onClick={onClose}>关闭</button>
        </div>
      </form>
    </Modal>
  )
}

type Occurrence = 'earlier' | 'later'

function LocalDateTimeField({
  label,
  value,
  disabled,
  onChange,
}: {
  label: string
  value: string
  disabled: boolean
  onChange: (value: string) => void
}) {
  const inputId = useId()
  const localValue = toDatetimeLocalValue(value)
  const instants = disabled ? [] : localWallInstants(localValue)
  const [earlier, later] = instants
  // A naive ambiguous value parses to the earlier instant, so only an exact later match selects it.
  const occurrence: Occurrence = later && Date.parse(value) === later.getTime() ? 'later' : 'earlier'

  return (
    <div className="events-filter-drawer__field">
      <label className="events-filter-drawer__label" htmlFor={inputId}>
        {label}
      </label>
      <input
        id={inputId}
        type="datetime-local"
        step="0.001"
        value={localValue}
        disabled={disabled}
        onChange={(e) => onChange(resolveEditedLocalValue(e.target.value, value))}
      />
      {earlier && later ? (
        <>
          <span className="text-muted">该本地时间因夏令时切换出现两次，请选择对应时刻：</span>
          <SegmentedControl<Occurrence>
            label={`${label}对应时刻`}
            value={occurrence}
            onChange={(next) => onChange(formatWallWithOffset(localValue, next === 'later' ? later : earlier))}
            items={[
              { value: 'earlier', label: `较早一次（${offsetLabel(earlier)}）` },
              { value: 'later', label: `较晚一次（${offsetLabel(later)}）` },
            ]}
          />
        </>
      ) : null}
    </div>
  )
}
