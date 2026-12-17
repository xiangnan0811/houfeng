import { describe, expect, it } from 'vitest'

import type { RecordTrashItem, RecordTrashPolicyStatus } from '../../../lib/types'
import {
  buildRecordTrashUpdate,
  formatDecimalBytes,
  recordTrashBoundary,
  recordTrashCapacityPressure,
  recordTrashCleanupActive,
  recordTrashCleanupEstimate,
  recordTrashCleanupUrgency,
  recordTrashDashboardAttention,
  recordTrashEstimateUrgency,
  recordTrashFilterCounts,
  recordTrashItemMatches,
  sortRecordTrashItems,
} from './recordTrashPresentation'
import { parseRecordTrashPageQuery, recordTrashPagePath } from './recordTrashRoutes'

const NOW = Date.parse('2026-12-15T00:00:00Z')
const HOUR = 3_600_000

const STATUS: RecordTrashPolicyStatus = {
  version: 1,
  retention_days: 30,
  capacity_bytes: 1_000_000,
  status: 'active',
  first_enabled_at: null,
  managed_bytes: 0,
  protected_bytes: 0,
  total_bytes: 0,
  protected_count: 0,
  pending_count: 0,
  physical_released_bytes: null,
  next_expiry_at: null,
  supported: true,
  enabled: true,
  enabled_at: '2026-12-01T00:00:00Z',
  observed_at: '2026-12-15T00:00:00Z',
  earliest_cleanup_at: null,
  attention_cleanup_at: null,
  total_count: 0,
  overdue_count: 0,
  over_capacity_bytes: 0,
  grace_count: 0,
  attention_count: 0,
}

function item(id: string, overrides: Partial<RecordTrashItem> = {}): RecordTrashItem {
  return {
    record_id: id,
    title: id,
    current_revision_id: `rrv_${id}`,
    lock_version: 1,
    authorization_epoch: 1,
    trashed_at: '2026-12-01T00:00:00Z',
    logical_bytes: 100,
    protected: false,
    overdue: false,
    grace_until: null,
    earliest_cleanup_at: null,
    suggested: false,
    ...overrides,
  }
}

describe('recordTrashBoundary', () => {
  it.each([
    [{ total_count: 0 }, 'empty'],
    [{ total_count: 4 }, 'within'],
    [{ total_count: 4, overdue_count: 1 }, 'attention'],
    [{ total_count: 4, over_capacity_bytes: 1 }, 'attention'],
    [{ total_count: null }, 'unknown'],
    [{ total_count: 0, over_capacity_bytes: null }, 'unknown'],
  ] as const)('classifies %o as %s', (overrides, expected) => {
    expect(recordTrashBoundary({ ...STATUS, ...overrides })).toBe(expected)
  })
})

describe('recordTrashCleanupUrgency', () => {
  it('uses the 24 hour and 7 day thresholds and never guesses an unknown time', () => {
    expect(recordTrashCleanupUrgency(null, NOW)).toBeNull()
    expect(recordTrashCleanupUrgency(new Date(NOW - HOUR).toISOString(), NOW)).toBe('imminent')
    expect(recordTrashCleanupUrgency(new Date(NOW + 24 * HOUR).toISOString(), NOW)).toBe('imminent')
    expect(recordTrashCleanupUrgency(new Date(NOW + 24 * HOUR + 1000).toISOString(), NOW)).toBe('soon')
    expect(recordTrashCleanupUrgency(new Date(NOW + 7 * 24 * HOUR).toISOString(), NOW)).toBe('soon')
    expect(recordTrashCleanupUrgency(new Date(NOW + 7 * 24 * HOUR + 1000).toISOString(), NOW)).toBeNull()
  })
})

describe('recordTrashCleanupActive', () => {
  it('treats only an active policy as making time promises', () => {
    expect(recordTrashCleanupActive(STATUS)).toBe(true)
    expect(recordTrashCleanupActive({ ...STATUS, status: 'blocked' })).toBe(false)
    expect(recordTrashCleanupActive({ ...STATUS, status: 'unavailable' })).toBe(false)
    expect(recordTrashCleanupActive({ ...STATUS, status: 'disabled', enabled: false })).toBe(false)
    expect(recordTrashCleanupActive(null)).toBe(false)
  })
})

