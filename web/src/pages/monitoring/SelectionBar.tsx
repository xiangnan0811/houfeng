import { useState, type ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { ActionConfirmationModal } from '../../components/ActionConfirmationModal'
import { Button, Modal } from '../../components/atoms'
import { COMMAND_LIST, type MonitoringInstanceCommand } from '../../config/commands'
import { READ_ONLY_PREVIEW } from '../../lib/readOnlyPreview'
import { Icon, Menu, type MenuGroup } from '../../ui'

type Props = {
  selectedCount: number
  confirmedBatchCount: number
  batchSubmitting: boolean
  batchError: string | null
  commandOpen: boolean
  commandID: string
  pendingBatchAction: string | null
  navigationLocked: boolean
  compareHref: string
  compareState: object
  onBatchAction: (action: string) => void
  onCommandOpenChange: (open: boolean) => void
  onCommandIDChange: (commandID: string) => void
  onExecuteBatchCommand: (commandId: string, options?: { confirmedSensitive?: boolean }) => void
  onConfirmBatchPause: () => void
  pauseSharedContent?: ReactNode
  onCancelBatchPause: () => void
  onClear: () => void
}

/** 选中主机后贴底出现的操作坞；与主内容区对齐，不遮挡侧栏，也承载所有批量弹窗。 */
export function SelectionBar({
  selectedCount,
  confirmedBatchCount,
  batchSubmitting,
  batchError,
  commandOpen,
  commandID,
  pendingBatchAction,
  navigationLocked,
  compareHref,
  compareState,
  onBatchAction,
  onCommandOpenChange,
  onCommandIDChange,
  onExecuteBatchCommand,
  onConfirmBatchPause,
  pauseSharedContent,
  onCancelBatchPause,
  onClear,
}: Props) {
  const [sensitive, setSensitive] = useState<MonitoringInstanceCommand | null>(null)
  const locked = batchSubmitting || navigationLocked
  const closeCommands = () => {
    if (batchSubmitting) return
    setSensitive(null)
    onCommandOpenChange(false)
    onCommandIDChange('')
  }
  const run = (action: string) => () => {
    onBatchAction(action)
  }

  const menuGroups: MenuGroup[] = [
    {
      label: '运行',
      items: [
        { label: '进入维护', icon: 'wrench', onSelect: run('enter-maintenance') },
        { label: '退出维护', icon: 'check', onSelect: run('exit-maintenance') },
        { label: '暂停监控', icon: 'pause', onSelect: run('pause') },
        { label: '恢复监控', icon: 'play', onSelect: run('resume') },
      ],
    },
    {
      label: 'Agent',
      items: [
        { label: '执行命令…', icon: 'terminal', onSelect: () => onCommandOpenChange(true) },
        !READ_ONLY_PREVIEW && { label: '在线升级 agent…', icon: 'arrowUp', onSelect: run('agent-upgrade') },
      ],
    },
    ...(selectedCount === 2 && !locked
      ? [{ label: '分析', items: [{ label: '对比', icon: 'compare' as const, to: compareHref, state: compareState }] }]
      : []),
  ]

  const showDock = selectedCount > 0 || batchSubmitting

  return (
    <>
      {showDock ? (
        <div className="fl-bar-dock">
          <div className="fl-bar" role="region" aria-label="批量操作">
            {batchSubmitting ? (
              <span className="fl-bar__status" role="status">
                <Icon name="refresh" size={14} className="fl-turning" />
                批量操作中…
              </span>
            ) : (
              <strong className="fl-bar__count">已选 {selectedCount} 台</strong>
            )}
            {selectedCount > 0 ? (
              <>
                <span className="fl-bar__sep" aria-hidden="true" />
                {selectedCount === 2 && !locked ? (
                  <Link className="btn sm secondary" to={compareHref} state={compareState}>
                    <Icon name="compare" size={14} />
                    对比
                  </Link>
                ) : (
                  <button
                    type="button"
                    className="btn sm ghost fl-bar__compare-disabled"
                    disabled
                    title="请勾选 2 台监控实例进行对比"
                  >
                    <Icon name="compare" size={14} />
                    对比
                  </button>
                )}
                <Menu
                  label="批量操作"
                  ariaLabel="批量操作"
                  size="sm"
                  disabled={locked}
                  groups={menuGroups}
                />
              </>
            ) : null}
            <button
              type="button"
              className="hf-tool"
              aria-label="取消选择"
              title="取消选择"
              disabled={locked}
              onClick={onClear}
            >
              <Icon name="x" size={14} />
            </button>
          </div>
        </div>
      ) : null}

      <Modal
        open={commandOpen}
        onClose={closeCommands}
        title="下发命令到已选监控实例"
        ariaLabel="批量执行命令"
        size="lg"
        persistent={batchSubmitting}
        closeDisabled={batchSubmitting}
        footer={
          <Button variant="secondary" disabled={batchSubmitting} onClick={closeCommands}>
            取消
          </Button>
        }
      >
        <div className="hf-commands">
          <p>
            将对确认时选中的 {confirmedBatchCount} 个监控实例下发命令。命令由 agent 编译期白名单执行，不接受自定义参数。
          </p>
          <div className="hf-commands__list">
            {COMMAND_LIST.map((command) => (
              <button
                key={command.id}
                type="button"
                aria-pressed={command.id === commandID}
                disabled={batchSubmitting}
                onClick={() => {
                  onCommandIDChange(command.id)
                  if (command.sensitivity === 'sensitive') {
                    setSensitive(command)
                  } else {
                    onExecuteBatchCommand(command.id)
                  }
                }}
              >
                <code>
                  {command.name}
                  {command.sensitivity === 'sensitive' ? <em>敏感</em> : null}
                </code>
                <small>{command.description}</small>
              </button>
            ))}
          </div>
        </div>
      </Modal>

      {sensitive ? (
        <ActionConfirmationModal
          open
          title={`确认批量执行 ${sensitive.name}`}
          current={`将对确认时选中的 ${confirmedBatchCount} 个监控实例执行 ${sensitive.name}。`}
          result="操作后：center 会把该白名单命令下发到已选实例的 agent。"
          impact={sensitive.description}
          unchanged="命令仍由 agent 编译期白名单执行，不接受自定义参数。"
          confirmLabel="确认下发"
          disabled={batchSubmitting}
          cancelDisabled={batchSubmitting}
          closeDisabled={batchSubmitting}
          onConfirm={() => {
            const command = sensitive
            setSensitive(null)
            onExecuteBatchCommand(command.id, { confirmedSensitive: true })
          }}
          onCancel={() => {
            if (!batchSubmitting) setSensitive(null)
          }}
        />
      ) : null}

      {pendingBatchAction === 'pause' ? (
        <ActionConfirmationModal
          open
          title="确认批量暂停监控实例监控"
          current={`将对确认时选中的 ${confirmedBatchCount} 个监控实例执行暂停操作。`}
          result="操作后：所有已选监控实例的监控运行状态变为暂停。"
          impact="会停止主机指标采集，并停止这些监控实例承担的探针执行。趋势图会从此开始出现数据空档。"
          unchanged="不会删除历史事件、观测记录或 agent 绑定关系。"
          confirmLabel="确认批量暂停监控"
          error={batchError}
          disabled={batchSubmitting}
          cancelDisabled={batchSubmitting}
          closeDisabled={batchSubmitting}
          onConfirm={onConfirmBatchPause}
          onCancel={onCancelBatchPause}
        >
          {pauseSharedContent}
        </ActionConfirmationModal>
      ) : null}
    </>
  )
}
