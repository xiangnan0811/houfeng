import { useEffect, useId, useRef, useState } from 'react'

import { Button, DataTable, Input, Modal, MonoDigits, type DataTableColumn } from '../../components/atoms'
import {
  classifyAgentUpgradeError,
  createAgentUpgradeBatch,
  getAgentUpgradeReleases,
  isAgentUpgradeVersion,
  previewAgentUpgrade,
  type AgentUpgradeBatch,
  type AgentUpgradeFailure,
  type AgentUpgradePreview,
  type AgentUpgradePreviewTarget,
  type AgentUpgradeRelease,
  type AgentUpgradeSelection,
} from '../../lib/agentUpgradeApi'
import { agentUpgradeReasonLabel, groupByWave, shortDigest, waveLabel } from './agentUpgradePresentation'
import './AgentUpgrade.css'

export type AgentUpgradeSubject = { instance_id: string; name: string }

type Props = {
  open: boolean
  subjects: AgentUpgradeSubject[]
  onClose: () => void
  onCreated: (batch: AgentUpgradeBatch) => void
}

const DEFAULT_WAVE_SIZE = 5

function releaseArchitectures(release: AgentUpgradeRelease): string {
  const architectures = (['amd64', 'arm64'] as const).filter((arch) => release.assets[arch])
  return architectures.length > 0 ? architectures.join(' / ') : '无已验证资产'
}

const PREVIEW_COLUMNS: DataTableColumn<AgentUpgradePreviewTarget>[] = [
  { key: 'name', label: '主机', render: (row) => row.name || row.instance_id },
  { key: 'current', label: '当前版本', cellClassName: 'mono', render: (row) => row.current_version || '—' },
  { key: 'arch', label: '架构', cellClassName: 'mono', render: (row) => row.arch || '—' },
  { key: 'wave', label: '波次', render: (row) => (row.eligible ? waveLabel(row.wave) : '—') },
  { key: 'rollback', label: '回滚版本', cellClassName: 'mono', render: (row) => row.rollback_version || '—' },
  {
    key: 'eligible',
    label: '资格',
    render: (row) => (row.eligible
      ? <span className="agent-upgrade-eligible">可升级</span>
      : <span className="agent-upgrade-ineligible">{row.reason ? agentUpgradeReasonLabel(row.reason) : '不符合升级条件'}</span>),
  },
]

export function AgentUpgradePlanDialog(props: Props) {
  if (!props.open) return null
  return <AgentUpgradePlanDialogBody key={props.subjects.map((subject) => subject.instance_id).join('\n')} {...props} />
}

