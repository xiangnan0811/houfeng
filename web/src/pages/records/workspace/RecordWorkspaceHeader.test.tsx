import { render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import * as authContext from '../../../lib/auth-context'
import type { RecordWorkspaceState } from '../hooks/useRecordDraft'
import { emptyRecordDraftPayload, payloadFromRevision, recordDetailFixture, recordRevisionFixture } from '../testFixtures'
import { RecordWorkspaceHeader } from './RecordWorkspaceHeader'

function workspaceState(overrides: Partial<RecordWorkspaceState>): RecordWorkspaceState {
  return {
    status: 'ready',
    mode: 'read',
    payload: emptyRecordDraftPayload('usr_1'),
    record: null,
    revision: null,
    draft: null,
    dirty: false,
    saving: false,
    publishing: false,
    publicationPending: false,
    message: '',
    conflictPayload: null,
    conflictServer: null,
    publishedRecordId: null,
    restoredToRecordId: null,
    lifecycle: null,
    ...overrides,
  }
}

function renderHeader(state: RecordWorkspaceState, extra: { revisionId?: string } = {}) {
  const callbacks = { onSave: vi.fn(), onPublish: vi.fn(), onDiscardPublication: vi.fn(), onExport: vi.fn(), onImport: vi.fn() }
  render(
    <MemoryRouter>
      <RecordWorkspaceHeader
        state={state}
        recordId="rec_001"
        revisionId={extra.revisionId}
        recordHref={(path) => path}
        subjectReturnHref={null}
        subjectReturnState={null}
        ownerLabel="值班"
        {...callbacks}
      />
    </MemoryRouter>,
  )
  return callbacks
}

describe('RecordWorkspaceHeader', () => {
  beforeEach(() => {
    vi.spyOn(authContext, 'useAuth').mockReturnValue({
      user: {
        user_id: 'u1',
        username: 'admin',
        role: 'admin',
        display_name: '',
        runtime_capabilities: { records: true, comparison: true, portability: true },
        management_capabilities: { access: false },
      },
      loading: false,
      status: 'ready',
      error: null,
      login: vi.fn(),
      logout: vi.fn(),
      refresh: vi.fn(),
      retry: vi.fn(),
    })
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('shows identity facts without draft status or a self link while reading', () => {
    const record = recordDetailFixture({
      current: recordRevisionFixture({ record_type: 'troubleshooting', business_status: 'investigating', status_group: 'in_progress', revision_no: 4 }),
    })
    renderHeader(workspaceState({ record, revision: record.current, payload: payloadFromRevision(record.current) }))

    expect(screen.getByRole('heading', { level: 1, name: 'Database outage' })).toBeInTheDocument()
    expect(screen.getByText('排障')).toBeInTheDocument()
    expect(screen.getByText('排查中')).toBeInTheDocument()
    expect(screen.getByText('影响 高')).toHaveClass('tone--alert')
    expect(screen.getByText('VPS · VPS Alpha')).toBeInTheDocument()
    expect(screen.getByText('#4')).toBeInTheDocument()
    expect(screen.queryByText('尚未创建草稿')).not.toBeInTheDocument()
    expect(screen.queryByRole('link', { name: '阅读' })).not.toBeInTheDocument()
    expect(screen.getByRole('link', { name: '编辑' })).toHaveAttribute('href', '/records/rec_001/edit')
    expect(screen.getByRole('button', { name: '导出' })).toBeInTheDocument()
  })

  it('reports draft sync status and commit commands while editing', () => {
    const callbacks = renderHeader(workspaceState({ mode: 'edit', dirty: true, payload: { ...emptyRecordDraftPayload('usr_1'), title: '磁盘告警' } }))
    expect(screen.getByRole('heading', { level: 1, name: '编辑运维记录' })).toBeInTheDocument()
    expect(screen.getByRole('status')).toHaveTextContent('本地未同步')
    expect(screen.getByRole('link', { name: '阅读' })).toHaveAttribute('href', '/records/rec_001')
    screen.getByRole('button', { name: '发布修订' }).click()
    expect(callbacks.onPublish).toHaveBeenCalled()
    expect(screen.queryByRole('button', { name: '导出' })).not.toBeInTheDocument()
  })

  it('disables manual draft saves while publishing after the draft save finishes', () => {
    const callbacks = renderHeader(workspaceState({ mode: 'edit', saving: false, publishing: true }))
    const save = screen.getByRole('button', { name: '保存草稿' })
    expect(save).toBeDisabled()
    save.click()
    expect(callbacks.onSave).not.toHaveBeenCalled()
  })

  it('marks historical revisions and offers current version plus comparison', () => {
    const revision = recordRevisionFixture({ revision_no: 2 })
    renderHeader(workspaceState({
      mode: 'revision',
      revision,
      record: recordDetailFixture(),
      payload: payloadFromRevision(revision),
    }), { revisionId: 'rrv_001' })
    expect(screen.getByText('历史修订 #2')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: '当前版本' })).toHaveAttribute('href', '/records/rec_001')
    expect(screen.getByRole('link', { name: '横向比较' }).getAttribute('href')).toContain('/records/compare')
  })

  it('hides comparison and portability actions when those capabilities are off', () => {
    vi.spyOn(authContext, 'useAuth').mockReturnValue({
      user: {
        user_id: 'u1',
        username: 'admin',
        role: 'admin',
        display_name: '',
        runtime_capabilities: { records: true, comparison: false, portability: false },
        management_capabilities: { access: false },
      },
      loading: false,
      status: 'ready',
      error: null,
      login: vi.fn(),
      logout: vi.fn(),
      refresh: vi.fn(),
      retry: vi.fn(),
    })
    const revision = recordRevisionFixture({ revision_no: 2 })
    renderHeader(workspaceState({
      mode: 'revision',
      revision,
      record: recordDetailFixture(),
      payload: payloadFromRevision(revision),
    }), { revisionId: 'rrv_001' })

    expect(screen.getByText('历史修订 #2')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: '当前版本' })).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: '横向比较' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '导出' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '导入' })).not.toBeInTheDocument()
  })

  it.each([
    ['active', true, true],
    ['trashed', true, true],
    ['archived', true, false],
    ['active', false, false],
  ] as const)('offers permanent deletion for a %s record with capability=%s: %s', (lifecycle, capability, shown) => {
    const record = recordDetailFixture({
      lifecycle,
      capabilities: { read: true, update: false, draft: false, archive: false, restore: false, permanent_delete: capability },
    })
    const onPermanentDelete = vi.fn()
    render(
      <MemoryRouter>
        <RecordWorkspaceHeader
          state={workspaceState({ record, revision: record.current, payload: payloadFromRevision(record.current) })}
          recordId="rec_001"
          recordHref={(path) => path}
          subjectReturnHref={null}
          subjectReturnState={null}
          ownerLabel=""
          onSave={vi.fn()}
          onPublish={vi.fn()}
          onExport={vi.fn()}
          onImport={vi.fn()}
          onPermanentDelete={onPermanentDelete}
        />
      </MemoryRouter>,
    )

    const button = screen.queryByRole('button', { name: '永久删除…' })
    if (!shown) {
      expect(button).not.toBeInTheDocument()
      return
    }
    button!.click()
    expect(onPermanentDelete).toHaveBeenCalledTimes(1)
  })

  it('offers only replay or explicit discard while a new-record publication is unresolved', () => {
    const payload = { ...emptyRecordDraftPayload('usr_1'), title: '待确认的记录标题' }
    const callbacks = renderHeader(workspaceState({ mode: 'new', publicationPending: true, payload, message: '上次发布结果尚未确认' }))

    expect(screen.getByRole('heading', { name: '待确认的记录标题' })).toBeInTheDocument()
    expect(screen.getByLabelText('待确认记录属性')).not.toHaveTextContent('主体')
    expect(screen.getByLabelText('待确认记录属性')).toHaveTextContent('项目内')
    expect(screen.getByRole('status')).toHaveTextContent('发布结果待确认')
    expect(screen.getByRole('button', { name: '保存草稿' })).toBeDisabled()
    const retry = screen.getByRole('button', { name: '重试确认发布' })
    retry.click()
    const discard = screen.getByRole('button', { name: '放弃确认' })
    discard.focus()
    discard.click()
    expect(retry).toHaveFocus()
    expect(callbacks.onPublish).toHaveBeenCalledTimes(1)
    expect(callbacks.onDiscardPublication).toHaveBeenCalledTimes(1)
  })
})
