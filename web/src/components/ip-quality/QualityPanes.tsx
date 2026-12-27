import type {OwnerFacts,Evidence} from './ownerFacts'
import { visualAttrs } from '../../ui/visualAttrs'
import { Fragment, useState, type ReactNode } from 'react'

import { Badge, Button, ScrollRegion } from '../atoms'
import type { IPQualityProductView, IPQualityProviderResult, IPQualityScore, IPQualityServiceUnlock, IPQualitySummary, VPSIPQualityReport } from '../../lib/types'
import {
  effectiveUnlockStatus,
  observedServiceRegion,
  probeDiagnosticText,
  probeErrorLabel,
  providerSucceeded,
  riskLevelLabel,
  riskTone,
  serviceCheckStatusText,
  serviceChecks,
  serviceEndpointDiagnostics,
  serviceEvidenceKind,
  serviceRuleMark,
  serviceScriptRule,
  serviceTileDetail,
} from './ipQualityPresentation'
import {
  FLAG_COLUMNS,
  agreedCountry,
  agreedValue,
  blacklistCategoryLabel,
  enrichmentGap,
  fieldCellState,
  flagCellState,
  groupDigits,
  locationRows,
  mailErrorLabel,
  providerFailureText,
  providerMethodLabel,
  riskFlagLabel,
  safeReferenceURL,
  scoreDisplay,
  scoreLevel,
  scoreScopeLabel,
  usageTypeLabel,
  vendorGroups,
  type AgreedValue,
  type FieldCellState,
  type FlagCellState,
  type FlagColumn,
  type LocationRow,
} from './ipQualityProductPresentation'
import { When } from './When'
import { serviceKey, type Cell, type CellState, type Group, type PaneId } from './qualityModel'

type Facts = { report: VPSIPQualityReport, summary: IPQualitySummary, product: IPQualityProductView | null }
type PickProps = { group: Group, picked: string | null, onPick: (id: string) => void }

const STATE_TEXT: Record<FlagCellState, { glyph: string, label: string }> = {
  yes: { glyph: '是', label: '是' },
  no: { glyph: '否', label: '否' },
  unsupported: { glyph: '—', label: '来源不支持' },
  unknown: { glyph: '?', label: '未知' },
  error: { glyph: '!', label: '来源错误' },
}

function Mark({ state }: { state: CellState }) {
  return <i className={`q-mark is-${state}`} aria-hidden="true" />
}
function Source({ row }: { row: { provider: string, method: string | null } }) {
  return <span className="q-source"><b>{row.provider}</b>{row.method ? <small>{row.method}</small> : null}</span>
}
function Line({ label, children }: { label: string, children: ReactNode }) {
  return <div className="q-line"><dt>{label}</dt><dd>{children}</dd></div>
}
function Gap({ children = '—' }: { children?: ReactNode }) {
  return <span className="q-gap">{children}</span>
}

// 左列表、右证据：方向键移动即切换，不逐行展开。
function PickList({ group, picked, onPick, label, columns, detail }: PickProps & {
  label: string
  columns: (cell: Cell, index: number) => ReactNode
  detail: ReactNode
}) {
  return (
    <div className="q-split">
      <ul
        className={`q-list q-list--${group.id}`}
        aria-label={label}
        onKeyDown={(event) => {
          if (event.key !== 'ArrowDown' && event.key !== 'ArrowUp') return
          const buttons = [...event.currentTarget.querySelectorAll<HTMLButtonElement>('button')]
          const next = buttons[buttons.indexOf(document.activeElement as HTMLButtonElement) + (event.key === 'ArrowDown' ? 1 : -1)]
          if (!next) return
          event.preventDefault()
          next.focus()
          next.click()
        }}
      >
        {group.cells.map((cell, index) => (
          <li key={`${cell.id}:${index}`}>
            <button type="button" className="q-list__row" aria-pressed={cell.id === picked} onClick={() => onPick(cell.id)}>
              <Mark state={cell.state} />
              {columns(cell, index)}
            </button>
          </li>
        ))}
      </ul>
      <aside className="q-proof" aria-live="polite">{detail}</aside>
    </div>
  )
}

