import { VPSLifecycleWorkspace } from './VPSLifecycleWorkspace'
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { useLocation, useNavigate } from 'react-router-dom'
import { Icon, Notice } from '../../ui'

import { Button } from '../../components/atoms'
import {
  listVPSDomains,
  listVPSMonitoringInstances,
  listVPSServices,
} from '../../lib/api'
import type {
  AssetDomainRecord,
  AssetServiceRecord,
  VPSMonitoringInstanceSummary,
} from '../../lib/types'
import { VPSDetailDialog } from './VPSDetailDialog'
import { DomainDossier } from './VPSDomainsSection'
import type { VPSManagementController, VPSManagementPanel } from './hooks/useVPSManagementController'
import { VPSMonitoringInstanceLinksSection } from './VPSMonitoringInstanceLinksSection'
import { ServiceDossier } from './VPSServicesSection'
import { describeManagementError } from './vpsManagementHelpers'

type RelationPanel = Extract<
  VPSManagementPanel,
  'monitoring-instance-evidence' | 'services-detail' | 'domains-detail'
>

type RelationData =
  | { panel: 'monitoring-instance-evidence'; vpsId: string; records: VPSMonitoringInstanceSummary[] }
  | { panel: 'services-detail'; vpsId: string; records: AssetServiceRecord[] }
  | {
      panel: 'domains-detail'
      vpsId: string
      records: AssetDomainRecord[]
      services: AssetServiceRecord[]
      servicesLoading?: boolean
      servicesError?: string | null
    }

type AuxiliaryServicesResult =
  | { status: 'ok'; services: AssetServiceRecord[] }
  | { status: 'error'; message: string }
type LoadState =
  | { status: 'idle' }
  | { status: 'loading'; panel: RelationPanel; vpsId: string }
  | { status: 'error'; panel: RelationPanel; vpsId: string; message: string }
  | { status: 'ready'; data: RelationData }

type Props = {
  vpsId: string
  management: VPSManagementController
  readOnly?: boolean
  writeBlocked?: boolean
  onCreateMonitoringInstance?: () => void
  onUpgradeMonitoringInstance?: (monitoringInstance: VPSMonitoringInstanceSummary) => void
  onOpenServiceCreate?: () => void
  onOpenDomainCreate?: () => void
}

const PANEL_COPY: Record<RelationPanel, { title: string; subject: string }> = {
  'monitoring-instance-evidence': { title: '监控实例', subject: '监控实例' },
  'services-detail': { title: '服务', subject: '服务' },
  'domains-detail': { title: '域名', subject: '域名' },
}

