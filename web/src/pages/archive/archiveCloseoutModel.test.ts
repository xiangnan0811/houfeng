import { describe, expect, it } from 'vitest'
import type { SubscriptionRecord, VPSAssetRecord } from '../../lib/types'
import { classifyArchiveCloseout, type FollowupLoadState } from './archiveCloseoutModel'

const archived = { vps_id: 'vps_1', archived_at: '2026-01-01', auto_renew_check: 'disabled' } as VPSAssetRecord
const ready: FollowupLoadState = { status: 'ready', items: [] }

describe('archive closeout classification', () => {
  it('does not declare an archive closed while subscription evidence is unavailable', () => {
    expect(classifyArchiveCloseout(archived, [], ready, false)).toMatchObject({ bucket: 'unknown', label: '账单待核对' })
    expect(classifyArchiveCloseout(archived, [], ready, true)).toMatchObject({ bucket: 'closed', label: '已收尾' })
  })

  it('keeps known active subscriptions as a billing risk even if other evidence is unavailable', () => {
    const active = { vps_id: 'vps_1', status: 'active' } as SubscriptionRecord
    expect(classifyArchiveCloseout(archived, [active], ready, false)).toMatchObject({ bucket: 'pending', billingRisk: true })
  })
})
