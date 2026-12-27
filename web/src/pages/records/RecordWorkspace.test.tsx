import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter, Route, Routes, useLocation, useParams } from 'react-router-dom'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { RecordWorkspace } from './RecordWorkspace'
import { RecordDetailPage } from './RecordDetailPage'
import { RecordRevisionPage } from './RecordRevisionPage'
import { emptyRecordDraftPayload, recordAllocationFixture, recordDetailFixture, recordRevisionFixture } from './testFixtures'
import { applyRecordClientCleanup, type RecordCleanupAck } from '../../lib/recordClientCleanup'
import { ApiError } from '../../lib/apiRequest'
import { requestDigest } from '../../lib/recordAllocation'
import type { RecordAllocation } from '../../lib/types'
import { memoryDraftBufferStore, type DraftBufferStore } from './draftBuffer'
import { recordTrashInspectState } from './trash/recordTrashRoutes'

const authOwner = vi.hoisted(() => ({ userId: 'usr_1' }))

const api = vi.hoisted(() => ({
  getRecord: vi.fn(),
  getRecordRevision: vi.fn(),
  listRecordRevisions: vi.fn(),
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
  createAttachmentUpload: vi.fn(),
  uploadAttachmentContent: vi.fn(),
  completeAttachmentUpload: vi.fn(),
  getAttachmentMetadata: vi.fn(),
  getAttachmentContent: vi.fn(),
  captureEvidencePreview: vi.fn(),
  getEvidenceSnapshot: vi.fn(),
  previewRecordPermanentDeletion: vi.fn(),
  executeRecordPermanentDeletion: vi.fn(),
  getRecordDeletionOperation: vi.fn(),
}))

const collab = vi.hoisted(() => ({
  listRecordActions: vi.fn(),
  listRecordComments: vi.fn(),
  getRecordWatch: vi.fn(),
  createRecordAction: vi.fn(),
  updateRecordAction: vi.fn(),
  transitionRecordAction: vi.fn(),
  createRecordComment: vi.fn(),
  editRecordComment: vi.fn(),
  redactRecordComment: vi.fn(),
  setRecordWatch: vi.fn(),
}))

vi.mock('../../lib/auth-context', () => {
  const auth = {
    user: {
      user_id: 'usr_1',
      username: 'admin',
      role: 'admin',
      display_name: '管理员',
      runtime_capabilities: { records: true, comparison: true, portability: true },
      management_capabilities: { access: false },
    },
    loading: false,
    status: 'ready' as const,
    error: null,
    login: vi.fn(),
    logout: vi.fn(),
    refresh: vi.fn(),
    retry: vi.fn(),
  }
  return {
    useAuth: () => ({ ...auth, user: { ...auth.user, user_id: authOwner.userId } }),
  }
})

const vpsApi = vi.hoisted(() => ({
  listVPSAssets: vi.fn(),
  listVPSMonitoringInstances: vi.fn(),
  listMonitoringInstances: vi.fn(),
  listTargets: vi.fn(),
}))

// 可让发布在删除本地缓冲前停住：此时新修订已读回，待保存证据尚未放下。
const bufferGate = vi.hoisted(() => ({ hold: null as Promise<void> | null, previewReadHold: null as Promise<void> | null, discardHold: null as Promise<void> | null, bindHold: null as Promise<void> | null, bindReached: null as (() => void) | null, store: null as DraftBufferStore | null }))

vi.mock('./draftBuffer', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./draftBuffer')>()
  return {
    ...actual,
    openIndexedDBDraftBuffer: () => {
      const store = bufferGate.store ??= actual.memoryDraftBufferStore()
      return {
        ...store,
        get: async (key: string) => {
          if (key.endsWith(':evidence-reservation')) await bufferGate.previewReadHold
          return store.get(key)
        },
        bindEvidenceReservation: async (...args: Parameters<DraftBufferStore['bindEvidenceReservation']>) => {
          bufferGate.bindReached?.()
          await bufferGate.bindHold
          return store.bindEvidenceReservation(...args)
        },
        discardEvidenceReservation: async (key: string, allocationKey: string) => {
          await bufferGate.discardHold
          return store.discardEvidenceReservation(key, allocationKey)
        },
        delete: async (key: string) => {
          await bufferGate.hold
          return store.delete(key)
        },
      }
    },
  }
})

vi.mock('../../lib/recordsApi', () => api)
vi.mock('../../lib/api', async (importOriginal) => ({ ...await importOriginal<object>(), ...vpsApi }))
vi.mock('../../lib/recordCollaborationApi', () => collab)

function draftFixture() {
  return {
    draft_id: 'dft_001',
    payload: emptyRecordDraftPayload('usr_1'),
    version: 1,
    etag: 'etag-1',
    warning_at: '2026-08-18T00:00:00Z',
    created_at: '2026-08-18T00:00:00Z',
    updated_at: '2026-08-18T00:00:00Z',
    expires_at: '2026-08-19T00:00:00Z',
  }
}

type CapturePreviewInput = { record_id?: string; allocation?: RecordAllocation; kind: string; schema_version: number; source_type: string; source_id: string; requested_window: { start: string; end: string } }

const NEW_RECORD_ID = recordAllocationFixture('workspace').record_id
// 预览按请求回显来源与窗口，每次一个新的采集意图。
function mockCapturePreviews() {
  let intent = 0
  api.captureEvidencePreview.mockImplementation((input: CapturePreviewInput) => {
    intent += 1
    return Promise.resolve({
      record_id: input.record_id ?? 'rec_001', ...(input.allocation ? { allocation: input.allocation } : {}), snapshot_id: `evs_new_${intent}`, capture_intent_id: `eci_${intent}`,
      kind: input.kind, schema_version: input.schema_version,
      subject: { type: 'vps', id: 'vps_0123456789abcdef', display_name: 'VPS Alpha' },
      source: { type: input.source_type, id: input.source_id, display_name: '' },
      requested_window: input.requested_window, actual_window: input.requested_window,
      quality: { status: 'complete' }, quota: { status: 'allowed' }, estimated_canonical_bytes: 2048,
      valid_until: new Date(Date.now() + 15 * 60_000).toISOString(),
    })
  })
}

async function publishRecord() {
  fireEvent.click(await screen.findByRole('button', { name: '发布' }))
  fireEvent.click(screen.getByRole('button', { name: '确认发布' }))
}

async function restoreRevision() {
  fireEvent.click(await screen.findByRole('button', { name: '恢复为新修订' }))
  fireEvent.change(screen.getByLabelText('恢复原因'), { target: { value: '恢复历史内容' } })
  fireEvent.click(screen.getByRole('button', { name: '确认恢复' }))
}

async function openMaterials() {
  fireEvent.click(await screen.findByRole('button', { name: '更多编辑器操作' }))
  fireEvent.click(screen.getByRole('menuitem', { name: '管理材料与证据' }))
}

async function readyCaptureButton() {
  return waitFor(() => {
    const button = screen.getByRole('button', { name: '生成预览' })
    expect(button).toBeEnabled()
    expect(button).toHaveAttribute('aria-disabled', 'false')
    return button
  })
}

function WorkspaceByRecordId({ mode }: { mode: 'read' | 'edit' }) {
  const { recordId } = useParams()
  return mode === 'read' ? <RecordDetailPage /> : <RecordWorkspace mode={mode} {...(recordId ? { recordId } : {})} />
}

function LocationProbe({ testId }: { testId: string }) {
  const loc = useLocation()
  return (
    <pre data-testid={testId} data-state={JSON.stringify(loc.state)}>
      {loc.pathname}{loc.search}
    </pre>
  )
}

