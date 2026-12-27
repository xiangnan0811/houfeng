import type { AgentUpgradeBatchTarget } from '../../lib/agentUpgradeApi'
import type { Tone } from '../../ui'
import { agentUpgradeStateCopy } from './agentUpgradePresentation'

export type WaveSquareItem = {
  instance_id: string
  name: string
  wave: number
  state: string
  reason?: string
}

export function targetSquareClass(state: string): string {
  switch (state) {
    case 'succeeded':
      return 'is-succeeded'
    case 'failed':
      return 'is-failed'
    case 'authorized':
    case 'issued':
    case 'installed':
      return 'is-progress'
    case 'uncertain':
      return 'is-uncertain'
    case 'cancelled':
      return 'is-cancelled'
    default:
      return 'is-pending'
  }
}

export function targetTone(state: string): Tone {
  switch (state) {
    case 'succeeded':
      return 'ok'
    case 'failed':
      return 'critical'
    case 'uncertain':
      return 'stale'
    case 'authorized':
    case 'issued':
    case 'installed':
      return 'notice'
    default:
      return 'idle'
  }
}

export function batchTone(state: string): Tone {
  switch (state) {
    case 'succeeded':
      return 'ok'
    case 'failed':
      return 'critical'
    case 'completed_with_exceptions':
      return 'alert'
    case 'running':
      return 'notice'
    case 'paused':
      return 'maintenance'
    default:
      return 'idle'
  }
}

const pad2 = (n: number) => String(n).padStart(2, '0')

export function formatShortTime(iso: string | null | undefined, nowMs = Date.now()): string {
  if (!iso) return '—'
  const t = Date.parse(iso)
  if (!Number.isFinite(t)) return '—'
  const d = new Date(t)
  const now = new Date(nowMs)
  const sameDay = d.getFullYear() === now.getFullYear()
    && d.getMonth() === now.getMonth()
    && d.getDate() === now.getDate()
  const hm = `${pad2(d.getHours())}:${pad2(d.getMinutes())}`
  if (sameDay) return hm
  if (d.getFullYear() === now.getFullYear()) {
    return `${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${hm}`
  }
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}`
}

export function formatFullTime(iso: string | null | undefined): string {
  if (!iso) return ''
  const t = Date.parse(iso)
  if (!Number.isFinite(t)) return ''
  const d = new Date(t)
  return `${d.getFullYear()}/${pad2(d.getMonth() + 1)}/${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}:${pad2(d.getSeconds())}`
}

export function compareSemverDesc(a: string, b: string): number {
  const pa = a.replace(/^v/, '').split('.').map(Number)
  const pb = b.replace(/^v/, '').split('.').map(Number)
  for (let i = 0; i < 3; i++) {
    const diff = (pb[i] ?? 0) - (pa[i] ?? 0)
    if (diff !== 0) return diff
  }
  return b.localeCompare(a)
}

export function batchCompactResult(
  state: string,
  targets: readonly AgentUpgradeBatchTarget[],
  currentWave: number,
): { label: string; tone: Tone } {
  let failed = 0
  let uncertain = 0
  let progress = 0
  let pending = 0
  let succeeded = 0
  let cancelled = 0
  for (const t of targets) {
    if (t.state === 'failed') failed++
    else if (t.state === 'uncertain') uncertain++
    else if (t.state === 'authorized' || t.state === 'issued' || t.state === 'installed') progress++
    else if (t.state === 'pending') pending++
    else if (t.state === 'succeeded') succeeded++
    else if (t.state === 'cancelled') cancelled++
  }
  if (failed > 0 && state !== 'completed_with_exceptions') {
    return { label: `失败 ${failed}`, tone: 'critical' }
  }
  if (uncertain > 0) {
    return { label: `待对账 ${uncertain}`, tone: 'stale' }
  }
  if (progress > 0) {
    return { label: `进行中 ${progress}`, tone: 'notice' }
  }
  if (pending > 0 && (state === 'running' || state === 'paused')) {
    return { label: `等待放行第 ${currentWave + 1} 波`, tone: 'notice' }
  }
  if (state === 'completed_with_exceptions') {
    return { label: `完成（失败 ${failed}）`, tone: 'alert' }
  }
  if (state === 'cancelled') {
    return { label: cancelled ? `已取消 · ${succeeded}/${targets.length}` : '已取消', tone: 'idle' }
  }
  if (state === 'succeeded') {
    return { label: `已完成 · ${succeeded}/${targets.length}`, tone: 'ok' }
  }
  return { label: agentUpgradeStateCopy('batch', state).label, tone: batchTone(state) }
}
