import { render, screen } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { describe, expect, it, vi } from 'vitest'

import { RecordNewPage } from './RecordNewPage'
import type * as DraftBuffers from './draftBuffer'

vi.mock('./draftBuffer', async (importOriginal) => {
  const actual = await importOriginal<typeof DraftBuffers>()
  return { ...actual, openIndexedDBDraftBuffer: () => actual.memoryDraftBufferStore() }
})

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
    useAuth: () => auth,
  }
})

vi.mock('../../lib/recordsApi', () => ({
  getRecord: vi.fn(),
  getRecordRevision: vi.fn(),
  createRecordDraft: vi.fn(),
  patchRecordDraft: vi.fn(),
  createRecord: vi.fn(),
  createRecordRevision: vi.fn(),
  restoreRecordRevision: vi.fn(),
  listRecordDrafts: vi.fn().mockResolvedValue({ items: [] }),
  getRecordDraft: vi.fn(),
  createAttachmentUpload: vi.fn(),
  uploadAttachmentContent: vi.fn(),
  completeAttachmentUpload: vi.fn(),
  getAttachmentMetadata: vi.fn(),
  getAttachmentContent: vi.fn(),
  captureEvidencePreview: vi.fn(),
  getEvidenceSnapshot: vi.fn(),
}))

describe('RecordNewPage', () => {
  it('renders the new record workspace without loading an existing record', async () => {
    render(<MemoryRouter><RecordNewPage /></MemoryRouter>)
    expect(await screen.findByRole('heading', { name: '新建记录' })).toBeInTheDocument()
    expect(await screen.findByLabelText('标题')).toBeInTheDocument()
    expect(screen.getByLabelText('Markdown 源文')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '发布' })).toHaveAttribute('aria-disabled', 'true')
    expect(screen.getByLabelText('主体')).toHaveTextContent('选择主体')
  })

  it('preselects the subject carried by the existing new-record codec', async () => {
    render(
      <MemoryRouter initialEntries={['/records/new?subject=vps%3Avps_001%3Aaffected%3Aprimary&return_to=%2Fvps%2Fvps_001%2Factivity']}>
        <Routes>
          <Route path="/records/new" element={<RecordNewPage />} />
        </Routes>
      </MemoryRouter>,
    )
    expect(await screen.findByLabelText('主体')).toHaveTextContent('VPS · vps_001')
    expect(screen.getByRole('link', { name: /返回主体/ })).toHaveAttribute('href', '/vps/vps_001/activity')
  })

  it('ignores a non-canonical return_to', async () => {
    render(
      <MemoryRouter initialEntries={['/records/new?return_to=%2Frecords%2Fnew']}>
        <Routes>
          <Route path="/records/new" element={<RecordNewPage />} />
        </Routes>
      </MemoryRouter>,
    )
    await screen.findByRole('heading', { name: '新建记录' })
    expect(screen.queryByRole('link', { name: '返回主体' })).not.toBeInTheDocument()
  })
})