describe('RecordWorkspace', () => {
  beforeEach(() => {
    vi.resetAllMocks()
    authOwner.userId = 'usr_1'
    bufferGate.store = null
    bufferGate.hold = null
    bufferGate.previewReadHold = null
    bufferGate.discardHold = null
    bufferGate.bindHold = null
    bufferGate.bindReached = null
    api.createRecordAllocation.mockImplementation(async (input: { purpose: 'record_create' | 'evidence_preview'; request_digest: string }, key: string) =>
      recordAllocationFixture('workspace', { purpose: input.purpose, request_digest: input.request_digest, idempotency_key: key }))
    api.listRecordDrafts.mockResolvedValue({ items: [] })
    api.listRecordRevisions.mockResolvedValue({ items: [] })
    collab.listRecordActions.mockResolvedValue({ items: [] })
    collab.listRecordComments.mockResolvedValue({ comments: [] })
    collab.getRecordWatch.mockResolvedValue({
      record_id: 'rec_001',
      preference: 'default',
      version: 1,
      sources: { author: true, owner: false, participant: false, comment: false, mention: false, action: false },
    })
  })

  it('opens the server draft identified by the formal draft URL', async () => {
    api.getRecordDraft.mockResolvedValue({ ...draftFixture(), draft_id: 'rdf_url', payload: { ...emptyRecordDraftPayload('usr_1'), title: 'URL 草稿' } })
    render(<MemoryRouter initialEntries={['/records/new?draft=rdf_url']}><RecordWorkspace mode="new" /></MemoryRouter>)
    await waitFor(() => expect(api.getRecordDraft).toHaveBeenCalledWith('rdf_url'))
    expect(await screen.findByDisplayValue('URL 草稿')).toBeInTheDocument()
    expect(api.createRecordDraft).not.toHaveBeenCalled()
  })

  it('recovers a proven legacy evidence reservation and replays its exact pending publication', async () => {
    const store = memoryDraftBufferStore()
    bufferGate.store = store
    const scope = await store.captureScope('usr_1')
    const allocation = recordAllocationFixture('legacyreplay', { purpose: 'evidence_preview' })
    const request = { draft_id: 'rdf_b', draft_etag: 'etag-b', record_id: allocation.record_id, allocation, evidence_items: [{ capture_intent_id: 'eci_original' }] }
    const publication = { version: 1 as const, phase: 'bound' as const, idempotencyKey: 'original-publish', publicationDigest: await requestDigest(request), request }
    const old = { key: 'usr_1:new', userId: 'usr_1', draftId: 'rdf_b', etag: 'etag-b', payload: { ...emptyRecordDraftPayload('usr_1'), title: '未确认的 B' }, updatedAt: Date.now(), publication }
    const reservation = { key: 'usr_1:new:evidence-reservation', userId: 'usr_1', payload: emptyRecordDraftPayload('usr_1'), updatedAt: Date.now(), evidenceReservation: { allocationKey: allocation.idempotency_key, requestDigest: allocation.request_digest, allocation } }
    await store.set(old, scope)
    await store.set(reservation, scope)
    api.createRecord.mockRejectedValue(new TypeError('response lost'))
    render(<MemoryRouter initialEntries={['/records/new?draft=rdf_b']}><RecordWorkspace mode="new" /></MemoryRouter>)
    await waitFor(() => expect(api.createRecord).toHaveBeenCalledTimes(1))
    expect(api.createRecord).toHaveBeenCalledWith(request, 'original-publish')
    expect(api.createRecordAllocation).not.toHaveBeenCalled()
    expect(api.getRecordDraft).not.toHaveBeenCalled()
    expect(await store.get('usr_1:new:draft:rdf_b')).toEqual({ ...old, key: 'usr_1:new:draft:rdf_b' })
    expect(await store.get('usr_1:new:draft:rdf_b:evidence-reservation')).toEqual({ ...reservation, key: 'usr_1:new:draft:rdf_b:evidence-reservation' })
    expect(await store.get(old.key)).toBeUndefined()
    expect(await store.get(reservation.key)).toBeUndefined()
  })

  it('retains an ambiguous legacy reservation instead of binding it to a selected draft', async () => {
    const store = memoryDraftBufferStore()
    bufferGate.store = store
    const scope = await store.captureScope('usr_1')
    const old = { key: 'usr_1:new', userId: 'usr_1', draftId: 'rdf_b', etag: 'etag-b', payload: { ...emptyRecordDraftPayload('usr_1'), title: '本地 B' }, updatedAt: Date.now() }
    const reservation = { key: 'usr_1:new:evidence-reservation', userId: 'usr_1', payload: emptyRecordDraftPayload('usr_1'), updatedAt: Date.now(), evidenceReservation: { allocationKey: 'old-key', requestDigest: 'old-digest' } }
    await store.set(old, scope)
    await store.set(reservation, scope)
    render(<MemoryRouter initialEntries={['/records/new?draft=rdf_b']}><RecordWorkspace mode="new" /></MemoryRouter>)
    expect(await screen.findByRole('alert')).toHaveTextContent('本地草稿或预留归属无法确认')
    expect(screen.queryByLabelText('标题')).not.toBeInTheDocument()
    expect(api.getRecordDraft).not.toHaveBeenCalled()
    expect(await store.get(old.key)).toEqual(old)
    expect(await store.get(reservation.key)).toEqual(reservation)
  })

  it.each(['/records/new?draft=', '/records/new?draft=bad%3Aid', '/records/new?draft=rdf_a&draft=rdf_b'])('rejects invalid draft URL %s without opening an unscoped workspace', async (url) => {
    render(<MemoryRouter initialEntries={[url]}><RecordWorkspace mode="new" /></MemoryRouter>)
    expect(screen.getByRole('alert')).toHaveTextContent('草稿链接无效')
    expect(screen.queryByLabelText('标题')).not.toBeInTheDocument()
    expect(api.getRecordDraft).not.toHaveBeenCalled()
  })

  it('does not offer checklist promotion on a record that does not exist yet', async () => {
    render(<MemoryRouter><RecordWorkspace mode="new" /></MemoryRouter>)
    await screen.findByRole('group', { name: '编辑布局' })
    expect(screen.queryByRole('button', { name: '提升勾选为行动' })).toBeNull()
    expect(screen.getByRole('group', { name: '编辑布局' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '插入模板' })).toBeInTheDocument()
  })

  it('defaults a valid business status when switching to a workflow type', async () => {
    render(<MemoryRouter><RecordWorkspace mode="new" /></MemoryRouter>)
    fireEvent.click(await screen.findByLabelText('类型'))
    fireEvent.change(screen.getByLabelText('类型'), { target: { value: 'troubleshooting' } })
    fireEvent.click(screen.getByLabelText('状态'))
    expect(screen.getByLabelText('状态')).toHaveValue('pending_investigation')
    fireEvent.click(screen.getByRole('button', { name: '插入模板' }))
    expect(screen.getByLabelText('Markdown 源文')).toHaveValue('## 现象\n\n## 排查\n\n## 结论')
  })

  describe('checklist promotion', () => {
    const body = '- [ ] inspect logs\n- [x] rotate keys'
    const detail = recordDetailFixture({ current: recordRevisionFixture({ body_markdown: body }) })
    const payload = {
      title: 'rotate keys', details: 'rotate keys', assignee_id: 'usr_1', due_at: null, subject_revision_id: detail.current_revision_id,
    }
    const receipt = {
      action_id: 'act_1', record_id: 'rec_001', version: 1, status: 'open', event_kind: 'created', replayed: false,
      changed_at: '2026-08-18T00:00:00Z',
    }
    const createdRow = { action_id: 'act_1', record_id: 'rec_001', title: 'rotate keys', status: 'open', assignee_id: 'usr_1', version: 1 }

    function openPromotion() {
      const source = screen.getByLabelText('Markdown 源文') as HTMLTextAreaElement
      source.setSelectionRange(0, 0)
      fireEvent.select(source)
      fireEvent.click(screen.getByRole('button', { name: '提升勾选为行动' }))
    }

    async function openPreviewedPromotion() {
      expect(await screen.findByLabelText('标题')).toHaveValue('Database outage')
      openPromotion()
      fireEvent.click(screen.getByRole('radio', { name: 'rotate keys' }))
      fireEvent.click(screen.getByRole('button', { name: '预览行动项' }))
      return screen.getByRole('button', { name: '确认创建行动项' })
    }

    beforeEach(() => {
      api.getRecord.mockResolvedValue(detail)
    })

    it('keeps the selection while collaboration loads and creates the action from the server list', async () => {
      let resolveInitial!: (value: { items: unknown[] }) => void
      collab.listRecordActions
        .mockReturnValueOnce(new Promise((resolve) => { resolveInitial = resolve }))
        .mockResolvedValueOnce({ items: [createdRow] })
      collab.createRecordAction.mockResolvedValue(receipt)
      render(<MemoryRouter><RecordWorkspace mode="edit" recordId="rec_001" /></MemoryRouter>)

      const confirm = await openPreviewedPromotion()
      expect(confirm).toBeDisabled()
      expect(screen.getByText('正在读取协作数据')).toBeInTheDocument()
      fireEvent.click(confirm)
      expect(collab.createRecordAction).not.toHaveBeenCalled()

      await act(async () => resolveInitial({ items: [] }))
      await waitFor(() => expect(confirm).toBeEnabled())
      expect(screen.getByRole('radio', { name: 'rotate keys' })).toBeChecked()
      fireEvent.click(confirm)
      fireEvent.click(confirm)

      expect((await screen.findByText('行动项已创建。')).closest('[role="status"]')).not.toBeNull()
      expect(screen.queryByRole('alertdialog')).toBeNull()
      expect(screen.getByRole('button', { name: '完成“rotate keys”' })).toBeInTheDocument()
      expect(collab.createRecordAction).toHaveBeenCalledTimes(1)
      expect(collab.createRecordAction).toHaveBeenCalledWith('rec_001', payload, expect.any(String))
      expect(screen.getByLabelText('Markdown 源文')).toHaveValue(body)

      // 下一次有意的提升从干净状态开始。
      openPromotion()
      expect(screen.queryByText('行动项已创建。')).toBeNull()
      expect(screen.getByRole('button', { name: '预览行动项' })).toBeEnabled()
    })

    it('shows a known rejection in the dialog and allows another explicit confirmation', async () => {
      collab.createRecordAction
        .mockRejectedValueOnce(new ApiError(422, 'action content is invalid', { code: 'action_invalid' }))
        .mockResolvedValueOnce(receipt)
      collab.listRecordActions.mockResolvedValueOnce({ items: [] }).mockResolvedValueOnce({ items: [createdRow] })
      render(<MemoryRouter><RecordWorkspace mode="edit" recordId="rec_001" /></MemoryRouter>)
      await screen.findByLabelText('Markdown 源文')
      await waitFor(() => expect(collab.listRecordActions).toHaveBeenCalled())

      fireEvent.click(await openPreviewedPromotion())
      expect(await screen.findByText('未能创建行动项')).toBeInTheDocument()
      expect(screen.getByRole('radio', { name: 'rotate keys' })).toBeChecked()

      fireEvent.click(screen.getByRole('button', { name: '确认创建行动项' }))
      expect((await screen.findByText('行动项已创建。')).closest('[role="status"]')).not.toBeNull()
      expect(collab.createRecordAction).toHaveBeenCalledTimes(2)
      expect(collab.createRecordAction.mock.calls[1]?.[2]).not.toBe(collab.createRecordAction.mock.calls[0]?.[2])
    })

    it('keeps the frozen unconfirmed request across close, body edits and reopen and retries it unchanged', async () => {
      api.createRecordDraft.mockResolvedValue(draftFixture())
      collab.createRecordAction.mockRejectedValueOnce(new TypeError('Failed to fetch')).mockResolvedValueOnce({ ...receipt, replayed: true })
      collab.listRecordActions.mockResolvedValueOnce({ items: [] }).mockResolvedValueOnce({ items: [createdRow] })
      render(<MemoryRouter><RecordWorkspace mode="edit" recordId="rec_001" /></MemoryRouter>)
      await screen.findByLabelText('Markdown 源文')
      await waitFor(() => expect(collab.listRecordActions).toHaveBeenCalled())

      fireEvent.click(await openPreviewedPromotion())
      expect(await screen.findByText('暂无法确认行动项是否已创建')).toBeInTheDocument()
      fireEvent.click(screen.getByRole('button', { name: '返回编辑' }))
      expect(screen.queryByRole('alertdialog')).toBeNull()
      fireEvent.change(screen.getByLabelText('Markdown 源文'), { target: { value: '- [ ] other task' } })

      openPromotion()
      const dialog = screen.getByRole('alertdialog')
      expect(within(dialog).getByText('暂无法确认行动项是否已创建')).toBeInTheDocument()
      expect(within(dialog).getAllByText(/rotate keys/).length).toBeGreaterThan(0)
      fireEvent.click(within(dialog).getByRole('button', { name: '重试确认' }))

      expect((await screen.findByText('行动项已创建。')).closest('[role="status"]')).not.toBeNull()
      const [first, second] = collab.createRecordAction.mock.calls
      expect(second).toEqual(first)
      expect(first?.[1]).toEqual(payload)
      expect(screen.getByLabelText('Markdown 源文')).toHaveValue('- [ ] other task')
    })

    it('reopens neutrally without a retry after an ordinary write finds access lost', async () => {
      collab.createRecordAction.mockRejectedValueOnce(new TypeError('Failed to fetch'))
      collab.setRecordWatch.mockRejectedValueOnce(new ApiError(404, 'not found'))
      render(<MemoryRouter><RecordWorkspace mode="edit" recordId="rec_001" /></MemoryRouter>)
      await screen.findByLabelText('Markdown 源文')
      await waitFor(() => expect(collab.listRecordActions).toHaveBeenCalled())

      fireEvent.click(await openPreviewedPromotion())
      expect(await screen.findByText('暂无法确认行动项是否已创建')).toBeInTheDocument()
      fireEvent.click(screen.getByRole('button', { name: '返回编辑' }))
      fireEvent.click(screen.getByRole('button', { name: '关注全部更新' }))
      await waitFor(() => expect(screen.getAllByText('协作权限已撤销').length).toBeGreaterThan(0))

      openPromotion()
      const dialog = screen.getByRole('alertdialog')
      expect(within(dialog).getByText('当前无法创建行动项')).toBeInTheDocument()
      expect(within(dialog).queryByRole('button', { name: '重试确认' })).toBeNull()
      expect(within(dialog).queryByText(/rotate keys/)).toBeNull()
      expect(collab.createRecordAction).toHaveBeenCalledTimes(1)
    })

    it('restores the action list and its commands by reading only after an unrelated watch failure', async () => {
      collab.createRecordAction.mockResolvedValue(receipt)
      collab.listRecordActions
        .mockResolvedValueOnce({ items: [] })
        .mockRejectedValueOnce(new TypeError('Failed to fetch'))
        .mockResolvedValueOnce({ items: [createdRow] })
      collab.setRecordWatch.mockRejectedValueOnce(new ApiError(503, 'record service unavailable'))
      render(<MemoryRouter><RecordWorkspace mode="edit" recordId="rec_001" /></MemoryRouter>)
      await screen.findByLabelText('Markdown 源文')
      await waitFor(() => expect(collab.listRecordActions).toHaveBeenCalled())

      fireEvent.click(await openPreviewedPromotion())
      expect(await screen.findByText('行动项已创建，列表暂未刷新')).toBeInTheDocument()
      fireEvent.click(screen.getByRole('button', { name: '返回编辑' }))
      fireEvent.click(screen.getByRole('button', { name: '关注全部更新' }))
      expect(await screen.findByText('关注状态暂不可用')).toBeInTheDocument()

      openPromotion()
      fireEvent.click(screen.getByRole('button', { name: '重试读取行动项' }))
      expect((await screen.findByText('行动项已创建。')).closest('[role="status"]')).not.toBeNull()
      expect(screen.getByRole('button', { name: '完成“rotate keys”' })).toBeEnabled()
      expect(screen.getByText('关注状态暂不可用')).toBeInTheDocument()
      expect(collab.createRecordAction).toHaveBeenCalledTimes(1)
      expect(collab.listRecordActions).toHaveBeenCalledTimes(3)
    })

    it('retries only the action list after the creation receipt while comments stay available', async () => {
      collab.createRecordAction.mockResolvedValue(receipt)
      collab.listRecordActions
        .mockResolvedValueOnce({ items: [] })
        .mockRejectedValueOnce(new TypeError('Failed to fetch'))
        .mockResolvedValueOnce({ items: [createdRow] })
      render(<MemoryRouter><RecordWorkspace mode="edit" recordId="rec_001" /></MemoryRouter>)
      await screen.findByLabelText('Markdown 源文')
      await waitFor(() => expect(collab.listRecordActions).toHaveBeenCalled())

      fireEvent.click(await openPreviewedPromotion())
      expect(await screen.findByText('行动项已创建，列表暂未刷新')).toBeInTheDocument()
      expect(screen.getByText('行动项暂不可用')).toBeInTheDocument()
      expect(screen.getByText('暂无评论')).toBeInTheDocument()

      fireEvent.click(screen.getByRole('button', { name: '重试读取行动项' }))
      expect((await screen.findByText('行动项已创建。')).closest('[role="status"]')).not.toBeNull()
      expect(screen.getByRole('button', { name: '完成“rotate keys”' })).toBeInTheDocument()
      expect(collab.createRecordAction).toHaveBeenCalledTimes(1)
      expect(collab.listRecordActions).toHaveBeenCalledTimes(3)
      expect(screen.getByLabelText('Markdown 源文')).toHaveValue(body)
    })

    it('drops the dialog and a late receipt when the workspace closes during submission', async () => {
      let resolvePost!: (value: typeof receipt) => void
      collab.createRecordAction.mockReturnValueOnce(new Promise((resolve) => { resolvePost = resolve }))
      const view = render(<MemoryRouter><RecordWorkspace mode="edit" recordId="rec_001" /></MemoryRouter>)
      await screen.findByLabelText('Markdown 源文')
      await waitFor(() => expect(collab.listRecordActions).toHaveBeenCalled())

      fireEvent.click(await openPreviewedPromotion())
      expect(await screen.findByText('正在创建行动项')).toBeInTheDocument()
      api.getRecord.mockResolvedValue(recordDetailFixture({ record_id: 'rec_002', current: recordRevisionFixture({ record_id: 'rec_002', body_markdown: body }) }))
      view.rerender(<MemoryRouter><RecordWorkspace mode="edit" recordId="rec_002" /></MemoryRouter>)
      expect(screen.queryByRole('alertdialog')).toBeNull()
      await screen.findByLabelText('Markdown 源文')
      await waitFor(() => expect(collab.listRecordActions).toHaveBeenCalled())

      await act(async () => resolvePost(receipt))
      expect(screen.queryByText('行动项已创建。')).toBeNull()
      // 只有两次初始读取，迟到的回执没有触发旧记录的列表刷新。
      expect(collab.listRecordActions.mock.calls.map(([id]) => id)).toEqual(['rec_001', 'rec_002'])
    })
  })

  it('lists only historical evidence and keeps materials read-only on a revision page', async () => {
    api.getRecord.mockResolvedValue(recordDetailFixture({
      current_revision_id: 'rrv_002',
      current: recordRevisionFixture({
        revision_id: 'rrv_002',
        title: 'current',
        evidence_snapshot_ids: ['ev_current'],
      }),
    }))
    api.getRecordRevision.mockResolvedValue(recordRevisionFixture({
      revision_id: 'rrv_001',
      evidence_snapshot_ids: ['ev_hist'],
    }))
    api.getEvidenceSnapshot.mockResolvedValue({ title: '第三晚 TCP 观测', kind: 'monitoring.host' })
    render(
      <MemoryRouter initialEntries={['/records/rec_001/revisions/rrv_001']}>
        <Routes><Route path="/records/:recordId/revisions/:revisionId" element={<RecordRevisionPage />} /></Routes>
      </MemoryRouter>,
    )
    expect(await screen.findByRole('heading', { name: 'Database outage' })).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '更多修订操作' }))
    expect(screen.getByRole('menuitem', { name: '导出此修订' })).toBeInTheDocument()
    const materials = screen.getByRole('list', { name: '材料清单' })
    // 证据按类型与标题显示，不露出快照 ID；只读取历史修订引用的那一份。
    expect(await within(materials).findByText('主机监控 · 第三晚 TCP 观测')).toBeInTheDocument()
    expect(within(materials).queryByText('ev_hist')).toBeNull()
    expect(api.getEvidenceSnapshot).toHaveBeenCalledTimes(1)
    expect(api.getEvidenceSnapshot).toHaveBeenCalledWith('ev_hist', expect.any(AbortSignal))
    expect(within(materials).getByRole('link', { name: '查看证据' })).toHaveAttribute('href', '/evidence/ev_hist')
    expect(screen.queryByText('ev_current')).toBeNull()
    expect(screen.queryByRole('button', { name: '管理材料' })).toBeNull()
    expect(screen.queryByRole('button', { name: '插入证据 ev_hist' })).toBeNull()
    expect(screen.queryByRole('button', { name: '移除证据 ev_hist' })).toBeNull()
  })

  it('navigates to the record after restoring a historical revision', async () => {
    api.getRecord.mockResolvedValue(recordDetailFixture({
      current_revision_id: 'rrv_002',
      current: recordRevisionFixture({ revision_id: 'rrv_002', title: 'current' }),
    }))
    api.getRecordRevision.mockResolvedValue(recordRevisionFixture())
    api.restoreRecordRevision.mockResolvedValue(recordDetailFixture())
    render(
      <MemoryRouter initialEntries={['/records/rec_001/revisions/rrv_001']}>
        <Routes>
          <Route path="/records/:recordId/revisions/:revisionId" element={<RecordRevisionPage />} />
          <Route path="/records/:recordId" element={<p>record home</p>} />
        </Routes>
      </MemoryRouter>,
    )
    await restoreRevision()
    expect(await screen.findByText('record home')).toBeInTheDocument()
  })

  it('keeps non-default inventory state after restoring a revision', async () => {
    api.getRecord.mockResolvedValue(recordDetailFixture({
      current_revision_id: 'rrv_002',
      current: recordRevisionFixture({ revision_id: 'rrv_002', title: 'current' }),
    }))
    api.getRecordRevision.mockResolvedValue(recordRevisionFixture())
    api.restoreRecordRevision.mockResolvedValue(recordDetailFixture())
    function Probe() {
      const { state } = useLocation()
      return <pre>{JSON.stringify(state)}</pre>
    }
    render(
      <MemoryRouter initialEntries={[{
        pathname: '/records/rec_001/revisions/rrv_001',
        state: { vpsInventoryHref: '/vps?workspace=ledger&q=Tokyo&selected=vps_001' },
      }]}>
        <Routes>
          <Route path="/records/:recordId/revisions/:revisionId" element={<RecordRevisionPage />} />
          <Route path="/records/:recordId" element={<Probe />} />
        </Routes>
      </MemoryRouter>,
    )
    await restoreRevision()
    expect(await screen.findByText(/vpsInventoryHref/)).toHaveTextContent(
      '/vps?workspace=ledger&q=Tokyo&selected=vps_001',
    )
  })

  it('restores validated return_vps onto monitoring subject return and keeps list state', async () => {
    function Probe() {
      const loc = useLocation()
      return (
        <pre data-testid="subject-probe" data-state={JSON.stringify(loc.state)}>
          {loc.pathname}{loc.search}
        </pre>
      )
    }
    const navState = {
      monitoringListHref: '/monitoring?view=abnormal&selected=mi_001',
      return_vps: 'vps_tokyo_origin',
    }
    render(
      <MemoryRouter
        initialEntries={[{
          pathname: '/records/new',
          search: '?subject=monitoring_instance%3Ami_001%3Aaffected%3Aprimary&return_to=%2Fmonitoring%2Fmi_001%2Frecords',
          state: navState,
        }]}
      >
        <Routes>
          <Route path="/records/new" element={<RecordWorkspace mode="new" />} />
          <Route path="/monitoring/:monitoringInstanceId/records" element={<Probe />} />
        </Routes>
      </MemoryRouter>,
    )
    const back = await screen.findByRole('link', { name: /返回主体/ })
    expect(back).toHaveAttribute('href', '/monitoring/mi_001/records?return_vps=vps_tokyo_origin')
    fireEvent.click(back)
    expect(screen.getByTestId('subject-probe')).toHaveTextContent('/monitoring/mi_001/records?return_vps=vps_tokyo_origin')
    expect(JSON.parse(screen.getByTestId('subject-probe').getAttribute('data-state')!)).toEqual(navState)
  })

  it('refuses invalid return_vps provenance from history state', async () => {
    render(
      <MemoryRouter
        initialEntries={[{
          pathname: '/records/new',
          search: '?subject=monitoring_instance%3Ami_001%3Aaffected%3Aprimary&return_to=%2Fmonitoring%2Fmi_001%2Frecords',
          state: {
            monitoringListHref: '/monitoring?selected=mi_001',
            return_vps: 'javascript:alert(1)',
          },
        }]}
      >
        <Routes>
          <Route path="/records/new" element={<RecordWorkspace mode="new" />} />
        </Routes>
      </MemoryRouter>,
    )
    const back = await screen.findByRole('link', { name: /返回主体/ })
    expect(back).toHaveAttribute('href', '/monitoring/mi_001/records')
    expect(back.getAttribute('href')).not.toContain('return_vps=')
    expect(back.getAttribute('href')).not.toContain('javascript')
  })

  it('drops failed uploads of a draft once the draft has been published', async () => {
    const existingDraft = { ...draftFixture(), record_id: 'rec_001', base_revision_id: 'rrv_001' }
    api.getRecord.mockResolvedValue(recordDetailFixture())
    api.createRecordDraft.mockResolvedValue(existingDraft)
    api.patchRecordDraft.mockResolvedValue(existingDraft)
    api.createRecordRevision.mockResolvedValue({ record_id: 'rec_001' })
    api.getAttachmentMetadata.mockRejectedValue(new Error('unavailable'))
    api.createAttachmentUpload.mockRejectedValue(new Error('网络中断'))
    render(
      <MemoryRouter initialEntries={['/records/rec_001/edit']}>
        <Routes>
          <Route path="/records/:recordId/edit" element={<WorkspaceByRecordId mode="edit" />} />
          <Route path="/records/:recordId" element={<RecordDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )
    await openMaterials()
    fireEvent.click(within(screen.getByRole('dialog', { name: '材料与证据采集' })).getByRole('button', { name: '上传附件' }))
    fireEvent.change(within(screen.getByRole('dialog', { name: '材料与证据采集' })).getByLabelText('选择附件文件'), { target: { files: [new File(['x'], 'trace.log')] } })
    expect(await screen.findByRole('button', { name: '重试上传trace.log' })).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '关闭' }))

    await publishRecord()
    await waitFor(() => expect(api.createRecordRevision).toHaveBeenCalled())
    await waitFor(() => expect(api.getRecord).toHaveBeenCalledTimes(2))

    // 草稿已随发布消费：它名下的失败项不能再对它重试，队列随之清空。
    expect(await screen.findByRole('heading', { name: 'Database outage' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '重试上传trace.log' })).not.toBeInTheDocument()
  })

  it('keeps captured evidence pending on the page and publishes it with the revision', async () => {
    const existingDraft = { ...draftFixture(), record_id: 'rec_001', base_revision_id: 'rrv_001' }
    api.getRecord.mockResolvedValue(recordDetailFixture({
      current: recordRevisionFixture({ evidence_snapshot_ids: ['evs_old'] }),
    }))
    api.getEvidenceSnapshot.mockResolvedValue({ title: '上周观测', kind: 'monitoring.host' })
    api.getAttachmentMetadata.mockRejectedValue(new Error('unavailable'))
    api.createRecordDraft.mockResolvedValue(existingDraft)
    api.patchRecordDraft.mockResolvedValue(existingDraft)
    api.createRecordRevision.mockResolvedValue({ record_id: 'rec_001' })
    vpsApi.listVPSMonitoringInstances.mockResolvedValue([{ monitoring_instance_id: 'mi_alpha', display_name: 'Alpha 监控' }])
    mockCapturePreviews()
    render(
      <MemoryRouter initialEntries={['/records/rec_001/edit']}>
        <Routes>
          <Route path="/records/:recordId/edit" element={<WorkspaceByRecordId mode="edit" />} />
          <Route path="/records/:recordId" element={<RecordDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )
    await openMaterials()
    fireEvent.click(within(screen.getByRole('dialog', { name: '材料与证据采集' })).getByRole('button', { name: '采集证据' }))
    // 主体 VPS 名下的监控实例是默认来源，带记录 ID 预览。
    await waitFor(() => expect(screen.getByLabelText('来源')).toHaveDisplayValue('VPS Alpha · Alpha 监控'))
    const addPreview = async () => {
      fireEvent.click(screen.getByRole('button', { name: '生成预览' }))
      fireEvent.click(within(await screen.findByRole('region', { name: '证据预览' })).getByRole('button', { name: '加入记录' }))
    }
    await addPreview()
    await addPreview()
    expect(api.captureEvidencePreview).toHaveBeenCalledWith(
      expect.objectContaining({ record_id: 'rec_001', source_type: 'monitoring_instance', source_id: 'mi_alpha' }),
      expect.any(AbortSignal),
    )

    const materials = screen.getByRole('dialog', { name: '材料与证据采集' })
    expect(within(materials).getAllByText('待保存')).toHaveLength(2)
    // 已保存的证据不能移除，本次新采集的可以。
    expect(within(materials).queryByRole('button', { name: '移除主机监控 · 上周观测' })).not.toBeInTheDocument()
    fireEvent.click(within(materials).getAllByRole('button', { name: '移除主机监控 · VPS Alpha · Alpha 监控' })[0]!)
    expect(within(materials).getAllByText('待保存')).toHaveLength(1)
    fireEvent.click(screen.getByRole('button', { name: '关闭' }))

    await publishRecord()
    await waitFor(() => expect(api.createRecordRevision).toHaveBeenCalled())
    expect(api.createRecordRevision).toHaveBeenCalledWith('rec_001', expect.objectContaining({
      evidence_items: [{ existing_snapshot_id: 'evs_old' }, { capture_intent_id: 'eci_2' }],
    }), expect.any(String))
    await waitFor(() => expect(api.getRecord).toHaveBeenCalledTimes(2))
    expect(await screen.findByRole('heading', { name: 'Database outage' })).toBeInTheDocument()
    expect(screen.queryByText('待保存')).not.toBeInTheDocument()
  })

  it('recovers the same evidence reservation after its response is lost and the workspace reloads', async () => {
    vpsApi.listVPSMonitoringInstances.mockResolvedValue([{ monitoring_instance_id: 'mi_alpha', display_name: 'Alpha 监控' }])
    mockCapturePreviews()
    let storedBeforeAllocation: unknown
    api.createRecordAllocation.mockImplementationOnce(async () => {
      storedBeforeAllocation = await bufferGate.store?.list()
      throw new TypeError('allocation response lost')
    })
    const workspace = () => (
      <MemoryRouter initialEntries={['/records/new?subject=vps%3Avps_0123456789abcdef%3Aaffected%3Aprimary']}>
        <RecordWorkspace mode="new" />
      </MemoryRouter>
    )
    const first = render(workspace())
    await openMaterials()
    fireEvent.click(within(screen.getByRole('dialog', { name: '材料与证据采集' })).getByRole('button', { name: '采集证据' }))
    await waitFor(() => expect(screen.getByLabelText('来源')).toHaveValue('monitoring_instance/mi_alpha'))
    fireEvent.click(await readyCaptureButton())
    await waitFor(() => expect(api.createRecordAllocation).toHaveBeenCalledTimes(1))
    expect(storedBeforeAllocation).toEqual(expect.arrayContaining([expect.objectContaining({
      userId: 'usr_1', evidenceReservation: expect.objectContaining({
        allocationKey: api.createRecordAllocation.mock.calls[0]?.[1],
        requestDigest: api.createRecordAllocation.mock.calls[0]?.[0].request_digest,
      }),
    })]))
    const firstDialog = screen.getByRole('dialog', { name: '材料与证据采集' })
    expect(await within(firstDialog).findByRole('button', { name: '放弃预留确认' })).toBeEnabled()
    expect(within(firstDialog).getAllByRole('alert')).toHaveLength(1)
    await readyCaptureButton()
    first.unmount()

    render(workspace())
    expect(await screen.findByRole('button', { name: '重试预留确认' })).toBeEnabled()
    expect(screen.queryByLabelText('标题')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: '放弃预留确认' })).toBeEnabled()
    expect(api.createRecordAllocation).toHaveBeenCalledTimes(1)
    fireEvent.click(screen.getByRole('button', { name: '重试预留确认' }))
    await openMaterials()
    fireEvent.click(within(screen.getByRole('dialog', { name: '材料与证据采集' })).getByRole('button', { name: '采集证据' }))
    await waitFor(() => expect(screen.getByLabelText('来源')).toHaveValue('monitoring_instance/mi_alpha'))
    fireEvent.click(await readyCaptureButton())
    await screen.findByRole('region', { name: '证据预览' })
    expect(api.createRecordAllocation).toHaveBeenCalledTimes(2)
    expect(api.createRecordAllocation.mock.calls[1]).toEqual(api.createRecordAllocation.mock.calls[0])
    expect(api.captureEvidencePreview).toHaveBeenCalledWith(expect.objectContaining({
      record_id: NEW_RECORD_ID, allocation: expect.objectContaining({ record_id: NEW_RECORD_ID, purpose: 'evidence_preview' }),
    }), expect.any(AbortSignal))
  })

  it('waits for the local reservation lookup before permitting publication', async () => {
    const deferred = Promise as PromiseConstructor & { withResolvers: <T>() => { promise: Promise<T>; resolve: (value: T) => void } }
    const lookup = deferred.withResolvers<void>()
    bufferGate.previewReadHold = lookup.promise
    render(<MemoryRouter initialEntries={['/records/new?subject=vps%3Avps_0123456789abcdef%3Aaffected%3Aprimary']}><RecordWorkspace mode="new" /></MemoryRouter>)
    expect(await screen.findByText('正在读取运维记录…')).toBeInTheDocument()
    expect(screen.queryByLabelText('标题')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '发布' })).not.toBeInTheDocument()
    expect(api.createRecordAllocation).not.toHaveBeenCalled()
    expect(api.createRecordDraft).not.toHaveBeenCalled()
    await act(async () => { lookup.resolve() })
    expect(await screen.findByRole('button', { name: '发布' })).toHaveAttribute('aria-disabled', 'false')
  })

  it('allows a user to discard an uncertain preview reservation after reload within the capture dialog', async () => {
    vpsApi.listVPSMonitoringInstances.mockResolvedValue([{ monitoring_instance_id: 'mi_alpha', display_name: 'Alpha 监控' }])
    api.createRecordAllocation.mockRejectedValueOnce(new TypeError('allocation response lost'))
    const workspace = () => (
      <MemoryRouter initialEntries={['/records/new?subject=vps%3Avps_0123456789abcdef%3Aaffected%3Aprimary']}>
        <RecordWorkspace mode="new" />
      </MemoryRouter>
    )
    const first = render(workspace())
    await openMaterials()
    fireEvent.click(within(screen.getByRole('dialog', { name: '材料与证据采集' })).getByRole('button', { name: '采集证据' }))
    await waitFor(() => expect(screen.getByLabelText('来源')).toHaveValue('monitoring_instance/mi_alpha'))
    fireEvent.click(await readyCaptureButton())
    const firstDialog = screen.getByRole('dialog', { name: '材料与证据采集' })
    await within(firstDialog).findByRole('button', { name: '放弃预留确认' })
    expect(within(firstDialog).getAllByRole('alert')).toHaveLength(1)
    first.unmount()

    render(workspace())
    const discard = await screen.findByRole('button', { name: '放弃预留确认' })
    const retry = screen.getByRole('button', { name: '重试预留确认' })
    expect(screen.queryByLabelText('标题')).not.toBeInTheDocument()
    const deferred = Promise as PromiseConstructor & { withResolvers: <T>() => { promise: Promise<T>; resolve: (value: T) => void } }
    const hold = deferred.withResolvers<void>()
    bufferGate.discardHold = hold.promise
    fireEvent.click(discard)
    await waitFor(() => expect(retry).toBeDisabled())
    expect(api.createRecordAllocation).toHaveBeenCalledTimes(1)
    await act(async () => { hold.resolve() })
    expect(await screen.findByLabelText('标题')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '重试预留确认' })).not.toBeInTheDocument()
    expect(api.createRecordAllocation).toHaveBeenCalledTimes(1)
    expect((await bufferGate.store?.list())?.some((item) => item.evidenceReservation)).toBe(false)
  })

  it('restores a bound evidence reservation before the next preview', async () => {
    authOwner.userId = 'usr_evidencerestore'
    vpsApi.listVPSMonitoringInstances.mockResolvedValue([{ monitoring_instance_id: 'mi_alpha', display_name: 'Alpha 监控' }])
    mockCapturePreviews()
    const workspace = () => (
      <MemoryRouter initialEntries={['/records/new?subject=vps%3Avps_0123456789abcdef%3Aaffected%3Aprimary']}>
        <RecordWorkspace mode="new" />
      </MemoryRouter>
    )
    const first = render(workspace())
    await openMaterials()
    fireEvent.click(within(screen.getByRole('dialog', { name: '材料与证据采集' })).getByRole('button', { name: '采集证据' }))
    await waitFor(() => expect(screen.getByLabelText('来源')).toHaveValue('monitoring_instance/mi_alpha'))
    fireEvent.click(await readyCaptureButton())
    await screen.findByRole('region', { name: '证据预览' })
    first.unmount()

    render(workspace())
    await openMaterials()
    fireEvent.click(within(screen.getByRole('dialog', { name: '材料与证据采集' })).getByRole('button', { name: '采集证据' }))
    await waitFor(() => expect(screen.getByLabelText('来源')).toHaveValue('monitoring_instance/mi_alpha'))
    fireEvent.click(await readyCaptureButton())
    await screen.findByRole('region', { name: '证据预览' })
    expect(api.createRecordAllocation).toHaveBeenCalledTimes(1)
    expect(api.captureEvidencePreview.mock.calls[1]?.[0]).toMatchObject({ record_id: NEW_RECORD_ID, allocation: expect.objectContaining({ record_id: NEW_RECORD_ID }) })

    const store = bufferGate.store
    if (!store) throw new Error('expected draft store')
    const deferred = Promise as PromiseConstructor & { withResolvers: <T>() => { promise: Promise<T>; resolve: (value: T) => void } }
    const commit = deferred.withResolvers<void>()
    const delayedStore = { ...store, applyCleanup: async (...args: Parameters<DraftBufferStore['applyCleanup']>) => {
      await commit.promise
      return store.applyCleanup(...args)
    } }
    let cleanup!: Promise<RecordCleanupAck>
    act(() => { cleanup = applyRecordClientCleanup(delayedStore, 'usr_evidencerestore', 'browser1', {
      version: 1, cursor: '1', operation_id: 'rpo_cleanup', record_id: NEW_RECORD_ID,
      cleanup_epoch: '1', scopes: ['markdown_draft_buffer', 'markdown_workspace'],
    }) })
    expect(screen.queryByLabelText('标题')).not.toBeInTheDocument()
    expect(screen.queryByRole('dialog', { name: '材料与引用' })).not.toBeInTheDocument()
    await act(async () => { commit.resolve(); await cleanup })
    expect(api.createRecordAllocation).toHaveBeenCalledTimes(1)
  })

  it('does not restore a linked draft when cleanup deletes its reservation during lookup', async () => {
    authOwner.userId = 'usr_evidencelookup'
    const store = memoryDraftBufferStore()
    bufferGate.store = store
    const userId = authOwner.userId
    const allocation = recordAllocationFixture('workspace', { purpose: 'evidence_preview' })
    const scope = await store.captureScope(userId)
    await store.set({ key: `${userId}:new`, userId, payload: { ...emptyRecordDraftPayload(userId), title: 'private recovered title' }, updatedAt: Date.now() }, scope)
    await store.set({ key: `${userId}:new:evidence-reservation`, userId, payload: emptyRecordDraftPayload(userId), updatedAt: Date.now(), evidenceReservation: {
      allocationKey: allocation.idempotency_key, requestDigest: allocation.request_digest, allocation,
    } }, scope)
    const deferred = Promise as PromiseConstructor & { withResolvers: <T>() => { promise: Promise<T>; resolve: (value: T) => void } }
    const lookup = deferred.withResolvers<void>()
    bufferGate.previewReadHold = lookup.promise
    render(<MemoryRouter><RecordWorkspace mode="new" /></MemoryRouter>)
    expect(await screen.findByText('正在读取运维记录…')).toBeInTheDocument()
    expect(screen.queryByLabelText('标题')).not.toBeInTheDocument()
    await act(async () => { await applyRecordClientCleanup(store, userId, 'browser3', {
      version: 1, cursor: '1', operation_id: 'rpo_evidencelookup', record_id: allocation.record_id,
      cleanup_epoch: '1', scopes: ['markdown_draft_buffer', 'markdown_workspace'],
    }) })
    await act(async () => { lookup.resolve() })
    expect(await screen.findByLabelText('标题')).toHaveValue('')
    expect(screen.queryByDisplayValue('private recovered title')).not.toBeInTheDocument()
    expect(await store.get(`${userId}:new`)).toBeUndefined()
  })

  it('closes evidence and fences preview when cleanup races reservation binding', async () => {
    authOwner.userId = 'usr_evidencebindrace'
    vpsApi.listVPSMonitoringInstances.mockResolvedValue([{ monitoring_instance_id: 'mi_alpha', display_name: 'Alpha 监控' }])
    mockCapturePreviews()
    const deferred = Promise as PromiseConstructor & { withResolvers: <T>() => { promise: Promise<T>; resolve: (value: T) => void } }
    const hold = deferred.withResolvers<void>()
    const reached = deferred.withResolvers<void>()
    bufferGate.bindHold = hold.promise
    bufferGate.bindReached = () => reached.resolve()
    const workspace = () => (
      <MemoryRouter initialEntries={['/records/new?subject=vps%3Avps_0123456789abcdef%3Aaffected%3Aprimary']}>
        <RecordWorkspace mode="new" />
      </MemoryRouter>
    )
    const first = render(workspace())
    fireEvent.change(await screen.findByLabelText('标题'), { target: { value: 'private evidence draft' } })
    await openMaterials()
    fireEvent.click(within(screen.getByRole('dialog', { name: '材料与证据采集' })).getByRole('button', { name: '采集证据' }))
    await waitFor(() => expect(screen.getByLabelText('来源')).toHaveValue('monitoring_instance/mi_alpha'))
    fireEvent.click(await readyCaptureButton())
    await act(async () => { await reached.promise })
    const store = bufferGate.store
    if (!store) throw new Error('expected draft store')
    await store.set({
      key: 'usr_evidencebindrace:new:vps:vps_0123456789abcdef', userId: 'usr_evidencebindrace',
      payload: { ...emptyRecordDraftPayload('usr_evidencebindrace'), title: 'private evidence draft' }, updatedAt: Date.now(),
    }, await store.captureScope('usr_evidencebindrace'))
    await act(async () => { await applyRecordClientCleanup(store, 'usr_evidencebindrace', 'browser2', {
      version: 1, cursor: '1', operation_id: 'rpo_evidencebind', record_id: NEW_RECORD_ID,
      cleanup_epoch: '1', scopes: ['markdown_draft_buffer', 'markdown_workspace'],
    }) })
    expect(screen.queryByLabelText('标题')).not.toBeInTheDocument()
    await act(async () => { hold.resolve() })
    expect(api.captureEvidencePreview).not.toHaveBeenCalled()
    first.unmount()
    render(workspace())
    const retry = await screen.findByRole('button', { name: '重试预留确认' })
    expect(screen.queryByLabelText('标题')).not.toBeInTheDocument()
    fireEvent.click(retry)
    await waitFor(() => expect(screen.queryByRole('button', { name: '重试预留确认' })).not.toBeInTheDocument())
    expect(screen.queryByLabelText('标题')).not.toBeInTheDocument()
  })

  it('keeps publish focused and prevents another request while an existing allocation is being confirmed', async () => {
    vpsApi.listVPSMonitoringInstances.mockResolvedValue([{ monitoring_instance_id: 'mi_alpha', display_name: 'Alpha 监控' }])
    api.createRecordAllocation.mockRejectedValueOnce(new TypeError('allocation response lost'))
    let failReservation: (() => void) | undefined
    render(
      <MemoryRouter initialEntries={['/records/new?subject=vps%3Avps_0123456789abcdef%3Aaffected%3Aprimary']}>
        <RecordWorkspace mode="new" />
      </MemoryRouter>,
    )
    await openMaterials()
    fireEvent.click(within(screen.getByRole('dialog', { name: '材料与证据采集' })).getByRole('button', { name: '采集证据' }))
    await waitFor(() => expect(screen.getByLabelText('来源')).toHaveValue('monitoring_instance/mi_alpha'))
    fireEvent.click(await readyCaptureButton())
    const dialog = screen.getByRole('dialog', { name: '材料与证据采集' })
    await within(dialog).findByRole('button', { name: '放弃预留确认' })
    fireEvent.click(within(dialog).getByRole('button', { name: '关闭' }))
    api.createRecordAllocation.mockImplementationOnce(() => new Promise((_resolve, reject) => {
      failReservation = () => reject(new TypeError('still unavailable'))
    }))
    fireEvent.change(screen.getByLabelText('标题'), { target: { value: '待发布记录' } })
    const publish = await screen.findByRole('button', { name: '发布' })
    publish.focus()
    fireEvent.click(publish)
    fireEvent.click(screen.getByRole('button', { name: '确认发布' }))
    await waitFor(() => expect(api.createRecordAllocation).toHaveBeenCalledTimes(2))
    expect(api.createRecordAllocation.mock.calls[1]).toEqual(api.createRecordAllocation.mock.calls[0])
    expect(publish).toHaveAttribute('aria-disabled', 'true')
    expect(publish).toHaveFocus()
    fireEvent.click(publish)
    expect(api.createRecordAllocation).toHaveBeenCalledTimes(2)
    expect(api.createRecordDraft).not.toHaveBeenCalled()
    await act(async () => { failReservation?.() })
    await waitFor(() => expect(publish).toHaveAttribute('aria-disabled', 'false'))
    expect(publish).toHaveFocus()
  })

  it('keeps the frozen draft visible and treats unverified reload references as pending', async () => {
    vpsApi.listVPSMonitoringInstances.mockResolvedValue([{ monitoring_instance_id: 'mi_alpha', display_name: 'Alpha 监控' }])
    mockCapturePreviews()
    api.createRecordDraft.mockResolvedValue(draftFixture())
    api.createRecord.mockRejectedValue(new TypeError('publication response lost'))
    const workspace = () => (
      <MemoryRouter initialEntries={['/records/new?subject=vps%3Avps_0123456789abcdef%3Aaffected%3Aprimary']}>
        <RecordWorkspace mode="new" />
      </MemoryRouter>
    )
    const first = render(workspace())
    fireEvent.change(await screen.findByLabelText('标题'), { target: { value: '待确认的记录标题' } })
    await openMaterials()
    fireEvent.click(within(screen.getByRole('dialog', { name: '材料与证据采集' })).getByRole('button', { name: '采集证据' }))
    await waitFor(() => expect(screen.getByLabelText('来源')).toHaveValue('monitoring_instance/mi_alpha'))
    fireEvent.click(await readyCaptureButton())
    fireEvent.click(within(await screen.findByRole('region', { name: '证据预览' })).getByRole('button', { name: '加入记录' }))
    const dialog = screen.getByRole('dialog', { name: '材料与证据采集' })
    fireEvent.click(within(dialog).getByRole('button', { name: /^插入主机监控/ }))
    fireEvent.click(screen.getByRole('button', { name: '关闭' }))
    const initialPublish = screen.getByRole('button', { name: '发布' })
    initialPublish.focus()
    fireEvent.click(initialPublish)
    fireEvent.click(screen.getByRole('button', { name: '确认发布' }))

    expect(await screen.findByRole('heading', { name: '待确认的记录标题' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '保存草稿' })).not.toBeInTheDocument()
    expect(screen.queryByLabelText('标题')).not.toBeInTheDocument()
    expect(screen.getAllByText('可见性').length).toBeGreaterThan(0)
    const aside = screen.getByRole('complementary', { name: '记录属性与材料' })
    expect(within(aside).getByText(/主机监控.*Alpha 监控/)).toBeInTheDocument()
    expect(within(aside).queryByRole('link', { name: '查看证据' })).not.toBeInTheDocument()
    expect(screen.queryByText('引用已失效')).not.toBeInTheDocument()
    await waitFor(() => expect(api.createRecord).toHaveBeenCalledTimes(1))
    await waitFor(() => expect(screen.getByRole('button', { name: '重试确认发布' })).toHaveAttribute('aria-disabled', 'false'))
    expect(screen.getByRole('button', { name: '重试确认发布' })).toHaveFocus()
    const original = api.createRecord.mock.calls[0]
    first.unmount()

    render(workspace())
    expect(await screen.findByRole('heading', { name: '待确认的记录标题' })).toBeInTheDocument()
    await waitFor(() => expect(api.createRecord).toHaveBeenCalledTimes(2))
    await waitFor(() => expect(screen.getByRole('button', { name: '重试确认发布' })).toHaveAttribute('aria-disabled', 'false'))
    await waitFor(() => {
      const body = screen.getByRole('article', { name: '待确认正文' })
      const reference = within(body).getByText('确认中').closest<HTMLElement>('[data-ref-kind="evidence"]')
      expect(reference).not.toBeNull()
      if (!reference) throw new Error('expected an unconfirmed evidence reference')
      expect(reference).toHaveClass('card--dim')
      expect(within(reference).queryByRole('link')).not.toBeInTheDocument()
      expect(screen.queryByText('引用已失效')).not.toBeInTheDocument()
      expect(screen.queryByRole('link', { name: '查看证据' })).not.toBeInTheDocument()
      expect(screen.queryByLabelText('标题')).not.toBeInTheDocument()
    })
    expect(api.createRecord.mock.calls[1]).toEqual(original)
    const retry = screen.getByRole('button', { name: '重试确认发布' })
    retry.focus()
    fireEvent.click(retry)
    await waitFor(() => expect(api.createRecord).toHaveBeenCalledTimes(3))
    await waitFor(() => expect(retry).toHaveAttribute('aria-disabled', 'false'))
    expect(retry).toHaveFocus()
    expect(api.createRecord.mock.calls[2]).toEqual(original)
    const discard = screen.getByRole('button', { name: '放弃发布确认' })
    discard.focus()
    fireEvent.click(discard)
    await waitFor(() => expect(screen.getByLabelText('标题')).toHaveValue('待确认的记录标题'))
    expect(screen.getByRole('button', { name: '发布' })).toHaveFocus()
  })

  it.each(['user', 'route'] as const)('does not apply a delayed evidence allocation after the %s changes', async (changed) => {
    vpsApi.listVPSMonitoringInstances.mockResolvedValue([{ monitoring_instance_id: 'mi_alpha', display_name: 'Alpha 监控' }])
    mockCapturePreviews()
    let finishAllocation: (() => void) | undefined
    api.createRecordAllocation.mockImplementationOnce((input: { request_digest: string }, key: string) => new Promise<RecordAllocation>((resolve) => {
      finishAllocation = () => resolve(recordAllocationFixture('previousowner', {
        purpose: 'evidence_preview', request_digest: input.request_digest, idempotency_key: key,
      }))
    }))
    const workspace = () => (
      <MemoryRouter initialEntries={['/records/new?subject=vps%3Avps_0123456789abcdef%3Aaffected%3Aprimary']}>
        <RecordWorkspace mode="new" />
      </MemoryRouter>
    )
    const view = render(workspace())
    await openMaterials()
    fireEvent.click(within(screen.getByRole('dialog', { name: '材料与证据采集' })).getByRole('button', { name: '采集证据' }))
    await waitFor(() => expect(screen.getByLabelText('来源')).toHaveValue('monitoring_instance/mi_alpha'))
    expect(screen.getByRole('button', { name: '生成预览' })).toBeEnabled()
    fireEvent.click(await readyCaptureButton())
    await waitFor(() => expect(api.createRecordAllocation).toHaveBeenCalledTimes(1))

    let finishSources: (() => void) | undefined
    if (changed === 'user') {
      vpsApi.listVPSMonitoringInstances.mockImplementationOnce(() => new Promise((resolve) => {
        finishSources = () => resolve([{ monitoring_instance_id: 'mi_alpha', display_name: 'Alpha 监控' }])
      }))
      authOwner.userId = 'usr_2'
      view.rerender(workspace())
    } else {
      api.getRecord.mockResolvedValue(recordDetailFixture())
      view.rerender(
        <MemoryRouter initialEntries={['/records/rec_001/edit']}>
          <RecordWorkspace mode="edit" recordId="rec_001" />
        </MemoryRouter>,
      )
    }
    await screen.findByRole('group', { name: '编辑布局' })
    await act(async () => { finishAllocation?.() })
    expect(api.captureEvidencePreview).not.toHaveBeenCalled()
    if (changed === 'route') return

    await openMaterials()
    fireEvent.click(within(screen.getByRole('dialog', { name: '材料与证据采集' })).getByRole('button', { name: '采集证据' }))
    await screen.findByLabelText('来源')
    await waitFor(() => expect(finishSources).toBeTypeOf('function'))
    expect(screen.getByRole('button', { name: '生成预览' })).toBeDisabled()
    await act(async () => { finishSources?.() })
    await waitFor(() => expect(screen.getByLabelText('来源')).toHaveValue('monitoring_instance/mi_alpha'))
    expect(screen.getByRole('button', { name: '生成预览' })).toBeEnabled()
    fireEvent.click(await readyCaptureButton())
    await waitFor(() => expect(api.createRecordAllocation).toHaveBeenCalledTimes(2))
    await waitFor(() => expect(api.captureEvidencePreview).toHaveBeenCalledTimes(1))
    await screen.findByRole('region', { name: '证据预览' })
    expect(api.createRecordAllocation).toHaveBeenCalledTimes(2)
    expect(api.createRecordAllocation.mock.calls[1]?.[1]).not.toBe(api.createRecordAllocation.mock.calls[0]?.[1])
    expect(api.captureEvidencePreview).toHaveBeenCalledWith(expect.objectContaining({ record_id: NEW_RECORD_ID }), expect.any(AbortSignal))
  })

  it('shows a published capture once, as saved, even before the publish finishes', async () => {
    const existingDraft = { ...draftFixture(), record_id: 'rec_001', base_revision_id: 'rrv_001' }
    api.getRecord
      .mockResolvedValueOnce(recordDetailFixture({ current: recordRevisionFixture({ evidence_snapshot_ids: ['evs_old'] }) }))
      .mockResolvedValue(recordDetailFixture({
        current_revision_id: 'rrv_002',
        current: recordRevisionFixture({ revision_id: 'rrv_002', evidence_snapshot_ids: ['evs_old', 'evs_new_1'] }),
      }))
    api.getEvidenceSnapshot.mockImplementation((id: string) => Promise.resolve({ title: id === 'evs_old' ? '上周观测' : '本次观测', kind: 'monitoring.host' }))
    api.getAttachmentMetadata.mockRejectedValue(new Error('unavailable'))
    api.createRecordDraft.mockResolvedValue(existingDraft)
    api.patchRecordDraft.mockResolvedValue(existingDraft)
    let releaseBuffer: () => void = () => undefined
    // 修订写入后才拦住缓冲删除：保存草稿时的删除照常放行。
    api.createRecordRevision.mockImplementation(() => {
      bufferGate.hold = new Promise((resolve) => { releaseBuffer = resolve })
      return Promise.resolve({ record_id: 'rec_001' })
    })
    vpsApi.listVPSMonitoringInstances.mockResolvedValue([{ monitoring_instance_id: 'mi_alpha', display_name: 'Alpha 监控' }])
    mockCapturePreviews()
    render(
      <MemoryRouter initialEntries={['/records/rec_001/edit']}>
        <Routes>
          <Route path="/records/:recordId/edit" element={<WorkspaceByRecordId mode="edit" />} />
        </Routes>
      </MemoryRouter>,
    )
    try {
      await openMaterials()
      fireEvent.click(within(screen.getByRole('dialog', { name: '材料与证据采集' })).getByRole('button', { name: '采集证据' }))
      await waitFor(() => expect(screen.getByLabelText('来源')).toHaveDisplayValue('VPS Alpha · Alpha 监控'))
      fireEvent.click(screen.getByRole('button', { name: '生成预览' }))
      fireEvent.click(within(await screen.findByRole('region', { name: '证据预览' })).getByRole('button', { name: '加入记录' }))

      fireEvent.click(screen.getByRole('button', { name: '关闭' }))
      await publishRecord()
      await waitFor(() => expect(api.getRecord).toHaveBeenCalledTimes(2))
      await openMaterials()
      const materials = screen.getByRole('dialog', { name: '材料与证据采集' })
      // 新修订已带回这份快照：它只作为已保存证据出现一次，不再是“待保存”。
      expect(await within(materials).findByText('主机监控 · 本次观测')).toBeInTheDocument()
      expect(within(materials).queryByText('待保存')).not.toBeInTheDocument()
      expect(within(materials).queryByRole('button', { name: '移除主机监控 · VPS Alpha · Alpha 监控' })).not.toBeInTheDocument()
    } finally {
      releaseBuffer()
      bufferGate.hold = null
    }
  })

  it('locks pending evidence while a publish is in flight', async () => {
    const existingDraft = { ...draftFixture(), record_id: 'rec_001', base_revision_id: 'rrv_001' }
    api.getRecord.mockResolvedValue(recordDetailFixture())
    api.getAttachmentMetadata.mockRejectedValue(new Error('unavailable'))
    api.createRecordDraft.mockResolvedValue(existingDraft)
    api.patchRecordDraft.mockResolvedValue(existingDraft)
    let releasePublish: () => void = () => undefined
    api.createRecordRevision.mockImplementation(() => new Promise((resolve) => {
      releasePublish = () => resolve({ record_id: 'rec_001' })
    }))
    vpsApi.listVPSMonitoringInstances.mockResolvedValue([{ monitoring_instance_id: 'mi_alpha', display_name: 'Alpha 监控' }])
    mockCapturePreviews()
    render(
      <MemoryRouter initialEntries={['/records/rec_001/edit']}>
        <Routes>
          <Route path="/records/:recordId/edit" element={<WorkspaceByRecordId mode="edit" />} />
        </Routes>
      </MemoryRouter>,
    )
    await openMaterials()
    fireEvent.click(within(screen.getByRole('dialog', { name: '材料与证据采集' })).getByRole('button', { name: '采集证据' }))
    await waitFor(() => expect(screen.getByLabelText('来源')).toHaveDisplayValue('VPS Alpha · Alpha 监控'))
    fireEvent.click(screen.getByRole('button', { name: '生成预览' }))
    fireEvent.click(within(await screen.findByRole('region', { name: '证据预览' })).getByRole('button', { name: '加入记录' }))
    fireEvent.click(screen.getByRole('button', { name: '关闭' }))

    await publishRecord()
    await waitFor(() => expect(api.createRecordRevision).toHaveBeenCalledTimes(1))
    await openMaterials()
    const materials = screen.getByRole('dialog', { name: '材料与证据采集' })
    // 已随这次发布提交的证据不能移除，新预览也不能加入。
    expect(within(materials).getByRole('button', { name: '移除主机监控 · VPS Alpha · Alpha 监控' })).toBeDisabled()
    fireEvent.click(within(materials).getByRole('button', { name: '采集证据' }))
    await waitFor(() => expect(screen.getByLabelText('来源')).toHaveDisplayValue('VPS Alpha · Alpha 监控'))
    fireEvent.click(screen.getByRole('button', { name: '生成预览' }))
    expect(within(await screen.findByRole('region', { name: '证据预览' })).getByRole('button', { name: '加入记录' })).toBeDisabled()

    releasePublish()
    await waitFor(() => expect(within(materials).queryByText('待保存')).not.toBeInTheDocument())
    expect(api.createRecordRevision).toHaveBeenCalledTimes(1)
  })

  it('preserves canonical subject return across publish and related read/edit hops', async () => {
    api.createRecordDraft.mockResolvedValue(draftFixture())
    api.createRecord.mockResolvedValue({ record_id: NEW_RECORD_ID })
    api.getRecord.mockResolvedValue(recordDetailFixture())
    const navState = {
      monitoringListHref: '/monitoring?view=abnormal&selected=mi_001',
      return_vps: 'vps_tokyo_origin',
    }
    const subjectReturnQuery = 'return_to=%2Fmonitoring%2Fmi_001%2Frecords'
    render(
      <MemoryRouter
        initialEntries={[{
          pathname: '/records/new',
          search: `?subject=monitoring_instance%3Ami_001%3Aaffected%3Aprimary&${subjectReturnQuery}&foo=1`,
          state: navState,
        }]}
      >
        <Routes>
          <Route path="/records/new" element={<RecordWorkspace mode="new" />} />
          <Route path="/records/:recordId" element={<><LocationProbe testId="record-probe" /><WorkspaceByRecordId mode="read" /></>} />
          <Route path="/records/:recordId/edit" element={<><LocationProbe testId="record-probe" /><WorkspaceByRecordId mode="edit" /></>} />
          <Route path="/monitoring/:monitoringInstanceId/records" element={<LocationProbe testId="subject-probe" />} />
        </Routes>
      </MemoryRouter>,
    )

    fireEvent.change(await screen.findByRole('textbox', { name: '标题' }), { target: { value: '新记录' } })
    await publishRecord()
    await waitFor(() => expect(api.createRecord).toHaveBeenCalledWith(expect.objectContaining({
      draft_id: 'dft_001',
      draft_etag: 'etag-1',
      record_id: NEW_RECORD_ID,
      allocation: expect.objectContaining({ record_id: NEW_RECORD_ID }),
    }), expect.any(String)))

    const published = await screen.findByTestId('record-probe')
    expect(published).toHaveTextContent(`/records/${NEW_RECORD_ID}?${subjectReturnQuery}`)
    expect(published).not.toHaveTextContent('subject=')
    expect(published).not.toHaveTextContent('foo=')
    expect(JSON.parse(published.getAttribute('data-state')!)).toEqual(navState)
    expect(await screen.findByRole('link', { name: '返回主体' })).toHaveAttribute(
      'href',
      '/monitoring/mi_001/records?return_vps=vps_tokyo_origin',
    )
    expect(screen.getByRole('link', { name: '编辑' })).toHaveAttribute(
      'href',
      `/records/${NEW_RECORD_ID}/edit?${subjectReturnQuery}`,
    )

    fireEvent.click(screen.getByRole('link', { name: '编辑' }))
    expect(await screen.findByLabelText('标题')).toHaveValue('Database outage')
    expect(screen.getByTestId('record-probe')).toHaveTextContent(`/records/${NEW_RECORD_ID}/edit?${subjectReturnQuery}`)
    expect(screen.getByRole('link', { name: /返回主体/ })).toHaveAttribute(
      'href',
      '/monitoring/mi_001/records?return_vps=vps_tokyo_origin',
    )
    expect(screen.getByRole('link', { name: '阅读' })).toHaveAttribute(
      'href',
      `/records/${NEW_RECORD_ID}?${subjectReturnQuery}`,
    )

    fireEvent.click(screen.getByRole('link', { name: '阅读' }))
    expect(await screen.findByRole('link', { name: '编辑' })).toBeInTheDocument()
    fireEvent.click(screen.getByRole('link', { name: '返回主体' }))
    expect(screen.getByTestId('subject-probe')).toHaveTextContent('/monitoring/mi_001/records?return_vps=vps_tokyo_origin')
    expect(JSON.parse(screen.getByTestId('subject-probe').getAttribute('data-state')!)).toEqual(navState)
  })

  it.each([
    'https://evil.example/phish',
    '/records/new',
    '/monitoring/mi_001/records?leak=1',
  ])('does not forward invalid return_to %s across publish', async (raw) => {
    api.createRecordDraft.mockResolvedValue(draftFixture())
    api.createRecord.mockResolvedValue({ record_id: NEW_RECORD_ID })
    api.getRecord.mockResolvedValue(recordDetailFixture())
    render(
      <MemoryRouter
        initialEntries={[{
          pathname: '/records/new',
          search: `?subject=monitoring_instance%3Ami_001%3Aaffected%3Aprimary&return_to=${encodeURIComponent(raw)}&foo=1`,
          state: {
            monitoringListHref: '/monitoring?view=abnormal&selected=mi_001',
            return_vps: 'vps_tokyo_origin',
          },
        }]}
      >
        <Routes>
          <Route path="/records/new" element={<RecordWorkspace mode="new" />} />
          <Route path="/records/:recordId" element={<><LocationProbe testId="record-probe" /><WorkspaceByRecordId mode="read" /></>} />
        </Routes>
      </MemoryRouter>,
    )

    expect(screen.queryByRole('link', { name: /返回主体/ })).not.toBeInTheDocument()
    fireEvent.change(await screen.findByRole('textbox', { name: '标题' }), { target: { value: '新记录' } })
    await publishRecord()
    await waitFor(() => expect(api.createRecord).toHaveBeenCalled())

    const published = await screen.findByTestId('record-probe')
    expect(published).toHaveTextContent(`/records/${NEW_RECORD_ID}`)
    expect(published).not.toHaveTextContent('return_to=')
    expect(published).not.toHaveTextContent('foo=')
    expect(published).not.toHaveTextContent('subject=')
    expect(published.textContent).not.toContain(raw)
    expect(await screen.findByRole('heading', { name: 'Database outage' })).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: /返回主体/ })).not.toBeInTheDocument()
    expect(screen.getByRole('link', { name: '编辑' })).toHaveAttribute('href', `/records/${NEW_RECORD_ID}/edit`)
  })

  it('shows trash actions only for the matching lifecycle and server capability', async () => {
    const active = recordDetailFixture({ capabilities: { read: true, update: true, draft: true, archive: true, restore: false, permanent_delete: false, trash: true } })
    const trashed = recordDetailFixture({ lifecycle: 'trashed', lock_version: active.lock_version + 1, capabilities: { read: true, update: false, draft: false, archive: false, restore: false, permanent_delete: false, restore_from_trash: true } })
    api.getRecord.mockResolvedValueOnce(active).mockResolvedValueOnce(trashed)
    api.trashRecord.mockResolvedValue({})
    render(<MemoryRouter initialEntries={['/records/rec_001']}><Routes><Route path="/records/:recordId" element={<RecordDetailPage />} /></Routes></MemoryRouter>)
    fireEvent.click(await screen.findByRole('button', { name: '更多记录操作' }))
    expect(screen.getByRole('menuitem', { name: '归档' })).toBeInTheDocument()
    fireEvent.click(screen.getByRole('menuitem', { name: '移入回收站' }))
    fireEvent.click(within(screen.getByRole('alertdialog', { name: '移入回收站' })).getByRole('button', { name: '确认移入回收站' }))
    await waitFor(() => expect(screen.queryByRole('link', { name: '编辑' })).not.toBeInTheDocument())
    fireEvent.click(screen.getByRole('button', { name: '更多记录操作' }))
    expect(screen.getByRole('menuitem', { name: '从回收站恢复' })).toBeInTheDocument()
    expect(screen.queryByRole('menuitem', { name: '归档' })).not.toBeInTheDocument()
  })

  it.each([true, false])('focuses the trash action or heading after restore (trash capability: %s)', async (canTrash) => {
    const trashed = recordDetailFixture({ lifecycle: 'trashed', capabilities: { read: true, update: false, draft: false, archive: false, restore: false, permanent_delete: false, restore_from_trash: true } })
    const active = recordDetailFixture({ capabilities: { read: true, update: true, draft: true, archive: true, restore: false, permanent_delete: false, trash: canTrash } })
    api.getRecord.mockResolvedValueOnce(trashed).mockResolvedValueOnce(active)
    api.restoreRecordFromTrash.mockResolvedValue({})
    render(<MemoryRouter initialEntries={['/records/rec_001']}><Routes><Route path="/records/:recordId" element={<RecordDetailPage />} /></Routes></MemoryRouter>)
    const menu = await screen.findByRole('button', { name: '更多记录操作' })
    fireEvent.click(menu)
    fireEvent.click(screen.getByRole('menuitem', { name: '从回收站恢复' }))
    fireEvent.click(within(screen.getByRole('alertdialog', { name: '从回收站恢复' })).getByRole('button', { name: '确认恢复' }))
    await waitFor(() => expect(menu).toHaveFocus())
    fireEvent.click(menu)
    expect(Boolean(screen.queryByRole('menuitem', { name: '移入回收站' }))).toBe(canTrash)
  })

  it('keeps its own permanent deletion status visible after the issued cleanup clears the record content', async () => {
    authOwner.userId = 'usr_deletioncleanup'
    const store = memoryDraftBufferStore()
    bufferGate.store = store
    api.getRecord.mockResolvedValue(recordDetailFixture({
      lifecycle: 'trashed',
      capabilities: { read: true, update: false, draft: false, archive: false, restore: false, permanent_delete: true, restore_from_trash: true },
    }))
    api.previewRecordPermanentDeletion.mockResolvedValue({
      reservation_id: 'drs_cleanup', deletion_request_token: 'drt1_cleanup', expires_at: new Date(Date.now() + 600_000).toISOString(),
      online_purge_scopes: ['record_core'], surviving_copies: [], completion_scope: 'online_only',
      backup_inventory: { availability: 'unavailable', managed_backup: null },
    })
    const deferred = Promise as PromiseConstructor & { withResolvers: <T>() => { promise: Promise<T>; resolve: (value: T) => void } }
    const accepted = deferred.withResolvers<{ operation_id: string; state: 'online_purging' }>()
    api.executeRecordPermanentDeletion.mockReturnValue(accepted.promise)
    api.getRecordDeletionOperation.mockResolvedValue({ operation_id: 'rpo_cleanup', state: 'online_purged' })
    render(<MemoryRouter initialEntries={['/records/rec_001']}><Routes><Route path="/records/:recordId" element={<RecordDetailPage />} /></Routes></MemoryRouter>)

    fireEvent.click(await screen.findByRole('button', { name: '更多记录操作' }))
    fireEvent.click(screen.getByRole('menuitem', { name: '永久删除…' }))
    const dialog = screen.getByRole('alertdialog', { name: '永久删除记录' })
    fireEvent.click(within(dialog).getByRole('button', { name: '获取删除预览' }))
    fireEvent.click(await within(dialog).findByRole('checkbox', { name: '我已了解这条记录将从在线系统永久删除' }))
    fireEvent.click(within(dialog).getByRole('button', { name: '确认永久删除' }))
    expect(within(dialog).getByText('正在提交删除请求…')).toBeInTheDocument()

    // 服务端签发删除时同时写入浏览器清理事件；它可能先于确认响应到达本页。
    await act(async () => { await applyRecordClientCleanup(store, 'usr_deletioncleanup', 'browser_deletion', {
      version: 1, cursor: '1', operation_id: 'rpo_cleanup', record_id: 'rec_001',
      cleanup_epoch: '1', scopes: ['markdown_draft_buffer', 'markdown_workspace'],
    }) })
    expect(screen.queryByText('Database outage')).not.toBeInTheDocument()
    expect(document.querySelector('.record-reading')).toBeNull()
    expect(screen.getByText('记录不存在或不可访问。')).toBeInTheDocument()
    expect(screen.getByRole('alertdialog', { name: '永久删除记录' })).toBe(dialog)
    expect(within(dialog).queryByText('Database outage')).not.toBeInTheDocument()
    expect(within(dialog).getByText('rec_001')).toBeInTheDocument()
    expect(within(dialog).getByText('正在提交删除请求…')).toBeInTheDocument()

    await act(async () => { accepted.resolve({ operation_id: 'rpo_cleanup', state: 'online_purging' }) })
    expect(within(dialog).getByText(/正在在线删除/)).toBeInTheDocument()
    expect(await within(dialog).findByText(/已从在线系统删除/, undefined, { timeout: 4_000 })).toBeInTheDocument()
    expect(api.executeRecordPermanentDeletion).toHaveBeenCalledTimes(1)
    expect(api.getRecordDeletionOperation).toHaveBeenCalledWith('rpo_cleanup', expect.any(AbortSignal))
    expect(document.body.textContent).not.toContain('drt1_cleanup')
  })

  it('returns to the parked trash review with its resume state only when opened from the trash page', async () => {
    api.getRecord.mockResolvedValue(recordDetailFixture({ lifecycle: 'trashed' }))
    render(
      <MemoryRouter initialEntries={[{ pathname: '/records/rec_001', state: recordTrashInspectState('/records/trash?review=activation', 'resume_1') }]}>
        <Routes>
          <Route path="/records/trash" element={<LocationProbe testId="trash-probe" />} />
          <Route path="/records/:recordId" element={<WorkspaceByRecordId mode="read" />} />
        </Routes>
      </MemoryRouter>,
    )
    fireEvent.click(await screen.findByRole('link', { name: /返回回收站审阅/ }))
    const probe = await screen.findByTestId('trash-probe')
    expect(probe).toHaveTextContent('/records/trash?review=activation')
    expect(JSON.parse(probe.getAttribute('data-state') ?? 'null')).toEqual({ recordTrashResume: 'resume_1' })
  })

  it('does not offer a trash review return without trash navigation state', async () => {
    api.getRecord.mockResolvedValue(recordDetailFixture({ lifecycle: 'trashed' }))
    render(<MemoryRouter initialEntries={[{ pathname: '/records/rec_001', state: { recordTrashReturn: { path: '/elsewhere', resume: 'x' } } }]}><Routes><Route path="/records/:recordId" element={<RecordDetailPage />} /></Routes></MemoryRouter>)
    expect(await screen.findByRole('heading', { name: 'Database outage' })).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: '返回回收站审阅' })).not.toBeInTheDocument()
  })

  it('does not offer trash actions when older or denying detail omits the capability', async () => {
    api.getRecord.mockResolvedValue(recordDetailFixture({ lifecycle: 'trashed', capabilities: { read: true, update: false, draft: false, archive: false, restore: false, permanent_delete: false } }))
    render(<MemoryRouter initialEntries={['/records/rec_001']}><Routes><Route path="/records/:recordId" element={<RecordDetailPage />} /></Routes></MemoryRouter>)
    expect(await screen.findByRole('heading', { name: 'Database outage' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '从回收站恢复' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '移入回收站' })).not.toBeInTheDocument()
  })

  it('keeps a trashed historical revision readable without restore or collaboration controls', async () => {
    api.getRecord.mockResolvedValue(recordDetailFixture({
      lifecycle: 'trashed',
      capabilities: { read: true, update: false, draft: false, archive: false, restore: false, permanent_delete: false },
    }))
    api.getRecordRevision.mockResolvedValue(recordRevisionFixture())
    render(<MemoryRouter initialEntries={['/records/rec_001/revisions/rrv_001']}><Routes><Route path="/records/:recordId/revisions/:revisionId" element={<RecordRevisionPage />} /></Routes></MemoryRouter>)
    expect(await screen.findByRole('heading', { name: 'Database outage' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '恢复为新修订' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '发布' })).not.toBeInTheDocument()
    expect(collab.listRecordActions).not.toHaveBeenCalled()
    expect(collab.listRecordComments).not.toHaveBeenCalled()
  })

  it('keeps canonical subject return after restoring a historical revision', async () => {
    api.getRecord.mockResolvedValue(recordDetailFixture({
      current_revision_id: 'rrv_002',
      current: recordRevisionFixture({ revision_id: 'rrv_002', title: 'current' }),
    }))
    api.getRecordRevision.mockResolvedValue(recordRevisionFixture())
    api.restoreRecordRevision.mockResolvedValue(recordDetailFixture())
    const navState = {
      monitoringListHref: '/monitoring?view=abnormal&selected=mi_001',
      return_vps: 'vps_tokyo_origin',
    }
    const subjectReturnQuery = 'return_to=%2Fmonitoring%2Fmi_001%2Frecords'
    render(
      <MemoryRouter
        initialEntries={[{
          pathname: '/records/rec_001/revisions/rrv_001',
          search: `?${subjectReturnQuery}`,
          state: navState,
        }]}
      >
        <Routes>
          <Route path="/records/:recordId/revisions/:revisionId" element={<RecordRevisionPage />} />
          <Route path="/records/:recordId" element={<><LocationProbe testId="record-probe" /><WorkspaceByRecordId mode="read" /></>} />
          <Route path="/monitoring/:monitoringInstanceId/records" element={<LocationProbe testId="subject-probe" />} />
        </Routes>
      </MemoryRouter>,
    )

    expect(await screen.findByRole('link', { name: '当前版本' })).toHaveAttribute(
      'href',
      `/records/rec_001?${subjectReturnQuery}`,
    )
    await restoreRevision()
    await waitFor(() => expect(api.restoreRecordRevision).toHaveBeenCalled())

    const published = await screen.findByTestId('record-probe')
    expect(published).toHaveTextContent(`/records/rec_001?${subjectReturnQuery}`)
    expect(JSON.parse(published.getAttribute('data-state')!)).toEqual(navState)
    expect(await screen.findByRole('link', { name: '返回主体' })).toHaveAttribute(
      'href',
      '/monitoring/mi_001/records?return_vps=vps_tokyo_origin',
    )
    fireEvent.click(screen.getByRole('link', { name: '返回主体' }))
    expect(screen.getByTestId('subject-probe')).toHaveTextContent('/monitoring/mi_001/records?return_vps=vps_tokyo_origin')
    expect(JSON.parse(screen.getByTestId('subject-probe').getAttribute('data-state')!)).toEqual(navState)
  })

  it('offers a return link to the records list when no subject return is provided and edits primary subject kind, tags, and occurred_at', async () => {
    api.getRecord.mockResolvedValue(recordDetailFixture({
      current: recordRevisionFixture({
        subjects: [
          {
            registry_version: 1,
            kind: 'vps',
            role: 'context',
            source_id: 'vps_secondary',
            primary: false,
            identity: { display_name: 'Secondary' },
          },
          {
            registry_version: 1,
            kind: 'target',
            role: 'affected',
            source_id: 'tgt_primary',
            primary: true,
            identity: { display_name: 'Primary Target' },
          },
        ],
        tags: ['network, edge', '网络，边缘'],
        occurred_at: '2026-08-03T12:30:00Z',
      }),
    }))
    api.createRecordDraft.mockResolvedValue({ ...draftFixture(), record_id: 'rec_001', base_revision_id: 'rrv_001' })
    vpsApi.listMonitoringInstances.mockResolvedValue([{ monitoring_instance_id: 'mi_900', display_name: '实例九' }])

    render(
      <MemoryRouter initialEntries={['/records/rec_001/edit']}>
        <Routes>
          <Route path="/records/:recordId/edit" element={<WorkspaceByRecordId mode="edit" />} />
        </Routes>
      </MemoryRouter>,
    )

    expect(await screen.findByRole('link', { name: /返回详情/ })).toHaveAttribute('href', '/records/rec_001')
    expect(screen.getByLabelText('主体')).toHaveTextContent('Primary Target')
    expect(screen.getByText('#network, edge')).toBeInTheDocument()
    expect(screen.getByText('#网络，边缘')).toBeInTheDocument()
    expect(vpsApi.listMonitoringInstances).not.toHaveBeenCalled()
    expect(vpsApi.listTargets).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('button', { name: /发生时间/ }))
    const occurredInput = screen.getByLabelText('发生时间') as HTMLInputElement
    expect(occurredInput.value).toMatch(/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}$/)

    const publish = screen.getByRole('button', { name: '发布' })
    fireEvent.click(screen.getByLabelText('主体'))
    expect(publish).toHaveAttribute('aria-disabled', 'true')
    expect(vpsApi.listMonitoringInstances).not.toHaveBeenCalled()
    fireEvent.change(screen.getByLabelText('主体类型'), { target: { value: 'monitoring_instance' } })
    const target = await screen.findByLabelText('目标主体')
    expect(screen.getByRole('button', { name: '确认更换主体' })).toBeDisabled()
    fireEvent.change(target, { target: { value: 'mi_900' } })
    fireEvent.click(screen.getByRole('button', { name: '确认更换主体' }))
    fireEvent.change(screen.getByLabelText('添加标签'), { target: { value: 'disk, io，queue' } })
    fireEvent.keyDown(screen.getByLabelText('添加标签'), { key: 'Enter' })
    fireEvent.click(screen.getByRole('button', { name: /发生时间/ }))
    fireEvent.change(screen.getByLabelText('发生时间'), { target: { value: '2026-08-04T09:15' } })

    fireEvent.click(screen.getByRole('button', { name: '保存草稿' }))
    await waitFor(() => expect(api.createRecordDraft).toHaveBeenCalled())
    const savedPayload = api.createRecordDraft.mock.calls[0]?.[0].payload
    expect(savedPayload.subjects).toEqual([
      expect.objectContaining({ source_id: 'vps_secondary', primary: false }),
      expect.objectContaining({ kind: 'monitoring_instance', source_id: 'mi_900', role: 'affected', primary: true }),
    ])
    expect(savedPayload.tags).toEqual(['network, edge', '网络，边缘', 'disk, io，queue'])
    expect(savedPayload.occurred_at).toBe(new Date('2026-08-04T09:15').toISOString())
  })

  it('keeps the original subject through cancellation and invalidates selection when kind changes', async () => {
    api.getRecord.mockResolvedValue(recordDetailFixture())
    api.createRecordDraft.mockResolvedValue({ ...draftFixture(), record_id: 'rec_001', base_revision_id: 'rrv_001' })
    vpsApi.listTargets.mockResolvedValue([{ target_id: 'tgt_1', name: '目标甲', host: 'example.test' }])
    vpsApi.listMonitoringInstances.mockResolvedValue([{ monitoring_instance_id: 'mi_1', display_name: '实例甲' }])
    render(<MemoryRouter><RecordWorkspace mode="edit" recordId="rec_001" /></MemoryRouter>)
    await screen.findByLabelText('标题')
    fireEvent.click(screen.getByLabelText('主体'))
    fireEvent.change(screen.getByLabelText('主体类型'), { target: { value: 'target' } })
    fireEvent.change(await screen.findByLabelText('目标主体'), { target: { value: 'tgt_1' } })
    expect(screen.getByRole('button', { name: '确认更换主体' })).toBeEnabled()
    fireEvent.change(screen.getByLabelText('主体类型'), { target: { value: 'monitoring_instance' } })
    expect(screen.getByRole('button', { name: '确认更换主体' })).toBeDisabled()
    expect(await screen.findByLabelText('目标主体')).toHaveValue('')
    fireEvent.click(screen.getByRole('button', { name: '取消' }))
    expect(api.createRecordDraft).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('button', { name: '保存草稿' }))
    await waitFor(() => expect(api.createRecordDraft).toHaveBeenCalled())
    expect(api.createRecordDraft.mock.calls[0]?.[0].payload.subjects).toEqual(recordDetailFixture().current.subjects.map(({ registry_version, kind, role, source_id, primary }) => ({ registry_version, kind, role, source_id, primary })))
  })

  it('requires a fresh catalog after switching away and back before either read settles', async () => {
    const deferred = Promise as PromiseConstructor & { withResolvers: <T>() => { promise: Promise<T>; resolve: (value: T) => void } }
    const middle = deferred.withResolvers<{ monitoring_instance_id: string; display_name: string }[]>()
    const fresh = deferred.withResolvers<{ target_id: string; name: string; host: string }[]>()
    api.getRecord.mockResolvedValue(recordDetailFixture())
    vpsApi.listTargets.mockResolvedValueOnce([{ target_id: 'tgt_old', name: '旧目标', host: 'old.test' }]).mockReturnValueOnce(fresh.promise)
    vpsApi.listMonitoringInstances.mockReturnValueOnce(middle.promise)
    render(<MemoryRouter><RecordWorkspace mode="edit" recordId="rec_001" /></MemoryRouter>)
    await screen.findByLabelText('标题')
    fireEvent.click(screen.getByLabelText('主体'))
    fireEvent.change(screen.getByLabelText('主体类型'), { target: { value: 'target' } })
    fireEvent.change(await screen.findByLabelText('目标主体'), { target: { value: 'tgt_old' } })
    expect(screen.getByRole('button', { name: '确认更换主体' })).toBeEnabled()
    fireEvent.change(screen.getByLabelText('主体类型'), { target: { value: 'monitoring_instance' } })
    fireEvent.change(screen.getByLabelText('主体类型'), { target: { value: 'target' } })
    expect(screen.getByLabelText('目标主体')).toHaveAttribute('aria-busy', 'true')
    expect(screen.queryByRole('option', { name: '旧目标' })).not.toBeInTheDocument()
    expect(screen.getByLabelText('目标主体')).toBeDisabled()
    const confirm = screen.getByRole('button', { name: '确认更换主体' })
    expect(confirm).toBeDisabled()
    fireEvent.click(confirm)
    fireEvent.keyDown(confirm, { key: 'Enter', code: 'Enter' })
    expect(screen.getByRole('dialog', { name: '更换主体' })).toBeInTheDocument()
    await act(async () => { middle.resolve([{ monitoring_instance_id: 'mi_late', display_name: '迟到实例' }]) })
    expect(screen.queryByRole('option', { name: '迟到实例' })).not.toBeInTheDocument()
    expect(confirm).toBeDisabled()
    await act(async () => { fresh.resolve([{ target_id: 'tgt_new', name: '新目标', host: 'new.test' }]) })
    expect(await screen.findByRole('option', { name: '新目标' })).toBeInTheDocument()
    expect(screen.queryByRole('option', { name: '旧目标' })).not.toBeInTheDocument()
    expect(confirm).toBeDisabled()
    fireEvent.change(screen.getByLabelText('目标主体'), { target: { value: 'tgt_new' } })
    expect(confirm).toBeEnabled()
  })

  it('validates each new tag and removes only the selected existing tag', async () => {
    api.getRecord.mockResolvedValue(recordDetailFixture({ current: recordRevisionFixture({ tags: ['network, edge', '网络，边缘'] }) }))
    api.createRecordDraft.mockResolvedValue({ ...draftFixture(), record_id: 'rec_001', base_revision_id: 'rrv_001' })
    render(<MemoryRouter><RecordWorkspace mode="edit" recordId="rec_001" /></MemoryRouter>)
    const input = await screen.findByLabelText('添加标签')
    fireEvent.keyDown(input, { key: 'Enter' })
    expect(screen.getByText('标签不能为空')).toBeInTheDocument()
    fireEvent.change(input, { target: { value: ' NETWORK, EDGE ' } })
    fireEvent.keyDown(input, { key: 'Enter' })
    expect(screen.getByText('标签已存在')).toBeInTheDocument()
    fireEvent.change(input, { target: { value: '😀'.repeat(65) } })
    fireEvent.keyDown(input, { key: 'Enter' })
    expect(screen.getByText('标签不能超过 64 个字符')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '移除标签 网络，边缘' }))
    fireEvent.change(input, { target: { value: 'new，tag' } })
    fireEvent.keyDown(input, { key: 'Enter' })
    fireEvent.click(screen.getByRole('button', { name: '保存草稿' }))
    await waitFor(() => expect(api.createRecordDraft).toHaveBeenCalled())
    expect(api.createRecordDraft.mock.calls[0]?.[0].payload.tags).toEqual(['network, edge', 'new，tag'])
  })

  it('ignores an outdated catalog and prevents a duplicate subject tuple', async () => {
    const secondary = { registry_version: 1, kind: 'target' as const, role: 'affected' as const, source_id: 'tgt_1', primary: false, identity: { display_name: '目标甲' } }
    api.getRecord.mockResolvedValue(recordDetailFixture({ current: recordRevisionFixture({ subjects: [recordRevisionFixture().subjects[0]!, secondary] }) }))
    const deferred = Promise as PromiseConstructor & { withResolvers: <T>() => { promise: Promise<T>; resolve: (value: T) => void } }
    const oldCatalog = deferred.withResolvers<{ target_id: string; name: string; host: string }[]>()
    vpsApi.listTargets.mockReturnValueOnce(oldCatalog.promise)
    vpsApi.listMonitoringInstances.mockResolvedValue([{ monitoring_instance_id: 'mi_1', display_name: '实例甲' }])
    render(<MemoryRouter><RecordWorkspace mode="edit" recordId="rec_001" /></MemoryRouter>)
    await screen.findByLabelText('标题')
    fireEvent.click(screen.getByLabelText('主体'))
    fireEvent.change(screen.getByLabelText('主体类型'), { target: { value: 'target' } })
    fireEvent.change(screen.getByLabelText('主体类型'), { target: { value: 'monitoring_instance' } })
    expect(await screen.findByLabelText('目标主体')).toHaveValue('')
    await act(async () => { oldCatalog.resolve([{ target_id: 'tgt_1', name: '目标甲', host: 'example.test' }]) })
    expect(screen.queryByRole('option', { name: '目标甲' })).not.toBeInTheDocument()
    vpsApi.listTargets.mockResolvedValue([{ target_id: 'tgt_1', name: '目标甲', host: 'example.test' }])
    fireEvent.change(screen.getByLabelText('主体类型'), { target: { value: 'target' } })
    await screen.findByRole('option', { name: '目标甲' })
    fireEvent.change(screen.getByLabelText('目标主体'), { target: { value: 'tgt_1' } })
    expect(screen.getByText('该主体和关联角色已存在。')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '确认更换主体' })).toBeDisabled()
  })
})