function Meter({ value, max }: { value: number | null | undefined, max: number }) {
  return (
    <span className="q-meter">
      <span aria-hidden="true"><i {...visualAttrs({ width: value != null && max > 0 ? `${Math.max(2, (value / max) * 100)}%` : 0 })} /></span>
      <span className="mono">{value != null ? `${value} ms` : '—'}</span>
    </span>
  )
}

function ProofHead({ cell }: { cell: Cell }) {
  return <header className="q-proof__head"><h3>{cell.label}</h3><p className={`is-${cell.state}`}>{cell.text}</p></header>
}

type Step = { key: string, title: string, meta: string | null, state: CellState, text: string | null, rule: string | null }
function serviceSteps(unlock: IPQualityServiceUnlock): Step[] {
  const tone = (outcome: string | null): CellState => (outcome === 'available' ? 'good' : outcome === 'restricted' ? 'bad' : 'void')
  const checks = serviceChecks(unlock)
  if (checks.length > 0) {
    return checks.map((check) => ({
      key: check.id, title: check.label || check.id, state: tone(check.status), rule: check.rule || null,
      text: [serviceCheckStatusText(check.status), check.region].filter(Boolean).join(' · '),
      meta: probeDiagnosticText(check.status === 'available' ? undefined : check.error_code, check.http_status),
    }))
  }
  return serviceEndpointDiagnostics(unlock).map((endpoint, index) => ({
    key: `${endpoint.endpoint}:${index}`, title: endpoint.endpoint, state: tone(endpoint.outcome), rule: endpoint.matchedRule,
    text: endpoint.outcome ? serviceCheckStatusText(endpoint.outcome) : null,
    meta: probeDiagnosticText(endpoint.errorCode ?? undefined, endpoint.httpStatus),
  }))
}

function ServiceProof({ unlock, cell, ipVersion }: { unlock: IPQualityServiceUnlock, cell: Cell, ipVersion: 4 | 6 | null }) {
  const unknown = effectiveUnlockStatus(unlock) === 'unknown'
  const scope = serviceTileDetail(unlock)
  const rule = serviceScriptRule(unlock)
  const observed = unknown ? observedServiceRegion(unlock, ipVersion) : null
  const steps = serviceSteps(unlock)
  return (
    <>
      <ProofHead cell={cell} />
      <dl>
        {scope ? <Line label={unknown ? '原因' : '检测范围'}>{scope}</Line> : null}
        {observed ? <Line label="页面地区">{observed.region}</Line> : null}
        {rule ? <Line label="判定规则"><span className="mono q-wrap">{rule}</span></Line> : null}
        {serviceEvidenceKind(unlock) === 'ipquality_script' ? <Line label="证据">IPQuality · 匿名地区准入</Line> : null}
      </dl>
      {steps.length > 0 ? (
        <>
          <h4>探测入口</h4>
          <ol className="q-steps">
            {steps.map((step) => (
              <li key={step.key}>
                <Mark state={step.state} />
                <span className="mono q-wrap">{step.title}</span>
                {step.text ? <span className={`q-steps__text is-${step.state}`}>{step.text}</span> : null}
                {step.meta ? <small>{step.meta}</small> : null}
                {step.rule ? <small className="mono q-wrap">{step.rule}</small> : null}
              </li>
            ))}
          </ol>
        </>
      ) : null}
    </>
  )
}

function ServicePane({ report, group, picked, onPick, ipVersion }: Facts & PickProps & { ipVersion: 4 | 6 | null }) {
  const rows = report.service_unlocks
  const slowest = Math.max(0, ...rows.map((row) => row.latency_ms ?? 0))
  const at = rows.findIndex((row) => serviceKey(row) === picked)
  const mark = serviceRuleMark(report)
  if (rows.length === 0) return <p className="q-empty">本次未检测服务。</p>
  return (
    <>
      {mark ? <p className="q-hint"><Badge variant="info" tone="notice">{mark.label}</Badge>{mark.title}</p> : null}
      <PickList
        group={group} picked={picked} onPick={onPick} label="服务解锁"
        columns={(cell, index) => (
          <>
            <b>{cell.label}</b>
            <span className={`q-list__text is-${cell.state}`}>{cell.text}</span>
            <Meter value={rows[index]?.latency_ms} max={slowest} />
          </>
        )}
        detail={rows[at] && group.cells[at] ? <ServiceProof unlock={rows[at]} cell={group.cells[at]} ipVersion={ipVersion} /> : null}
      />
    </>
  )
}

