import type { ReactNode } from 'react'
import { State, type Tone } from '../../ui'

import type { VPSOverviewSectionState } from '../../lib/types'
import type { DiagnosticNote, OverviewObservationTone } from '../../lib/vpsOverviewPresentation'
import { VPSOverviewFreshnessRetry, VPSOverviewFreshnessTime } from './VPSOverviewFreshness'
import { When } from './VPSWhen'
import { overviewSourceReason, overviewSourceStateLabel } from './vpsOverviewFreshness'

export type VPSObservationRowModel = {
  key: string
  project: string
  ariaLabel?: string
  conclusion: string
  conclusionTone?: OverviewObservationTone | ''
  description?: string
  diagnostics?: DiagnosticNote[]
  section?: VPSOverviewSectionState
  sourceLabel?: string
  time?: string | null
  lastSuccessAt?: string | null
  timeLabel?: string
  action?: ReactNode
  onRetry?: () => void
  retrying?: boolean
  retryScope?: string
  retryMode?: 'refresh' | 'retry'
  retained?: boolean
  secondaryReason?: string | null
}

const TONES: Record<string, Tone> = { ok: 'ok', notice: 'notice', alert: 'alert', unknown: 'idle' }

export function VPSDiagnostics({ items }: { items?: DiagnosticNote[] | undefined }) {
  if (!items?.length) return null
  return (
    <details className="as-diag">
      <summary>诊断信息</summary>
      <dl>{items.map((item, index) => <div key={`${item.label}-${index}`}><dt>{item.label}</dt><dd>{item.detail}</dd></div>)}</dl>
    </details>
  )
}

/** 各观测来源的结论：结论在前，来源时间与操作在后。 */
export function VPSObservationRows({ rows, ariaLabel }: { rows: VPSObservationRowModel[]; labelledBy?: string; ariaLabel?: string }) {
  return (
    <ul className="as-verdicts" aria-label={ariaLabel}>
      {rows.map((row) => {
        const { section } = row
        const sourceLabel = row.sourceLabel || row.project
        const retained = row.retained === true
        const reason = row.secondaryReason ?? (section ? overviewSourceReason(section, sourceLabel, { retained }) : null)
        const stateLabel = section ? overviewSourceStateLabel(section) : null
        const degraded = section?.state === 'stale' || section?.state === 'unavailable'
        // A lost heartbeat is the conclusion; “未知” is only its consequence.
        const conclusion = section?.reason_code === 'monitoring_heartbeat_stale' && stateLabel ? stateLabel : row.conclusion.trim()
        const description = row.description?.trim()
        const showState = stateLabel && stateLabel !== conclusion && !(retained && section?.state === 'unavailable')
        const tone = conclusion === '严重' ? 'critical' : section?.state === 'stale' ? 'stale' : TONES[row.conclusionTone || 'unknown'] ?? 'idle'
        return (
          <li key={row.key} className="as-verdict" aria-label={row.ariaLabel || row.project}>
            <span className="as-verdict__name">{row.project}</span>
            <State tone={tone} mark="icon">{conclusion || stateLabel || '—'}</State>
            {description && description !== conclusion ? <p>{description}</p> : null}
            {reason ? <p className="as-verdict__reason">{reason}</p> : null}
            <VPSDiagnostics items={row.diagnostics} />
            <div className="as-verdict__foot">
              {showState && conclusion ? <span className="as-verdict__state">{stateLabel}</span> : null}
              {section
                ? <VPSOverviewFreshnessTime section={section} fallback={row.time ?? null} lastSuccessAt={row.lastSuccessAt ?? null} timeLabel={row.timeLabel || '数据时间'} bare />
                : row.time ? <When value={row.time} /> : null}
              <span className="as-verdict__do">
                {row.action}
                {degraded && row.onRetry ? (
                  <VPSOverviewFreshnessRetry
                    sourceLabel={sourceLabel}
                    onRetry={row.onRetry}
                    retrying={Boolean(row.retrying)}
                    mode={row.retryMode ?? (section?.state === 'stale' ? 'refresh' : 'retry')}
                    scopeLabel={row.retryScope ?? '概览'}
                  />
                ) : null}
              </span>
            </div>
          </li>
        )
      })}
    </ul>
  )
}
