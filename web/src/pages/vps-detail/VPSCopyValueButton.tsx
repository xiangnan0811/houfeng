import { useState } from 'react'

import { useCopyToClipboard } from '../../lib/useCopyToClipboard'
import { Icon } from '../../ui'
import './VPSCopyValueButton.css'

type Attempt = 'idle' | 'pending' | 'copied' | 'failed'

export function VPSCopyValueButton({ value, label }: { value: string; label: string }) {
  const raw = value.trim()
  if (!raw || raw === '—') return null
  return <CopyLeaf key={raw} value={raw} label={label} />
}

function CopyLeaf({ value, label }: { value: string; label: string }) {
  const { copy } = useCopyToClipboard()
  const [attempt, setAttempt] = useState<Attempt>('idle')

  async function onCopy() {
    setAttempt('pending')
    setAttempt(await copy(value) ? 'copied' : 'failed')
  }

  const live = attempt === 'failed' ? `${label}复制失败` : attempt === 'copied' ? `${label}已复制` : ''
  return (
    <span className="vps-copy-value">
      <button
        type="button"
        className={`as-copy as-copy--${attempt}`}
        aria-label={`复制${label}`}
        title={live || `复制${label}`}
        disabled={attempt === 'pending'}
        onClick={() => void onCopy()}
        onBlur={() => { if (attempt !== 'pending') setAttempt('idle') }}
      >
        <Icon name={attempt === 'copied' ? 'check' : attempt === 'failed' ? 'x' : 'copy'} size={14} />
        {attempt === 'copied' ? '已复制' : attempt === 'failed' ? '复制失败' : null}
      </button>
      <span className="visually-hidden" aria-live="polite">{live}</span>
    </span>
  )
}
