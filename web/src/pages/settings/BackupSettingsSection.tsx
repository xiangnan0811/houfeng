import { type FormEvent, useCallback, useEffect, useId, useRef, useState } from 'react'
import { Badge, type BadgeTone, DataTable, type DataTableColumn, Toggle } from '../../components/atoms'
import { PageState } from '../../components/PageState'
import { ApiError } from '../../lib/apiRequest'
import {
  BACKUP_KEEP_MAX,
  BACKUP_KEEP_MIN,
  BACKUP_TIME_PATTERN,
  type BackupArchive,
  type BackupPolicy,
  type BackupStatus,
  backupDownloadPath,
  backupErrorMessage,
  backupServiceUnavailable,
  getBackupStatus,
  runBackupNow,
  updateBackupPolicy,
} from '../../lib/backupApi'
import { formatBytes } from '../../lib/format'
import { useCopyToClipboard } from '../../lib/useCopyToClipboard'
import { type VisibleRefreshContext, useVisibleRefresh } from '../../lib/useVisibleRefresh'
import { BackupRestoreGuide, type RestoreSource } from './BackupRestoreGuide'
import { BACKUP_KIND_LABELS, formatBeijingTime } from './backupPresentation'
import './BackupSettingsSection.css'

type Load =
  | { phase: 'loading' }
  /** observedAt：读到该状态的时刻，用于判断最新备份是否陈旧。 */
  | { phase: 'ready'; status: BackupStatus; observedAt: number }
  | { phase: 'unavailable' }
  | { phase: 'forbidden' }
  | { phase: 'error'; message: string }

type Draft = { enabled: boolean; time: string; keep: string }
type Notice = { tone: 'success' | 'error'; text: string }

/** 备份进行或排队时加快读取，尽快反映完成或失败。 */
const ACTIVE_REFRESH_MS = 4_000
/** 已启用自动备份但最新副本超过该时长时提示陈旧。 */
const STALE_AFTER_MS = 48 * 60 * 60 * 1000

function draftFrom(policy: BackupPolicy): Draft {
  return { enabled: policy.enabled, time: policy.time, keep: String(policy.keep) }
}

function statusCopy(status: BackupStatus): { label: string; tone: BadgeTone } {
  if (status.running) return { label: '正在备份', tone: 'maintenance' }
  if (status.pending) return { label: '已排队', tone: 'maintenance' }
  if (status.error) return { label: '最近一次失败', tone: 'critical' }
  return status.policy.enabled ? { label: '自动备份已启用', tone: 'normal' } : { label: '自动备份未启用', tone: 'neutral' }
}

function ShaCell({ archive }: { archive: BackupArchive }) {
  const { copy, copied } = useCopyToClipboard()
  return (
    <span className="backup-sha">
      <span className="mono backup-sha__value" title={archive.sha256}>
        {archive.sha256.slice(0, 12)}…{archive.sha256.slice(-6)}
      </span>
      <button
        type="button"
        className="btn sm ghost"
        aria-label={`复制 ${archive.id} 的 SHA-256`}
        onClick={() => void copy(archive.sha256)}
      >
        {copied ? '已复制' : '复制'}
      </button>
    </span>
  )
}

