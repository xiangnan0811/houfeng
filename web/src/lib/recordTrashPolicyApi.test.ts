import { afterEach, describe, expect, it, vi } from 'vitest'

import { ApiError } from './apiRequest'
import {
  getRecordTrashPolicy,
  listRecordTrashItems,
  parseRecordTrashItems,
  parseRecordTrashPolicyStatus,
  recordTrashActivationOutcomeUnknown,
  recordTrashPolicyErrorMessage,
  setRecordTrashActivation,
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
  supported: true,
  enabled: true,
  enabled_at: '2026-12-01T00:00:00Z',
  observed_at: '2026-12-15T00:00:00Z',
  earliest_cleanup_at: null,
  attention_cleanup_at: null,
  total_count: 3,
  overdue_count: 0,
  over_capacity_bytes: 0,
  grace_count: 0,
  attention_count: 0,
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
    const record = {
      trashed_at: '2026-12-10T00:00:00Z',
      protected: false,
      expected_expiry_at: '2027-01-09T00:00:00Z',
      grace_until: '2027-01-14T00:00:00Z',
      overdue: true,
      earliest_cleanup_at: '2027-01-14T00:00:00Z',
    }
    expect(parseRecordTrashPolicyStatus({ ...ACTIVE, record }).record).toEqual(record)
  })

  it('keeps the general and attention cleanup times separate', () => {
    const parsed = parseRecordTrashPolicyStatus({ ...ACTIVE, earliest_cleanup_at: '2026-12-16T00:00:00Z', attention_cleanup_at: '2026-12-20T00:00:00Z' })
    expect(parsed).toMatchObject({ earliest_cleanup_at: '2026-12-16T00:00:00Z', attention_cleanup_at: '2026-12-20T00:00:00Z' })
  })

  it('keeps nullable opt-in metrics unknown instead of zero', () => {
    const parsed = parseRecordTrashPolicyStatus({ ...ACTIVE, total_count: null, overdue_count: null, over_capacity_bytes: null, grace_count: null, attention_count: null })
    expect(parsed).toMatchObject({ total_count: null, overdue_count: null, over_capacity_bytes: null, grace_count: null, attention_count: null })
  })

  it.each([
    ['unknown status', { ...ACTIVE, status: 'enabled' }],
    ['capacity not in whole decimal MB', { ...ACTIVE, capacity_bytes: 1_500_000_001 }],
    ['negative bytes', { ...ACTIVE, managed_bytes: -1 }],
    ['string count', { ...ACTIVE, pending_count: '1' }],
    ['invalid time', { ...ACTIVE, next_expiry_at: 'soon' }],
    ['record without protection flag', { ...ACTIVE, record: { trashed_at: '2026-12-10T00:00:00Z', expected_expiry_at: null, grace_until: null, overdue: false, earliest_cleanup_at: null } }],
    ['missing opt-in flag', { ...ACTIVE, enabled: undefined }],
    ['missing support flag', { ...ACTIVE, supported: 'yes' }],
    ['negative attention count', { ...ACTIVE, attention_count: -1 }],
    ['missing attention cleanup time', { ...ACTIVE, attention_cleanup_at: undefined }],
    ['invalid attention cleanup time', { ...ACTIVE, attention_cleanup_at: 'tomorrow' }],
    ['active while not enabled', { ...ACTIVE, enabled: false }],
  ])('rejects %s', (_label, body) => {
    expect(() => parseRecordTrashPolicyStatus(body)).toThrow(ApiError)
  })
})

const ITEM = {
  record_id: 'rec_1',
  title: '旧的排障记录',
  current_revision_id: 'rrv_1',
  lock_version: 4,
  authorization_epoch: 2,
  trashed_at: '2026-11-01T00:00:00Z',
  logical_bytes: 1200,
  protected: false,
  overdue: true,
  grace_until: '2027-01-14T00:00:00Z',
  earliest_cleanup_at: '2027-01-14T00:00:00Z',
  suggested: true,
}

describe('parseRecordTrashItems', () => {
  it('accepts the full authorized item list', () => {
    expect(parseRecordTrashItems({ items: [ITEM, { ...ITEM, record_id: 'rec_2', suggested: false, grace_until: null, earliest_cleanup_at: null }] })).toHaveLength(2)
  })

  it.each([
    ['protected row suggested for deletion', { items: [{ ...ITEM, protected: true }] }],
    ['duplicate record', { items: [ITEM, ITEM] }],
    ['missing CAS basis', { items: [{ ...ITEM, lock_version: undefined }] }],
    ['negative size', { items: [{ ...ITEM, logical_bytes: -1 }] }],
    ['bare array', [ITEM]],
  ])('rejects %s', (_label, body) => {
    expect(() => parseRecordTrashItems(body)).toThrow(ApiError)
  })
})

describe('record trash transport', () => {
  it('toggles automatic cleanup with exactly version, enabled and acknowledged', async () => {
    const fetchMock = vi.fn(async () => jsonResponse({ ...ACTIVE, version: 4 }))
    vi.stubGlobal('fetch', fetchMock)

    await setRecordTrashActivation({ version: 3, enabled: true, acknowledged: true, extra: 1 } as never)

    const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit]
    expect(url).toBe('/api/settings/record-trash/activation')
    expect(init.method).toBe('PUT')
    expect(JSON.parse(String(init.body))).toEqual({ version: 3, enabled: true, acknowledged: true })
  })

  it('reads the complete item list and maps an activation conflict to fixed copy', async () => {
    vi.stubGlobal('fetch', vi.fn(async (url: string) => url === '/api/settings/record-trash/items'
      ? jsonResponse({ items: [ITEM] })
      : jsonResponse({ error: 'record_trash_conflict detail' }, 409)))

    await expect(listRecordTrashItems()).resolves.toEqual([ITEM])
    const error = await setRecordTrashActivation({ version: 1, enabled: true, acknowledged: false }).catch((cause: unknown) => cause)
    expect(recordTrashPolicyErrorMessage(error, 'activate')).toBe('回收站状态已变化，请重新确认。')
  })

  it('treats lost, gateway, server and malformed activation responses as unconfirmed, and 4xx as definitive', async () => {
    expect(recordTrashActivationOutcomeUnknown(new TypeError('Failed to fetch'))).toBe(true)
    expect(recordTrashActivationOutcomeUnknown(new ApiError(502, 'bad gateway'))).toBe(true)
    expect(recordTrashActivationOutcomeUnknown(new ApiError(504, 'timeout'))).toBe(true)
    vi.stubGlobal('fetch', vi.fn(async () => jsonResponse({ ...ACTIVE, status: 'paused' })))
    const malformed = await setRecordTrashActivation({ version: 1, enabled: true, acknowledged: false }).catch((cause: unknown) => cause)
    expect(recordTrashActivationOutcomeUnknown(malformed)).toBe(true)
    for (const status of [400, 403, 409, 422]) expect(recordTrashActivationOutcomeUnknown(new ApiError(status, 'rejected'))).toBe(false)
  })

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
