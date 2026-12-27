import { visualAttrs } from '../../ui/visualAttrs'
import { useMemo } from 'react'
import { cx, Icon, Readout, toneStyle } from '../../ui'

import type { AssetDomainRecord, SubscriptionRecord, VPSAssetDetail, VPSOverview, VPSTimeline } from '../../lib/types'
import { buildLifeline, DAY, daysUntil, dueTone, nextDue, NOW_AT, type LifeMark } from './lifelineModel'
import { When } from './VPSWhen'

type Props = {
  overview: VPSOverview
  detail: VPSAssetDetail | null | undefined
  timeline: VPSTimeline | null | undefined
  bills: SubscriptionRecord[]
  billsLoading?: boolean
  domains: AssetDomainRecord[]
  onOpen?: ((panel: NonNullable<LifeMark['panel']>) => void) | undefined
}

/** 这台机器从录入/起租到下一个期限的一条线。 */
export function VPSLifeline({ overview, detail, timeline, bills, billsLoading = false, domains, onOpen }: Props) {
  const bill = bills[0]
  const line = useMemo(() => (detail ? buildLifeline(overview, detail, timeline, bills, domains) : null), [bills, detail, domains, overview, timeline])
  const due = nextDue(bill, overview.identity.renewal_decision === 'cancel')
  const days = due ? daysUntil(due.date, overview.generated_at) : null
  const readyLeft = Boolean(line) && (!billsLoading || bills.length > 0)
  const age = readyLeft && line ? Math.max(0, Math.floor((Date.parse(overview.generated_at) - Date.parse(line.start)) / DAY)) : null
  const isLease = line?.startKind === 'lease'
  return (
    <section id="vps-section-life" className="hf-panel is-flush as-life" aria-labelledby="vps-section-life-title">
      <h2 id="vps-section-life-title" className="visually-hidden">生命线</h2>
      <div className="as-life__end">
        <span>{readyLeft ? (isLease ? '在役' : '已录入') : '记录'}</span>
        <Readout size="l" value={age ?? '—'} unit="天" />
        <span>
          {readyLeft && line ? (
            isLease
              ? <><When value={line.start} time={false} /> 起租</>
              : <span title="尚未登记订阅起租日，按录入时间计"><When value={line.start} time={false} /> 录入</span>
          ) : null}
        </span>
      </div>
      {line ? (
        <div className="as-life__axis">
          <i className="as-life__track" {...visualAttrs({ left: line.lead ? '9%' : 0, right: `${100 - NOW_AT}%` })} />
          {line.pastStart < NOW_AT ? <i className="as-life__past" {...visualAttrs({ left: `${line.pastStart}%`, right: `${100 - NOW_AT}%` })} /> : null}
          {line.lead ? <i className="as-life__lead" title={`${line.start} 起租，录入前没有历史`} /> : null}
          <i className="as-life__future" {...visualAttrs({ left: `${NOW_AT}%` })} />
          {line.ticks.map((tick) => <span key={tick.at} className="as-life__tick" {...visualAttrs({ left: `${tick.at}%` })}>{tick.label}</span>)}
          <span className="as-life__now" {...visualAttrs({ left: `${NOW_AT}%` })}><em>今天</em></span>
          <ol>
            {line.marks.map((mark) => <Mark key={mark.key} mark={mark} onOpen={onOpen} />)}
          </ol>
        </div>
      ) : <div className="as-life__axis as-empty" role={detail === null ? 'alert' : 'status'}>{detail === null ? '历史暂不可用' : null}</div>}
      <div className="as-life__end">
        <span>{due && days !== null ? (days < 0 ? '已逾期' : `距${due.word}`) : '下一个期限'}</span>
        {due && days !== null ? <Readout size="l" tone={dueTone(days)} value={Math.abs(days)} unit="天" /> : <Readout size="l" value="—" />}
        <span>{due ? <When value={due.date} /> : '未登记'}</span>
      </div>
    </section>
  )
}

function Mark({ mark, onOpen }: { mark: LifeMark; onOpen?: Props['onOpen'] }) {
  const { panel } = mark
  const text = mark.entries.map((entry) => `${entry.time.slice(0, 10)} ${entry.title}${entry.detail ? `，${entry.detail}` : ''}`).join('；')
  const body = (
    <>
      <i />
      {mark.lane >= 0 ? <span><Icon name={mark.icon} size={12} />{mark.title}</span> : null}
      <span className="as-mark__tip" aria-hidden="true">
        {mark.entries.map((entry, index) => <span key={index}><b><When value={entry.time} time={false} /></b><span>{entry.title}{entry.detail ? <small>{entry.detail}</small> : null}</span></span>)}
      </span>
    </>
  )
  return (
    <li className={cx('as-mark', mark.at > 72 && 'is-late', mark.beyond && 'is-beyond')} {...visualAttrs({ left: `${mark.at}%`, '--lane': Math.max(0, mark.lane), ...(mark.tone ? toneStyle(mark.tone) : {}) } as React.CSSProperties)}>
      {panel && onOpen ? <button type="button" aria-label={text} onClick={() => onOpen(panel)}>{body}</button> : <div role="img" tabIndex={0} aria-label={text}>{body}</div>}
    </li>
  )
}
