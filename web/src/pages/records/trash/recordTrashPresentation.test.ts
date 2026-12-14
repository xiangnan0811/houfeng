import { describe, expect, it } from 'vitest'

import { buildRecordTrashUpdate, formatDecimalBytes } from './recordTrashPresentation'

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