function AgentUpgradePlanDialogBody({ subjects, onClose, onCreated }: Props) {
  const formId = useId()
  const mountedRef = useRef(true)
  const busyRef = useRef(false)
  const createKeyRef = useRef<{ digest: string; key: string } | null>(null)
  const [releases, setReleases] = useState<AgentUpgradeRelease[]>([])
  const [releaseFailure, setReleaseFailure] = useState<AgentUpgradeFailure | null>(null)
  const [releasesLoading, setReleasesLoading] = useState(true)
  const [releaseReload, setReleaseReload] = useState(0)
  const [version, setVersion] = useState('')
  const [lookup, setLookup] = useState('')
  const [lookupError, setLookupError] = useState<string | null>(null)
  const [scopeIds, setScopeIds] = useState(() => subjects.map((subject) => subject.instance_id))
  const [canaryIds, setCanaryIds] = useState(() => subjects.slice(0, 1).map((subject) => subject.instance_id))
  const [waveSizeText, setWaveSizeText] = useState(() => String(Math.max(1, Math.min(DEFAULT_WAVE_SIZE, subjects.length - 1))))
  const [preview, setPreview] = useState<{ key: string; data: AgentUpgradePreview } | null>(null)
  const [pending, setPending] = useState<'lookup' | 'preview' | 'create' | null>(null)
  const [failure, setFailure] = useState<AgentUpgradeFailure | null>(null)

  const names = new Map(subjects.map((subject) => [subject.instance_id, subject.name || subject.instance_id]))
  const single = scopeIds.length === 1
  const [retryDigest, setRetryDigest] = useState<string | null>(null)
  const scopeSet = new Set(scopeIds)
  const effectiveCanaries = single ? scopeIds : canaryIds.filter((id) => scopeSet.has(id))
  const waveSize = single ? 1 : Number(waveSizeText)
  const waveSizeValid = Number.isInteger(waveSize) && waveSize >= 1 && waveSize <= Math.max(1, scopeIds.length)
  const selection: AgentUpgradeSelection = {
    instance_ids: scopeIds,
    version,
    canary_ids: effectiveCanaries,
    wave_size: waveSizeValid ? waveSize : 0,
  }
  const selectionKey = JSON.stringify(selection)
  const selectionReady = Boolean(version) && scopeIds.length > 0 && effectiveCanaries.length > 0 && waveSizeValid
  const currentPreview = preview?.key === selectionKey ? preview.data : null
  const ineligible = currentPreview?.targets.filter((target) => !target.eligible) ?? []
  const releaseAccessBlocked = releaseFailure?.kind === 'unavailable' || releaseFailure?.kind === 'forbidden'
  const unavailable = releaseAccessBlocked || failure?.kind === 'unavailable' || failure?.kind === 'forbidden'
  const canCreate = currentPreview !== null && currentPreview.targets.length > 0 && ineligible.length === 0 && pending === null && !unavailable
  const createRetry = failure?.kind === 'network' && retryDigest !== null && retryDigest === currentPreview?.digest

  useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
    }
  }, [])

  useEffect(() => {
    let active = true
    getAgentUpgradeReleases()
      .then((result) => {
        if (!active) return
        setReleases(result.releases)
        setVersion((current) => current || result.releases[0]?.version || '')
      })
      .catch((error: unknown) => {
        if (active) setReleaseFailure(classifyAgentUpgradeError(error))
      })
      .finally(() => {
        if (active) setReleasesLoading(false)
      })
    return () => {
      active = false
    }
  }, [releaseReload])

  async function run<T>(kind: 'lookup' | 'preview' | 'create', task: () => Promise<T>): Promise<T | undefined> {
    if (busyRef.current) return undefined
    busyRef.current = true
    setPending(kind)
    try {
      return await task()
    } finally {
      busyRef.current = false
      if (mountedRef.current) setPending(null)
    }
  }

  async function lookupVersion() {
    const wanted = lookup.trim()
    if (!isAgentUpgradeVersion(wanted)) {
      setLookupError('版本格式应为 v主.次.修订，例如 v1.30.0')
      return
    }
    setLookupError(null)
    await run('lookup', async () => {
      try {
        const result = await getAgentUpgradeReleases(wanted)
        if (!mountedRef.current) return
        const match = result.releases.find((release) => release.version === wanted)
        if (!match) {
          setLookupError(`Center 未返回 ${wanted} 的已验证发布`)
          return
        }
        setReleases((current) => [match, ...current.filter((release) => release.version !== wanted)])
        setReleaseFailure(null)
        setVersion(wanted)
      } catch (error) {
        if (mountedRef.current) setLookupError(classifyAgentUpgradeError(error).message)
      }
    })
  }

  async function requestPreview() {
    if (!selectionReady) return
    const key = selectionKey
    const requested = selection
    setFailure(null)
    await run('preview', async () => {
      try {
        const data = await previewAgentUpgrade(requested)
        if (!mountedRef.current) return
        if (data.version !== requested.version) {
          setFailure({ kind: 'malformed', message: `预览版本 ${data.version} 与所选版本 ${requested.version} 不一致，未采用此预览。` })
          return
        }
        setPreview({ key, data })
      } catch (error) {
        if (mountedRef.current) setFailure(classifyAgentUpgradeError(error))
      }
    })
  }

  async function createBatch() {
    if (!canCreate || !currentPreview) return
    const digest = currentPreview.digest
    if (createKeyRef.current?.digest !== digest) createKeyRef.current = { digest, key: crypto.randomUUID() }
    const idempotencyKey = createKeyRef.current.key
    const requested = selection
    setFailure(null)
    await run('create', async () => {
      try {
        const batch = await createAgentUpgradeBatch(requested, digest, idempotencyKey)
        if (!mountedRef.current) return
        createKeyRef.current = null
        setRetryDigest(null)
        onCreated(batch)
      } catch (error) {
        if (!mountedRef.current) return
        const classified = classifyAgentUpgradeError(error)
        if (classified.kind !== 'network') createKeyRef.current = null
        setRetryDigest(classified.kind === 'network' ? digest : null)
        if (classified.kind === 'conflict') {
          setPreview(null)
          setFailure({ kind: 'conflict', message: '预览已过期或范围已变化，未创建批次。请重新生成预览后再确认。' })
          return
        }
        setFailure(classified)
      }
    })
  }

  function removeFromScope(ids: readonly string[]) {
    const removed = new Set(ids)
    const next = scopeIds.filter((id) => !removed.has(id))
    setScopeIds(next)
    if (Number(waveSizeText) > next.length) setWaveSizeText(String(Math.max(1, next.length)))
    setCanaryIds((current) => current.filter((id) => !removed.has(id)))
  }

  function toggleCanary(id: string, checked: boolean) {
    setCanaryIds((current) => (checked ? [...current.filter((value) => value !== id), id] : current.filter((value) => value !== id)))
  }

  const previewWaves = currentPreview ? groupByWave(currentPreview.targets.filter((target) => target.eligible)) : []

  return (
    <Modal
      open
      title={subjects.length === 1 ? `在线升级 agent · ${names.get(subjects[0]!.instance_id)}` : '在线升级 agent'}
      titleHeading="h2"
      size="lg"
      persistent={pending !== null}
      onClose={() => {
        if (!busyRef.current) onClose()
      }}
    >
      <div className="agent-upgrade-plan">
        <p className="agent-upgrade-hint">
          Center 签发许可后由主机 updater 校验并安装。{single ? '' : '试点全部确认后，逐波手动放行。失败或失联待对账会暂停后续波次。'}
        </p>

        <section className="agent-upgrade-plan__section" aria-labelledby={`${formId}-version`}>
          <h3 id={`${formId}-version`} className="agent-upgrade-plan__heading">目标版本</h3>
          {releasesLoading ? (
            <p className="agent-upgrade-quiet" role="status">正在读取已验证的发布…</p>
          ) : releaseFailure ? (
            <p className="watchtower-runtime-error" role="alert">
              {releaseFailure.message}
              {releaseAccessBlocked ? null : (
                <Button
                  variant="ghost"
                  size="sm"
                  onClick={() => {
                    setReleasesLoading(true)
                    setReleaseFailure(null)
                    setReleaseReload((key) => key + 1)
                  }}
                >
                  重试
                </Button>
              )}
            </p>
          ) : releases.length === 0 ? (
            <p className="agent-upgrade-quiet">Center 当前没有可用的已验证发布，可按版本号查询。</p>
          ) : (
            <fieldset className="agent-upgrade-releases">
              <legend className="visually-hidden">选择目标版本</legend>
              {releases.map((release) => (
                <label key={release.version} className="agent-upgrade-release">
                  <input
                    type="radio"
                    name={`${formId}-release`}
                    value={release.version}
                    checked={version === release.version}
                    disabled={pending !== null}
                    onChange={() => setVersion(release.version)}
                  />
                  <span className="agent-upgrade-release__version mono">{release.version}</span>
                  <span className="agent-upgrade-release__meta">
                    兼容代 <MonoDigits>{release.compatibility}</MonoDigits> · 队列格式 <MonoDigits>{release.queue_format}</MonoDigits> · 最低 updater <MonoDigits>{release.min_updater}</MonoDigits> · {releaseArchitectures(release)}
                  </span>
                </label>
              ))}
            </fieldset>
          )}
          {releaseAccessBlocked ? null : (
            <div className="agent-upgrade-plan__lookup">
              <Input
                label="按版本号查询"
                value={lookup}
                placeholder="v1.30.0"
                className="mono"
                autoComplete="off"
                spellCheck={false}
                {...(lookupError ? { error: lookupError } : {})}
                disabled={pending !== null}
                onChange={(event) => {
                  setLookup(event.target.value)
                  setLookupError(null)
                }}
              />
              <Button variant="secondary" size="sm" disabled={pending !== null || !lookup.trim()} onClick={() => void lookupVersion()}>
                {pending === 'lookup' ? '正在查询…' : '查询'}
              </Button>
            </div>
          )}
        </section>

        <section className="agent-upgrade-plan__section" aria-labelledby={`${formId}-scope`}>
          <h3 id={`${formId}-scope`} className="agent-upgrade-plan__heading">
            范围与波次 <span className="agent-upgrade-quiet">{scopeIds.length} 台</span>
          </h3>
          {single ? (
            <p className="agent-upgrade-quiet">{names.get(scopeIds[0]!)} 将在唯一一波中升级。</p>
          ) : (
            <>
              <ul className="agent-upgrade-scope" aria-label="升级范围">
                {scopeIds.map((id) => (
                  <li key={id} className="agent-upgrade-scope__row">
                    <span className="agent-upgrade-scope__name">{names.get(id) ?? id}</span>
                    <label className="agent-upgrade-scope__canary">
                      <input
                        type="checkbox"
                        aria-label={`金丝雀 ${names.get(id) ?? id}`}
                        checked={effectiveCanaries.includes(id)}
                        disabled={pending !== null}
                        onChange={(event) => toggleCanary(id, event.target.checked)}
                      />
                      <span>金丝雀</span>
                    </label>
                    <Button
                      variant="ghost"
                      size="sm"
                      disabled={pending !== null || scopeIds.length <= 1}
                      aria-label={`从范围移出 ${names.get(id) ?? id}`}
                      onClick={() => removeFromScope([id])}
                    >
                      移出
                    </Button>
                  </li>
                ))}
              </ul>
              <div className="agent-upgrade-plan__wave">
                <Input
                  label="金丝雀之后每波主机数"
                  type="number"
                  inputMode="numeric"
                  min={1}
                  max={Math.max(1, scopeIds.length)}
                  value={waveSizeText}
                  disabled={pending !== null}
                  {...(waveSizeValid ? {} : { error: `请输入 1–${Math.max(1, scopeIds.length)} 之间的整数` })}
                  onChange={(event) => setWaveSizeText(event.target.value)}
                />
                {effectiveCanaries.length === 0 ? (
                  <p className="agent-upgrade-ineligible" role="status">至少选择 1 台金丝雀主机。</p>
                ) : (
                  <p className="agent-upgrade-quiet">金丝雀 {effectiveCanaries.length} 台先行，其余按每波 {waveSizeValid ? waveSize : '—'} 台分批。</p>
                )}
              </div>
            </>
          )}
        </section>

        <section className="agent-upgrade-plan__section" aria-labelledby={`${formId}-preview`}>
          <div className="agent-upgrade-plan__preview-head">
            <h3 id={`${formId}-preview`} className="agent-upgrade-plan__heading">预览</h3>
            <Button
              variant="secondary"
              size="sm"
              disabled={!selectionReady || pending !== null || unavailable}
              onClick={() => void requestPreview()}
            >
              {pending === 'preview' ? '正在预览…' : currentPreview ? '重新预览' : '生成预览'}
            </Button>
          </div>
          {preview && !currentPreview ? (
            <p className="agent-upgrade-ineligible" role="status">版本、范围或波次已修改，旧预览不再有效，请重新生成预览。</p>
          ) : null}
          {currentPreview ? (
            <>
              <p className="agent-upgrade-plan__summary">
                <span>{currentPreview.version}</span>
                <span>共 <MonoDigits>{currentPreview.targets.length}</MonoDigits> 台</span>
                <span>{previewWaves.length} 波</span>
                <span>预览摘要 <code className="mono" title={currentPreview.digest}>{shortDigest(currentPreview.digest)}</code></span>
              </p>
              <div className="agent-upgrade-table" role="region" aria-label="升级预览主机" tabIndex={0}>
                <DataTable
                  columns={PREVIEW_COLUMNS}
                  rows={[...currentPreview.targets].sort((a, b) => a.wave - b.wave)}
                  rowKey={(row) => row.instance_id}
                  rowClassName={(row) => (row.eligible ? undefined : 'agent-upgrade-row--blocked')}
                />
              </div>
              {ineligible.length > 0 ? (
                <div className="agent-upgrade-plan__blocked" role="status">
                  <span>{ineligible.length} 台不符合条件，Center 不会为包含它们的范围创建批次。</span>
                  <Button
                    variant="ghost"
                    size="sm"
                    disabled={pending !== null || ineligible.length >= scopeIds.length}
                    onClick={() => removeFromScope(ineligible.map((target) => target.instance_id))}
                  >
                    移出不符合条件的 {ineligible.length} 台
                  </Button>
                </div>
              ) : null}
            </>
          ) : !preview ? (
            <p className="agent-upgrade-quiet">确认版本与波次后生成预览；创建批次只接受当前有效的预览。</p>
          ) : null}
        </section>

        {failure ? <p className="watchtower-runtime-error" role="alert">{failure.message}</p> : null}

        <div className="action-confirm__actions">
          <Button variant="secondary" disabled={pending !== null} onClick={onClose}>取消</Button>
          <Button variant="primary" disabled={!canCreate} onClick={() => void createBatch()}>
            {pending === 'create' ? '正在创建…' : createRetry ? '重试创建' : '创建升级批次'}
          </Button>
        </div>
      </div>
    </Modal>
  )
}
