import { fireEvent, render, screen, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import { COMMAND_LABELS, COMMAND_LIST } from '../../config/commands'
import type { MonitoringInstanceRecord } from '../../lib/types'
import { MonitoringInstanceCommandDrawer, type MonitoringInstanceCommandDrawerMode } from './MonitoringInstanceCommandDrawer'
import { monitoringInstanceCommandsExecutable } from './monitoringDetailHelpers'

function record(overrides: Partial<MonitoringInstanceRecord> = {}): MonitoringInstanceRecord {
  return {
    monitoring_instance_id: 'mi_drawer',
    display_name: 'Drawer Edge',
    lifecycle_status: '已接入',
    monitoring_status: '启用',
    binding_status: '已绑定',
    vps_lifecycle_status: 'active',
    archived_at: null,
    last_action: {
      action_id: 'act_1',
      command_id: 'uptime',
      status: 'done',
      exit_code: 0,
      stdout: 'up 1 day',
      completed_at: '2026-06-25T12:00:00Z',
    },
    ...overrides,
  } as MonitoringInstanceRecord
}

function renderDrawer(mode: MonitoringInstanceCommandDrawerMode, overrides: Partial<MonitoringInstanceRecord> = {}) {
  const onExecute = vi.fn()
  render(
    <MonitoringInstanceCommandDrawer
      monitoringInstance={record(overrides)}
      open
      mode={mode}
      commands={COMMAND_LIST}
      commandLabels={COMMAND_LABELS}
      submitting={false}
      error={null}
      onClose={vi.fn()}
      onExecute={onExecute}
    />,
  )
  return onExecute
}

describe('MonitoringInstanceCommandDrawer', () => {
  it('renders only the latest result in result mode', () => {
    renderDrawer('result')

    const drawer = screen.getByRole('dialog', { name: '最近命令结果抽屉' })
    expect(within(drawer).getByText(/up 1 day/)).toBeInTheDocument()
    expect(within(drawer).getAllByRole('button').map((button) => button.getAttribute('aria-label'))).toEqual(['关闭'])
  })

  it('states that no result exists yet in result mode without a last action', () => {
    renderDrawer('result', { last_action: null })

    expect(screen.getByRole('dialog', { name: '最近命令结果抽屉' })).toHaveTextContent('暂无命令结果。')
  })

  it('keeps sensitive confirmation and execution in execute mode', () => {
    const onExecute = renderDrawer('execute')
    const sensitive = COMMAND_LIST.find((command) => command.sensitivity === 'sensitive')
    const standard = COMMAND_LIST.find((command) => command.sensitivity !== 'sensitive')
    expect(sensitive).toBeDefined()
    expect(standard).toBeDefined()

    const drawer = screen.getByRole('dialog', { name: '执行命令抽屉' })
    fireEvent.click(within(drawer).getByRole('button', { name: new RegExp(`^${standard!.name}`) }))
    expect(onExecute).toHaveBeenCalledWith(standard!.id)

    fireEvent.click(within(drawer).getByRole('button', { name: new RegExp(`^${sensitive!.name}`) }))
    fireEvent.click(screen.getByRole('button', { name: '确认执行' }))
    expect(onExecute).toHaveBeenLastCalledWith(sensitive!.id, { confirmedSensitive: true })
  })
})

describe('monitoringInstanceCommandsExecutable', () => {
  it.each([
    ['active', {}, false, true],
    ['read-only preview', {}, true, false],
    ['retired', { lifecycle_status: '已退役' as const }, false, false],
    ['archived by timestamp', { archived_at: '2026-06-26T00:00:00Z' }, false, false],
    ['archived via VPS', { vps_lifecycle_status: 'archived' as const }, false, false],
  ])('returns the eligibility for a %s instance', (_label, overrides, readOnly, expected) => {
    expect(monitoringInstanceCommandsExecutable(record(overrides), readOnly)).toBe(expected)
  })
})
