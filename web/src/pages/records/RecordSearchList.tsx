import { Fragment } from 'react'
import { Link } from 'react-router-dom'
import { cx, Facts, Icon, State } from '../../ui'

import { Button } from '../../components/atoms'
import { isInteractiveRowTarget } from '../../components/atoms/rowInteraction'
import type { RecordDetail } from '../../lib/types'
import { impactLevelLabel } from './workspace/recordPresentation'
import { useDisplayClock } from './hooks/useDisplayClock'
import { RECORD_LIFECYCLE_LABELS, RECORD_SUBJECT_KIND_LABELS, RECORD_TYPE_LABELS } from './recordLabels'
import { BUSINESS_STATUS_LABELS } from './recordWorkspaceModel'
import {
  BodyPreview, DayHead, Moment, ProgressMark,
} from './RecordSearchParts'
import { clockOf, fullTime, groupByDay, mark, RECORD_TYPE_ICONS, spanOf, subjectHref, subjectIcon, walkRows } from './recordSearchPresentation'

const primaryOf = (record: RecordDetail) => record.current.subjects.find((item) => item.primary) ?? record.current.subjects[0]
const closed = (record: RecordDetail) => record.current.status_group === 'completed' || record.current.status_group === 'cancelled'

function FollowUp({ record }: { record: RecordDetail }) {
  const now = useDisplayClock()
  const at = record.current.follow_up_at
  if (!at) return null
  const left = Date.parse(at) - now
  const late = left < 0 && !closed(record)
  return <span className={cx('rs-follow', late && 'is-late')} title={`跟进时间 ${fullTime(at)}`}><Icon name="clock" size={12} />{left < 0 ? `逾期 ${spanOf(left)}` : `${spanOf(left)}后跟进`}</span>
}

export function RecordSearchList({ rows, selectedId, q, onSelect }: {
  rows: readonly RecordDetail[]
  selectedId: string | undefined
  q: string | undefined
  onSelect: (record: RecordDetail) => void
}) {
  return (
    <div className="rs-list rs-search-list" onKeyDown={walkRows}>
      {groupByDay(rows, (row) => row.updated_at).map((day) => (
        <section key={day.key}>
          <DayHead label={day.label} />
          <ol>
            {day.rows.map((record) => {
              const { current } = record
              const primary = primaryOf(record)
              const active = record.record_id === selectedId
              return (
                <Fragment key={record.record_id}>
                {/* a11y-allow-nonsemantic-click: primary-link-row-enhancement */}
                <li className={cx('rs-row', active && 'is-active')} aria-current={active || undefined}
                  onClick={(event) => { if (!isInteractiveRowTarget(event.target)) onSelect(record) }}>
                  <time dateTime={record.updated_at} title={`更新于 ${fullTime(record.updated_at)}`}>{clockOf(record.updated_at)}</time>
                  <ProgressMark group={current.status_group} />
                  <div className="rs-row__name">
                    <Link data-row-link to={`/records/${record.record_id}`} onFocus={() => onSelect(record)}>{mark(current.title, q)}</Link>
                    <span><Icon name={RECORD_TYPE_ICONS[current.record_type]} size={13} />{RECORD_TYPE_LABELS[current.record_type]}{primary ? <em>{primary.identity.display_name || primary.source_id}</em> : null}</span>
                  </div>
                  <div className="rs-row__side">
                    <span>{record.lifecycle !== 'active' ? RECORD_LIFECYCLE_LABELS[record.lifecycle] : current.business_status ? BUSINESS_STATUS_LABELS[current.business_status] : null}</span>
                    <FollowUp record={record} />
                  </div>
                </li>
                </Fragment>
              )
            })}
          </ol>
        </section>
      ))}
    </div>
  )
}

export function RecordPeek({ record, q, onExport, onTag }: {
  record: RecordDetail
  q: string | undefined
  onExport: (() => void) | null
  onTag: (tag: string) => void
}) {
  const { current, capabilities } = record
  const href = `/records/${record.record_id}`
  const evidence = current.evidence_snapshot_ids?.length ?? 0
  return (
    <article key={record.record_id} className="rs-peek" aria-label={`预览 ${current.title}`}>
      <header>
        <div className="rs-peek__bar">
          <span className="rs-kind"><Icon name={RECORD_TYPE_ICONS[current.record_type]} size={15} />{RECORD_TYPE_LABELS[current.record_type]}</span>
          {current.business_status ? <span className="rs-kind"><ProgressMark group={current.status_group} size={15} />{BUSINESS_STATUS_LABELS[current.business_status]}</span> : null}
          {record.lifecycle !== 'active' ? <State tone="idle">{RECORD_LIFECYCLE_LABELS[record.lifecycle]}</State> : null}
          <span className="hf-spring" />
          {onExport ? <Button variant="ghost" size="sm" onClick={onExport}><Icon name="download" size={14} />导出</Button> : null}
          {capabilities.update ? <Link className="btn sm ghost" to={`${href}/edit`}><Icon name="edit" size={14} />编辑</Link> : null}
          <Link className="btn sm secondary" to={href}>打开<Icon name="arrowRight" size={13} /></Link>
        </div>
        <h2>{current.title}</h2>
        <ul className="rs-subjects" aria-label="关联对象">
          {current.subjects.map((subject) => (
            <li key={`${subject.kind}:${subject.source_id}:${subject.role}`} className={subject.primary ? 'is-primary' : undefined}>
              <Link to={subjectHref(subject.kind, subject.source_id)} title={`${RECORD_SUBJECT_KIND_LABELS[subject.kind]}${subject.primary ? ' · 主对象' : ''}`}><Icon name={subjectIcon(subject.kind)} size={13} />{subject.identity.display_name || subject.source_id}</Link>
            </li>
          ))}
        </ul>
      </header>
      <BodyPreview markdown={current.body_markdown} q={q} />
      <footer>
        <Facts columns={3} items={[
          { label: '发生', value: current.occurred_at ? <Moment value={current.occurred_at} /> : '—' },
          { label: '跟进', value: current.follow_up_at ? <Moment value={current.follow_up_at} /> : '—' },
          current.completed_at ? { label: '完成', value: <Moment value={current.completed_at} /> } : { label: '影响', value: impactLevelLabel(current.impact_level) || '—' },
        ]} />
        <div className="rs-peek__tail">
          {current.tags.map((tag) => <button key={tag} type="button" className="rs-tag" title={`筛选标签 ${tag}`} onClick={() => onTag(tag)}>#{mark(tag, q)}</button>)}
          <span className="hf-spring" />
          {evidence ? <span><Icon name="chart" size={13} />{evidence} 份证据</span> : null}
          {current.attachment_ids.length ? <span><Icon name="link" size={13} />{current.attachment_ids.length} 个附件</span> : null}
          <span><Icon name="history" size={13} />第 {current.revision_no} 版</span>
        </div>
      </footer>
    </article>
  )
}
