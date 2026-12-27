import { render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import * as authContext from '../lib/auth-context'
import * as recordsApi from '../lib/recordsApi'
import type { SubjectActivityListResponse } from '../lib/types'
import { parseSubjectActivityRoute } from './records/activity/activityQueryState'
import { SubjectActivityWorkspace } from './SubjectActivityWorkspace'

function mockResponse(overrides: Partial<SubjectActivityListResponse> = {}): SubjectActivityListResponse {
  return {
    subject: {
      kind: 'vps',
      source_id: 'vps_001',
      identity: { display_name: '东京边缘' },
      live_route: '/vps/vps_001',
      status: 'live',
    },
    view: 'activity',
    snapshot_cursor: 'snap',
    freshness: {
      state: 'ready',
      visible_observed_at: null,
      new_items_available: false,
      reason_code: '',
    },
    items: [{
      activity_id: 'act_1',
      event_kind: 'record_created',
      event_at: '2026-08-10T08:00:00Z',
      recorded_at: '2026-08-10T08:00:01Z',
      source_kind: 'record_domain',
      backfilled: false,
      subjects: [],
      presentation: { version: 1, title: '首条记录' },
      record_id: 'rec_001',
      revision_id: 'rrv_001',
    }],
    source_statuses: [],
    ...overrides,
  }
}

describe('SubjectActivityWorkspace', () => {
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

  it('rejects dot segments as sourceId in subject activity routes', () => {
    expect(parseSubjectActivityRoute('/vps/./activity')).toBeNull()
    expect(parseSubjectActivityRoute('/vps/../activity')).toBeNull()
    expect(parseSubjectActivityRoute('/monitoring/../evidence')).toBeNull()
    expect(parseSubjectActivityRoute('/targets/./records')).toBeNull()

    render(
      <MemoryRouter initialEntries={['/vps/../activity']}>
        <Routes>
          <Route path="/vps/:id/activity" element={<SubjectActivityWorkspace view="activity" />} />
        </Routes>
      </MemoryRouter>,
    )

    expect(screen.getByRole('alert')).toHaveTextContent('仅支持 VPS、监控实例与入口探测')
  })

  it('labels backfilled timeline events', async () => {
    const page = mockResponse()
    vi.spyOn(recordsApi, 'listSubjectActivity').mockResolvedValue({
      ...page,
      items: [{ ...page.items[0]!, backfilled: true }],
    })
    render(
      <MemoryRouter initialEntries={['/vps/vps_001/activity']}>
        <Routes><Route path="/vps/:id/activity" element={<SubjectActivityWorkspace view="activity" />} /></Routes>
      </MemoryRouter>,
    )
    expect(await screen.findByText('首条记录')).toBeInTheDocument()
    expect(screen.getByText('回填')).toBeInTheDocument()
  })

  it('announces incompleteness once alongside per-source badges when timeline items are rendered', async () => {
    vi.spyOn(recordsApi, 'listSubjectActivity').mockResolvedValue(mockResponse({
      source_statuses: [
        { source_kind: 'command_audit', state: 'unavailable', reason_code: 'adapter_error' },
      ],
    }))

    render(
      <MemoryRouter initialEntries={['/vps/vps_001/activity']}>
        <Routes>
          <Route path="/vps/:id/activity" element={<SubjectActivityWorkspace view="activity" />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByText(/命令审计：不可用/)).toBeInTheDocument())
    const notices = screen.getAllByRole('status').filter((node) => node.textContent?.includes('部分来源暂不可用'))
    expect(notices).toHaveLength(1)
    expect(notices[0]).toHaveTextContent('部分来源暂不可用，时间线可能不完整')
  })

  it('shows the generic degraded banner when no timeline items are rendered', async () => {
    vi.spyOn(recordsApi, 'listSubjectActivity').mockResolvedValue(mockResponse({
      items: [],
      source_statuses: [
        { source_kind: 'command_audit', state: 'unavailable', reason_code: 'adapter_error' },
      ],
    }))

    render(
      <MemoryRouter initialEntries={['/vps/vps_001/activity']}>
        <Routes>
          <Route path="/vps/:id/activity" element={<SubjectActivityWorkspace view="activity" />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByText(/部分来源暂不可用，时间线可能不完整/)).toBeInTheDocument())
  })

  it('does not mention a nonexistent time range filter in the filtered activity empty state', async () => {
    vi.spyOn(recordsApi, 'listSubjectActivity').mockResolvedValue(mockResponse({ items: [] }))

    render(
      <MemoryRouter initialEntries={['/vps/vps_001/activity?source=command_audit']}>
        <Routes>
          <Route path="/vps/:id/activity" element={<SubjectActivityWorkspace view="activity" />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByText('当前筛选下没有匹配的活动。')).toBeInTheDocument())
    expect(screen.getByRole('button', { name: '清除筛选' })).toBeInTheDocument()
    expect(screen.queryByText(/时间范围/)).not.toBeInTheDocument()
  })

  it('renders comparison entry link in the evidence header', async () => {
    vi.spyOn(recordsApi, 'listSubjectActivity').mockResolvedValue(mockResponse({ view: 'evidence' }))

    render(
      <MemoryRouter initialEntries={['/vps/vps_001/evidence']}>
        <Routes>
          <Route path="/vps/:id/evidence" element={<SubjectActivityWorkspace view="evidence" />} />
        </Routes>
      </MemoryRouter>,
    )

    const compareLink = await screen.findByRole('link', { name: '横向比较' })
    expect(compareLink).toHaveAttribute('href', '/records/compare')
  })
})
