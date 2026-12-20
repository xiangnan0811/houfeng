import { useEffect, useRef, useState } from 'react'

import { Modal, MonoDigits, Timestamp } from '../../components/atoms'
import {
  classifyAgentUpgradeError,
  issueAgentUpgradeSetupCommand,
  type AgentReleaseSourceState,
  type AgentUpgradeSetupCommand,
} from '../../lib/agentUpgradeApi'
import { ApiError } from '../../lib/apiRequest'
import { useCopyToClipboard } from '../../lib/useCopyToClipboard'
import { AgentReleaseSourceControl, type AgentReleaseSourcePending } from './AgentReleaseSourceControl'
import { isCommandSuperseded } from './agentUpgradePresentation'
import '../monitoring-detail/MonitoringDetailWorkspace.css'
import './AgentUpgrade.css'

export type AgentUpgradeSetupDialogProps = {
  open: boolean
  instanceId: string
  displayName: string
  onClose: () => void
}

type SetupFailure = { message: string; retryable: boolean }

/** `auto-*` reports the copy made on generation; the rest report the operator's own copy button. */
type CopyStatus = 'idle' | 'auto-copied' | 'auto-failed' | 'copied' | 'select-to-copy'

type SetupState = {
  issue: AgentUpgradeSetupCommand | null
  busy: boolean
  failure: SetupFailure | null
  expired: boolean
  hidden: boolean
  copyStatus: CopyStatus
  /** Center reported a newer download source than the shown command was built from; the command was dropped. */
  sourceChanged: boolean
  /** The dropped command had already reached the clipboard, so the operator must not paste it. */
  staleClipboard: boolean
}

/** Control that takes focus after the focused one is removed (hide, re-expand, expiry). */
type FocusTarget = 'copy' | 'reveal' | 'regenerate'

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

/** setTimeout clamps longer delays to 1 ms; a grant is short-lived, so chain in bounded steps. */
const MAX_TIMER_MS = 2 ** 31 - 1

const setupSteps = [
  '生成准备命令',
  '在该主机的 root 或 sudo shell 粘贴执行一次',
  '主机回报后，在“在线升级 agent…”中预览并创建批次',
]

