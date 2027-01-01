import { StrictMode } from 'react'
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter, Route, Routes, useLocation, useNavigate, useParams } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { MonitoringDetailPage, MonitoringDetailPageContent } from './MonitoringDetailPage'
import { SubjectActivityPage } from './SubjectActivityPage'
import { SubjectRecordsPage } from './SubjectRecordsPage'
import { RecordNewPage } from './records/RecordNewPage'
import { ServiceDossier } from './vps-detail/VPSServicesSection'
import { formatDateTime } from '../lib/format'
import type * as DraftBuffers from './records/draftBuffer'

vi.mock('./records/draftBuffer', async (importOriginal) => {
  const actual = await importOriginal<typeof DraftBuffers>()
  return { ...actual, openIndexedDBDraftBuffer: () => actual.memoryDraftBufferStore() }
})

vi.mock('../lib/api', async (importOriginal) => {

  const actual = await importOriginal<typeof import('../lib/api')>()
  return {
    ...actual,
    getSettings: vi.fn().mockResolvedValue({
      incident_defaults: {
        heartbeat_interval_seconds: 30,
        stale_threshold_intervals: 3,
        cpu_warning_pct: 80,
        cpu_alert_pct: 90,
        cpu_critical_pct: 95,
        mem_warning_pct: 85,
        mem_alert_pct: 92,
        mem_critical_pct: 95,
        disk_warning_pct: 85,
        disk_alert_pct: 92,
        disk_critical_pct: 97,
        inode_warning_pct: 80,
        inode_alert_pct: 90,
        inode_critical_pct: 95,
        iowait_warning_pct: 20,
        iowait_critical_pct: 50,
        load5_warning: 4,
        load5_critical: 8,
      },
    }),
  }
})

