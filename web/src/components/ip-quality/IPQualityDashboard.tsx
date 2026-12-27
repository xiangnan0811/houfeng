import { useState, type ReactNode } from 'react'
import { Link, useLocation } from 'react-router-dom'
import { Icon, Menu, Notice, PageHead, Panel, State, type Tone } from '../../ui'

import { Badge, Button, Modal } from '../atoms'
import { PageState } from '../PageState'
import { VPSCopyValueButton } from '../../pages/vps-detail/VPSCopyValueButton'
import { READ_ONLY_PREVIEW } from '../../lib/readOnlyPreview'
import type { IPQualityIPVersion, IPQualityProductView, IPQualitySummary, VPSIPQualityReport } from '../../lib/types'
import {
  COLLECT_SCOPE_OPTIONS,
  collectNotice,
  collectRequestCoversFamily,
  collectUnavailableLabel,
  isCollectRequestActive,
  type CollectNotice,
  type CollectNoticeView,
  type CollectReportContext,
} from './ipQualityCollectPresentation'
import { IPQualityFamilySelector } from './IPQualityFamily'
import { IPQualityDiagnostics } from './IPQualityDiagnostics'
import { familyStateNotice, reportAttributionBlocker, reportCollectionIdentity, selectedReportIPVersion, type FamilyStateNotice } from './ipQualityPresentation'
import { selectedProduct } from './ipQualityProductPresentation'
import type { IPQualityCollectController } from './useIPQualityCollect'
import { ResultBoards, SourceBoard } from './QualityBoard'
import { IP_QUALITY_HISTORY_ANCHOR, QualityHistory } from './QualityHistory'
import { QualityPane } from './QualityPanes'
import { ownerFacts, type OwnerFacts } from './ownerFacts'
import { When } from './When'
import { buildGroups, firstNotable, type Group, type GroupId, type PaneId } from './qualityModel'
import './quality.css'

export type IPQualityDashboardView =
  | { kind: 'loading', ipVersion: IPQualityIPVersion | null }
  | { kind: 'invalid_family' }
  | { kind: 'error', ipVersion: IPQualityIPVersion | null, error: string, onRetry: () => void }
  | { kind: 'empty', report: VPSIPQualityReport | null, ipVersion: IPQualityIPVersion | null }
  | { kind: 'report', report: VPSIPQualityReport, summary: IPQualitySummary }

type EnrichmentView = { active: boolean, failed: boolean, retry: () => void }
type IPQualityDashboardProps = {
  view: IPQualityDashboardView
  detailPath: string
  collect: IPQualityCollectController
  vpsId?: string
  // 历史视图：URL 带 report_id；事实全部来自该历史报告本身。
  viewingHistory: boolean
  refreshState: CollectNoticeView['refreshState']
  onSelectFamily: (next: IPQualityIPVersion) => void
  enrichment?: EnrichmentView | null
}

function emptyFact(notice: FamilyStateNotice | null, label: string): { fact: string, recovery: string } {
  switch (notice?.kind) {
    case 'never': return { fact: `${label} 尚无采集结果。`, recovery: '可以首次采集。' }
    case 'unavailable': return { fact: `最近一次采集未检测到 ${label} 可用本地地址。`, recovery: '检查网络配置后可以重新检查。' }
    case 'stale_unavailable': return { fact: `已过期的记录显示当时缺少 ${label} 本地地址，不代表现在。`, recovery: '可以重新确认。' }
    case 'failed': return { fact: `${label} 出口探测未形成报告。`, recovery: '可以重试。' }
    case 'stale_failed': return { fact: `已过期的记录显示当时 ${label} 出口探测未形成报告，不代表当前故障。`, recovery: '可以重试。' }
    case 'stale_attempt': return { fact: `${label} 最近一次记录已过期，不能证明当前状态。`, recovery: '可以重新采集。' }
    default: return { fact: `${label} 还没有有效结果。`, recovery: '可以立即采集一次。' }
  }
}

function emptyDescription(collect: IPQualityCollectController, family: IPQualityIPVersion | null, notice: FamilyStateNotice | null, viewingHistory: boolean): ReactNode {
  const { fact, recovery } = emptyFact(notice, family == null ? '该地址族' : `IPv${family}`)
  if (viewingHistory) return fact
  const status = collect.status
  const request = status?.request ?? null
  let next = recovery
  if (collect.checking) next = '正在检查采集条件。'
  else if (status && !status.available) next = '当前无法发起采集，见上方采集状态。'
  else if (request && isCollectRequestActive(request)) {
    next = collectRequestCoversFamily(request, family)
      ? '正在采集，完成后将刷新本族结果；是否形成报告以采集结果为准。'
      : '本轮未包含当前地址族，结束后可选择本族采集。'
  }
  return <>{fact}{notice?.attemptedAt ? <>最近尝试 <When value={notice.attemptedAt} relative />。</> : null}{next}</>
}

