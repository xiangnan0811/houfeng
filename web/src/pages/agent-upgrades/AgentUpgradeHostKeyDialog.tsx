import { useEffect, useRef, useState } from 'react'

import { Button, Input, Modal } from '../../components/atoms'
import {
  classifyAgentUpgradeError,
  getAgentUpgradeCenterKey,
  isAgentUpgradeHostKey,
  registerAgentUpgradeHostKey,
  type AgentUpgradeFailure,
} from '../../lib/agentUpgradeApi'
import { useCopyToClipboard } from '../../lib/useCopyToClipboard'
import './AgentUpgrade.css'

export type AgentUpgradeHostKeyDialogProps = {
  open: boolean
  instanceId: string
  displayName: string
  onClose: () => void
}

const CENTER_DISABLED = 'Center 未启用 Agent 升级，不能登记主机公钥。'

export function AgentUpgradeHostKeyDialog(props: AgentUpgradeHostKeyDialogProps) {
  if (!props.open) return null
  return <AgentUpgradeHostKeyDialogBody key={props.instanceId} {...props} />
}

function AgentUpgradeHostKeyDialogBody({ instanceId, displayName, onClose }: AgentUpgradeHostKeyDialogProps) {
  const mountedRef = useRef(true)
  const submittingRef = useRef(false)
  const { copy, copied } = useCopyToClipboard()
  const [centerKey, setCenterKey] = useState('')
  const [loading, setLoading] = useState(true)
  const [loadFailure, setLoadFailure] = useState<AgentUpgradeFailure | null>(null)
  const [reload, setReload] = useState(0)
  const [hostKey, setHostKey] = useState('')
  const [fieldError, setFieldError] = useState<string | null>(null)
  const [submitting, setSubmitting] = useState(false)
  const [submitError, setSubmitError] = useState<string | null>(null)
  const [registered, setRegistered] = useState(false)

  useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
    }
  }, [])

  useEffect(() => {
    let active = true
    getAgentUpgradeCenterKey()
      .then((result) => {
        if (active) setCenterKey(result.center_public_key)
      })
      .catch((error: unknown) => {
        if (active) setLoadFailure(classifyAgentUpgradeError(error))
      })
      .finally(() => {
        if (active) setLoading(false)
      })
    return () => {
      active = false
    }
  }, [reload])

  const disabledByCenter = loadFailure?.kind === 'unavailable' || (!loading && !loadFailure && !centerKey)
  const forbidden = loadFailure?.kind === 'forbidden'
  const canSubmit = !loading && !loadFailure && Boolean(centerKey) && !submitting

  async function submit() {
    if (submittingRef.current || !canSubmit) return
    const value = hostKey.trim()
    if (!isAgentUpgradeHostKey(value)) {
      setFieldError('公钥格式无效：应为 43 个字符的 base64url（32 字节 Ed25519）')
      return
    }
    submittingRef.current = true
    setSubmitting(true)
    setSubmitError(null)
    try {
      const result = await registerAgentUpgradeHostKey(instanceId, value)
      if (!mountedRef.current) return
      if (result.center_public_key) setCenterKey(result.center_public_key)
      setRegistered(true)
    } catch (error) {
      if (!mountedRef.current) return
      const failure = classifyAgentUpgradeError(error)
      if (failure.kind === 'forbidden') {
        setLoadFailure(failure)
        return
      }
      setSubmitError(failure.kind === 'conflict'
        ? '该主机已登记不同公钥且仍有未结束的升级目标，暂不能替换。请在目标结束后重试。'
        : failure.kind === 'unavailable' ? CENTER_DISABLED : failure.message)
    } finally {
      submittingRef.current = false
      if (mountedRef.current) setSubmitting(false)
    }
  }

  return (
    <Modal
      open
      title={`登记主机升级公钥 · ${displayName}`}
      titleHeading="h2"
      size="md"
      persistent={submitting}
      onClose={() => {
        if (!submittingRef.current) onClose()
      }}
    >
      <div className="agent-upgrade-hostkey">
        {loading ? (
          <p className="agent-upgrade-quiet" role="status">正在读取 Center 公钥…</p>
        ) : disabledByCenter ? (
          <p className="watchtower-runtime-error" role="alert">{CENTER_DISABLED}</p>
        ) : forbidden ? (
          <p className="watchtower-runtime-error" role="alert">{loadFailure.message}</p>
        ) : loadFailure ? (
          <p className="watchtower-runtime-error" role="alert">
            {loadFailure.message}
            <Button
              variant="ghost"
              size="sm"
              onClick={() => {
                setLoading(true)
                setLoadFailure(null)
                setReload((key) => key + 1)
              }}
            >
              重试
            </Button>
          </p>
        ) : (
          <dl className="agent-upgrade-keys">
            <dt>Center 公钥</dt>
            <dd>
              <code className="agent-upgrade-keys__value mono">{centerKey}</code>
              <Button variant="ghost" size="sm" onClick={() => void copy(centerKey)}>{copied ? '已复制' : '复制'}</Button>
            </dd>
          </dl>
        )}
        <p className="agent-upgrade-hint">
          先用上方 Center 公钥在主机上初始化 updater，再把它输出的主机公钥登记到下方（Ed25519，43 个字符的 base64url），不要粘贴私钥。同一公钥可重复登记；仅在该主机没有未结束的升级目标时才允许替换。
        </p>
        <Input
          label="主机升级公钥"
          hint="由主机 updater 初始化后输出"
          value={hostKey}
          className="mono"
          autoComplete="off"
          spellCheck={false}
          disabled={loading || submitting || disabledByCenter || forbidden}
          {...(fieldError ? { error: fieldError } : {})}
          onChange={(event) => {
            setHostKey(event.target.value)
            setFieldError(null)
            setSubmitError(null)
            setRegistered(false)
          }}
        />
        {registered ? <p className="agent-upgrade-success" role="status">已登记。Center 收到该主机的签名回报后，才能确认升级资格。</p> : null}
        {submitError ? <p className="watchtower-runtime-error" role="alert">{submitError}</p> : null}
        <div className="action-confirm__actions">
          <Button variant="secondary" disabled={submitting} onClick={onClose}>关闭</Button>
          <Button variant="primary" disabled={!canSubmit || !hostKey.trim()} onClick={() => void submit()}>
            {submitting ? '正在登记…' : '登记主机公钥'}
          </Button>
        </div>
      </div>
    </Modal>
  )
}