vi.mock('../lib/auth-context', () => {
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

function mockJSONResponse(body: unknown, status = 200) {
  return {
    ok: status >= 200 && status < 300,
    status,
    json: async () => body,
    text: async () => JSON.stringify(body),
  } as Response
}

function deferredResponse() {
  let resolve!: (response: Response) => void
  let reject!: (error?: unknown) => void
  const promise = new Promise<Response>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

function monitoringInstanceRecord(overrides: Partial<Record<string, unknown>> = {}) {
  return {
    monitoring_instance_id: 'mi_conflict',
    vps_id: 'vps_001',
    vps_lifecycle_status: 'active',
    is_current: overrides.lifecycle_status !== '已退役',
    ever_connected: true,
    display_name: 'Tokyo Edge',
    region: 'ap-northeast-1',
    city: 'Tokyo',
    provider: 'Vultr',
    lifecycle_status: '已接入',
    monitoring_status: '启用',
    binding_status: '指纹变更待确认',
    labels: ['core'],
    note: '',
    current_health_status: '关注',
    last_heartbeat_at: '2026-04-27T09:00:00Z', last_trusted_online_at: '2026-04-27T09:00:00Z',
    last_sync_at: '2026-04-27T09:05:00Z',
    current_active_incident_count: 1,
    current_primary_issue_summary: '检测到新的指纹接入请求',
    created_at: '2026-04-20T00:00:00Z',
    updated_at: '2026-04-27T09:05:00Z',
    ...overrides,
  }
}

function emptyRuntimeFacts(monitoringInstanceId = 'mi_conflict') {
  return {
    monitoring_instance_id: monitoringInstanceId,
    latest_host_sample: null,
  }
}

function emptyManagementCounts(overrides: Partial<Record<string, unknown>> = {}) {
  return {
    heartbeat_count: 0,
    host_sample_count: 0,
    probe_observation_count: 0,
    host_sample_daily_aggregate_count: 0,
    ip_quality_report_count: 0,
    active_incident_count: 0,
    state_change_event_count: 0,
    notification_record_count: 0,
    asset_lifecycle_action_step_count: 0,
    command_action_audit_count: 0,
    active_vps_link_count: 0,
    ...overrides,
  }
}

function managementReview(record: Record<string, unknown>, overrides: Record<string, unknown> = {}) {
  const flags = (overrides.actions ?? {}) as Record<string, boolean>
  const blockers = (overrides.blockers ?? []) as string[]
  const warnings = (overrides.warnings ?? []) as string[]
  const action = (allowed = false) => ({ allowed, blockers, warnings })
  const rest = { ...overrides }
  delete rest.actions
  delete rest.blockers
  delete rest.warnings
  return {
    record,
    active_vps_links: [],
    counts: emptyManagementCounts(),
    action_reviews: {
      retire: action(flags.can_retire ?? true),
      restore: action(flags.can_restore_lifecycle ?? false),
      archive: action(flags.can_archive ?? false),
      restore_from_archive: action(flags.can_restore_archive ?? false),
      permanent_cleanup: action(flags.can_permanent_cleanup ?? false),
    },
    dependency_impacts: [],
    preview_digest: 'review-digest',
    empty_mistake_candidate: false,
    ...rest,
  }
}
function sharedMonitoringImpacts(monitoringInstanceId: string) {
  return [
    {
      object_type: 'monitoring_instance',
      object_id: monitoringInstanceId,
      vps_id: 'vps_001',
      vps_lifecycle_status: 'active',
      relation_type: 'agent',
      relation_id: 'rel_001',
      relation_status: 'active',
      classification: 'current',
    },
    {
      object_type: 'monitoring_instance',
      object_id: monitoringInstanceId,
      vps_id: 'vps_002',
      vps_lifecycle_status: 'active',
      relation_type: 'agent',
      relation_id: 'rel_002',
      relation_status: 'active',
      classification: 'current',
    },
  ]
}

function activeMonitoringRecord(monitoringInstanceId: string, displayName = 'Tokyo Edge') {
  return monitoringInstanceRecord({
    monitoring_instance_id: monitoringInstanceId,
    display_name: displayName,
    binding_status: '已绑定',
    monitoring_status: '启用',
    lifecycle_status: '已接入',
    current_health_status: '正常',
    current_active_incident_count: 0,
    current_primary_issue_summary: '',
    updated_at: '2026-04-27T09:05:00Z',
  })
}

function renderMonitoringDetail(monitoringInstanceId: string) {
  render(
    <MemoryRouter initialEntries={[`/monitoring/${monitoringInstanceId}`]}>
      <Routes>
        <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
      </Routes>
    </MemoryRouter>,
  )
}

function detailFetch(
  monitoringInstanceId: string,
  record: Record<string, unknown>,
  respond: (path: string, init: RequestInit | undefined) => Response | Promise<Response> | null,
) {
  return vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
    const path = String(input)
    const handled = respond(path, init)
    if (handled) return handled
    if (path === `/api/monitoring-instances/${monitoringInstanceId}`) return Promise.resolve(mockJSONResponse(record))
    if (path === `/api/monitoring-instances/${monitoringInstanceId}/runtime-facts?window=24h&projection=detail`) {
      return Promise.resolve(mockJSONResponse(emptyRuntimeFacts(monitoringInstanceId)))
    }
    if (path === `/api/incidents?object_type=monitoring_instance&object_id=${monitoringInstanceId}`) {
      return Promise.resolve(mockJSONResponse([]))
    }
    if (path === `/api/events?object_type=monitoring_instance&object_id=${monitoringInstanceId}`) {
      return Promise.resolve(mockJSONResponse([]))
    }
    if (path === `/api/monitoring-instances/${monitoringInstanceId}/vps`) return Promise.resolve(mockJSONResponse([]))
    return Promise.resolve(mockJSONResponse({ error: `unexpected ${path}` }, 500))
  })
}


function hostSampleRecord(monitoringInstanceId: string, overrides: Partial<Record<string, unknown>> = {}) {
  return {
    monitoring_instance_id: monitoringInstanceId,
    observed_at: '2026-04-24T10:00:00Z',
    received_at: '2026-04-24T10:00:01Z',
    agent_version: 'dev',
    fingerprint: `fp-${monitoringInstanceId}`,
    cpu_usage_pct: 33,
    load_1: 0.4,
    load_5: 0.5,
    load_15: 0.6,
    mem_used_pct: 55,
    mem_available_bytes: 1073741824,
    mem_total_bytes: 8589934592,
    swap_used_pct: 1,
    disk_used_pct: 60,
    disk_total_bytes: 107374182400,
    inode_used_pct: 12,
    net_in_bytes_per_sec: 1024,
    net_out_bytes_per_sec: 2048,
    cpu_iowait_pct: 5,
    cpu_steal_pct: 0,
    disk_read_bytes_per_sec: 512,
    disk_write_bytes_per_sec: 768,
    disk_busy_pct: 4,
    uptime_seconds: 3600,
    maintenance_context: false,
    is_backfilled: false,
    sync_batch_id: `sync-${monitoringInstanceId}`,
    network_rates_valid: true,
    ...overrides,
  }
}

class MockRuntimeWebSocket {
  static instances: MockRuntimeWebSocket[] = []

  readonly url: string
  onopen: (() => void) | null = null
  onmessage: ((event: MessageEvent<string>) => void) | null = null
  onerror: (() => void) | null = null
  onclose: (() => void) | null = null
  close = vi.fn(() => {
    this.onclose?.()
  })

  constructor(url: string) {
    this.url = url
    MockRuntimeWebSocket.instances.push(this)
  }

  emitOpen() {
    this.onopen?.()
  }

  emitMessage(data: unknown) {
    this.onmessage?.({ data: JSON.stringify(data) } as MessageEvent<string>)
  }
}

function onboardingConflictState(overrides: Partial<Record<string, unknown>> = {}) {
  return {
    ...monitoringInstanceRecord(),
    phase: '绑定冲突待处理',
    has_host_sample: true,
    has_accepted_observation: true,
    enrollment_token_issued_at: '2026-04-26T08:00:00Z',
    current_binding_fingerprint_summary: 'fp-current-1234567890',
    pending_binding: {
      fingerprint: 'fp-pending-abcdefghijklmnopqrstuvwxyz',
      first_seen_at: '2026-04-27T08:55:00Z',
      last_seen_at: '2026-04-27T09:04:00Z',
      attempt_count: 4,
    },
    ...overrides,
  }
}

/** The binding-conflict notice row owns the entry point into the disposition dialog. */
async function openBindingConflictDialog() {
  const trigger = await screen.findByRole('button', { name: '处置绑定冲突' })
  await waitFor(() => expect(trigger).toBeEnabled())
  fireEvent.click(trigger)
  return await screen.findByRole('dialog', { name: '处置绑定冲突' })
}

/**
 * Runtime controls (维护 / 暂停 / 恢复), agent onboarding, commands and the
 * destructive lifecycle actions all live in the header 管理 menu now.
 */
function openRuntimeMenu() {
  fireEvent.click(screen.getByRole('button', { name: '管理' }))
}

function openMetadataDialog() {
  openRuntimeMenu()
  fireEvent.click(screen.getByRole('menuitem', { name: '编辑分组、标签与备注' }))
}

/** Read a value out of the header identity list. */
function identityValue(label: string): string {
  const dt = screen.getByText(label, { selector: 'dt' })
  return dt.parentElement?.querySelector('dd')?.textContent ?? ''
}

function MonitoringDetailTestHarness() {
  const navigate = useNavigate()

  return (
    <>
      <button type="button" onClick={() => navigate('/monitoring/mi_002')}>
        switch monitoring instance
      </button>
      <Routes>
        <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
      </Routes>
    </>
  )
}

function ReusedMonitoringDetailRoute() {
  const navigate = useNavigate()
  const { monitoringInstanceId } = useParams()

  return (
    <>
      <button type="button" onClick={() => navigate('/monitoring/mi_refresh_target')}>
        navigate to target instance
      </button>
      <MonitoringDetailPageContent
        {...(monitoringInstanceId === undefined ? {} : { monitoringInstanceId })}
      />
    </>
  )
}


function LocationStateProbe() {
  const location = useLocation()
  return (
    <output data-testid="location-probe" data-state={JSON.stringify(location.state)}>
      {location.pathname}{location.search}
    </output>
  )
}


describe('MonitoringDetailPage', () => {
  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('loads linked VPS summary into the watchtower header', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockJSONResponse({
          monitoring_instance_id: 'mi_001',
          display_name: 'Tokyo Edge',
          region: 'ap-northeast-1',
          city: 'Tokyo',
          provider: 'Vultr',
          lifecycle_status: '已接入',
          monitoring_status: '启用',
          binding_status: '已绑定',
          labels: ['核心', 'edge'],
          note: '',
          current_health_status: '正常',
          last_heartbeat_at: '2026-04-24T09:00:00Z', last_trusted_online_at: '2026-04-24T09:00:00Z',
          last_sync_at: '2026-04-24T09:05:00Z',
          current_active_incident_count: 0,
          current_primary_issue_summary: '',
          created_at: '2026-04-20T00:00:00Z',
          updated_at: '2026-04-24T09:05:00Z',
        }),
      )
      .mockResolvedValueOnce(
        mockJSONResponse({
          monitoring_instance_id: 'mi_001',
          latest_host_sample: null,
          recent_host_samples: [],
        }),
      )
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(
        mockJSONResponse([
          {
            vps_id: 'vps_001',
            display_name: 'Tokyo Edge VPS',
            provider_id: 'pv_001',
            provider_name: 'Hetzner',
            country: 'JP',
            region: 'Kanto',
            city: 'Tokyo',
            lifecycle_status: 'active',
            usage_status: 'in_use',
            renewal_decision: 'keep',
            importance: 'normal',
            labels: ['asset-ledger'],
            archived_at: null,
            linked_at: '2026-04-24T09:06:00Z',
            note: 'primary host',
          },
        ]),
      )
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_001']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByText('Tokyo Edge VPS')).toBeInTheDocument())
    expect(screen.getByRole('link', { name: 'Tokyo Edge VPS' })).toHaveAttribute('href', '/vps/vps_001')
    expect(screen.queryByText('primary host')).not.toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: '关联 VPS' })).not.toBeInTheDocument()
    expect(screen.queryByText('VPS 是资产账本里的购买、续费与归属对象；监控实例是 agent 接入后的运行实例。')).not.toBeInTheDocument()
    expect(fetchMock).toHaveBeenNthCalledWith(5, '/api/monitoring-instances/mi_001/vps', {
      headers: { Accept: 'application/json' },
      cache: 'no-store',
      credentials: 'include',
    })
  })

  it('settles linked VPS loading after a delayed response', async () => {
    const linkedVPSResponse = deferredResponse()
    const fetchMock = vi.fn((input: RequestInfo | URL) => {
      const path = String(input)
      if (path === '/api/monitoring-instances/mi_slow') {
        return Promise.resolve(mockJSONResponse(monitoringInstanceRecord({
          monitoring_instance_id: 'mi_slow',
          display_name: 'Slow Linked VPS Monitoring Instance',
          binding_status: '已绑定',
          current_health_status: '正常',
          current_active_incident_count: 0,
          current_primary_issue_summary: '',
        })))
      }
      if (path === '/api/monitoring-instances/mi_slow/runtime-facts?window=24h&projection=detail') {
        return Promise.resolve(mockJSONResponse({
          monitoring_instance_id: 'mi_slow',
          latest_host_sample: null,
          recent_host_samples: [],
        }))
      }
      if (path === '/api/incidents?object_type=monitoring_instance&object_id=mi_slow') {
        return Promise.resolve(mockJSONResponse([]))
      }
      if (path === '/api/events?object_type=monitoring_instance&object_id=mi_slow') {
        return Promise.resolve(mockJSONResponse([]))
      }
      if (path === '/api/monitoring-instances/mi_slow/vps') {
        return linkedVPSResponse.promise
      }
      return Promise.reject(new Error(`unexpected fetch ${path}`))
    })
    vi.stubGlobal('fetch', fetchMock)

    render(
      <StrictMode>
        <MemoryRouter initialEntries={['/monitoring/mi_slow']}>
          <Routes>
            <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
          </Routes>
        </MemoryRouter>
      </StrictMode>,
    )

    await waitFor(() => expect(screen.getByText('关联 VPS 加载中…')).toBeInTheDocument())

    linkedVPSResponse.resolve(mockJSONResponse([
      {
        vps_id: 'vps_slow',
        display_name: 'Slow Response VPS',
        provider_id: 'pv_001',
        provider_name: 'Hetzner',
        country: 'DE',
        region: 'Bavaria',
        city: 'Nuremberg',
        lifecycle_status: 'active',
        usage_status: 'in_use',
        renewal_decision: 'keep',
        importance: 'normal',
        labels: ['asset-ledger'],
        archived_at: null,
        linked_at: '2026-04-24T09:06:00Z',
        note: 'delayed response',
      },
    ]))

    await waitFor(() => expect(screen.getByText('Slow Response VPS')).toBeInTheDocument())
    expect(screen.getByRole('link', { name: 'Slow Response VPS' })).toHaveAttribute('href', '/vps/vps_slow')
    expect(screen.queryByText('delayed response')).not.toBeInTheDocument()
    expect(screen.queryByText('关联 VPS 加载中…')).not.toBeInTheDocument()
    expect(fetchMock).toHaveBeenCalledWith('/api/monitoring-instances/mi_slow/vps', {
      headers: { Accept: 'application/json' },
      cache: 'no-store',
      credentials: 'include',
    })
  })


  it('edits monitoring instance group labels and note from the detail metadata section', async () => {
    const initialRecord = monitoringInstanceRecord({
      monitoring_instance_id: 'mi_metadata',
      display_name: 'Tokyo Metadata Edge',
      binding_status: '已绑定',
      group: 'prod',
      labels: ['edge'],
      note: 'keep visible',
      current_health_status: '正常',
      current_active_incident_count: 0,
      current_primary_issue_summary: '',
      // 心跳把 updated_at 推到 09:05，资料令牌仍停在上次资料写入的 09:00。
      updated_at: '2026-04-27T09:05:00Z',
      metadata_updated_at: '2026-04-27T09:00:00Z',
    })
    const updatedRecord = {
      ...initialRecord,
      group: 'core',
      labels: ['edge', 'db'],
      note: 'new note',
      updated_at: '2026-04-27T09:08:00Z',
      metadata_updated_at: '2026-04-27T09:08:00Z',
    }
    const fetchMock = vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      const path = String(input)
      if (path === '/api/monitoring-instances/mi_metadata' && init?.method === 'PATCH') {
        return Promise.resolve(mockJSONResponse(updatedRecord))
      }
      if (path === '/api/monitoring-instances/mi_metadata') {
        return Promise.resolve(mockJSONResponse(initialRecord))
      }
      if (path === '/api/monitoring-instances/mi_metadata/runtime-facts?window=24h&projection=detail') {
        return Promise.resolve(mockJSONResponse(emptyRuntimeFacts('mi_metadata')))
      }
      if (path === '/api/incidents?object_type=monitoring_instance&object_id=mi_metadata') {
        return Promise.resolve(mockJSONResponse([]))
      }
      if (path === '/api/events?object_type=monitoring_instance&object_id=mi_metadata') {
        return Promise.resolve(mockJSONResponse([]))
      }
      if (path === '/api/monitoring-instances/mi_metadata/vps') {
        return Promise.resolve(mockJSONResponse([]))
      }
      return Promise.resolve(mockJSONResponse({ error: `unexpected ${path}` }, 500))
    })
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_metadata']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByRole('heading', { name: 'Tokyo Metadata Edge' })).toBeInTheDocument())

    expect(identityValue('分组')).toBe('prod')
    expect(identityValue('标签')).toBe('edge')
    expect(identityValue('备注')).toBe('keep visible')

    openMetadataDialog()
    fireEvent.change(screen.getByLabelText('分组'), { target: { value: 'draft' } })
    fireEvent.change(screen.getByLabelText('标签'), { target: { value: 'draft' } })
    fireEvent.change(screen.getByLabelText('备注'), { target: { value: 'discarded' } })
    fireEvent.click(screen.getByRole('button', { name: '取消' }))

    openMetadataDialog()
    expect(screen.getByLabelText('分组')).toHaveValue('prod')
    expect(screen.getByLabelText('标签')).toHaveValue('edge')
    expect(screen.getByLabelText('备注')).toHaveValue('keep visible')
    fireEvent.change(screen.getByLabelText('分组'), { target: { value: 'core' } })
    fireEvent.change(screen.getByLabelText('标签'), { target: { value: 'edge, db, edge' } })
    fireEvent.change(screen.getByLabelText('备注'), { target: { value: 'new note' } })
    fireEvent.click(screen.getByRole('button', { name: '保存' }))

    await waitFor(() =>
      expect(fetchMock).toHaveBeenCalledWith('/api/monitoring-instances/mi_metadata', {
        method: 'PATCH',
        headers: {
          Accept: 'application/json',
          'Content-Type': 'application/json',
          'If-Match': '"2026-04-27T09:00:00Z"',
        },
        cache: 'no-store',
        credentials: 'include',
        body: JSON.stringify({ group: 'core', labels: ['edge', 'db'], note: 'new note' }),
      }),
    )
    expect(screen.queryByRole('button', { name: '保存' })).not.toBeInTheDocument()
    expect(identityValue('分组')).toBe('core')
    expect(identityValue('标签')).toBe('edge · db')
    expect(identityValue('备注')).toBe('new note')

    // 连续第二次保存必须用上一次保存返回的新资料令牌，否则会自撞 409。
    openMetadataDialog()
    fireEvent.change(screen.getByLabelText('备注'), { target: { value: 'second note' } })
    fireEvent.click(screen.getByRole('button', { name: '保存' }))
    await waitFor(() => {
      const patches = fetchMock.mock.calls.filter(([, init]) => init?.method === 'PATCH')
      expect(patches).toHaveLength(2)
      expect(new Headers(patches[1]![1]!.headers).get('If-Match')).toBe('"2026-04-27T09:08:00Z"')
    })
  })

  it('keeps detail metadata when runtime updates return stale metadata fields', async () => {
    const currentRecord = monitoringInstanceRecord({
      monitoring_instance_id: 'mi_metadata_runtime',
      display_name: 'Tokyo Metadata Runtime',
      binding_status: '已绑定',
      group: 'core',
      labels: ['edge'],
      note: 'fresh note',
      current_health_status: '正常',
      current_active_incident_count: 0,
      current_primary_issue_summary: '',
      updated_at: '2026-04-27T09:05:00Z',
    })
    const runtimeUpdatedRecord = {
      ...currentRecord,
      group: 'stale',
      labels: ['stale'],
      note: 'stale note',
      monitoring_status: '维护中',
      updated_at: '2026-04-27T09:09:00Z',
    }
    const fetchMock = vi.fn((input: RequestInfo | URL) => {
      const path = String(input)
      if (path === '/api/monitoring-instances/mi_metadata_runtime/runtime/enter-maintenance') {
        return Promise.resolve(mockJSONResponse(runtimeUpdatedRecord))
      }
      if (path === '/api/monitoring-instances/mi_metadata_runtime') {
        return Promise.resolve(mockJSONResponse(currentRecord))
      }
      if (path === '/api/monitoring-instances/mi_metadata_runtime/runtime-facts?window=24h&projection=detail') {
        return Promise.resolve(mockJSONResponse(emptyRuntimeFacts('mi_metadata_runtime')))
      }
      if (path === '/api/incidents?object_type=monitoring_instance&object_id=mi_metadata_runtime') {
        return Promise.resolve(mockJSONResponse([]))
      }
      if (path === '/api/events?object_type=monitoring_instance&object_id=mi_metadata_runtime') {
        return Promise.resolve(mockJSONResponse([]))
      }
      if (path === '/api/monitoring-instances/mi_metadata_runtime/vps') {
        return Promise.resolve(mockJSONResponse([]))
      }
      return Promise.resolve(mockJSONResponse({ error: `unexpected ${path}` }, 500))
    })
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_metadata_runtime']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByRole('heading', { name: 'Tokyo Metadata Runtime' })).toBeInTheDocument())

    expect(identityValue('分组')).toBe('core')

    openRuntimeMenu()
    fireEvent.click(screen.getByRole('menuitem', { name: '进入维护' }))

    await waitFor(() =>
      expect(fetchMock).toHaveBeenCalledWith('/api/monitoring-instances/mi_metadata_runtime/runtime/enter-maintenance', {
        method: 'POST',
        headers: { Accept: 'application/json' },
        cache: 'no-store',
        credentials: 'include',
      }),
    )
    expect(identityValue('分组')).toBe('core')
    expect(identityValue('标签')).toBe('edge')
    expect(identityValue('备注')).toBe('fresh note')
    expect(screen.queryByText('stale')).not.toBeInTheDocument()
  })

  it('loads monitoring instance management review from the unified detail entry', async () => {
    const record = monitoringInstanceRecord({
      monitoring_instance_id: 'mi_manage',
      display_name: 'Tokyo Managed Edge',
      binding_status: '已绑定',
      current_health_status: '正常',
      current_active_incident_count: 0,
      current_primary_issue_summary: '',
    })
    const review = managementReview(record, {
      active_vps_links: [
        {
          link_id: 'lnk_001',
          vps_id: 'vps_001',
          display_name: 'Tokyo VPS',
          lifecycle_status: 'active',
          usage_status: 'in_use',
          linked_at: '2026-04-27T09:00:00Z',
          note: 'primary host',
        },
      ],
      counts: emptyManagementCounts({
        host_sample_count: 3,
        ip_quality_report_count: 1,
        command_action_audit_count: 4,
        active_vps_link_count: 1,
      }),
      warnings: ['存在历史观测数据'],
      blockers: ['归档前需要先退役实例'],
      actions: {
        can_retire: true,
        can_restore_lifecycle: false,
        can_archive: false,
        can_restore_archive: false,
        can_permanent_cleanup: false,
      },
    })
    const fetchMock = vi.fn((input: RequestInfo | URL) => {
      const path = String(input)
      if (path === '/api/monitoring-instances/mi_manage/management-review') {
        return Promise.resolve(mockJSONResponse(review))
      }
      if (path === '/api/monitoring-instances/mi_manage') {
        return Promise.resolve(mockJSONResponse(record))
      }
      if (path === '/api/monitoring-instances/mi_manage/runtime-facts?window=24h&projection=detail') {
        return Promise.resolve(mockJSONResponse(emptyRuntimeFacts('mi_manage')))
      }
      if (path === '/api/incidents?object_type=monitoring_instance&object_id=mi_manage') {
        return Promise.resolve(mockJSONResponse([]))
      }
      if (path === '/api/events?object_type=monitoring_instance&object_id=mi_manage') {
        return Promise.resolve(mockJSONResponse([]))
      }
      if (path === '/api/monitoring-instances/mi_manage/vps') {
        return Promise.resolve(mockJSONResponse([]))
      }
      return Promise.resolve(mockJSONResponse({ error: `unexpected ${path}` }, 500))
    })
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_manage']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByRole('heading', { name: 'Tokyo Managed Edge' })).toBeInTheDocument())

    openRuntimeMenu()

    await waitFor(() =>
      expect(fetchMock).toHaveBeenCalledWith('/api/monitoring-instances/mi_manage/management-review', {
        headers: { Accept: 'application/json' },
        cache: 'no-store',
        credentials: 'include',
      }),
    )
    // The menu shows only the permitted lifecycle actions...
    expect(screen.getByText('生命周期 · 已接入')).toBeInTheDocument()
    expect(screen.getByRole('menuitem', { name: '退役' })).toBeEnabled()
    expect(screen.queryByRole('menuitem', { name: '归档' })).not.toBeInTheDocument()
    expect(screen.queryByRole('menuitem', { name: '永久清理' })).not.toBeInTheDocument()

    // ...and the review detail lives in the confirmation, above the reason field.
    fireEvent.click(screen.getByRole('menuitem', { name: '退役' }))
    const reviewDialog = await screen.findByRole('alertdialog', { name: '退役监控实例' })
    const counts = within(reviewDialog).getByLabelText('管理审查计数')
    expect(within(counts).getByText('主机样本')).toBeInTheDocument()
    expect(within(counts).getByText('3')).toBeInTheDocument()
    expect(within(counts).getByText('命令审计')).toBeInTheDocument()
    expect(within(counts).getByText('4')).toBeInTheDocument()
    expect(within(reviewDialog).getByText(/Tokyo VPS/)).toBeInTheDocument()
    expect(within(reviewDialog).getByText('存在历史观测数据')).toBeInTheDocument()
    expect(within(reviewDialog).getByText('归档前需要先退役实例')).toBeInTheDocument()
    expect(within(reviewDialog).getByLabelText('原因')).toBeInTheDocument()
  })

  it('retires a monitoring instance from the management panel and refreshes review', async () => {
    const initialRecord = monitoringInstanceRecord({
      monitoring_instance_id: 'mi_retire',
      display_name: 'Tokyo Retire Edge',
      binding_status: '已绑定',
      current_health_status: '正常',
      current_active_incident_count: 0,
      current_primary_issue_summary: '',
    })
    const retiredRecord = {
      ...initialRecord,
      lifecycle_status: '已退役',
      monitoring_status: '暂停',
      updated_at: '2026-04-27T09:30:00Z',
    }
    let currentReviewRecord = initialRecord
    const fetchMock = vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      const path = String(input)
      if (path === '/api/monitoring-instances/mi_retire/lifecycle/retire' && init?.method === 'POST') {
        currentReviewRecord = retiredRecord
        return Promise.resolve(mockJSONResponse(retiredRecord))
      }
      if (path === '/api/monitoring-instances/mi_retire/management-review') {
        return Promise.resolve(mockJSONResponse(managementReview(currentReviewRecord, {
          actions: {
            can_retire: currentReviewRecord.lifecycle_status !== '已退役',
            can_restore_lifecycle: currentReviewRecord.lifecycle_status === '已退役',
            can_archive: currentReviewRecord.lifecycle_status === '已退役',
            can_restore_archive: false,
            can_permanent_cleanup: false,
          },
        })))
      }
      if (path === '/api/monitoring-instances/mi_retire') {
        return Promise.resolve(mockJSONResponse(initialRecord))
      }
      if (path === '/api/monitoring-instances/mi_retire/runtime-facts?window=24h&projection=detail') {
        return Promise.resolve(mockJSONResponse(emptyRuntimeFacts('mi_retire')))
      }
      if (path === '/api/incidents?object_type=monitoring_instance&object_id=mi_retire') {
        return Promise.resolve(mockJSONResponse([]))
      }
      if (path === '/api/events?object_type=monitoring_instance&object_id=mi_retire') {
        return Promise.resolve(mockJSONResponse([]))
      }
      if (path === '/api/monitoring-instances/mi_retire/vps') {
        return Promise.resolve(mockJSONResponse([]))
      }
      return Promise.resolve(mockJSONResponse({ error: `unexpected ${path}` }, 500))
    })
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_retire']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByRole('heading', { name: 'Tokyo Retire Edge' })).toBeInTheDocument())
    openRuntimeMenu()
    fireEvent.click(await screen.findByRole('menuitem', { name: '退役' }))

    const dialog = await screen.findByRole('alertdialog', { name: '退役监控实例' })
    fireEvent.change(within(dialog).getByLabelText('原因'), { target: { value: '已不再需要观测' } })
    fireEvent.click(within(dialog).getByRole('button', { name: '确认退役' }))

    await waitFor(() => {
      const post = fetchMock.mock.calls.find(([url, init]) => (
        String(url) === '/api/monitoring-instances/mi_retire/lifecycle/retire' && init?.method === 'POST'
      ))
      expect(JSON.parse(String(post?.[1]?.body))).toMatchObject({ reason: '已不再需要观测' })
    })
    openRuntimeMenu()
    expect(screen.getByText('生命周期 · 已退役')).toBeInTheDocument()
    expect(screen.getAllByText('暂停').length).toBeGreaterThan(0)
  })



  it('forces a second management review GET on frozen version conflict and shows updated permissions without writing', async () => {
    const initial = monitoringInstanceRecord({
      monitoring_instance_id: 'mi_stale',
      display_name: 'Tokyo Stale Edge',
      binding_status: '已绑定',
      current_health_status: '正常',
      current_active_incident_count: 0,
      current_primary_issue_summary: '',
      updated_at: '2026-04-27T09:05:00Z',
    })
    const refreshed = {
      ...initial,
      updated_at: '2026-04-27T10:00:00Z',
    }
    let currentRecord = initial
    let reviewGets = 0
    const secondReview = deferredResponse()
    const fetchMock = vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      const path = String(input)
      if (init?.method && init.method !== 'GET') {
        return Promise.resolve(mockJSONResponse({ error: `unexpected write ${init.method} ${path}` }, 500))
      }
      if (path === '/api/monitoring-instances/mi_stale/management-review') {
        reviewGets += 1
        if (reviewGets <= 2) {
          return Promise.resolve(mockJSONResponse(managementReview(currentRecord, {
            actions: {
              can_retire: true,
              can_restore_lifecycle: false,
              can_archive: false,
              can_restore_archive: false,
              can_permanent_cleanup: false,
            },
          })))
        }
        return secondReview.promise
      }
      if (path === '/api/monitoring-instances/mi_stale') {
        return Promise.resolve(mockJSONResponse(currentRecord))
      }
      if (path === '/api/monitoring-instances/mi_stale/runtime-facts?window=24h&projection=detail') {
        return Promise.resolve(mockJSONResponse(emptyRuntimeFacts('mi_stale')))
      }
      if (path === '/api/incidents?object_type=monitoring_instance&object_id=mi_stale') {
        return Promise.resolve(mockJSONResponse([]))
      }
      if (path === '/api/events?object_type=monitoring_instance&object_id=mi_stale') {
        return Promise.resolve(mockJSONResponse([]))
      }
      if (path === '/api/monitoring-instances/mi_stale/vps') {
        return Promise.resolve(mockJSONResponse([]))
      }
      return Promise.resolve(mockJSONResponse({ error: `unexpected ${path}` }, 500))
    })
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_stale']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByRole('heading', { name: 'Tokyo Stale Edge' })).toBeInTheDocument())
    openRuntimeMenu()
    fireEvent.click(await screen.findByRole('menuitem', { name: '退役' }))
    const dialog = await screen.findByRole('alertdialog', { name: '退役监控实例' })
    fireEvent.change(within(dialog).getByLabelText('原因'), { target: { value: '已不再需要观测' } })

    currentRecord = refreshed
    fireEvent.click(screen.getByRole('button', { name: '刷新' }))
    await waitFor(() => {
      expect(fetchMock.mock.calls.filter(([input]) => String(input) === '/api/monitoring-instances/mi_stale').length).toBeGreaterThanOrEqual(2)
    })

    fireEvent.click(within(dialog).getByRole('button', { name: '确认退役' }))

    expect(screen.getByText('实例已更新，请关闭后重新确认。')).toBeInTheDocument()
    // Re-open 管理 to observe the forced reload; the pending request must be reused.
    openRuntimeMenu()
    await waitFor(() => expect(screen.getByText('正在加载审查…')).toBeInTheDocument())
    expect(screen.queryByRole('menuitem', { name: '退役' })).not.toBeInTheDocument()
    expect(reviewGets).toBe(3)

    await act(async () => {
      secondReview.resolve(mockJSONResponse(managementReview(refreshed, {
        actions: {
          can_retire: false,
          can_restore_lifecycle: false,
          can_archive: true,
          can_restore_archive: false,
          can_permanent_cleanup: false,
        },
      })))
    })

    await waitFor(() => expect(screen.queryByText('正在加载审查…')).not.toBeInTheDocument())
    expect(screen.queryByRole('menuitem', { name: '退役' })).not.toBeInTheDocument()
    expect(fetchMock.mock.calls.filter(([, init]) => init?.method && init.method !== 'GET')).toEqual([])
    expect(reviewGets).toBe(3)
  })

  it('renders monitoringInstance header and latest host sample cards', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockJSONResponse({
          monitoring_instance_id: 'mi_001',
          display_name: 'Tokyo Edge',
          region: 'ap-northeast-1',
          city: 'Tokyo',
          provider: 'Vultr',
          lifecycle_status: '已接入',
          monitoring_status: '启用',
          binding_status: '已绑定',
          labels: ['核心', 'edge'],
          note: '',
          current_health_status: '正常',
          last_heartbeat_at: '2026-04-24T09:00:00Z', last_trusted_online_at: '2026-04-24T09:00:00Z',
          last_sync_at: '2026-04-24T09:05:00Z',
          current_active_incident_count: 0,
          current_primary_issue_summary: '',
          created_at: '2026-04-20T00:00:00Z',
          updated_at: '2026-04-24T09:05:00Z',
        }),
      )
      .mockResolvedValueOnce(
        mockJSONResponse({
          monitoring_instance_id: 'mi_001',
          latest_host_sample: {
            monitoring_instance_id: 'mi_001',
            observed_at: '2026-04-24T09:05:00Z',
            received_at: '2026-04-24T09:05:02Z',
            agent_version: 'dev',
            fingerprint: 'fp-001',
            cpu_usage_pct: 12.5,
            load_1: 0.3,
            load_5: 0.4,
            load_15: 0.5,
            mem_used_pct: 65,
            mem_available_bytes: 2147483648,
            mem_total_bytes: 8589934592,
            swap_used_pct: 0,
            disk_used_pct: 52,
            disk_total_bytes: 107374182400,
            inode_used_pct: 11,
            net_in_bytes_per_sec: 1024,
            net_out_bytes_per_sec: 2048,
            cpu_iowait_pct: 0.4,
            cpu_steal_pct: 0.1,
            disk_read_bytes_per_sec: 3072,
            disk_write_bytes_per_sec: 4096,
            disk_busy_pct: 3,
            uptime_seconds: 7200,
            maintenance_context: false,
            is_backfilled: false,
            sync_batch_id: 'sync-001',
          },
          host_metric_points: [
            {
              observed_at: '2026-04-24T09:05:00Z',
              sample_count: 1,
              cpu_usage_pct: 12.5,
              mem_used_pct: 65,
              disk_used_pct: 52,
              inode_used_pct: 11,
              load_1: 0.3,
              load_5: 0.4,
              load_15: 0.5,
              cpu_iowait_pct: 0.4,
              swap_used_pct: 0,
              disk_busy_pct: 3,
              net_in_bytes_per_sec: 1024,
              net_out_bytes_per_sec: 2048,
              disk_read_bytes_per_sec: 3072,
              disk_write_bytes_per_sec: 4096,
            },
          ],
        }),
      )
      .mockResolvedValueOnce(
        mockJSONResponse([
          {
            incident_id: 'inc_001',
            incident_class: 'monitoring_instance_disk_pressure',
            object_type: 'monitoring_instance',
            object_id: 'mi_001',
            severity: '告警',
            started_at: '2026-04-24T08:50:00Z',
            last_evaluated_at: '2026-04-24T09:05:00Z',
            source_summary: '磁盘使用率持续超过阈值',
          },
        ]),
      )
      .mockResolvedValueOnce(
        mockJSONResponse([
          {
            event_id: 'evt_001',
            incident_id: 'inc_001',
            incident_class: 'monitoring_instance_disk_pressure',
            object_type: 'monitoring_instance',
            object_id: 'mi_001',
            event_type: 'incident_escalated',
            severity: '严重',
            summary: '磁盘压力已升级为严重',
            created_at: '2026-04-24T09:04:00Z',
          },
        ]),
      )
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_001']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    expect(screen.getByText('正在加载监控实例详情…')).toBeInTheDocument()
    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Tokyo Edge' })).toBeInTheDocument(),
    )

    // Identity reads name first; the sample itself only annotates the chart section.
    expect(screen.getAllByText(/2小时 0分钟/).length).toBeGreaterThanOrEqual(1)
    expect(screen.getByText('Tokyo')).toBeInTheDocument()
    expect(screen.getByText('Vultr')).toBeInTheDocument()
    expect(screen.queryByText(/ap-northeast-1/)).not.toBeInTheDocument()
    expect(screen.getByText('窃取 0.1%')).toBeInTheDocument()
    expect(screen.getByText(/可用 2\.0 GB/i)).toBeInTheDocument()
    expect(screen.getByText(/100\.0 GB/i)).toBeInTheDocument()
    expect(screen.queryByText('将在 incidents / events 切片接入后替换为真实内容。')).not.toBeInTheDocument()

    expect(fetchMock).toHaveBeenNthCalledWith(1, '/api/monitoring-instances/mi_001', {
      headers: { Accept: 'application/json' },
      cache: 'no-store',
        credentials: 'include',
    })
    expect(fetchMock).toHaveBeenNthCalledWith(2, '/api/monitoring-instances/mi_001/runtime-facts?window=24h&projection=detail', {
      signal: expect.any(AbortSignal),
      headers: { Accept: 'application/json' },
      cache: 'no-store',
        credentials: 'include',
    })
    expect(fetchMock).toHaveBeenNthCalledWith(
      3,
      '/api/incidents?object_type=monitoring_instance&object_id=mi_001',
      {
        headers: { Accept: 'application/json' },
        cache: 'no-store',
        credentials: 'include',
      },
    )
    expect(fetchMock).toHaveBeenNthCalledWith(
      4,
      '/api/events?object_type=monitoring_instance&object_id=mi_001',
      {
        headers: { Accept: 'application/json' },
        cache: 'no-store',
        credentials: 'include',
      },
    )
  })


  it('renders unknown memory and disk capacity as dash for older samples', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(
          mockJSONResponse(
            monitoringInstanceRecord({
              monitoring_instance_id: 'mi_unknown_capacity',
              binding_status: '已绑定',
              current_health_status: '正常',
              current_active_incident_count: 0,
              current_primary_issue_summary: '',
            }),
          ),
        )
        .mockResolvedValueOnce(
          mockJSONResponse({
            monitoring_instance_id: 'mi_unknown_capacity',
            latest_host_sample: {
              monitoring_instance_id: 'mi_unknown_capacity',
              observed_at: '2026-04-24T10:05:00Z',
              received_at: '2026-04-24T10:05:01Z',
              agent_version: 'dev',
              fingerprint: 'fp-unknown-capacity',
              cpu_usage_pct: 10,
              load_1: 0.1,
              load_5: 0.2,
              load_15: 0.3,
              mem_used_pct: 40,
              mem_available_bytes: 2147483648,
              mem_total_bytes: 0,
              swap_used_pct: 0,
              disk_used_pct: 30,
              disk_total_bytes: 0,
              inode_used_pct: 5,
              net_in_bytes_per_sec: 0,
              net_out_bytes_per_sec: 0,
              cpu_iowait_pct: 0,
              cpu_steal_pct: 0,
              disk_read_bytes_per_sec: 0,
              disk_write_bytes_per_sec: 0,
              disk_busy_pct: 0,
              uptime_seconds: 3600,
              maintenance_context: false,
              is_backfilled: false,
              sync_batch_id: 'sync-unknown-capacity',
            },
            recent_host_samples: [],
          }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([])),
    )

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_unknown_capacity']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Tokyo Edge' })).toBeInTheDocument(),
    )

    expect(screen.queryByText('0 B')).not.toBeInTheDocument()
    expect(screen.getAllByText(/1小时 0分钟/).length).toBeGreaterThanOrEqual(1)
    expect(screen.getByText('该窗口没有样本')).toBeInTheDocument()
  })

  it('renders sparklines and a sample-count meta line when host metric points are present', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(
          mockJSONResponse({
            monitoring_instance_id: 'mi_trend',
            display_name: 'Trend Monitoring Instance',
            region: 'ap-east-1',
            city: 'Hong Kong',
            provider: 'Vultr',
            lifecycle_status: '已接入',
            monitoring_status: '启用',
            binding_status: '已绑定',
            labels: [],
            note: '',
            current_health_status: '正常',
            current_active_incident_count: 0,
            current_primary_issue_summary: '',
            created_at: '2026-04-20T00:00:00Z',
            updated_at: '2026-04-24T09:05:00Z',
          }),
        )
        .mockResolvedValueOnce(
          mockJSONResponse({
            monitoring_instance_id: 'mi_trend',
            read_at: '2026-04-24T10:05:02Z',
            latest_host_sample: {
              monitoring_instance_id: 'mi_trend',
              observed_at: '2026-04-24T10:05:00Z',
              received_at: '2026-04-24T10:05:01Z',
              agent_version: 'dev',
              fingerprint: 'fp-trend',
              cpu_usage_pct: 21,
              load_1: 0.8,
              load_5: 1.6,
              load_15: 1.9,
              mem_used_pct: 62,
              mem_available_bytes: 1073741824,
              mem_total_bytes: 8589934592,
              swap_used_pct: 0,
              disk_used_pct: 41,
              disk_total_bytes: 107374182400,
              inode_used_pct: 9,
              net_in_bytes_per_sec: 1024,
              net_out_bytes_per_sec: 2048,
              cpu_iowait_pct: 6,
              cpu_steal_pct: 1.4,
              disk_read_bytes_per_sec: 3072,
              disk_write_bytes_per_sec: 4096,
              disk_busy_pct: 8,
              uptime_seconds: 7200,
              maintenance_context: false,
              is_backfilled: false,
              sync_batch_id: 'sync-trend-latest',
            },
            window: {
              key: '24h',
              started_at: '2026-04-24T09:05:00Z',
              ended_at: '2026-04-24T10:05:00Z',
              bucket_count: 720,
              available_started_at: '2026-04-24T09:35:00Z',
              available_ended_at: '2026-04-24T10:05:00Z',
              sample_count: 2,
            },
            recent_host_samples: [
              {
                monitoring_instance_id: 'mi_trend',
                observed_at: '2026-04-24T09:35:00Z',
                received_at: '2026-04-24T09:35:01Z',
                agent_version: 'dev',
                fingerprint: 'fp-trend',
                cpu_usage_pct: 18,
                load_1: 0.7,
                load_5: 1.2,
                load_15: 1.5,
                mem_used_pct: 58,
                mem_available_bytes: 1610612736,
                mem_total_bytes: 8589934592,
                swap_used_pct: 0,
                disk_used_pct: 40,
                disk_total_bytes: 107374182400,
                inode_used_pct: 8,
                net_in_bytes_per_sec: 900,
                net_out_bytes_per_sec: 1800,
                cpu_iowait_pct: 4,
                cpu_steal_pct: 1,
                disk_read_bytes_per_sec: 2048,
                disk_write_bytes_per_sec: 3072,
                disk_busy_pct: 7,
                uptime_seconds: 6900,
                maintenance_context: false,
                is_backfilled: false,
                sync_batch_id: 'sync-trend-prev',
              },
              {
                monitoring_instance_id: 'mi_trend',
                observed_at: '2026-04-24T10:05:00Z',
                received_at: '2026-04-24T10:05:01Z',
                agent_version: 'dev',
                fingerprint: 'fp-trend',
                cpu_usage_pct: 21,
                load_1: 0.8,
                load_5: 1.6,
                load_15: 1.9,
                mem_used_pct: 62,
                mem_available_bytes: 1073741824,
                mem_total_bytes: 8589934592,
                swap_used_pct: 0,
                disk_used_pct: 41,
                disk_total_bytes: 107374182400,
                inode_used_pct: 9,
                net_in_bytes_per_sec: 1024,
                net_out_bytes_per_sec: 2048,
                cpu_iowait_pct: 6,
                cpu_steal_pct: 1.4,
                disk_read_bytes_per_sec: 3072,
                disk_write_bytes_per_sec: 4096,
                disk_busy_pct: 8,
                uptime_seconds: 7200,
                maintenance_context: false,
                is_backfilled: false,
                sync_batch_id: 'sync-trend-latest',
              },
            ],
            host_metric_points: [
              {
                observed_at: '2026-04-24T09:35:00Z',
                sample_count: 1,
                cpu_usage_pct: 18,
                mem_used_pct: 58,
                disk_used_pct: 40,
                inode_used_pct: 8,
                load_5: 1.2,
                load_1: 0.9,
                load_15: 1.4,
                swap_used_pct: 3,
                cpu_iowait_pct: 4,
                disk_busy_pct: 8,
                net_in_bytes_per_sec: 900,
                net_out_bytes_per_sec: 1800,
                disk_read_bytes_per_sec: 4096,
                disk_write_bytes_per_sec: 1024,
              },
              {
                observed_at: '2026-04-24T10:05:00Z',
                sample_count: 1,
                cpu_usage_pct: 21,
                mem_used_pct: 62,
                disk_used_pct: 41,
                inode_used_pct: 9,
                load_5: 1.6,
                load_1: 1.1,
                load_15: 1.7,
                swap_used_pct: 4,
                cpu_iowait_pct: 6,
                disk_busy_pct: 11,
                net_in_bytes_per_sec: 1024,
                net_out_bytes_per_sec: 2048,
                disk_read_bytes_per_sec: 5120,
                disk_write_bytes_per_sec: 1536,
              },
            ],
          }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([])),
    )

    const { container } = render(
      <MemoryRouter initialEntries={['/monitoring/mi_trend']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Trend Monitoring Instance' })).toBeInTheDocument(),
    )

    expect(container.querySelectorAll('.tb-lane').length).toBe(8)
    expect(container.querySelectorAll('.tb-board path.tb-main').length).toBeGreaterThanOrEqual(8)
    expect(container.querySelector('.tb-lane[data-lane="net"]')).not.toBeNull()
    expect(container.querySelectorAll('.tb-lane[data-lane="net"] path.tb-side').length).toBe(1)
    expect(container.querySelectorAll('.tb-lane[data-lane="mem"] path.tb-side').length).toBe(1)
    expect(container.querySelectorAll('.tb-lane[data-lane="load"] path.tb-side').length).toBe(2)
    expect(container.querySelectorAll('.tb-lane[data-lane="iowait"] path.tb-side').length).toBe(1)
    expect(container.querySelectorAll('.tb-lane[data-lane="io"] path.tb-side').length).toBe(1)
    expect(container.querySelector('.tb-lane[data-lane="inode"]')).not.toBeNull()
    expect(container.querySelectorAll('.tb-board details').length).toBe(0)
  })

  it('renders realtime trends from recent host samples before websocket messages arrive', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(
          mockJSONResponse(monitoringInstanceRecord({
            monitoring_instance_id: 'mi_seed',
            display_name: 'Seeded Realtime Monitoring Instance',
            binding_status: '已绑定',
            current_health_status: '正常',
            current_active_incident_count: 0,
            current_primary_issue_summary: '',
          })),
        )
        .mockResolvedValueOnce(
          mockJSONResponse({
            monitoring_instance_id: 'mi_seed',
            latest_host_sample: hostSampleRecord('mi_seed', {
              observed_at: '2026-04-24T10:00:05Z',
              cpu_usage_pct: 46,
              sync_batch_id: 'sync-seed-2',
            }),
            window: {
              key: 'realtime',
              started_at: '2026-04-24T09:00:05Z',
              ended_at: '2026-04-24T10:00:05Z',
              bucket_count: 720,
              available_started_at: '2026-04-24T10:00:00Z',
              available_ended_at: '2026-04-24T10:00:05Z',
              sample_count: 2,
            },
            recent_host_samples: [
              hostSampleRecord('mi_seed', {
                observed_at: '2026-04-24T10:00:00Z',
                cpu_usage_pct: 44,
                sync_batch_id: 'sync-seed-1',
              }),
              hostSampleRecord('mi_seed', {
                observed_at: '2026-04-24T10:00:05Z',
                cpu_usage_pct: 46,
                sync_batch_id: 'sync-seed-2',
              }),
            ],
          }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([])),
    )

    const { container } = render(
      <MemoryRouter initialEntries={['/monitoring/mi_seed?window=realtime']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Seeded Realtime Monitoring Instance' })).toBeInTheDocument(),
    )

    expect(container.querySelector('.tb-foot')).toHaveTextContent('实时')
    expect(container.querySelector('.tb-stamp')).toHaveTextContent(/最新/)
    expect(container.querySelectorAll('.tb-board path.tb-main').length).toBeGreaterThanOrEqual(4)
  })

  it('shows inline metric values on each chart at the shared hover time', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(
          mockJSONResponse(monitoringInstanceRecord({
            monitoring_instance_id: 'mi_hover',
            display_name: 'Hover Monitoring Instance',
            binding_status: '已绑定',
            current_health_status: '正常',
            current_active_incident_count: 0,
            current_primary_issue_summary: '',
          })),
        )
        .mockResolvedValueOnce(
          mockJSONResponse({
            monitoring_instance_id: 'mi_hover',
            latest_host_sample: hostSampleRecord('mi_hover', {
              observed_at: '2026-04-24T10:00:05Z',
              cpu_usage_pct: 42,
              mem_used_pct: 63,
              disk_used_pct: 61,
              inode_used_pct: 13,
              load_5: 0.9,
              cpu_iowait_pct: 7,
              net_in_bytes_per_sec: 4096,
              net_out_bytes_per_sec: 8192,
              sync_batch_id: 'sync-hover-2',
            }),
            window: {
              key: '24h',
              started_at: '2026-04-24T09:00:05Z',
              ended_at: '2026-04-24T10:00:05Z',
              bucket_count: 720,
              available_started_at: '2026-04-24T10:00:00Z',
              available_ended_at: '2026-04-24T10:00:05Z',
              sample_count: 2,
            },
            recent_host_samples: [
              hostSampleRecord('mi_hover', {
                observed_at: '2026-04-24T10:00:00Z',
                cpu_usage_pct: 40,
                mem_used_pct: 62,
                disk_used_pct: 60,
                inode_used_pct: 12,
                load_5: 0.8,
                cpu_iowait_pct: 6,
                net_in_bytes_per_sec: 2048,
                net_out_bytes_per_sec: 4096,
                sync_batch_id: 'sync-hover-1',
              }),
              hostSampleRecord('mi_hover', {
                observed_at: '2026-04-24T10:00:05Z',
                cpu_usage_pct: 42,
                mem_used_pct: 63,
                disk_used_pct: 61,
                inode_used_pct: 13,
                load_5: 0.9,
                cpu_iowait_pct: 7,
                net_in_bytes_per_sec: 4096,
                net_out_bytes_per_sec: 8192,
                sync_batch_id: 'sync-hover-2',
              }),
            ],
            host_metric_points: [
              {
                observed_at: '2026-04-24T10:00:00Z',
                sample_count: 1,
                cpu_usage_pct: 40,
                mem_used_pct: 62,
                disk_used_pct: 60,
                inode_used_pct: 12,
                load_5: 0.8,
                load_1: 0.6,
                load_15: 1.0,
                swap_used_pct: 2,
                cpu_iowait_pct: 6,
                disk_busy_pct: 8,
                net_in_bytes_per_sec: 2048,
                net_out_bytes_per_sec: 4096,
                disk_read_bytes_per_sec: 1024,
                disk_write_bytes_per_sec: 512,
              },
              {
                observed_at: '2026-04-24T10:00:05Z',
                sample_count: 1,
                cpu_usage_pct: 42,
                mem_used_pct: 63,
                disk_used_pct: 61,
                inode_used_pct: 13,
                load_5: 0.9,
                load_1: 0.7,
                load_15: 1.1,
                swap_used_pct: 3,
                cpu_iowait_pct: 7,
                disk_busy_pct: 9,
                net_in_bytes_per_sec: 4096,
                net_out_bytes_per_sec: 8192,
                disk_read_bytes_per_sec: 2048,
                disk_write_bytes_per_sec: 1024,
              },
            ],
          }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([])),
    )

    const { container } = render(
      <MemoryRouter initialEntries={['/monitoring/mi_hover']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Hover Monitoring Instance' })).toBeInTheDocument(),
    )

    const cpuSlider = screen.getByRole('slider', { name: 'CPU 使用率' })
    fireEvent.keyDown(cpuSlider, { key: 'End' })

    await waitFor(() =>
      expect(container.querySelectorAll('.tb-board .tb-cursor').length).toBe(8),
    )
    expect(container.querySelector('.tb-stamp')).toHaveTextContent('已锁定')

    const lane = (key: string) => container.querySelector(`.tb-lane[data-lane="${key}"]`) as HTMLElement
    expect(lane('cpu').querySelector('.hf-readout')).toHaveTextContent('42.0%')
    expect(lane('mem').querySelector('.hf-readout')).toHaveTextContent('63.0%')
    expect(lane('mem')).toHaveTextContent('交换 3.0%')
    expect(lane('disk').querySelector('.hf-readout')).toHaveTextContent('61.0%')
    expect(lane('inode').querySelector('.hf-readout')).toHaveTextContent('13.0%')
    expect(lane('net').querySelector('.hf-readout')).toHaveTextContent(/4\.0\s*KB\/s/)
    expect(lane('net')).toHaveTextContent('上行 8.0 KB/s')
    expect(lane('load')).toHaveTextContent('0.9')
    expect(lane('iowait').querySelector('.hf-readout')).toHaveTextContent('7.0%')
    expect(lane('iowait')).toHaveTextContent('繁忙 9.0%')
    expect(lane('io').querySelector('.hf-readout')).toHaveTextContent(/2\.0\s*KB\/s/)
  })

  it('renders an empty state when no host metric points are available', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(mockJSONResponse(monitoringInstanceRecord({ monitoring_instance_id: 'mi_empty', display_name: 'Empty Trend Monitoring Instance', binding_status: '已绑定' })))
        .mockResolvedValueOnce(
          mockJSONResponse({
            monitoring_instance_id: 'mi_empty',
            latest_host_sample: null,
            recent_host_samples: [],
          }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([])),
    )

    const { container } = render(
      <MemoryRouter initialEntries={['/monitoring/mi_empty']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Empty Trend Monitoring Instance' })).toBeInTheDocument(),
    )

    // No samples in the window: the section says so honestly without fabricating points.
    expect(screen.getByText('该窗口没有样本')).toBeInTheDocument()
    expect(container.querySelector('.tb-empty')).not.toBeNull()
    expect(screen.getByText('尚无样本')).toBeInTheDocument()
    const emptyFooter = container.querySelector('.tb-foot')?.textContent ?? ''
    expect(emptyFooter).toMatch(/近 24h/)
    expect(emptyFooter).not.toContain('近 24h ·')
    expect(emptyFooter).not.toContain('窗口区间未知')
  })

  it('says the window has no samples when every bucket is a gap', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(
          mockJSONResponse(
            monitoringInstanceRecord({
              monitoring_instance_id: 'mi_gaps',
              binding_status: '已绑定',
              current_health_status: '正常',
              current_active_incident_count: 0,
              current_primary_issue_summary: '',
            }),
          ),
        )
        .mockResolvedValueOnce(
          mockJSONResponse({
            monitoring_instance_id: 'mi_gaps',
            latest_host_sample: null,
            window: {
              key: '24h',
              started_at: '2026-04-23T10:00:00Z',
              ended_at: '2026-04-24T10:00:00Z',
              bucket_count: 2,
              available_started_at: null,
              available_ended_at: null,
              sample_count: 0,
            },
            host_metric_points: [
              {
                observed_at: '2026-04-24T09:00:00Z',
                sample_count: 0,
                cpu_usage_pct: null,
                mem_used_pct: null,
                disk_used_pct: null,
                inode_used_pct: null,
                load_5: null,
                cpu_iowait_pct: null,
                net_in_bytes_per_sec: null,
                net_out_bytes_per_sec: null,
              },
            ],
          }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([])),
    )

    const { container } = render(
      <MemoryRouter initialEntries={['/monitoring/mi_gaps']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Tokyo Edge' })).toBeInTheDocument(),
    )

    // Buckets exist but hold no samples, so the window is still reported as empty.
    expect(await screen.findByText('该窗口没有样本')).toBeInTheDocument()
    expect(container.querySelector('.tb-empty')).not.toBeNull()
    expect(container.querySelectorAll('.tb-board path.tb-main').length).toBe(0)
    expect(screen.queryByText('0.0')).not.toBeInTheDocument()
  })

  it('renders first-sync, incident, and event empty states when no related records exist yet', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(
          mockJSONResponse({
            monitoring_instance_id: 'mi_002',
            vps_id: 'vps_002',
            vps_lifecycle_status: 'active',
            is_current: true,
            ever_connected: false,
            display_name: 'Seoul Edge',
            region: 'ap-northeast-2',
            city: 'Seoul',
            provider: 'Hetzner',
            lifecycle_status: '待接入',
            monitoring_status: '启用',
            binding_status: '未绑定',
            labels: [],
            note: '',
            current_health_status: '正常',
            current_active_incident_count: 0,
            current_primary_issue_summary: '',
            created_at: '2026-04-20T00:00:00Z',
            updated_at: '2026-04-24T09:05:00Z',
          }),
        )
        .mockResolvedValueOnce(
          mockJSONResponse({
            monitoring_instance_id: 'mi_002',
            latest_host_sample: null,
          }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([])),
    )

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_002']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByText('该窗口没有样本')).toBeInTheDocument(),
    )
    expect(screen.getByRole('button', { name: '接入 agent…' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '升级/重新接入 agent…' })).not.toBeInTheDocument()
    expect(screen.queryByText('心跳与采样已落后')).not.toBeInTheDocument()
    expect(screen.queryByText('还没有来自这台主机的心跳')).not.toBeInTheDocument()
    // No incidents and no events: one quiet line, and 历史 stays reachable.
    expect(screen.getByText('暂无新的状态变更')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '历史' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: '活动' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: '记录' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: '证据' })).toBeInTheDocument()
  })

  it('keeps monitoring details visible when incidents and events fail to load', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(
          mockJSONResponse({
            monitoring_instance_id: 'mi_003',
            display_name: 'Singapore Edge',
            region: 'ap-southeast-1',
            city: 'Singapore',
            provider: 'AWS',
            lifecycle_status: '已接入',
            monitoring_status: '启用',
            binding_status: '已绑定',
            labels: ['sea'],
            note: '',
            current_health_status: '关注',
            last_heartbeat_at: '2026-04-24T09:00:00Z', last_trusted_online_at: '2026-04-24T09:00:00Z',
            last_sync_at: '2026-04-24T09:05:00Z',
            current_active_incident_count: 1,
            current_primary_issue_summary: '磁盘使用率偏高',
            created_at: '2026-04-20T00:00:00Z',
            updated_at: '2026-04-24T09:05:00Z',
          }),
        )
        .mockResolvedValueOnce(
          mockJSONResponse({
            monitoring_instance_id: 'mi_003',
            latest_host_sample: {
              monitoring_instance_id: 'mi_003',
              observed_at: '2026-04-24T09:05:00Z',
              received_at: '2026-04-24T09:05:02Z',
              agent_version: 'dev',
              fingerprint: 'fp-003',
              cpu_usage_pct: 18,
              load_1: 0.8,
              load_5: 0.6,
              load_15: 0.5,
              mem_used_pct: 71,
              mem_available_bytes: 1073741824,
              mem_total_bytes: 8589934592,
              swap_used_pct: 2,
              disk_used_pct: 88,
              disk_total_bytes: 107374182400,
              inode_used_pct: 23,
              net_in_bytes_per_sec: 2048,
              net_out_bytes_per_sec: 1024,
              cpu_iowait_pct: 1.1,
              cpu_steal_pct: 0.2,
              disk_read_bytes_per_sec: 4096,
              disk_write_bytes_per_sec: 8192,
              disk_busy_pct: 15,
              uptime_seconds: 10800,
              maintenance_context: false,
              is_backfilled: false,
              sync_batch_id: 'sync-003',
            },
          }),
        )
        .mockResolvedValueOnce(
          mockJSONResponse({ error: 'incidents unavailable' }, 503),
        )
        .mockResolvedValueOnce(mockJSONResponse({ error: 'events unavailable' }, 503)),
    )

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_003']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(
        screen.getByRole('heading', { name: 'Singapore Edge' }),
      ).toBeInTheDocument(),
    )
    // The page keeps rendering its own evidence while incidents/events fail.
    expect(screen.getByRole('heading', { name: '资源趋势' })).toBeInTheDocument()
    expect(screen.getByText(/incidents unavailable/)).toBeInTheDocument()
    expect(screen.getByText('events unavailable')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '重试加载活跃异常' })).toBeEnabled()
    expect(screen.getByRole('button', { name: '重试加载相关事件' })).toBeEnabled()
    expect(
      screen.queryByRole('heading', { name: '监控实例详情不可用' }),
    ).not.toBeInTheDocument()
  })

  it('retries failed incident and event loads without hiding monitoring details', async () => {
    const fetchMock = vi.fn((input: RequestInfo | URL) => {
      const path = String(input)
      if (path === '/api/monitoring-instances/mi_003') {
        return Promise.resolve(mockJSONResponse({
          monitoring_instance_id: 'mi_003',
          display_name: 'Singapore Edge',
          region: 'ap-southeast-1',
          city: 'Singapore',
          provider: 'AWS',
          lifecycle_status: '已接入',
          monitoring_status: '启用',
          binding_status: '已绑定',
          labels: ['sea'],
          note: '',
          current_health_status: '关注',
          last_heartbeat_at: '2026-04-24T09:00:00Z', last_trusted_online_at: '2026-04-24T09:00:00Z',
          last_sync_at: '2026-04-24T09:05:00Z',
          current_active_incident_count: 1,
          current_primary_issue_summary: '磁盘使用率偏高',
          created_at: '2026-04-20T00:00:00Z',
          updated_at: '2026-04-24T09:05:00Z',
        }))
      }
      if (path === '/api/monitoring-instances/mi_003/runtime-facts?window=24h&projection=detail') {
        return Promise.resolve(mockJSONResponse({
          monitoring_instance_id: 'mi_003',
          latest_host_sample: hostSampleRecord('mi_003', {
            cpu_usage_pct: 18,
            disk_used_pct: 88,
          }),
        }))
      }
      if (path.startsWith('/api/incidents?')) {
        if (fetchMock.mock.calls.filter((call) => String(call[0]).startsWith('/api/incidents?')).length > 1) {
          return Promise.resolve(mockJSONResponse([{
            incident_id: 'inc_retry',
            incident_class: 'monitoring_instance_disk_pressure',
            object_type: 'monitoring_instance',
            object_id: 'mi_003',
            severity: '告警',
            started_at: '2026-04-24T08:50:00Z',
            last_evaluated_at: '2026-04-24T09:05:00Z',
            source_summary: '磁盘使用率持续超过阈值',
          }]))
        }
        return Promise.resolve(mockJSONResponse({ error: 'incidents unavailable' }, 503))
      }
      if (path.startsWith('/api/events?')) {
        return Promise.resolve(mockJSONResponse({ error: 'events unavailable' }, 503))
      }
      if (path === '/api/monitoring-instances/mi_003/vps') {
        return Promise.resolve(mockJSONResponse([]))
      }
      return Promise.reject(new Error(`unexpected fetch ${path}`))
    })
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_003']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('button', { name: '重试加载活跃异常' })).toBeEnabled(),
    )
    fireEvent.click(screen.getByRole('button', { name: '重试加载活跃异常' }))
    await waitFor(() => {
      expect(document.querySelector('.hf-notice')?.textContent).toContain('活跃 1')
    })
    // The explicit primary issue summary wins over the incident summary.
    expect(screen.getByText('磁盘使用率偏高')).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: 'Singapore Edge' })).toBeInTheDocument()
  })

  it('renders the binding conflict as a notice row with a disposition dialog', async () => {
    const record = monitoringInstanceRecord()
    const fetchMock = vi.fn((input: RequestInfo | URL) => {
      const path = String(input)
      if (path === '/api/monitoring-instances/mi_conflict') return Promise.resolve(mockJSONResponse(record))
      if (path === '/api/monitoring-instances/mi_conflict/runtime-facts?window=24h&projection=detail') {
        return Promise.resolve(mockJSONResponse(emptyRuntimeFacts()))
      }
      if (path.startsWith('/api/incidents')) return Promise.resolve(mockJSONResponse([]))
      if (path.startsWith('/api/events')) return Promise.resolve(mockJSONResponse([]))
      if (path === '/api/monitoring-instances/mi_conflict/onboarding') {
        return Promise.resolve(mockJSONResponse(onboardingConflictState()))
      }
      if (path === '/api/monitoring-instances/mi_conflict/management-review') {
        return Promise.resolve(mockJSONResponse(managementReview(record)))
      }
      if (path === '/api/monitoring-instances/mi_conflict/vps') return Promise.resolve(mockJSONResponse([]))
      return Promise.resolve(mockJSONResponse({ error: `unexpected ${path}` }, 500))
    })
    vi.stubGlobal('fetch', fetchMock)
    render(
      <MemoryRouter initialEntries={['/monitoring/mi_conflict']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByText('绑定冲突待确认')).toBeInTheDocument())
    const conflictNotice = document.querySelector('.hf-notice[data-tone="alert"]')
    expect(conflictNotice).toContainElement(
      screen.getByRole('button', { name: '处置绑定冲突' }),
    )
    expect(screen.queryByRole('heading', { name: '绑定冲突处置' })).not.toBeInTheDocument()
    expect(document.querySelectorAll('.metric-card').length).toBe(0)
    // The conflict is still controllable from the management menu.
    openRuntimeMenu()
    expect(screen.getByRole('menuitem', { name: '升级/重新接入 agent…' })).toBeInTheDocument()
    fireEvent.keyDown(document, { key: 'Escape' })

    const dialog = await openBindingConflictDialog()
    await waitFor(() => expect(within(dialog).getByText('fp-current-1234567890')).toBeInTheDocument())
    expect(within(dialog).getByText('fp-pendi…uvwxyz')).toBeInTheDocument()
    expect(within(dialog).getByText(formatDateTime('2026-04-27T08:55:00Z'))).toBeInTheDocument()
    expect(within(dialog).getByText(formatDateTime('2026-04-27T09:04:00Z'))).toBeInTheDocument()
    expect(within(dialog).getByText('4')).toBeInTheDocument()
    expect(within(dialog).getByText(/同一台机器重装或合法替换/)).toBeInTheDocument()
    expect(within(dialog).getByRole('button', { name: '确认重绑定' })).toBeEnabled()
    expect(within(dialog).getByRole('button', { name: '拒绝新指纹' })).toBeEnabled()
    expect(within(dialog).getByRole('button', { name: '重置绑定' })).toBeEnabled()
    expect(fetchMock).toHaveBeenCalledWith('/api/monitoring-instances/mi_conflict/onboarding', {
      headers: { Accept: 'application/json' },
      cache: 'no-store',
        credentials: 'include',
    })
  })

  it('keeps monitoring instance detail visible when binding conflict metadata fails to load', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(mockJSONResponse(monitoringInstanceRecord()))
        .mockResolvedValueOnce(mockJSONResponse(emptyRuntimeFacts()))
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse({ error: 'onboarding unavailable' }, 503)),
    )

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_conflict']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Tokyo Edge' })).toBeInTheDocument(),
    )
    await waitFor(() => expect(screen.getByText('onboarding unavailable')).toBeInTheDocument())
    expect(screen.getByText('绑定冲突待确认')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '重试加载绑定冲突' })).toBeEnabled()
    expect(screen.queryByRole('button', { name: '处置绑定冲突' })).not.toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: '监控实例详情不可用' })).not.toBeInTheDocument()
  })

  it('keeps conflict disposition unavailable until conflict metadata is loaded', async () => {
    const onboarding = deferredResponse()
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(mockJSONResponse(monitoringInstanceRecord()))
      .mockResolvedValueOnce(mockJSONResponse(emptyRuntimeFacts()))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockImplementationOnce(() => onboarding.promise)
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_conflict']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByText('绑定冲突待确认')).toBeInTheDocument())
    await waitFor(() => expect(screen.getByText('正在加载…')).toBeInTheDocument())
    const trigger = screen.getByRole('button', { name: '处置绑定冲突' })
    expect(trigger).toBeDisabled()

    onboarding.resolve(mockJSONResponse(onboardingConflictState()))

    await waitFor(() => expect(trigger).toBeEnabled())
    const dialog = await openBindingConflictDialog()
    expect(within(dialog).getByRole('button', { name: '确认重绑定' })).toBeEnabled()
    expect(within(dialog).getByRole('button', { name: '拒绝新指纹' })).toBeEnabled()
    expect(within(dialog).getByRole('button', { name: '重置绑定' })).toBeEnabled()
  })

  it('does not transiently enable disposition action before conflict metadata finishes loading', async () => {
    const onboarding = deferredResponse()
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(mockJSONResponse(monitoringInstanceRecord()))
      .mockResolvedValueOnce(mockJSONResponse(emptyRuntimeFacts()))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockImplementationOnce(() => onboarding.promise)
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_conflict']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    // The very moment the conflict notice row mounts, the disposition button must
    // be disabled with the loading indicator, never transiently enabled before metadata arrives.
    await screen.findByText('绑定冲突待确认')
    const trigger = screen.getByRole('button', { name: '处置绑定冲突' })
    expect(trigger).toBeDisabled()
    expect(screen.getByText('正在加载…')).toBeInTheDocument()

    onboarding.resolve(mockJSONResponse(onboardingConflictState()))
    await waitFor(() => expect(trigger).toBeEnabled())
    expect(screen.queryByText('正在加载…')).not.toBeInTheDocument()
  })


  it('confirms a pending monitoring instance rebind from monitoring instance detail and clears the notice', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(mockJSONResponse(monitoringInstanceRecord()))
      .mockResolvedValueOnce(mockJSONResponse(emptyRuntimeFacts()))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse(onboardingConflictState()))
      .mockResolvedValueOnce(
        mockJSONResponse(
          onboardingConflictState({
            binding_status: '已绑定',
            phase: '已绑定，等待稳定观测',
            pending_binding: undefined,
            updated_at: '2026-04-27T09:20:00Z',
          }),
        ),
      )
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_conflict']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    const disposition = await openBindingConflictDialog()
    fireEvent.click(within(disposition).getByRole('button', { name: '确认重绑定' }))
    const rebindDialog = await screen.findByRole('alertdialog', { name: '确认重绑定' })
    expect(fetchMock).toHaveBeenCalledTimes(5)
    fireEvent.click(within(rebindDialog).getByRole('button', { name: '确认重绑定' }))

    await waitFor(() =>
      expect(screen.queryByRole('heading', { name: '处置绑定冲突' })).not.toBeInTheDocument(),
    )
    await waitFor(() => expect(screen.queryByText('绑定冲突待确认')).not.toBeInTheDocument())
    expect(fetchMock).toHaveBeenCalledWith('/api/monitoring-instances/mi_conflict/binding/confirm-rebind', {
      method: 'POST',
      headers: { Accept: 'application/json' },
      cache: 'no-store',
        credentials: 'include',
    })
  })

  it('rejects a pending fingerprint from monitoring instance detail', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(mockJSONResponse(monitoringInstanceRecord()))
      .mockResolvedValueOnce(mockJSONResponse(emptyRuntimeFacts()))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse(onboardingConflictState()))
      .mockResolvedValueOnce(
        mockJSONResponse(
          onboardingConflictState({ binding_status: '已绑定', pending_binding: undefined }),
        ),
      )
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_conflict']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    const disposition = await openBindingConflictDialog()
    expect(within(disposition).getByRole('button', { name: '重置绑定' })).toBeEnabled()

    fireEvent.click(within(disposition).getByRole('button', { name: '拒绝新指纹' }))
    const rejectDialog = await screen.findByRole('alertdialog', { name: '拒绝新指纹' })
    expect(fetchMock).toHaveBeenCalledTimes(5)
    fireEvent.click(within(rejectDialog).getByRole('button', { name: '拒绝新指纹' }))
    await waitFor(() =>
      expect(fetchMock).toHaveBeenCalledWith('/api/monitoring-instances/mi_conflict/binding/reject-pending', {
        method: 'POST',
        headers: { Accept: 'application/json' },
        cache: 'no-store',
        credentials: 'include',
      }),
    )
    await waitFor(() =>
      expect(screen.queryByRole('heading', { name: '处置绑定冲突' })).not.toBeInTheDocument(),
    )
    await waitFor(() => expect(screen.queryByText('绑定冲突待确认')).not.toBeInTheDocument())
  })

  it('resets monitoring instance binding from monitoring instance detail and returns to the unbound state', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(mockJSONResponse(monitoringInstanceRecord()))
      .mockResolvedValueOnce(mockJSONResponse(emptyRuntimeFacts()))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse(onboardingConflictState()))
      .mockResolvedValueOnce(
        mockJSONResponse(
          onboardingConflictState({
            binding_status: '未绑定',
            phase: '未开始接入',
            pending_binding: undefined,
            current_binding_fingerprint_summary: '',
          }),
        ),
      )
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_conflict']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    const disposition = await openBindingConflictDialog()
    fireEvent.click(within(disposition).getByRole('button', { name: '重置绑定' }))
    const resetDialog = await screen.findByRole('alertdialog', { name: '重置绑定' })
    expect(fetchMock).toHaveBeenCalledTimes(5)
    fireEvent.click(within(resetDialog).getByRole('button', { name: '重置绑定' }))

    await waitFor(() =>
      expect(fetchMock).toHaveBeenCalledWith('/api/monitoring-instances/mi_conflict/binding/reset', {
        method: 'POST',
        headers: { Accept: 'application/json' },
        cache: 'no-store',
        credentials: 'include',
      }),
    )
    await waitFor(() =>
      expect(screen.queryByRole('heading', { name: '处置绑定冲突' })).not.toBeInTheDocument(),
    )
    // The unbound state is announced by the status band.
    expect(screen.getAllByText('未绑定').length).toBeGreaterThanOrEqual(1)
  })

  it('keeps binding action errors inside the confirmation modal and preserves the notice row', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(mockJSONResponse(monitoringInstanceRecord()))
      .mockResolvedValueOnce(mockJSONResponse(emptyRuntimeFacts()))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse(onboardingConflictState()))
      .mockResolvedValueOnce(mockJSONResponse({ error: 'invalid binding transition' }, 409))
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_conflict']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    const disposition = await openBindingConflictDialog()
    fireEvent.click(within(disposition).getByRole('button', { name: '重置绑定' }))
    const resetDialog = await screen.findByRole('alertdialog', { name: '重置绑定' })
    expect(fetchMock).toHaveBeenCalledTimes(5)
    fireEvent.click(within(resetDialog).getByRole('button', { name: '重置绑定' }))

    await waitFor(() =>
      expect(within(screen.getByRole('alertdialog', { name: '重置绑定' })).getByRole('alert')).toHaveTextContent('invalid binding transition'),
    )
    expect(screen.getByRole('heading', { name: 'Tokyo Edge' })).toBeInTheDocument()
    expect(screen.getByText('绑定冲突待确认')).toBeInTheDocument()
  })

  it('shows the new route core data without stale activity while route-specific requests are still in flight', async () => {
    const mi001Response = deferredResponse()
    const nd001Runtime = deferredResponse()
    const nd001Incidents = deferredResponse()
    const nd001Events = deferredResponse()
    const mi002Response = deferredResponse()
    const nd002Runtime = deferredResponse()
    const nd002Incidents = deferredResponse()
    const nd002Events = deferredResponse()

    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockImplementationOnce(() => mi001Response.promise)
        .mockImplementationOnce(() => nd001Runtime.promise)
        .mockImplementationOnce(() => nd001Incidents.promise)
        .mockImplementationOnce(() => nd001Events.promise)
        .mockImplementationOnce(() => mi002Response.promise)
        .mockImplementationOnce(() => nd002Runtime.promise)
        .mockImplementationOnce(() => nd002Incidents.promise)
        .mockImplementationOnce(() => nd002Events.promise),
    )

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_001']}>
        <MonitoringDetailTestHarness />
      </MemoryRouter>,
    )

    fireEvent.click(screen.getByRole('button', { name: 'switch monitoring instance' }))

    await waitFor(() => expect(fetch).toHaveBeenCalledTimes(8))

    mi002Response.resolve(
      mockJSONResponse({
        monitoring_instance_id: 'mi_002',
        vps_id: 'vps_002',
        vps_lifecycle_status: 'active',
        is_current: true,
        ever_connected: true,
        display_name: 'Seoul Edge',
        region: 'ap-northeast-2',
        city: 'Seoul',
        provider: 'Hetzner',
        lifecycle_status: '已接入',
        monitoring_status: '启用',
        binding_status: '已绑定',
        labels: ['kr'],
        note: '',
        current_health_status: '正常',
        last_heartbeat_at: '2026-04-24T10:00:00Z', last_trusted_online_at: '2026-04-24T10:00:00Z',
        last_sync_at: '2026-04-24T10:05:00Z',
        current_active_incident_count: 0,
        current_primary_issue_summary: '',
        created_at: '2026-04-20T00:00:00Z',
        updated_at: '2026-04-24T10:05:00Z',
      }),
    )
    nd002Runtime.resolve(
      mockJSONResponse({
        monitoring_instance_id: 'mi_002',
        latest_host_sample: {
          monitoring_instance_id: 'mi_002',
          observed_at: '2026-04-24T10:05:00Z',
          received_at: '2026-04-24T10:05:02Z',
          agent_version: 'dev',
          fingerprint: 'fp-002',
          cpu_usage_pct: 9,
          load_1: 0.2,
          load_5: 0.2,
          load_15: 0.2,
          mem_used_pct: 54,
          mem_available_bytes: 3221225472,
          mem_total_bytes: 8589934592,
          swap_used_pct: 0,
          disk_used_pct: 40,
          disk_total_bytes: 107374182400,
          inode_used_pct: 8,
          net_in_bytes_per_sec: 1024,
          net_out_bytes_per_sec: 2048,
          cpu_iowait_pct: 0.2,
          cpu_steal_pct: 0.1,
          disk_read_bytes_per_sec: 1024,
          disk_write_bytes_per_sec: 2048,
          disk_busy_pct: 2,
          uptime_seconds: 3600,
          maintenance_context: false,
          is_backfilled: false,
          sync_batch_id: 'sync-002',
        },
      }),
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Seoul Edge' })).toBeInTheDocument(),
    )
    // Watchtower main view has 8 metric cards (sample is non-null for mi_002)
    expect(
      screen.queryByRole('heading', { name: 'Tokyo Edge' }),
    ).not.toBeInTheDocument()

    mi001Response.resolve(
      mockJSONResponse({
        monitoring_instance_id: 'mi_001',
        display_name: 'Tokyo Edge',
        region: 'ap-northeast-1',
        city: 'Tokyo',
        provider: 'Vultr',
        lifecycle_status: '已接入',
        monitoring_status: '启用',
        binding_status: '已绑定',
        labels: ['jp'],
        note: '',
        current_health_status: '告警',
        last_heartbeat_at: '2026-04-24T09:00:00Z', last_trusted_online_at: '2026-04-24T09:00:00Z',
        last_sync_at: '2026-04-24T09:05:00Z',
        current_active_incident_count: 1,
        current_primary_issue_summary: '旧监控实例异常',
        created_at: '2026-04-20T00:00:00Z',
        updated_at: '2026-04-24T09:05:00Z',
      }),
    )
    nd001Runtime.resolve(
      mockJSONResponse({
        monitoring_instance_id: 'mi_001',
        latest_host_sample: null,
      }),
    )
    nd001Incidents.resolve(
      mockJSONResponse([
        {
          incident_id: 'inc_old',
          incident_class: 'monitoring_instance_disk_pressure',
          object_type: 'monitoring_instance',
          object_id: 'mi_001',
          severity: '严重',
          started_at: '2026-04-24T09:00:00Z',
          last_evaluated_at: '2026-04-24T09:05:00Z',
          source_summary: '旧监控实例异常摘要',
        },
      ]),
    )
    nd001Events.resolve(
      mockJSONResponse([
        {
          event_id: 'evt_old',
          incident_id: 'inc_old',
          incident_class: 'monitoring_instance_disk_pressure',
          object_type: 'monitoring_instance',
          object_id: 'mi_001',
          event_type: 'incident_started',
          severity: '严重',
          summary: '旧监控实例事件',
          created_at: '2026-04-24T09:05:00Z',
        },
      ]),
    )

    nd002Incidents.resolve(
      mockJSONResponse([
        {
          incident_id: 'inc_new',
          incident_class: 'monitoring_instance_resource_pressure',
          object_type: 'monitoring_instance',
          object_id: 'mi_002',
          severity: '关注',
          started_at: '2026-04-24T10:00:00Z',
          last_evaluated_at: '2026-04-24T10:05:00Z',
          source_summary: '新监控实例异常摘要',
        },
      ]),
    )
    nd002Events.resolve(
      mockJSONResponse([
        {
          event_id: 'evt_new',
          incident_id: 'inc_new',
          incident_class: 'monitoring_instance_resource_pressure',
          object_type: 'monitoring_instance',
          object_id: 'mi_002',
          event_type: 'incident_started',
          severity: '关注',
          summary: '新监控实例事件',
          created_at: '2026-04-24T10:05:00Z',
        },
      ]),
    )

    expect(screen.queryByText('旧监控实例异常摘要')).not.toBeInTheDocument()
    expect(screen.queryByText('旧监控实例事件')).not.toBeInTheDocument()
  })

  it('renders runtime controls and applies light maintenance actions from the detail page', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockJSONResponse({
          monitoring_instance_id: 'mi_maintenance',
          display_name: 'Tokyo Edge',
          region: 'ap-northeast-1',
          city: 'Tokyo',
          provider: 'Vultr',
          lifecycle_status: '已接入',
          monitoring_status: '维护中',
          binding_status: '已绑定',
          labels: ['core'],
          note: '',
          current_health_status: '正常',
          last_heartbeat_at: '2026-04-24T09:00:00Z', last_trusted_online_at: '2026-04-24T09:00:00Z',
          last_sync_at: '2026-04-24T09:05:00Z',
          current_active_incident_count: 0,
          current_primary_issue_summary: '',
          created_at: '2026-04-20T00:00:00Z',
          updated_at: '2026-04-24T09:05:00Z',
        }),
      )
      .mockResolvedValueOnce(
        mockJSONResponse({
          monitoring_instance_id: 'mi_maintenance',
          latest_host_sample: null,
        }),
      )
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(
        mockJSONResponse(
          managementReview(
            monitoringInstanceRecord({
              monitoring_instance_id: 'mi_maintenance',
              display_name: 'Tokyo Edge',
              monitoring_status: '维护中',
              binding_status: '已绑定',
              current_health_status: '正常',
              last_heartbeat_at: '2026-04-24T09:00:00Z', last_trusted_online_at: '2026-04-24T09:00:00Z',
              last_sync_at: '2026-04-24T09:05:00Z',
              current_active_incident_count: 0,
              current_primary_issue_summary: '',
              updated_at: '2026-04-24T09:05:00Z',
            }),
          ),
        ),
      )
      .mockResolvedValueOnce(
        mockJSONResponse({
          monitoring_instance_id: 'mi_maintenance',
          display_name: 'Tokyo Edge',
          region: 'ap-northeast-1',
          city: 'Tokyo',
          provider: 'Vultr',
          lifecycle_status: '已接入',
          monitoring_status: '启用',
          binding_status: '已绑定',
          labels: ['core'],
          note: '',
          current_health_status: '正常',
          last_heartbeat_at: '2026-04-24T09:00:00Z', last_trusted_online_at: '2026-04-24T09:00:00Z',
          last_sync_at: '2026-04-24T09:05:00Z',
          current_active_incident_count: 0,
          current_primary_issue_summary: '',
          created_at: '2026-04-20T00:00:00Z',
          updated_at: '2026-04-24T09:15:00Z',
        }),
      )
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_maintenance']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Tokyo Edge' })).toBeInTheDocument(),
    )

    openRuntimeMenu()
    fireEvent.click(screen.getByRole('menuitem', { name: '退出维护' }))

    await waitFor(() =>
      expect(fetchMock).toHaveBeenNthCalledWith(6, '/api/monitoring-instances/mi_maintenance/runtime/exit-maintenance', expect.anything()),
    )
    openRuntimeMenu()
    expect(screen.getByRole('menuitem', { name: '进入维护' })).toBeInTheDocument()
    expect(fetchMock).toHaveBeenNthCalledWith(6, '/api/monitoring-instances/mi_maintenance/runtime/exit-maintenance', {
      method: 'POST',
      headers: { Accept: 'application/json' },
      cache: 'no-store',
        credentials: 'include',
    })
  })

  it('requires strong confirmation before pausing monitoringInstance monitoring from the detail page', async () => {
    const confirmMock = vi.spyOn(window, 'confirm').mockReturnValue(true)
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockJSONResponse({
          monitoring_instance_id: 'mi_001',
          display_name: 'Tokyo Edge',
          region: 'ap-northeast-1',
          city: 'Tokyo',
          provider: 'Vultr',
          lifecycle_status: '已接入',
          monitoring_status: '启用',
          binding_status: '已绑定',
          labels: ['core'],
          note: '',
          current_health_status: '正常',
          last_heartbeat_at: '2026-04-24T09:00:00Z', last_trusted_online_at: '2026-04-24T09:00:00Z',
          last_sync_at: '2026-04-24T09:05:00Z',
          current_active_incident_count: 0,
          current_primary_issue_summary: '',
          created_at: '2026-04-20T00:00:00Z',
          updated_at: '2026-04-24T09:05:00Z',
        }),
      )
      .mockResolvedValueOnce(
        mockJSONResponse({
          monitoring_instance_id: 'mi_001',
          latest_host_sample: null,
        }),
      )
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(
        mockJSONResponse(
          managementReview(
            monitoringInstanceRecord({
              monitoring_instance_id: 'mi_001',
              display_name: 'Tokyo Edge',
              monitoring_status: '启用',
              binding_status: '已绑定',
              current_health_status: '正常',
              last_heartbeat_at: '2026-04-24T09:00:00Z', last_trusted_online_at: '2026-04-24T09:00:00Z',
              last_sync_at: '2026-04-24T09:05:00Z',
              current_active_incident_count: 0,
              current_primary_issue_summary: '',
              updated_at: '2026-04-24T09:05:00Z',
            }),
          ),
        ),
      )
      .mockResolvedValueOnce(
        mockJSONResponse(
          managementReview(
            monitoringInstanceRecord({
              monitoring_instance_id: 'mi_001',
              display_name: 'Tokyo Edge',
              monitoring_status: '启用',
              binding_status: '已绑定',
              current_health_status: '正常',
              last_heartbeat_at: '2026-04-24T09:00:00Z', last_trusted_online_at: '2026-04-24T09:00:00Z',
              last_sync_at: '2026-04-24T09:05:00Z',
              current_active_incident_count: 0,
              current_primary_issue_summary: '',
              updated_at: '2026-04-24T09:05:00Z',
            }),
          ),
        ),
      )
      .mockResolvedValueOnce(
        mockJSONResponse(
          managementReview(
            monitoringInstanceRecord({
              monitoring_instance_id: 'mi_001',
              display_name: 'Tokyo Edge',
              monitoring_status: '启用',
              binding_status: '已绑定',
              current_health_status: '正常',
              last_heartbeat_at: '2026-04-24T09:00:00Z', last_trusted_online_at: '2026-04-24T09:00:00Z',
              last_sync_at: '2026-04-24T09:05:00Z',
              current_active_incident_count: 0,
              current_primary_issue_summary: '',
              updated_at: '2026-04-24T09:05:00Z',
            }),
          ),
        ),
      )
      .mockResolvedValueOnce(
        mockJSONResponse({
          monitoring_instance_id: 'mi_001',
          display_name: 'Tokyo Edge',
          region: 'ap-northeast-1',
          city: 'Tokyo',
          provider: 'Vultr',
          lifecycle_status: '已接入',
          monitoring_status: '暂停',
          binding_status: '已绑定',
          labels: ['core'],
          note: '',
          current_health_status: '正常',
          last_heartbeat_at: '2026-04-24T09:00:00Z', last_trusted_online_at: '2026-04-24T09:00:00Z',
          last_sync_at: '2026-04-24T09:05:00Z',
          current_active_incident_count: 0,
          current_primary_issue_summary: '',
          created_at: '2026-04-20T00:00:00Z',
          updated_at: '2026-04-24T09:20:00Z',
        }),
      )
    const fetchSpy = vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      const path = String(input)
      if (path === '/api/monitoring-instances/mi_001/management-review') {
        return Promise.resolve(mockJSONResponse(managementReview(monitoringInstanceRecord({
          monitoring_instance_id: 'mi_001',
          display_name: 'Tokyo Edge',
          monitoring_status: '启用',
          binding_status: '已绑定',
          current_health_status: '正常',
          last_heartbeat_at: '2026-04-24T09:00:00Z', last_trusted_online_at: '2026-04-24T09:00:00Z',
          last_sync_at: '2026-04-24T09:05:00Z',
          current_active_incident_count: 0,
          current_primary_issue_summary: '',
          updated_at: '2026-04-24T09:05:00Z',
        }))))
      }
      if (path === '/api/monitoring-instances/mi_001/runtime/pause' && init?.method === 'POST') {
        return Promise.resolve(mockJSONResponse({
          monitoring_instance_id: 'mi_001',
          display_name: 'Tokyo Edge',
          region: 'ap-northeast-1',
          city: 'Tokyo',
          provider: 'Vultr',
          lifecycle_status: '已接入',
          monitoring_status: '暂停',
          binding_status: '已绑定',
          labels: ['core'],
          note: '',
          current_health_status: '正常',
          last_heartbeat_at: '2026-04-24T09:00:00Z', last_trusted_online_at: '2026-04-24T09:00:00Z',
          last_sync_at: '2026-04-24T09:05:00Z',
          current_active_incident_count: 0,
          current_primary_issue_summary: '',
          created_at: '2026-04-20T00:00:00Z',
          updated_at: '2026-04-24T09:20:00Z',
        }))
      }
      return fetchMock(input, init)
    })
    vi.stubGlobal('fetch', fetchSpy)

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_001']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Tokyo Edge' })).toBeInTheDocument(),
    )

    openRuntimeMenu()
    const pauseButton = screen.getByRole('menuitem', { name: '暂停监控' })
    fireEvent.click(pauseButton)

    expect(screen.getByRole('alertdialog', { name: '确认暂停监控实例监控' })).toBeInTheDocument()
    expect(screen.getByText('当前：监控运行状态为启用。')).toBeInTheDocument()
    expect(screen.getByText('监控运行状态变为暂停。')).toBeInTheDocument()
    expect(
      screen.getByText(
        '会停止主机指标采集，并停止该监控实例承担的探针执行。趋势图会从此开始出现数据空档。',
      ),
    ).toBeInTheDocument()
    expect(screen.getByText('不会删除历史事件、观测记录或 agent 绑定关系。')).toBeInTheDocument()
    expect(fetchSpy.mock.calls.filter(([url, request]) => (
      String(url) === '/api/monitoring-instances/mi_001/runtime/pause' && request?.method === 'POST'
    ))).toEqual([])

    fireEvent.click(screen.getByRole('button', { name: '取消' }))
    expect(screen.queryByRole('heading', { name: '确认暂停监控实例监控' })).not.toBeInTheDocument()
    expect(fetchSpy.mock.calls.filter(([url, request]) => (
      String(url) === '/api/monitoring-instances/mi_001/runtime/pause' && request?.method === 'POST'
    ))).toEqual([])
    await waitFor(() => expect(screen.getByRole('button', { name: '管理' })).toHaveFocus())

    openRuntimeMenu()
    fireEvent.click(screen.getByRole('menuitem', { name: '暂停监控' }))
    const confirmPause = await screen.findByRole('button', { name: '确认暂停监控' })
    await waitFor(() => expect(confirmPause).toBeEnabled())
    fireEvent.click(confirmPause)

    expect(confirmMock).not.toHaveBeenCalled()
    await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
    await waitFor(() => expect(screen.getByRole('button', { name: '管理' })).toHaveFocus())
    openRuntimeMenu()
    expect(screen.getByRole('menuitem', { name: '恢复监控' })).toBeInTheDocument()
    await waitFor(() => {
      const post = fetchSpy.mock.calls.find(([url, request]) => (
        String(url) === '/api/monitoring-instances/mi_001/runtime/pause' && request?.method === 'POST'
      ))
      expect(JSON.parse(String(post?.[1]?.body))).toEqual({
        preview_digest: 'review-digest',
        confirm_shared_impact: false,
      })
    })
  })

  it('shows maintenance-state current copy when pausing from a maintenance monitoring detail view', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(
          mockJSONResponse(
            monitoringInstanceRecord({
              monitoring_instance_id: 'mi_maintenance_pause',
              binding_status: '已绑定',
              monitoring_status: '维护中',
              current_health_status: '正常',
              current_primary_issue_summary: '',
            }),
          ),
        )
        .mockResolvedValueOnce(mockJSONResponse(emptyRuntimeFacts('mi_maintenance_pause')))
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([])),
    )

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_maintenance_pause']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Tokyo Edge' })).toBeInTheDocument(),
    )

    openRuntimeMenu()
    fireEvent.click(screen.getByRole('menuitem', { name: '暂停监控' }))

    expect(screen.getByRole('alertdialog', { name: '确认暂停监控实例监控' })).toBeInTheDocument()
    expect(screen.getByText('当前：监控运行状态为维护中。')).toBeInTheDocument()
  })

  it('keeps the pause confirmation visible and reusable after a pause API failure', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockJSONResponse(
          monitoringInstanceRecord({
            monitoring_instance_id: 'mi_pause_error',
            binding_status: '已绑定',
            monitoring_status: '启用',
            current_health_status: '正常',
            current_primary_issue_summary: '',
          }),
        ),
      )
      .mockResolvedValueOnce(mockJSONResponse(emptyRuntimeFacts('mi_pause_error')))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(
        mockJSONResponse(
          managementReview(
            monitoringInstanceRecord({
              monitoring_instance_id: 'mi_pause_error',
              binding_status: '已绑定',
              monitoring_status: '启用',
              current_health_status: '正常',
              current_primary_issue_summary: '',
            }),
          ),
        ),
      )
      .mockResolvedValueOnce(
        mockJSONResponse(
          managementReview(
            monitoringInstanceRecord({
              monitoring_instance_id: 'mi_pause_error',
              binding_status: '已绑定',
              monitoring_status: '启用',
              current_health_status: '正常',
              current_primary_issue_summary: '',
            }),
          ),
        ),
      )
      .mockResolvedValueOnce(mockJSONResponse({ error: 'pause failed' }, 500))
      .mockResolvedValueOnce(
        mockJSONResponse(
          monitoringInstanceRecord({
            monitoring_instance_id: 'mi_pause_error',
            binding_status: '已绑定',
            monitoring_status: '暂停',
            current_health_status: '正常',
            current_primary_issue_summary: '',
            updated_at: '2026-04-27T09:40:00Z',
          }),
        ),
      )
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_pause_error']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Tokyo Edge' })).toBeInTheDocument(),
    )

    openRuntimeMenu()
    fireEvent.click(screen.getByRole('menuitem', { name: '暂停监控' }))
    const confirmPause = await screen.findByRole('button', { name: '确认暂停监控' })
    await waitFor(() => expect(confirmPause).toBeEnabled())
    fireEvent.click(confirmPause)


    await waitFor(() => expect(screen.getByText('pause failed')).toBeInTheDocument())
    expect(screen.getByRole('alertdialog', { name: '确认暂停监控实例监控' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '确认暂停监控' })).toBeEnabled()

    fireEvent.click(screen.getByRole('button', { name: '确认暂停监控' }))

    await waitFor(() =>
      expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument(),
    )
    openRuntimeMenu()
    expect(screen.getByRole('menuitem', { name: '恢复监控' })).toBeInTheDocument()
    expect(fetchMock).toHaveBeenNthCalledWith(7, '/api/monitoring-instances/mi_pause_error/runtime/pause', {
      method: 'POST',
      headers: {
        Accept: 'application/json',
        'Content-Type': 'application/json',
      },
      body: JSON.stringify({
        preview_digest: 'review-digest',
        confirm_shared_impact: false,
      }),
      cache: 'no-store',
      credentials: 'include',
    })
    expect(fetchMock).toHaveBeenNthCalledWith(8, '/api/monitoring-instances/mi_pause_error/runtime/pause', {
      method: 'POST',
      headers: {
        Accept: 'application/json',
        'Content-Type': 'application/json',
      },
      body: JSON.stringify({
        preview_digest: 'review-digest',
        confirm_shared_impact: false,
      }),
      cache: 'no-store',
      credentials: 'include',
    })
  })
  it('sends preview digest and shared-impact confirmation when pausing a shared monitoring instance from the detail page', async () => {
    const id = 'mi_shared_pause'
    const record = activeMonitoringRecord(id, 'Shared Edge')
    const paused = { ...record, monitoring_status: '暂停', updated_at: '2026-04-27T09:20:00Z' }
    const fetchMock = detailFetch(id, record, (path, init) => {
      if (path === `/api/monitoring-instances/${id}/management-review`) {
        return Promise.resolve(mockJSONResponse(managementReview(record, {
          dependency_impacts: sharedMonitoringImpacts(id),
          preview_digest: 'shared-pause-digest',
        })))
      }
      if (path === `/api/monitoring-instances/${id}/runtime/pause` && init?.method === 'POST') {
        return Promise.resolve(mockJSONResponse(paused))
      }
      return null
    })
    vi.stubGlobal('fetch', fetchMock)
    renderMonitoringDetail(id)

    await waitFor(() => expect(screen.getByRole('heading', { name: 'Shared Edge' })).toBeInTheDocument())
    openRuntimeMenu()
    fireEvent.click(screen.getByRole('menuitem', { name: '暂停监控' }))

    const dialog = await screen.findByRole('alertdialog', { name: '确认暂停监控实例监控' })
    expect(await within(dialog).findByText('共享影响摘要 shared-pause-digest')).toBeInTheDocument()
    const confirm = within(dialog).getByRole('button', { name: '确认暂停监控' })
    expect(confirm).toBeDisabled()
    fireEvent.click(within(dialog).getByRole('checkbox'))
    expect(confirm).toBeEnabled()
    fireEvent.click(confirm)

    await waitFor(() => {
      const post = fetchMock.mock.calls.find(([url, request]) => (
        String(url) === `/api/monitoring-instances/${id}/runtime/pause` && request?.method === 'POST'
      ))
      expect(JSON.parse(String(post?.[1]?.body))).toEqual({
        preview_digest: 'shared-pause-digest',
        confirm_shared_impact: true,
      })
    })
  })

  it('blocks pause until the management review loads, then sends the digest without shared confirmation', async () => {
    const id = 'mi_plain_pause'
    const record = activeMonitoringRecord(id, 'Plain Edge')
    const paused = { ...record, monitoring_status: '暂停', updated_at: '2026-04-27T09:20:00Z' }
    const review = deferredResponse()
    const fetchMock = detailFetch(id, record, (path, init) => {
      if (path === `/api/monitoring-instances/${id}/management-review`) return review.promise
      if (path === `/api/monitoring-instances/${id}/runtime/pause` && init?.method === 'POST') {
        return Promise.resolve(mockJSONResponse(paused))
      }
      return null
    })
    vi.stubGlobal('fetch', fetchMock)
    renderMonitoringDetail(id)

    await waitFor(() => expect(screen.getByRole('heading', { name: 'Plain Edge' })).toBeInTheDocument())
    openRuntimeMenu()
    fireEvent.click(screen.getByRole('menuitem', { name: '暂停监控' }))
    const dialog = await screen.findByRole('alertdialog', { name: '确认暂停监控实例监控' })
    expect(within(dialog).getByText('管理审查尚未就绪，暂不能暂停。')).toBeInTheDocument()
    expect(within(dialog).getByRole('button', { name: '确认暂停监控' })).toBeDisabled()

    await act(async () => {
      review.resolve(mockJSONResponse(managementReview(record, { preview_digest: 'plain-pause-digest' })))
    })

    expect(within(dialog).queryByText('管理审查尚未就绪，暂不能暂停。')).not.toBeInTheDocument()
    expect(within(dialog).queryByRole('checkbox')).not.toBeInTheDocument()
    fireEvent.click(within(dialog).getByRole('button', { name: '确认暂停监控' }))

    await waitFor(() => {
      const post = fetchMock.mock.calls.find(([url, request]) => (
        String(url) === `/api/monitoring-instances/${id}/runtime/pause` && request?.method === 'POST'
      ))
      expect(JSON.parse(String(post?.[1]?.body))).toEqual({
        preview_digest: 'plain-pause-digest',
        confirm_shared_impact: false,
      })
    })
  })

  it('reloads the management review after a stale pause and resubmits the fresh digest', async () => {
    const id = 'mi_stale_pause'
    const record = activeMonitoringRecord(id, 'Stale Pause Edge')
    const paused = { ...record, monitoring_status: '暂停', updated_at: '2026-04-27T09:20:00Z' }
    let reviewGets = 0
    const posts: Array<Record<string, unknown>> = []
    const freshReview = deferredResponse()
    const fetchMock = detailFetch(id, record, (path, init) => {
      if (path === `/api/monitoring-instances/${id}/management-review`) {
        reviewGets += 1
        if (!posts.length) {
          return Promise.resolve(mockJSONResponse(managementReview(record, {
            dependency_impacts: sharedMonitoringImpacts(id),
            preview_digest: 'pause-digest-old',
          })))
        }
        return freshReview.promise
      }
      if (path === `/api/monitoring-instances/${id}/runtime/pause` && init?.method === 'POST') {
        posts.push(JSON.parse(String(init.body ?? 'null')) as Record<string, unknown>)
        if (posts.length === 1) {
          return Promise.resolve(mockJSONResponse({
            error: 'management review stale',
            code: 'management_review_stale',
          }, 409))
        }
        return Promise.resolve(mockJSONResponse(paused))
      }
      return null
    })
    vi.stubGlobal('fetch', fetchMock)
    renderMonitoringDetail(id)

    await waitFor(() => expect(screen.getByRole('heading', { name: 'Stale Pause Edge' })).toBeInTheDocument())
    openRuntimeMenu()
    fireEvent.click(screen.getByRole('menuitem', { name: '暂停监控' }))
    const dialog = await screen.findByRole('alertdialog', { name: '确认暂停监控实例监控' })
    fireEvent.click(await within(dialog).findByRole('checkbox'))
    const getsAtSubmit = reviewGets
    fireEvent.click(within(dialog).getByRole('button', { name: '确认暂停监控' }))

    await waitFor(() => expect(reviewGets).toBe(getsAtSubmit + 1))
    expect(posts).toEqual([{
      preview_digest: 'pause-digest-old',
      confirm_shared_impact: true,
    }])
    expect(within(dialog).getByText('影响范围已变化，共享确认已清除，不会自动重新提交。')).toBeInTheDocument()

    await act(async () => {
      freshReview.resolve(mockJSONResponse(managementReview(record, {
        dependency_impacts: sharedMonitoringImpacts(id),
        preview_digest: 'pause-digest-fresh',
      })))
    })

    const refreshedCheckbox = within(dialog).getByRole('checkbox')
    expect(refreshedCheckbox).not.toBeChecked()
    expect(within(dialog).getByText('共享影响摘要 pause-digest-fresh')).toBeInTheDocument()
    fireEvent.click(refreshedCheckbox)
    fireEvent.click(within(dialog).getByRole('button', { name: '确认暂停监控' }))

    await waitFor(() => expect(posts).toHaveLength(2))
    expect(posts[1]).toEqual({
      preview_digest: 'pause-digest-fresh',
      confirm_shared_impact: true,
    })
  })

  it('does not show a superseded stale pause refresh failure on the next monitoring instance', async () => {
    const sourceId = 'mi_refresh_source'
    const targetId = 'mi_refresh_target'
    const sourceRecord = activeMonitoringRecord(sourceId, 'Refresh Source')
    const targetRecord = activeMonitoringRecord(targetId, 'Refresh Target')
    const lateSourceReview = deferredResponse()
    let sourceReviewGets = 0
    const fetchMock = detailFetch(sourceId, sourceRecord, (path, init) => {
      if (path === `/api/monitoring-instances/${sourceId}/management-review`) {
        sourceReviewGets += 1
        if (sourceReviewGets >= 3) return lateSourceReview.promise
        return Promise.resolve(mockJSONResponse(managementReview(sourceRecord, {
          preview_digest: 'source-review-digest',
        })))
      }
      if (path === `/api/monitoring-instances/${sourceId}/runtime/pause` && init?.method === 'POST') {
        return Promise.resolve(mockJSONResponse({
          error: 'management review stale',
          code: 'management_review_stale',
        }, 409))
      }
      if (path === `/api/monitoring-instances/${targetId}`) {
        return Promise.resolve(mockJSONResponse(targetRecord))
      }
      if (path === `/api/monitoring-instances/${targetId}/runtime-facts?window=24h&projection=detail`) {
        return Promise.resolve(mockJSONResponse(emptyRuntimeFacts(targetId)))
      }
      if (path === `/api/incidents?object_type=monitoring_instance&object_id=${targetId}`) {
        return Promise.resolve(mockJSONResponse([]))
      }
      if (path === `/api/events?object_type=monitoring_instance&object_id=${targetId}`) {
        return Promise.resolve(mockJSONResponse([]))
      }
      if (path === `/api/monitoring-instances/${targetId}/vps`) {
        return Promise.resolve(mockJSONResponse([]))
      }
      if (path === `/api/monitoring-instances/${targetId}/management-review`) {
        return Promise.resolve(mockJSONResponse(managementReview(targetRecord, {
          actions: { can_retire: false, can_archive: true },
          preview_digest: 'target-review-digest',
        })))
      }
      return null
    })
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={[`/monitoring/${sourceId}`]}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<ReusedMonitoringDetailRoute />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByRole('heading', { name: 'Refresh Source' })).toBeInTheDocument())
    openRuntimeMenu()
    fireEvent.click(screen.getByRole('menuitem', { name: '暂停监控' }))
    const pauseDialog = await screen.findByRole('alertdialog', { name: '确认暂停监控实例监控' })
    await waitFor(() => expect(
      within(pauseDialog).getByRole('button', { name: '确认暂停监控' }),
    ).toBeEnabled())
    fireEvent.click(within(pauseDialog).getByRole('button', { name: '确认暂停监控' }))
    await waitFor(() => expect(sourceReviewGets).toBe(3))

    fireEvent.click(screen.getByRole('button', { name: 'navigate to target instance' }))
    await waitFor(() => expect(screen.getByRole('heading', { name: 'Refresh Target' })).toBeInTheDocument())
    fireEvent.click(within(pauseDialog).getByRole('button', { name: '取消' }))
    const targetMenuTrigger = screen.getByRole('button', { name: '管理' })
    if (targetMenuTrigger.getAttribute('aria-expanded') === 'true') fireEvent.click(targetMenuTrigger)
    fireEvent.click(targetMenuTrigger)
    await waitFor(() => expect(screen.queryByText('正在加载…')).not.toBeInTheDocument())

    await act(async () => {
      lateSourceReview.resolve(mockJSONResponse(managementReview(sourceRecord, {
        preview_digest: 'late-source-review',
      })))
    })

    expect(screen.getByRole('heading', { name: 'Refresh Target' })).toBeInTheDocument()
    expect(screen.queryByRole('menuitem', { name: '退役' })).not.toBeInTheDocument()
    expect(screen.queryByText('影响范围已变化，但审查刷新失败。请关闭后重新打开管理菜单。')).not.toBeInTheDocument()
  })

  it('shows the stale management refresh failure when the current instance review request fails', async () => {
    const id = 'mi_stale_pause_refresh_error'
    const record = activeMonitoringRecord(id, 'Stale Pause Refresh Error')
    let reviewGets = 0
    const fetchMock = detailFetch(id, record, (path, init) => {
      if (path === `/api/monitoring-instances/${id}/management-review`) {
        reviewGets += 1
        if (reviewGets >= 3) {
          return Promise.resolve(mockJSONResponse({ error: 'review unavailable' }, 503))
        }
        return Promise.resolve(mockJSONResponse(managementReview(record, {
          preview_digest: 'review-before-stale-pause',
        })))
      }
      if (path === `/api/monitoring-instances/${id}/runtime/pause` && init?.method === 'POST') {
        return Promise.resolve(mockJSONResponse({
          error: 'management review stale',
          code: 'management_review_stale',
        }, 409))
      }
      return null
    })
    vi.stubGlobal('fetch', fetchMock)
    renderMonitoringDetail(id)

    await waitFor(() => expect(screen.getByRole('heading', { name: 'Stale Pause Refresh Error' })).toBeInTheDocument())
    openRuntimeMenu()
    fireEvent.click(screen.getByRole('menuitem', { name: '暂停监控' }))
    const pauseDialog = await screen.findByRole('alertdialog', { name: '确认暂停监控实例监控' })
    await waitFor(() => expect(
      within(pauseDialog).getByRole('button', { name: '确认暂停监控' }),
    ).toBeEnabled())
    fireEvent.click(within(pauseDialog).getByRole('button', { name: '确认暂停监控' }))
    await waitFor(() => expect(reviewGets).toBe(3))
    expect(await screen.findByText('影响范围已变化，但审查刷新失败。请关闭后重新打开管理菜单。')).toBeInTheDocument()
  })


  it('blocks pause confirmation when the management review fails', async () => {
    const id = 'mi_pause_review_error'
    const record = activeMonitoringRecord(id)
    vi.stubGlobal('fetch', detailFetch(id, record, (path) => {
      if (path === `/api/monitoring-instances/${id}/management-review`) {
        return Promise.resolve(mockJSONResponse({ error: 'review unavailable' }, 503))
      }
      return null
    }))
    renderMonitoringDetail(id)

    await waitFor(() => expect(screen.getByRole('heading', { name: 'Tokyo Edge' })).toBeInTheDocument())
    openRuntimeMenu()
    fireEvent.click(screen.getByRole('menuitem', { name: '暂停监控' }))
    const dialog = await screen.findByRole('alertdialog', { name: '确认暂停监控实例监控' })
    expect(within(dialog).getByRole('button', { name: '确认暂停监控' })).toBeDisabled()
    expect(within(dialog).getByText('管理审查加载失败，不能继续暂停。')).toBeInTheDocument()
    expect(vi.mocked(fetch).mock.calls.filter(([url, request]) => (
      String(url) === `/api/monitoring-instances/${id}/runtime/pause` && request?.method === 'POST'
    ))).toEqual([])
  })

  it('keeps the retire draft after shared impact confirmation is required and resubmits the fresh digest', async () => {
    const id = 'mi_shared_required'
    const record = activeMonitoringRecord(id, 'Tokyo Shared Retire')
    const retired = { ...record, lifecycle_status: '已退役', monitoring_status: '暂停', updated_at: record.updated_at }
    let reviewGets = 0
    let submitted = false
    const posts: Array<Record<string, unknown>> = []
    const freshReview = deferredResponse()
    const fetchMock = detailFetch(id, record, (path, init) => {
      if (path === `/api/monitoring-instances/${id}/management-review`) {
        reviewGets += 1
        if (!submitted) {
          return Promise.resolve(mockJSONResponse(managementReview(record, {
            actions: { can_retire: true, can_archive: true },
            dependency_impacts: sharedMonitoringImpacts(id),
            preview_digest: 'digest-old',
          })))
        }
        return freshReview.promise
      }
      if (path === `/api/monitoring-instances/${id}/lifecycle/retire` && init?.method === 'POST') {
        const body = JSON.parse(String(init.body)) as Record<string, unknown>
        posts.push(body)
        if (posts.length === 1) {
          submitted = true
          return Promise.resolve(mockJSONResponse({
            error: 'shared impact confirmation required',
            code: 'shared_impact_confirmation_required',
          }, 409))
        }
        return Promise.resolve(mockJSONResponse(retired))
      }
      if (path === `/api/monitoring-instances/${id}/archive` && init?.method === 'POST') {
        const body = JSON.parse(String(init.body)) as Record<string, unknown>
        posts.push(body)
        return Promise.resolve(mockJSONResponse(record))
      }
      return null
    })
    vi.stubGlobal('fetch', fetchMock)
    renderMonitoringDetail(id)

    await waitFor(() => expect(screen.getByRole('heading', { name: 'Tokyo Shared Retire' })).toBeInTheDocument())
    openRuntimeMenu()
    fireEvent.click(await screen.findByRole('menuitem', { name: '退役' }))
    const dialog = await screen.findByRole('alertdialog', { name: '退役监控实例' })
    fireEvent.change(within(dialog).getByLabelText('原因'), { target: { value: '停止观测' } })
    fireEvent.click(within(dialog).getByRole('checkbox', { name: '确认此监控实例对多台 VPS 的当前或残留影响' }))
    const getsAtSubmit = reviewGets
    fireEvent.click(within(dialog).getByRole('button', { name: '确认退役' }))

    await waitFor(() => expect(reviewGets).toBe(getsAtSubmit + 1))
    expect(posts).toEqual([{
      reason: '停止观测',
      preview_digest: 'digest-old',
      confirm_shared_impact: true,
    }])
    expect(dialog).toBeInTheDocument()
    expect(within(dialog).getByText('影响范围已变化，共享确认已清除，不会自动重新提交。')).toBeInTheDocument()
    expect(within(dialog).getByLabelText('原因')).toHaveValue('停止观测')
    expect(within(dialog).getByRole('button', { name: '确认退役' })).toBeDisabled()

    await act(async () => {
      freshReview.resolve(mockJSONResponse(managementReview(record, {
        actions: { can_retire: true, can_archive: true },
        dependency_impacts: sharedMonitoringImpacts(id),
        preview_digest: 'digest-fresh',
      })))
    })

    const refreshedCheckbox = within(dialog).getByRole('checkbox', { name: '确认此监控实例对多台 VPS 的当前或残留影响' })
    expect(refreshedCheckbox).not.toBeChecked()
    fireEvent.click(refreshedCheckbox)
    fireEvent.click(within(dialog).getByRole('button', { name: '确认退役' }))

    await waitFor(() => expect(posts).toHaveLength(2))
    expect(posts[1]).toEqual({
      reason: '停止观测',
      preview_digest: 'digest-fresh',
      confirm_shared_impact: true,
    })
    expect(posts.filter((body) => body.confirmation_name)).toEqual([])
  })

  it('refetches the management review when reopening a management dialog and blocks submit until it loads', async () => {
    const id = 'mi_reopen_review'
    const record = activeMonitoringRecord(id, 'Reopen Edge')
    let reviewGets = 0
    let reopenArmed = false
    const reopenReview = deferredResponse()
    const posts: Array<Record<string, unknown>> = []
    const fetchMock = detailFetch(id, record, (path, init) => {
      if (path === `/api/monitoring-instances/${id}/management-review`) {
        reviewGets += 1
        if (reopenArmed) return reopenReview.promise
        return Promise.resolve(mockJSONResponse(managementReview(record, {
          actions: { can_retire: true },
          preview_digest: 'digest-cached',
        })))
      }
      if (path === `/api/monitoring-instances/${id}/lifecycle/retire` && init?.method === 'POST') {
        posts.push(JSON.parse(String(init.body)) as Record<string, unknown>)
        return Promise.resolve(mockJSONResponse({ ...record, lifecycle_status: '已退役', monitoring_status: '暂停' }))
      }
      return null
    })
    vi.stubGlobal('fetch', fetchMock)
    renderMonitoringDetail(id)

    await waitFor(() => expect(screen.getByRole('heading', { name: 'Reopen Edge' })).toBeInTheDocument())
    openRuntimeMenu()
    fireEvent.click(await screen.findByRole('menuitem', { name: '退役' }))
    fireEvent.click(within(await screen.findByRole('alertdialog', { name: '退役监控实例' })).getByRole('button', { name: '取消' }))
    expect(screen.queryByRole('alertdialog', { name: '退役监控实例' })).not.toBeInTheDocument()

    reopenArmed = true
    const getsBeforeReopen = reviewGets
    openRuntimeMenu()
    fireEvent.click(await screen.findByRole('menuitem', { name: '退役' }))
    const dialog = await screen.findByRole('alertdialog', { name: '退役监控实例' })
    await waitFor(() => expect(reviewGets).toBe(getsBeforeReopen + 1))
    fireEvent.change(within(dialog).getByLabelText('原因'), { target: { value: '重新确认' } })
    expect(within(dialog).getByRole('button', { name: '确认退役' })).toBeDisabled()
    expect(posts).toEqual([])

    await act(async () => {
      reopenReview.resolve(mockJSONResponse(managementReview(record, {
        actions: { can_retire: true },
        preview_digest: 'digest-reopened',
      })))
    })

    fireEvent.click(within(dialog).getByRole('button', { name: '确认退役' }))
    await waitFor(() => expect(posts).toEqual([{
      reason: '重新确认',
      preview_digest: 'digest-reopened',
      confirm_shared_impact: false,
    }]))
  })



  it('keeps monitoring lifecycle actions out of the watchtower actions menu', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(
          mockJSONResponse(
            monitoringInstanceRecord({
              monitoring_instance_id: 'mi_retired',
              lifecycle_status: '已退役',
              monitoring_status: '暂停',
              binding_status: '已绑定',
              current_primary_issue_summary: '',
            }),
          ),
        )
        .mockResolvedValueOnce(mockJSONResponse(emptyRuntimeFacts('mi_retired')))
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([])),
    )

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_retired']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Tokyo Edge' })).toBeInTheDocument(),
    )
    openRuntimeMenu()

    expect(screen.queryByRole('button', { name: '恢复到观察中' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '退役监控实例' })).not.toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: '生命周期' })).not.toBeInTheDocument()
  })

  it('ignores a stale runtime-action success after switching to a different monitoringInstance route', async () => {
    const runtimeAction = deferredResponse()

    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(
          mockJSONResponse({
            monitoring_instance_id: 'mi_001',
            display_name: 'Tokyo Edge',
            region: 'ap-northeast-1',
            city: 'Tokyo',
            provider: 'Vultr',
            lifecycle_status: '已接入',
            monitoring_status: '维护中',
            binding_status: '已绑定',
            labels: [],
            note: '',
            current_health_status: '正常',
            current_active_incident_count: 0,
            current_primary_issue_summary: '',
            created_at: '2026-04-20T00:00:00Z',
            updated_at: '2026-04-24T09:05:00Z',
          }),
        )
        .mockResolvedValueOnce(
          mockJSONResponse({
            monitoring_instance_id: 'mi_001',
            latest_host_sample: null,
          }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(
        mockJSONResponse(
          managementReview(
            monitoringInstanceRecord({
              monitoring_instance_id: 'mi_001',
              display_name: 'Tokyo Edge',
              monitoring_status: '维护中',
              binding_status: '已绑定',
              current_health_status: '正常',
              current_active_incident_count: 0,
              current_primary_issue_summary: '',
              updated_at: '2026-04-24T09:05:00Z',
            }),
          ),
        ),
      )
        .mockImplementationOnce(() => runtimeAction.promise)
        .mockResolvedValueOnce(
          mockJSONResponse({
            monitoring_instance_id: 'mi_002',
            vps_id: 'vps_002',
            vps_lifecycle_status: 'active',
            is_current: true,
            ever_connected: true,
            display_name: 'Seoul Edge',
            region: 'ap-northeast-2',
            city: 'Seoul',
            provider: 'Hetzner',
            lifecycle_status: '已接入',
            monitoring_status: '启用',
            binding_status: '已绑定',
            labels: [],
            note: '',
            current_health_status: '正常',
            current_active_incident_count: 0,
            current_primary_issue_summary: '',
            created_at: '2026-04-20T00:00:00Z',
            updated_at: '2026-04-24T09:10:00Z',
          }),
        )
        .mockResolvedValueOnce(
          mockJSONResponse({
            monitoring_instance_id: 'mi_002',
            latest_host_sample: null,
          }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([])),
    )

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_001']}>
        <MonitoringDetailTestHarness />
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Tokyo Edge' })).toBeInTheDocument(),
    )

    openRuntimeMenu()
    fireEvent.click(screen.getByRole('menuitem', { name: '退出维护' }))
    fireEvent.click(screen.getByRole('button', { name: 'switch monitoring instance' }))

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Seoul Edge' })).toBeInTheDocument(),
    )
    openRuntimeMenu()
    expect(screen.getByRole('menuitem', { name: '进入维护' })).toBeEnabled()

    runtimeAction.resolve(
      mockJSONResponse({
        monitoring_instance_id: 'mi_001',
        display_name: 'Tokyo Edge',
        region: 'ap-northeast-1',
        city: 'Tokyo',
        provider: 'Vultr',
        lifecycle_status: '已接入',
        monitoring_status: '启用',
        binding_status: '已绑定',
        labels: [],
        note: '',
        current_health_status: '正常',
        current_active_incident_count: 0,
        current_primary_issue_summary: '',
        created_at: '2026-04-20T00:00:00Z',
        updated_at: '2026-04-24T09:20:00Z',
      }),
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Seoul Edge' })).toBeInTheDocument(),
    )
    expect(screen.queryByText('Tokyo Edge')).not.toBeInTheDocument()
    expect(screen.getByRole('menuitem', { name: '进入维护' })).toBeEnabled()
  })

  it('ignores a stale binding-action success after switching to a different monitoringInstance route', async () => {
    const confirmRebind = deferredResponse()

    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(mockJSONResponse(monitoringInstanceRecord({ monitoring_instance_id: 'mi_001' })))
        .mockResolvedValueOnce(mockJSONResponse(emptyRuntimeFacts('mi_001')))
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(
          mockJSONResponse(
            onboardingConflictState({
              monitoring_instance_id: 'mi_001',
            }),
          ),
        )
        .mockImplementationOnce(() => confirmRebind.promise)
        .mockResolvedValueOnce(
          mockJSONResponse({
            monitoring_instance_id: 'mi_002',
            vps_id: 'vps_002',
            vps_lifecycle_status: 'active',
            is_current: true,
            ever_connected: true,
            display_name: 'Seoul Edge',
            region: 'ap-northeast-2',
            city: 'Seoul',
            provider: 'Hetzner',
            lifecycle_status: '已接入',
            monitoring_status: '启用',
            binding_status: '已绑定',
            labels: [],
            note: '',
            current_health_status: '正常',
            current_active_incident_count: 0,
            current_primary_issue_summary: '',
            created_at: '2026-04-20T00:00:00Z',
            updated_at: '2026-04-24T09:10:00Z',
          }),
        )
        .mockResolvedValueOnce(
          mockJSONResponse({
            monitoring_instance_id: 'mi_002',
            latest_host_sample: null,
          }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([])),
    )

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_001']}>
        <MonitoringDetailTestHarness />
      </MemoryRouter>,
    )

    const disposition = await openBindingConflictDialog()
    fireEvent.click(within(disposition).getByRole('button', { name: '确认重绑定' }))
    const rebindDialog = await screen.findByRole('alertdialog', { name: '确认重绑定' })
    fireEvent.click(within(rebindDialog).getByRole('button', { name: '确认重绑定' }))
    fireEvent.click(screen.getByRole('button', { name: 'switch monitoring instance' }))

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Seoul Edge' })).toBeInTheDocument(),
    )
    expect(screen.queryByRole('heading', { name: '绑定冲突处置' })).not.toBeInTheDocument()

    confirmRebind.resolve(
      mockJSONResponse(
        onboardingConflictState({
          monitoring_instance_id: 'mi_001',
          binding_status: '已绑定',
          phase: '已绑定，等待稳定观测',
          pending_binding: undefined,
          updated_at: '2026-04-27T09:20:00Z',
        }),
      ),
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Seoul Edge' })).toBeInTheDocument(),
    )
    expect(screen.queryByText('Tokyo Edge')).not.toBeInTheDocument()
    expect(screen.queryByText('绑定冲突待确认')).not.toBeInTheDocument()
  })



  // ────────────────────────────────────────────────────────────
  // Watchtower (PR2) — danger zone, metric grid, secondary collapse
  // ────────────────────────────────────────────────────────────

  it('omits the watchtower danger zone when no active incidents are present', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(
          mockJSONResponse(
            monitoringInstanceRecord({
              monitoring_instance_id: 'mi_calm',
              binding_status: '已绑定',
              current_health_status: '正常',
              current_active_incident_count: 0,
              current_primary_issue_summary: '',
            }),
          ),
        )
        .mockResolvedValueOnce(mockJSONResponse(emptyRuntimeFacts('mi_calm')))
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([])),
    )

    const { container } = render(
      <MemoryRouter initialEntries={['/monitoring/mi_calm']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Tokyo Edge' })).toBeInTheDocument(),
    )

    // Danger zone Card not rendered (current_active_incident_count = 0)
    expect(container.querySelector('.watchtower-danger')).toBeNull()
    // No "当前主问题" eyebrow either
    expect(screen.queryByText('当前主问题')).not.toBeInTheDocument()
  })

  it('renders active incidents as one notice line that opens the history drawer', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(
          mockJSONResponse(
            monitoringInstanceRecord({
              monitoring_instance_id: 'mi_alert',
              binding_status: '已绑定',
              current_health_status: '严重',
              current_active_incident_count: 3,
              current_primary_issue_summary: '磁盘使用率持续超过阈值',
            }),
          ),
        )
        .mockResolvedValueOnce(mockJSONResponse(emptyRuntimeFacts('mi_alert')))
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([])),
    )

    const { container } = render(
      <MemoryRouter initialEntries={['/monitoring/mi_alert']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Tokyo Edge' })).toBeInTheDocument(),
    )

    // One notice line replaces the danger card plus the duplicated incident list.
    expect(container.querySelector('.watchtower-danger')).toBeNull()
    expect(screen.queryByText('当前主问题')).not.toBeInTheDocument()
    const notice = container.querySelector('.hf-notice[data-tone="critical"]')!
    expect(notice).not.toBeNull()
    expect(notice.textContent).toContain('磁盘使用率持续超过阈值')
    expect(notice.textContent).toContain('活跃 3')
    expect(notice).toContainElement(
      within(notice as HTMLElement).getByRole('button', { name: '查看事件' }),
    )
    fireEvent.click(within(notice as HTMLElement).getByRole('button', { name: '查看事件' }))
    expect(await screen.findByRole('dialog', { name: '监控实例历史抽屉' })).toBeInTheDocument()
  })

  it('lays out seven observation charts in one responsive grid without nested cards', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(
          mockJSONResponse(
            monitoringInstanceRecord({
              monitoring_instance_id: 'mi_metrics',
              binding_status: '已绑定',
              current_health_status: '正常',
              current_active_incident_count: 0,
              current_primary_issue_summary: '',
            }),
          ),
        )
        .mockResolvedValueOnce(
          mockJSONResponse({
            monitoring_instance_id: 'mi_metrics',
            latest_host_sample: {
              monitoring_instance_id: 'mi_metrics',
              observed_at: '2026-04-24T10:00:00Z',
              received_at: '2026-04-24T10:00:01Z',
              agent_version: 'dev',
              fingerprint: 'fp-m',
              cpu_usage_pct: 33,
              load_1: 0.4,
              load_5: 0.5,
              load_15: 0.6,
              mem_used_pct: 55,
              mem_available_bytes: 1073741824,
              mem_total_bytes: 8589934592,
              swap_used_pct: 1,
              disk_used_pct: 60,
              disk_total_bytes: 107374182400,
              inode_used_pct: 12,
              net_in_bytes_per_sec: 1024,
              net_out_bytes_per_sec: 2048,
              cpu_iowait_pct: 5,
              cpu_steal_pct: 0,
              disk_read_bytes_per_sec: 512,
              disk_write_bytes_per_sec: 768,
              disk_busy_pct: 4,
              uptime_seconds: 3600,
              maintenance_context: false,
              is_backfilled: false,
              sync_batch_id: 'sync-m',
            },
            host_metric_points: [
              {
                observed_at: '2026-04-24T10:00:00Z',
                sample_count: 1,
                cpu_usage_pct: 33,
                mem_used_pct: 55,
                swap_used_pct: 1,
                disk_used_pct: 60,
                inode_used_pct: 12,
                load_1: 0.4,
                load_5: 0.5,
                load_15: 0.6,
                cpu_iowait_pct: 5,
                disk_busy_pct: 4,
                net_in_bytes_per_sec: 1024,
                net_out_bytes_per_sec: 2048,
                disk_read_bytes_per_sec: 512,
                disk_write_bytes_per_sec: 768,
              },
            ],
            recent_host_samples: [],
          }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([])),
    )

    const { container } = render(
      <MemoryRouter initialEntries={['/monitoring/mi_metrics']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Tokyo Edge' })).toBeInTheDocument(),
    )

    expect(container.querySelectorAll('.watchtower-metric-group').length).toBe(0)
    expect(container.querySelectorAll('.watchtower-metric-card').length).toBe(0)
    const board = container.querySelector('.tb-board')!
    expect(board).not.toBeNull()
    expect(container.querySelectorAll('.tb-lane').length).toBe(8)
    for (const key of ['cpu', 'mem', 'disk', 'inode', 'load', 'iowait', 'net', 'io']) {
      expect(container.querySelector(`.tb-lane[data-lane="${key}"]`)).not.toBeNull()
    }
    expect(container.querySelectorAll('details').length).toBe(0)
    expect(screen.getByRole('slider', { name: 'Inode 使用率' })).toBeInTheDocument()
    expect(screen.getByRole('slider', { name: '磁盘读取' })).toBeInTheDocument()
    const mem = container.querySelector('.tb-lane[data-lane="mem"]')!
    expect(mem.textContent).toContain('交换')
    expect(mem.textContent).toContain('可用')

    // The window control shares the chart section head; nothing owns a bare row.
    expect(container.querySelector('.monitoring-detail-time-window')).toBeNull()
    const head = container.querySelector('.tb-head')!
    expect(within(head as HTMLElement).getByRole('group', { name: '观测时间窗口' })).toBeInTheDocument()
    expect(within(head as HTMLElement).queryByText(/窗口末值/)).toBeNull()
    expect(container.querySelector('.tb-foot')?.textContent).toMatch(/近 24h/)
  })

  it('removes the old folded property sections while keeping standalone data sections', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(
          mockJSONResponse(
            monitoringInstanceRecord({
              monitoring_instance_id: 'mi_secondary',
              binding_status: '已绑定',
              current_health_status: '正常',
              current_active_incident_count: 0,
              current_primary_issue_summary: '',
            }),
          ),
        )
        .mockResolvedValueOnce(mockJSONResponse(emptyRuntimeFacts('mi_secondary')))
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([])),
    )

    const { container } = render(
      <MemoryRouter initialEntries={['/monitoring/mi_secondary']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Tokyo Edge' })).toBeInTheDocument(),
    )

    expect(container.querySelectorAll('.watchtower-secondary').length).toBe(0)
    expect(container.querySelectorAll('details').length).toBe(0)
    expect(screen.queryByRole('heading', { name: '生命周期' })).not.toBeInTheDocument()
    expect(screen.queryByText('接入凭证状态')).not.toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: '关联 VPS' })).not.toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: '容器列表' })).not.toBeInTheDocument()
    // Metadata and lifecycle moved into the header 管理 menu; the sample survives only
    // as the chart-section footer.
    expect(screen.getByRole('button', { name: '管理' })).toBeInTheDocument()
    expect(screen.getByText('尚无样本')).toBeInTheDocument()
    expect(container.querySelector('.watchtower-snapshot-meta')).toBeNull()
  })

  it('keeps container inventory out of the monitoring detail body', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(
          mockJSONResponse(
            monitoringInstanceRecord({
              monitoring_instance_id: 'mi_ctr',
              binding_status: '已绑定',
              current_health_status: '正常',
              current_active_incident_count: 0,
              current_primary_issue_summary: '',
            }),
          ),
        )
        .mockResolvedValueOnce(
          mockJSONResponse({
            monitoring_instance_id: 'mi_ctr',
            latest_host_sample: {
              monitoring_instance_id: 'mi_ctr',
              observed_at: '2026-04-24T10:05:00Z',
              received_at: '2026-04-24T10:05:01Z',
              agent_version: 'dev',
              fingerprint: 'fp-ctr',
              cpu_usage_pct: 10,
              load_1: 0.1,
              load_5: 0.2,
              load_15: 0.3,
              mem_used_pct: 40,
              mem_available_bytes: 8589934592,
              mem_total_bytes: 8589934592,
              swap_used_pct: 0,
              disk_used_pct: 30,
              disk_total_bytes: 107374182400,
              inode_used_pct: 5,
              net_in_bytes_per_sec: 0,
              net_out_bytes_per_sec: 0,
              cpu_iowait_pct: 0,
              cpu_steal_pct: 0,
              disk_read_bytes_per_sec: 0,
              disk_write_bytes_per_sec: 0,
              disk_busy_pct: 0,
              uptime_seconds: 3600,
              maintenance_context: false,
              is_backfilled: false,
              sync_batch_id: 'sync-ctr',
              containers: [
                {
                  id: 'abc123',
                  name: 'nginx-prod',
                  image: 'nginx:1.25-alpine',
                  status: 'running',
                  cpu_pct: 0.5,
                  mem_pct: 1.2,
                },
                {
                  id: 'def456',
                  name: 'redis-cache',
                  image: 'redis:7-alpine',
                  status: 'exited',
                },
              ],
            },
          }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([])),
    )

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_ctr']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Tokyo Edge' })).toBeInTheDocument(),
    )

    expect(screen.queryByRole('heading', { name: '容器列表' })).not.toBeInTheDocument()
    expect(screen.queryByText('nginx-prod')).not.toBeInTheDocument()
    expect(screen.queryByText('redis-cache')).not.toBeInTheDocument()
    expect(screen.queryByText('nginx:1.25-alpine')).not.toBeInTheDocument()
    expect(screen.queryByText('redis:7-alpine')).not.toBeInTheDocument()
  })

  it('does not render empty container messaging when host samples omit containers', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(
          mockJSONResponse(
            monitoringInstanceRecord({
              monitoring_instance_id: 'mi_noctr',
              binding_status: '已绑定',
              current_health_status: '正常',
              current_active_incident_count: 0,
              current_primary_issue_summary: '',
            }),
          ),
        )
        .mockResolvedValueOnce(
          mockJSONResponse({
            monitoring_instance_id: 'mi_noctr',
            latest_host_sample: {
              monitoring_instance_id: 'mi_noctr',
              observed_at: '2026-04-24T10:05:00Z',
              received_at: '2026-04-24T10:05:01Z',
              agent_version: 'dev',
              fingerprint: 'fp-noctr',
              cpu_usage_pct: 5,
              load_1: 0.1,
              load_5: 0.1,
              load_15: 0.1,
              mem_used_pct: 30,
              mem_available_bytes: 10737418240,
              mem_total_bytes: 8589934592,
              swap_used_pct: 0,
              disk_used_pct: 20,
              disk_total_bytes: 107374182400,
              inode_used_pct: 3,
              net_in_bytes_per_sec: 0,
              net_out_bytes_per_sec: 0,
              cpu_iowait_pct: 0,
              cpu_steal_pct: 0,
              disk_read_bytes_per_sec: 0,
              disk_write_bytes_per_sec: 0,
              disk_busy_pct: 0,
              uptime_seconds: 1800,
              maintenance_context: false,
              is_backfilled: false,
              sync_batch_id: 'sync-noctr',
            },
          }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([])),
    )

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_noctr']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Tokyo Edge' })).toBeInTheDocument(),
    )

    expect(screen.queryByRole('heading', { name: '容器列表' })).not.toBeInTheDocument()
    expect(screen.queryByText('暂无容器数据')).not.toBeInTheDocument()
  })

  it('triggers runtime maintenance via the watchtower header operations menu', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockJSONResponse(
          monitoringInstanceRecord({
            monitoring_instance_id: 'mi_ops',
            binding_status: '已绑定',
            monitoring_status: '启用',
            current_health_status: '正常',
            current_active_incident_count: 0,
            current_primary_issue_summary: '',
          }),
        ),
      )
      .mockResolvedValueOnce(mockJSONResponse(emptyRuntimeFacts('mi_ops')))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(
        mockJSONResponse(
          managementReview(
            monitoringInstanceRecord({
              monitoring_instance_id: 'mi_ops',
              binding_status: '已绑定',
              monitoring_status: '启用',
              current_health_status: '正常',
              current_active_incident_count: 0,
              current_primary_issue_summary: '',
            }),
          ),
        ),
      )
      .mockResolvedValueOnce(
        mockJSONResponse(
          monitoringInstanceRecord({
            monitoring_instance_id: 'mi_ops',
            binding_status: '已绑定',
            monitoring_status: '维护中',
            current_health_status: '正常',
            current_active_incident_count: 0,
            current_primary_issue_summary: '',
            updated_at: '2026-04-27T10:00:00Z',
          }),
        ),
      )
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_ops']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Tokyo Edge' })).toBeInTheDocument(),
    )

    // Opening the operations <summary> reveals the maintenance/pause buttons
    openRuntimeMenu()
    fireEvent.click(screen.getByRole('menuitem', { name: '进入维护' }))

    await waitFor(() =>
      expect(fetchMock).toHaveBeenNthCalledWith(6, '/api/monitoring-instances/mi_ops/runtime/enter-maintenance', {
        method: 'POST',
        headers: { Accept: 'application/json' },
        cache: 'no-store',
        credentials: 'include',
      }),
    )
  })

  it('opens history drawer and lazy-loads historical incidents on tab switch', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockJSONResponse({
          monitoring_instance_id: 'mi_history',
          display_name: 'History Monitoring Instance',
          region: 'ap-east-1',
          city: 'Hong Kong',
          provider: 'Vultr',
          lifecycle_status: '已接入',
          monitoring_status: '启用',
          binding_status: '已绑定',
          labels: [],
          note: '',
          current_health_status: '正常',
          last_heartbeat_at: '2026-04-27T09:00:00Z', last_trusted_online_at: '2026-04-27T09:00:00Z',
          last_sync_at: '2026-04-27T09:05:00Z',
          current_active_incident_count: 0,
          current_primary_issue_summary: '',
          created_at: '2026-04-20T00:00:00Z',
          updated_at: '2026-04-27T09:05:00Z',
        }),
      )
      .mockResolvedValueOnce(mockJSONResponse(emptyRuntimeFacts('mi_history')))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(
        mockJSONResponse([
          {
            event_id: 'evt_history_001',
            incident_id: 'inc_h_001',
            incident_class: 'monitoring_instance_disk_pressure',
            object_type: 'monitoring_instance',
            object_id: 'mi_history',
            event_type: 'incident_started',
            severity: '告警',
            summary: '事件抽屉里的事件文案',
            created_at: '2026-04-26T10:00:00Z',
          },
        ]),
      )
      .mockResolvedValueOnce(
        mockJSONResponse([
          {
            incident_id: 'inc_h_resolved',
            incident_class: 'monitoring_instance_disk_pressure',
            object_type: 'monitoring_instance',
            object_id: 'mi_history',
            severity: '告警',
            started_at: '2026-04-25T10:00:00Z',
            last_evaluated_at: '2026-04-25T11:00:00Z',
            source_summary: '历史已恢复异常摘要',
          },
        ]),
      )
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_history']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'History Monitoring Instance' })).toBeInTheDocument(),
    )

    // Drawer is closed → no dialog and no historical request yet.
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(
      fetchMock.mock.calls.some((call) => String(call[0]).includes('include_resolved=true')),
    ).toBe(false)

    fireEvent.click(screen.getByRole('button', { name: '历史' }))

    // Drawer opens; "事件时间线" tab is the default selection.
    const dialog = await screen.findByRole('dialog')
    expect(dialog).toHaveAttribute('aria-modal', 'true')
    expect(dialog).toHaveTextContent('事件抽屉里的事件文案')
    expect(dialog).toHaveTextContent('异常开始')
    expect(dialog).not.toHaveTextContent('monitoring_instance_disk_pressure')
    expect(dialog).not.toHaveTextContent('resource_threshold')

    // Switching to 历史异常 triggers the incidents?include_resolved=true fetch.
    const historyDrawer = screen.getByRole('dialog', { name: '监控实例历史抽屉' })
    const historyTabs = within(historyDrawer).getByRole('tablist', { name: '监控实例历史类型' })
    const activeHistoryTab = within(historyTabs).getByRole('tab', { selected: true })
    const historyPanel = within(historyDrawer).getByRole('tabpanel')
    expect(activeHistoryTab).toHaveAttribute('aria-controls', historyPanel.id)
    expect(historyPanel).toHaveAttribute('aria-labelledby', activeHistoryTab.id)

    fireEvent.click(within(historyDrawer).getByRole('tab', { name: '历史异常' }))

    await waitFor(() =>
      expect(
        fetchMock.mock.calls.find((call) =>
          String(call[0]).includes('/api/incidents?object_type=monitoring_instance&object_id=mi_history&include_resolved=true'),
        ),
      ).toBeDefined(),
    )

    await waitFor(() =>
      expect(screen.getByText('历史已恢复异常摘要')).toBeInTheDocument(),
    )
    expect(within(historyDrawer).getByText(/监控实例磁盘压力/)).toBeInTheDocument()
    expect(within(historyDrawer).queryByText('monitoring_instance_disk_pressure')).not.toBeInTheDocument()

    // Closing the drawer removes the dialog from the DOM.
    fireEvent.click(screen.getByRole('button', { name: '关闭' }))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  // ── Time window Tabs ──

  it('renders time window Tabs with 24h selected by default', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(
          mockJSONResponse(
            monitoringInstanceRecord({
              monitoring_instance_id: 'mi_calm',
              binding_status: '已绑定',
              current_health_status: '正常',
              current_active_incident_count: 0,
              current_primary_issue_summary: '',
            }),
          ),
        )
        .mockResolvedValueOnce(
          mockJSONResponse({
            monitoring_instance_id: 'mi_calm',
            latest_host_sample: null,
          }),
        )
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([])),
    )

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_calm']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Tokyo Edge' })).toBeInTheDocument(),
    )

    const windowGroup = screen.getByRole('group', { name: '观测时间窗口' })
    expect(windowGroup).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '实时' })).toHaveAttribute('aria-pressed', 'false')
    expect(screen.getByRole('button', { name: '24h' })).toHaveAttribute('aria-pressed', 'true')
    expect(screen.getByRole('button', { name: '7d' })).toHaveAttribute('aria-pressed', 'false')
    expect(screen.getByRole('button', { name: '30d' })).toHaveAttribute('aria-pressed', 'false')
  })

  it('switches to 7d window and fetches runtime facts with window=7d', async () => {
    const runtimeResponse = mockJSONResponse({
      monitoring_instance_id: 'mi_calm',
      latest_host_sample: null,
    })
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockJSONResponse(
          monitoringInstanceRecord({
            monitoring_instance_id: 'mi_calm',
            binding_status: '已绑定',
            current_health_status: '正常',
            current_active_incident_count: 0,
            current_primary_issue_summary: '',
          }),
        ),
      )
      .mockResolvedValueOnce(runtimeResponse)
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(runtimeResponse)
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_calm']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Tokyo Edge' })).toBeInTheDocument(),
    )

    // Initial load fetches runtime facts with the default 24h window.
    expect(fetchMock).toHaveBeenNthCalledWith(2, '/api/monitoring-instances/mi_calm/runtime-facts?window=24h&projection=detail', {
      signal: expect.any(AbortSignal),
      headers: { Accept: 'application/json' },
      cache: 'no-store',
      credentials: 'include',
    })

    // Switch to 7d.
    fireEvent.click(screen.getByRole('button', { name: '7d' }))

    await waitFor(() =>
      expect(
        fetchMock.mock.calls.some((call) =>
          call[0] === '/api/monitoring-instances/mi_calm/runtime-facts?window=7d&projection=detail',
        ),
      ).toBe(true),
    )
  })

  it('drops the previous window network rate while the next window is held and after it fails', async () => {
    const deferred = Promise as PromiseConstructor & { withResolvers: <T>() => { promise: Promise<T>; resolve: (value: T) => void } }
    const held7d = deferred.withResolvers<Response>()
    let requested7d = false
    const uplink = hostSampleRecord('mi_net', {
      agent_version: 'v1.30.0+houfeng.net-uplink',
      net_in_bytes_per_sec: 20 * 1024 * 1024,
      net_out_bytes_per_sec: 20 * 1024 * 1024,
    })
    vi.stubGlobal('fetch', detailFetch('mi_net', activeMonitoringRecord('mi_net'), (path) => {
      if (path === '/api/monitoring-instances/mi_net/runtime-facts?window=24h&projection=detail') {
        return Promise.resolve(mockJSONResponse({ ...emptyRuntimeFacts('mi_net'), latest_host_sample: uplink }))
      }
      if (path === '/api/monitoring-instances/mi_net/runtime-facts?window=7d&projection=detail') {
        requested7d = true
        return held7d.promise
      }
      return null
    }))

    renderMonitoringDetail('mi_net')
    const emptyBox = () => document.querySelector('.tb-empty') as HTMLElement
    await waitFor(() => expect(emptyBox()).toHaveTextContent('下行 20.0 MB/s · 上行 20.0 MB/s'))
    expect(emptyBox()).toHaveTextContent('口径 出口网卡')

    fireEvent.click(screen.getByRole('button', { name: '7d' }))
    await waitFor(() => expect(requested7d).toBe(true))
    expect(emptyBox()).not.toHaveTextContent('20.0 MB/s')
    expect(emptyBox()).not.toHaveTextContent('出口网卡')

    await act(async () => {
      held7d.resolve(mockJSONResponse({ error: 'controlled metrics failure' }, 503))
    })
    await waitFor(() => expect(screen.getByRole('button', { name: '重试运行指标' })).toBeInTheDocument())
    expect(emptyBox()).not.toHaveTextContent('20.0 MB/s')
    expect(emptyBox()).not.toHaveTextContent('出口网卡')
  })

  it.each(['pending', 'failed'] as const)(
    'does not carry the historical raw network rate into realtime while the realtime read is %s',
    async (realtimeRead) => {
      MockRuntimeWebSocket.instances = []
      const deferred = Promise as PromiseConstructor & { withResolvers: <T>() => { promise: Promise<T>; resolve: (value: T) => void } }
      const heldRealtime = deferred.withResolvers<Response>()
      let requestedRealtime = false
      const historical = hostSampleRecord('mi_net', {
        agent_version: 'v1.30.0+houfeng.net-uplink',
        net_in_bytes_per_sec: 20 * 1024 * 1024,
        net_out_bytes_per_sec: 20 * 1024 * 1024,
      })
      vi.stubGlobal('WebSocket', MockRuntimeWebSocket)
      vi.stubGlobal('fetch', detailFetch('mi_net', activeMonitoringRecord('mi_net'), (path) => {
        if (path === '/api/monitoring-instances/mi_net/runtime-facts?window=24h&projection=detail') {
          return Promise.resolve(mockJSONResponse({ ...emptyRuntimeFacts('mi_net'), latest_host_sample: historical }))
        }
        if (path === '/api/monitoring-instances/mi_net/runtime-facts?window=realtime') {
          requestedRealtime = true
          return realtimeRead === 'pending'
            ? heldRealtime.promise
            : Promise.resolve(mockJSONResponse({ error: 'controlled metrics failure' }, 503))
        }
        return null
      }))

      renderMonitoringDetail('mi_net')
      const emptyBox = () => document.querySelector('.tb-empty') as HTMLElement
      await waitFor(() => expect(emptyBox()).toHaveTextContent('下行 20.0 MB/s · 上行 20.0 MB/s'))
      expect(emptyBox()).toHaveTextContent('口径 出口网卡')

      fireEvent.click(screen.getByRole('button', { name: '实时' }))
      await waitFor(() => expect(requestedRealtime).toBe(true))
      if (realtimeRead === 'failed') {
        await waitFor(() => expect(screen.getByRole('button', { name: '重试运行指标' })).toBeInTheDocument())
      }
      await waitFor(() => expect(MockRuntimeWebSocket.instances).toHaveLength(2))
      const socket = MockRuntimeWebSocket.instances[1]!
      act(() => {
        socket.emitOpen()
      })
      expect(emptyBox()).toHaveTextContent('等待实时样本')
      expect(emptyBox()).not.toHaveTextContent('20.0 MB/s')
      expect(emptyBox()).not.toHaveTextContent('出口网卡')

      act(() => {
        socket.emitMessage({
          type: 'host_sample',
          monitoring_instance_id: 'mi_net',
          sample: hostSampleRecord('mi_net', {
            observed_at: '2026-04-24T10:00:30Z',
            received_at: '2026-04-24T10:00:31Z',
            agent_version: 'v1.29.0',
            net_in_bytes_per_sec: 1024,
            net_out_bytes_per_sec: 2048,
          }),
          received_at: '2026-04-24T10:00:31Z',
        })
      })
      await waitFor(() => expect(document.querySelector('.tb-lane[data-lane="net"] .hf-readout')).toHaveTextContent(/1\.0\s*KB\/s/))
      const netLane = document.querySelector('.tb-lane[data-lane="net"]') as HTMLElement
      expect(netLane).toHaveTextContent('上行 2.0 KB/s')
      expect(netLane).toHaveTextContent('口径 旧版汇总')
    },
  )

  it('opens a realtime runtime stream, renders host samples, and closes it when leaving realtime', async () => {
    MockRuntimeWebSocket.instances = []
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockJSONResponse(
          monitoringInstanceRecord({
            monitoring_instance_id: 'mi_realtime',
            binding_status: '已绑定',
            current_health_status: '正常',
            current_active_incident_count: 0,
            current_primary_issue_summary: '',
          }),
        ),
      )
      .mockResolvedValueOnce(
        mockJSONResponse({
          monitoring_instance_id: 'mi_realtime',
          latest_host_sample: null,
          window: {
            key: 'realtime',
            started_at: '2026-04-24T09:00:00Z',
            ended_at: '2026-04-24T10:00:00Z',
            bucket_count: 720,
            available_started_at: null,
            available_ended_at: null,
            sample_count: 0,
          },
          recent_host_samples: [],
        }),
      )
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(
        mockJSONResponse({
          monitoring_instance_id: 'mi_realtime',
          latest_host_sample: null,
          window: {
            key: '24h',
            started_at: '2026-04-23T10:00:00Z',
            ended_at: '2026-04-24T10:00:00Z',
            bucket_count: 288,
            available_started_at: null,
            available_ended_at: null,
            sample_count: 0,
          },
          host_metric_points: [],
        }),
      )
    vi.stubGlobal('fetch', fetchMock)
    vi.stubGlobal('WebSocket', MockRuntimeWebSocket)

    const { container } = render(
      <MemoryRouter initialEntries={['/monitoring/mi_realtime?window=realtime']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Tokyo Edge' })).toBeInTheDocument(),
    )

    await waitFor(() => expect(MockRuntimeWebSocket.instances).toHaveLength(1))
    const socket = MockRuntimeWebSocket.instances[0]
    if (!socket) throw new Error('realtime mode must create one WebSocket')
    expect(new URL(socket.url).protocol).toBe('ws:')
    expect(new URL(socket.url).pathname).toBe('/api/monitoring-instances/mi_realtime/runtime-stream')

    act(() => {
      socket.emitOpen()
    })
    await waitFor(() => expect(screen.getByText('实时流')).toBeInTheDocument())

    const firstSample = hostSampleRecord('mi_realtime', {
      observed_at: '2026-04-24T10:00:00Z',
      received_at: '2026-04-24T10:00:01Z',
      cpu_usage_pct: 40,
      mem_used_pct: 62,
      disk_used_pct: 60,
      inode_used_pct: 12,
      load_5: 0.8,
      cpu_iowait_pct: 6,
      net_in_bytes_per_sec: 2048,
      net_out_bytes_per_sec: 4096,
    })
    const secondSample = hostSampleRecord('mi_realtime', {
      disk_await_ms: 23.17,
      disk_queue_depth: 0,
      io_psi_some_pct: 0.03,
      io_psi_full_pct: null,
      observed_at: '2026-04-24T10:00:05Z',
      received_at: '2026-04-24T10:00:06Z',
      cpu_usage_pct: 42,
      mem_used_pct: 63,
      disk_used_pct: 61,
      inode_used_pct: 13,
      load_5: 0.9,
      cpu_iowait_pct: 7,
      net_in_bytes_per_sec: 4096,
      net_out_bytes_per_sec: 8192,
    })
    act(() => {
      socket.emitMessage({
        type: 'host_sample',
        monitoring_instance_id: 'mi_realtime',
        sample: firstSample,
        received_at: '2026-04-24T10:00:01Z',
      })
      socket.emitMessage({
        type: 'host_sample',
        monitoring_instance_id: 'mi_realtime',
        sample: secondSample,
        received_at: '2026-04-24T10:00:06Z',
      })
    })

    await waitFor(() => expect(container.querySelector('.tb-lane[data-lane="cpu"] .hf-readout')).toHaveTextContent('42.0%'))
    expect(container.querySelectorAll('.tb-board path.tb-main')).toHaveLength(11)
    expect(screen.getByRole('slider', { name: '磁盘延迟' })).toHaveAttribute('aria-valuetext', expect.stringContaining('23.17 ms'))
    expect(screen.getByRole('slider', { name: '队列深度' })).toHaveAttribute('aria-valuetext', expect.stringContaining('0.00 个'))
    expect(screen.getByRole('slider', { name: 'I/O 压力' })).toHaveAttribute('aria-valuetext', expect.stringMatching(/some 0\.03%.*full —/))

    fireEvent.click(screen.getByRole('button', { name: '24h' }))
    await waitFor(() => expect(socket.close).toHaveBeenCalledTimes(1))
    expect(screen.queryByText('实时流')).not.toBeInTheDocument()
  })

  // ── Command execution ──

  it('shows onboarding, command, and lifecycle actions in the watchtower header operations popover', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(
          mockJSONResponse(
            monitoringInstanceRecord({
              monitoring_instance_id: 'mi_cmd',
              binding_status: '已绑定',
              monitoring_status: '启用',
              current_health_status: '正常',
              current_active_incident_count: 0,
              current_primary_issue_summary: '',
            }),
          ),
        )
        .mockResolvedValueOnce(mockJSONResponse(emptyRuntimeFacts('mi_cmd')))
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([])),
    )

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_cmd']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Tokyo Edge' })).toBeInTheDocument(),
    )

    openRuntimeMenu()

    expect(screen.getByRole('menuitem', { name: '升级/重新接入 agent…' })).toBeInTheDocument()
    expect(screen.getByRole('menuitem', { name: '执行诊断命令…' })).toBeInTheDocument()
    expect(screen.getByRole('menuitem', { name: '查看命令审计' })).toHaveAttribute(
      'href',
      '/command-audit?monitoring_instance=mi_cmd',
    )
    expect(screen.queryByRole('button', { name: '退役监控实例' })).not.toBeInTheDocument()
  })

  it('uses upgrade wording when a bound monitoring instance opens onboarding', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockJSONResponse(
          monitoringInstanceRecord({
            monitoring_instance_id: 'mi_upgrade',
            binding_status: '已绑定',
            monitoring_status: '启用',
            current_health_status: '正常',
            current_active_incident_count: 0,
            current_primary_issue_summary: '',
          }),
        ),
      )
      .mockResolvedValueOnce(mockJSONResponse(emptyRuntimeFacts('mi_upgrade')))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_upgrade']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Tokyo Edge' })).toBeInTheDocument(),
    )

    openRuntimeMenu()
    fireEvent.click(screen.getByRole('menuitem', { name: '升级/重新接入 agent…' }))

    const drawer = await screen.findByRole('dialog', { name: '监控实例接入抽屉' })
    expect(within(drawer).getByRole('heading', { name: 'Tokyo Edge · 升级/重新接入 agent' })).toBeInTheDocument()
    // 接入步骤不外露内部实例 ID。
    expect(within(drawer).queryByText('mi_upgrade')).not.toBeInTheDocument()
    expect(within(drawer).getByRole('button', { name: '生成升级/重新接入命令' })).toBeInTheDocument()
  })

  it('opens command drawer with 8 preset command options', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(
          mockJSONResponse(
            monitoringInstanceRecord({
              monitoring_instance_id: 'mi_cmd2',
              binding_status: '已绑定',
              monitoring_status: '启用',
              current_health_status: '正常',
              current_active_incident_count: 0,
              current_primary_issue_summary: '',
            }),
          ),
        )
        .mockResolvedValueOnce(mockJSONResponse(emptyRuntimeFacts('mi_cmd2')))
        .mockResolvedValueOnce(mockJSONResponse([]))
        .mockResolvedValueOnce(mockJSONResponse([])),
    )

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_cmd2']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Tokyo Edge' })).toBeInTheDocument(),
    )

    // Drawer is closed by default.
    expect(screen.queryByRole('dialog', { name: '执行命令抽屉' })).not.toBeInTheDocument()

    openRuntimeMenu()
    fireEvent.click(screen.getByRole('menuitem', { name: '执行诊断命令…' }))

    // Drawer opens.
    const drawer = await screen.findByRole('dialog', { name: '执行命令抽屉' })
    expect(drawer).toBeInTheDocument()

    // 8 preset command buttons render.
    expect(screen.getByRole('button', { name: /df -h/ })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /free -m/ })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /uptime/ })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /top -bn1/ })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /journalctl --lines=50/ })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /systemctl status/ })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /dmesg --level=err/ })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /docker ps/ })).toBeInTheDocument()
  })

  it('shows pending command identity immediately after command dispatch', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockJSONResponse(
          monitoringInstanceRecord({
            monitoring_instance_id: 'mi_cmd3',
            binding_status: '已绑定',
            monitoring_status: '启用',
            current_health_status: '正常',
            current_active_incident_count: 0,
            current_primary_issue_summary: '',
          }),
        ),
      )
      .mockResolvedValueOnce(mockJSONResponse(emptyRuntimeFacts('mi_cmd3')))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(
        mockJSONResponse(
          managementReview(
            monitoringInstanceRecord({
              monitoring_instance_id: 'mi_cmd3',
              binding_status: '已绑定',
              monitoring_status: '启用',
              current_health_status: '正常',
              current_active_incident_count: 0,
              current_primary_issue_summary: '',
            }),
          ),
        ),
      )
      .mockResolvedValueOnce(
        mockJSONResponse({
          action_id: 'act_001',
          command_id: 'uptime',
          status: 'pending',
        }),
      )
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_cmd3']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Tokyo Edge' })).toBeInTheDocument(),
    )

    openRuntimeMenu()
    fireEvent.click(screen.getByRole('menuitem', { name: '执行诊断命令…' }))
    const uptimeButton = await screen.findByRole('button', { name: /uptime/ })
    fireEvent.click(uptimeButton)

    await waitFor(() =>
      expect(screen.getByText('uptime · 等待 agent 执行…')).toBeInTheDocument(),
    )
    expect(screen.getByText(/已下发，等待 agent 执行/)).toBeInTheDocument()
    expect(fetchMock).toHaveBeenNthCalledWith(6, '/api/monitoring-instances/mi_cmd3/actions', {
      method: 'POST',
      headers: {
        Accept: 'application/json',
        'Content-Type': 'application/json',
      },
      body: JSON.stringify({ command_id: 'uptime' }),
      cache: 'no-store',
      credentials: 'include',
    })
  })

  it('requires confirmation before posting sensitive monitoring instance commands', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockJSONResponse(
          monitoringInstanceRecord({
            monitoring_instance_id: 'mi_cmd_sensitive',
            binding_status: '已绑定',
            monitoring_status: '启用',
            current_health_status: '正常',
            current_active_incident_count: 0,
            current_primary_issue_summary: '',
          }),
        ),
      )
      .mockResolvedValueOnce(mockJSONResponse(emptyRuntimeFacts('mi_cmd_sensitive')))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(
        mockJSONResponse(
          managementReview(
            monitoringInstanceRecord({
              monitoring_instance_id: 'mi_cmd_sensitive',
              binding_status: '已绑定',
              monitoring_status: '启用',
              current_health_status: '正常',
              current_active_incident_count: 0,
              current_primary_issue_summary: '',
            }),
          ),
        ),
      )
      .mockResolvedValueOnce(
        mockJSONResponse({
          action_id: 'act_sensitive',
          command_id: 'systemctl_status',
          status: 'pending',
        }),
      )
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_cmd_sensitive']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Tokyo Edge' })).toBeInTheDocument(),
    )

    openRuntimeMenu()
    fireEvent.click(screen.getByRole('menuitem', { name: '执行诊断命令…' }))
    fireEvent.click(await screen.findByRole('button', { name: /systemctl status/ }))

    const dialog = await screen.findByRole('alertdialog', { name: '确认执行敏感命令' })
    expect(within(dialog).getByText(/systemctl status/)).toBeInTheDocument()
    expect(fetchMock).toHaveBeenCalledTimes(5)

    fireEvent.click(within(dialog).getByRole('button', { name: '确认执行' }))

    await waitFor(() =>
      expect(screen.getByText('systemctl status · 等待 agent 执行…')).toBeInTheDocument(),
    )
    expect(fetchMock).toHaveBeenNthCalledWith(6, '/api/monitoring-instances/mi_cmd_sensitive/actions', {
      method: 'POST',
      headers: {
        Accept: 'application/json',
        'Content-Type': 'application/json',
      },
      body: JSON.stringify({ command_id: 'systemctl_status', confirmed_sensitive: true }),
      cache: 'no-store',
      credentials: 'include',
    })
  })

  it('does not post a sensitive command when confirmation is cancelled', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockJSONResponse(
          monitoringInstanceRecord({
            monitoring_instance_id: 'mi_cmd_cancel',
            binding_status: '已绑定',
            monitoring_status: '启用',
            current_health_status: '正常',
            current_active_incident_count: 0,
            current_primary_issue_summary: '',
          }),
        ),
      )
      .mockResolvedValueOnce(mockJSONResponse(emptyRuntimeFacts('mi_cmd_cancel')))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_cmd_cancel']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Tokyo Edge' })).toBeInTheDocument(),
    )

    openRuntimeMenu()
    fireEvent.click(screen.getByRole('menuitem', { name: '执行诊断命令…' }))
    fireEvent.click(await screen.findByRole('button', { name: /systemctl status/ }))

    const dialog = await screen.findByRole('alertdialog', { name: '确认执行敏感命令' })
    fireEvent.click(within(dialog).getByRole('button', { name: '取消' }))

    await waitFor(() =>
      expect(screen.queryByRole('alertdialog', { name: '确认执行敏感命令' })).not.toBeInTheDocument(),
    )
    expect(fetchMock).toHaveBeenCalledTimes(5)
  })

  it('renders expired command output without stale stdout or stderr', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockJSONResponse(
          monitoringInstanceRecord({
            monitoring_instance_id: 'mi_cmd_expired',
            binding_status: '已绑定',
            monitoring_status: '启用',
            current_health_status: '正常',
            current_active_incident_count: 0,
            current_primary_issue_summary: '',
            last_action: {
              action_id: 'act_expired',
              command_id: 'uptime',
              status: 'done',
              exit_code: 0,
              completed_at: '2026-06-25T12:00:00Z',
              output_expires_at: '2026-06-26T12:00:00Z',
              output_expired: true,
            },
          }),
        ),
      )
      .mockResolvedValueOnce(mockJSONResponse(emptyRuntimeFacts('mi_cmd_expired')))
      .mockResolvedValueOnce(mockJSONResponse([]))
      .mockResolvedValueOnce(mockJSONResponse([]))
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_cmd_expired']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Tokyo Edge' })).toBeInTheDocument(),
    )

    openRuntimeMenu()
    fireEvent.click(screen.getByRole('menuitem', { name: '执行诊断命令…' }))
    const drawer = await screen.findByRole('dialog', { name: '执行命令抽屉' })

    expect(within(drawer).getByText(/命令输出已过期/)).toBeInTheDocument()
    expect(within(drawer).queryByText('stdout')).not.toBeInTheDocument()
    expect(within(drawer).queryByText('stderr')).not.toBeInTheDocument()
  })

  it('preserves inventory return state through onboarding cleanup, complete, and a scoped target hop', async () => {
    const inventoryState = {
      vpsInventoryHref: '/vps?workspace=workbench&view=unlinked&q=Tokyo&selected=vps_001',
    }
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL) => {
        const url = String(input)
        if (url === '/api/monitoring-instances/mi_001') {
          return mockJSONResponse(
            monitoringInstanceRecord({
              monitoring_instance_id: 'mi_001',
              binding_status: '未绑定',
              lifecycle_status: '待接入',
              ever_connected: false,
              monitoring_status: '启用',
              current_health_status: '正常',
              current_active_incident_count: 0,
              current_primary_issue_summary: '',
              last_heartbeat_at: null, last_trusted_online_at: null,
              last_sync_at: null,
            }),
          )
        }
        if (url.startsWith('/api/monitoring-instances/mi_001/runtime-facts')) {
          return mockJSONResponse(emptyRuntimeFacts('mi_001'))
        }
        if (url === '/api/monitoring-instances/mi_001/install-command') {
          return mockJSONResponse({
            command: 'curl -fsSL https://center.example.invalid/api/agent/install.sh | sudo bash',
            issued_at: '2026-04-24T09:00:00Z',
            expires_at: '2026-04-24T09:30:00Z',
            installer_url: 'https://center.example.invalid/api/agent/install.sh',
            public_base_url: 'https://center.example.invalid',
            agent_version: 'v1.0.0',
            release_repo: 'houfeng/houfeng',
          })
        }
        return mockJSONResponse([])
      }),
    )

    render(
      <MemoryRouter
        initialEntries={[{
          pathname: '/monitoring/mi_001',
          search: '?onboarding=1&return_vps=vps_001',
          state: inventoryState,
        }]}
      >
        <Routes>
          <Route
            path="/monitoring/:monitoringInstanceId"
            element={(
              <>
                <LocationStateProbe />
                <MonitoringDetailPage />
              </>
            )}
          />
          <Route
            path="/vps/:vpsId"
            element={(
              <>
                <LocationStateProbe />
                <ServiceDossier
                  service={{
                    service_id: 'svc_001',
                    vps_id: 'vps_001',
                    name: 'Gateway',
                    service_type: 'web',
                    status: 'active',
                    url: 'https://example.invalid',
                    target_id: 'tg_001',
                    labels: [],
                    note: '',
                    created_at: '2026-08-01T00:00:00Z',
                    updated_at: '2026-08-01T00:00:00Z',
                  }}
                />
              </>
            )}
          />
          <Route path="/targets/:targetId" element={<LocationStateProbe />} />
        </Routes>
      </MemoryRouter>,
    )

    const drawer = await screen.findByRole('dialog', { name: '监控实例接入抽屉' })
    await waitFor(() => {
      expect(screen.getByTestId('location-probe')).toHaveTextContent('/monitoring/mi_001')
      expect(screen.getByTestId('location-probe')).not.toHaveTextContent('onboarding=')
      expect(screen.getByTestId('location-probe')).toHaveTextContent('return_vps=vps_001')
    })
    expect(screen.getByTestId('location-probe')).toHaveAttribute('data-state', JSON.stringify(inventoryState))

    fireEvent.click(within(drawer).getByRole('button', { name: '生成一键安装命令' }))
    const completeButton = await within(drawer).findByRole('button', { name: '完成并返回 VPS' })
    fireEvent.click(completeButton)

    await waitFor(() => {
      expect(screen.getByTestId('location-probe')).toHaveTextContent('/vps/vps_001')
    })
    expect(screen.getByTestId('location-probe')).toHaveAttribute('data-state', JSON.stringify(inventoryState))

    fireEvent.click(screen.getByRole('link', { name: 'tg_001' }))
    expect(screen.getByTestId('location-probe')).toHaveTextContent('/targets/tg_001')
    expect(screen.getByTestId('location-probe')).toHaveAttribute('data-state', JSON.stringify(inventoryState))
  })

  describe('handoff gap H-01: VPS origin retention and return provenance', () => {
    const sampleDetail = {
      monitoring_instance_id: 'mi_001',
      display_name: 'Tokyo Edge',
      region: 'ap-northeast-1',
      city: 'Tokyo',
      provider: 'Vultr',
      lifecycle_status: '已接入',
      monitoring_status: '启用',
      binding_status: '已绑定',
      labels: ['edge'],
      note: '',
      current_health_status: '正常',
      last_heartbeat_at: '2026-04-24T09:00:00Z', last_trusted_online_at: '2026-04-24T09:00:00Z',
      last_sync_at: '2026-04-24T09:05:00Z',
      current_active_incident_count: 0,
      current_primary_issue_summary: '',
      created_at: '2026-04-20T00:00:00Z',
      updated_at: '2026-04-24T09:05:00Z',
    }

    it('retains validated origin independent of onboarding and displays "返回来源 VPS" when unlinked', async () => {
      const navState = { from: 'vps-workbench' }
      const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
        const path = String(input)
        if (path === '/api/monitoring-instances/mi_001') return mockJSONResponse(sampleDetail)
        if (path === '/api/monitoring-instances/mi_001/runtime-facts') return mockJSONResponse({ monitoring_instance_id: 'mi_001', latest_host_sample: null, recent_host_samples: [] })
        if (path === '/api/monitoring-instances/mi_001/incidents') return mockJSONResponse([])
        if (path === '/api/monitoring-instances/mi_001/events') return mockJSONResponse([])
        if (path === '/api/monitoring-instances/mi_001/vps') return mockJSONResponse([])
        return mockJSONResponse([])
      })
      vi.stubGlobal('fetch', fetchMock)

      render(
        <MemoryRouter
          initialEntries={[{
            pathname: '/monitoring/mi_001',
            search: '?return_vps=vps_tokyo_origin',
            state: navState,
          }]}
        >
          <Routes>
            <Route
              path="/monitoring/:monitoringInstanceId"
              element={(
                <>
                  <LocationStateProbe />
                  <MonitoringDetailPage />
                </>
              )}
            />
          </Routes>
        </MemoryRouter>,
      )

      await waitFor(() => expect(screen.getByRole('link', { name: '未关联 VPS' })).toBeInTheDocument())
      expect(screen.queryByRole('dialog', { name: '监控实例接入抽屉' })).not.toBeInTheDocument()
      expect(screen.getByRole('link', { name: '未关联 VPS' })).toHaveAttribute('href', '/vps?view=unlinked')
      const returnLink = screen.getByRole('link', { name: '返回来源 VPS' })
      expect(returnLink).toHaveAttribute('href', '/vps/vps_tokyo_origin')
      expect(screen.getByTestId('location-probe')).toHaveAttribute('data-state', JSON.stringify(navState))
    })

    it('displays "返回来源 VPS" when relation fetch fails', async () => {
      const navState = { from: 'vps-workbench' }
      const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
        const path = String(input)
        if (path === '/api/monitoring-instances/mi_001') return mockJSONResponse(sampleDetail)
        if (path === '/api/monitoring-instances/mi_001/runtime-facts') return mockJSONResponse({ monitoring_instance_id: 'mi_001', latest_host_sample: null, recent_host_samples: [] })
        if (path === '/api/monitoring-instances/mi_001/incidents') return mockJSONResponse([])
        if (path === '/api/monitoring-instances/mi_001/events') return mockJSONResponse([])
        if (path === '/api/monitoring-instances/mi_001/vps') return mockJSONResponse({ error: 'failed' }, 500)
        return mockJSONResponse([])
      })
      vi.stubGlobal('fetch', fetchMock)

      render(
        <MemoryRouter
          initialEntries={[{
            pathname: '/monitoring/mi_001',
            search: '?return_vps=vps_tokyo_origin',
            state: navState,
          }]}
        >
          <Routes>
            <Route
              path="/monitoring/:monitoringInstanceId"
              element={(
                <>
                  <LocationStateProbe />
                  <MonitoringDetailPage />
                </>
              )}
            />
          </Routes>
        </MemoryRouter>,
      )

      await waitFor(() => expect(screen.getByText('关联 VPS 未同步')).toBeInTheDocument())
      const returnLink = screen.getByRole('link', { name: '返回来源 VPS' })
      expect(returnLink).toHaveAttribute('href', '/vps/vps_tokyo_origin')
    })

    it('displays "返回来源 VPS" when linked to a different VPS while truthfully showing actual link', async () => {
      const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
        const path = String(input)
        if (path === '/api/monitoring-instances/mi_001') return mockJSONResponse(sampleDetail)
        if (path === '/api/monitoring-instances/mi_001/runtime-facts') return mockJSONResponse({ monitoring_instance_id: 'mi_001', latest_host_sample: null, recent_host_samples: [] })
        if (path === '/api/monitoring-instances/mi_001/incidents') return mockJSONResponse([])
        if (path === '/api/monitoring-instances/mi_001/events') return mockJSONResponse([])
        if (path === '/api/monitoring-instances/mi_001/vps') {
          return mockJSONResponse([{
            vps_id: 'vps_other_002',
            display_name: 'Other Edge VPS',
            provider_id: 'pv_001',
            provider_name: 'Hetzner',
            country: 'JP',
            region: 'Kanto',
            city: 'Tokyo',
            lifecycle_status: 'active',
            usage_status: 'in_use',
            renewal_decision: 'keep',
            importance: 'normal',
            labels: [],
            archived_at: null,
            linked_at: '2026-04-24T09:06:00Z',
            note: '',
          }])
        }
        return mockJSONResponse([])
      })
      vi.stubGlobal('fetch', fetchMock)

      render(
        <MemoryRouter
          initialEntries={[{
            pathname: '/monitoring/mi_001',
            search: '?return_vps=vps_tokyo_origin',
          }]}
        >
          <Routes>
            <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
          </Routes>
        </MemoryRouter>,
      )

      await waitFor(() => expect(screen.getByText('Other Edge VPS')).toBeInTheDocument())
      expect(screen.getByRole('link', { name: 'Other Edge VPS' })).toHaveAttribute('href', '/vps/vps_other_002')
      const returnLink = screen.getByRole('link', { name: '返回来源 VPS' })
      expect(returnLink).toHaveAttribute('href', '/vps/vps_tokyo_origin')
    })

    it('does not display redundant "返回来源 VPS" when actual linked VPS is the origin VPS', async () => {
      const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
        const path = String(input)
        if (path === '/api/monitoring-instances/mi_001') return mockJSONResponse(sampleDetail)
        if (path === '/api/monitoring-instances/mi_001/runtime-facts') return mockJSONResponse({ monitoring_instance_id: 'mi_001', latest_host_sample: null, recent_host_samples: [] })
        if (path === '/api/monitoring-instances/mi_001/incidents') return mockJSONResponse([])
        if (path === '/api/monitoring-instances/mi_001/events') return mockJSONResponse([])
        if (path === '/api/monitoring-instances/mi_001/vps') {
          return mockJSONResponse([{
            vps_id: 'vps_tokyo_origin',
            display_name: 'Tokyo Origin VPS',
            provider_id: 'pv_001',
            provider_name: 'Hetzner',
            country: 'JP',
            region: 'Kanto',
            city: 'Tokyo',
            lifecycle_status: 'active',
            usage_status: 'in_use',
            renewal_decision: 'keep',
            importance: 'normal',
            labels: [],
            archived_at: null,
            linked_at: '2026-04-24T09:06:00Z',
            note: '',
          }])
        }
        return mockJSONResponse([])
      })
      vi.stubGlobal('fetch', fetchMock)

      render(
        <MemoryRouter
          initialEntries={[{
            pathname: '/monitoring/mi_001',
            search: '?return_vps=vps_tokyo_origin',
          }]}
        >
          <Routes>
            <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
          </Routes>
        </MemoryRouter>,
      )

      await waitFor(() => expect(screen.getByText('Tokyo Origin VPS')).toBeInTheDocument())
      expect(screen.getByRole('link', { name: 'Tokyo Origin VPS' })).toHaveAttribute('href', '/vps/vps_tokyo_origin')
      expect(screen.queryByRole('link', { name: '返回来源 VPS' })).not.toBeInTheDocument()
    })

    it('offers "返回来源 VPS" on unavailable page when monitoring instance is not found', async () => {
      const navState = { from: 'vps-workbench' }
      const fetchMock = vi.fn(async () => mockJSONResponse({ error: '监控实例不存在' }, 404))
      vi.stubGlobal('fetch', fetchMock)

      render(
        <MemoryRouter
          initialEntries={[{
            pathname: '/monitoring/mi_missing',
            search: '?return_vps=vps_tokyo_origin',
            state: navState,
          }]}
        >
          <Routes>
            <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
          </Routes>
        </MemoryRouter>,
      )

      await waitFor(() => expect(screen.getByRole('heading', { name: '监控实例详情不可用' })).toBeInTheDocument())
      const returnLink = screen.getByRole('link', { name: '返回来源 VPS' })
      expect(returnLink).toHaveAttribute('href', '/vps/vps_tokyo_origin')
      expect(screen.getByRole('link', { name: '返回监控实例列表' })).toHaveAttribute('href', '/monitoring')
    })

    it('rejects unsafe or invalid return_vps and never renders malicious links', async () => {
      const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
        const path = String(input)
        if (path === '/api/monitoring-instances/mi_001') return mockJSONResponse(sampleDetail)
        if (path === '/api/monitoring-instances/mi_001/runtime-facts') return mockJSONResponse({ monitoring_instance_id: 'mi_001', latest_host_sample: null, recent_host_samples: [] })
        if (path === '/api/monitoring-instances/mi_001/incidents') return mockJSONResponse([])
        if (path === '/api/monitoring-instances/mi_001/events') return mockJSONResponse([])
        if (path === '/api/monitoring-instances/mi_001/vps') return mockJSONResponse([])
        return mockJSONResponse([])
      })
      vi.stubGlobal('fetch', fetchMock)

      render(
        <MemoryRouter
          initialEntries={[{
            pathname: '/monitoring/mi_001',
            search: '?return_vps=javascript:alert(1)',
          }]}
        >
          <Routes>
            <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
          </Routes>
        </MemoryRouter>,
      )

      await waitFor(() => expect(screen.getByRole('link', { name: '未关联 VPS' })).toBeInTheDocument())
      expect(screen.queryByRole('link', { name: '返回来源 VPS' })).not.toBeInTheDocument()
      expect(screen.getByRole('link', { name: '未关联 VPS' })).toBeInTheDocument()
    })

    it('preserves normal no-origin behavior without "返回来源 VPS"', async () => {
      const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
        const path = String(input)
        if (path === '/api/monitoring-instances/mi_001') return mockJSONResponse(sampleDetail)
        if (path === '/api/monitoring-instances/mi_001/runtime-facts') return mockJSONResponse({ monitoring_instance_id: 'mi_001', latest_host_sample: null, recent_host_samples: [] })
        if (path === '/api/monitoring-instances/mi_001/incidents') return mockJSONResponse([])
        if (path === '/api/monitoring-instances/mi_001/events') return mockJSONResponse([])
        if (path === '/api/monitoring-instances/mi_001/vps') return mockJSONResponse([])
        return mockJSONResponse([])
      })
      vi.stubGlobal('fetch', fetchMock)

      render(
        <MemoryRouter initialEntries={['/monitoring/mi_001']}>
          <Routes>
            <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
          </Routes>
        </MemoryRouter>,
      )

      await waitFor(() => expect(screen.getByRole('link', { name: '未关联 VPS' })).toBeInTheDocument())
      expect(screen.queryByRole('link', { name: '返回来源 VPS' })).not.toBeInTheDocument()
      expect(screen.getByRole('link', { name: '未关联 VPS' })).toBeInTheDocument()
    })

    it('carries validated return_vps through activity and restores header source VPS on return', async () => {
      const navState = {
        monitoringListHref: '/monitoring?view=abnormal&selected=mi_001',
        return_vps: 'vps_SHOULD_NOT_USE',
      }
      const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
        const path = String(input)
        if (path === '/api/monitoring-instances/mi_001') return mockJSONResponse(sampleDetail)
        if (path === '/api/monitoring-instances/mi_001/runtime-facts?window=24h&projection=detail') {
          return mockJSONResponse({ monitoring_instance_id: 'mi_001', latest_host_sample: null, recent_host_samples: [] })
        }
        if (path === '/api/monitoring-instances/mi_001/runtime-facts?window=7d&projection=detail') {
          return mockJSONResponse({ monitoring_instance_id: 'mi_001', latest_host_sample: null, recent_host_samples: [] })
        }
        if (path.startsWith('/api/incidents')) return mockJSONResponse([])
        if (path.startsWith('/api/events')) return mockJSONResponse([])
        if (path === '/api/monitoring-instances/mi_001/vps') return mockJSONResponse([])
        if (path.startsWith('/api/subjects/monitoring_instance/mi_001/activity')) {
          return mockJSONResponse({
            subject: {
              kind: 'monitoring_instance',
              source_id: 'mi_001',
              identity: { display_name: 'Tokyo Edge' },
              live_route: '/monitoring/mi_001',
              status: 'live',
            },
            view: 'activity',
            snapshot_cursor: 'snap',
            freshness: { state: 'ready', visible_observed_at: null, new_items_available: false, reason_code: '' },
            items: [],
            source_statuses: [],
          })
        }
        return mockJSONResponse([])
      })
      vi.stubGlobal('fetch', fetchMock)

      render(
        <MemoryRouter
          initialEntries={[{
            pathname: '/monitoring/mi_001',
            search: '?return_vps=vps_tokyo_origin&window=7d',
            state: navState,
          }]}
        >
          <Routes>
            <Route path="/monitoring/:monitoringInstanceId/activity" element={<SubjectActivityPage />} />
            <Route
              path="/monitoring/:monitoringInstanceId"
              element={(
                <>
                  <LocationStateProbe />
                  <MonitoringDetailPage />
                </>
              )}
            />
          </Routes>
        </MemoryRouter>,
      )

      await waitFor(() => expect(screen.getByRole('link', { name: '未关联 VPS' })).toBeInTheDocument())
      const activityLink = screen.getByRole('link', { name: '活动' })
      expect(activityLink).toHaveAttribute('href', '/monitoring/mi_001/activity?return_vps=vps_tokyo_origin')
      expect(activityLink.getAttribute('href')).not.toContain('window=')
      fireEvent.click(activityLink)

      await waitFor(() => expect(screen.getByRole('link', { name: '概览' })).toBeInTheDocument())
      expect(screen.getByRole('link', { name: '概览' })).toHaveAttribute(
        'href',
        '/monitoring/mi_001?return_vps=vps_tokyo_origin',
      )
      fireEvent.click(screen.getByRole('link', { name: '概览' }))

      await waitFor(() => expect(screen.getByRole('link', { name: '返回来源 VPS' })).toBeInTheDocument())
      expect(screen.getByRole('link', { name: '返回来源 VPS' })).toHaveAttribute('href', '/vps/vps_tokyo_origin')
      expect(screen.getByTestId('location-probe')).toHaveTextContent('return_vps=vps_tokyo_origin')
      expect(screen.getByTestId('location-probe')).not.toHaveTextContent('window=')
      expect(screen.getByTestId('location-probe')).toHaveAttribute('data-state', JSON.stringify(navState))
      expect(fetchMock).toHaveBeenCalledWith('/api/monitoring-instances/mi_001/runtime-facts?window=24h&projection=detail', {
        signal: expect.any(AbortSignal),
        headers: { Accept: 'application/json' },
        cache: 'no-store',
        credentials: 'include',
      })
    })

    it('carries validated return_vps and list selection through new-record nested return', async () => {
      const navState = {
        monitoringListHref: '/monitoring?view=abnormal&selected=mi_001',
        return_vps: 'vps_SHOULD_NOT_USE',
      }
      const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
        const path = String(input)
        if (path === '/api/monitoring-instances/mi_001') return mockJSONResponse(sampleDetail)
        if (path === '/api/monitoring-instances/mi_001/runtime-facts?window=24h&projection=detail') {
          return mockJSONResponse({ monitoring_instance_id: 'mi_001', latest_host_sample: null, recent_host_samples: [] })
        }
        if (path.startsWith('/api/incidents')) return mockJSONResponse([])
        if (path.startsWith('/api/events')) return mockJSONResponse([])
        if (path === '/api/monitoring-instances/mi_001/vps') return mockJSONResponse([])
        if (path.startsWith('/api/subjects/monitoring_instance/mi_001/activity')) {
          return mockJSONResponse({
            subject: {
              kind: 'monitoring_instance',
              source_id: 'mi_001',
              identity: { display_name: 'Tokyo Edge' },
              live_route: '/monitoring/mi_001',
              status: 'live',
            },
            view: 'records',
            snapshot_cursor: 'snap',
            freshness: { state: 'ready', visible_observed_at: null, new_items_available: false, reason_code: '' },
            items: [],
            source_statuses: [],
          })
        }
        if (path.startsWith('/api/record-drafts')) return mockJSONResponse({ items: [] })
        return mockJSONResponse([])
      })
      vi.stubGlobal('fetch', fetchMock)

      render(
        <MemoryRouter
          initialEntries={[{
            pathname: '/monitoring/mi_001',
            search: '?return_vps=vps_tokyo_origin',
            state: navState,
          }]}
        >
          <Routes>
            <Route path="/monitoring/:monitoringInstanceId/records" element={<SubjectRecordsPage />} />
            <Route path="/records/new" element={<RecordNewPage />} />
            <Route
              path="/monitoring/:monitoringInstanceId"
              element={(
                <>
                  <LocationStateProbe />
                  <MonitoringDetailPage />
                </>
              )}
            />
          </Routes>
        </MemoryRouter>,
      )

      await waitFor(() => expect(screen.getByRole('link', { name: '记录' })).toBeInTheDocument())
      fireEvent.click(screen.getByRole('link', { name: '记录' }))

      await waitFor(() => expect(screen.getAllByRole('link', { name: '新建记录' }).length).toBeGreaterThan(0))
      const newRecord = screen.getAllByRole('link', { name: '新建记录' })[0]!
      expect(newRecord.getAttribute('href')).toContain('return_to=%2Fmonitoring%2Fmi_001%2Frecords')
      expect(newRecord.getAttribute('href')).not.toContain('return_vps=')
      fireEvent.click(newRecord)

      await waitFor(() => expect(screen.getByRole('link', { name: /返回主体/ })).toBeInTheDocument())
      expect(screen.getByRole('link', { name: /返回主体/ })).toHaveAttribute(
        'href',
        '/monitoring/mi_001/records?return_vps=vps_tokyo_origin',
      )
      fireEvent.click(screen.getByRole('link', { name: /返回主体/ }))

      await waitFor(() => expect(screen.getByRole('link', { name: '概览' })).toBeInTheDocument())
      fireEvent.click(screen.getByRole('link', { name: '概览' }))

      await waitFor(() => expect(screen.getByRole('link', { name: '返回来源 VPS' })).toBeInTheDocument())
      expect(screen.getByRole('link', { name: '返回来源 VPS' })).toHaveAttribute('href', '/vps/vps_tokyo_origin')
      expect(screen.getByTestId('location-probe')).toHaveTextContent('/monitoring/mi_001?return_vps=vps_tokyo_origin')
      expect(JSON.parse(screen.getByTestId('location-probe').getAttribute('data-state')!)).toEqual({
        monitoringListHref: '/monitoring?view=abnormal&selected=mi_001',
        return_vps: 'vps_tokyo_origin',
      })
    })

    it('refuses invalid return_vps provenance through the new-record nested return', async () => {
      const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
        const path = String(input)
        if (path === '/api/monitoring-instances/mi_001') return mockJSONResponse(sampleDetail)
        if (path === '/api/monitoring-instances/mi_001/runtime-facts?window=24h&projection=detail') {
          return mockJSONResponse({ monitoring_instance_id: 'mi_001', latest_host_sample: null, recent_host_samples: [] })
        }
        if (path.startsWith('/api/incidents') || path.startsWith('/api/events')) return mockJSONResponse([])
        if (path === '/api/monitoring-instances/mi_001/vps') return mockJSONResponse([])
        if (path.startsWith('/api/subjects/monitoring_instance/mi_001/activity')) {
          return mockJSONResponse({
            subject: {
              kind: 'monitoring_instance',
              source_id: 'mi_001',
              identity: { display_name: 'Tokyo Edge' },
              live_route: '/monitoring/mi_001',
              status: 'live',
            },
            view: 'records',
            snapshot_cursor: 'snap',
            freshness: { state: 'ready', visible_observed_at: null, new_items_available: false, reason_code: '' },
            items: [],
            source_statuses: [],
          })
        }
        if (path.startsWith('/api/record-drafts')) return mockJSONResponse({ items: [] })
        return mockJSONResponse([])
      })
      vi.stubGlobal('fetch', fetchMock)

      render(
        <MemoryRouter
          initialEntries={[{
            pathname: '/monitoring/mi_001',
            search: '?return_vps=javascript:alert(1)',
            state: { monitoringListHref: '/monitoring?selected=mi_001' },
          }]}
        >
          <Routes>
            <Route path="/monitoring/:monitoringInstanceId/records" element={<SubjectRecordsPage />} />
            <Route path="/records/new" element={<RecordNewPage />} />
            <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
          </Routes>
        </MemoryRouter>,
      )

      await waitFor(() => expect(screen.getByRole('link', { name: '记录' })).toBeInTheDocument())
      expect(screen.queryByRole('link', { name: '返回来源 VPS' })).not.toBeInTheDocument()
      fireEvent.click(screen.getByRole('link', { name: '记录' }))
      await waitFor(() => expect(screen.getAllByRole('link', { name: '新建记录' }).length).toBeGreaterThan(0))
      fireEvent.click(screen.getAllByRole('link', { name: '新建记录' })[0]!)
      await waitFor(() => expect(screen.getByRole('link', { name: /返回主体/ })).toBeInTheDocument())
      expect(screen.getByRole('link', { name: /返回主体/ })).toHaveAttribute('href', '/monitoring/mi_001/records')
      expect(screen.getByRole('link', { name: /返回主体/ }).getAttribute('href')).not.toContain('javascript')
      fireEvent.click(screen.getByRole('link', { name: /返回主体/ }))
      await waitFor(() => expect(screen.getByRole('link', { name: '概览' })).toBeInTheDocument())
      expect(screen.getByRole('link', { name: '概览' })).toHaveAttribute('href', '/monitoring/mi_001')
      fireEvent.click(screen.getByRole('link', { name: '概览' }))
      await waitFor(() => expect(screen.getByRole('heading', { name: 'Tokyo Edge' })).toBeInTheDocument())
      expect(screen.queryByRole('link', { name: '返回来源 VPS' })).not.toBeInTheDocument()
      expect(screen.queryByRole('link', { name: /javascript/ })).not.toBeInTheDocument()
    })
  })

  describe('latest command result shortcut', () => {
    const completedAction = {
      action_id: 'act_quick',
      command_id: 'uptime',
      status: 'done',
      exit_code: 0,
      stdout: 'up 10 days',
      completed_at: '2026-06-25T12:00:00Z',
    }

    function renderShortcutCase(overrides: Partial<Record<string, unknown>>) {
      const record = monitoringInstanceRecord({
        monitoring_instance_id: 'mi_cmd_quick',
        binding_status: '已绑定',
        monitoring_status: '启用',
        current_health_status: '正常',
        current_active_incident_count: 0,
        current_primary_issue_summary: '',
        last_action: completedAction,
        ...overrides,
      })
      const fetchMock = vi.fn<(input: RequestInfo | URL, init?: RequestInit) => Promise<Response>>(async (input) => {
        const path = String(input)
        if (path === '/api/monitoring-instances/mi_cmd_quick') return mockJSONResponse(record)
        if (path.startsWith('/api/monitoring-instances/mi_cmd_quick/runtime-facts')) {
          return mockJSONResponse(emptyRuntimeFacts('mi_cmd_quick'))
        }
        if (path === '/api/monitoring-instances/mi_cmd_quick/management-review') {
          return mockJSONResponse(managementReview(record))
        }
        if (path === '/api/monitoring-instances/mi_cmd_quick/actions') {
          return mockJSONResponse({ action_id: 'act_new', command_id: 'uptime', status: 'pending' })
        }
        return mockJSONResponse([])
      })
      vi.stubGlobal('fetch', fetchMock)
      render(
        <MemoryRouter initialEntries={['/monitoring/mi_cmd_quick']}>
          <Routes>
            <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
          </Routes>
        </MemoryRouter>,
      )
      return fetchMock
    }

    it.each([
      ['active', {}],
      ['retired', { lifecycle_status: '已退役', monitoring_status: '暂停', is_current: false }],
      ['archived', { lifecycle_status: '已退役', monitoring_status: '暂停', is_current: false, vps_lifecycle_status: 'archived', archived_at: '2026-06-26T00:00:00Z' }],
    ])('opens a result-only view without execution controls for a %s instance', async (_state, overrides) => {
      const fetchMock = renderShortcutCase(overrides)

      await waitFor(() =>
        expect(screen.getByRole('heading', { name: 'Tokyo Edge' })).toBeInTheDocument(),
      )

      fireEvent.click(screen.getByRole('button', { name: '查看最近命令结果' }))
      const drawer = await screen.findByRole('dialog', { name: '最近命令结果抽屉' })
      expect(within(drawer).getByText(/up 10 days/)).toBeInTheDocument()
      expect(within(drawer).getByText('仅查看最近一次命令的执行结果；此处不下发新命令。')).toBeInTheDocument()
      expect(screen.queryByRole('dialog', { name: '执行命令抽屉' })).not.toBeInTheDocument()
      expect(within(drawer).queryByRole('button', { name: /uptime/ })).not.toBeInTheDocument()
      expect(within(drawer).queryByRole('button', { name: /systemctl status/ })).not.toBeInTheDocument()
      expect(
        fetchMock.mock.calls.some(([input, init]) => String(input).endsWith('/actions') && init?.method === 'POST'),
      ).toBe(false)
    })

    it('keeps command execution available from the management menu for an eligible instance', async () => {
      const fetchMock = renderShortcutCase({})

      await waitFor(() =>
        expect(screen.getByRole('heading', { name: 'Tokyo Edge' })).toBeInTheDocument(),
      )

      fireEvent.click(screen.getByRole('button', { name: '查看最近命令结果' }))
      fireEvent.click(within(await screen.findByRole('dialog', { name: '最近命令结果抽屉' })).getByRole('button', { name: '关闭' }))
      await waitFor(() => expect(screen.queryByRole('dialog', { name: '最近命令结果抽屉' })).not.toBeInTheDocument())

      openRuntimeMenu()
      fireEvent.click(screen.getByRole('menuitem', { name: '执行诊断命令…' }))
      const drawer = await screen.findByRole('dialog', { name: '执行命令抽屉' })
      fireEvent.click(within(drawer).getByRole('button', { name: /uptime/ }))

      await waitFor(() =>
        expect(
          fetchMock.mock.calls.some(([input, init]) =>
            String(input) === '/api/monitoring-instances/mi_cmd_quick/actions' && init?.method === 'POST',
          ),
        ).toBe(true),
      )
    })

    it('does not offer command execution from the management menu for a retired instance', async () => {
      renderShortcutCase({ lifecycle_status: '已退役', monitoring_status: '暂停', is_current: false })

      await waitFor(() =>
        expect(screen.getByRole('heading', { name: 'Tokyo Edge' })).toBeInTheDocument(),
      )

      openRuntimeMenu()
      expect(screen.queryByRole('menuitem', { name: '执行诊断命令…' })).not.toBeInTheDocument()
    })
  })

  it('labels retained retirement counts as related records inside collapsible details', async () => {
    const record = monitoringInstanceRecord({
      monitoring_instance_id: 'mi_retire_counts',
      display_name: 'Counts Edge',
      binding_status: '已绑定',
      current_health_status: '正常',
      current_active_incident_count: 0,
      current_primary_issue_summary: '',
    })
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL) => {
        const path = String(input)
        if (path === '/api/monitoring-instances/mi_retire_counts') return mockJSONResponse(record)
        if (path === '/api/monitoring-instances/mi_retire_counts/runtime-facts?window=24h&projection=detail') {
          return mockJSONResponse(emptyRuntimeFacts('mi_retire_counts'))
        }
        if (path.startsWith('/api/incidents') || path.startsWith('/api/events')) return mockJSONResponse([])
        if (path === '/api/monitoring-instances/mi_retire_counts/vps') return mockJSONResponse([])
        if (path === '/api/monitoring-instances/mi_retire_counts/management-review') {
          return mockJSONResponse(
            managementReview(record, {
              counts: emptyManagementCounts({ host_sample_count: 3, command_action_audit_count: 4 }),
              can_retire: true,
            }),
          )
        }
        return mockJSONResponse([])
      }),
    )

    render(
      <MemoryRouter initialEntries={['/monitoring/mi_retire_counts']}>
        <Routes>
          <Route path="/monitoring/:monitoringInstanceId" element={<MonitoringDetailPage />} />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByRole('heading', { name: 'Counts Edge' })).toBeInTheDocument())
    openRuntimeMenu()
    await waitFor(() => expect(screen.getByRole('menuitem', { name: '退役' })).toBeEnabled())
    fireEvent.click(screen.getByRole('menuitem', { name: '退役' }))
    const dialog = await screen.findByRole('alertdialog', { name: '退役监控实例' })
    expect(within(dialog).queryByText(/涉及清理/)).not.toBeInTheDocument()
    expect(within(dialog).getByText(/退役本身不删除这些记录/)).toBeInTheDocument()
    expect(within(dialog).getByText(/命令审计作为历史证据保留/)).toBeInTheDocument()
    const summary = within(dialog).getByText(/相关记录统计（共 7 条）/)
    const details = summary.closest('details')
    expect(details).toHaveClass('md-retire-counts')
    expect(details).not.toHaveAttribute('open')
    fireEvent.click(summary)
    expect(details).toHaveAttribute('open')
  })
})
