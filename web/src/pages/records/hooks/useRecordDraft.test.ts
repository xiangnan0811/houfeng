import { act, renderHook, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { ApiError } from '../../../lib/apiRequest'
import { applyRecordClientCleanup, type RecordCleanupAck } from '../../../lib/recordClientCleanup'
import type { RecordAllocation, RecordDetail, RecordDraft, RecordMutationResult } from '../../../lib/types'
import { boundPublication, discardUserDrafts, DraftWriteInvalidatedError, draftBufferKey, draftBufferRecordId, memoryDraftBufferStore, readUnsyncedDraft, writeUnsyncedDraft, type UnsyncedDraft } from '../draftBuffer'
import { emptyRecordDraftPayload, recordAllocationFixture, recordDetailFixture, recordRevisionFixture } from '../testFixtures'
import { useRecordDraft, type PublishEvidence } from './useRecordDraft'

const withResolvers = <T,>() => (Promise as PromiseConstructor & {
  withResolvers: () => { promise: Promise<T>; resolve: (value: T) => void; reject: (reason?: unknown) => void }
}).withResolvers()

const ORDINARY_RECORD_ID = recordAllocationFixture('ordinary').record_id
const EVIDENCE_ALLOCATION = recordAllocationFixture('evidence', { purpose: 'evidence_preview', idempotency_key: 'evidence-preview-key' })

async function seedUnsyncedDraft(store: Parameters<typeof writeUnsyncedDraft>[0], value: Parameters<typeof writeUnsyncedDraft>[1]) {
  await writeUnsyncedDraft(store, value, await store.captureScope(value.userId, value.recordId))
}

const api = vi.hoisted(() => ({
  getRecord: vi.fn(),
  getRecordRevision: vi.fn(),
  listRecordDrafts: vi.fn(),
  getRecordDraft: vi.fn(),
  createRecordDraft: vi.fn(),
  patchRecordDraft: vi.fn(),
  createRecord: vi.fn(),
  createRecordAllocation: vi.fn(),
  createRecordRevision: vi.fn(),
  restoreRecordRevision: vi.fn(),
  archiveRecord: vi.fn(),
  restoreRecord: vi.fn(),
  trashRecord: vi.fn(),
  restoreRecordFromTrash: vi.fn(),
}))

vi.mock('../../../lib/recordsApi', () => api)

describe('useRecordDraft', () => {
  beforeEach(() => {
    vi.resetAllMocks()
    vi.useRealTimers()
    api.createRecordDraft.mockResolvedValue(draftFixture())
    api.patchRecordDraft.mockResolvedValue(draftFixture())
    api.listRecordDrafts.mockResolvedValue({ items: [] })
    api.getRecordDraft.mockResolvedValue(draftFixture())
    api.createRecordAllocation.mockImplementation(async (input: { purpose: 'record_create'; request_digest: string }, key: string) => (
      recordAllocationFixture('ordinary', { purpose: input.purpose, request_digest: input.request_digest, idempotency_key: key })
    ))
  })

  afterEach(() => {
    vi.useRealTimers()
  })


  it('loads a requested new-record draft and retains its completion time', async () => {
    const completed = '2026-08-17T10:00:00Z'
    api.getRecordDraft.mockResolvedValue(draftFixture({ draft_id: 'rdf_requested', payload: { ...emptyRecordDraftPayload('usr_1'), title: 'requested draft', completed_at: completed } }))
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({ mode: 'new', draftId: 'rdf_requested', userId: 'usr_1', store }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    expect(api.getRecordDraft).toHaveBeenCalledWith('rdf_requested')
    expect(result.current.state.draft?.draft_id).toBe('rdf_requested')
    expect(result.current.state.payload.completed_at).toBe(completed)
  })

  it('closes the requested draft when authorization is denied', async () => {
    api.getRecordDraft.mockRejectedValue(new ApiError(403, 'forbidden'))
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({ mode: 'new', draftId: 'rdf_denied', userId: 'usr_1', store }))
    await waitFor(() => expect(result.current.state.status).toBe('revoked'))
    expect(result.current.state.draft).toBeNull()
    expect(result.current.state.payload.body_markdown).toBe('')
  })

  it('does not let a late draft response replace a different selected draft', async () => {
    const delayed = withResolvers<RecordDraft>()
    api.getRecordDraft.mockImplementation((id: string) => id === 'rdf_first' ? delayed.promise : Promise.resolve(draftFixture({ draft_id: id, payload: { ...emptyRecordDraftPayload('usr_1'), title: 'second' } })))
    const store = memoryDraftBufferStore()
    const { result, rerender } = renderHook(({ id }) => useRecordDraft({ mode: 'new', draftId: id, userId: 'usr_1', store }), { initialProps: { id: 'rdf_first' } })
    await waitFor(() => expect(api.getRecordDraft).toHaveBeenCalledWith('rdf_first'))
    rerender({ id: 'rdf_second' })
    await waitFor(() => expect(result.current.state.payload.title).toBe('second'))
    await act(async () => delayed.resolve(draftFixture({ draft_id: 'rdf_first', payload: { ...emptyRecordDraftPayload('usr_1'), title: 'first' } })))
    expect(result.current.state.payload.title).toBe('second')
  })

  it('opens another draft without reading or overwriting the ordinary new-record buffer', async () => {
    const store = memoryDraftBufferStore()
    const key = draftBufferKey('usr_1')
    await seedUnsyncedDraft(store, { key, userId: 'usr_1', draftId: 'rdf_other', etag: 'old-etag', payload: { ...emptyRecordDraftPayload('usr_1'), title: 'local A' }, updatedAt: Date.now() })
    api.getRecordDraft.mockResolvedValue(draftFixture({ draft_id: 'rdf_requested', etag: 'new-etag', payload: { ...emptyRecordDraftPayload('usr_1'), title: 'server B' } }))
    const { result, unmount } = renderHook(() => useRecordDraft({ mode: 'new', draftId: 'rdf_requested', userId: 'usr_1', store }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    expect(result.current.state.payload.title).toBe('server B')
    expect(result.current.state.conflictServer).toBeNull()
    unmount()
    expect(await readUnsyncedDraft(store, key)).toMatchObject({ draftId: 'rdf_other', etag: 'old-etag', payload: { title: 'local A' } })
  })

  it.each([403, 404, 410])('denying selected draft B with %s preserves unrelated workspaces', async (status) => {
    const store = memoryDraftBufferStore()
    const a = { key: 'usr_1:new', userId: 'usr_1', draftId: 'rdf_a', etag: 'etag-a', payload: { ...emptyRecordDraftPayload('usr_1'), title: 'ordinary A' }, updatedAt: Date.now() }
    const p = { key: 'usr_1:new:vps:vps_001', userId: 'usr_1', payload: { ...emptyRecordDraftPayload('usr_1'), title: 'subject P' }, updatedAt: Date.now() }
    await seedUnsyncedDraft(store, a)
    await seedUnsyncedDraft(store, p)
    api.getRecordDraft.mockRejectedValue(new ApiError(status, 'forbidden'))
    const { result } = renderHook(() => useRecordDraft({ mode: 'new', draftId: 'rdf_b', userId: 'usr_1', store }))
    await waitFor(() => expect(result.current.state.status).toBe('revoked'))
    expect(await store.get(a.key)).toEqual(a)
    expect(await store.get(p.key)).toEqual(p)
  })

  it('does not resume another draft’s unresolved publication while opening B', async () => {
    const store = memoryDraftBufferStore()
    const pending = { version: 1 as const, phase: 'reserving' as const, allocationKey: 'allocation-a', requestDigest: 'digest-a', idempotencyKey: 'publish-a', request: { draft_id: 'rdf_a', draft_etag: 'etag-a' } }
    const a = { key: 'usr_1:new', userId: 'usr_1', draftId: 'rdf_a', etag: 'etag-a', payload: { ...emptyRecordDraftPayload('usr_1'), title: 'unresolved A' }, updatedAt: Date.now(), publication: pending }
    await seedUnsyncedDraft(store, a)
    api.getRecordDraft.mockResolvedValue(draftFixture({ draft_id: 'rdf_b', payload: { ...emptyRecordDraftPayload('usr_1'), title: 'B' } }))
    const { result } = renderHook(() => useRecordDraft({ mode: 'new', draftId: 'rdf_b', userId: 'usr_1', store }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    expect(result.current.state.payload.title).toBe('B')
    expect(api.createRecordAllocation).not.toHaveBeenCalled()
    expect(api.createRecord).not.toHaveBeenCalled()
    expect(await store.get(a.key)).toEqual(a)
  })

  it('opens B while an unrelated legacy A reservation remains untouched', async () => {
    const store = memoryDraftBufferStore()
    const reservation = { key: 'usr_1:new:evidence-reservation', userId: 'usr_1', payload: emptyRecordDraftPayload('usr_1'), updatedAt: Date.now(), evidenceReservation: { allocationKey: 'a-key', requestDigest: 'a-digest' } }
    await seedUnsyncedDraft(store, reservation)
    api.getRecordDraft.mockResolvedValue(draftFixture({ draft_id: 'rdf_b' }))
    const { result } = renderHook(() => useRecordDraft({ mode: 'new', draftId: 'rdf_b', userId: 'usr_1', store }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    expect(result.current.state.draft?.draft_id).toBe('rdf_b')
    expect(await store.get(reservation.key)).toEqual(reservation)
  })

  it('does not replay either publication when a legacy B claim collides with an existing B buffer', async () => {
    const store = memoryDraftBufferStore()
    const publication = { version: 1 as const, phase: 'reserving' as const, allocationKey: 'legacy-allocation', requestDigest: 'legacy-digest', idempotencyKey: 'legacy-publish', request: { draft_id: 'rdf_b', draft_etag: 'etag-b' } }
    const legacy = { key: 'usr_1:new', userId: 'usr_1', draftId: 'rdf_b', etag: 'etag-b', payload: { ...emptyRecordDraftPayload('usr_1'), title: 'legacy B' }, updatedAt: Date.now(), publication }
    const selected = { ...legacy, key: 'usr_1:new:draft:rdf_b', payload: { ...legacy.payload, title: 'selected B' }, publication: { ...publication, idempotencyKey: 'selected-publish' } }
    await seedUnsyncedDraft(store, legacy)
    await seedUnsyncedDraft(store, selected)
    const { result } = renderHook(() => useRecordDraft({ mode: 'new', draftId: 'rdf_b', userId: 'usr_1', store }))
    await waitFor(() => expect(result.current.state.status).toBe('error'))
    expect(api.createRecordAllocation).not.toHaveBeenCalled()
    expect(api.createRecord).not.toHaveBeenCalled()
    expect(await store.get(legacy.key)).toEqual(legacy)
    expect(await store.get(selected.key)).toEqual(selected)
  })

  it.each(['selected', 'legacy'])('replays the same %s draft publication before rechecking a consumed draft', async (location) => {
    let store = memoryDraftBufferStore()
    const selected = draftFixture({ draft_id: 'rdf_b' })
    api.getRecordDraft.mockResolvedValueOnce(selected).mockRejectedValue(new ApiError(404, 'gone'))
    api.patchRecordDraft.mockResolvedValue(selected)
    api.createRecord.mockRejectedValue(new TypeError('response lost'))
    const first = renderHook(() => useRecordDraft({ mode: 'new', draftId: 'rdf_b', userId: 'usr_1', store }))
    await waitFor(() => expect(first.result.current.state.status).toBe('ready'))
    act(() => first.result.current.commands.patchPayload({ title: 'B pending' }))
    await act(async () => { expect(await first.result.current.commands.publish()).toBe(false) })
    expect(first.result.current.state.publicationPending).toBe(true)
    const original = api.createRecord.mock.calls[0]
    expect(original).toBeDefined()
    first.unmount()
    if (location === 'legacy') {
      const key = draftBufferKey('usr_1', draftBufferRecordId(undefined, undefined, 'rdf_b'))
      const pending = await store.get(key)
      expect(pending?.publication).toBeDefined()
      store = memoryDraftBufferStore()
      await store.set({ ...pending!, key: 'usr_1:new' }, await store.captureScope('usr_1'))
    }
    const second = renderHook(() => useRecordDraft({ mode: 'new', draftId: 'rdf_b', userId: 'usr_1', store }))
    await waitFor(() => expect(api.createRecord).toHaveBeenCalledTimes(2))
    expect(api.createRecord.mock.calls[1]).toEqual(original)
    expect(api.getRecordDraft).toHaveBeenCalledTimes(1)
    expect(second.result.current.state.payload.title).toBe('B pending')
    expect(second.result.current.state.publicationPending).toBe(true)
  })

  it.each(['saved', 'denied'])('does not delete a newer same-draft buffer after a stale save is %s', async (outcome) => {
    const store = memoryDraftBufferStore()
    const key = draftBufferKey('usr_1', draftBufferRecordId(undefined, undefined, 'rdf_b'))
    const original = { key, userId: 'usr_1', draftId: 'rdf_b', etag: 'etag-b', payload: { ...emptyRecordDraftPayload('usr_1'), title: 'older B' }, updatedAt: Date.now() }
    const newer = { ...original, payload: { ...original.payload, title: 'newer B' }, updatedAt: original.updatedAt + 1 }
    await seedUnsyncedDraft(store, original)
    const server = draftFixture({ draft_id: 'rdf_b', etag: 'etag-b' })
    api.getRecordDraft.mockResolvedValue(server)
    const response = withResolvers<RecordDraft>()
    api.patchRecordDraft.mockReturnValue(response.promise)
    const { result } = renderHook(() => useRecordDraft({ mode: 'new', draftId: 'rdf_b', userId: 'usr_1', store }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    let saving!: Promise<unknown>
    act(() => { saving = result.current.commands.saveDraft() })
    await waitFor(() => expect(api.patchRecordDraft).toHaveBeenCalled())
    await seedUnsyncedDraft(store, newer)
    await act(async () => {
      if (outcome === 'saved') response.resolve(server)
      else response.reject(new ApiError(403, 'forbidden'))
      await saving
    })
    expect(await store.get(key)).toEqual(newer)
  })

  it('ignores a failed pageshow read from the previously selected draft', async () => {
    const store = memoryDraftBufferStore()
    api.getRecordDraft.mockImplementation((id: string) => Promise.resolve(draftFixture({ draft_id: id, payload: { ...emptyRecordDraftPayload('usr_1'), title: id } })))
    const { result, rerender } = renderHook(({ id }) => useRecordDraft({ mode: 'new', draftId: id, userId: 'usr_1', store }), { initialProps: { id: 'rdf_b' } })
    await waitFor(() => expect(result.current.state.payload.title).toBe('rdf_b'))
    const pending = withResolvers<UnsyncedDraft | undefined>()
    const read = vi.spyOn(store, 'readUnexpired').mockReturnValueOnce(pending.promise)
    act(() => window.dispatchEvent(new Event('pageshow')))
    await waitFor(() => expect(read).toHaveBeenCalled())
    rerender({ id: 'rdf_c' })
    await waitFor(() => expect(result.current.state.payload.title).toBe('rdf_c'))
    await act(async () => { pending.reject(new DraftWriteInvalidatedError()); await Promise.resolve() })
    expect(result.current.state.status).toBe('ready')
    expect(result.current.state.payload.title).toBe('rdf_c')
  })

  it('preserves a selected draft’s own local version and ETag until conflict resolution', async () => {
    const store = memoryDraftBufferStore()
    const key = draftBufferKey('usr_1', draftBufferRecordId(undefined, undefined, 'rdf_requested'))
    await seedUnsyncedDraft(store, { key, userId: 'usr_1', draftId: 'rdf_requested', etag: 'old-etag', payload: { ...emptyRecordDraftPayload('usr_1'), title: 'local B' }, updatedAt: Date.now() })
    api.getRecordDraft.mockResolvedValue(draftFixture({ draft_id: 'rdf_requested', etag: 'new-etag', payload: { ...emptyRecordDraftPayload('usr_1'), title: 'server B' } }))
    const { result, unmount } = renderHook(() => useRecordDraft({ mode: 'new', draftId: 'rdf_requested', userId: 'usr_1', store }))
    await waitFor(() => expect(result.current.state.status).toBe('conflict'))
    expect(result.current.state.conflictServer?.title).toBe('server B')
    await act(async () => {
      result.current.commands.dismissConflict()
      result.current.commands.patchPayload({ title: 'implicit overwrite' })
      await result.current.commands.saveDraft()
    })
    expect(result.current.state.status).toBe('conflict')
    expect(result.current.state.payload.title).toBe('local B')
    expect(api.patchRecordDraft).not.toHaveBeenCalled()
    unmount()
    await waitFor(async () => expect(await readUnsyncedDraft(store, key)).toMatchObject({ draftId: 'rdf_requested', etag: 'old-etag', payload: { title: 'local B' } }))
  })

  it('loads an existing record and maps it into the editor payload', async () => {
    api.getRecord.mockResolvedValue(recordDetailFixture())
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({
      mode: 'edit',
      recordId: 'rec_001',
      userId: 'usr_1',
      store,
    }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    expect(result.current.state.payload.title).toBe('Database outage')
    expect(result.current.state.record?.record_id).toBe('rec_001')
    expect(api.listRecordDrafts).toHaveBeenCalledWith({ limit: 100 })
  })

  it('retains an uncertain trash request when an alternate confirmation is cancelled', async () => {
    const active = recordDetailFixture({ capabilities: { read: true, update: true, draft: true, archive: true, restore: false, permanent_delete: false, trash: true } })
    const trashed = recordDetailFixture({ lifecycle: 'trashed', lock_version: active.lock_version + 1, capabilities: { read: true, update: false, draft: false, archive: false, restore: false, permanent_delete: false, restore_from_trash: true } })
    api.getRecord.mockResolvedValueOnce(active).mockResolvedValueOnce(active).mockResolvedValueOnce(trashed)
    api.trashRecord.mockRejectedValueOnce(new TypeError('network lost')).mockResolvedValueOnce({})
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({ mode: 'read', recordId: 'rec_001', userId: 'usr_1', store }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    act(() => result.current.commands.openLifecycle('trash'))
    act(() => result.current.commands.confirmLifecycle())
    await waitFor(() => expect(result.current.state.lifecycle?.message).toContain('沿用同一请求'))
    act(() => result.current.commands.cancelLifecycle())
    act(() => result.current.commands.openLifecycle('archive'))
    act(() => result.current.commands.cancelLifecycle())
    act(() => result.current.commands.openLifecycle('trash'))
    expect(result.current.state.lifecycle?.message).toContain('沿用同一请求')
    act(() => result.current.commands.confirmLifecycle())
    await waitFor(() => expect(result.current.state.record?.lifecycle).toBe('trashed'))
    expect(api.trashRecord).toHaveBeenCalledTimes(2)
    expect(api.trashRecord.mock.calls[0]).toEqual(api.trashRecord.mock.calls[1])
    expect(api.trashRecord.mock.calls[0]).toEqual(['rec_001', {
      current_revision_id: active.current_revision_id, lock_version: active.lock_version, authorization_epoch: active.authorization_epoch,
    }, expect.any(String)])
    expect(api.archiveRecord).not.toHaveBeenCalled()
  })

  it('restores a trashed record using the confirmed current head and authoritative readback', async () => {
    const trashed = recordDetailFixture({ lifecycle: 'trashed', capabilities: { read: true, update: false, draft: false, archive: false, restore: false, permanent_delete: false, restore_from_trash: true } })
    const active = recordDetailFixture({ lock_version: trashed.lock_version + 1 })
    api.getRecord.mockResolvedValueOnce(trashed).mockResolvedValueOnce(active)
    api.restoreRecordFromTrash.mockResolvedValue({})
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({ mode: 'read', recordId: 'rec_001', userId: 'usr_1', store }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    act(() => result.current.commands.openLifecycle('restore_from_trash'))
    act(() => result.current.commands.confirmLifecycle())
    await waitFor(() => expect(result.current.state.record?.lifecycle).toBe('active'))
    expect(api.restoreRecordFromTrash).toHaveBeenCalledWith('rec_001', {
      current_revision_id: trashed.current_revision_id, lock_version: trashed.lock_version, authorization_epoch: trashed.authorization_epoch,
    }, expect.any(String))
  })

  it('requires confirmation again when an open trash dialog receives a newer record head', async () => {
    const active = recordDetailFixture({ capabilities: { read: true, update: true, draft: true, archive: true, restore: false, permanent_delete: false, trash: true } })
    const changed = { ...active, lock_version: active.lock_version + 1 }
    api.getRecord.mockResolvedValueOnce(active).mockResolvedValue(changed)
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({ mode: 'read', recordId: 'rec_001', userId: 'usr_1', store }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    act(() => result.current.commands.openLifecycle('trash'))
    act(() => window.dispatchEvent(new Event('online')))
    await waitFor(() => expect(result.current.state.lifecycle?.message).toContain('重新确认'))
    expect(api.trashRecord).not.toHaveBeenCalled()
    api.trashRecord.mockResolvedValue({})
    act(() => result.current.commands.confirmLifecycle())
    await waitFor(() => expect(api.trashRecord).toHaveBeenCalledWith('rec_001', {
      current_revision_id: changed.current_revision_id, lock_version: changed.lock_version, authorization_epoch: changed.authorization_epoch,
    }, expect.any(String)))
  })

  it('refuses a trashed edit workspace without discarding its unsynced buffer', async () => {
    api.getRecord.mockResolvedValue(recordDetailFixture({
      lifecycle: 'trashed',
      capabilities: { read: true, update: false, draft: false, archive: false, restore: false, permanent_delete: false },
    }))
    const store = memoryDraftBufferStore()
    const key = draftBufferKey('usr_1', 'rec_001')
    const payload = { ...emptyRecordDraftPayload('usr_1'), body_markdown: 'local unsynced work' }
    await seedUnsyncedDraft(store, { key, userId: 'usr_1', recordId: 'rec_001', payload, updatedAt: Date.now() })
    const { result } = renderHook(() => useRecordDraft({ mode: 'edit', recordId: 'rec_001', userId: 'usr_1', store }))
    await waitFor(() => expect(result.current.state.status).toBe('error'))
    await act(async () => {
      result.current.commands.patchPayload({ body_markdown: 'must not overwrite' })
      await result.current.commands.saveDraft()
    })
    expect(result.current.state.payload.body_markdown).toBe('')
    expect((await readUnsyncedDraft(store, key))?.payload.body_markdown).toBe('local unsynced work')
    expect(api.createRecordDraft).not.toHaveBeenCalled()
    expect(api.patchRecordDraft).not.toHaveBeenCalled()
  })

  it('overlays the unsynced buffer when reopening an edit workspace', async () => {
    api.getRecord.mockResolvedValue(recordDetailFixture())
    const store = memoryDraftBufferStore()
    await writeUnsyncedDraft(store, {
      key: draftBufferKey('usr_1', 'rec_001'),
      userId: 'usr_1',
      recordId: 'rec_001',
      payload: { ...emptyRecordDraftPayload('usr_1'), title: 'local unsynced', body_markdown: 'keep local' },
      updatedAt: Date.now(),
    }, await store.captureScope('usr_1', 'rec_001'))
    const { result } = renderHook(() => useRecordDraft({
      mode: 'edit',
      recordId: 'rec_001',
      userId: 'usr_1',
      store,
    }))
    await waitFor(() => expect(result.current.state.payload.title).toBe('local unsynced'))
    expect(result.current.state.payload.body_markdown).toBe('keep local')
    expect(result.current.state.dirty).toBe(true)
  })

  it('resumes the server draft when reopening an edit workspace', async () => {
    api.getRecord.mockResolvedValue(recordDetailFixture())
    api.listRecordDrafts.mockResolvedValue({
      items: [draftFixture({
        record_id: 'rec_001',
        payload: { ...emptyRecordDraftPayload('usr_1'), title: 'server draft', body_markdown: 'from server' },
      })],
    })
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({
      mode: 'edit',
      recordId: 'rec_001',
      userId: 'usr_1',
      store,
    }))
    await waitFor(() => expect(result.current.state.payload.title).toBe('server draft'))
    expect(result.current.state.draft?.draft_id).toBe('dft_001')
    expect(result.current.state.dirty).toBe(false)
  })

  it('renders an empty revoked shell after a closed authorization failure', async () => {
    api.getRecord.mockRejectedValue(new ApiError(403, 'forbidden'))
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({
      mode: 'read',
      recordId: 'rec_001',
      userId: 'usr_1',
      store,
    }))
    await waitFor(() => expect(result.current.state.status).toBe('revoked'))
    expect(result.current.state.payload.body_markdown).toBe('')
    expect(result.current.state.record).toBeNull()
  })

  it('loads the current record alongside a historical revision', async () => {
    api.getRecord.mockResolvedValue(recordDetailFixture({
      current_revision_id: 'rrv_002',
      current: recordRevisionFixture({ revision_id: 'rrv_002', title: 'current' }),
    }))
    api.getRecordRevision.mockResolvedValue(recordRevisionFixture({
      revision_id: 'rrv_001',
      evidence_snapshot_ids: ['ev_hist'],
    }))
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({
      mode: 'revision',
      recordId: 'rec_001',
      revisionId: 'rrv_001',
      userId: 'usr_1',
      store,
    }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    expect(result.current.state.revision?.revision_id).toBe('rrv_001')
    expect(result.current.state.record?.current.revision_id).toBe('rrv_002')
    expect(result.current.state.revision?.evidence_snapshot_ids).toEqual(['ev_hist'])
  })

  it('marks the payload dirty when the operator edits metadata', async () => {
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({
      mode: 'new',
      userId: 'usr_1',
      store,
    }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    act(() => result.current.commands.patchPayload({ title: 'Next' }))
    expect(result.current.state.dirty).toBe(true)
    expect(result.current.state.payload.title).toBe('Next')
  })

  it('creates a draft then publishes a new record', async () => {
    const draft = draftFixture()
    api.createRecordDraft.mockResolvedValue(draft)
    api.createRecord.mockResolvedValue({ record_id: ORDINARY_RECORD_ID })
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({
      mode: 'new',
      userId: 'usr_1',
      store,
    }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    await act(async () => {
      await result.current.commands.publish()
    })
    expect(api.createRecordDraft).toHaveBeenCalled()
    expect(api.createRecordAllocation).toHaveBeenCalledWith({ purpose: 'record_create', request_digest: expect.stringMatching(/^[0-9a-f]{64}$/) }, expect.any(String))
    expect(api.createRecord).toHaveBeenCalledWith({
      draft_id: draft.draft_id,
      draft_etag: draft.etag,
      record_id: ORDINARY_RECORD_ID,
      allocation: expect.objectContaining({ record_id: ORDINARY_RECORD_ID, purpose: 'record_create' }),
    }, expect.any(String))
    // The publication key is separate from the reservation key.
    expect(api.createRecord.mock.calls[0]?.[1]).not.toBe(api.createRecordAllocation.mock.calls[0]?.[1])
    await expect(store.get(draftBufferKey('usr_1'))).resolves.toBeUndefined()
    expect(result.current.state.dirty).toBe(false)
    expect(result.current.state.draft).toBeNull()
    expect(result.current.state.publishedRecordId).toBe(ORDINARY_RECORD_ID)
  })

  it('publishes a new record with captured evidence on the pre-allocated record id', async () => {
    const draft = draftFixture()
    api.createRecordDraft.mockResolvedValue(draft)
    api.createRecord.mockResolvedValue({ record_id: EVIDENCE_ALLOCATION.record_id })
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({ mode: 'new', userId: 'usr_1', store }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    await act(async () => {
      await expect(result.current.commands.publish([
        pendingEvidence('eci_1'),
        pendingEvidence('eci_2'),
      ])).resolves.toBe(true)
    })
    expect(api.createRecord).toHaveBeenCalledWith({
      draft_id: draft.draft_id,
      draft_etag: draft.etag,
      record_id: EVIDENCE_ALLOCATION.record_id,
      allocation: EVIDENCE_ALLOCATION,
      evidence_items: [{ capture_intent_id: 'eci_1' }, { capture_intent_id: 'eci_2' }],
    }, expect.any(String))
    // Evidence already reserved the target; no second reservation.
    expect(api.createRecordAllocation).not.toHaveBeenCalled()
    expect(result.current.state.publishedRecordId).toBe(EVIDENCE_ALLOCATION.record_id)
  })

  it('refuses new-record evidence that carries no server reservation', async () => {
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({ mode: 'new', userId: 'usr_1', store }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    const unreserved = { ...pendingEvidence('eci_1') }
    delete unreserved.allocation
    await act(async () => {
      await expect(result.current.commands.publish([unreserved])).resolves.toBe(false)
    })
    expect(api.createRecordAllocation).not.toHaveBeenCalled()
    expect(api.createRecord).not.toHaveBeenCalled()
    expect(result.current.state.message).toContain('服务端记录预留')
  })

  it('makes the full request durable before the first publish request leaves', async () => {
    const store = memoryDraftBufferStore()
    let storedAtSend: unknown
    api.createRecord.mockImplementation(async (body: unknown, key: string) => {
      const stored = boundPublication(await store.get(draftBufferKey('usr_1')))
      storedAtSend = stored && { body: stored.request, key: stored.idempotencyKey, sentBody: body, sentKey: key }
      return { record_id: ORDINARY_RECORD_ID }
    })
    const { result } = renderHook(() => useRecordDraft({ mode: 'new', userId: 'usr_1', store }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    await act(async () => {
      await expect(result.current.commands.publish()).resolves.toBe(true)
    })
    expect(storedAtSend).toEqual({
      body: api.createRecord.mock.calls[0]?.[0],
      key: api.createRecord.mock.calls[0]?.[1],
      sentBody: api.createRecord.mock.calls[0]?.[0],
      sentKey: api.createRecord.mock.calls[0]?.[1],
    })
  })

  it('replays the exact stored request after a lost reply and reload, though the draft is gone', async () => {
    const store = memoryDraftBufferStore()
    api.createRecord.mockRejectedValueOnce(new TypeError('Failed to fetch'))
    const first = renderHook(() => useRecordDraft({ mode: 'new', userId: 'usr_1', store }))
    await waitFor(() => expect(first.result.current.state.status).toBe('ready'))
    act(() => first.result.current.commands.patchPayload({ title: 'sent title' }))
    await act(async () => {
      await expect(first.result.current.commands.publish()).resolves.toBe(false)
    })
    expect(first.result.current.state.publicationPending).toBe(true)
    expect(first.result.current.state.message).toContain('尚未确认')
    first.unmount()

    // The draft was consumed by the committed request: loading it would fail.
    api.getRecordDraft.mockRejectedValue(new ApiError(404, 'gone'))
    api.createRecord.mockResolvedValueOnce({ record_id: ORDINARY_RECORD_ID })
    const second = renderHook(() => useRecordDraft({ mode: 'new', userId: 'usr_1', store }))
    await waitFor(() => expect(second.result.current.state.publishedRecordId).toBe(ORDINARY_RECORD_ID))
    expect(api.createRecord).toHaveBeenCalledTimes(2)
    expect(api.createRecord.mock.calls[1]).toEqual(api.createRecord.mock.calls[0])
    expect(api.createRecordDraft).toHaveBeenCalledTimes(1)
    expect(api.patchRecordDraft).not.toHaveBeenCalled()
    expect(api.createRecordAllocation).toHaveBeenCalledTimes(1)
    await expect(store.get(draftBufferKey('usr_1'))).resolves.toBeUndefined()
  })

  it('resumes an unknown reservation after reload without creating another draft or allocation key', async () => {
    const store = memoryDraftBufferStore()
    api.createRecordAllocation.mockReset()
    api.createRecordAllocation
      .mockRejectedValueOnce(new TypeError('allocation response lost'))
      .mockImplementationOnce(async (input: { purpose: 'record_create'; request_digest: string }, key: string) =>
        recordAllocationFixture('ordinary', { purpose: input.purpose, request_digest: input.request_digest, idempotency_key: key }))
    api.createRecord.mockResolvedValueOnce({ record_id: ORDINARY_RECORD_ID, certification_pending: true })
    const first = renderHook(() => useRecordDraft({ mode: 'new', userId: 'usr_1', store }))
    await waitFor(() => expect(first.result.current.state.status).toBe('ready'))
    act(() => first.result.current.commands.patchPayload({ title: 'fixed before allocation' }))
    await act(async () => { expect(await first.result.current.commands.publish()).toBe(false) })
    const saved = await store.get(draftBufferKey('usr_1'))
    expect(saved?.publication).toMatchObject({ phase: 'reserving', request: { draft_id: 'dft_001', draft_etag: 'etag-1' } })
    expect(first.result.current.state.publicationPending).toBe(true)
    first.unmount()

    const second = renderHook(() => useRecordDraft({ mode: 'new', userId: 'usr_1', store }))
    await waitFor(() => expect(second.result.current.state.publishedRecordId).toBe(ORDINARY_RECORD_ID))
    expect(api.createRecordAllocation.mock.calls[1]).toEqual(api.createRecordAllocation.mock.calls[0])
    expect(api.createRecordDraft).toHaveBeenCalledTimes(1)
    expect(api.patchRecordDraft).not.toHaveBeenCalled()
    expect(api.getRecordDraft).not.toHaveBeenCalled()
    expect(api.createRecord).toHaveBeenCalledTimes(1)
    expect(api.createRecord.mock.calls[0]?.[1]).toBe(saved?.publication?.idempotencyKey)
    expect(api.createRecord.mock.calls[0]?.[0]).toMatchObject({ draft_id: 'dft_001', draft_etag: 'etag-1', record_id: ORDINARY_RECORD_ID })
  })

  it('preserves the draft when the user discards an unavailable reservation after reload', async () => {
    const store = memoryDraftBufferStore()
    const userId = 'usr_reservationdiscard'
    api.createRecordAllocation.mockReset()
    api.createRecordAllocation.mockRejectedValue(new TypeError('allocation unavailable'))
    const first = renderHook(() => useRecordDraft({ mode: 'new', userId, store }))
    await waitFor(() => expect(first.result.current.state.status).toBe('ready'))
    act(() => first.result.current.commands.patchPayload({ body_markdown: 'preserved draft body' }))
    await act(async () => { expect(await first.result.current.commands.publish()).toBe(false) })
    first.unmount()
    const second = renderHook(() => useRecordDraft({ mode: 'new', userId, store }))
    await waitFor(() => expect(second.result.current.state.publicationPending).toBe(true))
    expect(second.result.current.state.payload.body_markdown).toBe('')
    await act(async () => { expect(await second.result.current.commands.discardPendingPublication()).toBe(true) })
    expect(second.result.current.state.payload.body_markdown).toBe('preserved draft body')
    expect(second.result.current.state.dirty).toBe(true)
  })

  it('closes an in-flight ordinary publication before cleanup is acknowledged', async () => {
    const base = memoryDraftBufferStore()
    const cleanupGate = withResolvers<void>()
    const store = { ...base, applyCleanup: async (...args: Parameters<typeof base.applyCleanup>) => {
      await cleanupGate.promise
      return base.applyCleanup(...args)
    } }
    const response = withResolvers<{ record_id: string }>()
    api.createRecord.mockReturnValueOnce(response.promise)
    const userId = 'usr_cleanupordinary'
    const workspace = renderHook(() => useRecordDraft({ mode: 'new', userId, store }))
    await waitFor(() => expect(workspace.result.current.state.status).toBe('ready'))
    act(() => workspace.result.current.commands.patchPayload({ title: 'private title', body_markdown: 'private body' }))
    let publishing: Promise<boolean> = Promise.resolve(false)
    act(() => { publishing = workspace.result.current.commands.publish() })
    await waitFor(() => expect(api.createRecord).toHaveBeenCalledTimes(1))
    let cleanup!: Promise<RecordCleanupAck>
    act(() => { cleanup = applyRecordClientCleanup(store, userId, 'browser1', {
      version: 1, cursor: '1', operation_id: 'rpo_purge', record_id: ORDINARY_RECORD_ID,
      cleanup_epoch: '1', scopes: ['markdown_draft_buffer', 'markdown_workspace'],
    }) })
    expect(workspace.result.current.state.status).toBe('empty')
    expect(workspace.result.current.state.payload.title).toBe('')
    expect(workspace.result.current.state.payload.body_markdown).toBe('')
    expect(workspace.result.current.state.publicationPending).toBe(false)
    expect(workspace.result.current.state.publishing).toBe(false)
    expect(workspace.result.current.commands.isPublishing()).toBe(false)
    await act(async () => { cleanupGate.resolve(); await cleanup })
    await act(async () => { response.resolve({ record_id: ORDINARY_RECORD_ID }); expect(await publishing).toBe(false) })
    expect(workspace.result.current.state.publishedRecordId).toBeNull()
    expect(workspace.result.current.state.payload.body_markdown).toBe('')
    expect(await store.get(draftBufferKey(userId))).toBeUndefined()
  })

  it('closes a restored evidence publication and ignores its late successful replay', async () => {
    const store = memoryDraftBufferStore()
    const userId = 'usr_cleanupevidence'
    const response = withResolvers<{ record_id: string }>()
    api.createRecord.mockRejectedValueOnce(new TypeError('response lost')).mockReturnValueOnce(response.promise)
    const first = renderHook(() => useRecordDraft({ mode: 'new', userId, store }))
    await waitFor(() => expect(first.result.current.state.status).toBe('ready'))
    act(() => first.result.current.commands.patchPayload({ body_markdown: 'evidence body' }))
    await act(async () => { expect(await first.result.current.commands.publish([pendingEvidence('eci_1')])).toBe(false) })
    first.unmount()
    const second = renderHook(() => useRecordDraft({ mode: 'new', userId, store }))
    await waitFor(() => expect(api.createRecord).toHaveBeenCalledTimes(2))
    expect(second.result.current.state.payload.body_markdown).toBe('evidence body')
    await act(async () => { await applyRecordClientCleanup(store, userId, 'browser2', {
      version: 1, cursor: '1', operation_id: 'rpo_evidence', record_id: EVIDENCE_ALLOCATION.record_id,
      cleanup_epoch: '1', scopes: ['markdown_draft_buffer', 'markdown_workspace'],
    }) })
    expect(second.result.current.state.status).toBe('empty')
    expect(second.result.current.state.payload.body_markdown).toBe('')
    expect(second.result.current.state.publicationPending).toBe(false)
    await act(async () => { response.resolve({ record_id: EVIDENCE_ALLOCATION.record_id }) })
    expect(second.result.current.state.publishedRecordId).toBeNull()
    expect(second.result.current.state.payload.body_markdown).toBe('')
    expect(await store.get(draftBufferKey(userId))).toBeUndefined()
  })

  it('never exposes recovered publication content when cleanup races destination validation', async () => {
    const base = memoryDraftBufferStore()
    const userId = 'usr_cleanuprace'
    api.createRecord.mockRejectedValueOnce(new TypeError('response lost'))
    const first = renderHook(() => useRecordDraft({ mode: 'new', userId, store: base }))
    await waitFor(() => expect(first.result.current.state.status).toBe('ready'))
    act(() => first.result.current.commands.patchPayload({ body_markdown: 'must remain hidden' }))
    await act(async () => { expect(await first.result.current.commands.publish()).toBe(false) })
    first.unmount()
    const hold = withResolvers<void>()
    const reached = withResolvers<void>()
    const store = { ...base, captureScope: async (...args: Parameters<typeof base.captureScope>) => {
      if (args[1] === ORDINARY_RECORD_ID) { reached.resolve(); await hold.promise }
      return base.captureScope(...args)
    } }
    const second = renderHook(() => useRecordDraft({ mode: 'new', userId, store }))
    await act(async () => { await reached.promise })
    expect(second.result.current.state.payload.body_markdown).toBe('')
    await act(async () => { await applyRecordClientCleanup(base, userId, 'browser3', {
      version: 1, cursor: '1', operation_id: 'rpo_race', record_id: ORDINARY_RECORD_ID,
      cleanup_epoch: '1', scopes: ['markdown_draft_buffer', 'markdown_workspace'],
    }) })
    expect(second.result.current.state.status).toBe('empty')
    await act(async () => { hold.resolve() })
    expect(second.result.current.state.payload.body_markdown).toBe('')
    expect(second.result.current.state.publicationPending).toBe(false)
    expect(api.createRecord).toHaveBeenCalledTimes(1)
  })

  it('keeps an unresolved reservation hidden until its target is checked after cleanup', async () => {
    const store = memoryDraftBufferStore()
    const userId = 'usr_reservingrace'
    const response = withResolvers<RecordAllocation>()
    api.createRecordAllocation.mockReset()
    api.createRecordAllocation.mockRejectedValueOnce(new TypeError('allocation response lost')).mockReturnValueOnce(response.promise)
    const first = renderHook(() => useRecordDraft({ mode: 'new', userId, store }))
    await waitFor(() => expect(first.result.current.state.status).toBe('ready'))
    act(() => first.result.current.commands.patchPayload({ body_markdown: 'hidden during reservation recovery' }))
    await act(async () => { expect(await first.result.current.commands.publish()).toBe(false) })
    first.unmount()
    const second = renderHook(() => useRecordDraft({ mode: 'new', userId, store }))
    await waitFor(() => expect(api.createRecordAllocation).toHaveBeenCalledTimes(2))
    expect(second.result.current.state.status).toBe('loading')
    expect(second.result.current.state.payload.body_markdown).toBe('')
    await act(async () => { await applyRecordClientCleanup(store, userId, 'browser4', {
      version: 1, cursor: '1', operation_id: 'rpo_reserving', record_id: ORDINARY_RECORD_ID,
      cleanup_epoch: '1', scopes: ['markdown_draft_buffer', 'markdown_workspace'],
    }) })
    const [input, key] = api.createRecordAllocation.mock.calls[1] as [{ purpose: 'record_create'; request_digest: string }, string]
    await act(async () => { response.resolve(recordAllocationFixture('ordinary', {
      purpose: input.purpose, request_digest: input.request_digest, idempotency_key: key,
    })) })
    await waitFor(() => expect(second.result.current.state.status).toBe('empty'))
    expect(second.result.current.state.payload.body_markdown).toBe('')
    expect(api.createRecord).not.toHaveBeenCalled()
  })

  it('closes a pending draft when another tab broadcasts destination cleanup', async () => {
    const store = memoryDraftBufferStore()
    const userId = 'usr_cleanuptab'
    api.createRecord.mockRejectedValueOnce(new TypeError('response lost'))
    const { result } = renderHook(() => useRecordDraft({ mode: 'new', userId, store }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    act(() => result.current.commands.patchPayload({ title: 'tab private title' }))
    await act(async () => { expect(await result.current.commands.publish()).toBe(false) })
    const remote = new BroadcastChannel('houfeng-record-security')
    remote.postMessage({ type: 'cleanup', userId, event: {
      version: 1, cursor: '1', operation_id: 'rpo_tab', record_id: ORDINARY_RECORD_ID,
      cleanup_epoch: '1', scopes: ['markdown_draft_buffer', 'markdown_workspace'],
    } })
    await waitFor(() => expect(result.current.state.status).toBe('empty'))
    expect(result.current.state.payload.title).toBe('')
    expect(result.current.state.publicationPending).toBe(false)
    remote.close()
  })

  it('replays a pending evidence publication even after its capture intents expired, until confirmation succeeds', async () => {
    const store = memoryDraftBufferStore()
    api.createRecord
      .mockRejectedValueOnce(new ApiError(504, 'gateway timeout'))
      .mockRejectedValueOnce(new ApiError(503, 'publication pending', { code: 'publication_pending' }))
      .mockResolvedValueOnce({ record_id: EVIDENCE_ALLOCATION.record_id })
    const first = renderHook(() => useRecordDraft({ mode: 'new', userId: 'usr_1', store }))
    await waitFor(() => expect(first.result.current.state.status).toBe('ready'))
    await act(async () => {
      await expect(first.result.current.commands.publish([pendingEvidence('eci_1')])).resolves.toBe(false)
    })
    first.unmount()

    const second = renderHook(() => useRecordDraft({ mode: 'new', userId: 'usr_1', store }))
    await waitFor(() => expect(api.createRecord).toHaveBeenCalledTimes(2))
    await waitFor(() => expect(second.result.current.state.publishing).toBe(false))
    expect(second.result.current.state.message).toContain('确认中')
    const expired = { ...pendingEvidence('eci_other'), valid_until: new Date(Date.now() - 1_000).toISOString() }
    await act(async () => {
      await expect(second.result.current.commands.publish([expired])).resolves.toBe(true)
    })
    expect(api.createRecord).toHaveBeenCalledTimes(3)
    expect(api.createRecord.mock.calls[2]).toEqual(api.createRecord.mock.calls[0])
    expect(api.createRecord.mock.calls[2]?.[0]).toMatchObject({ evidence_items: [{ capture_intent_id: 'eci_1' }], allocation: EVIDENCE_ALLOCATION })
    expect(second.result.current.state.publishedRecordId).toBe(EVIDENCE_ALLOCATION.record_id)
  })

  it('keeps a sent request after a 404 and holds edits and saves until it resolves', async () => {
    const store = memoryDraftBufferStore()
    api.createRecord.mockRejectedValueOnce(new ApiError(404, 'not found', { code: 'resource_not_found' }))
    const { result } = renderHook(() => useRecordDraft({ mode: 'new', userId: 'usr_1', store }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    act(() => result.current.commands.patchPayload({ title: 'sent' }))
    await act(async () => {
      await expect(result.current.commands.publish()).resolves.toBe(false)
    })
    // No reply proves the request did not commit: the workspace is not revoked or reset.
    expect(result.current.state.status).toBe('ready')
    expect(result.current.state.publicationPending).toBe(true)
    const drafts = api.createRecordDraft.mock.calls.length + api.patchRecordDraft.mock.calls.length
    act(() => result.current.commands.patchPayload({ title: 'edited after send' }))
    await act(async () => {
      await result.current.commands.saveDraft()
    })
    expect(result.current.state.payload.title).toBe('sent')
    expect(api.createRecordDraft.mock.calls.length + api.patchRecordDraft.mock.calls.length).toBe(drafts)
    await expect(result.current.commands.ensureDraft()).resolves.toBeUndefined()
    expect(boundPublication(await store.get(draftBufferKey('usr_1')))?.request.record_id).toBe(ORDINARY_RECORD_ID)
  })

  it.each([401, 403, 409, 503])('keeps the exact publication after HTTP %i', async (status) => {
    const store = memoryDraftBufferStore()
    api.createRecord.mockRejectedValueOnce(new ApiError(status, 'unavailable'))
    const workspace = renderHook(() => useRecordDraft({ mode: 'new', userId: 'usr_1', store }))
    await waitFor(() => expect(workspace.result.current.state.status).toBe('ready'))
    await act(async () => { expect(await workspace.result.current.commands.publish()).toBe(false) })
    const pending = boundPublication(await store.get(draftBufferKey('usr_1')))
    expect(pending?.request).toEqual(api.createRecord.mock.calls[0]?.[0])
    expect(pending?.idempotencyKey).toBe(api.createRecord.mock.calls[0]?.[1])
    expect(pending?.publicationDigest).toMatch(/^[0-9a-f]{64}$/)
    expect(workspace.result.current.state.publicationPending).toBe(true)
  })

  it('starts a new reservation and key only after an explicit discard', async () => {
    const store = memoryDraftBufferStore()
    api.createRecord.mockRejectedValueOnce(new ApiError(409, 'conflict', { code: 'idempotency_conflict' }))
    let reservations = 0
    api.createRecordAllocation.mockImplementation(async (input: { purpose: 'record_create'; request_digest: string }, key: string) => (
      recordAllocationFixture(`r${++reservations}`, { purpose: input.purpose, request_digest: input.request_digest, idempotency_key: key })
    ))
    api.createRecordDraft.mockResolvedValueOnce(draftFixture({ draft_id: 'dft_old', etag: 'etag-old' }))
      .mockResolvedValueOnce(draftFixture({ draft_id: 'dft_new', etag: 'etag-new' }))
    const userId = 'usr_discardordinary'
    const { result } = renderHook(() => useRecordDraft({ mode: 'new', userId, store }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    await act(async () => {
      await expect(result.current.commands.publish()).resolves.toBe(false)
    })
    expect(result.current.state.message).toContain('不一致')
    await act(async () => {
      await expect(result.current.commands.discardPendingPublication()).resolves.toBe(true)
    })
    expect(result.current.state.publicationPending).toBe(false)
    expect(result.current.state.message).toContain('可能已经创建')
    const newTarget = recordAllocationFixture('r2').record_id
    api.createRecord.mockResolvedValueOnce({ record_id: newTarget })
    act(() => result.current.commands.patchPayload({ title: 'new request' }))
    await act(async () => {
      await expect(result.current.commands.publish()).resolves.toBe(true)
    })
    expect(api.createRecordAllocation).toHaveBeenCalledTimes(2)
    expect(api.createRecordAllocation.mock.calls[1]?.[1]).not.toBe(api.createRecordAllocation.mock.calls[0]?.[1])
    expect(api.createRecord.mock.calls[1]?.[0]).toMatchObject({ draft_id: 'dft_new', record_id: newTarget })
    expect(api.createRecord.mock.calls[1]?.[1]).not.toBe(api.createRecord.mock.calls[0]?.[1])
    await act(async () => { await applyRecordClientCleanup(store, userId, 'browser4', {
      version: 1, cursor: '1', operation_id: 'rpo_oldattempt', record_id: recordAllocationFixture('r1').record_id,
      cleanup_epoch: '1', scopes: ['markdown_draft_buffer', 'markdown_workspace'],
    }) })
    expect(result.current.state.status).toBe('ready')
    expect(result.current.state.payload.title).toBe('new request')
    expect(result.current.state.publishedRecordId).toBe(newTarget)
  })

  it('does not replay another user’s or a logged-out user’s pending publication', async () => {
    const store = memoryDraftBufferStore()
    api.createRecord.mockRejectedValueOnce(new TypeError('Failed to fetch'))
    const first = renderHook(() => useRecordDraft({ mode: 'new', userId: 'usr_1', store }))
    await waitFor(() => expect(first.result.current.state.status).toBe('ready'))
    await act(async () => {
      await first.result.current.commands.publish()
    })
    first.unmount()

    const other = renderHook(() => useRecordDraft({ mode: 'new', userId: 'usr_2', store }))
    await waitFor(() => expect(other.result.current.state.status).toBe('ready'))
    expect(other.result.current.state.publicationPending).toBe(false)
    other.unmount()

    await discardUserDrafts('usr_1', store)
    const again = renderHook(() => useRecordDraft({ mode: 'new', userId: 'usr_1', store }))
    await waitFor(() => expect(again.result.current.state.status).toBe('ready'))
    expect(again.result.current.state.publicationPending).toBe(false)
    expect(api.createRecord).toHaveBeenCalledTimes(1)
  })

  it('appends captured evidence after the existing snapshots when publishing a revision', async () => {
    api.getRecord.mockResolvedValue(recordDetailFixture({
      current: recordRevisionFixture({ evidence_snapshot_ids: ['evs_old_1', 'evs_old_2'] }),
    }))
    api.createRecordDraft.mockResolvedValue(draftFixture({ record_id: 'rec_001', base_revision_id: 'rrv_001' }))
    api.createRecordRevision.mockResolvedValue({ record_id: 'rec_001' })
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({ mode: 'edit', recordId: 'rec_001', userId: 'usr_1', store }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    await act(async () => {
      await result.current.commands.publish([pendingEvidence('eci_new', 'rec_001')])
    })
    expect(api.createRecordRevision).toHaveBeenCalledWith('rec_001', expect.objectContaining({
      evidence_items: [
        { existing_snapshot_id: 'evs_old_1' },
        { existing_snapshot_id: 'evs_old_2' },
        { capture_intent_id: 'eci_new' },
      ],
    }), expect.any(String))
    expect(api.createRecordRevision.mock.calls[0]?.[1]).not.toHaveProperty('record_id')
  })

  it('refuses to publish an expired evidence preview without touching the server', async () => {
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({ mode: 'new', userId: 'usr_1', store }))
    await act(async () => {
      await expect(result.current.commands.publish([
        pendingEvidence('eci_live'),
        { ...pendingEvidence('eci_old'), valid_until: new Date(Date.now() - 1_000).toISOString() },
      ])).resolves.toBe(false)
    })
    expect(result.current.state.message).toBe('有证据预览已过期，请移除后重新采集')
    expect(result.current.state.publishing).toBe(false)
    expect(api.createRecordDraft).not.toHaveBeenCalled()
    expect(api.createRecord).not.toHaveBeenCalled()
  })

  it('does not submit evidence that expired while the draft was being saved', async () => {
    let releaseDraft: () => void = () => undefined
    api.createRecordDraft.mockImplementation(() => new Promise((resolve) => {
      releaseDraft = () => resolve(draftFixture())
    }))
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({ mode: 'new', userId: 'usr_1', store }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    const expiring = { ...pendingEvidence('eci_1'), valid_until: new Date(Date.now() + 60_000).toISOString() }
    let publishing: Promise<boolean> = Promise.resolve(true)
    act(() => {
      publishing = result.current.commands.publish([expiring])
    })
    await waitFor(() => expect(api.createRecordDraft).toHaveBeenCalled())
    const realNow = Date.now()
    const clock = vi.spyOn(Date, 'now').mockReturnValue(realNow + 120_000)
    try {
      await act(async () => {
        releaseDraft()
        await expect(publishing).resolves.toBe(false)
      })
    } finally {
      clock.mockRestore()
    }
    expect(api.createRecord).not.toHaveBeenCalled()
    expect(result.current.state.message).toBe('有证据预览已过期，请移除后重新采集')
  })

  it('ignores a second publish while the first is still running', async () => {
    let releaseCreate: () => void = () => undefined
    api.createRecord.mockImplementation(() => new Promise((resolve) => {
      releaseCreate = () => resolve({ record_id: EVIDENCE_ALLOCATION.record_id })
    }))
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({ mode: 'new', userId: 'usr_1', store }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    let first: Promise<boolean> = Promise.resolve(false)
    act(() => {
      first = result.current.commands.publish([pendingEvidence('eci_1')])
    })
    await waitFor(() => expect(api.createRecord).toHaveBeenCalledTimes(1))
    await act(async () => {
      await expect(result.current.commands.publish([pendingEvidence('eci_1')])).resolves.toBe(false)
    })
    await act(async () => {
      releaseCreate()
      await expect(first).resolves.toBe(true)
    })
    expect(api.createRecord).toHaveBeenCalledTimes(1)
  })

  it('explains a publish rejected because the evidence source changed, without dropping the sent request', async () => {
    api.createRecord.mockRejectedValue(new ApiError(409, 'evidence preview stale', { code: 'evidence_preview_stale' }))
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({ mode: 'new', userId: 'usr_1', store }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    await act(async () => {
      await expect(result.current.commands.publish([pendingEvidence('eci_1')])).resolves.toBe(false)
    })
    expect(result.current.state.message).toContain('有证据预览已失效（过期或来源数据已变化）')
    expect(result.current.state.message).toContain('尚未确认')
    expect(result.current.state.publicationPending).toBe(true)
    expect(result.current.state.publishedRecordId).toBeNull()
  })

  it('patches the latest payload before publishing an existing draft', async () => {
    const first = draftFixture({ etag: 'etag-1' })
    const second = draftFixture({ etag: 'etag-2' })
    api.createRecordDraft.mockResolvedValue(first)
    api.patchRecordDraft.mockResolvedValue(second)
    api.createRecord.mockResolvedValue({ record_id: ORDINARY_RECORD_ID })
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({
      mode: 'new',
      userId: 'usr_1',
      store,
    }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    act(() => result.current.commands.patchPayload({ title: 'first' }))
    await act(async () => {
      await result.current.commands.saveDraft()
    })
    act(() => result.current.commands.patchPayload({ title: 'second', body_markdown: 'latest body' }))
    await act(async () => {
      await result.current.commands.publish()
    })
    expect(api.patchRecordDraft).toHaveBeenCalledWith(
      first.draft_id,
      { payload: expect.objectContaining({ title: 'second', body_markdown: 'latest body' }) },
      first.etag,
    )
    expect(api.createRecord).toHaveBeenCalledWith({
      draft_id: second.draft_id,
      draft_etag: second.etag,
      record_id: ORDINARY_RECORD_ID,
      allocation: expect.objectContaining({ record_id: ORDINARY_RECORD_ID }),
    }, expect.any(String))
  })

  it('loads the published revision on a read workspace instead of a draft', async () => {
    api.getRecord.mockResolvedValue(recordDetailFixture({
      current: recordRevisionFixture({
        title: 'published',
        attachment_ids: ['att_pub'],
      }),
    }))
    api.listRecordDrafts.mockResolvedValue({
      items: [draftFixture({
        record_id: 'rec_001',
        payload: {
          ...emptyRecordDraftPayload('usr_1'),
          title: 'unpublished draft',
          attachment_ids: ['att_draft'],
        },
      })],
    })
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({
      mode: 'read',
      recordId: 'rec_001',
      userId: 'usr_1',
      store,
    }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    expect(result.current.state.payload.title).toBe('published')
    expect(result.current.state.payload.attachment_ids).toEqual(['att_pub'])
    expect(result.current.state.draft).toBeNull()
    expect(api.listRecordDrafts).not.toHaveBeenCalled()
  })

  // The local buffer has a 24-hour TTL, so a buffered fixture has to be anchored
  // to now. A fixed calendar date silently ages out of the window and then makes
  // the assertions pass for the wrong reason.
  const bufferedAt = Date.now() - 60 * 60 * 1000
  const serverDraftAt = new Date(bufferedAt + 30 * 60 * 1000).toISOString()

  it('keeps unsynced edits with the same ETag even when the server clock is ahead', async () => {
    api.getRecord.mockResolvedValue(recordDetailFixture())
    api.listRecordDrafts.mockResolvedValue({ items: [draftFixture({ record_id: 'rec_001', updated_at: serverDraftAt })] })
    const store = memoryDraftBufferStore()
    await seedUnsyncedDraft(store, { key: draftBufferKey('usr_1', 'rec_001'), userId: 'usr_1', recordId: 'rec_001', draftId: 'dft_001', etag: 'etag-1', payload: { ...emptyRecordDraftPayload('usr_1'), title: 'unsynced' }, updatedAt: bufferedAt })
    const { result } = renderHook(() => useRecordDraft({ mode: 'edit', recordId: 'rec_001', userId: 'usr_1', store }))
    await waitFor(() => expect(result.current.state.payload.title).toBe('unsynced'))
    expect(result.current.state.dirty).toBe(true)
    expect(result.current.state.status).toBe('ready')
  })

  it('preserves a local buffer with no draft identity when a server draft exists', async () => {
    api.getRecord.mockResolvedValue(recordDetailFixture())
    api.listRecordDrafts.mockResolvedValue({
      items: [draftFixture({
        record_id: 'rec_001',
        payload: { ...emptyRecordDraftPayload('usr_1'), title: 'newer server draft' },
        updated_at: serverDraftAt,
      })],
    })
    const store = memoryDraftBufferStore()
    await writeUnsyncedDraft(store, {
      key: draftBufferKey('usr_1', 'rec_001'),
      userId: 'usr_1',
      recordId: 'rec_001',
      payload: { ...emptyRecordDraftPayload('usr_1'), title: 'stale local' },
      updatedAt: bufferedAt,
    }, await store.captureScope('usr_1', 'rec_001'))
    const { result } = renderHook(() => useRecordDraft({
      mode: 'edit',
      recordId: 'rec_001',
      userId: 'usr_1',
      store,
    }))
    await waitFor(() => expect(result.current.state.status).toBe('conflict'))
    expect(result.current.state.payload.title).toBe('stale local')
    expect(result.current.state.conflictServer?.title).toBe('newer server draft')
    expect(result.current.state.dirty).toBe(true)
    expect((await readUnsyncedDraft(store, draftBufferKey('usr_1', 'rec_001')))?.payload.title).toBe('stale local')
    expect(api.patchRecordDraft).not.toHaveBeenCalled()
  })

  it('fetches the open draft by id when the listed page omits it', async () => {
    api.getRecord.mockResolvedValue(recordDetailFixture())
    api.listRecordDrafts.mockResolvedValue({
      items: [draftFixture({ record_id: 'rec_other' })],
    })
    api.getRecordDraft.mockResolvedValue(draftFixture({
      draft_id: 'dft_hidden',
      record_id: 'rec_001',
      payload: { ...emptyRecordDraftPayload('usr_1'), title: 'fetched draft' },
      updated_at: serverDraftAt,
    }))
    const store = memoryDraftBufferStore()
    await seedUnsyncedDraft(store, {
      key: draftBufferKey('usr_1', 'rec_001'),
      userId: 'usr_1',
      recordId: 'rec_001',
      draftId: 'dft_hidden',
      payload: { ...emptyRecordDraftPayload('usr_1'), title: 'stale local' },
      updatedAt: bufferedAt,
    })
    const { result } = renderHook(() => useRecordDraft({
      mode: 'edit',
      recordId: 'rec_001',
      userId: 'usr_1',
      store,
    }))
    await waitFor(() => expect(result.current.state.status).toBe('conflict'))
    expect(result.current.state.payload.title).toBe('stale local')
    expect(result.current.state.conflictServer?.title).toBe('fetched draft')
    expect(api.getRecordDraft).toHaveBeenCalledWith('dft_hidden')
    expect(result.current.state.dirty).toBe(true)
  })

  it('keeps buffering locally but pauses server autosave while a conflict resolver is open', async () => {
    vi.useFakeTimers()
    api.patchRecordDraft.mockRejectedValueOnce(new ApiError(409, 'draft changed', {
      code: 'draft_conflict',
      recovery: { server_draft: draftFixture({ etag: 'etag-other' }), local_payload: emptyRecordDraftPayload('usr_1') },
    }))
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({ mode: 'new', userId: 'usr_1', store }))
    await act(async () => {})
    act(() => result.current.commands.patchPayload({ title: 'first' }))
    await act(async () => {
      await result.current.commands.saveDraft()
    })
    act(() => result.current.commands.patchPayload({ title: 'second' }))
    await act(async () => {
      await result.current.commands.saveDraft()
    })
    expect(result.current.state.status).toBe('conflict')
    expect(api.patchRecordDraft).toHaveBeenCalledTimes(1)

    await act(async () => {
      await vi.advanceTimersByTimeAsync(5000)
    })
    expect(api.patchRecordDraft).toHaveBeenCalledTimes(1)
    // 刷新或关闭页面不会走卸载补写：冲突中的本地修改必须已经落到缓冲。
    expect((await readUnsyncedDraft(store, draftBufferKey('usr_1')))?.payload.title).toBe('second')
    vi.useRealTimers()
  })

  it.each([
    ['dismissing', 'dismiss'],
    ['keeping the same local payload', 'resolve'],
] as const)('resumes server autosave after %s once the conflict timer ran out', async (_label, action) => {
    vi.useFakeTimers()
    api.patchRecordDraft.mockRejectedValueOnce(new ApiError(409, 'draft changed', {
      code: 'draft_conflict',
      recovery: { server_draft: draftFixture({ etag: 'etag-other' }), local_payload: emptyRecordDraftPayload('usr_1') },
    }))
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({ mode: 'new', userId: 'usr_1', store }))
    await act(async () => {})
    act(() => result.current.commands.patchPayload({ title: 'first' }))
    await act(async () => {
      await result.current.commands.saveDraft()
    })
    act(() => result.current.commands.patchPayload({ title: 'second' }))
    await act(async () => {
      await result.current.commands.saveDraft()
    })
    await act(async () => {
      await vi.advanceTimersByTimeAsync(5000)
    })
    expect(api.patchRecordDraft).toHaveBeenCalledTimes(1)

    act(() => {
      if (action === 'dismiss') result.current.commands.dismissConflict()
      else result.current.commands.resolveConflict(result.current.state.payload)
    })
    await act(async () => {
      await vi.advanceTimersByTimeAsync(2500)
    })
    expect(api.patchRecordDraft).toHaveBeenCalledTimes(2)
    expect(api.patchRecordDraft).toHaveBeenLastCalledWith('dft_001', { payload: expect.objectContaining({ title: 'second' }) }, 'etag-other')
    vi.useRealTimers()
  })

  it('drops a queued autosave when the conflict lands after the workspace unmounted', async () => {
    vi.useFakeTimers()
    let rejectPatch: (error: unknown) => void = () => undefined
    api.patchRecordDraft.mockReturnValueOnce(new Promise((_resolve, reject) => { rejectPatch = reject }))
    const store = memoryDraftBufferStore()
    const { result, unmount } = renderHook(() => useRecordDraft({ mode: 'new', userId: 'usr_1', store }))
    await act(async () => {})
    act(() => result.current.commands.patchPayload({ title: 'first' }))
    await act(async () => {
      await result.current.commands.saveDraft()
    })
    act(() => result.current.commands.patchPayload({ title: 'second' }))
    let saving: Promise<void> = Promise.resolve()
    act(() => {
      saving = result.current.commands.saveDraft()
    })
    await act(async () => {
      await vi.advanceTimersByTimeAsync(2500)
    })
    unmount()
    await act(async () => {
      rejectPatch(new ApiError(409, 'draft changed', {
        code: 'draft_conflict',
        recovery: { server_draft: draftFixture({ etag: 'etag-other' }), local_payload: emptyRecordDraftPayload('usr_1') },
      }))
      await saving
      await vi.advanceTimersByTimeAsync(100)
    })
    // 卸载后不再有解决器，排队的自动保存不能用服务端新 ETag 把本地内容写回去。
    expect(api.patchRecordDraft).toHaveBeenCalledTimes(1)
    vi.useRealTimers()
  })

  it('drops an autosave already queued behind a save that lands a conflict', async () => {
    vi.useFakeTimers()
    let rejectPatch: (error: unknown) => void = () => undefined
    api.patchRecordDraft.mockReturnValueOnce(new Promise((_resolve, reject) => { rejectPatch = reject }))
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({ mode: 'new', userId: 'usr_1', store }))
    await act(async () => {})
    act(() => result.current.commands.patchPayload({ title: 'first' }))
    await act(async () => {
      await result.current.commands.saveDraft()
    })
    act(() => result.current.commands.patchPayload({ title: 'second' }))
    let saving: Promise<void> = Promise.resolve()
    act(() => {
      saving = result.current.commands.saveDraft()
    })
    // 手动保存的响应超过自动保存间隔：定时器已触发，自动保存排在保存链上。
    await act(async () => {
      await vi.advanceTimersByTimeAsync(2500)
    })
    await act(async () => {
      rejectPatch(new ApiError(409, 'draft changed', {
        code: 'draft_conflict',
        recovery: { server_draft: draftFixture({ etag: 'etag-other' }), local_payload: emptyRecordDraftPayload('usr_1') },
      }))
      await saving
      await vi.advanceTimersByTimeAsync(100)
    })
    expect(result.current.state.status).toBe('conflict')
    expect(api.patchRecordDraft).toHaveBeenCalledTimes(1)
    vi.useRealTimers()
  })

  it('discards a late persist after a later successful save', async () => {
    vi.useFakeTimers()
    let releaseWrite: (() => void) | undefined
    const inner = memoryDraftBufferStore()
    const store = {
      ...inner,
      get: (key: string) => inner.get(key),
      list: () => inner.list(),
      delete: (key: string) => inner.delete(key),
      async set(value: Parameters<typeof inner.set>[0], scope: Parameters<typeof inner.set>[1]) {
        await new Promise<void>((resolve) => {
          releaseWrite = resolve
        })
        await inner.set(value, scope)
      },
    }
    api.createRecordDraft.mockResolvedValue(draftFixture())
    const { result } = renderHook(() => useRecordDraft({
      mode: 'new',
      userId: 'usr_1',
      store,
    }))
    await act(async () => {})
    act(() => result.current.commands.patchPayload({ title: 'old' }))
    act(() => {
      vi.advanceTimersByTime(2000)
    })
    await act(async () => {
      await Promise.resolve()
    })
    expect(releaseWrite).toEqual(expect.any(Function))
    act(() => result.current.commands.patchPayload({ title: 'new' }))
    await act(async () => {
      releaseWrite?.()
      await result.current.commands.saveDraft()
    })
    await expect(readUnsyncedDraft(inner, draftBufferKey('usr_1'))).resolves.toBeUndefined()
    vi.useRealTimers()
  })

  it('does not send an autosave that finishes buffering during publication', async () => {
    vi.useFakeTimers()
    const bufferWrite = withResolvers<void>()
    const bufferStarted = withResolvers<void>()
    const preflight = withResolvers<RecordDraft>()
    const preflightStarted = withResolvers<void>()
    const revision = withResolvers<{ record_id: string }>()
    const revisionStarted = withResolvers<void>()
    const inner = memoryDraftBufferStore()
    const store = {
      ...inner,
      async set(value: Parameters<typeof inner.set>[0], scope: Parameters<typeof inner.set>[1]) {
        bufferStarted.resolve()
        await bufferWrite.promise
        await inner.set(value, scope)
      },
    }
    const originalDraft = draftFixture({ record_id: 'rec_001', base_revision_id: 'rrv_001', etag: 'before' })
    const savedDraft = draftFixture({ record_id: 'rec_001', base_revision_id: 'rrv_001', etag: 'published' })
    api.getRecord.mockResolvedValue(recordDetailFixture())
    api.listRecordDrafts.mockResolvedValue({ items: [originalDraft] })
    api.patchRecordDraft.mockImplementationOnce(() => {
      preflightStarted.resolve()
      return preflight.promise
    }).mockRejectedValue(new ApiError(404, 'draft consumed'))
    api.createRecordRevision.mockImplementation(() => {
      revisionStarted.resolve()
      return revision.promise
    })
    const { result } = renderHook(() => useRecordDraft({ mode: 'edit', recordId: 'rec_001', userId: 'usr_1', store }))
    await act(async () => {})
    expect(result.current.state.status).toBe('ready')
    act(() => result.current.commands.patchPayload({ title: 'publish this' }))
    await act(async () => {
      await vi.advanceTimersByTimeAsync(2000)
      await bufferStarted.promise
    })
    let publishing!: Promise<boolean>
    act(() => { publishing = result.current.commands.publish() })
    await act(async () => {
      bufferWrite.resolve()
      await preflightStarted.promise
    })
    expect(api.patchRecordDraft).toHaveBeenCalledTimes(1)
    await act(async () => {
      preflight.resolve(savedDraft)
      await revisionStarted.promise
    })
    expect(api.createRecordRevision).toHaveBeenCalledWith('rec_001', expect.objectContaining({
      draft_id: savedDraft.draft_id,
      draft_etag: 'published',
    }), expect.any(String))
    await act(async () => {
      revision.resolve({ record_id: 'rec_001' })
      expect(await publishing).toBe(true)
    })
    expect(api.patchRecordDraft).toHaveBeenCalledTimes(1)
    expect(api.createRecordRevision).toHaveBeenCalledTimes(1)
    expect(result.current.state.status).toBe('ready')
    expect(result.current.state.message).toBe('')
    expect(result.current.state.draft).toBeNull()
  })

  it('drops an ordinary save queued before publication while preserving the in-flight save', async () => {
    api.getRecord.mockResolvedValue(recordDetailFixture())
    api.listRecordDrafts.mockResolvedValue({ items: [draftFixture({ record_id: 'rec_001', base_revision_id: 'rrv_001', etag: 'initial' })] })
    const first = withResolvers<RecordDraft>()
    api.patchRecordDraft.mockReturnValueOnce(first.promise)
      .mockResolvedValueOnce(draftFixture({ record_id: 'rec_001', base_revision_id: 'rrv_001', etag: 'for-publication' }))
    api.createRecordRevision.mockResolvedValue({ record_id: 'rec_001' })
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({ mode: 'edit', recordId: 'rec_001', userId: 'usr_1', store }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    act(() => result.current.commands.patchPayload({ title: 'latest' }))
    let firstSave!: Promise<void>
    act(() => { firstSave = result.current.commands.saveDraft() })
    await waitFor(() => expect(api.patchRecordDraft).toHaveBeenCalledTimes(1))
    let queuedSave!: Promise<void>
    let publishing!: Promise<boolean>
    act(() => {
      queuedSave = result.current.commands.saveDraft()
      publishing = result.current.commands.publish()
    })
    await act(async () => {
      first.resolve(draftFixture({ record_id: 'rec_001', base_revision_id: 'rrv_001', etag: 'first-saved' }))
      await firstSave
      await queuedSave
      expect(await publishing).toBe(true)
    })
    expect(api.patchRecordDraft).toHaveBeenCalledTimes(2)
    expect(api.patchRecordDraft).toHaveBeenLastCalledWith('dft_001', { payload: expect.objectContaining({ title: 'latest' }) }, 'first-saved')
    expect(api.createRecordRevision).toHaveBeenCalledTimes(1)
    expect(api.createRecordRevision).toHaveBeenCalledWith('rec_001', expect.objectContaining({ draft_etag: 'for-publication' }), expect.any(String))
    expect(result.current.state.status).toBe('ready')
  })

  it('deletes the synced buffer after a successful draft save', async () => {
    api.createRecordDraft.mockResolvedValue(draftFixture())
    const store = memoryDraftBufferStore()
    await seedUnsyncedDraft(store, {
      key: draftBufferKey('usr_1'),
      userId: 'usr_1',
      payload: { ...emptyRecordDraftPayload('usr_1'), title: 'buffered' },
      updatedAt: Date.now(),
    })
    const { result } = renderHook(() => useRecordDraft({
      mode: 'new',
      userId: 'usr_1',
      store,
    }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    act(() => result.current.commands.patchPayload({ title: 'saved' }))
    await act(async () => {
      await result.current.commands.saveDraft()
    })
    await expect(readUnsyncedDraft(store, draftBufferKey('usr_1'))).resolves.toBeUndefined()
  })

  it('waits for an in-flight save then patches the latest payload before publish', async () => {
    let resolveSave: ((value: RecordDraft) => void) | undefined
    api.createRecordDraft.mockImplementationOnce(() => new Promise<RecordDraft>((resolve) => {
      resolveSave = resolve
    }))
    api.patchRecordDraft.mockResolvedValue(draftFixture({ etag: 'etag-2' }))
    api.createRecord.mockResolvedValue({ record_id: ORDINARY_RECORD_ID })
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({
      mode: 'new',
      userId: 'usr_1',
      store,
    }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    act(() => result.current.commands.patchPayload({ title: 'one' }))
    act(() => {
      void result.current.commands.saveDraft()
    })
    await waitFor(() => expect(resolveSave).toEqual(expect.any(Function)))
    act(() => result.current.commands.patchPayload({ title: 'two', body_markdown: 'latest body' }))
    await act(async () => {
      resolveSave?.(draftFixture({ etag: 'etag-1' }))
    })
    await act(async () => {
      await result.current.commands.publish()
    })
    expect(api.patchRecordDraft).toHaveBeenCalledWith(
      'dft_001',
      { payload: expect.objectContaining({ title: 'two', body_markdown: 'latest body' }) },
      'etag-1',
    )
    expect(api.createRecord).toHaveBeenCalledWith({
      draft_id: 'dft_001',
      draft_etag: 'etag-2',
      record_id: ORDINARY_RECORD_ID,
      allocation: expect.objectContaining({ record_id: ORDINARY_RECORD_ID }),
    }, expect.any(String))
  })

  it('uses the server draft as the conflict server side and refreshes the etag', async () => {
    const serverDraft = draftFixture({
      etag: 'etag-server',
      payload: { ...emptyRecordDraftPayload('usr_1'), title: 'server draft', body_markdown: 'theirs' },
    })
    api.createRecordDraft.mockRejectedValue(new ApiError(409, 'draft conflict', {
      recovery: { server_draft: serverDraft, local_payload: emptyRecordDraftPayload('usr_1') },
    }))
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({
      mode: 'new',
      userId: 'usr_1',
      store,
    }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    act(() => result.current.commands.patchPayload({ title: 'mine', body_markdown: 'keep me' }))
    await act(async () => {
      await result.current.commands.saveDraft()
    })
    expect(result.current.state.status).toBe('conflict')
    expect(result.current.state.conflictServer).toMatchObject({ title: 'server draft', body_markdown: 'theirs' })
    expect(result.current.state.draft?.etag).toBe('etag-server')
    expect(result.current.state.payload.body_markdown).toBe('keep me')
  })

  it('keeps the editor payload after an ordinary draft save error', async () => {
    api.createRecordDraft.mockRejectedValue(new ApiError(400, 'title required'))
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({
      mode: 'new',
      userId: 'usr_1',
      store,
    }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    act(() => result.current.commands.patchPayload({ title: 'Draft title', body_markdown: 'keep me' }))
    await act(async () => {
      await result.current.commands.saveDraft()
    })
    expect(result.current.state.payload.body_markdown).toBe('keep me')
    expect(result.current.state.status).toBe('ready')
    expect(result.current.state.message).toContain('title required')
    expect(result.current.state.dirty).toBe(true)
  })

  it('keeps local input when draft save reports a conflict during publish', async () => {
    api.createRecordDraft.mockRejectedValue(new ApiError(409, 'draft conflict', {
      recovery: { server_draft: draftFixture(), local_payload: emptyRecordDraftPayload('usr_1') },
    }))
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({
      mode: 'new',
      userId: 'usr_1',
      store,
    }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    act(() => result.current.commands.patchPayload({ body_markdown: 'keep me' }))
    await act(async () => {
      await result.current.commands.publish()
    })
    expect(result.current.state.status).toBe('conflict')
    expect(result.current.state.payload.body_markdown).toBe('keep me')
  })

  it('keeps dirty true when the operator types during an in-flight draft save', async () => {
    let resolveSave: ((value: RecordDraft) => void) | undefined
    api.createRecordDraft.mockImplementationOnce(() => new Promise<RecordDraft>((resolve) => {
      resolveSave = resolve
    }))
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({
      mode: 'new',
      userId: 'usr_1',
      store,
    }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    act(() => result.current.commands.patchPayload({ title: 'one' }))
    let savePromise: Promise<void> = Promise.resolve()
    act(() => {
      savePromise = result.current.commands.saveDraft()
    })
    await waitFor(() => expect(resolveSave).toEqual(expect.any(Function)))
    act(() => result.current.commands.patchPayload({ title: 'two' }))
    await act(async () => {
      resolveSave?.(draftFixture())
      await savePromise
    })
    expect(result.current.state.payload.title).toBe('two')
    expect(result.current.state.dirty).toBe(true)
  })

  it.each([
    { name: 'keeps every existing evidence snapshot in order', ids: ['evs_b', 'evs_a', 'evs_c'] },
    { name: 'sends an explicit empty evidence list when the record has none', ids: [] as string[] },
  ])('formal revision save $name', async ({ ids }) => {
    // 修订的证据是请求里的有序全集；缺省会让后端把新修订的证据置空。
    api.getRecord.mockResolvedValue(recordDetailFixture({
      current: recordRevisionFixture({ evidence_snapshot_ids: ids }),
    }))
    api.createRecordDraft.mockResolvedValue(draftFixture({ record_id: 'rec_001', base_revision_id: 'rrv_001' }))
    api.createRecordRevision.mockResolvedValue({ record_id: 'rec_001' })
    // store 必须在渲染外创建：hook 的加载 effect 依赖其引用，每次渲染新建会无限重载。
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({
      mode: 'edit',
      recordId: 'rec_001',
      userId: 'usr_1',
      store,
    }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    await act(async () => {
      await result.current.commands.publish()
    })
    expect(api.createRecordRevision).toHaveBeenCalledWith('rec_001', expect.objectContaining({
      evidence_items: ids.map((id) => ({ existing_snapshot_id: id })),
    }), expect.any(String))
  })

  describe('opaque revision publication failure', () => {
    const opaque = new ApiError(404, 'resource not found', { code: 'resource_not_found' })

    async function openEditor() {
      api.getRecord.mockResolvedValueOnce(recordDetailFixture())
      api.createRecordDraft.mockResolvedValue(draftFixture({ record_id: 'rec_001', base_revision_id: 'rrv_001' }))
      api.createRecordRevision.mockRejectedValueOnce(opaque)
      const store = memoryDraftBufferStore()
      const hook = renderHook(() => useRecordDraft({ mode: 'edit', recordId: 'rec_001', userId: 'usr_1', store }))
      await waitFor(() => expect(hook.result.current.state.status).toBe('ready'))
      act(() => hook.result.current.commands.patchPayload({ title: 'local title', save_reason: 'keep this reason' }))
      return { ...hook, store }
    }

    it('hides and pauses the editor until the unchanged editable record is confirmed', async () => {
      const { result } = await openEditor()
      const readback = withResolvers<RecordDetail>()
      api.getRecord.mockReturnValueOnce(readback.promise)
      let publishing!: Promise<boolean>
      act(() => { publishing = result.current.commands.publish() })
      await waitFor(() => expect(result.current.state.status).toBe('loading'))
      const saves = api.createRecordDraft.mock.calls.length + api.patchRecordDraft.mock.calls.length
      await act(async () => {
        result.current.commands.patchPayload({ title: 'blocked' })
        await result.current.commands.saveDraft()
        expect(await result.current.commands.publish()).toBe(false)
      })
      expect(api.createRecordDraft.mock.calls.length + api.patchRecordDraft.mock.calls.length).toBe(saves)
      expect(api.createRecordRevision).toHaveBeenCalledTimes(1)
      await act(async () => { readback.resolve(recordDetailFixture()); expect(await publishing).toBe(false) })
      expect(result.current.state.status).toBe('ready')
      expect(result.current.state.payload).toEqual(expect.objectContaining({ title: 'local title', save_reason: 'keep this reason' }))
      expect(result.current.state.message).toContain('主体或草稿暂不可用')
      expect(result.current.state.draft?.draft_id).toBe('dft_001')
      expect(api.createRecordRevision).toHaveBeenCalledTimes(1)
    })

    it('serializes an earlier save before publication and blocks manual saves until readback settles', async () => {
      const { result } = await openEditor()
      const firstSave = withResolvers<RecordDraft>()
      const readback = withResolvers<RecordDetail>()
      const revision = withResolvers<unknown>()
      api.createRecordDraft.mockReturnValueOnce(firstSave.promise)
      api.createRecordRevision.mockReset().mockReturnValueOnce(revision.promise)
      api.getRecord.mockReturnValueOnce(readback.promise)

      let saving!: Promise<void>
      act(() => { saving = result.current.commands.saveDraft() })
      await waitFor(() => expect(api.createRecordDraft).toHaveBeenCalledTimes(1))
      let publishing!: Promise<boolean>
      act(() => {
        publishing = result.current.commands.publish()
        void result.current.commands.saveDraft()
      })
      expect(result.current.commands.isPublishing()).toBe(true)
      expect(api.createRecordRevision).not.toHaveBeenCalled()
      expect(api.patchRecordDraft).not.toHaveBeenCalled()

      await act(async () => { firstSave.resolve(draftFixture({ record_id: 'rec_001', base_revision_id: 'rrv_001' })); await saving })
      await waitFor(() => expect(api.createRecordRevision).toHaveBeenCalledTimes(1))
      expect(api.patchRecordDraft).toHaveBeenCalledTimes(1)
      await act(async () => { await result.current.commands.saveDraft() })
      expect(api.patchRecordDraft).toHaveBeenCalledTimes(1)

      await act(async () => { revision.reject(opaque) })
      await waitFor(() => expect(result.current.state.status).toBe('loading'))
      await act(async () => {
        await result.current.commands.saveDraft()
        result.current.commands.dismissConflict()
        result.current.commands.patchPayload({ title: 'blocked' })
      })
      expect(result.current.state.status).toBe('loading')
      expect(result.current.state.conflictPayload).toBeNull()
      expect(result.current.state.conflictServer).toBeNull()
      expect(api.patchRecordDraft).toHaveBeenCalledTimes(1)
      await act(async () => { readback.resolve(recordDetailFixture()); expect(await publishing).toBe(false) })
      expect(result.current.state.status).toBe('ready')
      expect(result.current.state.payload).toEqual(expect.objectContaining({ title: 'local title', save_reason: 'keep this reason' }))
    })

    it('settles an earlier draft conflict before publication can send a revision', async () => {
      const { result } = await openEditor()
      await act(async () => { await result.current.commands.saveDraft() })
      const pendingSave = withResolvers<RecordDraft>()
      api.patchRecordDraft.mockReturnValueOnce(pendingSave.promise)
      let saving!: Promise<void>
      act(() => { saving = result.current.commands.saveDraft() })
      await waitFor(() => expect(api.patchRecordDraft).toHaveBeenCalledTimes(1))
      let publishing!: Promise<boolean>
      act(() => { publishing = result.current.commands.publish() })
      expect(api.createRecordRevision).not.toHaveBeenCalled()
      await act(async () => {
        pendingSave.reject(new ApiError(409, 'draft changed', { code: 'draft_conflict', recovery: { server_draft: draftFixture({ etag: 'other' }) } }))
        await saving
        expect(await publishing).toBe(false)
      })
      expect(result.current.state.status).toBe('conflict')
      expect(api.createRecordRevision).not.toHaveBeenCalled()
      expect(api.patchRecordDraft).toHaveBeenCalledTimes(1)
    })

    it('waits for a delayed revision conflict read before a queued publication', async () => {
      const { result } = await openEditor()
      await act(async () => { await result.current.commands.saveDraft() })
      const conflictRead = withResolvers<RecordDetail>()
      api.getRecord.mockReturnValueOnce(conflictRead.promise)
      api.patchRecordDraft.mockRejectedValueOnce(new ApiError(409, 'revision changed', { code: 'record_revision_conflict' }))
      let saving!: Promise<void>
      act(() => { saving = result.current.commands.saveDraft() })
      await waitFor(() => expect(api.getRecord).toHaveBeenCalledTimes(2))
      let publishing!: Promise<boolean>
      act(() => { publishing = result.current.commands.publish() })
      expect(api.createRecordRevision).not.toHaveBeenCalled()
      await act(async () => {
        conflictRead.resolve(recordDetailFixture())
        await saving
        expect(await publishing).toBe(false)
      })
      expect(result.current.state.status).toBe('conflict')
      expect(api.createRecordRevision).not.toHaveBeenCalled()
    })

    it.each([
      ['denied', () => Promise.reject(new ApiError(403, 'denied'))],
      ['uncertain', () => Promise.reject(new Error('network unavailable'))],
      ['missing record', () => Promise.reject(new ApiError(404, 'gone'))],
      ['different id', () => Promise.resolve(recordDetailFixture({ record_id: 'rec_other' }))],
      ['inactive', () => Promise.resolve(recordDetailFixture({ lifecycle: 'trashed' }))],
      ['no update', () => Promise.resolve(recordDetailFixture({ capabilities: { ...recordDetailFixture().capabilities, update: false } }))],
      ['no draft', () => Promise.resolve(recordDetailFixture({ capabilities: { ...recordDetailFixture().capabilities, draft: false } }))],
      ['revision changed', () => Promise.resolve(recordDetailFixture({ current_revision_id: 'rrv_other' }))],
      ['lock changed', () => Promise.resolve(recordDetailFixture({ lock_version: 8 }))],
      ['authorization changed', () => Promise.resolve(recordDetailFixture({ authorization_epoch: 6 }))],
    ])('closes when readback is %s', async (_name, readback) => {
      const { result } = await openEditor()
      api.getRecord.mockImplementationOnce(readback)
      await act(async () => { expect(await result.current.commands.publish()).toBe(false) })
      expect(result.current.state.status).toBe('revoked')
      expect(result.current.state.payload.title).toBe('')
      expect(result.current.state.draft).toBeNull()
      expect(api.createRecordRevision).toHaveBeenCalledTimes(1)
    })

    it('ignores an older authorization read that fails during the fresh readback', async () => {
      const { result } = await openEditor()
      const older = withResolvers<void>()
      const readback = withResolvers<RecordDetail>()
      api.getRecord.mockImplementationOnce(() => older.promise.then(() => Promise.reject(new ApiError(403, 'stale'))))
      api.getRecord.mockReturnValueOnce(readback.promise)
      act(() => { window.dispatchEvent(new Event('online')) })
      let publishing!: Promise<boolean>
      act(() => { publishing = result.current.commands.publish() })
      await waitFor(() => expect(result.current.state.status).toBe('loading'))
      await act(async () => { older.resolve(); await older.promise })
      expect(result.current.state.status).toBe('loading')
      await act(async () => { readback.resolve(recordDetailFixture()); await publishing })
      expect(result.current.state.status).toBe('ready')
      expect(result.current.state.payload.save_reason).toBe('keep this reason')
    })

    it('never reopens after cleanup while readback is pending', async () => {
      const { result } = await openEditor()
      const readback = withResolvers<RecordDetail>()
      api.getRecord.mockReturnValueOnce(readback.promise)
      let publishing!: Promise<boolean>
      act(() => { publishing = result.current.commands.publish() })
      await waitFor(() => expect(result.current.state.status).toBe('loading'))
      act(() => result.current.commands.closeForCleanup())
      await act(async () => { readback.resolve(recordDetailFixture()); await publishing })
      expect(result.current.state.status).toBe('empty')
      expect(result.current.state.payload.title).toBe('')
    })

    it('does not apply a pending readback after unmount', async () => {
      const { result, unmount } = await openEditor()
      const readback = withResolvers<RecordDetail>()
      api.getRecord.mockReturnValueOnce(readback.promise)
      let publishing!: Promise<boolean>
      act(() => { publishing = result.current.commands.publish() })
      await waitFor(() => expect(result.current.state.status).toBe('loading'))
      unmount()
      await act(async () => { readback.resolve(recordDetailFixture()); expect(await publishing).toBe(false) })
      expect(api.createRecordRevision).toHaveBeenCalledTimes(1)
    })

    it('closes when durable cleanup invalidates the scope before readback completes', async () => {
      const { result, store } = await openEditor()
      const readback = withResolvers<RecordDetail>()
      api.getRecord.mockReturnValueOnce(readback.promise)
      let publishing!: Promise<boolean>
      act(() => { publishing = result.current.commands.publish() })
      await waitFor(() => expect(result.current.state.status).toBe('loading'))
      await store.applyCleanup('usr_1', 'browser_one', { version: 1, cursor: '1', operation_id: 'rpo_one', record_id: 'rec_001', cleanup_epoch: '1', scopes: ['markdown_draft_buffer', 'markdown_workspace'] })
      await act(async () => { readback.resolve(recordDetailFixture()); await publishing })
      expect(result.current.state.status).toBe('revoked')
      expect(result.current.state.payload.title).toBe('')
    })

    it('discards the previous record readback when the workspace identity changes', async () => {
      const store = memoryDraftBufferStore()
      api.getRecord.mockResolvedValueOnce(recordDetailFixture())
      api.createRecordDraft.mockResolvedValue(draftFixture({ record_id: 'rec_001', base_revision_id: 'rrv_001' }))
      api.createRecordRevision.mockRejectedValueOnce(opaque)
      const hook = renderHook(({ recordId }) => useRecordDraft({ mode: 'edit', recordId, userId: 'usr_1', store }), { initialProps: { recordId: 'rec_001' } })
      await waitFor(() => expect(hook.result.current.state.status).toBe('ready'))
      const readback = withResolvers<RecordDetail>()
      api.getRecord.mockReturnValueOnce(readback.promise)
      let publishing!: Promise<boolean>
      act(() => { publishing = hook.result.current.commands.publish() })
      await waitFor(() => expect(hook.result.current.state.status).toBe('loading'))
      api.getRecord.mockResolvedValueOnce(recordDetailFixture({ record_id: 'rec_002', current: recordRevisionFixture({ record_id: 'rec_002', title: 'other record' }) }))
      hook.rerender({ recordId: 'rec_002' })
      await waitFor(() => expect(hook.result.current.state.payload.title).toBe('other record'))
      await act(async () => { readback.resolve(recordDetailFixture()); await publishing })
      expect(hook.result.current.state.status).toBe('ready')
      expect(hook.result.current.state.record?.record_id).toBe('rec_002')
      expect(hook.result.current.state.payload.title).toBe('other record')
    })

    it('closes on a 404 from the post-success refresh instead of invoking recovery', async () => {
      const { result } = await openEditor()
      api.createRecordRevision.mockReset().mockResolvedValueOnce({ record_id: 'rec_001' })
      api.getRecord.mockRejectedValueOnce(opaque)
      await act(async () => { expect(await result.current.commands.publish()).toBe(true) })
      expect(result.current.state.status).toBe('revoked')
      expect(api.getRecord).toHaveBeenCalledTimes(2)
    })

    it('does not recover a different opaque code', async () => {
      const { result } = await openEditor()
      api.createRecordRevision.mockReset().mockRejectedValueOnce(new ApiError(404, 'gone', { code: 'other' }))
      await act(async () => { expect(await result.current.commands.publish()).toBe(false) })
      expect(result.current.state.status).toBe('revoked')
      expect(api.getRecord).toHaveBeenCalledTimes(1)
    })
  })

  it('opens the conflict resolver when formal save reports a newer revision', async () => {
    api.getRecord.mockResolvedValue(recordDetailFixture())
    api.createRecordDraft.mockResolvedValue(draftFixture({
      record_id: 'rec_001',
      base_revision_id: 'rrv_001',
    }))
    api.createRecordRevision.mockRejectedValue(new ApiError(409, 'revision advanced', {
      recovery: { server_revision_id: 'rrv_002' },
    }))
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({
      mode: 'edit',
      recordId: 'rec_001',
      userId: 'usr_1',
      store,
    }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    await act(async () => {
      await result.current.commands.publish()
    })
    expect(result.current.state.status).toBe('conflict')
    expect(result.current.state.conflictPayload).not.toBeNull()
  })

  describe('after a formal revision conflict', () => {
    const first = recordDetailFixture()
    const second = recordDetailFixture({
      current_revision_id: 'rrv_002',
      lock_version: 8,
      authorization_epoch: 5,
      current: recordRevisionFixture({ revision_id: 'rrv_002', title: 'server advanced', evidence_snapshot_ids: ['evs_server'] }),
    })
    const third = recordDetailFixture({
      current_revision_id: 'rrv_003',
      lock_version: 9,
      authorization_epoch: 6,
      current: recordRevisionFixture({ revision_id: 'rrv_003', title: 'advanced again', evidence_snapshot_ids: ['evs_third'] }),
    })
    const staleDraft = draftFixture({ draft_id: 'rdf_old', etag: 'etag-old', record_id: 'rec_001', base_revision_id: 'rrv_001' })
    const revisionConflict = (serverRevisionId: string, draft?: RecordDraft) => new ApiError(409, 'revision advanced', {
      recovery: { server_revision_id: serverRevisionId, server_lock_version: 8, server_authorization_epoch: 5, ...(draft ? { draft } : {}) },
    })

    async function openConflict() {
      api.getRecord.mockResolvedValueOnce(first).mockResolvedValue(second)
      api.createRecordDraft.mockResolvedValueOnce(staleDraft)
      api.createRecordRevision
        .mockRejectedValueOnce(revisionConflict('rrv_002', staleDraft))
        .mockResolvedValueOnce({ record_id: 'rec_001' })
      const store = memoryDraftBufferStore()
      const hook = renderHook(() => useRecordDraft({ mode: 'edit', recordId: 'rec_001', userId: 'usr_1', store }))
      await waitFor(() => expect(hook.result.current.state.status).toBe('ready'))
      act(() => hook.result.current.commands.patchPayload({ title: 'mine' }))
      await act(async () => {
        await hook.result.current.commands.publish()
      })
      expect(hook.result.current.state.status).toBe('conflict')
      return hook
    }

    it('rebases the same draft onto the confirmed head, then publishes against that head', async () => {
      api.patchRecordDraft.mockResolvedValueOnce(draftFixture({ draft_id: 'rdf_old', etag: 'etag-rebased', record_id: 'rec_001', base_revision_id: 'rrv_002' }))
      const { result } = await openConflict()

      const merged = { ...result.current.state.payload, title: 'merged' }
      act(() => result.current.commands.resolveConflict(merged))
      await act(async () => {
        await result.current.commands.publish()
      })

      // 草稿 ID 不变（附件归属随之保留），由服务端在同一事务里核对 ETag 与当前头后改基准。
      expect(api.createRecordDraft).toHaveBeenCalledTimes(1)
      expect(api.patchRecordDraft).toHaveBeenCalledWith('rdf_old', {
        payload: expect.objectContaining({ title: 'merged' }),
        base_revision_id: 'rrv_002',
      }, 'etag-old')
      expect(api.createRecordRevision).toHaveBeenLastCalledWith('rec_001', expect.objectContaining({
        draft_id: 'rdf_old',
        draft_etag: 'etag-rebased',
        base_revision_id: 'rrv_002',
        lock_version: 8,
        authorization_epoch: 5,
        evidence_items: [{ existing_snapshot_id: 'evs_server' }],
      }), expect.any(String))
      expect(result.current.state.status).toBe('ready')
    })

    it('keeps the confirmed head when a background refresh sees a newer one', async () => {
      api.patchRecordDraft.mockResolvedValueOnce(draftFixture({ draft_id: 'rdf_old', etag: 'etag-rebased', record_id: 'rec_001', base_revision_id: 'rrv_002' }))
      const { result } = await openConflict()
      act(() => result.current.commands.resolveConflict({ ...result.current.state.payload, title: 'merged' }))
      api.getRecord.mockResolvedValue(third)
      await act(async () => {
        document.dispatchEvent(new Event('visibilitychange'))
      })
      await waitFor(() => expect(result.current.state.record?.current_revision_id).toBe('rrv_003'))

      await act(async () => {
        await result.current.commands.publish()
      })

      // 用户没看过 rrv_003，不能拿它的锁版本与证据替用户发布；服务端会因头已变再次拒绝。
      expect(api.patchRecordDraft).toHaveBeenCalledWith('rdf_old', expect.objectContaining({ base_revision_id: 'rrv_002' }), 'etag-old')
      expect(api.createRecordRevision).toHaveBeenLastCalledWith('rec_001', expect.objectContaining({
        base_revision_id: 'rrv_002',
        lock_version: 8,
        evidence_items: [{ existing_snapshot_id: 'evs_server' }],
      }), expect.any(String))
    })

    it('reopens the resolver on the newer head when it moves again before the rebase lands', async () => {
      const { result } = await openConflict()
      act(() => result.current.commands.resolveConflict({ ...result.current.state.payload, title: 'merged' }))
      api.getRecord.mockResolvedValue(third)
      api.patchRecordDraft
        .mockRejectedValueOnce(revisionConflict('rrv_003', staleDraft))
        .mockResolvedValueOnce(draftFixture({ draft_id: 'rdf_old', etag: 'etag-third', record_id: 'rec_001', base_revision_id: 'rrv_003' }))

      await act(async () => {
        await result.current.commands.publish()
      })
      expect(result.current.state.status).toBe('conflict')
      expect(result.current.state.record?.current_revision_id).toBe('rrv_003')
      expect(api.createRecordRevision).toHaveBeenCalledTimes(1)

      act(() => result.current.commands.resolveConflict({ ...result.current.state.payload, title: 'merged twice' }))
      await act(async () => {
        await result.current.commands.saveDraft()
      })
      expect(api.patchRecordDraft).toHaveBeenLastCalledWith('rdf_old', expect.objectContaining({ base_revision_id: 'rrv_003' }), 'etag-old')
    })

    it('leaves the draft base alone when the operator dismisses the conflict', async () => {
      const { result } = await openConflict()
      act(() => result.current.commands.dismissConflict())
      act(() => result.current.commands.patchPayload({ title: 'mine again' }))
      await act(async () => {
        await result.current.commands.saveDraft()
      })
      expect(api.patchRecordDraft).toHaveBeenCalledWith('rdf_old', { payload: expect.objectContaining({ title: 'mine again' }) }, 'etag-old')
    })

    it('keeps the pre-conflict base when the operator dismisses a create conflict', async () => {
      api.getRecord.mockResolvedValueOnce(first).mockResolvedValue(second)
      api.createRecordDraft
        .mockRejectedValueOnce(revisionConflict('rrv_002'))
        .mockRejectedValueOnce(revisionConflict('rrv_002'))
      const store = memoryDraftBufferStore()
      const { result } = renderHook(() => useRecordDraft({ mode: 'edit', recordId: 'rec_001', userId: 'usr_1', store }))
      await waitFor(() => expect(result.current.state.status).toBe('ready'))
      act(() => result.current.commands.patchPayload({ title: 'mine' }))
      await act(async () => {
        await result.current.commands.saveDraft()
      })
      act(() => result.current.commands.dismissConflict())

      await act(async () => {
        await result.current.commands.publish()
      })

      // 用户没确认 rrv_002：仍按冲突前的 rrv_001 创建，服务端再次拒绝并重新打开解决器，不会按新头发布。
      expect(api.createRecordDraft).toHaveBeenLastCalledWith(expect.objectContaining({ base_revision_id: 'rrv_001' }))
      expect(api.createRecordRevision).not.toHaveBeenCalled()
      expect(result.current.state.status).toBe('conflict')
    })

    it('binds the resolver to the conflict snapshot even when an older background read lands later', async () => {
      let resolveStaleRead: (detail: typeof first) => void = () => undefined
      api.getRecord
        .mockResolvedValueOnce(first)
        .mockReturnValueOnce(new Promise((resolve) => { resolveStaleRead = resolve }))
        .mockResolvedValue(second)
      api.createRecordDraft.mockResolvedValueOnce(staleDraft)
      api.createRecordRevision
        .mockRejectedValueOnce(revisionConflict('rrv_002', staleDraft))
        .mockResolvedValueOnce({ record_id: 'rec_001' })
      api.patchRecordDraft.mockResolvedValueOnce(draftFixture({ draft_id: 'rdf_old', etag: 'etag-rebased', record_id: 'rec_001', base_revision_id: 'rrv_002' }))
      const store = memoryDraftBufferStore()
      const { result } = renderHook(() => useRecordDraft({ mode: 'edit', recordId: 'rec_001', userId: 'usr_1', store }))
      await waitFor(() => expect(result.current.state.status).toBe('ready'))
      act(() => result.current.commands.patchPayload({ title: 'mine' }))
      await act(async () => {
        document.dispatchEvent(new Event('visibilitychange'))
      })
      await act(async () => {
        await result.current.commands.publish()
      })
      expect(result.current.state.conflictServer?.title).toBe('server advanced')

      await act(async () => {
        resolveStaleRead(first)
      })
      expect(result.current.state.record?.current_revision_id).toBe('rrv_002')
      expect(result.current.state.conflictServer?.title).toBe('server advanced')

      act(() => result.current.commands.resolveConflict({ ...result.current.state.payload, title: 'merged' }))
      await act(async () => {
        await result.current.commands.publish()
      })
      expect(api.patchRecordDraft).toHaveBeenCalledWith('rdf_old', expect.objectContaining({ base_revision_id: 'rrv_002' }), 'etag-old')
    })

    it('asks for confirmation when only the lock version or authorization epoch moved', async () => {
      const relocked = recordDetailFixture({ lock_version: 9, authorization_epoch: 6 })
      api.getRecord.mockResolvedValueOnce(first).mockResolvedValue(relocked)
      api.createRecordDraft.mockResolvedValueOnce(staleDraft)
      api.patchRecordDraft.mockResolvedValueOnce(draftFixture({ draft_id: 'rdf_old', etag: 'etag-saved', record_id: 'rec_001', base_revision_id: 'rrv_001' }))
      // 同一修订上的 CAS 失败只有错误码，没有 recovery。
      api.createRecordRevision
        .mockRejectedValueOnce(new ApiError(409, 'record revision changed', { code: 'record_revision_conflict' }))
        .mockResolvedValueOnce({ record_id: 'rec_001' })
      const store = memoryDraftBufferStore()
      const { result } = renderHook(() => useRecordDraft({ mode: 'edit', recordId: 'rec_001', userId: 'usr_1', store }))
      await waitFor(() => expect(result.current.state.status).toBe('ready'))
      act(() => result.current.commands.patchPayload({ title: 'mine' }))
      await act(async () => {
        await result.current.commands.publish()
      })
      expect(result.current.state.status).toBe('conflict')

      act(() => result.current.commands.resolveConflict({ ...result.current.state.payload, title: 'merged' }))
      await act(async () => {
        await result.current.commands.publish()
      })
      expect(api.patchRecordDraft).toHaveBeenCalledWith('rdf_old', { payload: expect.objectContaining({ title: 'merged' }) }, 'etag-old')
      expect(api.createRecordRevision).toHaveBeenLastCalledWith('rec_001', expect.objectContaining({
        draft_etag: 'etag-saved',
        base_revision_id: 'rrv_001',
        lock_version: 9,
        authorization_epoch: 6,
      }), expect.any(String))
    })

    it('reports instead of opening an unconfirmable resolver when the new head cannot be read', async () => {
      api.getRecord.mockResolvedValueOnce(first).mockRejectedValue(new ApiError(503, 'record service unavailable'))
      api.createRecordDraft.mockResolvedValueOnce(staleDraft)
      api.createRecordRevision.mockRejectedValueOnce(revisionConflict('rrv_002', staleDraft))
      const store = memoryDraftBufferStore()
      const { result } = renderHook(() => useRecordDraft({ mode: 'edit', recordId: 'rec_001', userId: 'usr_1', store }))
      await waitFor(() => expect(result.current.state.status).toBe('ready'))
      act(() => result.current.commands.patchPayload({ title: 'mine' }))
      await act(async () => {
        await result.current.commands.publish()
      })
      expect(result.current.state.status).toBe('ready')
      expect(result.current.state.conflictPayload).toBeNull()
      expect(result.current.state.message).toBe('记录已有新修订，暂时无法读取，请稍后重试')
    })

    it('holds server saves while the resolver is open', async () => {
      const { result } = await openConflict()
      const patches = api.patchRecordDraft.mock.calls.length
      await act(async () => {
        await result.current.commands.saveDraft()
      })
      expect(api.patchRecordDraft).toHaveBeenCalledTimes(patches)
    })

    it('blocks manual draft saves during publication and keeps the formal conflict bound to its head', async () => {
      api.getRecord.mockResolvedValueOnce(first).mockResolvedValue(second)
      api.createRecordDraft.mockResolvedValueOnce(staleDraft)
      const revision = withResolvers<RecordMutationResult>()
      api.createRecordRevision.mockReturnValueOnce(revision.promise)
      const store = memoryDraftBufferStore()
      const { result } = renderHook(() => useRecordDraft({ mode: 'edit', recordId: 'rec_001', userId: 'usr_1', store }))
      await waitFor(() => expect(result.current.state.status).toBe('ready'))
      act(() => result.current.commands.patchPayload({ title: 'mine' }))
      let publishing: Promise<boolean> = Promise.resolve(false)
      await act(async () => {
        publishing = result.current.commands.publish()
        await waitFor(() => expect(api.createRecordRevision).toHaveBeenCalled())
      })

      act(() => result.current.commands.patchPayload({ title: 'mine again' }))
      await act(async () => { await result.current.commands.saveDraft() })
      expect(api.patchRecordDraft).not.toHaveBeenCalled()
      expect(result.current.state.payload.title).toBe('mine')

      await act(async () => {
        revision.reject(revisionConflict('rrv_002', staleDraft))
        await publishing
      })
      expect(result.current.state.conflictServer?.title).toBe('server advanced')
      expect(result.current.state.conflictPayload?.title).toBe('mine')

      api.patchRecordDraft.mockResolvedValueOnce(draftFixture({
        draft_id: 'rdf_old', record_id: 'rec_001', base_revision_id: 'rrv_002',
      }))
      act(() => result.current.commands.resolveConflict({ ...result.current.state.payload, title: 'merged' }))
      await act(async () => { await result.current.commands.saveDraft() })
      expect(api.patchRecordDraft).toHaveBeenCalledWith('rdf_old', {
        payload: expect.objectContaining({ title: 'merged' }), base_revision_id: 'rrv_002',
      }, 'etag-old')
    })

    it('creates the first draft on the confirmed head when the create itself hit a stale base', async () => {
      api.getRecord.mockResolvedValueOnce(first).mockResolvedValue(second)
      api.createRecordDraft
        .mockRejectedValueOnce(revisionConflict('rrv_002'))
        .mockResolvedValueOnce(draftFixture({ draft_id: 'rdf_new', record_id: 'rec_001', base_revision_id: 'rrv_002' }))
      const store = memoryDraftBufferStore()
      const { result } = renderHook(() => useRecordDraft({ mode: 'edit', recordId: 'rec_001', userId: 'usr_1', store }))
      await waitFor(() => expect(result.current.state.status).toBe('ready'))
      act(() => result.current.commands.patchPayload({ title: 'mine' }))
      await act(async () => {
        await result.current.commands.saveDraft()
      })
      expect(result.current.state.status).toBe('conflict')

      act(() => result.current.commands.resolveConflict({ ...result.current.state.payload, title: 'merged' }))
      await act(async () => {
        await result.current.commands.saveDraft()
      })
      expect(api.createRecordDraft).toHaveBeenLastCalledWith({
        record_id: 'rec_001',
        base_revision_id: 'rrv_002',
        payload: expect.objectContaining({ title: 'merged' }),
      })
    })
  })

  it('adds an uploaded attachment to both the payload and an open conflict without dismissing it', async () => {
    api.getRecord.mockResolvedValue(recordDetailFixture())
    api.patchRecordDraft.mockRejectedValueOnce(new ApiError(409, 'draft changed', {
      code: 'draft_conflict',
      recovery: { server_draft: draftFixture({ etag: 'etag-other' }), local_payload: emptyRecordDraftPayload('usr_1') },
    }))
    api.listRecordDrafts.mockResolvedValue({ items: [draftFixture({ record_id: 'rec_001', base_revision_id: 'rrv_001' })] })
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({ mode: 'edit', recordId: 'rec_001', userId: 'usr_1', store }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    act(() => result.current.commands.patchPayload({ title: 'mine' }))
    await act(async () => {
      await result.current.commands.saveDraft()
    })
    expect(result.current.state.status).toBe('conflict')

    act(() => result.current.commands.addAttachment('att_new'))
    act(() => result.current.commands.addAttachment('att_new'))

    expect(result.current.state.status).toBe('conflict')
    expect(result.current.state.payload.attachment_ids).toEqual(['att_new'])
    expect(result.current.state.conflictPayload?.attachment_ids).toEqual(['att_new'])
  })

  it('refuses to hand out the draft for uploads while a conflict is open', async () => {
    api.getRecord.mockResolvedValue(recordDetailFixture())
    api.listRecordDrafts.mockResolvedValue({ items: [draftFixture({ record_id: 'rec_001', base_revision_id: 'rrv_001' })] })
    api.patchRecordDraft.mockRejectedValueOnce(new ApiError(409, 'draft changed', {
      code: 'draft_conflict',
      recovery: { server_draft: draftFixture({ etag: 'etag-other' }), local_payload: emptyRecordDraftPayload('usr_1') },
    }))
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({ mode: 'edit', recordId: 'rec_001', userId: 'usr_1', store }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    await expect(result.current.commands.ensureDraft()).resolves.toEqual(expect.objectContaining({ draft_id: 'dft_001' }))
    act(() => result.current.commands.patchPayload({ title: 'mine' }))
    await act(async () => {
      await result.current.commands.saveDraft()
    })
    expect(result.current.state.status).toBe('conflict')
    // 已有服务端草稿也不能交出：上传会绕过解决器，被确认的内容可能不引用它。
    await expect(result.current.commands.ensureDraft()).resolves.toBeUndefined()
  })

  it('refuses to hand out the draft for uploads while a publish is consuming it', async () => {
    api.getRecord.mockResolvedValue(recordDetailFixture())
    api.createRecordDraft.mockResolvedValue(draftFixture({ record_id: 'rec_001', base_revision_id: 'rrv_001' }))
    let finishPublish: (value: unknown) => void = () => undefined
    api.createRecordRevision.mockReturnValueOnce(new Promise((resolve) => { finishPublish = resolve }))
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({ mode: 'edit', recordId: 'rec_001', userId: 'usr_1', store }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    act(() => result.current.commands.patchPayload({ title: 'mine' }))
    let publishing: Promise<boolean> = Promise.resolve(false)
    await act(async () => {
      publishing = result.current.commands.publish()
      await waitFor(() => expect(api.createRecordRevision).toHaveBeenCalled())
    })
    expect(result.current.commands.isPublishing()).toBe(true)
    await expect(result.current.commands.ensureDraft()).resolves.toBeUndefined()
    await act(async () => {
      finishPublish({ record_id: 'rec_001' })
      await publishing
    })
    expect(result.current.commands.isPublishing()).toBe(false)
  })

  it('lets go of the consumed draft as soon as publish succeeds even if the refresh read fails', async () => {
    api.getRecord.mockResolvedValueOnce(recordDetailFixture()).mockRejectedValue(new ApiError(500, 'refresh failed'))
    api.createRecordDraft.mockResolvedValue(draftFixture({ record_id: 'rec_001', base_revision_id: 'rrv_001' }))
    api.createRecordRevision.mockResolvedValueOnce({ record_id: 'rec_001' })
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({ mode: 'edit', recordId: 'rec_001', userId: 'usr_1', store }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    act(() => result.current.commands.patchPayload({ title: 'mine' }))
    await act(async () => {
      // 修订已写入：随后的读取失败不影响“已发布”的结论，调用方据此放下已发布的证据。
      await expect(result.current.commands.publish()).resolves.toBe(true)
    })
    // 服务端已在发布事务中删除草稿：读取失败也不能再把它交给上传入口。
    expect(result.current.state.draft).toBeNull()
    api.createRecordDraft.mockClear()
    api.createRecordDraft.mockResolvedValueOnce(draftFixture({ draft_id: 'dft_next', record_id: 'rec_001', base_revision_id: 'rrv_001' }))
    await expect(result.current.commands.ensureDraft()).resolves.toEqual(expect.objectContaining({ draft_id: 'dft_next' }))
    expect(api.createRecordDraft).toHaveBeenCalledTimes(1)
  })

  it('explains a publish refused while draft attachments are still being checked', async () => {
    api.getRecord.mockResolvedValue(recordDetailFixture())
    api.createRecordDraft.mockResolvedValue(draftFixture({ record_id: 'rec_001', base_revision_id: 'rrv_001' }))
    api.createRecordRevision.mockRejectedValueOnce(new ApiError(409, 'draft attachments are still processing', { code: 'draft_attachments_busy' }))
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({ mode: 'edit', recordId: 'rec_001', userId: 'usr_1', store }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    act(() => result.current.commands.patchPayload({ title: 'mine' }))
    await act(async () => {
      await result.current.commands.publish()
    })
    expect(result.current.state.status).toBe('ready')
    expect(result.current.state.message).toBe('附件仍在安全检查，请稍后再发布')
  })

  it('loads the advanced server revision before opening the conflict resolver', async () => {
    const first = recordDetailFixture()
    const second = recordDetailFixture({
      current_revision_id: 'rrv_002',
      lock_version: 8,
      current: recordRevisionFixture({ revision_id: 'rrv_002', title: 'server advanced', body_markdown: 'theirs' }),
    })
    api.getRecord.mockResolvedValueOnce(first).mockResolvedValueOnce(second)
    api.createRecordDraft.mockResolvedValue(draftFixture({
      record_id: 'rec_001',
      base_revision_id: 'rrv_001',
    }))
    api.createRecordRevision.mockRejectedValue(new ApiError(409, 'revision advanced', {
      recovery: {
        server_revision_id: 'rrv_002',
        server_lock_version: 8,
        server_authorization_epoch: 5,
      },
    }))
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({
      mode: 'edit',
      recordId: 'rec_001',
      userId: 'usr_1',
      store,
    }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    await act(async () => {
      await result.current.commands.publish()
    })
    expect(result.current.state.status).toBe('conflict')
    expect(result.current.state.record?.current.revision_id).toBe('rrv_002')
    expect(result.current.state.record?.lock_version).toBe(8)
    expect(result.current.state.conflictPayload).not.toBeNull()
  })

  it('clears the unsynced buffer when the record is revoked', async () => {
    api.getRecord.mockRejectedValue(new ApiError(403, 'forbidden'))
    const store = memoryDraftBufferStore()
    await seedUnsyncedDraft(store, {
      key: draftBufferKey('usr_1', 'rec_001'),
      userId: 'usr_1',
      recordId: 'rec_001',
      payload: { ...emptyRecordDraftPayload('usr_1'), body_markdown: 'secret' },
      updatedAt: Date.now(),
    })
    const { result } = renderHook(() => useRecordDraft({
      mode: 'read',
      recordId: 'rec_001',
      userId: 'usr_1',
      store,
    }))
    await waitFor(() => expect(result.current.state.status).toBe('revoked'))
    await expect(readUnsyncedDraft(store, draftBufferKey('usr_1', 'rec_001'))).resolves.toBeUndefined()
  })

  it('does not restore a late buffer after authorization is revoked', async () => {
    api.getRecord.mockRejectedValue(new ApiError(403, 'forbidden'))
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({
      mode: 'read',
      recordId: 'rec_001',
      userId: 'usr_1',
      store,
    }))
    await waitFor(() => expect(result.current.state.status).toBe('revoked'))
    await seedUnsyncedDraft(store, {
      key: draftBufferKey('usr_1', 'rec_001'),
      userId: 'usr_1',
      recordId: 'rec_001',
      payload: { ...emptyRecordDraftPayload('usr_1'), title: 'resurrected', body_markdown: 'secret' },
      updatedAt: Date.now(),
    })
    await act(async () => {
      window.dispatchEvent(new Event('pageshow'))
    })
    expect(result.current.state.status).toBe('revoked')
    expect(result.current.state.payload.body_markdown).toBe('')
    expect(result.current.state.payload.title).toBe('')
  })

  it('clears the protected shell while buffer deletion is still pending and does not resurrect it on unmount', async () => {
    api.getRecord
      .mockResolvedValueOnce(recordDetailFixture())
      .mockRejectedValueOnce(new ApiError(404, 'gone'))
    const inner = memoryDraftBufferStore()
    const key = draftBufferKey('usr_1', 'rec_001')
    await seedUnsyncedDraft(inner, {
      key,
      userId: 'usr_1',
      recordId: 'rec_001',
      payload: { ...emptyRecordDraftPayload('usr_1'), body_markdown: 'stored secret', attachment_ids: ['att_stored'] },
      updatedAt: Date.now(),
    })
    let releaseDelete: () => void = () => undefined
    const deleteGate = new Promise<void>((resolve) => {
      releaseDelete = resolve
    })
    let markDeleteStarted: () => void = () => undefined
    const deleteStarted = new Promise<void>((resolve) => {
      markDeleteStarted = resolve
    })
    const writes: string[] = []
    const store = {
      ...inner,
      get: (lookup: string) => inner.get(lookup),
      list: () => inner.list(),
      async set(value: Parameters<typeof inner.set>[0], scope: Parameters<typeof inner.set>[1]) {
        writes.push(value.payload.body_markdown)
        await inner.set(value, scope)
      },
      async delete(lookup: string) {
        markDeleteStarted()
        await deleteGate
        await inner.delete(lookup)
      },
    }
    const { result, unmount } = renderHook(() => useRecordDraft({
      mode: 'edit',
      recordId: 'rec_001',
      userId: 'usr_1',
      store,
    }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    act(() => {
      result.current.commands.patchPayload({
        body_markdown: 'typed secret',
        attachment_ids: ['att_typed'],
      })
    })
    writes.length = 0
    await act(async () => {
      document.dispatchEvent(new Event('visibilitychange'))
      await deleteStarted
    })

    expect(result.current.state.status).toBe('revoked')
    expect(result.current.state.payload.body_markdown).toBe('')
    expect(result.current.state.payload.attachment_ids).toEqual([])
    expect(result.current.state.record).toBeNull()
    expect(result.current.state.draft).toBeNull()
    expect(result.current.state.revision).toBeNull()
    await expect(readUnsyncedDraft(inner, key)).resolves.toMatchObject({
      payload: { body_markdown: 'stored secret', attachment_ids: ['att_stored'] },
    })

    unmount()
    expect(writes).not.toContain('typed secret')
    await expect(readUnsyncedDraft(inner, key)).resolves.toMatchObject({
      payload: { body_markdown: 'stored secret' },
    })

    releaseDelete()
    await act(async () => {
      await deleteGate
    })
    await expect(readUnsyncedDraft(inner, key)).resolves.toBeUndefined()
    expect(writes).not.toContain('typed secret')
  })

  it('keeps the shell revoked when buffer deletion is rejected and does not write it back on unmount', async () => {
    api.getRecord
      .mockResolvedValueOnce(recordDetailFixture())
      .mockRejectedValueOnce(new ApiError(403, 'forbidden'))
    const inner = memoryDraftBufferStore()
    const key = draftBufferKey('usr_1', 'rec_001')
    await seedUnsyncedDraft(inner, {
      key,
      userId: 'usr_1',
      recordId: 'rec_001',
      payload: { ...emptyRecordDraftPayload('usr_1'), body_markdown: 'stored secret', attachment_ids: ['att_stored'] },
      updatedAt: Date.now(),
    })
    let rejectDelete: (error: Error) => void = () => undefined
    const deleteGate = new Promise<void>((_resolve, reject) => {
      rejectDelete = reject
    })
    let markDeleteStarted: () => void = () => undefined
    const deleteStarted = new Promise<void>((resolve) => {
      markDeleteStarted = resolve
    })
    const writes: string[] = []
    const store = {
      ...inner,
      get: (lookup: string) => inner.get(lookup),
      list: () => inner.list(),
      async set(value: Parameters<typeof inner.set>[0], scope: Parameters<typeof inner.set>[1]) {
        writes.push(value.payload.body_markdown)
        await inner.set(value, scope)
      },
      async delete(lookup: string) {
        markDeleteStarted()
        await deleteGate
        await inner.delete(lookup)
      },
    }
    const { result, unmount } = renderHook(() => useRecordDraft({
      mode: 'edit',
      recordId: 'rec_001',
      userId: 'usr_1',
      store,
    }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    act(() => {
      result.current.commands.patchPayload({
        body_markdown: 'typed secret',
        attachment_ids: ['att_typed'],
      })
    })
    writes.length = 0
    await act(async () => {
      document.dispatchEvent(new Event('visibilitychange'))
      await deleteStarted
    })

    expect(result.current.state.status).toBe('revoked')
    expect(result.current.state.payload.body_markdown).toBe('')
    expect(result.current.state.payload.attachment_ids).toEqual([])
    expect(result.current.state.record).toBeNull()

    unmount()
    expect(writes).not.toContain('typed secret')
    rejectDelete(new Error('indexeddb blocked'))
    await act(async () => {
      await Promise.resolve()
    })
    await expect(readUnsyncedDraft(inner, key)).resolves.toMatchObject({
      payload: { body_markdown: 'stored secret', attachment_ids: ['att_stored'] },
    })
    expect(writes).not.toContain('typed secret')
  })

  it('does not let a late buffer read restore a record after authorization is revoked', async () => {
    const inner = memoryDraftBufferStore()
    const key = draftBufferKey('usr_1', 'rec_001')
    await seedUnsyncedDraft(inner, {
      key,
      userId: 'usr_1',
      recordId: 'rec_001',
      payload: { ...emptyRecordDraftPayload('usr_1'), title: 'late secret', body_markdown: 'late secret' },
      updatedAt: Date.now(),
    })
    let releaseRead: () => void = () => undefined
    const readGate = new Promise<void>((resolve) => {
      releaseRead = resolve
    })
    let reads = 0
    const store = {
      ...inner,
      async readUnexpired(lookup: string, now: number) {
        reads += 1
        await readGate
        return inner.readUnexpired(lookup, now)
      },
      delete: (lookup: string) => inner.delete(lookup),
      list: () => inner.list(),
    }
    api.getRecord
      .mockResolvedValueOnce(recordDetailFixture())
      .mockRejectedValueOnce(new ApiError(404, 'gone'))
    const { result } = renderHook(() => useRecordDraft({
      mode: 'edit',
      recordId: 'rec_001',
      userId: 'usr_1',
      store,
    }))
    await waitFor(() => expect(reads).toBe(1))
    await act(async () => {
      document.dispatchEvent(new Event('visibilitychange'))
    })
    await waitFor(() => expect(result.current.state.status).toBe('revoked'))
    expect(result.current.state.payload.body_markdown).toBe('')
    expect(result.current.state.record).toBeNull()

    releaseRead()
    await act(async () => {
      await readGate
      await Promise.resolve()
    })
    expect(result.current.state.status).toBe('revoked')
    expect(result.current.state.payload.body_markdown).toBe('')
    expect(result.current.state.payload.title).toBe('')
    expect(result.current.state.record).toBeNull()
    expect(result.current.state.draft).toBeNull()
  })

  it('still applies a publication refresh while authorization holds', async () => {
    api.getRecord
      .mockResolvedValueOnce(recordDetailFixture())
      .mockResolvedValueOnce(publishedRevision())
    api.createRecordDraft.mockResolvedValue(draftFixture({ record_id: 'rec_001', base_revision_id: 'rrv_001' }))
    api.createRecordRevision.mockResolvedValue({ record_id: 'rec_001' })
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({ mode: 'edit', recordId: 'rec_001', userId: 'usr_1', store }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    await act(async () => {
      await expect(result.current.commands.publish()).resolves.toBe(true)
    })
    expect(result.current.state.status).toBe('ready')
    expect(result.current.state.record?.current_revision_id).toBe('rrv_published')
    expect(result.current.state.revision?.revision_id).toBe('rrv_published')
    expect(result.current.state.payload.body_markdown).toBe('published secret')
    expect(result.current.state.payload.attachment_ids).toEqual(['att_published'])
    expect(result.current.state.draft).toBeNull()
  })

  it('does not apply a publication refresh that settles after authorization is revoked', async () => {
    const held = holdDeletes()
    const { publishing, result } = await revokeDuringPublicationRefresh(held)
    expect(result.current.state.payload.body_markdown).toBe('')
    expect(result.current.state.payload.attachment_ids).toEqual([])

    await act(async () => {
      held.resolveRefresh(publishedRevision())
      await Promise.resolve()
    })
    expect(result.current.state.status).toBe('revoked')
    expect(result.current.state.message).toBe('gone')
    expect(result.current.state.record).toBeNull()
    expect(result.current.state.revision).toBeNull()
    expect(result.current.state.payload.body_markdown).toBe('')
    expect(result.current.state.payload.attachment_ids).toEqual([])
    expect(JSON.stringify(result.current.state)).not.toContain('published secret')
    expect(JSON.stringify(result.current.state)).not.toContain('att_published')

    let published = false
    await act(async () => {
      held.releaseDelete()
      published = await publishing
    })
    expect(published).toBe(true)
    expect(result.current.state.status).toBe('revoked')
    expect(result.current.state.record).toBeNull()
    expect(result.current.state.revision).toBeNull()
    expect(result.current.state.payload.body_markdown).toBe('')
    expect(result.current.state.payload.attachment_ids).toEqual([])
    expect(JSON.stringify(result.current.state)).not.toContain('published secret')
  })

  it('does not reopen a revoked workspace when publication cleanup fails after the late refresh', async () => {
    const held = holdDeletes()
    const { publishing, result } = await revokeDuringPublicationRefresh(held)

    await act(async () => {
      held.resolveRefresh(publishedRevision())
      await Promise.resolve()
    })
    expect(result.current.state.status).toBe('revoked')
    expect(result.current.state.payload.body_markdown).toBe('')
    expect(result.current.state.record).toBeNull()

    let published = false
    await act(async () => {
      held.rejectDelete(new Error('indexeddb blocked'))
      published = await publishing
    })
    expect(published).toBe(true)
    expect(result.current.state.status).toBe('revoked')
    expect(result.current.state.message).toBe('gone')
    expect(result.current.state.record).toBeNull()
    expect(result.current.state.revision).toBeNull()
    expect(result.current.state.draft).toBeNull()
    expect(result.current.state.payload.body_markdown).toBe('')
    expect(result.current.state.payload.attachment_ids).toEqual([])
    expect(JSON.stringify(result.current.state)).not.toContain('published secret')
    expect(JSON.stringify(result.current.state)).not.toContain('indexeddb blocked')
  })

  it('revokes when the tab becomes visible and the record is no longer authorized', async () => {
    api.getRecord
      .mockResolvedValueOnce(recordDetailFixture())
      .mockRejectedValueOnce(new ApiError(404, 'gone'))
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({
      mode: 'read',
      recordId: 'rec_001',
      userId: 'usr_1',
      store,
    }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    await act(async () => {
      document.dispatchEvent(new Event('visibilitychange'))
    })
    await waitFor(() => expect(result.current.state.status).toBe('revoked'))
    expect(result.current.state.payload.body_markdown).toBe('')
  })

  it('clears an edited body, its attachments, and the local buffer when a visible edit is revoked', async () => {
    api.getRecord
      .mockResolvedValueOnce(recordDetailFixture())
      .mockRejectedValueOnce(new ApiError(404, 'gone'))
    const store = memoryDraftBufferStore()
    const { result, unmount } = renderHook(() => useRecordDraft({
      mode: 'edit',
      recordId: 'rec_001',
      userId: 'usr_1',
      store,
    }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    act(() => {
      result.current.commands.patchPayload({
        body_markdown: 'secret body',
        attachment_ids: ['att_secret'],
      })
    })
    await seedUnsyncedDraft(store, {
      key: draftBufferKey('usr_1', 'rec_001'),
      userId: 'usr_1',
      recordId: 'rec_001',
      payload: {
        ...result.current.state.payload,
        body_markdown: 'secret body',
        attachment_ids: ['att_secret'],
      },
      updatedAt: Date.now(),
    })

    await act(async () => {
      document.dispatchEvent(new Event('visibilitychange'))
    })
    await waitFor(() => expect(result.current.state.status).toBe('revoked'))
    expect(result.current.state.payload.body_markdown).toBe('')
    expect(result.current.state.payload.attachment_ids).toEqual([])
    await expect(readUnsyncedDraft(store, draftBufferKey('usr_1', 'rec_001'))).resolves.toBeUndefined()
    unmount()
    await expect(readUnsyncedDraft(store, draftBufferKey('usr_1', 'rec_001'))).resolves.toBeUndefined()
  })

  it('revokes on a persisted pageshow when the record is no longer authorized', async () => {
    api.getRecord
      .mockResolvedValueOnce(recordDetailFixture())
      .mockRejectedValueOnce(new ApiError(410, 'gone'))
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({
      mode: 'read',
      recordId: 'rec_001',
      userId: 'usr_1',
      store,
    }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    const event = new Event('pageshow')
    Object.defineProperty(event, 'persisted', { value: true })
    await act(async () => {
      window.dispatchEvent(event)
    })
    await waitFor(() => expect(result.current.state.status).toBe('revoked'))
    expect(result.current.state.payload.body_markdown).toBe('')
  })

  it('revokes when the network comes back and the record is no longer authorized', async () => {
    api.getRecord
      .mockResolvedValueOnce(recordDetailFixture())
      .mockRejectedValueOnce(new ApiError(403, 'gone'))
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({
      mode: 'read',
      recordId: 'rec_001',
      userId: 'usr_1',
      store,
    }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    await act(async () => {
      window.dispatchEvent(new Event('online'))
    })
    await waitFor(() => expect(result.current.state.status).toBe('revoked'))
    expect(result.current.state.payload.body_markdown).toBe('')
  })

  it('lets the next record save again after a revoked one', async () => {
    api.getRecord
      .mockRejectedValueOnce(new ApiError(403, 'gone'))
      .mockResolvedValue(recordDetailFixture({ record_id: 'rec_002' }))
    const store = memoryDraftBufferStore()
    const { result, rerender } = renderHook((props: { recordId: string }) => useRecordDraft({
      mode: 'edit',
      recordId: props.recordId,
      userId: 'usr_1',
      store,
    }), { initialProps: { recordId: 'rec_001' } })
    await waitFor(() => expect(result.current.state.status).toBe('revoked'))

    rerender({ recordId: 'rec_002' })
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    act(() => {
      result.current.commands.patchPayload({ title: 'next record' })
    })
    await act(async () => {
      await result.current.commands.saveDraft()
    })
    expect(api.createRecordDraft).toHaveBeenCalled()
  })

  it('does not apply an unsynced buffer on a read workspace', async () => {
    api.getRecord.mockResolvedValue(recordDetailFixture())
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({
      mode: 'read',
      recordId: 'rec_001',
      userId: 'usr_1',
      store,
    }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    await seedUnsyncedDraft(store, {
      key: draftBufferKey('usr_1', 'rec_001'),
      userId: 'usr_1',
      recordId: 'rec_001',
      payload: { ...emptyRecordDraftPayload('usr_1'), title: 'from pageshow' },
      updatedAt: Date.now(),
    })
    await act(async () => {
      window.dispatchEvent(new Event('pageshow'))
    })
    expect(result.current.state.payload.title).toBe('Database outage')
    expect(result.current.state.dirty).toBe(false)
  })

  it('applies the unsynced buffer on pageshow when the editor is not dirty', async () => {
    api.getRecord.mockResolvedValue(recordDetailFixture())
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({
      mode: 'edit',
      recordId: 'rec_001',
      userId: 'usr_1',
      store,
    }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    await seedUnsyncedDraft(store, {
      key: draftBufferKey('usr_1', 'rec_001'),
      userId: 'usr_1',
      recordId: 'rec_001',
      payload: { ...emptyRecordDraftPayload('usr_1'), title: 'from pageshow' },
      updatedAt: Date.now(),
    })
    await act(async () => {
      window.dispatchEvent(new Event('pageshow'))
    })
    await waitFor(() => expect(result.current.state.payload.title).toBe('from pageshow'))
    expect(result.current.state.dirty).toBe(true)
  })


  it('keeps an unscoped new buffer when opening a canonical subject prefill', async () => {
    const store = memoryDraftBufferStore()
    const seedB = [{
      registry_version: 1 as const,
      kind: 'vps' as const,
      role: 'affected' as const,
      source_id: 'vps_001',
      primary: true,
    }]
    await seedUnsyncedDraft(store, {
      key: draftBufferKey('usr_1'),
      userId: 'usr_1',
      payload: {
        ...emptyRecordDraftPayload('usr_1'),
        title: 'draft A',
        subjects: [{
          registry_version: 1,
          kind: 'vps',
          role: 'affected',
          source_id: 'vps_other',
          primary: true,
        }],
      },
      updatedAt: Date.now(),
    })
    const { result } = renderHook(() => useRecordDraft({
      mode: 'new',
      userId: 'usr_1',
      store,
      seedSubjects: seedB,
    }))
    await waitFor(() => expect(result.current.state.payload.subjects[0]?.source_id).toBe('vps_001'))
    expect(result.current.state.payload.title).not.toBe('draft A')
    await expect(readUnsyncedDraft(store, draftBufferKey('usr_1'))).resolves.toMatchObject({
      payload: { title: 'draft A' },
    })
  })

  it('still restores the unscoped new buffer without a subject prefill', async () => {
    const store = memoryDraftBufferStore()
    await seedUnsyncedDraft(store, {
      key: draftBufferKey('usr_1'),
      userId: 'usr_1',
      payload: { ...emptyRecordDraftPayload('usr_1'), title: 'draft A' },
      updatedAt: Date.now(),
    })
    const { result } = renderHook(() => useRecordDraft({
      mode: 'new',
      userId: 'usr_1',
      store,
    }))
    await waitFor(() => expect(result.current.state.payload.title).toBe('draft A'))
  })

  it('does not let a late scoped buffer replace edits on a seeded new record', async () => {
    const inner = memoryDraftBufferStore()
    const seedB = [{
      registry_version: 1 as const,
      kind: 'vps' as const,
      role: 'affected' as const,
      source_id: 'vps_001',
      primary: true,
    }]
    await seedUnsyncedDraft(inner, {
      key: draftBufferKey('usr_1', draftBufferRecordId(undefined, seedB)),
      userId: 'usr_1',
      payload: { ...emptyRecordDraftPayload('usr_1'), title: 'old scoped', subjects: seedB },
      updatedAt: Date.now(),
    })
    let release: (() => void) | undefined
    const gate = new Promise<void>((resolve) => {
      release = resolve
    })
    const store = {
      ...inner,
      async get(key: string) {
        await gate
        return inner.get(key)
      },
      delete: (key: string) => inner.delete(key),
      list: () => inner.list(),
    }
    const { result } = renderHook(() => useRecordDraft({
      mode: 'new',
      userId: 'usr_1',
      store,
      seedSubjects: seedB,
    }))
    await act(async () => {})
    act(() => result.current.commands.patchPayload({ title: 'typed B' }))
    await act(async () => {
      release?.()
      await Promise.resolve()
      await Promise.resolve()
    })
    expect(result.current.state.payload.title).toBe('typed B')
    expect(result.current.state.payload.subjects[0]?.source_id).toBe('vps_001')
  })

  it('publishes a seeded record without deleting the unscoped new buffer', async () => {
    const store = memoryDraftBufferStore()
    const seedB = [{
      registry_version: 1 as const,
      kind: 'vps' as const,
      role: 'affected' as const,
      source_id: 'vps_001',
      primary: true,
    }]
    await seedUnsyncedDraft(store, {
      key: draftBufferKey('usr_1'),
      userId: 'usr_1',
      payload: { ...emptyRecordDraftPayload('usr_1'), title: 'draft A' },
      updatedAt: Date.now(),
    })
    api.createRecordDraft.mockResolvedValue(draftFixture())
    api.createRecord.mockResolvedValue({ record_id: ORDINARY_RECORD_ID })
    const { result } = renderHook(() => useRecordDraft({
      mode: 'new',
      userId: 'usr_1',
      store,
      seedSubjects: seedB,
    }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    act(() => result.current.commands.patchPayload({ title: 'canonical B' }))
    await act(async () => {
      await result.current.commands.publish()
    })
    expect(result.current.state.publishedRecordId).toBe(ORDINARY_RECORD_ID)
    await expect(readUnsyncedDraft(store, draftBufferKey('usr_1'))).resolves.toMatchObject({
      payload: { title: 'draft A' },
    })
    await expect(readUnsyncedDraft(store, draftBufferKey('usr_1', draftBufferRecordId(undefined, seedB)))).resolves.toBeUndefined()
  })

  it('hands off a dirty seeded new draft when the canonical subject changes', async () => {
    const store = memoryDraftBufferStore()
    const seedA = [{
      registry_version: 1 as const,
      kind: 'vps' as const,
      role: 'affected' as const,
      source_id: 'vps_001',
      primary: true,
    }]
    const seedB = [{
      registry_version: 1 as const,
      kind: 'vps' as const,
      role: 'affected' as const,
      source_id: 'vps_002',
      primary: true,
    }]
    const first = renderHook(() => useRecordDraft({
      mode: 'new',
      userId: 'usr_1',
      store,
      seedSubjects: seedA,
    }))
    await waitFor(() => expect(first.result.current.state.status).toBe('ready'))
    act(() => first.result.current.commands.patchPayload({ title: 'draft A' }))
    first.unmount()
    const second = renderHook(() => useRecordDraft({
      mode: 'new',
      userId: 'usr_1',
      store,
      seedSubjects: seedB,
    }))
    await waitFor(() => expect(second.result.current.state.payload.subjects[0]?.source_id).toBe('vps_002'))
    expect(second.result.current.state.payload.title).toBe('')
    await waitFor(async () => {
      await expect(readUnsyncedDraft(store, draftBufferKey('usr_1', draftBufferRecordId(undefined, seedA)))).resolves.toMatchObject({
        payload: { title: 'draft A' },
      })
    })
    await expect(readUnsyncedDraft(store, draftBufferKey('usr_1', draftBufferRecordId(undefined, seedB)))).resolves.toBeUndefined()
  })


  it('restores a scoped new buffer after unmount following a failed save', async () => {
    const store = memoryDraftBufferStore()
    const seed = [{
      registry_version: 1 as const,
      kind: 'vps' as const,
      role: 'affected' as const,
      source_id: 'vps_001',
      primary: true,
    }]
    api.createRecordDraft.mockRejectedValue(new Error('draft unavailable'))
    const { result, unmount } = renderHook(() => useRecordDraft({
      mode: 'new',
      userId: 'usr_1',
      store,
      seedSubjects: seed,
    }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    act(() => result.current.commands.patchPayload({ title: 'keep me' }))
    await act(async () => {
      await result.current.commands.saveDraft()
    })
    unmount()
    const again = renderHook(() => useRecordDraft({
      mode: 'new',
      userId: 'usr_1',
      store,
      seedSubjects: seed,
    }))
    await waitFor(() => expect(again.result.current.state.payload.title).toBe('keep me'))
  })

  it('applies the next record buffer when editing another record', async () => {
    const store = memoryDraftBufferStore()
    api.getRecord.mockImplementation(async (recordId: string) => recordDetailFixture({
      record_id: recordId,
      current: recordRevisionFixture({
        record_id: recordId,
        title: `server ${recordId}`,
      }),
    }))
    await seedUnsyncedDraft(store, {
      key: draftBufferKey('usr_1', 'rec_002'),
      userId: 'usr_1',
      recordId: 'rec_002',
      payload: { ...emptyRecordDraftPayload('usr_1'), title: 'buffered 002' },
      updatedAt: Date.now(),
    })
    const { result, rerender } = renderHook(
      ({ recordId }) => useRecordDraft({ mode: 'edit', recordId, userId: 'usr_1', store }),
      { initialProps: { recordId: 'rec_001' } },
    )
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    act(() => result.current.commands.patchPayload({ title: 'local 001' }))
    rerender({ recordId: 'rec_002' })
    await waitFor(() => expect(result.current.state.payload.title).toBe('buffered 002'))
  })


  it('restores a historical revision as a new formal save', async () => {
    api.getRecord.mockResolvedValue(recordDetailFixture({
      current: recordRevisionFixture({ revision_id: 'rrv_002' }),
      current_revision_id: 'rrv_002',
    }))
    api.getRecordRevision.mockResolvedValue(recordDetailFixture().current)
    api.restoreRecordRevision.mockResolvedValue(recordDetailFixture({
      current: recordDetailFixture().current,
    }))
    const store = memoryDraftBufferStore()
    const { result } = renderHook(() => useRecordDraft({
      mode: 'revision',
      recordId: 'rec_001',
      revisionId: 'rrv_001',
      userId: 'usr_1',
      store,
    }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    await act(async () => {
      await result.current.commands.restore('restore known good')
    })
    expect(api.restoreRecordRevision).toHaveBeenCalledWith(
      'rec_001',
      'rrv_001',
      { save_reason: 'restore known good' },
      expect.any(String),
    )
    const firstKey = api.restoreRecordRevision.mock.calls[0]?.[3]
    await act(async () => {
      await result.current.commands.restore('restore known good')
    })
    expect(api.restoreRecordRevision.mock.calls[1]?.[3]).toBe(firstKey)
    expect(result.current.state.restoredToRecordId).toBe('rec_001')
    expect(result.current.state.record?.current.revision_id).toBe('rrv_002')
  })
  it('does not carry a prior user body into a newly authorized workspace', async () => {
    const store = memoryDraftBufferStore()
    const { result, rerender, unmount } = renderHook(({ userId }) => useRecordDraft({
      mode: 'new', userId, store,
    }), { initialProps: { userId: 'usr_1' } })
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    act(() => result.current.commands.patchPayload({ title: 'first user private body' }))
    rerender({ userId: 'usr_2' })
    await act(async () => {})
    expect(result.current.state.payload.title).toBe('')
    expect(result.current.state.payload.owner_id).toBe('usr_2')
    expect(result.current.state.dirty).toBe(false)
    unmount()
    await expect(store.get(draftBufferKey('usr_2'))).resolves.toBeUndefined()
    expect((await store.get(draftBufferKey('usr_1')))?.payload.title).toBe('first user private body')
  })

  it('rejects a failed save arriving after durable cleanup and never writes it back on unmount', async () => {
    api.getRecord.mockResolvedValue(recordDetailFixture())
    let rejectSave: (error: Error) => void = () => undefined
    api.createRecordDraft.mockReturnValue(new Promise((_resolve, reject) => { rejectSave = reject }))
    const store = memoryDraftBufferStore()
    const { result, unmount } = renderHook(() => useRecordDraft({ mode: 'edit', recordId: 'rec_001', userId: 'usr_1', store }))
    await waitFor(() => expect(result.current.state.status).toBe('ready'))
    act(() => result.current.commands.patchPayload({ body_markdown: 'late private body' }))
    let saving: Promise<void> = Promise.resolve()
    act(() => { saving = result.current.commands.saveDraft() })
    await waitFor(() => expect(api.createRecordDraft).toHaveBeenCalled())
    await store.applyCleanup('usr_1', 'browser_one', { version: 1, cursor: '1', operation_id: 'rpo_one', record_id: 'rec_001', cleanup_epoch: '1', scopes: ['markdown_draft_buffer', 'markdown_workspace'] })
    await act(async () => {
      rejectSave(new Error('lost response'))
      await saving
    })
    expect(result.current.state.status).toBe('revoked')
    expect(result.current.state.payload.body_markdown).toBe('')
    unmount()
    await expect(store.get(draftBufferKey('usr_1', 'rec_001'))).resolves.toBeUndefined()
  })
})

function publishedRevision() {
  return recordDetailFixture({
    current_revision_id: 'rrv_published',
    lock_version: 9,
    current: recordRevisionFixture({
      revision_id: 'rrv_published',
      title: 'published secret',
      body_markdown: 'published secret',
      attachment_ids: ['att_published'],
    }),
  })
}

function holdDeletes() {
  let releaseDelete: () => void = () => undefined
  let rejectDelete: (error: Error) => void = () => undefined
  const gate = new Promise<void>((resolve, reject) => {
    releaseDelete = resolve
    rejectDelete = reject
  })
  const inner = memoryDraftBufferStore()
  let markStarted: () => void = () => undefined
  const started = new Promise<void>((resolve) => {
    markStarted = resolve
  })
  let resolveRefresh: (value: ReturnType<typeof publishedRevision>) => void = () => undefined
  const refresh = new Promise<ReturnType<typeof publishedRevision>>((resolve) => {
    resolveRefresh = resolve
  })
  // 保存草稿会先删掉本地缓冲，发布后的刷新读取还没开始。只停住那次读取之后的删除。
  let gateDeletes = false
  const store = {
    ...inner,
    get: (lookup: string) => inner.get(lookup),
    list: () => inner.list(),
    async delete(lookup: string) {
      if (!gateDeletes) {
        await inner.delete(lookup)
        return
      }
      markStarted()
      await gate
      await inner.delete(lookup)
    },
  }
  return {
    store,
    started,
    refresh,
    holdFurtherDeletes: () => {
      gateDeletes = true
    },
    releaseDelete: () => releaseDelete(),
    rejectDelete: (error: Error) => rejectDelete(error),
    resolveRefresh: (value: ReturnType<typeof publishedRevision>) => resolveRefresh(value),
  }
}

async function revokeDuringPublicationRefresh(held: ReturnType<typeof holdDeletes>) {
  api.getRecord.mockResolvedValueOnce(recordDetailFixture())
  api.createRecordDraft.mockResolvedValue(draftFixture({ record_id: 'rec_001', base_revision_id: 'rrv_001' }))
  api.createRecordRevision.mockResolvedValue({ record_id: 'rec_001' })
  const { result } = renderHook(() => useRecordDraft({ mode: 'edit', recordId: 'rec_001', userId: 'usr_1', store: held.store }))
  await waitFor(() => expect(result.current.state.status).toBe('ready'))
  api.getRecord.mockImplementationOnce(() => {
    held.holdFurtherDeletes()
    return held.refresh
  })
  api.getRecord.mockRejectedValueOnce(new ApiError(404, 'gone'))
  act(() => {
    result.current.commands.patchPayload({
      body_markdown: 'typed secret',
      attachment_ids: ['att_typed'],
    })
  })
  let publishing: Promise<boolean> = Promise.resolve(false)
  // 发布停在未完成的刷新读取上。waitFor 会关掉 act 环境，不能和这次未完成的更新套在同一个 act 里。
  await act(async () => {
    publishing = result.current.commands.publish()
    for (let turn = 0; turn < 20 && api.getRecord.mock.calls.length < 2; turn += 1) {
      await Promise.resolve()
    }
  })
  await waitFor(() => expect(api.getRecord).toHaveBeenCalledTimes(2))
  await act(async () => {
    document.dispatchEvent(new Event('visibilitychange'))
    for (let turn = 0; turn < 20; turn += 1) {
      await Promise.resolve()
    }
  })
  await held.started
  await waitFor(() => expect(result.current.state.status).toBe('revoked'))
  return { publishing, result }
}

function pendingEvidence(captureIntentId: string, recordId = EVIDENCE_ALLOCATION.record_id): PublishEvidence {
  return {
    record_id: recordId,
    capture_intent_id: captureIntentId,
    valid_until: new Date(Date.now() + 10 * 60_000).toISOString(),
    ...(recordId === EVIDENCE_ALLOCATION.record_id ? { allocation: EVIDENCE_ALLOCATION } : {}),
  }
}

function draftFixture(overrides: Partial<RecordDraft> = {}): RecordDraft {
  return {
    draft_id: 'dft_001',
    payload: emptyRecordDraftPayload('usr_1'),
    version: 1,
    etag: 'etag-1',
    warning_at: '2026-08-18T00:00:00Z',
    created_at: '2026-08-18T00:00:00Z',
    updated_at: '2026-08-18T00:00:00Z',
    expires_at: '2026-08-19T00:00:00Z',
    ...overrides,
  }
}