// 标尺只表示来源自己的量程；零值就在起点，不同来源之间不比较。
function ScoreLine({ row, score, picked }: { row: IPQualityProviderResult, score: IPQualityScore, picked: boolean }) {
  const display = scoreDisplay(score)
  const level = scoreLevel(score.source_label)
  const raw = score.raw_value.trim()
  const bound = (value: number | null) => (value == null ? '' : score.unit === 'ratio' ? `${value * 100}%` : String(value))
  return (
    <li className={picked ? 'is-picked' : undefined}>
      <Source row={{ provider: row.provider, method: providerMethodLabel(row) }} />
      <span className="q-score__what">{score.label || score.id}<small>{scoreScopeLabel(score.scope)}</small></span>
      <span className={`q-scale tone--${level?.tone ?? 'neutral'}`} aria-hidden="true">
        {display.fraction != null ? (
          <><i {...visualAttrs({ width: `${display.fraction * 100}%` })} /><b {...visualAttrs({ left: `${display.fraction * 100}%` })} /><small>{bound(score.min)}</small><small>{bound(score.max)}</small></>
        ) : null}
      </span>
      <strong className="mono" title={raw && raw !== display.text ? `原始值 ${raw}` : undefined}>{display.text}</strong>
      <span className="q-score__level">{level ? <Badge variant="info" tone={level.tone}><span title={level.raw}>{level.label}{level.raw !== level.label ? ` ${level.raw}` : ''}</span></Badge> : null}</span>
    </li>
  )
}

function StateMark({ state, label }: { state: Exclude<FieldCellState, 'known'>, label: string }) {
  const text = STATE_TEXT[state]
  return <span className={`q-flag is-${state}`} title={text.label}><span aria-hidden="true">{text.glyph}</span><span className="visually-hidden">{label} {text.label}</span></span>
}
function Flag({ row, column }: { row: IPQualityProviderResult, column: FlagColumn }) {
  const state = flagCellState(row, column)
  if (state !== 'yes' && state !== 'no') return <StateMark state={state} label={column.label} />
  return (
    <span className={`q-flag is-${state}${column.negative ? '' : ' is-neutral'}`}>
      <span aria-hidden="true">{STATE_TEXT[state].glyph}</span><span className="visually-hidden">{column.label} {STATE_TEXT[state].label}</span>
    </span>
  )
}
function TypeCell({ row, field, label }: { row: IPQualityProviderResult, field: 'usage_type' | 'company_type', label: string }) {
  const raw = (row[field] ?? '').trim()
  const state = fieldCellState(row, field, raw)
  return state === 'known' ? <span title={raw}>{usageTypeLabel(raw) ?? raw}</span> : <StateMark state={state} label={label} />
}

function FactorRow({ row, picked = false, sample = false, failed = false, toggle }: { row: IPQualityProviderResult, picked?: boolean, sample?: boolean, failed?: boolean, toggle?: ReactNode }) {
  return (
    <tr className={sample ? 'is-sample' : picked ? 'is-picked' : undefined}>
      <th scope="row"><Source row={{ provider: row.provider, method: providerMethodLabel(row) }} />{failed ? <small className="q-source__failed">增强查询失败</small> : null}{toggle}</th>
      {providerSucceeded(row) ? (
        <>
          <td><TypeCell row={row} field="usage_type" label="使用类型" /></td>
          <td><TypeCell row={row} field="company_type" label="公司类型" /></td>
          {FLAG_COLUMNS.map((item) => <td key={item.key} className="q-matrix__flag"><Flag row={row} column={item} /></td>)}
        </>
      ) : (
        <td colSpan={2 + FLAG_COLUMNS.length} className="q-matrix__failed">{providerFailureText(row)}{row.error_code ? <small>{probeErrorLabel(row.error_code) ?? row.error_code}</small> : null}</td>
      )}
    </tr>
  )
}

