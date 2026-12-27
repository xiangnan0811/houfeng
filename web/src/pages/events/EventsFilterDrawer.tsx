import { useId, useState, type FormEvent } from 'react'

import { Button, Input, Modal, SegmentedControl } from '../../components/atoms'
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

const pad2 = (n: number) => String(n).padStart(2, '0')
function displayLocalTime(raw: string): string {
  if (!raw) return '未设置'
  const ms = Date.parse(raw)
  if (!Number.isFinite(ms)) return raw
  const d = new Date(ms)
  return `${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}`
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
    <Modal
      open={open}
      onClose={onClose}
      title="事件筛选"
      ariaLabel="事件高级筛选"
      contentClassName="hf-sheet"
      size="md"
      footer={
        <>
          <Button type="button" variant="ghost" onClick={onReset}>重置筛选</Button>
          <Button type="button" variant="secondary" onClick={onClose}>关闭</Button>
          <Button type="submit" form="ev-filter-drawer-form" variant="primary">应用筛选</Button>
        </>
      }
    >
      <form id="ev-filter-drawer-form" className="ev-drawer-form" onSubmit={handleSubmit}>
        <div className="ev-drawer-group">
          <span className="ev-drawer-label">时间范围</span>
          <SegmentedControl<TimeRange>
            label="事件时间范围"
            value={filters.time_range}
            onChange={onTimeRangeChange}
            items={TIME_RANGE_TABS}
          />
        </div>

        {customRange ? (
          <div className="ev-drawer-dates">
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
        ) : null}

        <div className="ev-drawer-selects">
          <FilterSelect
            label="对象类型"
            value={filters.object_type || null}
            options={OBJECT_TYPE_OPTIONS}
            onChange={(value) =>
              onFilterChange('object_type', value === 'monitoring_instance' || value === 'target' ? value : '')
            }
          />
          <FilterSelect
            label="严重度"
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
        </div>

        {filters.object_id ? (
          <div className="ev-drawer-row">
            <FilterChip
              label={`对象 ID: ${filters.object_id}`}
              onRemove={() => onFilterChange('object_id', '')}
            />
          </div>
        ) : null}

        <div className="ev-drawer-inputs">
          <Input
            label="关键词"
            placeholder="搜索摘要或异常类别…"
            value={filters.keyword}
            onChange={(e) => onFilterChange('keyword', e.target.value)}
          />
          <Input
            label="标签"
            placeholder="例如 DE、核心"
            value={filters.label}
            onChange={(e) => onFilterChange('label', e.target.value)}
          />
        </div>

        <div className="ev-drawer-toggles">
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
  const [editing, setEditing] = useState(Boolean(value))
  const localValue = toDatetimeLocalValue(value)
  const instants = disabled ? [] : localWallInstants(localValue)
  const [earlier, later] = instants
  const occurrence: Occurrence = later && Date.parse(value) === later.getTime() ? 'later' : 'earlier'

  return (
    <div className="input-field">
      <label className="input-field__label" htmlFor={inputId}>
        {label}
      </label>
      {editing ? (
        <input
          id={inputId}
          className="input mono"
          type="datetime-local"
          step="0.001"
          value={localValue}
          disabled={disabled}
          onBlur={() => { if (!value) setEditing(false) }}
          onChange={(e) => onChange(resolveEditedLocalValue(e.target.value, value))}
        />
      ) : (
        <button
          id={inputId}
          type="button"
          className="input ev-date-trigger mono"
          disabled={disabled}
          onClick={() => setEditing(true)}
        >
          {displayLocalTime(value)}
        </button>
      )}
      {earlier && later ? (
        <div className="ev-dst-pick">
          <span className="hf-note">夏令时切换导致该时刻出现两次，请选择：</span>
          <SegmentedControl<Occurrence>
            label={`${label}对应时刻`}
            value={occurrence}
            onChange={(next) => onChange(formatWallWithOffset(localValue, next === 'later' ? later : earlier))}
            items={[
              { value: 'earlier', label: `较早（${offsetLabel(earlier)}）` },
              { value: 'later', label: `较晚（${offsetLabel(later)}）` },
            ]}
          />
        </div>
      ) : null}
    </div>
  )
}