describe('per-record cleanup estimate', () => {
  const soon = new Date(NOW + HOUR).toISOString()

  it('uses only the server cleanup time and calls a missing one unknown while active', () => {
    expect(recordTrashCleanupEstimate(STATUS, { protected: false, earliest_cleanup_at: soon })).toEqual({ kind: 'known', at: soon })
    expect(recordTrashCleanupEstimate(STATUS, { protected: false, earliest_cleanup_at: null })).toEqual({ kind: 'unknown' })
    expect(recordTrashCleanupEstimate(STATUS, { protected: true, earliest_cleanup_at: soon })).toEqual({ kind: 'protected' })
    expect(recordTrashCleanupEstimate({ ...STATUS, status: 'blocked' }, { protected: false, earliest_cleanup_at: soon })).toEqual({ kind: 'inactive' })
    expect(recordTrashCleanupEstimate(null, { protected: false, earliest_cleanup_at: soon })).toEqual({ kind: 'inactive' })
  })

  it('gives urgency only for a known time', () => {
    expect(recordTrashEstimateUrgency({ kind: 'known', at: soon }, NOW)).toBe('imminent')
    expect(recordTrashEstimateUrgency({ kind: 'unknown' }, NOW)).toBeNull()
    expect(recordTrashEstimateUrgency({ kind: 'inactive' }, NOW)).toBeNull()
    expect(recordTrashEstimateUrgency({ kind: 'protected' }, NOW)).toBeNull()
  })

  it('flags capacity pressure only while active and over or unknown capacity', () => {
    expect(recordTrashCapacityPressure({ ...STATUS, over_capacity_bytes: 1 })).toBe(true)
    expect(recordTrashCapacityPressure({ ...STATUS, over_capacity_bytes: null })).toBe(true)
    expect(recordTrashCapacityPressure(STATUS)).toBe(false)
    expect(recordTrashCapacityPressure({ ...STATUS, status: 'blocked', over_capacity_bytes: 1 })).toBe(false)
    expect(recordTrashCapacityPressure(null)).toBe(false)
  })
})

describe('recordTrashDashboardAttention', () => {
  const attention = {
    grace_count: 3,
    attention_count: 2,
    earliest_cleanup_at: new Date(NOW + 2 * HOUR).toISOString(),
    attention_cleanup_at: new Date(NOW + 2 * HOUR).toISOString(),
  }

  it('warns only when enabled, in grace and with remaining overdue or capacity attention', () => {
    expect(recordTrashDashboardAttention({ ...STATUS, ...attention }, NOW)).toEqual({
      active: true,
      urgency: 'imminent',
      cleanup_at: attention.attention_cleanup_at,
      attention_count: 2,
    })
    expect(recordTrashDashboardAttention({ ...STATUS, ...attention, enabled: false, status: 'disabled' }, NOW)).toBeNull()
    expect(recordTrashDashboardAttention({ ...STATUS, ...attention, grace_count: 0 }, NOW)).toBeNull()
    expect(recordTrashDashboardAttention({ ...STATUS, ...attention, attention_count: 0 }, NOW)).toBeNull()
    expect(recordTrashDashboardAttention({ ...STATUS, ...attention, attention_count: null }, NOW)).toBeNull()
  })

  it('rates urgency from the attention records only, not from an earlier unrelated cleanup', () => {
    const attentionLater = { ...attention, earliest_cleanup_at: new Date(NOW + HOUR).toISOString(), attention_cleanup_at: new Date(NOW + 3 * 24 * HOUR).toISOString() }
    expect(recordTrashDashboardAttention({ ...STATUS, ...attentionLater }, NOW)).toMatchObject({
      urgency: 'soon',
      cleanup_at: attentionLater.attention_cleanup_at,
    })
    // 需关注记录没有清理时间时不借用整个回收站的最早时间。
    expect(recordTrashDashboardAttention({ ...STATUS, ...attention, attention_cleanup_at: null }, NOW)).toMatchObject({
      urgency: null,
      cleanup_at: null,
    })
  })

  it('still warns while enabled automatic cleanup is blocked, without time or urgency', () => {
    expect(recordTrashDashboardAttention({ ...STATUS, ...attention, status: 'blocked' }, NOW)).toEqual({
      active: false,
      urgency: null,
      cleanup_at: null,
      attention_count: 2,
    })
  })
})