function RiskPane({ report, summary, product, picked }: Facts & { picked: string | null }) {
  const [open, setOpen] = useState<Record<string, boolean>>({})
  const groups = vendorGroups(product ? product.providers : report.provider_results)
  const rows = groups.map((group) => group.primary).filter(providerSucceeded)
  const facts = product?.summary ?? null
  const legacy = (summary.risk_level ?? '').trim()
  const scored = rows.filter((row) => (row.details?.scores ?? []).length > 0 || (!row.details && (row.risk_score ?? '').trim() !== ''))
  const hit = facts != null && (facts.risk_flags.length > 0 || facts.high_risk_sources.length > 0)
  if (groups.length === 0) return <p className="q-empty">暂无来源结果。</p>
  return (
    <>
      {hit || (!facts && legacy) ? (
        <div className="q-hits" role="group" aria-label="风险命中">
          {facts ? facts.risk_flags.map((flag) => <Badge key={flag} variant="info" tone="alert">{riskFlagLabel(flag)}</Badge>) : <Badge variant="info" tone={riskTone(legacy)}>旧版评级 · {riskLevelLabel(legacy)}</Badge>}
          {facts && facts.high_risk_sources.length > 0 ? <Badge variant="info" tone="alert">高风险来源 · {facts.high_risk_sources.join('、')}</Badge> : null}
        </div>
      ) : null}
      <section className="q-block" aria-labelledby="q-scores-title">
        <h3 id="q-scores-title">来源评分</h3>
        {scored.length > 0 ? (
          <ul className="q-score" aria-label="风险评分">
            {scored.flatMap((row) => {
              const scores = row.details?.scores ?? []
              if (scores.length > 0) {
                return scores.map((score) => <ScoreLine key={`${row.provider}:${score.id}:${score.scope}`} row={row} score={score} picked={picked === row.provider} />)
              }
              const level = (row.risk_level ?? '').trim()
              return [
                <li key={`${row.provider}:legacy`}>
                  <Source row={{ provider: row.provider, method: null }} />
                  <span className="q-score__what">旧版评分</span><span className="q-scale" />
                  <strong className="mono">{row.risk_score}</strong>
                  <span className="q-score__level">{level ? <Badge variant="info" tone={riskTone(level)}>旧版评级 · {riskLevelLabel(level)}</Badge> : null}</span>
                </li>,
              ]
            })}
          </ul>
        ) : <p className="q-empty q-empty--inline">来源未返回风险评分。</p>}
      </section>
      <div className="q-block">
        <h3 id="q-factors-title">风险因子</h3>
        <ScrollRegion className="q-scroll" labelledBy="q-factors-title" hintId="q-factors-hint" hintClassName="visually-hidden" hint="横向滚动查看完整列">
          <table className="q-matrix">
            <thead><tr><th scope="col">来源</th><th scope="col">使用类型</th><th scope="col">公司类型</th>{FLAG_COLUMNS.map((item) => <th key={item.key} scope="col" className="q-matrix__flag">{item.label}</th>)}</tr></thead>
            <tbody>
              {groups.map((group) => {
                const expanded = open[group.provider] === true
                const toggle = group.others.length > 0 ? (
                  <Button size="sm" variant="ghost" className="q-matrix__more" aria-expanded={expanded}
                    aria-label={expanded ? `收起 ${group.provider} 的样本` : `展开 ${group.provider} 的另外 ${group.others.length} 个样本`}
                    onClick={() => setOpen((value) => ({ ...value, [group.provider]: !expanded }))}
                  >{expanded ? '收起' : `+${group.others.length} 样本`}</Button>
                ) : null
                return (
                  <Fragment key={group.provider}>
                    <FactorRow row={group.primary} picked={group.provider === picked} toggle={toggle} failed={group.enhancementFailed} />
                    {expanded ? group.others.map((row, index) => <FactorRow key={index} row={row} sample />) : null}
                  </Fragment>
                )
              })}
            </tbody>
          </table>
        </ScrollRegion>
      </div>
    </>
  )
}

