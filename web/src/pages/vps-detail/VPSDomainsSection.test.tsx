import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { describe, expect, it, vi } from 'vitest'

import type { AssetDomainRecord, AssetServiceRecord } from '../../lib/types'
import * as api from '../../lib/api'
import { DomainDossier } from './VPSDomainsSection'
import { VPSOverviewRelationPanels } from './VPSOverviewRelationPanels'
import { useVPSManagementController } from './hooks/useVPSManagementController'

function service(overrides: Partial<AssetServiceRecord> = {}): AssetServiceRecord {
  return {
    service_id: 'svc_001',
    vps_id: 'vps_001',
    name: 'Gateway',
    service_type: 'web',
    status: 'active',
    url: 'https://example.invalid',
    labels: [],
    note: '',
    created_at: '2026-08-01T00:00:00Z',
    updated_at: '2026-08-01T00:00:00Z',
    ...overrides,
  }
}

function domain(overrides: Partial<AssetDomainRecord> = {}): AssetDomainRecord {
  return {
    domain_id: 'domain_001',
    vps_id: 'vps_001',
    domain_name: 'edge.example.com',
    purpose: 'gateway',
    status: 'active',
    registrar: 'Example',
    auto_renew: true,
    https_enabled: true,
    labels: [],
    note: '',
    created_at: '2026-08-01T00:00:00Z',
    updated_at: '2026-08-01T00:00:00Z',
    ...overrides,
  }
}

function DomainPanelHarness() {
  const management = useVPSManagementController()
  return <><button type="button" onClick={() => management.openPanel('domains-detail')}>打开域名</button><VPSOverviewRelationPanels vpsId="vps_001" management={management} /></>
}

function renderSection(domains: AssetDomainRecord[], services: AssetServiceRecord[] = []) {
  return render(
    <MemoryRouter>
      <ul>{domains.map((item) => <DomainDossier key={item.domain_id} domain={item} services={services} />)}</ul>
    </MemoryRouter>,
  )
}

describe('VPSDomainsSection', () => {
  it('shows the linked service name beside the association id when metadata arrives', () => {
    renderSection([domain({ service_id: 'svc_001' })], [service()])
    const row = within(screen.getByRole('listitem'))
    expect(row.getByText('Gateway')).toBeInTheDocument()
    expect(row.getByText('svc_001')).toBeInTheDocument()
  })

  it('falls back to the association id when the linked service is missing', () => {
    renderSection([domain({ service_id: 'svc_001' })])
    const row = within(screen.getByRole('listitem'))
    expect(row.getByText('svc_001')).toBeInTheDocument()
    expect(row.queryByText('Gateway')).not.toBeInTheDocument()
    expect(row.getAllByText('svc_001')).toHaveLength(1)
  })

  it('keeps multiple domain records without inventing missing associations', () => {
    renderSection(
      [
        domain({ service_id: 'svc_001' }),
        domain({
          domain_id: 'domain_002',
          domain_name: 'very.long.unused.example.invalid',
          service_id: null,
          target_id: null,
        }),
      ],
      [service()],
    )
    const rows = screen.getAllByRole('listitem')
    expect(rows).toHaveLength(2)
    const linked = rows[0]
    const unused = rows[1]
    if (!linked || !unused) throw new Error('missing domain row')
    expect(within(linked).getByText('Gateway')).toBeInTheDocument()
    expect(within(unused).getByText('very.long.unused.example.invalid')).toBeInTheDocument()
    expect(within(unused).queryByText('Gateway')).not.toBeInTheDocument()
    expect(within(unused).queryByText('svc_001')).not.toBeInTheDocument()
  })

  it('retains the association ID and retries a failed service lookup', async () => {
    vi.spyOn(api, 'listVPSDomains').mockResolvedValue([domain({ service_id: 'svc_001' })])
    const services = vi.spyOn(api, 'listVPSServices').mockRejectedValueOnce(new Error('加载关联服务失败')).mockResolvedValue([service()])
    vi.spyOn(api, 'listVPSAssociations').mockResolvedValue([])
    vi.spyOn(api, 'listAssetDomains').mockResolvedValue([])
    render(<MemoryRouter><DomainPanelHarness /></MemoryRouter>)
    fireEvent.click(screen.getByRole('button', { name: '打开域名' }))
    expect(await screen.findByText('加载关联服务失败')).toBeInTheDocument()
    await waitFor(() => expect(screen.getByText('svc_001')).toBeInTheDocument())
    fireEvent.click(screen.getByRole('button', { name: '重试加载服务' }))
    expect(await screen.findByText('Gateway')).toBeInTheDocument()
    expect(services).toHaveBeenCalledTimes(2)
    vi.restoreAllMocks()
  })

  it('exposes a loading status while the domain request is pending', () => {
    vi.spyOn(api, 'listVPSDomains').mockReturnValue(new Promise(() => {}))
    vi.spyOn(api, 'listVPSServices').mockResolvedValue([])
    render(<MemoryRouter><DomainPanelHarness /></MemoryRouter>)
    fireEvent.click(screen.getByRole('button', { name: '打开域名' }))
    expect(screen.getByRole('status')).toHaveTextContent('正在加载域名')
    vi.restoreAllMocks()
  })
})
