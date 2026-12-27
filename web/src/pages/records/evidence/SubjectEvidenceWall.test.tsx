import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { beforeEach, expect, it, vi } from 'vitest'
import type { EvidenceSnapshotRead, SubjectActivityItem } from '../../../lib/types'
import { broadcastRecordInvalidation } from '../../../lib/recordSecurity'
import { SubjectEvidenceWall } from './SubjectEvidenceWall'
import type * as DraftBufferModule from '../draftBuffer'

const api = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('../../../lib/auth-context', () => ({ useAuth: () => ({ user: { user_id: 'usr_wall' } }) }))
vi.mock('../../../lib/recordsApi', () => ({ getEvidenceSnapshot: api.get }))
vi.mock('../draftBuffer', async (importOriginal) => {
  const actual = await importOriginal<typeof DraftBufferModule>()
  return { ...actual, openIndexedDBDraftBuffer: () => actual.memoryDraftBufferStore() }
})

function activity(index: number): SubjectActivityItem {
  return {
    activity_id: `act_${index}`, event_kind: 'evidence_captured', event_at: '2026-08-10T08:00:00Z',
    recorded_at: '2026-08-10T08:00:01Z', source_kind: 'evidence_snapshot', backfilled: false,
    subjects: [], presentation: { version: 1, title: `private-${index}` }, evidence_snapshot_id: `evs_${index}`,
  }
}

function snapshot(id: string): EvidenceSnapshotRead {
  return {
    snapshot_id: id, record_id: 'rec_wall', kind: 'unknown', schema_version: 1,
    renderer_version: 'unknown', read_model: {}, title: '授权证据',
    actual_window: { start: '2026-08-10T08:00:00Z', end: '2026-08-10T09:00:00Z' },
    quality: { partial: false },
  } as unknown as EvidenceSnapshotRead
}

beforeEach(() => { api.get.mockReset() })

it('limits concurrent reads and never makes a failed snapshot selectable', async () => {
  const pending: Array<(value: EvidenceSnapshotRead) => void> = []
  api.get.mockImplementation(() => {
    const { promise, resolve } = (Promise as PromiseConstructor & { withResolvers: () => { promise: Promise<EvidenceSnapshotRead>; resolve: (value: EvidenceSnapshotRead) => void } }).withResolvers()
    pending.push(resolve)
    return promise
  })
  render(<MemoryRouter><SubjectEvidenceWall items={Array.from({ length: 7 }, (_, i) => activity(i))} canCompare linkState={null} /></MemoryRouter>)
  await waitFor(() => expect(api.get).toHaveBeenCalledTimes(4))
  expect(screen.queryByText('private-0')).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: '加入比较' })).not.toBeInTheDocument()
  await act(async () => pending[0]!(snapshot('evs_0')))
  await waitFor(() => expect(api.get).toHaveBeenCalledTimes(5))
  expect(screen.getByRole('button', { name: '加入比较' })).toBeInTheDocument()
})

it('removes a selected snapshot and its title when access is revoked', async () => {
  api.get.mockResolvedValue(snapshot('evs_0'))
  render(<MemoryRouter><SubjectEvidenceWall items={[activity(0)]} canCompare linkState={null} /></MemoryRouter>)
  fireEvent.click(await screen.findByRole('button', { name: '加入比较' }))
  expect(screen.getByRole('region', { name: '证据比较篮' })).toBeInTheDocument()
  act(() => broadcastRecordInvalidation('usr_wall', 'rec_wall'))
  expect(screen.queryByText('授权证据')).not.toBeInTheDocument()
  expect(screen.queryByRole('region', { name: '证据比较篮' })).not.toBeInTheDocument()
})