type Point = { key: string, provider: string, lat: number, lon: number, x: number, y: number }
const RINGS = [1, 2, 5, 10, 25, 50, 100, 250, 500, 1000, 2500, 5000, 10000, 20000]
function distance(a: Point, b: Point): number {
  const rad = Math.PI / 180
  const h = Math.sin(((b.lat - a.lat) * rad) / 2) ** 2 + Math.cos(a.lat * rad) * Math.cos(b.lat * rad) * Math.sin(((b.lon - a.lon) * rad) / 2) ** 2
  return 12742 * Math.asin(Math.min(1, Math.sqrt(h)))
}

// 只画来源之间的相对位置，不联网取底图，也不判断谁更准确。
function Scatter({ rows, picked }: { rows: LocationRow[], picked: string | null }) {
  const raw = rows.flatMap((row) => {
    const [lat, lon] = (row.coordinates ?? '').split(',').map(Number)
    return lat != null && lon != null && Number.isFinite(lat) && Number.isFinite(lon) ? [{ key: row.key, provider: row.provider, lat, lon }] : []
  })
  const base = raw[0]
  if (!base) return <div className="q-scatter q-scatter--empty">来源未返回坐标</div>
  const wrap = (value: number) => ((value + 540) % 360) - 180
  const lat0 = raw.reduce((sum, item) => sum + item.lat, 0) / raw.length
  const lon0 = base.lon + raw.reduce((sum, item) => sum + wrap(item.lon - base.lon), 0) / raw.length
  const points: Point[] = raw.map((item) => ({ ...item, x: wrap(item.lon - lon0) * Math.cos((lat0 * Math.PI) / 180) * 111.32, y: (item.lat - lat0) * 110.57 }))
  const reach = Math.max(...points.map((point) => Math.hypot(point.x, point.y)))
  const spread = Math.max(...points.flatMap((a) => points.map((b) => distance(a, b))))
  const ring = RINGS.find((value) => value >= reach) ?? 20000
  const merged = new Map<string, Point[]>()
  for (const point of points) {
    const key = `${((point.x / ring) * 84).toFixed(0)},${((-point.y / ring) * 84).toFixed(0)}`
    merged.set(key, [...(merged.get(key) ?? []), point])
  }
  return (
    <figure className="q-scatter">
      <svg viewBox="-110 -110 220 220" role="img" aria-label={spread < 0.1 ? `${points.length} 个来源坐标一致` : `${points.length} 个来源，坐标最大相距 ${spread.toFixed(1)} 公里`}>
        <circle r="28" /><circle r="56" /><circle r="84" /><path d="M-104 0H104M0 -104V104" />
        <text x="0" y="-90" textAnchor="middle">{ring} km</text>
        {[...merged].map(([key, items]) => {
          const [x = 0, y = 0] = key.split(',').map(Number)
          return (
            <g key={key} transform={`translate(${x} ${y})`} className={items.some((item) => item.key === picked) ? 'is-picked' : undefined}>
              <circle className="q-scatter__halo" r="13" /><circle className="q-scatter__dot" r="5" />
              {merged.size > 1 || items.length > 1 ? <text className="q-scatter__n" x="17" y="4">{items.length > 1 ? `${items.length} 源` : items[0]?.provider}</text> : null}
              <title>{items.map((item) => item.provider).join('、')}</title>
            </g>
          )
        })}
      </svg>
      <figcaption>{points.length < 2 ? '仅一个来源返回坐标' : spread < 0.1 ? '坐标完全一致' : <>最大相距 <b className="mono">{spread < 10 ? spread.toFixed(1) : Math.round(spread)}</b> km</>}</figcaption>
    </figure>
  )
}

