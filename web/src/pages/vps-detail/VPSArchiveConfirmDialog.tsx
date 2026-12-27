import { useId } from 'react'
import { Notice } from '../../ui'

import { ArchiveBlockerDetails } from '../../components/ArchiveBlockerDetails'
import { Button, Input, Modal } from '../../components/atoms'
import type { ArchiveBlockerDetail, ArchiveReview } from '../../lib/types'
import {
  ARCHIVE_IMPACT_NOTE,
  NEVER_CONNECTED_CHECKBOX_LABEL,
  NEVER_CONNECTED_EXPLANATION,
  archiveImpactRows,
  archiveInformationalWarnings,
  archiveOutcomeCopy,
  canConfirmArchive,
  connectedEvidenceLines,
  skipsArchiveObservation,
} from './archiveConfirmModel'
import './VPSDialogs.css'

type InlineBlocker = (detail: ArchiveBlockerDetail, kind: 'service-status' | 'domain-status' | 'residual' | 'restore') => void

export type VPSArchiveConfirmDialogProps = {
  open: boolean
  title: string
  confirmLabel: string
  submitting: boolean
  displayName: string
  review: ArchiveReview | null
  loading: boolean
  error: string | null
  reason: string
  confirmationName: string
  neverConnectedConfirmed: boolean
  confirmDisabled: boolean
  onReasonChange: (value: string) => void
  onConfirmationNameChange: (value: string) => void
  onNeverConnectedChange: (checked: boolean) => void
  onConfirm: () => void
  onCancel: () => void
  onRetry: () => void
  vpsId: string
  onInlineBlocker: InlineBlocker
}

export function VPSArchiveConfirmDialog({
  open,
  title,
  confirmLabel,
  submitting,
  displayName,
  review,
  loading,
  error,
  reason,
  confirmationName,
  neverConnectedConfirmed,
  confirmDisabled,
  onReasonChange,
  onConfirmationNameChange,
  onNeverConnectedChange,
  onConfirm,
  onCancel,
  onRetry,
  vpsId,
  onInlineBlocker,
}: VPSArchiveConfirmDialogProps) {
  const explanationId = useId()
  const showForm = canConfirmArchive(review, loading)
  const neverConnected = skipsArchiveObservation(review?.online_evidence)
  const showAttest = showForm && Boolean(review?.online_evidence?.manual_confirmation_required)
  const outcome = archiveOutcomeCopy(review?.vps.display_name?.trim() || displayName)
  const warnings = review ? archiveInformationalWarnings(review.warnings, neverConnected) : []
  const evidence = review ? connectedEvidenceLines(review.online_evidence, review.monitoring_instance_links) : []
  const noteExplanation = neverConnected && !showAttest ? NEVER_CONNECTED_EXPLANATION : null
  const showNotes = Boolean(noteExplanation) || warnings.length > 0 || evidence.length > 0
  const noteTitle = warnings.length === 0 && evidence.length > 0 && !noteExplanation ? '安全观察' : '需要知道'
  const confirmName = review?.vps.display_name ?? displayName

  return (
    <Modal
      open={open}
      onClose={onCancel}
      title={title}
      dialogRole="alertdialog"
      size="lg"
      contentClassName="as-dialog"
      footer={(
        <>
          <p className={error ? 'as-dialog__say is-error' : 'as-dialog__say'} {...(error ? { role: 'alert' } : {})}>{error}</p>
          <Button variant="secondary" disabled={submitting} onClick={onCancel}>取消</Button>
          <Button variant="danger" disabled={confirmDisabled} onClick={onConfirm}>{confirmLabel}</Button>
        </>
      )}
    >
      <div className="as-arch">
        {review && !loading ? <ArchiveStop review={review} error={error} vpsId={vpsId} onInline={onInlineBlocker} /> : null}
        <section aria-labelledby="archive-outcome-title">
          <h4 id="archive-outcome-title">会发生什么</h4>
          <p>{outcome.lead}</p>
          <p className="is-quiet">{outcome.aside}</p>
          {loading ? <p className="as-empty" role="status">正在检查归档资格…</p> : null}
          {!loading && !review ? <Notice tone="alert" action={<Button size="sm" variant="ghost" onClick={onRetry}>重试加载</Button>}>归档资格暂未加载成功，请重试或关闭。</Notice> : null}
          {review && !loading ? (
            <>
              <dl>{archiveImpactRows(review).map((row) => <div key={row.label}><dt>{row.label}</dt><dd>{row.value}</dd></div>)}</dl>
              <details className="as-diag"><summary>哪些会保留</summary><p className="is-quiet">{ARCHIVE_IMPACT_NOTE}</p></details>
            </>
          ) : null}
        </section>
        {review && !loading ? (
          <section>
            {showNotes ? (
              <>
                <h4>{noteTitle}</h4>
                <ul>
                  {noteExplanation ? <li>{noteExplanation}</li> : null}
                  {warnings.map((warning) => <li key={warning} className="is-warn">{warning}</li>)}
                  {evidence.map((line) => <li key={line}>{line}</li>)}
                </ul>
              </>
            ) : null}
            {showForm ? (
              <div className="as-arch__form" role="group" aria-labelledby="archive-confirm-title">
                <h4 id="archive-confirm-title">请确认</h4>
                {showAttest ? (
                  <label className="as-arch__attest">
                    <input type="checkbox" checked={neverConnectedConfirmed} disabled={submitting} aria-label={NEVER_CONNECTED_CHECKBOX_LABEL} aria-required="true" aria-describedby={explanationId} onChange={(event) => onNeverConnectedChange(event.target.checked)} />
                    <span>{NEVER_CONNECTED_CHECKBOX_LABEL}<small id={explanationId}>{NEVER_CONNECTED_EXPLANATION}</small></span>
                  </label>
                ) : null}
                <Input label="归档原因" required value={reason} disabled={submitting} onChange={(event) => onReasonChange(event.target.value)} />
                <Input label="输入 VPS 名称确认归档" required value={confirmationName} placeholder={confirmName} hint={`需要完整匹配：${confirmName}`} disabled={submitting} onChange={(event) => onConfirmationNameChange(event.target.value)} />
              </div>
            ) : null}
          </section>
        ) : null}
      </div>
    </Modal>
  )
}

function ArchiveStop({
  review,
  error,
  vpsId,
  onInline,
}: {
  review: ArchiveReview
  error: string | null
  vpsId: string
  onInline: InlineBlocker
}) {
  if ((review.blocker_details?.length ?? 0) > 0) {
    return (
      <section className="as-arch__stop" aria-labelledby="archive-stop-title">
        <h4 id="archive-stop-title">归档前仍有需要处理的事项。</h4>
        <ArchiveBlockerDetails details={review.blocker_details} vpsId={vpsId} onInline={onInline} />
      </section>
    )
  }
  if (review.blockers.length > 0) {
    return (
      <section className="as-arch__stop" aria-labelledby="archive-stop-title">
        <h4 id="archive-stop-title">归档前仍有需要处理的事项。</h4>
        <ul className="asset-lifecycle-confirm__blockers">
          {review.blockers.map((blocker) => <li key={blocker}>{blocker}</li>)}
        </ul>
      </section>
    )
  }
  if (!review.eligible) {
    return (
      <p className="as-arch__stop" role={error ? undefined : 'alert'}>
        当前不能归档。请根据审查处理对象，不要把这次拒绝理解成归档已经失败。
      </p>
    )
  }
  return null
}