function CollectMenu({ collect, report }: { collect: IPQualityCollectController, report: VPSIPQualityReport | null }) {
  // 只读预览不提供写操作入口。
  if (READ_ONLY_PREVIEW) return null
  const unavailable = collect.status != null && !collect.status.available
  const busy = collect.submitting || collect.active
  const attempted = (version: 4 | 6) => {
    const at = report?.families.find((family) => family.ip_version === version)?.latest_attempt?.observed_at
    return at ? <When value={at} relative /> : '未采集'
  }
  return (
    <span className="q-collect" title={unavailable ? collectUnavailableLabel(collect.status?.unavailable_reason) : undefined} aria-busy={busy || undefined}>
      <Menu
        variant="primary" icon="refresh" caret={!busy}
        label={collect.submitting ? '正在发起…' : collect.active ? '采集中…' : '立即采集'}
        disabled={busy || unavailable || collect.checking}
        groups={[{ label: '选择出口', items: COLLECT_SCOPE_OPTIONS.map((option) => ({
          label: option.label,
          ...(option.ipVersions.length === 1 ? { hint: attempted(option.ipVersions[0]) } : {}),
          onSelect: () => collect.start(option.ipVersions),
        })) }]}
      />
    </span>
  )
}

const NOTICE_TONE: Record<CollectNotice['tone'], Tone> = { progress: 'ok', success: 'ok', warning: 'alert', muted: 'idle' }
function CollectState({ notice }: { notice: CollectNotice | null }) {
  return (
    <div className="q-notice" role="status" aria-live="polite" aria-label="IP 质量采集状态">
      {notice ? (
        <Notice tone={NOTICE_TONE[notice.tone]} action={notice.action ? <Link className="text-link" to={notice.action.to}>{notice.action.label}</Link> : null}>
          <b>{notice.title}</b>{notice.detail ? <span>{notice.detail}</span> : null}
          {notice.rawError ? <details><summary>原始错误信息</summary><pre>{notice.rawError}</pre></details> : null}
        </Notice>
      ) : null}
    </div>
  )
}

function noticeView(report: VPSIPQualityReport | null, ipVersion: IPQualityIPVersion | null, viewingHistory: boolean, refreshState: CollectNoticeView['refreshState'], hasReport: boolean): CollectNoticeView {
  const identity = reportCollectionIdentity(report)
  return { ipVersion, viewingHistory, reportCollectionID: identity.collectionID, reportCollectRequestID: identity.collectRequestID, refreshState, hasReport }
}

type Mark = { label: string, tone: 'notice' | 'neutral', title?: string }
function reportMarks(report: VPSIPQualityReport, summary: IPQualitySummary, product: IPQualityProductView | null, history: boolean, attempt: FamilyStateNotice | null, context: CollectReportContext | undefined): Mark[] {
  const marks: Mark[] = []
  const blocker = reportAttributionBlocker(report)
  if (history) marks.push({ label: '历史报告', tone: 'neutral' })
  if (summary.stale) marks.push({ label: '已过期', tone: 'notice', title: '报告超过过期窗口，仅作历史参考' })
  if (!history) {
    if (attempt?.lastValidAt || context === 'previous_valid') marks.push({ label: '上次有效结果', tone: 'notice' })
    if (context === 'before_refresh') marks.push({ label: '刷新前报告', tone: 'notice' })
    if (context === 'not_current_collection') marks.push({ label: '非本轮结果', tone: 'neutral' })
  }
  if (blocker === 'ambiguous') marks.push({ label: '归属需复核', tone: 'notice', title: '出口 IP 同时匹配多台 VPS' })
  if (blocker === 'ip_conflict') marks.push({ label: '来源 IP 冲突', tone: 'notice', title: '来源返回了不同的 IP' })
  if (summary.status === 'partial') marks.push({ label: '部分采集', tone: 'neutral' })
  if (!product) marks.push({ label: '旧版报告', tone: 'neutral', title: '该报告早于完整报告格式，部分模块无数据' })
  return marks
}

