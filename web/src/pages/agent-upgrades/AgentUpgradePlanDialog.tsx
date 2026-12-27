import { useEffect, useId, useMemo, useRef, useState } from 'react'

import { Button, Input, Modal, MonoDigits } from '../../components/atoms'
import {
  classifyAgentUpgradeError,
  createAgentUpgradeBatch,
  getAgentUpgradeReleases,
  isAgentUpgradeVersion,
  previewAgentUpgrade,
  type AgentUpgradeBatch,
  type AgentUpgradeFailure,
  type AgentUpgradePreview,
  type AgentUpgradeRelease,
  type AgentUpgradeSelection,
} from '../../lib/agentUpgradeApi'
import { cx, Notice } from '../../ui'
import { agentUpgradeReasonLabel, groupByWave, shortDigest, waveLabel } from './agentUpgradePresentation'
import { WaveSquares } from './WaveTrack'
import type { WaveSquareItem } from './waveTrackModel'
import './agent-upgrades.css'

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
  const [waveSizeText, setWaveSizeText] = useState(() => String(Math.max(1, Math.min(DEFAULT_WAVE_SIZE, Math.max(1, subjects.length - 1)))))
  const [preview, setPreview] = useState<{ key: string; data: AgentUpgradePreview } | null>(null)
  const [pending, setPending] = useState<'lookup' | 'preview' | 'create' | null>(null)
  const [failure, setFailure] = useState<AgentUpgradeFailure | null>(null)
  const [retryDigest, setRetryDigest] = useState<string | null>(null)

  const names = useMemo(
    () => new Map(subjects.map((subject) => [subject.instance_id, subject.name || subject.instance_id])),
    [subjects],
  )
  const single = scopeIds.length === 1
  const scopeSet = useMemo(() => new Set(scopeIds), [scopeIds])
  const effectiveCanaries = useMemo(
    () => (single ? scopeIds : canaryIds.filter((id) => scopeSet.has(id))),
    [single, scopeIds, canaryIds, scopeSet],
  )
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
  const eligibleTargets = currentPreview?.targets.filter((target) => target.eligible) ?? []
  const ineligibleTargets = currentPreview?.targets.filter((target) => !target.eligible) ?? []
  const releaseAccessBlocked = releaseFailure?.kind === 'unavailable' || releaseFailure?.kind === 'forbidden'
  const unavailable = releaseAccessBlocked || failure?.kind === 'unavailable' || failure?.kind === 'forbidden'
  const canCreate = currentPreview !== null && currentPreview.targets.length > 0 && ineligibleTargets.length === 0 && pending === null && !unavailable
  const createRetry = failure?.kind === 'network' && currentPreview !== null && retryDigest === currentPreview.digest

  // Live wave-track preview derived directly from scopeIds, effectiveCanaries, and waveSize.
  const liveWavePreview: WaveSquareItem[] = useMemo(() => {
    const canarySet = new Set(effectiveCanaries)
    const size = waveSizeValid ? waveSize : 1
    let restIdx = 0
    return scopeIds.map((id) => {
      const isCanary = canarySet.has(id)
      const wave = isCanary ? 1 : 2 + Math.floor(restIdx++ / size)
      const matched = currentPreview?.targets.find((t) => t.instance_id === id)
      return {
        instance_id: id,
        name: names.get(id) ?? id,
        wave: matched?.eligible ? matched.wave : wave,
        state: matched ? (matched.eligible ? 'pending' : 'failed') : (isCanary ? 'authorized' : 'pending'),
      }
    })
  }, [scopeIds, effectiveCanaries, waveSize, waveSizeValid, currentPreview, names])

  const liveWaveCount = useMemo(() => groupByWave(liveWavePreview).length, [liveWavePreview])

  useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
    }
  }, [])

  useEffect(() => {
    let cancelled = false
    getAgentUpgradeReleases()
      .then((result) => {
        if (cancelled) return
        setReleases(result.releases)
        setVersion((current) => current || result.releases[0]?.version || '')
        setReleaseFailure(null)
      })
      .catch((error: unknown) => {
        if (!cancelled) setReleaseFailure(classifyAgentUpgradeError(error))
      })
      .finally(() => {
        if (!cancelled) setReleasesLoading(false)
      })
    return () => {
      cancelled = true
    }
  }, [releaseReload])

  async function runExclusive(kind: 'lookup' | 'preview' | 'create', work: () => Promise<void>) {
    if (busyRef.current) return
    busyRef.current = true
    setPending(kind)
    try {
      await work()
    } finally {
      busyRef.current = false
      if (mountedRef.current) setPending(null)
    }
  }

  async function lookupVersion() {
    const target = lookup.trim()
    if (!isAgentUpgradeVersion(target)) {
      setLookupError('版本号格式应为 vX.Y.Z（如 v1.43.4）。')
      return
    }
    setLookupError(null)
    setFailure(null)
    await runExclusive('lookup', async () => {
      try {
        const result = await getAgentUpgradeReleases(target)
        if (!mountedRef.current) return
        const found = result.releases.find((r) => r.version === target)
        if (!found) {
          setLookupError(`未找到版本 ${target}。`)
          return
        }
        setReleases((curr) => (curr.some((r) => r.version === found.version) ? curr : [found, ...curr]))
        setVersion(found.version)
        setReleaseFailure(null)
        setLookup('')
      } catch (error) {
        if (!mountedRef.current) return
        setLookupError(classifyAgentUpgradeError(error).message)
      }
    })
  }

  async function requestPreview() {
    if (!selectionReady || unavailable) return
    setFailure(null)
    setRetryDigest(null)
    const snap = selection
    const snapKey = selectionKey
    await runExclusive('preview', async () => {
      try {
        const data = await previewAgentUpgrade(snap)
        if (!mountedRef.current) return
        setPreview({ key: snapKey, data })
      } catch (error) {
        if (!mountedRef.current) return
        setFailure(classifyAgentUpgradeError(error))
      }
    })
  }

  async function createBatch() {
    if (!canCreate || !currentPreview) return
    const digest = currentPreview.digest
    const idempotencyKey = createKeyRef.current?.digest === digest
      ? createKeyRef.current.key
      : crypto.randomUUID()
    createKeyRef.current = { digest, key: idempotencyKey }
    setFailure(null)
    await runExclusive('create', async () => {
      try {
        const batch = await createAgentUpgradeBatch(selection, digest, idempotencyKey)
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
    setCanaryIds((current) => (checked ? [...current.filter((v) => v !== id), id] : current.filter((v) => v !== id)))
  }

  return (
    <Modal
      open
      title={subjects.length === 1 ? `在线升级 agent · ${names.get(subjects[0]!.instance_id)}` : '在线升级 agent'}
      titleHeading="h2"
      contentClassName="hf-sheet"
      size="lg"
      persistent={pending !== null}
      onClose={() => { if (!busyRef.current) onClose() }}
      footer={
        <>
          <Button variant="secondary" disabled={pending !== null} onClick={onClose}>取消</Button>
          <Button variant="primary" disabled={!canCreate} onClick={() => void createBatch()}>
            {pending === 'create' ? '正在创建…' : createRetry ? '重试创建' : '创建升级批次'}
          </Button>
        </>
      }
    >
      <div className="up-plan">
        {/* 1. Target version */}
        <section className="up-plan__section" aria-labelledby={`${formId}-version`}>
          <h3 id={`${formId}-version`} className="up-plan__title">目标版本</h3>
          {releasesLoading ? (
            <p className="hf-dim" role="status">正在读取已验证的发布…</p>
          ) : (
            <>
              {releaseFailure ? (
                <Notice
                  tone="critical"
                  action={releaseAccessBlocked ? null : (
                    <Button variant="ghost" size="sm" onClick={() => { setReleasesLoading(true); setReleaseFailure(null); setReleaseReload((k) => k + 1) }}>
                      重试
                    </Button>
                  )}
                >
                  {releaseFailure.message}
                </Notice>
              ) : null}
              {releases.length === 0 ? (
                releaseFailure ? null : <p className="hf-dim">当前没有可用的已验证发布，可按版本号查询。</p>
              ) : (
                <fieldset className="up-plan__releases">
              <legend className="visually-hidden">选择目标版本</legend>
              {releases.map((release) => (
                <label key={release.version} className={cx('up-plan__release', version === release.version && 'is-checked')}>
                  <input
                    type="radio"
                    name={`${formId}-release`}
                    value={release.version}
                    checked={version === release.version}
                    disabled={pending !== null}
                    onChange={() => setVersion(release.version)}
                  />
                  <span className="up-plan__release-ver mono">{release.version}</span>
                  <span className="up-plan__release-meta">
                    兼容代 <MonoDigits>{release.compatibility}</MonoDigits> · 队列 <MonoDigits>{release.queue_format}</MonoDigits> · 最低 updater <MonoDigits>{release.min_updater}</MonoDigits> · {releaseArchitectures(release)}
                  </span>
                </label>
              ))}
                </fieldset>
              )}
            </>
          )}
          {!releaseAccessBlocked ? (
            <div className="up-plan__lookup">
              <Input
                label="按版本号查询"
                value={lookup}
                placeholder="v1.30.0"
                className="mono"
                autoComplete="off"
                spellCheck={false}
                {...(lookupError ? { error: lookupError } : {})}
                disabled={pending !== null}
                onChange={(event) => { setLookup(event.target.value); setLookupError(null) }}
              />
              <Button variant="secondary" size="md" disabled={pending !== null || !lookup.trim()} onClick={() => void lookupVersion()}>
                {pending === 'lookup' ? '正在查询…' : '查询'}
              </Button>
            </div>
          ) : null}
        </section>

        {/* 2. Scope & Wave track live preview */}
        <section className="up-plan__section" aria-labelledby={`${formId}-scope`}>
          <div className="up-plan__head">
            <h3 id={`${formId}-scope`} className="up-plan__title">范围与波次</h3>
            <span className="hf-dim mono">{scopeIds.length} 台 · {liveWaveCount} 波</span>
          </div>

          {!single ? (
            <ul className="up-plan__scope" aria-label="升级范围">
              {scopeIds.map((id) => (
                <li key={id} className="up-plan__scope-row">
                  <span className="hf-clip">{names.get(id) ?? id}</span>
                  <label className="up-plan__canary">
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
          ) : (
            <p className="hf-sub">{names.get(scopeIds[0]!)} 将在唯一一波中升级。</p>
          )}

          <div className="up-plan__wave-bar">
            {!single ? (
              <div className="up-plan__wave-input">
                <Input
                  label="金丝雀后每波台数"
                  type="number"
                  inputMode="numeric"
                  min={1}
                  max={Math.max(1, scopeIds.length)}
                  value={waveSizeText}
                  disabled={pending !== null}
                  {...(waveSizeValid ? {} : { error: `1–${Math.max(1, scopeIds.length)} 的整数` })}
                  onChange={(event) => setWaveSizeText(event.target.value)}
                />
              </div>
            ) : <span className="hf-dim">单机波次</span>}
            <div className="up-plan__wave-preview">
              <WaveSquares targets={liveWavePreview} />
              <span className="hf-note">
                {effectiveCanaries.length === 0
                  ? '至少选择 1 台金丝雀主机'
                  : `金丝雀 ${effectiveCanaries.length} 台先行，共 ${liveWaveCount} 波实时预览`}
              </span>
            </div>
          </div>
        </section>

        {/* 3. Eligibility preview split into 可升级 / 不符合 */}
        <section className="up-plan__section" aria-labelledby={`${formId}-preview`}>
          <div className="up-plan__head">
            <h3 id={`${formId}-preview`} className="up-plan__title">资格校验</h3>
            <Button
              variant="secondary"
              size="sm"
              disabled={!selectionReady || pending !== null || unavailable}
              onClick={() => void requestPreview()}
            >
              {pending === 'preview' ? '正在校验…' : currentPreview ? '重新预览' : '生成预览'}
            </Button>
          </div>

          {preview && !currentPreview ? (
            <Notice tone="alert">版本、范围或波次已修改，旧预览不再有效，请重新生成预览。</Notice>
          ) : null}

          {currentPreview ? (
            <div className="up-plan__groups">
              <div className="up-plan__group">
                <div className="up-plan__group-head">
                  <span>可升级 <MonoDigits>{eligibleTargets.length}</MonoDigits></span>
                  <span className="hf-dim mono" title={currentPreview.digest}>
                    摘要 {shortDigest(currentPreview.digest)}
                  </span>
                </div>
                {eligibleTargets.length > 0 ? (
                  <ul className="up-plan__group-list">
                    {[...eligibleTargets].sort((a, b) => a.wave - b.wave).map((row) => (
                      <li key={row.instance_id} className="up-plan__group-row">
                        <span className="hf-clip">{row.name || row.instance_id}</span>
                        <span className="mono hf-dim">{row.current_version || '—'}</span>
                        <span className="mono hf-dim">{row.arch || '—'}</span>
                        <span className="hf-sub">{waveLabel(row.wave)}</span>
                      </li>
                    ))}
                  </ul>
                ) : (
                  <p className="up-audit-empty">没有符合条件的主机。</p>
                )}
              </div>

              {ineligibleTargets.length > 0 ? (
                <div className="up-plan__group">
                  <div className="up-plan__group-head">
                    <span className="up-plan__reason">不符合 <MonoDigits>{ineligibleTargets.length}</MonoDigits></span>
                    <Button
                      variant="ghost"
                      size="sm"
                      disabled={pending !== null || ineligibleTargets.length >= scopeIds.length}
                      onClick={() => removeFromScope(ineligibleTargets.map((t) => t.instance_id))}
                    >
                      移出不符合条件的 {ineligibleTargets.length} 台
                    </Button>
                  </div>
                  <ul className="up-plan__group-list">
                    {ineligibleTargets.map((row) => (
                      <li key={row.instance_id} className="up-plan__group-row up-plan__group-row--blocked">
                        <span className="hf-clip">{row.name || row.instance_id}</span>
                        <span className="up-plan__reason">
                          {row.reason ? agentUpgradeReasonLabel(row.reason) : '不符合升级条件'}
                        </span>
                      </li>
                    ))}
                  </ul>
                </div>
              ) : null}
            </div>
          ) : !preview ? (
            <p className="hf-note">确认版本与波次后生成预览；创建批次只接受当前有效的预览。</p>
          ) : null}
        </section>

        {failure ? <Notice tone="critical">{failure.message}</Notice> : null}
      </div>
    </Modal>
  )
}
