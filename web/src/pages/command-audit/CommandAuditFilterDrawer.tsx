import { useState, type FormEvent } from 'react'

import { Button, Input, Modal, Select } from '../../components/atoms'
import { COMMAND_OPTIONS } from '../../config/commands'
import type { CommandAuditFilters } from './types'

const WINDOW_OPTIONS = [
  { value: '30d', label: '最近 30 天' },
  { value: '24h', label: '最近 24 小时' },
  { value: '7d', label: '最近 7 天' },
  { value: 'all', label: '全部时间' },
  { value: 'custom', label: '自定义时间' },
]

const OUTCOME_OPTIONS = [
  { value: '', label: '全部结果' },
  { value: 'succeeded', label: '成功' },
  { value: 'failed', label: '失败' },
  { value: 'rejected', label: '已拒绝' },
  { value: 'dispatched', label: '已派发' },
  { value: 'queued', label: '已排队' },
  { value: 'cancelled', label: '已取消' },
]

const SENSITIVITY_OPTIONS = [
  { value: '', label: '全部级别' },
  { value: 'standard', label: '标准' },
  { value: 'sensitive', label: '敏感' },
]

type CommandAuditFilterDrawerProps = {
  open: boolean
  filters: CommandAuditFilters
  onChange: <K extends keyof CommandAuditFilters>(key: K, value: CommandAuditFilters[K]) => void
  onApply: () => void
  onReset: () => void
  onClose: () => void
}

const pad2 = (n: number) => String(n).padStart(2, '0')
function displayDateText(value: string): string {
  if (!value) return '选择时间'
  const ms = Date.parse(value)
  if (!Number.isFinite(ms)) return value
  const d = new Date(ms)
  return `${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}`
}

export function CommandAuditFilterDrawer({
  open,
  filters,
  onChange,
  onApply,
  onReset,
  onClose,
}: CommandAuditFilterDrawerProps) {
  const [editFrom, setEditFrom] = useState(Boolean(filters.started_from))
  const [editTo, setEditTo] = useState(Boolean(filters.started_to))

  function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    onApply()
  }

  return (
    <Modal
      open={open}
      onClose={onClose}
      title="命令审计筛选"
      ariaLabel="命令审计高级筛选"
      contentClassName="hf-sheet"
      size="md"
      footer={
        <>
          <Button type="button" variant="ghost" onClick={onReset}>重置</Button>
          <Button type="button" variant="secondary" onClick={onClose}>取消</Button>
          <Button type="submit" form="ca-filter-drawer-form" variant="primary">应用筛选</Button>
        </>
      }
    >
      <form id="ca-filter-drawer-form" className="ca-drawer-form" onSubmit={handleSubmit}>
        <Select
          label="时间范围"
          value={filters.window}
          options={WINDOW_OPTIONS}
          onChange={(event) => onChange('window', event.target.value as CommandAuditFilters['window'])}
        />

        {filters.window === 'custom' ? (
          <div className="ca-drawer-dates">
            <div className="input-field">
              <label className="input-field__label" htmlFor="ca-started-from">开始时间</label>
              {editFrom || filters.started_from ? (
                <input
                  id="ca-started-from"
                  className="input mono"
                  type="datetime-local"
                  value={filters.started_from}
                  onBlur={() => { if (!filters.started_from) setEditFrom(false) }}
                  onChange={(event) => onChange('started_from', event.target.value)}
                />
              ) : (
                <button
                  id="ca-started-from"
                  type="button"
                  className="input ca-date-btn mono"
                  onClick={() => setEditFrom(true)}
                >
                  {displayDateText(filters.started_from)}
                </button>
              )}
            </div>
            <div className="input-field">
              <label className="input-field__label" htmlFor="ca-started-to">结束时间</label>
              {editTo || filters.started_to ? (
                <input
                  id="ca-started-to"
                  className="input mono"
                  type="datetime-local"
                  value={filters.started_to}
                  onBlur={() => { if (!filters.started_to) setEditTo(false) }}
                  onChange={(event) => onChange('started_to', event.target.value)}
                />
              ) : (
                <button
                  id="ca-started-to"
                  type="button"
                  className="input ca-date-btn mono"
                  onClick={() => setEditTo(true)}
                >
                  {displayDateText(filters.started_to)}
                </button>
              )}
            </div>
          </div>
        ) : null}

        <Select
          label="命令"
          value={filters.command_id}
          options={COMMAND_OPTIONS}
          onChange={(event) => onChange('command_id', event.target.value)}
        />

        <div className="ca-drawer-pair">
          <Select
            label="结果"
            value={filters.outcome}
            options={OUTCOME_OPTIONS}
            onChange={(event) => onChange('outcome', event.target.value as CommandAuditFilters['outcome'])}
          />
          <Select
            label="敏感级别"
            value={filters.sensitivity}
            options={SENSITIVITY_OPTIONS}
            onChange={(event) => onChange('sensitivity', event.target.value as CommandAuditFilters['sensitivity'])}
          />
        </div>

        <Input
          label="监控实例"
          placeholder="名称或稳定 ID"
          value={filters.monitoring_instance}
          onChange={(event) => onChange('monitoring_instance', event.target.value)}
        />

        <Input
          label="操作者"
          placeholder="用户 ID、用户名或显示名"
          value={filters.actor}
          onChange={(event) => onChange('actor', event.target.value)}
        />

        <Input
          label="动作 ID"
          className="mono"
          placeholder="act_…"
          value={filters.action_id}
          onChange={(event) => onChange('action_id', event.target.value)}
        />
      </form>
    </Modal>
  )
}
