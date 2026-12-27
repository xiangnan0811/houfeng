import { useEffect, useMemo, useState } from 'react'
import { Link, useLocation, useParams } from 'react-router-dom'

import { Button } from '../../../components/atoms'
import { ApiError } from '../../../lib/apiRequest'
import { capabilityFlagsForSession } from '../../../lib/auth-client'
import { useAuth } from '../../../lib/auth-context'
import { createRecordSecurityController, type RecordSecurityController } from '../../../lib/recordSecurity'
import { getEvidenceSnapshot } from '../../../lib/recordsApi'
import type { EvidenceFieldDecision, EvidenceSnapshotRead } from '../../../lib/types'
import { comparisonEntryHref } from '../compare/comparisonQueryState'
import { DraftWriteInvalidatedError, openIndexedDBDraftBuffer } from '../draftBuffer'
import { EvidenceBlueprintVisual } from './EvidenceBlueprintVisual'
import { decideRegisteredEvidenceRender } from './EvidenceRendererRegistry'
import { evidenceKindLabel, formatDuration, identityTypeLabel, presentGeneratedEvidenceTitle, QUALITY_BADGE_LABELS } from './evidencePresentation'
import { wholeUtcDays } from './windowText'
import { cx, Notice, PageHead, Panel, State, type Tone } from '../../../ui'
import './SubjectWorkspace.css'

type LoadState =
  | { status: 'loading' }
  | { status: 'not-found' }
  | { status: 'error'; message: string; code: string | null }
  | { status: 'ready'; snapshot: EvidenceSnapshotRead }

type SettledLoad = Exclude<LoadState, { status: 'loading' }>

const REDACTION_LABELS: Record<EvidenceFieldDecision['action'], string> = {
  included: '保留',
  stripped: '已剥离',
  masked: '已遮罩',
  forbidden: '禁止',
}

const pad2 = (n: number) => String(n).padStart(2, '0')

function fmtRange(startIso: string, endIso: string): string {
  const s = new Date(startIso)
  const e = new Date(endIso)
  if (Number.isNaN(s.getTime()) || Number.isNaN(e.getTime())) return `${startIso} → ${endIso}`
  const sameDay = s.getFullYear() === e.getFullYear() && s.getMonth() === e.getMonth() && s.getDate() === e.getDate()
  const left = `${pad2(s.getMonth() + 1)}-${pad2(s.getDate())} ${pad2(s.getHours())}:${pad2(s.getMinutes())}`
  const leftHm = `${pad2(s.getHours())}:${pad2(s.getMinutes())}`
  const rightHm = `${pad2(e.getHours())}:${pad2(e.getMinutes())}`
  if (sameDay && leftHm === rightHm) return left
  const right = sameDay
    ? rightHm
    : `${pad2(e.getMonth() + 1)}-${pad2(e.getDate())} ${rightHm}`
  return `${left}–${right}`
}