function Identity({ owner, summary, onPane }: { owner: OwnerFacts, summary: IPQualitySummary, onPane: (pane: PaneId) => void }) {
  const differ = (field: string, pane: PaneId) => (
    <button type="button" className="q-jump" aria-label={`${field}来源有分歧，查看证据`} onClick={() => onPane(pane)}>来源有分歧</button>
  )
  const registered = owner.registered.discrepant ? differ('注册地', 'owner') : owner.registered.value ?? '未知'
  const used = owner.country.discrepant ? differ('使用地', 'location') : owner.country.value ?? (owner.legacyRegion || '—')
  return (
    <dl className="q-id" aria-label="基础信息">
      <div className="q-id__net">
        <dt>自治系统</dt>
        <dd>
          {owner.number || owner.organization ? (
            <>
              {owner.number ? <b className="mono">{owner.number}</b> : null}
              {owner.organization ? <span title={owner.organization}>{owner.organization}</span> : null}
            </>
          ) : <span className="q-gap">{owner.missing}</span>}
        </dd>
      </div>
      <div><dt>城市</dt><dd>{owner.city.discrepant ? differ('城市', 'location') : owner.city.value ?? '—'}</dd></div>
      <div><dt>注册地<Icon name="arrowRight" size={11} />使用地</dt><dd className="q-id__route"><b>{registered}</b><Icon name="arrowRight" size={13} /><b>{used}</b></dd></div>
      <div><dt>IP 类型</dt><dd><b className={owner.ipType.tone === 'notice' ? 'is-part' : undefined}>{owner.ipType.label}</b></dd></div>
      <div><dt>观察时间</dt><dd><When value={summary.observed_at} relative /></dd></div>
      <div><dt className="visually-hidden">归属</dt><dd><button type="button" className="hf-more q-more" onClick={() => onPane('owner')}>归属详情<Icon name="arrowRight" size={13} /></button></dd></div>
    </dl>
  )
}

const PANES: PaneId[] = ['service', 'risk', 'location', 'mail', 'blacklist', 'owner']
const PANE_TITLES: Record<PaneId, string> = { service: '服务解锁', risk: '风险', location: '定位', mail: '邮件', blacklist: '黑名单', owner: '归属' }
function paneCount(group: Group | undefined): string | null {
  if (!group || group.cells.length === 0) return null
  if (group.total) return `${group.figure}/${group.total}`
  if (group.id === 'risk') return group.tone === 'bad' ? `${group.figure} 命中` : null
  return group.figure
}

