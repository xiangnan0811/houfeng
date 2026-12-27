import type { SubscriptionRecord, VPSAssetRecord, VPSFollowupRecord } from '../../lib/types'
import type { Tone } from '../../ui'

export type FollowupLoadState =
  | { status: 'loading' }
  | { status: 'ready'; items: VPSFollowupRecord[] }
  | { status: 'error'; error: string }

export const LOADING_FOLLOWUPS: FollowupLoadState = { status: 'loading' }
export type CloseoutBucket = 'pending' | 'closed' | 'unknown'
export type ArchiveCloseoutInfo = {
  bucket: CloseoutBucket
  label: string
  tone: Tone
  billingRisk: boolean
  unrecordedEnd: boolean
  canRetryFollowups: boolean
  followupError?: string
}

/** A closeout is complete only after followups and historical subscriptions have been checked. */
export function classifyArchiveCloseout(
  vps: VPSAssetRecord,
  subs: readonly SubscriptionRecord[],
  followupState: FollowupLoadState = LOADING_FOLLOWUPS,
  subscriptionsAvailable = true,
): ArchiveCloseoutInfo {
  const check = vps.auto_renew_check ?? 'unchecked'
  const activeSub = subs.some((subscription) => subscription.vps_id === vps.vps_id && subscription.status === 'active')
  const unrecordedEnd = !vps.archived_at
  const canRetryFollowups = followupState.status === 'error'
  const errExtra = followupState.status === 'error' ? { followupError: followupState.error } : {}

  if (check === 'enabled' || activeSub) {
    return { bucket: 'pending', label: '可能仍在扣费', tone: 'alert', billingRisk: true, unrecordedEnd, canRetryFollowups, ...errExtra }
  }
  if (check === 'unchecked') {
    return { bucket: 'pending', label: '待核对续费', tone: 'alert', billingRisk: true, unrecordedEnd, canRetryFollowups, ...errExtra }
  }
  if (followupState.status === 'ready') {
    const pending = followupState.items.filter((item) => item.status === 'pending')
    if (pending.some((item) => item.kind === 'potential_charge')) {
      return { bucket: 'pending', label: '待核对续费', tone: 'alert', billingRisk: true, unrecordedEnd, canRetryFollowups: false }
    }
    if (pending.length > 0) {
      return { bucket: 'pending', label: pending.length === 1 ? '1 项待收尾' : `${pending.length} 项待收尾`, tone: 'notice', billingRisk: false, unrecordedEnd, canRetryFollowups: false }
    }
    if (unrecordedEnd) {
      return { bucket: 'pending', label: '未记录归档日', tone: 'notice', billingRisk: false, unrecordedEnd: true, canRetryFollowups: false }
    }
    if (!subscriptionsAvailable) {
      return { bucket: 'unknown', label: '账单待核对', tone: 'notice', billingRisk: false, unrecordedEnd: false, canRetryFollowups: false }
    }
    return { bucket: 'closed', label: '已收尾', tone: 'ok', billingRisk: false, unrecordedEnd: false, canRetryFollowups: false }
  }
  if (unrecordedEnd) {
    return { bucket: 'pending', label: '未记录归档日', tone: 'notice', billingRisk: false, unrecordedEnd: true, canRetryFollowups, ...errExtra }
  }
  if (followupState.status === 'error') {
    return { bucket: 'unknown', label: '待办加载失败', tone: 'alert', billingRisk: false, unrecordedEnd: false, canRetryFollowups: true, ...errExtra }
  }
  return { bucket: 'unknown', label: '核对事项中…', tone: 'idle', billingRisk: false, unrecordedEnd: false, canRetryFollowups: false }
}
