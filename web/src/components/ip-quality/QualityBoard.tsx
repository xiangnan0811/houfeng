import { visualAttrs } from '../../ui/visualAttrs'
import { Icon, Panel, State } from '../../ui'

import type { IPQualityProductView, IPQualityProviderResult, IPQualitySummary, VPSIPQualityReport } from '../../lib/types'
import { probeErrorLabel, providerSucceeded, riskLevelLabel, serviceRuleMark } from './ipQualityPresentation'
import {
  FLAG_COLUMNS,
  agreedCountry,
  agreedValue,
  blacklistCategoryLabel,
  enrichmentGap,
  flagCellState,
  locationRows,
  providerFailureText,
  providerMethodLabel,
  riskFlagLabel,
  scoreDisplay,
  scoreLevel,
  scoreScopeLabel,
  usageTypeLabel,
  vendorGroups,
} from './ipQualityProductPresentation'
import type { Cell, Group, GroupId, PaneId } from './qualityModel'

type OpenEvidence = (pane: PaneId, id?: string) => void
type Facts = { report: VPSIPQualityReport, summary: IPQualitySummary, product: IPQualityProductView | null }

const FLAG_TEXT = { yes: '是', no: '否', unsupported: '来源不支持', unknown: '未知', error: '来源错误' } as const

function scoresOf(row: IPQualityProviderResult) {
  const typed = (row.details?.scores ?? []).map((score) => {
    const display = scoreDisplay(score)
    const level = scoreLevel(score.source_label)
    return {
      key: `${score.id}:${score.scope}`,
      text: display.text,
      fraction: display.fraction,
      level: level?.label ?? null,
      tone: level?.tone ?? 'neutral',
      title: [`${score.label || score.id} · ${scoreScopeLabel(score.scope)}`, score.raw_value.trim(), score.direction === 'higher_trust' ? '数值越高越可信' : ''].filter(Boolean).join('，'),
    }
  })
  const legacy = (row.risk_score ?? '').trim()
  return typed.length > 0 || row.details || !legacy ? typed : [{ key: 'legacy', text: legacy, fraction: null, level: null, tone: 'neutral', title: '旧版评分，来源未给出量程' }]
}

// 一行一个来源：它给的分数落在自己的量程上，右侧是它对因子和位置的判断。不合成总分。
export function SourceBoard({ report, summary, product, onOpen }: Facts & { onOpen: OpenEvidence }) {
  const rows = product ? product.providers : report.provider_results
  const groups = vendorGroups(rows)
  const places = locationRows(rows)
  const split = agreedCountry(places).discrepant || agreedValue(places.map((row) => row.region)).discrepant || agreedValue(places.map((row) => row.city)).discrepant
  const facts = product?.summary ?? null
  const hits = facts ? [...facts.risk_flags.map(riskFlagLabel), ...facts.high_risk_sources.map((name) => `${name} 高风险`)] : []
  const legacy = (summary.risk_level ?? '').trim()
  return (
    <Panel
      flush title="来源判断" count={groups.length || undefined} className="q-sources"
      meta={(
        <span role="group" aria-label="风险命中">
          {hits.length > 0 ? <State tone="alert" mark="icon">{hits.join('、')}</State> : !facts && legacy ? `旧版评级 · ${riskLevelLabel(legacy)}` : null}
        </span>
      )}
      action={<ul className="q-key" aria-hidden="true"><li><i className="q-dot is-yes" />命中</li><li><i className="q-dot is-no" />否</li><li><i className="q-dot is-unknown" />未知</li><li><i className="q-dot is-unsupported" />不支持</li></ul>}
    >
      {groups.length === 0 ? <p className="q-empty">暂无来源结果。</p> : (
        <div className="q-scroll" role="region" aria-label="来源判断" tabIndex={0}>
          <table className="q-board">
            <thead>
              <tr>
                <th scope="col">来源</th>
                <th scope="col" className="q-board__scale"><span className="visually-hidden">风险评分</span><span className="q-axis" aria-hidden="true"><i>0</i><i>各来源自身量程</i><i>100%</i></span></th>
                <th scope="col">评分</th><th scope="col">用途</th>
                {FLAG_COLUMNS.map((column) => <th key={column.key} scope="col" className="q-board__flag">{column.label}</th>)}
                <th scope="col">定位</th>
              </tr>
            </thead>
            <tbody>
              {groups.map(({ provider, primary, others, enhancementFailed }) => {
                const scores = scoresOf(primary)
                const place = places.find((row) => row.provider === provider)
                const method = providerMethodLabel(primary)
                return (
                  <tr key={provider}>
                    <th scope="row">
                      <button type="button" onClick={() => onOpen('risk', provider)} aria-label={`${provider} 评分与因子`}>{provider}</button>
                      <small className={enhancementFailed ? 'is-part' : undefined}>{enhancementFailed ? '增强查询失败' : [method, others.length > 0 ? `另 ${others.length} 样本` : null].filter(Boolean).join('，')}</small>
                    </th>
                    {providerSucceeded(primary) ? (
                      <>
                        <td className="q-board__scale">
                          <span className="q-rule" aria-hidden="true">
                            {scores.map((score) => score.fraction == null ? null : (
                              <i key={score.key} className={`tone--${score.tone}`} {...visualAttrs({ left: `${score.fraction * 100}%` })} title={score.title} />
                            ))}
                          </span>
                        </td>
                        <td className="q-board__score">{scores.length > 0 ? scores.map((score) => <span key={score.key} title={score.title}><b>{score.text}</b>{score.level ? <em className={`tone--${score.tone}`}>{score.level}</em> : null}</span>) : <span className="q-gap">未评分</span>}</td>
                        <td>{usageTypeLabel(primary.usage_type) ?? <span className="q-gap">—</span>}</td>
                        {FLAG_COLUMNS.map((column) => {
                          const state = flagCellState(primary, column)
                          return <td key={column.key} className="q-board__flag"><i className={`q-dot is-${state}${column.negative ? '' : ' is-neutral'}`} title={`${column.label}：${FLAG_TEXT[state]}`} /><span className="visually-hidden">{column.label} {FLAG_TEXT[state]}</span></td>
                        })}
                        <td className="q-board__place">
                          {place && (place.country || place.city)
                            ? <button type="button" className={split ? 'is-part' : undefined} onClick={() => onOpen('location', place.key)} aria-label={`${provider} 定位 ${place.country} ${place.city}`}><b>{place.country}</b>{place.city}</button>
                            : <span className="q-gap">未知</span>}
                        </td>
                      </>
                    ) : (
                      <td colSpan={4 + FLAG_COLUMNS.length} className="is-part">{providerFailureText(primary)}{primary.error_code ? <small>{probeErrorLabel(primary.error_code) ?? primary.error_code}</small> : null}</td>
                    )}
                  </tr>
                )
              })}
            </tbody>
          </table>
        </div>
      )}
    </Panel>
  )
}

