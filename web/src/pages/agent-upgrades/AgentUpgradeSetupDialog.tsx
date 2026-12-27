import { useEffect, useRef, useState } from 'react'

import { Button, Modal, MonoDigits } from '../../components/atoms'
import {
  classifyAgentUpgradeError,
  issueAgentUpgradeSetupCommand,
  type AgentReleaseSourceState,
  type AgentUpgradeSetupCommand,
} from '../../lib/agentUpgradeApi'
import { ApiError } from '../../lib/apiRequest'
import { useCopyToClipboard } from '../../lib/useCopyToClipboard'
import { Icon, Notice } from '../../ui'
import { AgentReleaseSourceControl, type AgentReleaseSourcePending } from './AgentReleaseSourceControl'
import { isCommandSuperseded } from './agentUpgradePresentation'
import { formatFullTime, formatShortTime } from './waveTrackModel'
import './agent-upgrades.css'

export type AgentUpgradeSetupDialogProps = {
  open: boolean
  instanceId: string
  displayName: string
  onClose: () => void
}

type SetupFailure = { message: string; retryable: boolean }
type CopyStatus = 'idle' | 'auto-copied' | 'auto-failed' | 'copied' | 'select-to-copy'

type SetupState = {
  issue: AgentUpgradeSetupCommand | null
  busy: boolean
  failure: SetupFailure | null
  expired: boolean
  hidden: boolean
  copyStatus: CopyStatus
  sourceChanged: boolean
  staleClipboard: boolean
}

const INITIAL_STATE: SetupState = {
  issue: null,
  busy: false,
  failure: null,
  expired: false,
  hidden: false,
  copyStatus: 'idle',
  sourceChanged: false,
  staleClipboard: false,
}

const MAX_TIMER_MS = 2 ** 31 - 1

const SETUP_STEPS = [
  '生成含短期授权的准备命令',
  '在该主机的 root 或 sudo shell 粘贴执行一次',
  '主机回报后，在“在线升级 agent…”中预览并创建批次',
]

function describeSetupError(error: unknown): SetupFailure {
  if (error instanceof ApiError && error.code === 'upgrade_setup_https_required') {
    return {
      message: 'Center 公开地址不是 HTTPS，不能为主机自动授权在线升级，未生成命令。',
      retryable: false,
    }
  }
  const failure = classifyAgentUpgradeError(error)
  switch (failure.kind) {
    case 'conflict':
      return {
        message: 'Center 判定该实例当前不能准备在线升级（例如未接入、已暂停、没有完整会话或所属 VPS 非管理中），未生成命令。',
        retryable: true,
      }
    case 'not_found':
      return { message: '监控实例不存在，未生成命令。', retryable: false }
    case 'forbidden':
      return { message: failure.message, retryable: false }
    case 'network':
      return { message: '网络请求未完成，未收到命令。可重新生成。', retryable: true }
    default:
      return { message: failure.message, retryable: true }
  }
}

export function AgentUpgradeSetupDialog(props: AgentUpgradeSetupDialogProps) {
  if (!props.open) return null
  return <AgentUpgradeSetupDialogBody key={props.instanceId} {...props} />
}