function LocationPane({ report, product, picked }: Facts & { picked: string | null }) {
  const rows = locationRows(product ? product.providers : report.provider_results)
  if (rows.length === 0) return <p className="q-empty">暂无定位结果。</p>
  const split = {
    country: agreedCountry(rows).discrepant,
    region: agreedValue(rows.map((row) => row.region)).discrepant,
    city: agreedValue(rows.map((row) => row.city)).discrepant,
  }
  const cell = (row: LocationRow, field: 'country' | 'region' | 'city', label: string) => {
    const state = row.states[field]
    return state === 'known' ? <span className={split[field] ? 'is-part' : undefined}>{row[field]}</span> : <StateMark state={state} label={label} />
  }
  const times = new Set(rows.map((row) => row.observedAt))
  return (
    <div className="q-place">
      <Scatter rows={rows} picked={picked} />
      <ScrollRegion className="q-scroll" labelledBy="q-tab-location-title" hintId="q-location-hint" hintClassName="visually-hidden" hint="横向滚动查看完整列">
        <h3 id="q-tab-location-title" className="visually-hidden">多源定位</h3>
        <table className="q-matrix q-matrix--place">
          <thead><tr><th scope="col">来源</th><th scope="col">国家</th><th scope="col">省 / 州</th><th scope="col">城市</th><th scope="col">经纬度</th></tr></thead>
          <tbody>
            {rows.map((row) => (
              <tr key={row.key} className={row.key === picked ? 'is-picked' : undefined}>
                <th scope="row"><Source row={row} />{times.size > 1 && row.observedAt ? <small className="q-place__at"><When value={row.observedAt} /></small> : null}</th>
                <td>{cell(row, 'country', '国家')}</td><td>{cell(row, 'region', '省 / 州')}</td><td>{cell(row, 'city', '城市')}</td>
                <td className="mono">{row.states.coordinates === 'known' ? row.coordinates : <StateMark state={row.states.coordinates} label="经纬度" />}</td>
              </tr>
            ))}
          </tbody>
        </table>
        {times.size === 1 && rows[0]?.observedAt ? <p className="q-foot">采集于 <When value={rows[0].observedAt} /></p> : null}
      </ScrollRegion>
    </div>
  )
}

function MailPane({ product, group, picked, onPick }: Facts & PickProps) {
  const rows = product?.mail ?? []
  if (rows.length === 0) return <p className="q-empty">{product ? '本报告未检测邮件连通性。' : '旧版报告无此项。'}</p>
  const slowest = Math.max(0, ...rows.filter((row) => row.status === 'reachable').map((row) => row.latency_ms ?? 0))
  const at = group.cells.findIndex((cell) => cell.id === picked)
  const row = rows[at]
  const cell = group.cells[at]
  const reason = row ? mailErrorLabel(row.error_code) : null
  return (
    <PickList
      group={group} picked={picked} onPick={onPick} label="邮件连通性"
      columns={(item, index) => {
        const current = rows[index]
        return (
          <>
            <b>{item.label}<small className="mono">{current?.domain}</small></b>
            {current?.status === 'reachable' ? <Meter value={current.latency_ms} max={slowest} /> : <span className={`q-list__text is-${item.state}`}>{item.text}</span>}
          </>
        )
      }}
      detail={row && cell ? (
        <>
          <ProofHead cell={cell} />
          <dl>
            <Line label="域名"><span className="mono q-wrap">{row.domain}</span></Line>
            <Line label="端口"><span className="mono">25</span></Line>
            <Line label="MX">{row.mx_host ? <span className="mono q-wrap">{row.mx_host}{row.mx_preference != null ? `（优先级 ${row.mx_preference}）` : ''}</span> : <Gap />}</Line>
            {row.target_ip ? <Line label="目标地址"><span className="mono q-wrap">{row.target_ip}</span></Line> : null}
            {row.greeting_code != null ? <Line label="响应码"><span className="mono">{row.greeting_code}</span></Line> : null}
            <Line label="延迟">{row.latency_ms != null ? <span className="mono">{row.latency_ms} ms</span> : <Gap />}</Line>
            {reason ? <Line label="原因">{reason}</Line> : null}
          </dl>
        </>
      ) : null}
    />
  )
}

