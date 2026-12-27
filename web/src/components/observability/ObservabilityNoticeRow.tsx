import type { ReactNode } from 'react'
import type { Tone } from '../../ui'
import { Timestamp } from '../atoms'
import type { ObservabilityTone } from './ObservabilityNotice'
import './observability.css'

const TONE_MAP: Record<ObservabilityTone, Tone> = {
  critical: 'critical',
  alert: 'alert',
  notice: 'notice',
  maintenance: 'maintenance',
  offline: 'idle',
}

type ObservabilityNoticeRowProps = {
  tone: ObservabilityTone
  mark: string
  title: ReactNode
  detail?: ReactNode | undefined
  meta?: ReactNode | undefined
  time?: string | undefined
  timeLabel?: string | undefined
}

export function ObservabilityNoticeRow({
  tone,
  mark,
  title,
  detail,
  meta,
  time,
  timeLabel,
}: ObservabilityNoticeRowProps) {
  const showMeta = (meta != null && meta !== '') || Boolean(time) || Boolean(timeLabel)
  return (
    <li
      className={`observability-notice-row observability-notice-row--${tone}`}
      data-tone={TONE_MAP[tone]}
    >
      <div className="observability-notice-row__copy">
        <span className="observability-notice-row__dot" aria-hidden="true" />
        <span className="observability-notice-row__mark">{mark}</span>
        <span className="observability-notice-row__title">{title}</span>
        {detail ? <span className="observability-notice-row__detail">{detail}</span> : null}
      </div>
      {showMeta ? (
        <p className="observability-notice-row__meta">
          {meta ? <>{meta}{time || timeLabel ? ' · ' : null}</> : null}
          {timeLabel ? <>{timeLabel} </> : null}
          {time ? <Timestamp value={time} mode="absolute" /> : null}
        </p>
      ) : null}
    </li>
  )
}
