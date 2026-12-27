import { useLocation } from 'react-router-dom'
import { MoreLink, Spine, SpineItem } from '../../ui'

import { Timestamp } from '../../components/atoms'
import { SOURCE_KIND_LABELS, TIMELINE_CHANNEL_LABELS, timelineChannel } from '../../components/timelineChannel'
import type { SubjectActivityItem, VPSOverviewSectionState } from '../../lib/types'
import { overviewActivityForeignNames, overviewSameAssetActionTitle } from '../../lib/vpsOverviewPresentation'
import { VPSOverviewFreshness } from './VPSOverviewFreshness'
import { overviewSourceReadKind } from './vpsOverviewFreshness'

const CHANNEL_TONES = { human: 'ok', system: 'maintenance', evidence: 'stale' } as const

type Props = {
  items: SubjectActivityItem[]
  activityHref: string
  section: VPSOverviewSectionState
  onRefresh: () => void
  retrying: boolean
  limit?: number
  heading?: string
  assetName?: string
  vpsId?: string
  platformDisabled?: boolean
}

export function VPSOverviewRecentActivity({
  items, activityHref, section, onRefresh, retrying, limit = 3, heading = '最近活动', assetName = '', vpsId = '', platformDisabled = false,
}: Props) {
  const location = useLocation()
  const visible = platformDisabled ? [] : items.slice(0, limit)
  const readKind = overviewSourceReadKind(section)
  const degraded = section.state === 'stale' || section.state === 'unavailable'

  return (
    <>
      <header className="hf-panel__head">
        <h2 id="vps-overview-recent-title">{heading}</h2>
        {platformDisabled ? null : <div className="hf-panel__action"><MoreLink to={activityHref} state={location.state}>查看全部</MoreLink></div>}
      </header>
      {platformDisabled ? <p className="as-empty">未启用</p> : (
        <>
          <VPSOverviewFreshness
            section={section}
            sourceLabel="最近活动"
            {...(degraded ? { onRetry: onRefresh } : {})}
            retrying={retrying}
            omitReadyTime
            retained={visible.length > 0 && (readKind === 'timeout' || readKind === 'unavailable')}
            timeLabel="活动源最新入库"
          />
          {visible.length === 0 ? (
            <p className="as-empty">{section.state === 'unavailable' ? '最近活动暂不可用，无法确认是否为空。' : '暂无最近活动'}</p>
          ) : (
            <Spine className="as-feed">
              {visible.map((item) => {
                const full = item.presentation.title
                const title = overviewSameAssetActionTitle(full, assetName, vpsId ? overviewActivityForeignNames(item.subjects, { vpsId, displayName: assetName }) : [])
                return (
                  <SpineItem
                    key={item.activity_id}
                    time={<Timestamp value={item.event_at} mode="relative" />}
                    tone={CHANNEL_TONES[timelineChannel(item)]}
                    solid={item.source_kind === 'monitoring_event'}
                    trail={<span>{TIMELINE_CHANNEL_LABELS[timelineChannel(item)]}{SOURCE_KIND_LABELS[item.source_kind] !== TIMELINE_CHANNEL_LABELS[timelineChannel(item)] ? ` · ${SOURCE_KIND_LABELS[item.source_kind]}` : ''}</span>}
                  >
                    <span {...(title !== full ? { title: full, 'aria-label': full } : {})}>{title}</span>
                  </SpineItem>
                )
              })}
            </Spine>
          )}
        </>
      )}
    </>
  )
}