function BlacklistPane({ product, group, picked, onPick }: Facts & PickProps) {
  const rows = product?.blacklists ?? []
  if (rows.length === 0) return <p className="q-empty">{enrichmentGap(product)}</p>
  const at = group.cells.findIndex((cell) => cell.id === picked)
  const row = rows[at]
  const cell = group.cells[at]
  const reference = row ? safeReferenceURL(row.reference_url) : null
  return (
    <PickList
      group={group} picked={picked} onPick={onPick} label="黑名单"
      columns={(item, index) => (
        <>
          <b>{item.label}<small>{blacklistCategoryLabel(rows[index]?.category ?? '')}</small></b>
          <span className={`q-list__text is-${item.state}`}>{item.text}</span>
        </>
      )}
      detail={row && cell ? (
        <>
          <ProofHead cell={cell} />
          <dl>
            <Line label="类别">{blacklistCategoryLabel(row.category)}</Line>
            <Line label="匹配范围">{row.matched_range ? <span className="mono q-wrap">{row.matched_range}</span> : <Gap />}</Line>
            <Line label="方式">{row.query_method === 'dataset' ? '数据集' : 'DNSBL'}</Line>
            <Line label="查询时间"><When value={row.observed_at} /></Line>
            {row.dataset_at ? <Line label="数据版本"><When value={row.dataset_at} /></Line> : null}
            {row.codes.length > 0 ? <Line label="返回码"><span className="mono">{row.codes.join(', ')}</span></Line> : null}
            {row.error_code ? <Line label="原因">{probeErrorLabel(row.error_code) ?? row.error_code}</Line> : null}
            {reference ? <Line label="说明"><a className="text-link" href={reference} target="_blank" rel="noreferrer noopener">来源页面</a></Line> : null}
          </dl>
        </>
      ) : null}
    />
  )
}

function Disagreement({ label, entries }: { label: string, entries: Evidence[] }) {
  return (
    <details className="q-differ">
      <summary aria-label={`查看${label}来源分歧`}>来源有分歧</summary>
      <dl>{entries.map((entry) => <div key={entry.provider}><dt>{entry.provider}{entry.method ? ` · ${entry.method}` : ''}</dt><dd>{entry.value}</dd></div>)}</dl>
    </details>
  )
}

