import { visualAttrs } from '../../ui/visualAttrs'
import type { CSSProperties } from 'react'

import { Meter, toneStyle } from '../../ui'
import { renewalTimingLabel } from '../assetPageUtils'
import type { InventoryRow, SubscriptionEvidenceStatus } from './inventoryModel'
import { buildHorizon, RENEWAL_WINDOW_DAYS, renewalTone } from './inventoryHorizonModel'

const DAY = 86_400_000

/** Renewal dates are UTC calendar days, so the scale's months are too. */
function monthStarts(span: number): Array<{ key: number; at: number; label: string }> {
  const now = new Date()
  const today = Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate())
  const months = []
  for (let step = 1; ; step += 1) {
    const start = Date.UTC(now.getUTCFullYear(), now.getUTCMonth() + step, 1)
    const at = (start - today) / DAY / span
    if (at > 0.985) return months
    months.push({ key: start, at, label: `${new Date(start).getUTCMonth() + 1} 月` })
  }
}

const place = (at: number): CSSProperties => ({ '--at': `${(at * 100).toFixed(3)}%` }) as CSSProperties

export function RenewalHorizon({ rows, evidence, selectedID, onSelect }: {
  rows: InventoryRow[]
  evidence: SubscriptionEvidenceStatus
  selectedID: string | null
  onSelect: (vpsID: string) => void
}) {
  if (evidence === 'loading') return <p className="inv-horizon__state">订阅加载中…</p>
  if (evidence === 'error') return <p className="inv-horizon__state">订阅加载失败，续费日未知</p>
  const model = buildHorizon(rows)
  if (model.marks.length === 0 && model.beyond === 0) return <p className="inv-horizon__state">{`${model.undated} 台均无续费日`}</p>
  const months = monthStarts(model.span)
  return (
    <div className="inv-horizon">
      <div className="inv-horizon__scale" {...visualAttrs({ '--days': model.span } as CSSProperties)}>
        <span className="inv-horizon__window" {...visualAttrs(place(RENEWAL_WINDOW_DAYS / model.span))} />
        <span className="inv-horizon__ruler" />
        <ol className="inv-horizon__marks">
          {model.marks.map((mark) => (
            <li key={mark.id} {...visualAttrs({ ...place(mark.at), ...toneStyle(renewalTone(mark.days) ?? 'maintenance') })} data-lane={mark.lane ?? undefined} data-flip={mark.flip || undefined}>
              <button type="button" aria-pressed={mark.id === selectedID} aria-label={`${mark.name} ${mark.date} ${renewalTimingLabel(mark.days)}`} onClick={() => onSelect(mark.id)}>
                {mark.lane === null ? null : (
                  <span className="inv-horizon__label"><span>{mark.name}</span><b>{mark.days < 0 ? `逾期 ${-mark.days} 天` : `${mark.days} 天`}</b>{mark.tail > 0 ? <i>+{mark.tail}</i> : null}</span>
                )}
                <span className="inv-horizon__tip" aria-hidden="true">{mark.name}<b>{mark.date}</b>{renewalTimingLabel(mark.days)}</span>
              </button>
            </li>
          ))}
        </ol>
      </div>
      <div className="inv-horizon__axis" aria-hidden="true">
        <span {...visualAttrs(place(0))}>今天</span>
        {months.filter((month) => month.at > 0.05).map((month) => <span key={month.key} data-near={month.at < 0.16 || undefined} {...visualAttrs(place(month.at))}>{month.label}</span>)}
        <span {...visualAttrs(place(1))}>{model.span} 天</span>
      </div>
      {model.beyond > 0 || model.undated > 0 ? (
        <p className="inv-horizon__note">
          {[model.beyond > 0 ? `${model.beyond} 台在 ${model.span} 天之后` : '', model.undated > 0 ? `${model.undated} 台无续费日` : ''].filter(Boolean).join(' · ')}
        </p>
      ) : null}
    </div>
  )
}

/** Days left on the same 90-day scale for every row: the shorter the fuse, the sooner the bill. */
export function RenewalFuse({ days }: { days: number }) {
  return <Meter value={Math.min(90, Math.max(0, days))} max={90} tone={renewalTone(days)} />
}