describe('trash item model', () => {
  const items = [
    item('rec_b', { logical_bytes: 300, trashed_at: '2026-11-02T00:00:00Z', overdue: true }),
    item('rec_a', { logical_bytes: 300, trashed_at: '2026-11-02T00:00:00Z', grace_until: new Date(NOW + HOUR).toISOString() }),
    item('rec_c', { logical_bytes: 50, trashed_at: '2026-12-10T00:00:00Z', protected: true, overdue: true }),
    item('rec_d', { logical_bytes: 900, trashed_at: '2026-10-01T00:00:00Z', grace_until: new Date(NOW - HOUR).toISOString() }),
  ]

  it('sorts by trash time and size with a deterministic record id tie-break', () => {
    expect(sortRecordTrashItems(items, 'trashed_asc').map((row) => row.record_id)).toEqual(['rec_d', 'rec_a', 'rec_b', 'rec_c'])
    expect(sortRecordTrashItems(items, 'trashed_desc').map((row) => row.record_id)).toEqual(['rec_c', 'rec_a', 'rec_b', 'rec_d'])
    expect(sortRecordTrashItems(items, 'size_desc').map((row) => row.record_id)).toEqual(['rec_d', 'rec_a', 'rec_b', 'rec_c'])
    expect(sortRecordTrashItems(items, 'size_asc').map((row) => row.record_id)).toEqual(['rec_c', 'rec_a', 'rec_b', 'rec_d'])
  })

  it('filters overdue without protected rows and grace only while it is still running', () => {
    expect(items.filter((row) => recordTrashItemMatches(row, 'overdue', NOW)).map((row) => row.record_id)).toEqual(['rec_b'])
    expect(items.filter((row) => recordTrashItemMatches(row, 'grace', NOW)).map((row) => row.record_id)).toEqual(['rec_a'])
    expect(items.filter((row) => recordTrashItemMatches(row, 'protected', NOW)).map((row) => row.record_id)).toEqual(['rec_c'])
    expect(recordTrashFilterCounts(items, NOW)).toEqual({ all: 4, overdue: 1, grace: 1, protected: 1 })
  })
})

describe('trash page query', () => {
  it('round-trips known values and falls back to defaults for unknown ones', () => {
    expect(recordTrashPagePath()).toBe('/records/trash')
    expect(recordTrashPagePath({ review: 'activation', select: 'suggested' })).toBe('/records/trash?review=activation&select=suggested')
    expect(parseRecordTrashPageQuery(new URLSearchParams('filter=grace&sort=size_desc&review=activation&select=suggested'))).toEqual({
      filter: 'grace', sort: 'size_desc', review: 'activation', select: 'suggested',
    })
    expect(parseRecordTrashPageQuery(new URLSearchParams('filter=all_protected&sort=random&review=yes&select=all'))).toEqual({
      filter: 'all', sort: 'trashed_asc', review: null, select: null,
    })
  })
})

describe('formatDecimalBytes', () => {
  it('uses decimal units and never renders unknown as zero', () => {
    expect(formatDecimalBytes(null)).toBe('未知')
    expect(formatDecimalBytes(0)).toBe('0 B')
    expect(formatDecimalBytes(1_000_000_000)).toBe('1 GB')
    expect(formatDecimalBytes(1_500_000)).toBe('1.5 MB')
  })
})

describe('buildRecordTrashUpdate', () => {
  it('converts whole decimal MB to bytes and keeps the read version', () => {
    expect(buildRecordTrashUpdate({ retentionDays: ' 36500 ', capacityMb: '1000000000' }, 7)).toEqual({
      input: { version: 7, retention_days: 36_500, capacity_bytes: 1_000_000_000_000_000 },
      errors: null,
    })
  })

  it.each([
    ['0', '1000', 'retentionDays'],
    ['36501', '1000', 'retentionDays'],
    ['1.5', '1000', 'retentionDays'],
    ['30', '0', 'capacityMb'],
    ['30', '1000000001', 'capacityMb'],
    ['30', '1e3', 'capacityMb'],
    ['30', '', 'capacityMb'],
  ])('rejects days=%s capacity=%s', (retentionDays, capacityMb, field) => {
    const result = buildRecordTrashUpdate({ retentionDays, capacityMb }, 1)
    expect(result.input).toBeNull()
    expect(Object.keys(result.errors ?? {})).toEqual([field])
  })
})