function Tile({ cell, group, onOpen, children }: { cell: Cell, group: GroupId, onOpen: OpenEvidence, children: React.ReactNode }) {
  return <li><button type="button" className={`is-${cell.state}`} aria-label={`${cell.label}：${cell.text}`} title={cell.text} onClick={() => onOpen(group, cell.id)}>{children}</button></li>
}
function More({ pane, label, onOpen }: { pane: PaneId, label: string, onOpen: OpenEvidence }) {
  return <button type="button" className="hf-more q-more" aria-label={`${label}证据`} onClick={() => onOpen(pane)}>证据<Icon name="arrowRight" size={13} /></button>
}

export function ResultBoards({ report, product, groups, onOpen }: Facts & { groups: Group[], onOpen: OpenEvidence }) {
  const of = (id: GroupId) => groups.find((group) => group.id === id)!
  const service = of('service')
  const mail = of('mail')
  const lists = of('blacklist')
  const mark = serviceRuleMark(report)
  const counts = product?.summary
  const unknown = counts ? counts.service_unknown_count : service.cells.filter((cell) => cell.state === 'void').length
  return (
    <div className="q-results">
      <Panel title="服务解锁" className="ipq-services" meta={service.cells.length > 0 ? <span aria-label="服务状态统计" title={mark?.title}>{service.figure}/{service.total} 可用{unknown > 0 ? `，${unknown} 未知` : ''}{mark ? `，${mark.label}` : ''}</span> : null} action={service.cells.length > 0 ? <More pane="service" label="服务解锁" onOpen={onOpen} /> : null}>
        {service.cells.length > 0 ? (
          <ul className="q-tiles">
            {service.cells.map((cell) => {
              const [verdict, region] = cell.text.split(' · ')
              return <Tile key={cell.id} cell={cell} group="service" onOpen={onOpen}><b className={cell.state === 'good' && region ? 'mono' : undefined}>{cell.state === 'good' && region ? region : verdict}{cell.state !== 'good' && region ? <small className="mono">{region}</small> : null}</b><span>{cell.label}</span></Tile>
            })}
          </ul>
        ) : <p className="q-empty">本次未检测服务。</p>}
      </Panel>
      <Panel title="邮件连通性" meta={mail.cells.length > 0 ? `可连接 ${mail.figure}/${mail.total}，延迟 ms` : null} action={mail.cells.length > 0 ? <More pane="mail" label="邮件连通性" onOpen={onOpen} /> : null}>
        {mail.cells.length > 0 ? (
          <ul className="q-mail">{mail.cells.map((cell, index) => {
            const row = product?.mail[index]
            return <Tile key={cell.id} cell={cell} group="mail" onOpen={onOpen}><span>{cell.label}</span><b>{cell.state === 'good' && row?.latency_ms != null ? row.latency_ms : cell.state === 'void' ? '—' : cell.text}</b></Tile>
          })}</ul>
        ) : <p className="q-empty">{product ? '本报告未检测邮件连通性。' : '旧版报告无此项。'}</p>}
      </Panel>
      <Panel title="黑名单" meta={lists.cells.length > 0 ? `命中 ${lists.figure} / 已查 ${lists.total}` : null}>
        {lists.cells.length > 0 ? (
          <ul className="q-lists">{lists.cells.map((cell, index) => <Tile key={cell.id} cell={cell} group="blacklist" onOpen={onOpen}><span>{cell.label}<small>{blacklistCategoryLabel(product?.blacklists[index]?.category ?? '')}</small></span><b>{cell.text}</b></Tile>)}</ul>
        ) : <p className="q-empty">{enrichmentGap(product)}</p>}
      </Panel>
    </div>
  )
}
