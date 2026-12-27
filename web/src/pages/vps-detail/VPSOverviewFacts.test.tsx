import { render, screen } from '@testing-library/react'
import { expect, it } from 'vitest'
import type { VPSOverviewIdentity } from '../../lib/types'
import { VPSOverviewFacts } from './VPSOverviewFacts'

it('keeps connection copy controls within definition descriptions', () => {
  const identity: VPSOverviewIdentity = { vps_id: 'vps_1', display_name: 'Example', provider_name: '', product_name: '', country: '', region: '', city: '', datacenter: '', ipv4: '192.0.2.1', ipv6: '', lifecycle_status: 'active', usage_status: 'idle', renewal_decision: 'unreviewed', importance: 'normal', labels: [], updated_at: '2026-08-20T00:00:00Z' }
  const { container } = render(<VPSOverviewFacts identity={identity} facts={[{ key: 'ipv4', label: 'IPv4', value: '192.0.2.1' }]} />)
  const list = container.querySelector('dl.as-wires')!
  expect(list).toBeInTheDocument()
  const row = screen.getByRole('button', { name: '复制IPv4' }).closest('div')!
  expect(Array.from(row.children).map((element) => element.tagName)).toEqual(['DT', 'DD', 'DD'])
  expect(row.querySelector('dd button')).toBeInTheDocument()
})
