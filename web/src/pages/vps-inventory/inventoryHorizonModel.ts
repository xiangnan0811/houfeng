import { formatDate } from '../../lib/format'
import type { Tone } from '../../ui'
import { daysUntilDate } from '../assetPageUtils'
import type { InventoryRow } from './inventoryModel'

const SPANS = [90, 180, 365]
export const RENEWAL_WINDOW_DAYS = 30

export function renewalTone(days: number | null): Tone | undefined {
  if (days == null || days > RENEWAL_WINDOW_DAYS) return undefined
  return days < 0 ? 'critical' : 'alert'
}

type Mark = { id: string; name: string; date: string; days: number; at: number; lane: 0 | 1 | null; flip: boolean; tail: number }
export type HorizonModel = { span: number; marks: Mark[]; overdue: number; due: number; beyond: number; undated: number }

/** Places every dated renewal on one scale, reserving two lanes for labels. */
export function buildHorizon(rows: InventoryRow[]): HorizonModel {
  const dated = rows.flatMap(({ vps, subscription }) => {
    const days = daysUntilDate(subscription?.renew_at)
    return days == null ? [] : [{ id: vps.vps_id, name: vps.display_name, date: formatDate(subscription?.renew_at), days }]
  }).sort((a, b) => a.days - b.days || a.name.localeCompare(b.name, 'zh-CN'))
  const span = SPANS.find((value) => dated.filter((item) => item.days <= value).length >= dated.length * 0.6) ?? SPANS[SPANS.length - 1]!
  const free = [-1, -1]
  const marks: Mark[] = []
  let labelled: Mark | null = null
  for (const item of dated) {
    if (item.days > span) break
    const at = Math.max(0, item.days) / span
    const share = (Math.min(150, item.name.length * 7.6) + (item.days < 0 ? 62 : 44)) / 880
    const start = Math.min(at, 1 - share)
    const lane = start >= free[1]! ? 1 : start >= free[0]! ? 0 : null
    const mark: Mark = { ...item, at, lane, flip: at > 1 - share, tail: 0 }
    if (lane !== null) {
      free[lane] = start + share
      labelled = mark
    } else if (labelled) labelled.tail += 1
    marks.push(mark)
  }
  return {
    span,
    marks,
    overdue: dated.filter((item) => item.days < 0).length,
    due: dated.filter((item) => item.days <= RENEWAL_WINDOW_DAYS).length,
    beyond: dated.length - marks.length,
    undated: rows.length - dated.length,
  }
}
