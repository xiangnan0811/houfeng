import { useState } from 'react'
import { Link, useLocation } from 'react-router-dom'

import { Badge, Button, Modal } from '../atoms'
import { formatDateTime } from '../../lib/format'
import type { IPQualitySummary } from '../../lib/types'
import { When } from './When'
import { riskLevelLabel, riskTone } from './ipQualityPresentation'
import { productRiskFacts } from './ipQualityProductPresentation'

export const IP_QUALITY_HISTORY_ANCHOR = 'ip-quality-history-title'

type Props = { history: IPQualitySummary[], currentReportId: string, ipVersion: 4 | 6 | null }

function historyLink(item: IPQualitySummary, fallback: 4 | 6 | null, reportId: string): string {
  const query = new URLSearchParams()
  const family = item.ip_version === 4 || item.ip_version === 6 ? item.ip_version : fallback
  if (family != null) query.set('ip_version', String(family))
  query.set('report_id', reportId)
  return `?${query.toString()}`
}

// 每份报告只说自己的事实；没有阳性时陈述采集过程，不下“安全”结论。
function reportFacts(item: IPQualitySummary) {
  const product = item.product_revision === 1 ? item.product_summary ?? null : null
  const risks = product ? productRiskFacts(product) : []
  const process = item.status === 'partial' ? '部分采集' : item.status === 'success' ? '采集成功' : null
  return { product, risks, process }
}
function factText(item: IPQualitySummary): string {
  const { product, risks, process } = reportFacts(item)
  if (!product) return `旧版评级 · ${riskLevelLabel(item.risk_level)}`
  return [risks.length ? risks.join('、') : process, `服务 ${product.service_available_count} 可用`].filter(Boolean).join(' · ')
}
function shortDate(value: string): string {
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? '—' : `${String(date.getMonth() + 1).padStart(2, '0')}-${String(date.getDate()).padStart(2, '0')}`
}

function Column({ item }: { item: IPQualitySummary }) {
  const { product } = reportFacts(item)
  const blocks = product
    ? [
        ...Array.from({ length: product.service_unknown_count }, () => 'void'),
        ...Array.from({ length: product.service_restricted_count }, () => 'bad'),
        ...Array.from({ length: product.service_partial_count }, () => 'part'),
        ...Array.from({ length: product.service_available_count }, () => 'good'),
      ]
    : Array.from({ length: 7 }, () => 'legacy')
  return <span className="q-track__blocks" aria-hidden="true">{blocks.map((state, index) => <i key={index} className={`is-${state}`} />)}</span>
}

export function QualityHistory({ history, currentReportId, ipVersion }: Props) {
  const location = useLocation()
  const [sheet, setSheet] = useState(false)
  const [hover, setHover] = useState<IPQualitySummary | null>(null)
  const isCurrent = (item: IPQualitySummary) => Boolean(item.report_id) && item.report_id === currentReportId
  const ordered = [...history].reverse()
  const shown = hover ?? history.find(isCurrent) ?? null

  return (
    <section className="q-history" aria-labelledby={IP_QUALITY_HISTORY_ANCHOR}>
      <header className="q-history__head">
        <h2 id={IP_QUALITY_HISTORY_ANCHOR} tabIndex={-1}>历史报告</h2>
        {shown ? <p className="q-history__read"><When value={shown.observed_at} /><span>{factText(shown)}</span></p> : null}
        <Button size="sm" variant="ghost" onClick={() => setSheet(true)}>全部 {history.length} 份</Button>
      </header>
      <ol className="q-track" onMouseLeave={() => setHover(null)}>
        {ordered.map((item, index) => {
          const current = isCurrent(item)
          const risky = reportFacts(item).risks.length > 0
          const body = (
            <>
              <span className={`q-track__alert${risky ? ' is-on' : ''}`} aria-hidden="true" />
              <Column item={item} />
              <span className="q-track__date">{index > 0 && shortDate(ordered[index - 1]!.observed_at) === shortDate(item.observed_at) ? formatDateTime(item.observed_at).slice(-5) : shortDate(item.observed_at)}</span>
            </>
          )
          const label = `${formatDateTime(item.observed_at)}，${factText(item)}`
          const show = () => setHover(item)
          return (
            <li key={item.report_id || `${item.observed_at}-${index}`} aria-current={current ? 'page' : undefined} onMouseEnter={show}>
              {current || !item.report_id
                ? <span className="q-track__item" role="img" aria-label={`${label}${current ? '，当前查看' : ''}`}>{body}</span>
                : <Link className="q-track__item" to={historyLink(item, ipVersion, item.report_id)} state={location.state} aria-label={`查看 ${label}`} onFocus={show} onBlur={() => setHover(null)}>{body}</Link>}
            </li>
          )
        })}
      </ol>
      <Modal open={sheet} onClose={() => setSheet(false)} title={`历史报告 · ${history.length} 份`} titleHeading="h2" contentClassName="hf-sheet">
        <ol className="q-reports">
          {history.map((item, index) => {
            const { product, risks, process } = reportFacts(item)
            const current = isCurrent(item)
            const body = (
              <>
                <span className="q-reports__when"><When value={item.observed_at} /><span className="mono">{item.ip_address}</span></span>
                <span className="q-reports__facts">
                  {product ? (
                    <>
                      {risks.map((fact) => <Badge key={fact} variant="info" tone="alert">{fact}</Badge>)}
                      {risks.length === 0 && process ? <span>{process}</span> : null}
                      <span>服务 {product.service_available_count} 可用</span>
                    </>
                  ) : <Badge variant="info" tone={riskTone(item.risk_level)}>旧版评级 · {riskLevelLabel(item.risk_level)}</Badge>}
                </span>
                <span className="q-reports__go">{current ? '当前' : item.report_id ? '查看' : ''}</span>
              </>
            )
            return (
              <li key={item.report_id || `${item.observed_at}-${index}`} aria-current={current ? 'page' : undefined}>
                {current || !item.report_id
                  ? <div className="q-reports__row">{body}</div>
                  : <Link className="q-reports__row" to={historyLink(item, ipVersion, item.report_id)} state={location.state} onClick={() => setSheet(false)}>{body}</Link>}
              </li>
            )
          })}
        </ol>
      </Modal>
    </section>
  )
}
