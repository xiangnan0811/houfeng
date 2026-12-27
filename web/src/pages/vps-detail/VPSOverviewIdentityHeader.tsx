import type { ReactNode, Ref } from 'react'
import { Link } from 'react-router-dom'
import { Icon, PageHead, State } from '../../ui'

import { Badge, Button } from '../../components/atoms'
import { READ_ONLY_PREVIEW } from '../../lib/readOnlyPreview'
import type { VPSOverviewIdentity } from '../../lib/types'
import { overviewLifecycleLabel, overviewLocationLabel } from '../../lib/vpsOverviewPresentation'

type Props = {
  identity: VPSOverviewIdentity
  onManage?: () => void
  newRecordHref?: string
  newRecordState?: unknown
  managementTriggerRef?: Ref<HTMLButtonElement>
  menuOpen?: boolean
  menuId?: string
  menu?: ReactNode
}

export function VPSOverviewIdentityHeader({
  identity, onManage, newRecordHref, newRecordState, managementTriggerRef, menuOpen = false, menuId, menu,
}: Props) {
  const place = overviewLocationLabel([identity.country, identity.region, identity.city])
  const facts = [identity.provider_name.trim(), identity.city.trim() || place, (identity.usage_tags ?? []).join('、')].filter((item) => item && item !== '—')

  return (
    <PageHead
      title={identity.display_name || identity.vps_id}
      meta={(
        <>
          <span role="group" aria-label="VPS 当前状态"><State tone={identity.lifecycle_status === 'active' ? 'ok' : 'idle'}>{overviewLifecycleLabel(identity.lifecycle_status)}</State></span>
          {READ_ONLY_PREVIEW ? <Badge variant="info">只读预览</Badge> : null}
          {facts.map((fact) => <span key={fact} className="hf-clip" title={fact === identity.city ? place : fact}>{fact}</span>)}
        </>
      )}
      actions={newRecordHref || onManage ? (
        <div className="as-actions" role="group" aria-label="VPS 首层动作">
          {newRecordHref ? <Link className="btn secondary" to={newRecordHref} state={newRecordState}><Icon name="edit" size={15} />新建记录</Link> : null}
          {onManage ? (
            <Button
              ref={managementTriggerRef}
              variant="primary"
              aria-haspopup="menu"
              aria-expanded={menuOpen}
              {...(menuId ? { 'aria-controls': menuId } : {})}
              onClick={onManage}
            >
              管理<Icon name="down" size={12} />
            </Button>
          ) : null}
          {menu}
        </div>
      ) : null}
    />
  )
}
