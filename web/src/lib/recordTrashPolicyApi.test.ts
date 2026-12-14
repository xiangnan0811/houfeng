import { afterEach, describe, expect, it, vi } from 'vitest'

import { ApiError } from './apiRequest'
import {
  getRecordTrashPolicy,
  parseRecordTrashPolicyStatus,
  recordTrashPolicyErrorMessage,
  updateRecordTrashPolicy,
} from './recordTrashPolicyApi'

const ACTIVE = {
  version: 3,
  retention_days: 30,
  capacity_bytes: 1_000_000_000,
  status: 'active',
  first_enabled_at: '2026-12-01T00:00:00Z',
  managed_bytes: 420_000_000,
  protected_bytes: 12_000_000,
  total_bytes: 432_000_000,
  protected_count: 2,
  pending_count: 1,
  physical_released_bytes: null,
  next_expiry_at: '2026-12-20T08:00:00Z',
}

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('parseRecordTrashPolicyStatus', () => {
  it('keeps unknown physical release as null instead of zero and omits a null record', () => {
    const parsed = parseRecordTrashPolicyStatus({ ...ACTIVE, record: null })
    expect(parsed.physical_released_bytes).toBeNull()
    expect(parsed).not.toHaveProperty('record')
  })

  it('accepts unavailable defaults with null metrics', () => {
    const parsed = parseRecordTrashPolicyStatus({
      ...ACTIVE,
      version: 0,
      status: 'unavailable',
      first_enabled_at: null,
      managed_bytes: null,
      protected_bytes: null,
      total_bytes: null,
      protected_count: null,
      pending_count: null,
      next_expiry_at: null,
    })
    expect(parsed.status).toBe('unavailable')
    expect(parsed.managed_bytes).toBeNull()
  })

  it('parses the per-record retention detail', () => {
    const parsed = parseRecordTrashPolicyStatus({
      ...ACTIVE,
      record: { trashed_at: '2026-12-10T00:00:00Z', protected: false, expected_expiry_at: '2027-01-09T00:00:00Z' },
    })
    expect(parsed.record).toEqual({ trashed_at: '2026-12-10T00:00:00Z', protected: false, expected_expiry_at: '2027-01-09T00:00:00Z' })
  })

  it.each([
    ['unknown status', { ...ACTIVE, status: 'enabled' }],
    ['capacity not in whole decimal MB', { ...ACTIVE, capacity_bytes: 1_500_000_001 }],
    ['negative bytes', { ...ACTIVE, managed_bytes: -1 }],
    ['string count', { ...ACTIVE, pending_count: '1' }],
    ['invalid time', { ...ACTIVE, next_expiry_at: 'soon' }],
    ['record without protection flag', { ...ACTIVE, record: { trashed_at: '2026-12-10T00:00:00Z', expected_expiry_at: null } }],
  ])('rejects %s', (_label, body) => {
    expect(() => parseRecordTrashPolicyStatus(body)).toThrow(ApiError)
  })
})

describe('record trash transport', () => {
  it('reads with the record id query and no-store credentials', async () => {
    const fetchMock = vi.fn(async () => jsonResponse(ACTIVE))
    vi.stubGlobal('fetch', fetchMock)

    await getRecordTrashPolicy({ recordId: 'rec_a/b' })

    const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit]
    expect(url).toBe('/api/settings/record-trash?record_id=rec_a%2Fb')
    expect(init).toMatchObject({ method: 'GET', cache: 'no-store', credentials: 'include' })
  })

  it('saves exactly version, retention days and capacity bytes with PUT', async () => {
    const fetchMock = vi.fn(async () => jsonResponse({ ...ACTIVE, version: 4, retention_days: 7 }))
    vi.stubGlobal('fetch', fetchMock)

    const updated = await updateRecordTrashPolicy({ version: 3, retention_days: 7, capacity_bytes: 2_000_000 })

    const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit]
    expect(url).toBe('/api/settings/record-trash')
    expect(init.method).toBe('PUT')
    expect(JSON.parse(String(init.body))).toEqual({ version: 3, retention_days: 7, capacity_bytes: 2_000_000 })
    expect(updated.version).toBe(4)
  })

  it('surfaces a stale version as a 409 with fixed copy instead of the raw server message', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => jsonResponse({ error: 'record_trash_conflict internal detail' }, 409)))

    const error = await updateRecordTrashPolicy({ version: 1, retention_days: 30, capacity_bytes: 1_000_000 }).catch((cause: unknown) => cause)

    expect(error).toBeInstanceOf(ApiError)
    expect((error as ApiError).status).toBe(409)
    const message = recordTrashPolicyErrorMessage(error, 'save')
    expect(message).toBe('规则已被其他会话修改。')
    expect(message).not.toContain('internal')
  })
})
