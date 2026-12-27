import { useState } from 'react'
import { Button, Modal, Select } from '../../components/atoms'
import { FilterChip } from '../../components/filters'
import { Icon } from '../../ui'
import {
  MONITORING_INSTANCE_HEALTH_STATUS_FILTER_OPTIONS,
  MONITORING_INSTANCE_LIFECYCLE_FILTER_OPTIONS,
  MONITORING_INSTANCE_RUN_STATUS_FILTER_OPTIONS,
} from './monitoringHelpers'
import type { MonitoringInstanceFilterOption, MonitoringInstanceFilterState } from './types'

type Single = Exclude<keyof MonitoringInstanceFilterState, 'labels'>
type Props = {
  value: MonitoringInstanceFilterState
  options: Record<'group' | 'region' | 'city' | 'provider' | 'labels', MonitoringInstanceFilterOption[]>
  active: boolean
  disabled: boolean
  onChange: (next: MonitoringInstanceFilterState) => void
  onClear: () => void
}

function withActiveOption(
  options: ReadonlyArray<MonitoringInstanceFilterOption>,
  current: string | null,
): ReadonlyArray<MonitoringInstanceFilterOption> {
  if (!current || options.some((option) => option.value === current)) return options
  return [...options, { value: current, label: current }]
}

/** 一个按钮收起全部维度；生效的条件以标签留在工具行下方，随手可去。 */
export function FleetFilters({ value, options, active, disabled, onChange, onClear }: Props) {
  const [open, setOpen] = useState(false)
  const fields: Array<{
    key: Single
    label: string
    chipLabel: string
    options: ReadonlyArray<MonitoringInstanceFilterOption>
  }> = [
    { key: 'health', label: '健康', chipLabel: '健康状态', options: MONITORING_INSTANCE_HEALTH_STATUS_FILTER_OPTIONS },
    { key: 'runStatus', label: '运行', chipLabel: '运行状态', options: MONITORING_INSTANCE_RUN_STATUS_FILTER_OPTIONS },
    { key: 'lifecycle', label: '接入阶段', chipLabel: '接入阶段', options: MONITORING_INSTANCE_LIFECYCLE_FILTER_OPTIONS },
    { key: 'group', label: '分组', chipLabel: '分组', options: options.group },
    { key: 'region', label: '地区', chipLabel: '地区', options: options.region },
    { key: 'city', label: '城市', chipLabel: '城市', options: options.city },
    { key: 'provider', label: '供应商', chipLabel: '供应商', options: options.provider },
  ]
  const count = fields.filter((field) => value[field.key]).length + value.labels.length
  const labelChoices = (() => {
    const merged = [...options.labels]
    for (const label of value.labels) {
      if (!merged.some((option) => option.value === label)) {
        merged.push({ value: label, label })
      }
    }
    return merged
  })()
  const toggleLabel = (label: string) => {
    if (disabled) return
    onChange({
      ...value,
      labels: value.labels.includes(label)
        ? value.labels.filter((item) => item !== label)
        : [...value.labels, label],
    })
  }

  return (
    <>
      <button
        type="button"
        className={`btn md secondary${count ? ' fl-on' : ''}`}
        disabled={disabled}
        aria-haspopup="dialog"
        aria-expanded={open}
        onClick={() => setOpen(true)}
      >
        <Icon name="filter" size={15} />
        筛选{count ? ` ${count}` : ''}
      </button>
      {active ? (
        <div className="fl-chips">
          {fields.map((field) =>
            value[field.key] ? (
              <FilterChip
                key={field.key}
                label={`${field.chipLabel}: ${value[field.key]}`}
                onRemove={() => {
                  if (!disabled) onChange({ ...value, [field.key]: null })
                }}
              />
            ) : null,
          )}
          {value.labels.map((label) => (
            <FilterChip
              key={label}
              label={`标签: ${label}`}
              onRemove={() => toggleLabel(label)}
            />
          ))}
          <button
            type="button"
            className="filter-bar__clear"
            disabled={disabled}
            onClick={onClear}
          >
            清空筛选
          </button>
        </div>
      ) : null}
      <Modal
        open={open}
        onClose={() => setOpen(false)}
        title="筛选监控实例"
        contentClassName="hf-sheet fl-sheet"
        footer={
          <>
            <Button variant="ghost" disabled={!active || disabled} onClick={onClear}>
              清空筛选
            </Button>
            <Button onClick={() => setOpen(false)}>完成</Button>
          </>
        }
      >
        <div className="fl-fields">
          {fields.map((field) => {
            const choices = withActiveOption(field.options, value[field.key])
            return choices.length <= 5 && choices.length > 0 ? (
              <fieldset key={field.key} disabled={disabled}>
                <legend>{field.label}</legend>
                <div className="fl-choice">
                  {choices.map((option) => (
                    <button
                      key={option.value}
                      type="button"
                      disabled={disabled}
                      aria-pressed={value[field.key] === option.value}
                      onClick={() =>
                        onChange({
                          ...value,
                          [field.key]: value[field.key] === option.value ? null : option.value,
                        })
                      }
                    >
                      {option.label}
                    </button>
                  ))}
                </div>
              </fieldset>
            ) : (
              <Select
                key={field.key}
                label={field.label}
                disabled={disabled}
                value={value[field.key] ?? ''}
                onChange={(event) => onChange({ ...value, [field.key]: event.target.value || null })}
              >
                <option value="">全部</option>
                {choices.map((option) => (
                  <option key={option.value} value={option.value}>
                    {option.label}
                  </option>
                ))}
              </Select>
            )
          })}
          <fieldset disabled={disabled}>
            <legend>标签（同时满足）</legend>
            {labelChoices.length ? (
              <div className="fl-choice">
                {labelChoices.map((option) => (
                  <button
                    key={option.value}
                    type="button"
                    disabled={disabled}
                    aria-pressed={value.labels.includes(option.value)}
                    onClick={() => toggleLabel(option.value)}
                  >
                    {option.label}
                  </button>
                ))}
              </div>
            ) : (
              <p className="hf-note">还没有标签</p>
            )}
          </fieldset>
        </div>
      </Modal>
    </>
  )
}