export function IPQualityDashboard({ view, detailPath, collect, vpsId, viewingHistory, refreshState, onSelectFamily, enrichment = null }: IPQualityDashboardProps) {
  const location = useLocation()
  const [pane, setPane] = useState<PaneId>('service')
  const [picks, setPicks] = useState<Partial<Record<GroupId, string>>>({})
  const [evidence, setEvidence] = useState(false)
  const [diagnostics, setDiagnostics] = useState(false)

  const history = viewingHistory && view.kind !== 'invalid_family'
  const declared = view.kind === 'report' ? selectedReportIPVersion(view.report) : view.kind === 'invalid_family' ? null : view.ipVersion
  // 历史报告解析前不拿 query 的族冒充其真实族。
  const ipVersion = history && view.kind !== 'report' ? null : declared
  const response = view.kind === 'report' || view.kind === 'empty' ? view.report : null
  const report = view.kind === 'report' ? view.report : null
  const summary = view.kind === 'report' ? view.summary : null
  const product = report ? selectedProduct(report) : null
  const familyNotice = response && !history && ipVersion != null ? familyStateNotice(response, ipVersion) : null
  let notice: CollectNotice | null = null
  if (view.kind === 'report' || view.kind === 'empty') {
    notice = collect.error
      ? { tone: 'warning', title: collect.error }
      : collectNotice(collect.status, collect.watchedRequestId, new Date(), noticeView(response, ipVersion, viewingHistory, refreshState, report != null), vpsId ?? summary?.vps_id)
  }
  const context: CollectReportContext | undefined = notice
    ? notice.reportContext
    : report && !history && refreshState === 'failed' ? 'before_refresh' : undefined

  const groups = report && summary ? buildGroups(report, product) : null
  const owner = report && summary ? ownerFacts({ report, summary, product }) : null
  const group = groups?.find((item) => item.id === pane) ?? null
  const chosen = group ? picks[group.id] : undefined
  // 切换报告后旧选择可能不存在；评分、定位默认不高亮，列表默认落在最需要看的一项。
  const picked = group
    ? group.cells.some((cell) => cell.id === chosen) ? chosen! : group.id === 'risk' || group.id === 'location' ? null : firstNotable(group.cells)
    : null
  const pick = (target: GroupId, id: string) => {
    setPane(target)
    setPicks((current) => ({ ...current, [target]: id }))
  }
  const open = (target: PaneId, id?: string) => {
    setPane(target)
    if (id && target !== 'owner') setPicks((current) => ({ ...current, [target]: id }))
    setEvidence(true)
  }
  // 最近尝试与报告观察时间分别呈现，即使本轮提醒已说明采集失败。
  const attempt = report && familyNotice?.attemptedAt ? familyNotice : null
  const marks = report && summary ? reportMarks(report, summary, product, history, familyNotice, context) : []
  const returnLink = <Link className="btn md secondary" to={detailPath} state={location.state}>返回 VPS 详情</Link>
  const summaryFamily = summary && (summary.ip_version === 4 || summary.ip_version === 6) ? summary.ip_version : null
  const familyText = summaryFamily != null
    ? `IPv${summaryFamily}`
    : !summary && view.kind !== 'invalid_family' && ipVersion != null ? `IPv${ipVersion}` : '待确定'
  const identityStateText = view.kind === 'loading'
    ? '正在加载…'
    : view.kind === 'error'
      ? '加载失败，报告状态未知'
      : view.kind === 'invalid_family'
        ? '地址族参数无效'
        : '暂无报告'

  return (
    <div className="hf-page q-page ipq-page">
      <PageHead
        title="IP 质量报告"
        actions={(
          <>
            {report ? <Button variant="ghost" className="q-wide" onClick={() => setDiagnostics(true)}>采集诊断</Button> : null}
            <Link className="btn md ghost q-wide" to={detailPath} state={location.state}>返回 VPS 详情</Link>
            {report ? <CollectMenu collect={collect} report={response} /> : null}
          </>
        )}
      />

      {/* 统一报告上下文：族选择器始终固定在首行，完整出口 IP、独立地址族标识与复制操作在宽窄屏均直接可见。 */}
      <section className="q-context" aria-label="报告上下文">
        <div className="q-context__bar">
          <div className="q-context__controls">
            <IPQualityFamilySelector value={ipVersion} onChange={onSelectFamily} />
            {report ? (
              <a className="btn sm ghost" href={`#${IP_QUALITY_HISTORY_ANCHOR}`} onClick={(event) => {
                if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
                const target = document.getElementById(IP_QUALITY_HISTORY_ANCHOR)
                target?.focus({ preventScroll: true })
                requestAnimationFrame(() => {
                  const scroller = target?.closest<HTMLElement>('.hf-scroll')
                  const sticky = document.querySelector<HTMLElement>('.q-context')
                  if (!target || !scroller || !sticky) return
                  const overlap = sticky.getBoundingClientRect().bottom + 8 - target.getBoundingClientRect().top
                  if (overlap > 0) scroller.scrollTop -= overlap
                })
              }}>历史</a>
            ) : null}
            {history ? (report && ipVersion != null
              ? <Link className="btn sm secondary" to={`${location.pathname}?ip_version=${ipVersion}`} state={location.state}>查看最新报告</Link>
              : <span className="btn sm secondary" aria-disabled="true">查看最新报告</span>) : null}
            <span className="q-narrow-actions">
              {report ? <Button size="sm" variant="ghost" onClick={() => setDiagnostics(true)}>采集诊断</Button> : null}
              <Link className="btn sm ghost" to={detailPath} state={location.state}>VPS 详情</Link>
            </span>
          </div>
          <dl className="q-context__id" aria-label="报告身份" aria-busy={view.kind === 'loading' || undefined}>
            <div className="q-context__ip">
              <dt className="visually-hidden">出口 IP</dt>
              <dd>
                {summary ? (
                  <>
                    <span className="mono q-address">{summary.ip_address}</span>
                    <VPSCopyValueButton value={summary.ip_address} label="出口 IP" />
                  </>
                ) : (
                  <span className="q-address is-state">{identityStateText}</span>
                )}
              </dd>
            </div>
            <div className="q-context__family">
              <dt className="visually-hidden">地址族</dt>
              <dd><span className="q-family mono">{familyText}</span></dd>
            </div>
          </dl>
          {report && (marks.length > 0 || enrichment) ? (
            <div className="q-marks" role="group" aria-label="报告状态">
              {marks.map((mark) => <Badge key={mark.label} variant="info" tone={mark.tone}><span title={mark.title}>{mark.label}</span></Badge>)}
              {enrichment?.failed ? <span className="q-enrich" role="status" aria-label="补充资料状态">资料刷新失败<Button size="sm" variant="ghost" onClick={enrichment.retry}>重试</Button></span>
                : enrichment?.active ? <span className="q-enrich is-active" role="status" aria-label="补充资料状态"><i aria-hidden="true" />资料查询中</span> : null}
            </div>
          ) : null}
        </div>
        {report && summary && owner ? (
          <div className="q-top">
            <Identity owner={owner} summary={summary} onPane={open} />
            {attempt ? (
              <p className="q-attempt" role="note" aria-label="地址族采集状态">
                <State tone={attempt.tone === 'warning' ? 'alert' : 'stale'} mark="icon">{attempt.title}</State><span>最近尝试 <When value={attempt.attemptedAt} relative /></span>{attempt.detail ? <span>{attempt.detail}</span> : null}
              </p>
            ) : null}
          </div>
        ) : null}
      </section>
      <CollectState notice={notice} />

      {report && summary && groups && owner ? (
        <>
          <SourceBoard report={report} summary={summary} product={product} onOpen={open} />
          <ResultBoards report={report} summary={summary} product={product} groups={groups} onOpen={open} />
          <Modal open={evidence} onClose={() => setEvidence(false)} title="检测证据" titleHeading="h2" size="lg" contentClassName="hf-sheet q-sheet">
              <div className="q-tabs" role="tablist" aria-label="检测类别">
                {PANES.map((id, index) => {
                  const item = groups.find((entry) => entry.id === id)
                  const count = paneCount(item)
                  return (
                    <button
                      key={id} id={`q-tab-${id}`} type="button" role="tab" aria-selected={pane === id} aria-controls="q-pane" tabIndex={pane === id ? 0 : -1}
                      onClick={() => setPane(id)}
                      onKeyDown={(event) => {
                        const next = event.key === 'ArrowRight' ? index + 1 : event.key === 'ArrowLeft' ? index - 1 : event.key === 'Home' ? 0 : event.key === 'End' ? PANES.length - 1 : null
                        const target = next == null ? undefined : PANES[(next + PANES.length) % PANES.length]
                        if (!target) return
                        event.preventDefault()
                        setPane(target)
                        document.getElementById(`q-tab-${target}`)?.focus()
                      }}
                    >{PANE_TITLES[id]}{count ? <span className={`is-${item?.tone}`}>{count}</span> : null}</button>
                  )
                })}
              </div>
              <div key={`${pane}:${summary.report_id ?? ''}`} id="q-pane" className="q-pane" role="tabpanel" aria-labelledby={`q-tab-${pane}`} tabIndex={-1}>
                <QualityPane pane={pane} group={group} picked={picked} ipVersion={ipVersion} owner={owner} report={report} summary={summary} product={product}
                  onPick={(id) => { if (group) pick(group.id, id) }} onPane={setPane} />
              </div>
          </Modal>
        </>
      ) : (
        <Panel className="q-blank">
          {view.kind === 'loading' ? (
            <PageState kind="loading" surface="empty" title={ipVersion == null ? '正在加载 IP 质量报告' : `正在加载 IPv${ipVersion} 报告`} />
          ) : view.kind === 'error' ? (
            <PageState kind="error" surface="empty" title="IP 质量报告加载失败" description="报告状态未知。" technicalSummary={view.error} action={<><Button onClick={view.onRetry}>重试</Button>{returnLink}</>} />
          ) : view.kind === 'invalid_family' ? (
            <PageState kind="empty" surface="empty" title="地址族参数无效" description="链接中的 ip_version 只能是 4 或 6，且只能出现一次。"
              action={<Link className="btn md secondary" to={location.pathname} state={location.state}>查看默认报告</Link>} />
          ) : (
            <PageState kind="empty" surface="empty" title={ipVersion == null ? '暂无 IP 质量报告' : `暂无 IPv${ipVersion} 质量报告`}
              description={emptyDescription(collect, ipVersion, familyNotice, history)} action={history ? returnLink : <CollectMenu collect={collect} report={response} />} />
          )}
        </Panel>
      )}

      {report && summary ? <QualityHistory history={report.history} currentReportId={summary.report_id || report.latest_report?.report_id || ''} ipVersion={ipVersion} /> : null}
      {report && summary ? (
        <Modal open={diagnostics} onClose={() => setDiagnostics(false)} title="采集诊断" titleHeading="h2" size="xl" contentClassName="hf-sheet">
          <IPQualityDiagnostics report={report} summary={summary} product={product} />
        </Modal>
      ) : null}
    </div>
  )
}