function fmtStamp(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}`
}

function describeLoadFailure(error: unknown): SettledLoad {
  if (error instanceof ApiError) {
    const code = typeof error.code === 'string' ? error.code : null
    if (error.status === 404 || error.status === 403 || code === 'resource_not_found') return { status: 'not-found' }
    return { status: 'error', message: error.message || '无法加载证据快照。', code }
  }
  return { status: 'error', message: '无法加载证据快照。', code: null }
}

function subjectHref(type: string, id: string): string | null {
  const clean = id.trim()
  if (!clean) return null
  if (type === 'vps') return `/vps/${encodeURIComponent(clean)}/evidence`
  if (type === 'monitoring_instance') return `/monitoring/${encodeURIComponent(clean)}/evidence`
  if (type === 'target') return `/targets/${encodeURIComponent(clean)}/evidence`
  return null
}

function identityName(id: EvidenceSnapshotRead['subject']): string {
  return id.display_name?.trim() || id.id
}

function formatIdentityPair(id: EvidenceSnapshotRead['subject']): string {
  const name = identityName(id)
  if (id.type === 'comparison') return name
  const typeLabel = identityTypeLabel(id.type)
  return typeLabel === name ? name : `${typeLabel} · ${name}`
}

function coverageSummary(snap: EvidenceSnapshotRead): { text: string; warn: boolean } {
  const q = snap.quality
  const label = QUALITY_BADGE_LABELS[q.status] ?? q.status
  if (q.bucket_count > 0) {
    const expected = q.bucket_count + q.gap_count
    const ratio = `${q.bucket_count}/${expected}`
    if (q.partial || q.gap_count > 0) return { text: `${ratio} · 部分覆盖`, warn: true }
    return { text: `${ratio} · ${label}`, warn: false }
  }
  return {
    text: q.truncated ? `${label} · 已截断` : label,
    warn: q.partial || q.truncated || q.status !== 'complete',
  }
}

/**
 * 证据快照页：像一张带图签的图纸（左 1fr 共用时间轴图纸 + 右 280px 图签栏）。
 * 严格保留 decideRegisteredEvidenceRender 闭集校验和安全清理作用域。
 */
export function EvidenceSnapshotPage() {
  const auth = useAuth()
  const { comparison } = capabilityFlagsForSession(auth)
  const { evidenceId } = useParams()
  const location = useLocation()
  const snapshotId = evidenceId?.trim() ?? ''
  const [retryToken, setRetryToken] = useState(0)
  const userId = auth.user?.user_id ?? ''
  const store = useMemo(() => openIndexedDBDraftBuffer(), [])
  const requestKey = `${userId}:${snapshotId}:${retryToken}`
  const [result, setResult] = useState<{ key: string; load: SettledLoad } | null>(null)

  useEffect(() => {
    if (!snapshotId || !userId) return
    const controller = new AbortController()
    let security: RecordSecurityController | undefined
    let active = true
    const userScope = store.captureScope(userId)
    void Promise.all([getEvidenceSnapshot(snapshotId, controller.signal), userScope])
      .then(async ([snapshot, capturedUser]) => {
        if (snapshot.snapshot_id !== snapshotId) throw new ApiError(404, 'resource not found')
        const sourceScope = await store.captureScope(userId, snapshot.record_id)
        await store.validateScopes([capturedUser, sourceScope])
        if (!active) return
        security = createRecordSecurityController(snapshot.record_id, userId, 0, () => {
          active = false
          controller.abort()
          setResult({ key: requestKey, load: { status: 'not-found' } })
        })
        if (!security.bindRecordId(snapshot.record_id)) return
        setResult({ key: requestKey, load: { status: 'ready', snapshot } })
      })
      .catch((error: unknown) => {
        if (!active) return
        if (error instanceof DOMException && error.name === 'AbortError') return
        setResult({
          key: requestKey,
          load: error instanceof DraftWriteInvalidatedError ? { status: 'not-found' } : describeLoadFailure(error),
        })
      })
    return () => {
      active = false
      controller.abort()
      security?.dispose()
    }
  }, [snapshotId, requestKey, store, userId])

  const load: LoadState = !snapshotId
    ? { status: 'not-found' }
    : result?.key === requestKey
      ? result.load
      : { status: 'loading' }

  if (load.status === 'loading') {
    return (
      <div className="hf-page ev-page">
        <PageHead title="证据快照" />
        <Panel><div className="ev-state-row" role="status">正在加载证据快照…</div></Panel>
      </div>
    )
  }

  if (load.status === 'not-found') {
    return (
      <div className="hf-page ev-page">
        <PageHead title="证据快照" />
        <Panel>
          <div className="ev-state-row" role="status">
            <span>快照不存在，或当前账号无权查看。</span>
            <Link className="btn sm secondary" to="/records">返回运维记录</Link>
          </div>
        </Panel>
      </div>
    )
  }

  if (load.status === 'error') {
    return (
      <div className="hf-page ev-page">
        <PageHead title="证据快照" />
        <Panel>
          <div className="ev-state-row" role="alert">
            <span>无法加载证据：{load.message}</span>
            <Button size="sm" variant="secondary" onClick={() => setRetryToken((v) => v + 1)}>重试</Button>
          </div>
        </Panel>
      </div>
    )
  }

  const snapshot = load.snapshot
  const renderDecision = decideRegisteredEvidenceRender(snapshot)
  const recordHref = snapshot.record_id.trim() ? `/records/${encodeURIComponent(snapshot.record_id)}` : null
  const subHref = subjectHref(snapshot.subject.type, snapshot.subject.id)
  const coverage = coverageSummary(snapshot)
  const redacted = snapshot.redaction.filter((item) => item.action !== 'included')
  const stateTone: Tone = snapshot.quality.status === 'complete' ? 'ok' : snapshot.quality.status === 'partial' ? 'alert' : 'stale'
  const canJoinCompare = comparison

  const blueprint = renderDecision.status === 'rendered' && snapshot.kind !== 'comparison.result' ? <EvidenceBlueprintVisual snapshot={snapshot} /> : null

  return (
    <div className="hf-page ev-page">
      <PageHead
        title={presentGeneratedEvidenceTitle(snapshot.title) || '证据快照'}
        meta={
          <>
            <span>{evidenceKindLabel(snapshot.kind)}</span>
            <State tone={stateTone} mark="dot">
              {QUALITY_BADGE_LABELS[snapshot.quality.status] ?? snapshot.quality.status}
              {snapshot.quality.truncated ? ' · 已截断' : ''}
            </State>
            {!snapshot.source_available ? <State tone="notice" mark="none">来源已不可用</State> : null}
            {snapshot.quality.backfilled_count > 0 ? <State tone="notice" mark="none">含回填样本</State> : null}
          </>
        }
      />

      {!snapshot.source_available ? (
        <Notice tone="notice">原始观测来源当前不可用，此处展示已固化的不可变快照副本。</Notice>
      ) : null}

      {/* Blueprint Layout: Left 1fr drawing + Right 280px Title Block */}
      <div className="ev-snap-grid">
        <div>
          {renderDecision.status === 'rendered' ? (
            blueprint ?? renderDecision.node
          ) : (
            <Panel>
              <div className="ev-state-row" role="status">
                <span>当前客户端无法安全展示这种证据（{snapshot.kind}），已隐藏原始内容。</span>
              </div>
            </Panel>
          )}
        </div>

        <aside className="ev-titleblock" aria-label="快照图签">
          <Panel flush>
            <section className="ev-tb-sec">
              <div className="ev-tb-head">图签</div>
              <dl className="ev-tb-facts">
                <div className="ev-tb-fact">
                  <dt>主体</dt>
                  <dd>
                    {subHref ? (
                      <Link className="text-link" to={subHref} state={location.state}>
                        {formatIdentityPair(snapshot.subject)}
                      </Link>
                    ) : (
                      formatIdentityPair(snapshot.subject)
                    )}
                  </dd>
                </div>
                <div className="ev-tb-fact">
                  <dt>来源</dt>
                  <dd>{formatIdentityPair(snapshot.source)}</dd>
                </div>
                <div className="ev-tb-fact">
                  <dt>观测范围</dt>
                  <dd className="mono">{wholeUtcDays(snapshot.actual_window.start, snapshot.actual_window.end) ?? fmtRange(snapshot.actual_window.start, snapshot.actual_window.end)}</dd>
                </div>
                <div className="ev-tb-fact">
                  <dt>精度</dt>
                  <dd>{snapshot.actual_precision_seconds > 0 ? formatDuration(snapshot.actual_precision_seconds) : '不适用'}</dd>
                </div>
                <div className="ev-tb-fact">
                  <dt>覆盖</dt>
                  <dd className={cx('mono', coverage.warn && 'is-warn')}>{coverage.text}</dd>
                </div>
                <div className="ev-tb-fact">
                  <dt>捕获时间</dt>
                  <dd className="mono">{fmtStamp(snapshot.captured_at)}</dd>
                </div>
                <div className="ev-tb-fact">
                  <dt>修订</dt>
                  {(() => {
                    const revText = snapshot.source_revision || snapshot.producer_version
                    const shortRev = revText.length > 20 ? `${revText.slice(0, 12)}…` : revText
                    return <dd className="mono" title={revText}>{shortRev}</dd>
                  })()}
                </div>
              </dl>
            </section>

            {(recordHref || canJoinCompare) ? (
              <section className="ev-tb-sec ev-tb-actions">
                {recordHref ? (
                  <Link className="btn md secondary" to={recordHref} state={location.state}>
                    打开记录
                  </Link>
                ) : null}
                {canJoinCompare ? (
                  <Link
                    className="btn md primary"
                    to={comparisonEntryHref({ items: [{ snapshot_id: snapshot.snapshot_id }] })}
                    state={location.state}
                  >
                    加入比较
                  </Link>
                ) : null}
              </section>
            ) : null}

            <section className="ev-tb-sec">
              <details className="ev-tb-tech">
                <summary>
                  <span>技术细节</span>
                  <span className="hf-dim">{redacted.length > 0 ? `${redacted.length} 项脱敏` : '展开'}</span>
                </summary>
                <dl className="ev-tb-tech__dl">
                  <div><dt>快照 ID</dt><dd className="mono">{snapshot.snapshot_id}</dd></div>
                  <div><dt>引用时间</dt><dd className="mono">{fmtStamp(snapshot.referenced_at)}</dd></div>
                  <div><dt>Schema</dt><dd className="mono">{snapshot.kind}/v{snapshot.schema_version} · {snapshot.renderer_version}</dd></div>
                  <div><dt>请求窗口</dt><dd className="mono">{fmtRange(snapshot.requested_window.start, snapshot.requested_window.end)}</dd></div>
                  <div><dt>生成版本</dt><dd className="mono">{snapshot.producer_version} · {snapshot.calculation_version}</dd></div>
                  <div><dt>水印</dt><dd className="mono">{snapshot.source_watermark || '—'}</dd></div>
                  <div><dt>保留策略</dt><dd>{snapshot.retention.immutable ? '不可变快照' : '可变'}</dd></div>
                </dl>
                {redacted.length > 0 ? (
                  <ul className="ev-tb-redaction" aria-label="字段处理">
                    {redacted.map((item) => (
                      <li key={`${item.path}-${item.action}`}>
                        <code className="mono">{item.path}</code>
                        <span>{REDACTION_LABELS[item.action]}</span>
                      </li>
                    ))}
                  </ul>
                ) : null}
              </details>
            </section>
          </Panel>
        </aside>
      </div>
    </div>
  )
}
