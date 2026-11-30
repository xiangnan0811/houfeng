import { useState } from 'react'

import { ActionConfirmationModal } from '../../components/ActionConfirmationModal'
import { Modal } from '../../components/atoms'
import type { MonitoringInstanceCommand } from '../../config/commands'
import type { MonitoringInstanceRecord } from '../../lib/types'
import { MonitoringInstanceCommandResult } from './MonitoringInstanceCommandResult'

export type MonitoringInstanceCommandDrawerMode = 'execute' | 'result'

type MonitoringInstanceCommandDrawerProps = {
  monitoringInstance: MonitoringInstanceRecord
  open: boolean
  /** `result` 只展示最近命令结果，不渲染任何下发控件。 */
  mode: MonitoringInstanceCommandDrawerMode
  commands: MonitoringInstanceCommand[]
  commandLabels: Record<string, string>
  submitting: boolean
  error: string | null
  pollError?: string | null
  onRetryPoll?: () => void
  onClose: () => void
  onExecute: (commandId: string, options?: { confirmedSensitive?: boolean }) => void
}

export function MonitoringInstanceCommandDrawer({
  monitoringInstance,
  open,
  mode,
  commands,
  commandLabels,
  submitting,
  error,
  pollError = null,
  onRetryPoll,
  onClose,
  onExecute,
}: MonitoringInstanceCommandDrawerProps) {
  const [pendingSensitiveCommand, setPendingSensitiveCommand] = useState<MonitoringInstanceCommand | null>(null)
  const executable = mode === 'execute'
  const commandPending = submitting || monitoringInstance.last_action?.status === 'pending'

  function handleCommandClick(command: MonitoringInstanceCommand) {
    if (!executable) return
    if (command.sensitivity === 'sensitive') {
      setPendingSensitiveCommand(command)
      return
    }
    onExecute(command.id)
  }

  function handleConfirmSensitiveCommand() {
    if (!pendingSensitiveCommand || !executable) {
      setPendingSensitiveCommand(null)
      return
    }
    const commandID = pendingSensitiveCommand.id
    setPendingSensitiveCommand(null)
    onExecute(commandID, { confirmedSensitive: true })
  }

  return (
    <>
      <Modal
        open={open}
        onClose={onClose}
        title={executable ? '执行命令' : '最近命令结果'}
        ariaLabel={executable ? '执行命令抽屉' : '最近命令结果抽屉'}
        size="md"
      >
        <div className="monitoring-detail-commands">
          {executable ? (
            <>
              <p className="monitoring-detail-dialog__subject">
                命令由 agent 编译期白名单执行，不接受自定义参数。
              </p>
              <div className="monitoring-detail-commands__list">
                {commands.map((command) => (
                  <button
                    key={command.id}
                    className="monitoring-detail-commands__item"
                    disabled={commandPending}
                    onClick={() => handleCommandClick(command)}
                  >
                    <span className="monitoring-detail-commands__name">
                      {command.name}
                      {command.sensitivity === 'sensitive' ? (
                        <span className="monitoring-detail-commands__sensitive">敏感</span>
                      ) : null}
                    </span>
                    <span className="monitoring-detail-commands__desc">{command.description}</span>
                  </button>
                ))}
              </div>
            </>
          ) : (
            <p className="monitoring-detail-dialog__subject">
              仅查看最近一次命令的执行结果；此处不下发新命令。
            </p>
          )}

          {error ? (
            <p className="monitoring-detail-commands__error" role="alert">
              {error}
            </p>
          ) : null}
          {pollError ? (
            <p className="monitoring-detail-commands__error" role="status">
              {pollError}
              {onRetryPoll ? (
                <button type="button" className="btn sm ghost" onClick={onRetryPoll}>重试</button>
              ) : null}
            </p>
          ) : null}

          {monitoringInstance.last_action ? (
            <MonitoringInstanceCommandResult action={monitoringInstance.last_action} labels={commandLabels} />
          ) : executable ? null : (
            <p className="monitoring-detail-dialog__subject">暂无命令结果。</p>
          )}
        </div>
      </Modal>

      <ActionConfirmationModal
        open={executable && pendingSensitiveCommand != null}
        title="确认执行敏感命令"
        current={pendingSensitiveCommand?.name ?? ''}
        result="等待 agent 执行"
        impact="该命令的输出可能包含服务、进程、日志或容器等运行细节。"
        unchanged="命令仍由 agent 编译期白名单执行，不接受自定义参数。"
        confirmLabel="确认执行"
        disabled={submitting}
        onCancel={() => setPendingSensitiveCommand(null)}
        onConfirm={handleConfirmSensitiveCommand}
      />
    </>
  )
}
