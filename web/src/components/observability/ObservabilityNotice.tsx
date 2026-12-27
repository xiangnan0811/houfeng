import type { ReactNode } from 'react'
import { Icon, type IconName, type Tone } from '../../ui'
import './observability.css'

export type ObservabilityTone = 'critical' | 'alert' | 'notice' | 'maintenance' | 'offline'

const TONE_MAP: Record<ObservabilityTone, Tone> = {
  critical: 'critical',
  alert: 'alert',
  notice: 'notice',
  maintenance: 'maintenance',
  offline: 'idle',
}

const TONE_ICON: Record<ObservabilityTone, IconName> = {
  critical: 'critical',
  alert: 'alert',
  notice: 'info',
  maintenance: 'wrench',
  offline: 'pause',
}

type ObservabilityNoticeProps = {
  tone: ObservabilityTone
  mark: string
  title: ReactNode
  detail?: ReactNode
  action?: ReactNode
  role?: 'status' | 'alert'
}

export function ObservabilityNotice({
  tone,
  mark,
  title,
  detail,
  action,
  role = 'status',
}: ObservabilityNoticeProps) {
  return (
    <div
      className={`observability-notice observability-notice--${tone}`}
      data-tone={TONE_MAP[tone]}
      role={role}
    >
      <Icon name={TONE_ICON[tone]} size={15} className="observability-notice__icon" />
      <div className="observability-notice__copy">
        <span className="observability-notice__mark">{mark}</span>
        <span className="observability-notice__text">{title}</span>
        {detail ? <span className="observability-notice__detail">{detail}</span> : null}
      </div>
      {action ? <div className="observability-notice__actions">{action}</div> : null}
    </div>
  )
}
