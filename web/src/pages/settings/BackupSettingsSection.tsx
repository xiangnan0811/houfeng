import { type FormEvent, useCallback, useEffect, useId, useRef, useState } from 'react'
import { Icon, Panel, State, type Tone } from '../../ui'
import { DataTable, type DataTableColumn, Toggle } from '../../components/atoms'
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
import { BACKUP_KIND_LABELS } from './backupPresentation'
import { Forbidden } from './Forbidden'
import { Message, ShortTime, UnitInput } from './parts'
import { durationText } from './settingsText'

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

function statusCopy(status: BackupStatus): { label: string; tone: Tone } {
  if (status.running) return { label: '正在备份', tone: 'maintenance' }
  if (status.pending) return { label: '已排队', tone: 'maintenance' }
  if (status.error) return { label: '最近一次失败', tone: 'critical' }
  return status.policy.enabled ? { label: '自动备份已启用', tone: 'ok' } : { label: '自动备份未启用', tone: 'idle' }
}

function ShaCell({ archive }: { archive: BackupArchive }) {
  const { copy, copied } = useCopyToClipboard()
  return (
    <button type="button" className="st-sha" title={archive.sha256} aria-label={`复制 ${archive.id} 的 SHA-256`} onClick={() => void copy(archive.sha256)}>
      {copied ? '已复制' : `${archive.sha256.slice(0, 8)}…${archive.sha256.slice(-6)}`}<Icon name={copied ? 'check' : 'copy'} size={13} />
    </button>
  )
}