export function BackupSettingsSection() {
  const id = useId()
  const [load, setLoad] = useState<Load>({ phase: 'loading' })
  const [refreshError, setRefreshError] = useState<string | null>(null)
  const [draft, setDraft] = useState<Draft | null>(null)
  const [busy, setBusy] = useState<'save' | 'run' | null>(null)
  const [policyNotice, setPolicyNotice] = useState<Notice | null>(null)
  const [runNotice, setRunNotice] = useState<Notice | null>(null)
  const [restoreId, setRestoreId] = useState<string | null>(null)
  const [restoreSource, setRestoreSource] = useState<RestoreSource>('local')
  const restoreHeadingRef = useRef<HTMLHeadingElement>(null)
  const mountedRef = useRef(true)

  const status = load.phase === 'ready' ? load.status : null
  const active = !!status && (status.running || status.pending)

  const { refresh, invalidate } = useVisibleRefresh(useCallback(async ({ isCurrent }: VisibleRefreshContext) => {
    try {
      const next = await getBackupStatus()
      if (!isCurrent()) return
      setLoad({ phase: 'ready', status: next, observedAt: Date.now() })
      setRefreshError(null)
      // 手动备份结束（成功或失败）后，提交成功的提示已过时；结果见状态与备份记录。
      if (!next.running && !next.pending) setRunNotice((notice) => notice?.tone === 'success' ? null : notice)
    } catch (error: unknown) {
      if (!isCurrent()) return
      if (error instanceof ApiError && error.status === 403) setLoad({ phase: 'forbidden' })
      else if (backupServiceUnavailable(error)) setLoad({ phase: 'unavailable' })
      else {
        const message = backupErrorMessage(error, 'read')
        // 已有状态时保留上次读数，只提示刷新失败。
        setLoad((current) => current.phase === 'ready' ? current : { phase: 'error', message })
        setRefreshError(message)
      }
    }
  }, []), { enabled: load.phase === 'ready' })

  useEffect(() => {
    mountedRef.current = true
    void refresh()
    return () => { mountedRef.current = false }
  }, [refresh])

  useEffect(() => {
    if (!active) return
    const timer = window.setInterval(() => {
      if (document.visibilityState === 'visible') void refresh()
    }, ACTIVE_REFRESH_MS)
    return () => window.clearInterval(timer)
  }, [active, refresh])

  function retry() {
    setLoad({ phase: 'loading' })
    setRefreshError(null)
    void refresh()
  }

  function adopt(next: BackupStatus) {
    // 写操作返回的是最新完整状态；作废更早发出的读取，避免旧读数覆盖。
    invalidate()
    setLoad({ phase: 'ready', status: next, observedAt: Date.now() })
    setRefreshError(null)
  }

  function adoptFailure(error: unknown) {
    if (error instanceof ApiError && error.status === 403) setLoad({ phase: 'forbidden' })
    else if (backupServiceUnavailable(error)) setLoad({ phase: 'unavailable' })
  }

  const policy = status?.policy ?? null
  const form = draft ?? (policy ? draftFrom(policy) : null)
  const keepNumber = form && /^\d+$/.test(form.keep) ? Number(form.keep) : Number.NaN
  const timeError = form && !BACKUP_TIME_PATTERN.test(form.time) ? '请输入 00:00–23:59 之间的时间。' : null
  const keepError = form && !(Number.isInteger(keepNumber) && keepNumber >= BACKUP_KEEP_MIN && keepNumber <= BACKUP_KEEP_MAX)
    ? `请输入 ${BACKUP_KEEP_MIN}–${BACKUP_KEEP_MAX} 的整数。`
    : null
  const dirty = !!form && !!policy && (form.enabled !== policy.enabled || form.time !== policy.time || form.keep !== String(policy.keep))

  function patch(next: Partial<Draft>) {
    if (!form) return
    setDraft({ ...form, ...next })
    setPolicyNotice(null)
  }

  async function savePolicy(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!form || busy || timeError || keepError || !dirty) return
    setBusy('save')
    setPolicyNotice(null)
    try {
      const next = await updateBackupPolicy({ enabled: form.enabled, time: form.time, keep: keepNumber })
      if (!mountedRef.current) return
      adopt(next)
      setDraft(null)
      setPolicyNotice({ tone: 'success', text: '备份策略已保存。' })
    } catch (error: unknown) {
      if (!mountedRef.current) return
      adoptFailure(error)
      setPolicyNotice({ tone: 'error', text: backupErrorMessage(error, 'save') })
    } finally {
      if (mountedRef.current) setBusy(null)
    }
  }

  async function runNow() {
    if (busy || active) return
    setBusy('run')
    setRunNotice(null)
    try {
      const next = await runBackupNow()
      if (!mountedRef.current) return
      adopt(next)
      setRunNotice({ tone: 'success', text: '已提交手动备份，正在后台执行。完成后会出现在备份记录中。' })
    } catch (error: unknown) {
      if (!mountedRef.current) return
      adoptFailure(error)
      setRunNotice({ tone: 'error', text: backupErrorMessage(error, 'run') })
      if (error instanceof ApiError && error.status === 409) void refresh()
    } finally {
      if (mountedRef.current) setBusy(null)
    }
  }

  function chooseForRestore(archiveId: string) {
    setRestoreId(archiveId)
    setRestoreSource('local')
    const reduced = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches
    restoreHeadingRef.current?.scrollIntoView?.({ block: 'start', behavior: reduced ? 'auto' : 'smooth' })
    restoreHeadingRef.current?.focus({ preventScroll: true })
  }

  if (load.phase === 'loading') {
    return <PageState kind="loading" title="正在读取备份状态…" surface="empty" compact />
  }
  if (load.phase === 'forbidden') {
    return (
      <section className="settings-section" aria-labelledby={`${id}-forbidden`}>
        <h2 className="ss-title" id={`${id}-forbidden`}>无权管理备份</h2>
        <p className="ss-desc">只有当前有效的主管理员可以查看备份状态、修改策略和下载备份。</p>
      </section>
    )
  }
  if (load.phase === 'error') {
    return (
      <PageState
        kind="error"
        title="备份状态不可用"
        description={load.message}
        action={<button type="button" className="btn sm secondary" onClick={retry}>重试</button>}
        surface="empty"
        compact
      />
    )
  }
  if (load.phase === 'unavailable') {
    return (
      <div className="backup-settings">
        <section className="settings-section backup-unavailable" aria-labelledby={`${id}-unavailable`}>
          <div className="backup-head">
            <h2 className="ss-title" id={`${id}-unavailable`}>宿主机备份服务未就绪</h2>
            <Badge variant="state" tone="offline" withDot>未连接</Badge>
          </div>
          <p className="ss-desc">
            Center 连不上宿主机上的 houfeng-backup 服务：可能尚未安装、已停止，或与当前版本不匹配。备份由宿主机以 root 执行，Web 无法代为安装。
          </p>
          <p className="backup-note">在宿主机以 root 运行当前镜像附带的 houfeng-backup 完成安装（示例为 /srv/houfeng，请换成实际项目目录和 age 公钥）：</p>
          <pre className="backup-command__text backup-command__text--block" tabIndex={0} aria-label="备份服务安装命令示例">
            houfeng-backup install --project-directory /srv/houfeng --recipient age1…
          </pre>
          <p className="backup-note">只需提供公钥；对应私钥请离线独立保管，恢复时才会用到。安装后本页会显示备份状态。</p>
          <div className="backup-actions">
            <button type="button" className="btn sm secondary" onClick={retry}>重新检查</button>
          </div>
        </section>
        <BackupRestoreGuide
          archives={[]}
          selectedId={null}
          onSelect={setRestoreId}
          source={restoreSource}
          onSourceChange={setRestoreSource}
        />
      </div>
    )
  }

  const current = load.status
  const copy = statusCopy(current)
  const newest = current.archives[0] ?? null
  const totalBytes = current.archives.reduce((sum, archive) => sum + archive.bytes, 0)
  const stale = current.policy.enabled && !active && (!newest || load.observedAt - Date.parse(newest.created_at) > STALE_AFTER_MS)

  const columns: DataTableColumn<BackupArchive>[] = [
    { key: 'created_at', label: '创建时间', cellClassName: 'mono', render: (archive) => formatBeijingTime(archive.created_at) },
    { key: 'kind', label: '类型', render: (archive) => <Badge tone={archive.kind === 'daily' ? 'neutral' : 'maintenance'}>{BACKUP_KIND_LABELS[archive.kind]}</Badge> },
    { key: 'bytes', label: '大小', align: 'right', cellClassName: 'mono', render: (archive) => formatBytes(archive.bytes) },
    { key: 'sha256', label: '密文 SHA-256', render: (archive) => <ShaCell archive={archive} /> },
    {
      key: 'actions',
      label: <span className="visually-hidden">操作</span>,
      align: 'right',
      render: (archive) => (
        <span className="backup-row-actions">
          <a className="btn sm secondary" href={backupDownloadPath(archive.id)} download={archive.id} aria-label={`下载 ${archive.id}`}>下载</a>
          <button type="button" className="btn sm ghost" aria-label={`用 ${archive.id} 恢复`} onClick={() => chooseForRestore(archive.id)}>用于恢复</button>
        </span>
      ),
    },
  ]

  return (
    <div className="backup-settings">
      <section className="settings-section" aria-labelledby={`${id}-status`}>
        <div className="backup-head">
          <h2 className="ss-title" id={`${id}-status`}>数据备份</h2>
          <Badge variant="state" tone={copy.tone} withDot>{copy.label}</Badge>
        </div>
        <p className="ss-desc">
          由宿主机服务在一致性快照下生成整站备份，用 age 公钥加密后保存在本机；异地副本（例如 Xirang）由宿主机独立同步，不在此显示。
        </p>
        <dl className="backup-facts" aria-label="备份概况">
          <div>
            <dt>下次自动备份</dt>
            <dd className="mono">{current.next_at ? formatBeijingTime(current.next_at) : current.policy.enabled ? '等待宿主机排期' : '未启用'}</dd>
          </div>
          <div>
            <dt>最近一次备份</dt>
            <dd className="mono">{newest ? formatBeijingTime(newest.created_at) : '尚无'}</dd>
          </div>
          <div>
            <dt>本机副本</dt>
            <dd className="mono">{current.archives.length} 份 · {formatBytes(totalBytes)}</dd>
          </div>
          <div>
            <dt>保留策略</dt>
            <dd>每日与补充各 {current.policy.keep} 份</dd>
          </div>
        </dl>
        {current.error ? (
          <p className="backup-alert backup-alert--critical" role="alert">
            <strong>宿主机报告：</strong>{current.error}
          </p>
        ) : null}
        {stale ? (
          <p className="backup-alert backup-alert--notice">
            {newest ? '最近一次备份已超过 48 小时，请检查宿主机备份服务。' : '自动备份已启用，但还没有任何成功的备份。'}
          </p>
        ) : null}
        {refreshError ? (
          <p className="backup-alert backup-alert--notice" role="status">
            {refreshError} 以下为上次读取的状态。
          </p>
        ) : null}
        <div className="backup-actions">
          <button type="button" className="btn md primary" onClick={() => void runNow()} disabled={busy !== null || active}>
            {busy === 'run' ? '提交中…' : current.running ? '备份进行中…' : current.pending ? '已在排队' : '立即备份'}
          </button>
          <span className="backup-note">手动备份进入补充池，不影响每日计划。</span>
        </div>
        {runNotice ? (
          <p
            className={`settings-save-footer__message settings-save-footer__message--${runNotice.tone}`}
            role={runNotice.tone === 'error' ? 'alert' : 'status'}
          >
            {runNotice.text}
          </p>
        ) : null}
      </section>

      <section className="settings-section" aria-labelledby={`${id}-policy`}>
        <form onSubmit={(event) => void savePolicy(event)} aria-labelledby={`${id}-policy`} noValidate>
          <h2 className="ss-title" id={`${id}-policy`}>自动备份策略</h2>
          <p className="ss-desc">
            每日按北京时间执行一次；停机错过时，恢复运行后补做一次。Agent 身份变更后会自动补充备份。
          </p>
          <div className="settings-row">
            <span className="sr-label" id={`${id}-enabled`}>每日自动备份</span>
            <Toggle
              checked={form?.enabled ?? false}
              label="每日自动备份"
              disabled={busy === 'save'}
              onChange={(enabled) => patch({ enabled })}
            />
          </div>
          <div className="settings-row-group settings-row-group--2">
            <div className="settings-row settings-row--block">
              <label className="sr-label" htmlFor={`${id}-time`}>执行时间（北京时间）</label>
              <span className="sr-value">
                <input
                  id={`${id}-time`}
                  className={['input', 'input--compact', 'backup-policy__time', timeError ? 'input--error' : ''].filter(Boolean).join(' ')}
                  autoComplete="off"
                  placeholder="04:00"
                  maxLength={5}
                  aria-invalid={timeError ? true : undefined}
                  aria-describedby={`${id}-time-hint`}
                  readOnly={busy === 'save'}
                  value={form?.time ?? ''}
                  onChange={(event) => patch({ time: event.target.value.trim() })}
                />
              </span>
              <span className={timeError ? 'input-field__error' : 'input-field__hint'} id={`${id}-time-hint`}>
                {timeError ?? '24 小时制 HH:MM，建议避开业务高峰，默认 04:00。'}
              </span>
            </div>
            <div className="settings-row settings-row--block">
              <label className="sr-label" htmlFor={`${id}-keep`}>每池保留份数</label>
              <span className="sr-value">
                <input
                  id={`${id}-keep`}
                  className={['input', 'input--compact', keepError ? 'input--error' : ''].filter(Boolean).join(' ')}
                  inputMode="numeric"
                  autoComplete="off"
                  aria-invalid={keepError ? true : undefined}
                  aria-describedby={`${id}-keep-hint`}
                  readOnly={busy === 'save'}
                  value={form?.keep ?? ''}
                  onChange={(event) => patch({ keep: event.target.value.trim() })}
                /> 份
              </span>
              <span className={keepError ? 'input-field__error' : 'input-field__hint'} id={`${id}-keep-hint`}>
                {keepError ?? `每日池与补充池（手动 + 身份变更）各自保留最新的 ${BACKUP_KEEP_MIN}–${BACKUP_KEEP_MAX} 份。`}
              </span>
            </div>
          </div>
          <div className="settings-save-footer subscription-settings__footer">
            {dirty ? <span className="settings-save-footer__hint">有未保存的修改</span> : null}
            <div>
              {policyNotice ? (
                <p
                  className={`settings-save-footer__message settings-save-footer__message--${policyNotice.tone}`}
                  role={policyNotice.tone === 'error' ? 'alert' : 'status'}
                >
                  {policyNotice.text}
                </p>
              ) : null}
            </div>
            {dirty ? (
              <button type="button" className="btn md ghost" disabled={busy === 'save'} onClick={() => { setDraft(null); setPolicyNotice(null) }}>
                放弃修改
              </button>
            ) : null}
            <button className="btn md primary" type="submit" disabled={busy === 'save' || !dirty || !!timeError || !!keepError}>
              {busy === 'save' ? '保存中…' : '保存策略'}
            </button>
          </div>
        </form>
      </section>

      <section className="settings-section" aria-labelledby={`${id}-history`}>
        <div className="backup-head">
          <h2 className="ss-title" id={`${id}-history`}>备份记录</h2>
          <span className="backup-note mono">{current.archives.length} 份</span>
        </div>
        <p className="ss-desc">
          SHA-256 是加密文件本身的摘要，只能核对下载或拷贝是否完整，不代表备份已解密验证；解密验证在恢复向导中用私钥完成。下载内容为密文，没有私钥无法读取。
        </p>
        {current.archives.length === 0 ? (
          <PageState
            kind="empty"
            title="还没有备份"
            description={current.policy.enabled ? '首次自动备份完成后会出现在这里，也可以先立即备份一次。' : '启用每日自动备份或立即备份一次。'}
            surface="empty"
            compact
          />
        ) : (
          <div className="backup-table-scroll" role="region" aria-label="备份记录列表" tabIndex={0}>
            <DataTable columns={columns} rows={current.archives} rowKey={(archive) => archive.id} />
          </div>
        )}
      </section>

      <BackupRestoreGuide
        archives={current.archives}
        selectedId={restoreId}
        onSelect={setRestoreId}
        source={restoreSource}
        onSourceChange={setRestoreSource}
        headingRef={restoreHeadingRef}
      />
    </div>
  )
}
