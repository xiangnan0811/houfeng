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
  supported: true,
  enabled: true,
  enabled_at: '2026-12-01T00:00:00Z',
  observed_at: '2026-12-15T00:00:00Z',
  earliest_cleanup_at: null,
  attention_cleanup_at: null,
  total_count: 1,
  overdue_count: 0,
  over_capacity_bytes: 0,
  grace_count: 0,
  attention_count: 0,
}

const RECORD = {
  trashed_at: '2026-12-10T00:00:00Z',
  protected: false,
  expected_expiry_at: '2027-01-09T00:00:00Z',
  grace_until: null,
  overdue: false,
  earliest_cleanup_at: '2027-01-09T00:00:00Z',
}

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
    expect(expiryValue()?.querySelector('time[datetime]')).not.toBeNull()
    expect(screen.getByText(/最早移入的记录可能提前清理/)).toBeInTheDocument()
    expect(fetchMock.mock.calls[0]?.[0]).toBe('/api/settings/record-trash?record_id=rec_1')
  })

  it('does not promise a date while automatic cleanup is disabled', async () => {
    stubPolicy({ ...POLICY, status: 'disabled', enabled: false, enabled_at: null, first_enabled_at: null, next_expiry_at: null, record: { ...RECORD, expected_expiry_at: '2027-01-09T00:00:00Z' } })
    render(<RecordTrashRetentionSection recordId="rec_1" refreshKey="a" />)

    expect(await screen.findByText('自动清理未启用')).toBeInTheDocument()
    expect(expiryValue()?.querySelector('time[datetime]')).toBeNull()
  })

  it('keeps the grace fact but promises no cleanup date while enabled cleanup is paused', async () => {
    stubPolicy({ ...POLICY, status: 'blocked', record: { ...RECORD, overdue: true, grace_until: '2027-01-14T00:00:00Z', earliest_cleanup_at: '2027-01-14T00:00:00Z' } })
    render(<RecordTrashRetentionSection recordId="rec_1" refreshKey="a" />)

    expect(await screen.findByText('宽限期至')).toBeInTheDocument()
    expect(expiryValue()).toHaveTextContent('自动清理已暂停')
    expect(expiryValue()?.querySelector('time[datetime]')).toBeNull()
  })

  it('says the cleanup time is uncertain instead of falling back to the retention expiry', async () => {
    stubPolicy({ ...POLICY, record: { ...RECORD, expected_expiry_at: '2027-01-09T00:00:00Z', earliest_cleanup_at: null } })
    render(<RecordTrashRetentionSection recordId="rec_1" refreshKey="a" />)

    expect(await screen.findByText('未受保护')).toBeInTheDocument()
    expect(expiryValue()).toHaveTextContent(/^时间无法确定$/)
    expect(expiryValue()?.querySelector('time[datetime]')).toBeNull()
    expect(screen.getByText(/暂时无法确定这条记录的自动清理时间/)).toBeInTheDocument()
    // 保留期满只在自己的标签下作为期限事实出现。
    expect(screen.getByText('保留期限').nextElementSibling).toHaveTextContent('期满')
  })

  it('explains that older removals under capacity pressure make an unknown time undeterminable', async () => {
    stubPolicy({ ...POLICY, over_capacity_bytes: 5_000_000, record: { ...RECORD, earliest_cleanup_at: null } })
    render(<RecordTrashRetentionSection recordId="rec_1" refreshKey="a" />)

    expect(await screen.findByText('未受保护')).toBeInTheDocument()
    expect(expiryValue()).toHaveTextContent(/^时间无法确定$/)
    expect(screen.getByText(/回收站当前超出容量上限/)).toHaveTextContent('较早的记录被清理后如果仍超出上限，这条记录可能接着被清理，因此无法确定具体时间。')
  })

  it('warns that capacity cleanup can precede retention expiry but must respect grace', async () => {
    stubPolicy({ ...POLICY, over_capacity_bytes: 5_000_000, record: RECORD })
    const { unmount } = render(<RecordTrashRetentionSection recordId="rec_1" refreshKey="a" />)

    expect(await screen.findByText(/回收站当前超出容量上限/)).toHaveTextContent('这条记录可能在保留期满前被删除。')
    expect(expiryValue()?.querySelector('time[datetime]')).not.toBeNull()
    unmount()

    stubPolicy({ ...POLICY, over_capacity_bytes: 5_000_000, record: { ...RECORD, grace_until: '2027-01-14T00:00:00Z', earliest_cleanup_at: '2027-01-14T00:00:00Z' } })
    render(<RecordTrashRetentionSection recordId="rec_1" refreshKey="b" />)
    const note = await screen.findByText(/回收站当前超出容量上限/)
    expect(note).toHaveTextContent('宽限期结束前不会被自动删除')
    expect(note).toHaveTextContent('这条记录可能在保留期满前被删除。')
  })

  it('shows the frozen grace deadline and overdue state for an enabled policy', async () => {
    stubPolicy({ ...POLICY, record: { ...RECORD, overdue: true, grace_until: '2027-01-14T00:00:00Z', earliest_cleanup_at: '2027-01-14T00:00:00Z' } })
    render(<RecordTrashRetentionSection recordId="rec_1" refreshKey="a" />)

    expect(await screen.findByText(/已到期/)).toBeInTheDocument()
    expect(screen.getByText('宽限期至').nextElementSibling?.querySelector('time[datetime]')).not.toBeNull()
    expect(screen.getByText(/宽限期结束前不会被自动删除/)).toBeInTheDocument()
  })

  it('marks protected records as excluded from automatic cleanup', async () => {
    stubPolicy({ ...POLICY, record: { ...RECORD, protected: true, expected_expiry_at: null, earliest_cleanup_at: null } })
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
