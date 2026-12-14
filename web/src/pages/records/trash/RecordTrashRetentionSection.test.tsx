import { render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { RecordTrashRetentionSection } from './RecordTrashRetentionSection'

const POLICY = {
  version: 2,
  retention_days: 30,
  capacity_bytes: 1_000_000_000,
  status: 'active',
  first_enabled_at: '2026-12-01T00:00:00Z',
  managed_bytes: 100,
  protected_bytes: 0,
  total_bytes: 100,
  protected_count: 0,
  pending_count: 0,
  physical_released_bytes: 0,
  next_expiry_at: '2026-12-20T00:00:00Z',
}

const RECORD = { trashed_at: '2026-12-10T00:00:00Z', protected: false, expected_expiry_at: '2027-01-09T00:00:00Z' }

function stubPolicy(body: unknown, status = 200) {
  const fetchMock = vi.fn<typeof fetch>(async () => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } }))
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

function expiryValue() {
  return screen.getByText('预计清理').nextElementSibling
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('RecordTrashRetentionSection', () => {
  it('requests the record detail and shows the expected expiry only while active', async () => {
    const fetchMock = stubPolicy({ ...POLICY, record: RECORD })
    render(<RecordTrashRetentionSection recordId="rec_1" refreshKey="a" />)

    expect(await screen.findByText('未受保护')).toBeInTheDocument()
    expect(expiryValue()?.querySelector('.timestamp')).not.toBeNull()
    expect(screen.getByText(/最早移入的记录可能提前清理/)).toBeInTheDocument()
    expect(fetchMock.mock.calls[0]?.[0]).toBe('/api/settings/record-trash?record_id=rec_1')
  })

  it('does not promise a date while automatic cleanup is disabled', async () => {
    stubPolicy({ ...POLICY, status: 'disabled', first_enabled_at: null, next_expiry_at: null, record: { ...RECORD, expected_expiry_at: '2027-01-09T00:00:00Z' } })
    render(<RecordTrashRetentionSection recordId="rec_1" refreshKey="a" />)

    expect(await screen.findByText('自动清理未启用')).toBeInTheDocument()
    expect(expiryValue()?.querySelector('.timestamp')).toBeNull()
  })

  it('marks protected records as excluded from automatic cleanup', async () => {
    stubPolicy({ ...POLICY, record: { ...RECORD, protected: true, expected_expiry_at: null } })
    render(<RecordTrashRetentionSection recordId="rec_1" refreshKey="a" />)

    expect(await screen.findByText('受保护')).toBeInTheDocument()
    expect(expiryValue()).toHaveTextContent('不参与自动清理')
  })

  it('shows no guessed detail when the server omits the record', async () => {
    stubPolicy(POLICY)
    render(<RecordTrashRetentionSection recordId="rec_1" refreshKey="a" />)

    expect(await screen.findByText('暂无这条记录的保留详情。')).toBeInTheDocument()
    expect(screen.queryByText('预计清理')).not.toBeInTheDocument()
  })

  it('renders nothing when the server denies the policy read', async () => {
    const fetchMock = stubPolicy({ error: 'forbidden' }, 403)
    const { container } = render(<RecordTrashRetentionSection recordId="rec_1" refreshKey="a" />)

    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalled())
    await vi.waitFor(() => expect(container).toBeEmptyDOMElement())
  })
})