/** 一格一份：满格后最旧的一份会被替换。 */
function Pool({ name, note, used, keep }: { name: string; note: string; used: number; keep: number }) {
  return (
    <div className="st-pool">
      <span><b>{name}</b><small>{note}</small></span>
      <span className="st-pool__slots" aria-hidden="true">{Array.from({ length: keep }, (_, i) => <i key={i} className={i < used ? 'is-used' : undefined} />)}</span>
      <span className="st-pool__count">{used} / {keep}</span>
    </div>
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
  const [guideOpen, setGuideOpen] = useState(false)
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
    setGuideOpen(true)
  }

  if (load.phase === 'loading') return <PageState kind="loading" title="正在读取备份状态…" surface="empty" compact />
  if (load.phase === 'forbidden') return <Forbidden kind="backup" />
  if (load.phase === 'error') {
    return <PageState kind="error" title="备份状态不可用" description={load.message} action={<button type="button" className="btn sm secondary" onClick={retry}>重试</button>} surface="empty" compact />
  }
  const guide = (
    <BackupRestoreGuide
      open={guideOpen}
      onClose={() => setGuideOpen(false)}
      archives={status?.archives ?? []}
      selectedId={restoreId}
      onSelect={setRestoreId}
      source={restoreSource}
      onSourceChange={setRestoreSource}
    />
  )
  if (load.phase === 'unavailable') {
    return (
      <Panel title="宿主机备份服务未就绪" meta={<State tone="idle">未连接</State>} action={<><button type="button" className="btn sm ghost" onClick={() => setGuideOpen(true)}>灾难恢复向导</button><button type="button" className="btn sm secondary" onClick={retry}>重新检查</button></>}>
        <div className="st-prose">
          <p>Center 连不上宿主机上的 houfeng-backup 服务。它可能尚未安装、已停止，或与当前版本不匹配。备份以 root 执行，不能从网页代为安装。</p>
          <p>在宿主机以 root 运行当前镜像附带的 houfeng-backup 完成安装，请换成实际项目目录和 age 公钥：</p>
          <pre className="st-code" tabIndex={0} aria-label="备份服务安装命令示例">houfeng-backup install --project-directory /srv/houfeng --recipient age1…</pre>
          <p>只需提供公钥。私钥请离线独立保管，恢复时才会用到。</p>
        </div>
        {guide}
      </Panel>
    )
  }

  const current = load.status
  const copy = statusCopy(current)
  const newest = current.archives[0] ?? null
  const totalBytes = current.archives.reduce((sum, archive) => sum + archive.bytes, 0)
  const daily = current.archives.filter((archive) => archive.kind === 'daily').length
  const age = newest ? Math.max(0, load.observedAt - Date.parse(newest.created_at)) : 0
  const stale = current.policy.enabled && !active && (!newest || age > STALE_AFTER_MS)

  const columns: DataTableColumn<BackupArchive>[] = [
    { key: 'created_at', label: '创建时间', cellClassName: 'mono', render: (archive) => <ShortTime beijing value={archive.created_at} /> },
    { key: 'kind', label: '类型', render: (archive) => <span className={`st-kind is-${archive.kind}`}>{BACKUP_KIND_LABELS[archive.kind]}</span> },
    { key: 'bytes', label: '大小', align: 'right', cellClassName: 'mono', render: (archive) => formatBytes(archive.bytes) },
    { key: 'sha256', label: '密文 SHA-256', render: (archive) => <ShaCell archive={archive} /> },
    {
      key: 'actions',
      label: <span className="visually-hidden">操作</span>,
      align: 'right',
      render: (archive) => (
        <span className="st-row-actions">
          <a className="btn sm ghost" href={backupDownloadPath(archive.id)} download={archive.id} aria-label={`下载 ${archive.id}`}><Icon name="download" size={14} />下载</a>
          <button type="button" className="btn sm ghost" aria-label={`用 ${archive.id} 恢复`} onClick={() => chooseForRestore(archive.id)}>用于恢复</button>
        </span>
      ),
    },
  ]

  return (
    <div className="st-stack">
      <div className="st-backup">
        <Panel
          title="数据备份"
          meta={<State tone={copy.tone}>{copy.label}</State>}
          action={(
            <button type="button" className="btn primary" title="手动备份进入补充池，不影响每日计划" onClick={() => void runNow()} disabled={busy !== null || active}>
              {busy === 'run' ? '提交中…' : current.running ? '备份进行中…' : current.pending ? '已在排队' : '立即备份'}
            </button>
          )}
        >
          <div className={active ? 'st-last is-running' : 'st-last'}>
            <span>最近一次备份</span>
            <b className={stale ? 'is-stale' : undefined}>{newest ? `${durationText(Math.max(60, Math.floor(age / 1000)))}前` : '尚无'}</b>
            <small>{newest ? <><ShortTime beijing value={newest.created_at} />，{BACKUP_KIND_LABELS[newest.kind]}备份，{formatBytes(newest.bytes)}</> : '还没有任何成功的备份'}</small>
          </div>
          <div className="st-pools" aria-label="本机副本">
            <Pool name="每日" note="按计划执行" used={daily} keep={current.policy.keep} />
            <Pool name="补充" note="手动与身份变更" used={current.archives.length - daily} keep={current.policy.keep} />
          </div>
          <dl className="st-pairs">
            <div><dt>下次自动备份</dt><dd>{current.next_at ? <ShortTime beijing value={current.next_at} /> : current.policy.enabled ? '等待宿主机排期' : '未启用'}</dd></div>
            <div><dt>本机合计</dt><dd>{current.archives.length} 份 · {formatBytes(totalBytes)}</dd></div>
          </dl>
          {current.error ? <Message tone="error"><strong>宿主机报告：</strong>{current.error}</Message> : null}
          {stale ? <Message tone="notice">{newest ? '最近一次备份已超过 48 小时，请检查宿主机备份服务。' : '自动备份已启用，但还没有任何成功的备份。'}</Message> : null}
          {refreshError ? <Message tone="notice">{refreshError} 以下为上次读取的状态。</Message> : null}
          {runNotice ? <Message tone={runNotice.tone}>{runNotice.text}</Message> : null}
        </Panel>

        <form onSubmit={(event) => void savePolicy(event)} noValidate>
          <Panel title="自动备份" action={<Toggle checked={form?.enabled ?? false} label="每日自动备份" disabled={busy === 'save'} onChange={(enabled) => patch({ enabled })} />}>
            <div className="st-form">
              <label className="st-field"><span>每日执行时间</span>
                <span className={timeError ? 'st-unit is-wide is-invalid' : 'st-unit is-wide'}>
                  <input aria-label="执行时间（北京时间）" autoComplete="off" placeholder="04:00" maxLength={5} aria-invalid={timeError ? true : undefined} aria-describedby={`${id}-time`} readOnly={busy === 'save'} value={form?.time ?? ''} onChange={(event) => patch({ time: event.target.value.trim() })} />
                  <span aria-hidden="true">北京时间</span>
                </span>
                <small id={`${id}-time`} className={timeError ? 'is-error' : undefined}>{timeError ?? '停机错过时，恢复运行后补做一次'}</small>
              </label>
              <label className="st-field"><span>每池保留</span>
                <UnitInput wide unit="份" aria-label="每池保留份数" aria-describedby={`${id}-keep`} invalid={!!keepError} readOnly={busy === 'save'} value={form?.keep ?? ''} onChange={(event) => patch({ keep: event.target.value.trim() })} />
                <small id={`${id}-keep`} className={keepError ? 'is-error' : undefined}>{keepError ?? `两个池各留最新的 ${BACKUP_KEEP_MIN}–${BACKUP_KEEP_MAX} 份`}</small>
              </label>
            </div>
            <footer className="st-panel__foot">
              {policyNotice ? <Message tone={policyNotice.tone}>{policyNotice.text}</Message> : null}
              {dirty ? <button type="button" className="btn ghost" disabled={busy === 'save'} onClick={() => { setDraft(null); setPolicyNotice(null) }}>放弃</button> : null}
              <button className="btn secondary" type="submit" disabled={busy === 'save' || !dirty || !!timeError || !!keepError}>{busy === 'save' ? '保存中…' : '保存策略'}</button>
            </footer>
          </Panel>
        </form>
      </div>

      <Panel flush title="备份记录" count={current.archives.length} meta="密文，没有私钥无法读取" action={<button type="button" className="btn sm secondary" onClick={() => setGuideOpen(true)}><Icon name="history" size={14} />灾难恢复向导</button>}>
        {current.archives.length === 0 ? (
          <PageState kind="empty" title="还没有备份" description={current.policy.enabled ? '首次自动备份完成后会出现在这里，也可以先立即备份一次。' : '启用每日自动备份或立即备份一次。'} surface="empty" compact />
        ) : (
          <div className="st-scroll" role="region" aria-label="备份记录列表" tabIndex={0}><DataTable columns={columns} rows={current.archives} rowKey={(archive) => archive.id} /></div>
        )}
      </Panel>
      <p className="st-foot">备份由宿主机服务在一致性快照下生成，用 age 公钥加密后保存在本机。异地副本由宿主机独立同步，不在此显示。SHA-256 只用于核对密文文件是否完整，不代表备份已解密验证。</p>
      {guide}
    </div>
  )
}