function OwnerPane({ summary, product, facts, onPane }: { summary: IPQualitySummary, product: IPQualityProductView | null, facts: OwnerFacts, onPane: (pane: PaneId) => void }) {
  const { asn, registration, gap } = facts
  const source = asn ? safeReferenceURL(asn.source_url) : null
  const jump = (value: AgreedValue, field: string, pane: PaneId, section: string, fallback: ReactNode = <Gap />) => (
    value.discrepant
      ? <button type="button" className="q-jump" aria-label={`${field}来源有分歧，查看${section}`} onClick={() => onPane(pane)}>来源有分歧</button>
      : value.value ?? fallback
  )
  const own = (value: ReactNode) => (asn ? value || <Gap /> : <Gap>{gap}</Gap>)
  const reg = (value: ReactNode) => (registration ? value || <Gap /> : <Gap>{gap}</Gap>)
  const chain = [
    { label: '出口', value: summary.ip_address, note: product?.ptr_names[0] ?? null },
    { label: '路由', value: asn?.route || '—', note: registration?.network_name || null },
    { label: '自治系统', value: facts.number || '—', note: facts.organization || null },
    { label: '注册机构', value: asn?.rir ? asn.rir.toUpperCase() : '—', note: asn?.country_code || null },
  ]
  return (
    <>
      <ol className="q-chain">{chain.map((node) => <li key={node.label}><span>{node.label}</span><b className="mono" title={node.value}>{node.value}</b>{node.note ? <small title={node.note}>{node.note}</small> : null}</li>)}</ol>
      <div className="q-owner">
        <section>
          <h3>使用</h3>
          <dl>
            <Line label="使用地">{jump(facts.country, '使用地', 'location', '多源定位', facts.legacyRegion || <Gap />)}</Line>
            <Line label="省 / 州">{jump(facts.region, '省 / 州', 'location', '多源定位')}</Line>
            <Line label="城市">{jump(facts.city, '城市', 'location', '多源定位')}</Line>
            <Line label="使用类型">{jump(facts.usage, '使用类型', 'risk', '风险因子')}</Line>
            <Line label="公司类型">{jump(facts.company, '公司类型', 'risk', '风险因子')}</Line>
            <Line label="公司">{facts.companyName.discrepant ? <Disagreement label="公司名称" entries={facts.companyEvidence} /> : facts.companyName.value ?? <Gap />}</Line>
            <Line label="PTR">{!product ? <Gap>旧版报告无此项</Gap> : product.ptr_names.length > 0 ? <span className="mono q-wrap">{product.ptr_names.join(', ')}</span> : <Gap>无</Gap>}</Line>
          </dl>
        </section>
        <section>
          <h3>注册</h3>
          <dl>
            <Line label="注册地">{facts.registered.discrepant ? <Disagreement label="注册地" entries={facts.registeredEvidence} /> : facts.registered.value ?? <Gap>未知</Gap>}</Line>
            <Line label="IP 类型"><Badge variant="info" tone={facts.ipType.tone}>{facts.ipType.label}</Badge></Line>
            <Line label="网络国家">{reg(registration?.network_country_code)}</Line>
            {registration?.registrant_country_code ? <Line label="组织国家">{registration.registrant_country_code}</Line> : null}
            {registration && (registration.start_address || registration.network_name) ? (
              <Line label="注册网段"><span className="mono q-wrap">{[registration.start_address && registration.end_address ? `${registration.start_address} – ${registration.end_address}` : '', registration.network_name].filter(Boolean).join(' · ')}</span></Line>
            ) : null}
            {facts.legacyGeo ? <Line label="旧版比较">{facts.legacyGeo}</Line> : null}
          </dl>
        </section>
        <section>
          <h3>自治系统</h3>
          <dl>
            <Line label="域名">{own(asn?.domain ? <span className="mono q-wrap">{asn.domain}</span> : null)}</Line>
            <Line label="类型">{own(usageTypeLabel(asn?.type))}</Line>
            <Line label="管理国家">{own(asn?.country_code)}</Line>
            <Line label="IPv4">{own(asn && (asn.ipv4_prefixes || asn.ipv4_addresses) ? <span>{groupDigits(asn.ipv4_prefixes) ?? '—'} 前缀 · {groupDigits(asn.ipv4_addresses) ?? '—'} 地址</span> : null)}</Line>
            <Line label="IPv6">{own(asn && (asn.ipv6_prefixes || asn.ipv6_48s) ? <span>{groupDigits(asn.ipv6_prefixes) ?? '—'} 前缀 · {groupDigits(asn.ipv6_48s) ?? '—'} 个 /48</span> : null)}</Line>
            <Line label="注册于">{own(asn?.registered_at ? <When value={asn.registered_at} /> : null)}</Line>
            <Line label="更新于">{own(asn?.updated_at ? <When value={asn.updated_at} /> : null)}</Line>
            {asn && asn.origins.length > 1 ? <Line label="多起源"><span className="mono q-wrap">{asn.origins.join(', ')}</span></Line> : null}
            {source ? <Line label="资料"><a className="text-link" href={source} target="_blank" rel="noreferrer noopener">资料来源</a></Line> : null}
          </dl>
        </section>
      </div>
    </>
  )
}

type QualityPaneProps = Facts & {
  pane: PaneId
  group: Group | null
  picked: string | null
  ipVersion: 4 | 6 | null
  owner: OwnerFacts
  onPick: (id: string) => void
  onPane: (pane: PaneId) => void
}

export function QualityPane({ pane, group, picked, ipVersion, owner, onPick, onPane, ...facts }: QualityPaneProps) {
  if (pane === 'owner' || !group) return <OwnerPane summary={facts.summary} product={facts.product} facts={owner} onPane={onPane} />
  if (pane === 'service') return <ServicePane {...facts} group={group} picked={picked} onPick={onPick} ipVersion={ipVersion} />
  if (pane === 'risk') return <RiskPane {...facts} picked={picked} />
  if (pane === 'location') return <LocationPane {...facts} picked={picked} />
  if (pane === 'mail') return <MailPane {...facts} group={group} picked={picked} onPick={onPick} />
  return <BlacklistPane {...facts} group={group} picked={picked} onPick={onPick} />
}

