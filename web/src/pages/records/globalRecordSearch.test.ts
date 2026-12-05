import { beforeEach, describe, expect, it, vi } from 'vitest'

import { RECORD_SEARCH_ALL_HIT_ID, searchRecordsForGlobalSearch } from './globalRecordSearch'
import type { RecordDetail } from '../../lib/types'
import { ApiError } from '../../lib/apiRequest'

vi.mock('../../lib/recordsApi', () => ({
  searchRecords: vi.fn(),
}))

const api = await import('../../lib/recordsApi')

function hit(overrides: Partial<RecordDetail['current']> = {}, recordId = 'rec_001'): RecordDetail {
  return {
    record_id: recordId,
    lifecycle: 'active',
    current_revision_id: 'rev_001',
    lock_version: 1,
    authorization_epoch: 1,
    created_at: '2026-08-01T00:00:00Z',
    updated_at: '2026-08-09T08:30:00Z',
    capabilities: {
      read: true, update: false, archive: false, restore: false, draft: false, permanent_delete: false,
    },
    current: {
      record_id: recordId,
      revision_id: 'rev_001',
      revision_no: 1,
      title: '东京节点磁盘 IO 抖动',
      body_markdown: '',
      markdown_dialect_version: 1,
      record_type: 'troubleshooting',
      business_status: 'investigating',
      impact_level: 'medium',
      visibility: { kind: 'project', allowed_roles: [], allowed_group_ids: [] },
      subjects: [{
        registry_version: 1,
        kind: 'vps',
        source_id: 'vps_alpha',
        role: 'affected',
        primary: true,
        identity: { display_name: 'Tokyo Edge' },
      }],
      tags: [],
      attachment_ids: [],
      participants: [],
      author_id: 'usr_000000000000000000000001',
      save_reason: '',
      created_at: '2026-08-09T08:30:00Z',
      ...overrides,
    },
  }
}

describe('searchRecordsForGlobalSearch', () => {
  beforeEach(() => {
    vi.mocked(api.searchRecords).mockReset()
  })

  it('asks the server for a bounded page of the raw query', async () => {
    vi.mocked(api.searchRecords).mockResolvedValue({ items: [], generation: 3 })

    await searchRecordsForGlobalSearch('  磁盘 IO  ', 4)

    expect(api.searchRecords).toHaveBeenCalledWith({ q: '磁盘 IO', limit: 4, lifecycle: ['active', 'archived'] })
  })

  it('describes a hit by title, type, and primary subject', async () => {
    vi.mocked(api.searchRecords).mockResolvedValue({ items: [hit()], generation: 3 })

    const [first] = (await searchRecordsForGlobalSearch('磁盘', 4)).matches

    expect(first).toEqual({
      id: 'rec_001',
      label: '东京节点磁盘 IO 抖动',
      hint: '排障 · 排查中 · Tokyo Edge',
      to: '/records/rec_001',
    })
  })

  it('closes the group with the canonical search page query', async () => {
    vi.mocked(api.searchRecords).mockResolvedValue({ items: [hit()], generation: 3 })

    const hits = (await searchRecordsForGlobalSearch('  磁盘 IO  ', 4)).matches

    expect(hits.at(-1)).toEqual({
      id: RECORD_SEARCH_ALL_HIT_ID,
      label: '查看全部匹配记录',
      hint: '磁盘 IO',
      to: '/records?q=%E7%A3%81%E7%9B%98+IO',
    })
  })

  it('offers no search page link when the server found nothing', async () => {
    vi.mocked(api.searchRecords).mockResolvedValue({ items: [], generation: 3 })

    expect(await searchRecordsForGlobalSearch('磁盘', 4)).toEqual({ matches: [], error: null })
  })

  it('falls back to the record id when a revision carries no title', async () => {
    const untitled = hit({ title: '   ', subjects: [] })
    delete untitled.current.business_status
    vi.mocked(api.searchRecords).mockResolvedValue({ items: [untitled], generation: 3 })

    const [first] = (await searchRecordsForGlobalSearch('磁盘', 4)).matches

    expect(first).toEqual({
      id: 'rec_001',
      label: 'rec_001',
      hint: '排障',
      to: '/records/rec_001',
    })
  })

  // The palette also searches assets. A records index that has not finished
  // building, a network failure, or a revoked session must stay a records
  // failure — not a successful empty page the palette could mistake for
  // "nothing matched". The session-ending side effect of a 401 belongs to the
  // transport, which fires it before rejecting.
  it.each([
    ['the index is unavailable', new ApiError(503, 'search index unavailable')],
    ['the session was revoked', new ApiError(401, 'unauthenticated')],
    ['the network is down', new TypeError('Failed to fetch')],
  ])('reports a safe unavailable error rather than an empty success when %s', async (_case, failure) => {
    vi.mocked(api.searchRecords).mockRejectedValue(failure)

    expect(await searchRecordsForGlobalSearch('磁盘', 4)).toEqual({
      matches: [],
      error: '运维记录搜索暂不可用',
    })
  })

  it('skips the request entirely for a blank query', async () => {
    expect(await searchRecordsForGlobalSearch('   ', 4)).toEqual({ matches: [], error: null })
    expect(api.searchRecords).not.toHaveBeenCalled()
  })

  it('keeps at most the requested number of record hits', async () => {
    vi.mocked(api.searchRecords).mockResolvedValue({
      items: [hit({}, 'rec_001'), hit({}, 'rec_002'), hit({}, 'rec_003')],
      generation: 3,
    })

    const hits = (await searchRecordsForGlobalSearch('磁盘', 2)).matches

    expect(hits.filter((entry) => entry.id !== RECORD_SEARCH_ALL_HIT_ID)).toHaveLength(2)
  })
})