function AgentUpgradeSetupDialogBody({ instanceId, displayName, onClose }: AgentUpgradeSetupDialogProps) {
  const { copy, copied } = useCopyToClipboard()
  const [state, setState] = useState<SetupState>(INITIAL_STATE)
  const [sourcePending, setSourcePending] = useState<AgentReleaseSourcePending>('idle')
  const policyRevisionRef = useRef(-1)
  const requestRef = useRef(0)
  const busyRef = useRef(false)
  const mountedRef = useRef(true)
  const commandTextRef = useRef<HTMLElement>(null)
  const commandBoxRef = useRef<HTMLDivElement>(null)
  const copyButtonRef = useRef<HTMLButtonElement>(null)
  const revealButtonRef = useRef<HTMLButtonElement>(null)
  const generateButtonRef = useRef<HTMLButtonElement>(null)
  const pendingFocusRef = useRef<'reveal' | 'copy' | 'generate' | null>(null)

  useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
      requestRef.current += 1
    }
  }, [])

  useEffect(() => {
    const target = pendingFocusRef.current
    if (!target) return
    pendingFocusRef.current = null
    if (target === 'reveal') revealButtonRef.current?.focus()
    else if (target === 'copy') copyButtonRef.current?.focus()
    else if (target === 'generate') generateButtonRef.current?.focus()
  }, [state.hidden, state.expired])

  // Expiry timer for the live grant
  useEffect(() => {
    const expiresAt = state.issue?.expires_at
    if (!expiresAt || state.expired) return
    const target = Date.parse(expiresAt)
    if (!Number.isFinite(target)) return
    let timer = 0
    const schedule = () => {
      const remaining = target - Date.now()
      if (remaining <= 0) {
        if (commandBoxRef.current?.contains(document.activeElement)) {
          pendingFocusRef.current = 'generate'
        }
        setState((current) => (current.issue?.expires_at === expiresAt ? { ...current, expired: true } : current))
        return
      }
      timer = window.setTimeout(schedule, Math.min(remaining, MAX_TIMER_MS))
    }
    schedule()
    return () => window.clearTimeout(timer)
  }, [state.issue?.expires_at, state.expired])

  async function generate() {
    if (busyRef.current || sourcePending !== 'idle') return
    busyRef.current = true
    const requestId = ++requestRef.current
    setState((current) => ({ ...current, busy: true, failure: null, sourceChanged: false, staleClipboard: false }))
    const live = () => mountedRef.current && requestRef.current === requestId
    try {
      const issued = await issueAgentUpgradeSetupCommand(instanceId)
      if (!live()) return
      if (
        issued.release_source_revision !== null
        && policyRevisionRef.current > issued.release_source_revision
      ) {
        setState({ ...INITIAL_STATE, sourceChanged: true })
        return
      }
      const alreadyExpired = Number.isFinite(Date.parse(issued.expires_at)) && Date.parse(issued.expires_at) <= Date.now()
      const autoCopied = !alreadyExpired && (await copy(issued.command))
      if (!live()) return
      if (
        issued.release_source_revision !== null
        && policyRevisionRef.current > issued.release_source_revision
      ) {
        setState({ ...INITIAL_STATE, sourceChanged: true, staleClipboard: autoCopied })
        return
      }
      setState({
        issue: issued,
        busy: false,
        failure: null,
        expired: alreadyExpired,
        hidden: false,
        copyStatus: alreadyExpired ? 'idle' : autoCopied ? 'auto-copied' : 'auto-failed',
        sourceChanged: false,
        staleClipboard: false,
      })
    } catch (error: unknown) {
      if (!live()) return
      setState((current) => ({ ...current, busy: false, failure: describeSetupError(error), copyStatus: 'idle' }))
    } finally {
      if (requestRef.current === requestId) busyRef.current = false
    }
  }

  function copySelectedCommand() {
    const node = commandTextRef.current
    const selection = window.getSelection()
    if (!node || !selection) return false
    const range = document.createRange()
    range.selectNodeContents(node)
    selection.removeAllRanges()
    selection.addRange(range)
    let ok = false
    try {
      ok = typeof document.execCommand === 'function' && document.execCommand('copy')
    } catch {
      ok = false
    }
    if (ok) selection.removeAllRanges()
    return ok
  }

  async function copyManually(command: string) {
    const ok = (await copy(command)) || copySelectedCommand()
    if (!mountedRef.current) return
    setState((current) =>
      current.issue?.command === command && !current.expired && !current.hidden
        ? { ...current, copyStatus: ok ? 'copied' : 'select-to-copy' }
        : current,
    )
  }

  function handlePolicy(next: AgentReleaseSourceState, cause: 'read' | 'save') {
    policyRevisionRef.current = Math.max(policyRevisionRef.current, next.revision)
    setState((current) => (
      current.issue && isCommandSuperseded(current.issue.release_source_revision, next.revision, cause)
        ? {
            ...INITIAL_STATE,
            busy: current.busy,
            failure: current.failure,
            sourceChanged: true,
            staleClipboard: current.staleClipboard || (current.copyStatus !== 'idle' && current.copyStatus !== 'auto-failed'),
          }
        : current
    ))
  }

  const savingSource = sourcePending === 'saving'
  function requestClose() {
    if (!busyRef.current && !savingSource) onClose()
  }

  const { issue, busy, failure, expired, hidden, copyStatus, sourceChanged, staleClipboard } = state
  const blocked = failure !== null && !failure.retryable
  const showCommand = issue !== null && !expired && !hidden

  return (
    <Modal
      open
      title={`准备在线升级 · ${displayName}`}
      titleHeading="h2"
      contentClassName="hf-sheet"
      size="lg"
      persistent={busy || savingSource}
      onClose={requestClose}
      footer={
        <div className="up-setup__footer">
          {failure ? (
            <span role="alert" className="up-setup__footer-msg">
              <MonoDigits>{failure.message}</MonoDigits>
            </span>
          ) : sourcePending !== 'idle' ? (
            <span className="up-setup__footer-note">
              {savingSource ? '正在保存下载来源…' : '请先保存或撤销下载来源修改。'}
            </span>
          ) : null}
          <Button
            ref={generateButtonRef}
            variant={issue ? 'secondary' : 'primary'}
            size="md"
            disabled={busy || blocked || sourcePending !== 'idle'}
            onClick={() => void generate()}
          >
            {busy ? '正在生成…' : issue ? '重新生成准备命令' : '生成准备命令'}
          </Button>
          {issue ? (
            <Button variant="primary" size="md" disabled={busy || savingSource} onClick={requestClose}>
              完成
            </Button>
          ) : null}
        </div>
      }
    >
      <div className="up-setup">
        <ol className="up-setup__steps">
          {SETUP_STEPS.map((step, idx) => (
            <li key={step}>
              <span className="up-setup__step-num">{idx + 1}</span>
              <span>{step}</span>
            </li>
          ))}
        </ol>

        <Notice tone="alert">
          命令含短期授权，切勿写入工单、聊天、日志或截图；过期后重新生成。仅安装在线升级助手并保留现有绑定。
        </Notice>

        <AgentReleaseSourceControl
          context="setup"
          instanceId={instanceId}
          disabled={busy}
          commandRevision={showCommand ? issue.release_source_revision : null}
          onPendingChange={setSourcePending}
          onPolicy={handlePolicy}
        />

        {sourceChanged ? (
          <Notice tone={staleClipboard ? 'critical' : 'alert'}>
            下载来源已更新，旧命令已移除，请重新生成。
            {staleClipboard ? '剪贴板中的旧命令已过时，请勿粘贴执行。' : null}
          </Notice>
        ) : null}

        {expired && issue ? (
          <Notice tone="critical">
            准备命令已于 <span className="mono">{formatShortTime(issue.expires_at)}</span> 过期并移除；如未执行请重新生成。
          </Notice>
        ) : null}

        {showCommand ? (
          <div ref={commandBoxRef} className="up-setup__cmd" aria-label="在线升级准备命令">
            {copyStatus === 'auto-copied' || copyStatus === 'copied' ? (
              <span className="hf-sub" role="status">
                {copyStatus === 'auto-copied' ? '已自动复制到剪贴板。' : '已复制到剪贴板。'}
              </span>
            ) : copyStatus === 'auto-failed' || copyStatus === 'select-to-copy' ? (
              <span className="up-cache__err" role="alert">
                {copyStatus === 'auto-failed' ? '自动复制失败，请手动复制。' : '命令已选中，请按 Ctrl+C / ⌘C 复制。'}
              </span>
            ) : null}

            <pre>
              <code ref={commandTextRef}>{issue.command}</code>
            </pre>

            <div className="up-setup__cmd-bar">
              <span title={formatFullTime(issue.expires_at)}>
                过期时间 <span className="mono">{formatShortTime(issue.expires_at)}</span>
              </span>
              <div className="hf-row">
                <Button
                  variant="ghost"
                  size="sm"
                  onClick={() => {
                    pendingFocusRef.current = 'reveal'
                    setState((c) => ({ ...c, hidden: true }))
                  }}
                >
                  已保存，隐藏命令
                </Button>
                <Button ref={copyButtonRef} variant="secondary" size="sm" onClick={() => void copyManually(issue.command)}>
                  <Icon name={copied ? 'check' : 'copy'} size={13} />
                  {copied ? '已复制' : '复制准备命令'}
                </Button>
              </div>
            </div>
          </div>
        ) : issue && hidden && !expired ? (
          <div className="up-setup__cmd">
            <div className="up-setup__cmd-bar">
              <span>准备命令已隐藏，关闭窗口后不会保留。</span>
              <Button
                ref={revealButtonRef}
                variant="secondary"
                size="sm"
                onClick={() => {
                  pendingFocusRef.current = 'copy'
                  setState((c) => ({ ...c, hidden: false }))
                }}
              >
                重新展开命令
              </Button>
            </div>
          </div>
        ) : null}
      </div>
    </Modal>
  )
}