export function VPSOverviewRelationPanels({
  vpsId,
  management,
  readOnly = true,
  writeBlocked = false,
  onCreateMonitoringInstance,
  onUpgradeMonitoringInstance,
  onOpenServiceCreate,
  onOpenDomainCreate,
}: Props) {
  const navigate = useNavigate()
  const location = useLocation()
  const handleUpgrade = (mi: VPSMonitoringInstanceSummary) => {
    if (readOnly) return
    if (onUpgradeMonitoringInstance) {
      onUpgradeMonitoringInstance(mi)
    } else {
      navigate(`/monitoring/${encodeURIComponent(mi.monitoring_instance_id)}?onboarding=1&return_vps=${encodeURIComponent(vpsId)}`, {
        state: location.state,
      })
    }
  }
  const panel = relationPanel(management.panel)
  const [loadState, setLoadState] = useState<LoadState>({ status: 'idle' })
  const [loadRevision, setLoadRevision] = useState(0)
  const requestIdRef = useRef(0)
  const serviceRequestIdRef = useRef(0)

  const handleRetryServices = () => {
    if (panel !== 'domains-detail') return
    const currentVpsId = vpsId
    const currentRequestId = requestIdRef.current
    const serviceRequestId = ++serviceRequestIdRef.current

    setLoadState((prev) => {
      if (prev.status !== 'ready' || prev.data.panel !== 'domains-detail' || prev.data.vpsId !== currentVpsId) {
        return prev
      }
      return {
        status: 'ready',
        data: {
          ...prev.data,
          servicesLoading: true,
          servicesError: null,
        },
      }
    })

    void listVPSServices(currentVpsId)
      .then((services) => {
        if (requestIdRef.current !== currentRequestId || serviceRequestIdRef.current !== serviceRequestId) return
        setLoadState((prev) => {
          if (prev.status !== 'ready' || prev.data.panel !== 'domains-detail' || prev.data.vpsId !== currentVpsId) {
            return prev
          }
          return {
            status: 'ready',
            data: {
              ...prev.data,
              services,
              servicesLoading: false,
              servicesError: null,
            },
          }
        })
      })
      .catch((err: unknown) => {
        if (requestIdRef.current !== currentRequestId || serviceRequestIdRef.current !== serviceRequestId) return
        setLoadState((prev) => {
          if (prev.status !== 'ready' || prev.data.panel !== 'domains-detail' || prev.data.vpsId !== currentVpsId) {
            return prev
          }
          return {
            status: 'ready',
            data: {
              ...prev.data,
              services: [],
              servicesLoading: false,
              servicesError: describeManagementError(err, '加载关联服务失败'),
            },
          }
        })
      })
  }

  useEffect(() => {
    if (!panel) return
    const requestId = ++requestIdRef.current
    // 同一面板内的重读保留已有内容，避免每次写入后整列闪烁。
    // eslint-disable-next-line react-hooks/set-state-in-effect -- opening a relation panel invalidates its previous scoped request
    setLoadState((prev) => (prev.status === 'ready' && prev.data.panel === panel && prev.data.vpsId === vpsId ? prev : { status: 'loading', panel, vpsId }))
    if (panel !== 'domains-detail') {
      void loadPanel(panel, vpsId)
        .then((data) => {
          if (requestId !== requestIdRef.current) return
          setLoadState({ status: 'ready', data })
        })
        .catch((error: unknown) => {
          if (requestId !== requestIdRef.current) return
          setLoadState({
            status: 'error',
            panel,
            vpsId,
            message: describeManagementError(error, `加载${PANEL_COPY[panel].subject}失败`),
          })
        })

      return () => {
        requestIdRef.current += 1
      }
    }

    const serviceRequestId = ++serviceRequestIdRef.current
    const servicesTask: Promise<AuxiliaryServicesResult> = listVPSServices(vpsId)
      .then((services): AuxiliaryServicesResult => ({ status: 'ok', services }))
      .catch((err: unknown): AuxiliaryServicesResult => ({
        status: 'error',
        message: describeManagementError(err, '加载关联服务失败'),
      }))

    void loadPanel(panel, vpsId)
      .then(async (data) => {
        if (requestId !== requestIdRef.current) return
        if (data.panel !== 'domains-detail') {
          setLoadState({ status: 'ready', data })
          return
        }
        setLoadState({
          status: 'ready',
          data: {
            ...data,
            services: [],
            servicesLoading: true,
            servicesError: null,
          },
        })

        const result = await servicesTask
        if (requestId !== requestIdRef.current || serviceRequestId !== serviceRequestIdRef.current) return
        setLoadState((prev) => {
          if (prev.status !== 'ready' || prev.data.panel !== 'domains-detail' || prev.data.vpsId !== vpsId) {
            return prev
          }
          if (result.status === 'ok') {
            return {
              status: 'ready',
              data: {
                ...prev.data,
                services: result.services,
                servicesLoading: false,
                servicesError: null,
              },
            }
          }
          return {
            status: 'ready',
            data: {
              ...prev.data,
              services: [],
              servicesLoading: false,
              servicesError: result.message,
            },
          }
        })
      })
      .catch((error: unknown) => {
        if (requestId !== requestIdRef.current) return
        setLoadState({
          status: 'error',
          panel,
          vpsId,
          message: describeManagementError(error, `加载${PANEL_COPY[panel].subject}失败`),
        })
      })

    return () => {
      requestIdRef.current += 1
      serviceRequestIdRef.current += 1
    }
  }, [loadRevision, panel, vpsId])

  if (!panel) return null
  const copy = PANEL_COPY[panel]
  const stateIsCurrent = (
    (loadState.status === 'loading' || loadState.status === 'error')
      && loadState.panel === panel
      && loadState.vpsId === vpsId
  ) || (
    loadState.status === 'ready'
      && loadState.data.panel === panel
      && loadState.data.vpsId === vpsId
  )

  const ready = stateIsCurrent && loadState.status === 'ready' ? loadState.data : null
  const failed = stateIsCurrent && loadState.status === 'error' ? loadState.message : null
  const reload = () => setLoadRevision((current) => current + 1)
  const failure = failed ? (
    <Notice tone="critical" action={<Button size="sm" variant="ghost" onClick={reload}>重试加载{copy.subject}</Button>}>{failed}</Notice>
  ) : null

  let body: ReactNode
  if (panel === 'monitoring-instance-evidence') {
    body = ready?.panel === panel ? (
      <VPSMonitoringInstanceLinksSection
        vpsId={vpsId}
        monitoring={ready.records}
        readOnly={readOnly}
        writeBlocked={writeBlocked}
        onCreateMonitoringInstance={onCreateMonitoringInstance ?? (() => management.openPanel('monitoring-instance-create'))}
        onUpgradeMonitoringInstance={handleUpgrade}
      />
    ) : failed ? null : <p className="as-empty" role="status">正在加载{copy.subject}…</p>
  } else if (!ready) {
    body = failed ? null : <p className="as-empty" role="status">正在加载{copy.subject}…</p>
  } else if (panel === 'services-detail') {
    const records = ready.panel === panel ? ready.records : []
    body = (
      <VPSLifecycleWorkspace
        vpsId={vpsId}
        kind="service"
        archived={readOnly}
        onChanged={reload}
        toolbar={<Button size="sm" variant="secondary" onClick={onOpenServiceCreate ?? (() => management.openPanel('service'))}><Icon name="plus" size={14} />新增服务</Button>}
        objectIds={records.map((service) => service.service_id)}
        renderObject={(id, slots) => {
          const service = records.find((item) => item.service_id === id)
          return service ? <ServiceDossier key={id} service={service} readOnly={readOnly} onChanged={reload} slots={slots} /> : null
        }}
      />
    )
  } else {
    const data = ready?.panel === panel ? ready : null
    body = (
      <>
        {data?.servicesError ? <Notice tone="alert" action={<Button size="sm" variant="ghost" onClick={handleRetryServices}>重试加载服务</Button>}>{data.servicesError}</Notice> : null}
        <VPSLifecycleWorkspace
          vpsId={vpsId}
          kind="domain"
          archived={readOnly}
          onChanged={reload}
          toolbar={<Button size="sm" variant="secondary" onClick={onOpenDomainCreate ?? (() => management.openPanel('domain'))}><Icon name="plus" size={14} />新增域名</Button>}
          objectIds={data?.records.map((domain) => domain.domain_id) ?? []}
          renderObject={(id, slots) => {
            const domain = data?.records.find((item) => item.domain_id === id)
            return domain ? <DomainDossier key={id} domain={domain} services={data?.services ?? []} readOnly={readOnly} onChanged={reload} slots={slots} /> : null
          }}
        />
      </>
    )
  }

  return (
    <VPSDetailDialog open onClose={management.closePanel} title={copy.title} ariaLabel={copy.title} template="objects">
      {failure}
      {body}
    </VPSDetailDialog>
  )
}

function relationPanel(panel: VPSManagementPanel): RelationPanel | null {
  switch (panel) {
    case 'monitoring-instance-evidence':
    case 'services-detail':
    case 'domains-detail':
      return panel
    default:
      return null
  }
}

async function loadPanel(panel: RelationPanel, vpsId: string): Promise<RelationData> {
  switch (panel) {
    case 'monitoring-instance-evidence':
      return { panel, vpsId, records: await listVPSMonitoringInstances(vpsId, 'all') }
    case 'services-detail':
      return { panel, vpsId, records: await listVPSServices(vpsId) }
    case 'domains-detail':
      return { panel, vpsId, records: await listVPSDomains(vpsId), services: [] }
  }
}