function describeSetupError(error: unknown): SetupFailure {
  if (error instanceof ApiError && error.code === 'upgrade_setup_https_required') {
    return {
      message: 'Center 公开地址不是 HTTPS，不能为主机自动授权在线升级，未生成命令。HTTP 接入的主机仍会正常同步，但不支持在线升级。',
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
  // Keyed per instance and unmounted on close: the command (a live grant) lives only in this dialog's memory.
  return <AgentUpgradeSetupDialogBody key={props.instanceId} {...props} />
}

function AgentUpgradeSetupDialogBody({ instanceId, displayName, onClose }: AgentUpgradeSetupDialogProps) {
  const { copy, copied } = useCopyToClipboard()
  const [state, setState] = useState<SetupState>(INITIAL_STATE)
  const [sourcePending, setSourcePending] = useState<AgentReleaseSourcePending>('idle')
  /** Highest policy revision Center has shown in this dialog; revisions only grow. */
  const policyRevisionRef = useRef(-1)
  const requestRef = useRef(0)
  const busyRef = useRef(false)
  const mountedRef = useRef(true)
  const commandRegionRef = useRef<HTMLDivElement>(null)
  const commandTextRef = useRef<HTMLElement>(null)
  const copyButtonRef = useRef<HTMLButtonElement>(null)
  const revealButtonRef = useRef<HTMLButtonElement>(null)
  const regenerateButtonRef = useRef<HTMLButtonElement>(null)
  const pendingFocusRef = useRef<FocusTarget | null>(null)

  useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
      requestRef.current += 1
    }
  }, [])

  // Runs after every commit: only moves focus when the focused control was just removed.
  useEffect(() => {
    const target = pendingFocusRef.current
    if (!target) return
    pendingFocusRef.current = null
    const active = document.activeElement
    if (active && active !== document.body && active.isConnected) return
    const control = { copy: copyButtonRef, reveal: revealButtonRef, regenerate: regenerateButtonRef }[target].current
    if (control && !control.disabled) control.focus()
    else regenerateButtonRef.current?.closest<HTMLElement>('[role="dialog"]')?.focus()
  })

  const expiresAt = state.expired ? null : state.issue?.expires_at ?? null
  useEffect(() => {
    if (!expiresAt) return
    const deadline = Date.parse(expiresAt)
    let timer: ReturnType<typeof setTimeout> | undefined
    const check = () => {
      const remaining = deadline - Date.now()
      if (remaining <= 0) {
        const active = document.activeElement
        if (commandRegionRef.current?.contains(active) || revealButtonRef.current === active) {
          pendingFocusRef.current = 'regenerate'
        }
        setState((current) => (current.issue?.expires_at === expiresAt ? { ...current, expired: true } : current))
        return
      }
      timer = setTimeout(check, Math.min(remaining, MAX_TIMER_MS))
    }
    check()
    return () => clearTimeout(timer)
  }, [expiresAt])

  async function generate() {
    if (busyRef.current || sourcePending !== 'idle') return
    const requestId = requestRef.current + 1
    requestRef.current = requestId
    busyRef.current = true
    setState((current) => ({ ...current, busy: true, failure: null }))
    const live = () => mountedRef.current && requestRef.current === requestId
    try {
      const issue = await issueAgentUpgradeSetupCommand(instanceId)
      if (!live()) return
      // A policy read that finished while this request was in flight may already be newer than the command.
      if (isCommandSuperseded(issue.release_source_revision, policyRevisionRef.current, 'read')) {
        setState((current) => ({ ...INITIAL_STATE, sourceChanged: true, staleClipboard: current.staleClipboard }))
        return
      }
      const copiedNow = await copy(issue.command)
      if (!live()) return
      // A newer read can also land while the clipboard write is pending; check again before showing it.
      if (isCommandSuperseded(issue.release_source_revision, policyRevisionRef.current, 'read')) {
        setState((current) => ({ ...INITIAL_STATE, sourceChanged: true, staleClipboard: current.staleClipboard || copiedNow }))
        return
      }
      setState({ ...INITIAL_STATE, issue, copyStatus: copiedNow ? 'auto-copied' : 'auto-failed' })
    } catch (error: unknown) {
      if (!live()) return
      setState((current) => ({ ...current, busy: false, failure: describeSetupError(error), copyStatus: 'idle' }))
    } finally {
      if (requestRef.current === requestId) busyRef.current = false
    }
  }

  /**
   * Selects the visible command (focus stays on the copy button) and tries the legacy copy command.
   * On failure the selection is left in place so Ctrl+C / ⌘C copies it.
   */
  function copySelectedCommand() {
    const node = commandTextRef.current
    const selection = window.getSelection()
    if (!node || !selection) return false
    const range = document.createRange()
    range.selectNodeContents(node)
    selection.removeAllRanges()
    selection.addRange(range)
    let copiedNow = false
    try {
      copiedNow = typeof document.execCommand === 'function' && document.execCommand('copy')
    } catch {
      copiedNow = false
    }
    if (copiedNow) selection.removeAllRanges()
    return copiedNow
  }

  async function copyManually(command: string) {
    const copiedNow = (await copy(command)) || copySelectedCommand()
    if (!mountedRef.current) return
    setState((current) =>
      current.issue?.command === command && !current.expired && !current.hidden
        ? { ...current, copyStatus: copiedNow ? 'copied' : 'select-to-copy' }
        : current,
    )
  }

  function setHidden(hidden: boolean) {
    pendingFocusRef.current = hidden ? 'reveal' : 'copy'
    setState((current) => ({ ...current, hidden }))
  }

  /** The shown command carries the source saved when it was issued; drop it once Center shows a newer one. */
  function handlePolicy(next: AgentReleaseSourceState, cause: 'read' | 'save') {
    policyRevisionRef.current = Math.max(policyRevisionRef.current, next.revision)
    setState((current) => (
      current.issue && isCommandSuperseded(current.issue.release_source_revision, next.revision, cause)
        ? {
            ...INITIAL_STATE,
            // A regeneration may be in flight; it still owns the busy state and will settle it.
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
      size="lg"
      persistent={busy || savingSource}
      onClose={requestClose}
      footer={
        <div className="monitoring-detail-drawer__footer">
          {failure ? (
            <p role="alert" className="monitoring-detail-drawer__error">
              <MonoDigits>{failure.message}</MonoDigits>
            </p>
          ) : null}
          {sourcePending !== 'idle' ? (
            <p className="agent-upgrade-quiet">{savingSource ? '正在保存下载来源…' : '先保存或撤销下载来源修改。'}</p>
          ) : null}
          <button
            ref={regenerateButtonRef}
            type="button"
            className={`btn md ${issue ? 'secondary' : 'primary'}`}
            disabled={busy || blocked || sourcePending !== 'idle'}
            onClick={() => void generate()}
          >
            {busy ? '正在生成…' : issue ? '重新生成准备命令' : '生成准备命令'}
          </button>
          {issue ? (
            <button type="button" className="btn md primary" disabled={busy || savingSource} onClick={requestClose}>
              完成
            </button>
          ) : null}
        </div>
      }
    >
      <div className="monitoring-detail-onboarding">
        <ol className="monitoring-detail-onboarding__steps">
          {setupSteps.map((step, index) => (
            <li key={step}>
              <span className="monitoring-detail-onboarding__index">{index + 1}</span>
              {step}
            </li>
          ))}
        </ol>
        <p className="monitoring-detail-onboarding__secret">
          这是一次性准备：命令为这台已接入的主机安装在线升级助手，并以主机签名完成登记；保留现有接入绑定，不新建监控实例，也无需另行配置密钥或环境变量。
          {' '}命令含短期授权，不要写入工单、聊天、日志或截图；过期后请重新生成。
        </p>

        <AgentReleaseSourceControl
          context="setup"
          instanceId={instanceId}
          disabled={busy}
          commandRevision={showCommand ? issue.release_source_revision : null}
          onPendingChange={setSourcePending}
          onPolicy={handlePolicy}
        />

        {sourceChanged ? (
          <p
            className={`monitoring-detail-onboarding__${staleClipboard ? 'status monitoring-detail-onboarding__status--error' : 'hint'}`}
            role={staleClipboard ? 'alert' : 'status'}
          >
            Center 的下载来源已比准备命令更新，旧命令已从页面移除；请重新生成，新命令将使用当前保存的来源。
            {staleClipboard ? '剪贴板里已复制的旧命令已过时，请勿粘贴执行。' : null}
          </p>
        ) : null}

        {expired && issue ? (
          <p className="monitoring-detail-onboarding__status monitoring-detail-onboarding__status--error" role="alert">
            准备命令已于 <Timestamp value={issue.expires_at} mode="both" /> 过期，已从页面移除。如主机尚未执行，请重新生成。
          </p>
        ) : issue ? (
          <p className="monitoring-detail-onboarding__hint" role="status">
            主机执行成功并发送签名回报后，Center 才会确认升级资格；结果以“在线升级 agent…”的预览为准。
          </p>
        ) : null}

        {showCommand ? (
          <div ref={commandRegionRef} className="monitoring-detail-onboarding__command" aria-label="在线升级准备命令">
            {copyStatus === 'auto-copied' || copyStatus === 'copied' ? (
              <p className="monitoring-detail-onboarding__status" role="status">
                {copyStatus === 'auto-copied' ? '准备命令已自动复制到剪贴板。' : '准备命令已复制到剪贴板。'}
              </p>
            ) : copyStatus === 'auto-failed' || copyStatus === 'select-to-copy' ? (
              <p className="monitoring-detail-onboarding__status monitoring-detail-onboarding__status--error" role="alert">
                {copyStatus === 'auto-failed'
                  ? '自动复制失败，请使用手动复制按钮。'
                  : '复制失败：命令已选中，请按 Ctrl+C（macOS 为 ⌘C）复制。'}
              </p>
            ) : null}
            <div className="onboarding-snippet">
              <pre>
                <code ref={commandTextRef}>{issue.command}</code>
              </pre>
              <button ref={copyButtonRef} type="button" className="btn md ghost" onClick={() => void copyManually(issue.command)}>
                {copied ? '已复制' : '复制准备命令'}
              </button>
            </div>
            <dl className="monitoring-detail-onboarding__facts">
              <div>
                <dt>过期时间</dt>
                <dd>
                  <Timestamp value={issue.expires_at} mode="both" />
                </dd>
              </div>
            </dl>
            <button type="button" className="btn md ghost" onClick={() => setHidden(true)}>
              已保存，隐藏命令
            </button>
          </div>
        ) : issue && hidden && !expired ? (
          <div className="monitoring-detail-onboarding__command">
            <p className="monitoring-detail-onboarding__secret">准备命令已隐藏。关闭本窗口后不会保留，过期前可重新展开。</p>
            <button ref={revealButtonRef} type="button" className="btn md secondary" onClick={() => setHidden(false)}>
              重新展开命令
            </button>
          </div>
        ) : null}
      </div>
    </Modal>
  )
}
