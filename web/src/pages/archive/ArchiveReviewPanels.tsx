import { visualAttrs } from '../../ui/visualAttrs'
import { useState, type ReactNode } from 'react'
import { Link } from 'react-router-dom'

import { Button, DataTable, MonoDigits } from '../../components/atoms'
import { paymentMethodLabel } from '../../lib/assetOptions'
import { formatDateTime, formatMoney } from '../../lib/format'
import {
  ASSET_DOMAIN_STATUS_LABELS,
  ASSET_SERVICE_STATUS_LABELS,
  ASSET_SERVICE_TYPE_LABELS,
  VPS_EXPERIENCE_CATEGORY_LABELS,
  VPS_EXPERIENCE_SEVERITY_LABELS,
  type ArchiveReview,
  type AssetDomainRecord,
  type AssetServiceRecord,
  type SubscriptionRecord,
  type VPSExperienceLogRecord,
} from '../../lib/types'
import { SubscriptionStatusBadge } from '../assetPageBadges'
import { archiveDayLabel, type ArchiveTimelineEntry } from './archivePageHelpers'
import { cx, Icon, Spine, SpineItem, State, type Tone } from '../../ui'

export function ArchiveEmpty({ title, hint }: { title: string; hint?: string }) {
  return (
    <div className="ar-tab-empty" role="status">
      <strong>{title}</strong>
      {hint ? <span className="hf-dim">{hint}</span> : null}
    </div>
  )
}

export function ArchiveSubsection({ title, count, children }: { title: string; count?: number; children: ReactNode }) {
  return (
    <section className="ar-subsec">
      <header className="ar-subsec__head">
        <h3>{title}</h3>
        {count !== undefined ? <span className="hf-count">{count}</span> : null}
      </header>
      {children}
    </section>
  )
}

function expTone(severity: string): Tone {
  if (severity === 'critical') return 'critical'
  if (severity === 'warning') return 'alert'
  return 'idle'
}

/** 使用记录：Spine 单面板行（日期 | 标题 | 一句正文，点开全文），不用四张彩边卡。 */
export function ArchiveUserRecords({ records }: { records: VPSExperienceLogRecord[] }) {
  const [expandedId, setExpandedId] = useState<string | null>(null)

  if (records.length === 0) {
    return (
      <ArchiveEmpty
        title="暂无使用记录"
        hint="服役期间记录的网络、稳定性或工单经验会保留在这里。"
      />
    )
  }

  return (
    <ol className="ar-exp-spine" aria-label="使用记录">
      {records.map((rec) => {
        const open = expandedId === rec.experience_log_id
        const tone = expTone(rec.severity)
        const cat = VPS_EXPERIENCE_CATEGORY_LABELS[rec.category] ?? rec.category
        const sev = VPS_EXPERIENCE_SEVERITY_LABELS[rec.severity] ?? rec.severity
        const day = archiveDayLabel(rec.occurred_at)
        const shortDay = day.length >= 10 ? day.slice(5) : day

        return (
          <li key={rec.experience_log_id} className={cx('ar-exp-row', open && 'is-open')}>
            <button
              type="button"
              className="ar-exp-row__btn"
              aria-expanded={open}
              onClick={() => setExpandedId(open ? null : rec.experience_log_id)}
            >
              <time className="ar-exp-row__time mono" title={formatDateTime(rec.occurred_at)}>
                {shortDay}
              </time>
              <i
                className={cx('ar-exp-row__dot', tone !== 'idle' && 'is-colored')}
                {...visualAttrs(tone !== 'idle' ? { borderColor: `var(--t-${tone})`, background: `var(--t-${tone})` } : undefined)}
              />
              <span className="ar-exp-row__copy">
                <span className="ar-exp-row__title">
                  <strong>{rec.summary}</strong>
                  <span className="ar-exp-row__cat">{cat}</span>
                  {rec.severity !== 'info' ? <State tone={tone} mark="dot">{sev}</State> : null}
                </span>
                {rec.details ? (
                  <span className={cx('ar-exp-row__detail', !open && 'hf-clip')}>
                    {rec.details}
                  </span>
                ) : null}
              </span>
              <Icon name={open ? 'up' : 'down'} size={13} className="ar-exp-row__chev" />
            </button>
          </li>
        )
      })}
    </ol>
  )
}

export function SubscriptionTable({ subscriptions }: { subscriptions: SubscriptionRecord[] }) {
  return (
    <DataTable
      rows={subscriptions}
      rowKey={(s) => s.subscription_id}
      emptyContent={<span className="empty-inline">暂无历史账单</span>}
      columns={[
        {
          key: 'identity',
          label: '账单名称',
          render: (s) => <strong title={s.subscription_id}>{s.display_name || '未命名订阅'}</strong>,
        },
        {
          key: 'period',
          label: '周期与月费',
          render: (s) => (
            <div className="ar-cell-stack">
              <strong className="mono">{formatMoney(s.monthly_price, s.currency)}/月</strong>
              <span className="hf-dim mono">{archiveDayLabel(s.started_at)} → {archiveDayLabel(s.renew_at)}</span>
            </div>
          ),
        },
        {
          key: 'status',
          label: '状态',
          width: '108px',
          render: (s) => <SubscriptionStatusBadge value={s.status} />,
        },
        {
          key: 'note',
          label: '支付与说明',
          render: (s) => (
            <div className="ar-cell-stack">
              <span>{paymentMethodLabel(s.payment_method) || '—'}</span>
              {s.note ? <span className="hf-dim">{s.note}</span> : null}
            </div>
          ),
        },
      ]}
    />
  )
}

export function ServicesTable({ services, onCorrect }: { services: AssetServiceRecord[]; onCorrect: (s: AssetServiceRecord) => void }) {
  return (
    <DataTable
      rows={services}
      rowKey={(s) => s.service_id}
      emptyContent={<span className="empty-inline">暂无服务记录</span>}
      columns={[
        {
          key: 'service',
          label: '服务',
          render: (s) => (
            <div className="ar-cell-stack" title={s.service_id}>
              <strong>{s.name}</strong>
              <span className="hf-dim">{ASSET_SERVICE_TYPE_LABELS[s.service_type] ?? s.service_type}</span>
            </div>
          ),
        },
        {
          key: 'entry',
          label: '入口',
          render: (s) => <span className="mono">{s.url || (s.port ? `端口 ${s.port}` : '—')}</span>,
        },
        {
          key: 'status',
          label: '状态',
          width: '100px',
          render: (s) => (
            <State tone={s.status === 'active' ? 'ok' : 'idle'} mark="dot">
              {ASSET_SERVICE_STATUS_LABELS[s.status] ?? s.status}
            </State>
          ),
        },
        {
          key: 'correct',
          label: '',
          width: '96px',
          align: 'right',
          render: (s) => <Button variant="ghost" size="sm" onClick={() => onCorrect(s)}>更正状态</Button>,
        },
      ]}
    />
  )
}

export function DomainsTable({ domains, onCorrect }: { domains: AssetDomainRecord[]; onCorrect: (d: AssetDomainRecord) => void }) {
  return (
    <DataTable
      rows={domains}
      rowKey={(d) => d.domain_id}
      emptyContent={<span className="empty-inline">暂无域名记录</span>}
      columns={[
        {
          key: 'domain',
          label: '域名',
          render: (d) => <strong className="mono" title={d.domain_id}>{d.domain_name}</strong>,
        },
        {
          key: 'purpose',
          label: '用途',
          render: (d) => d.purpose || d.registrar || '—',
        },
        {
          key: 'status',
          label: '状态',
          width: '100px',
          render: (d) => (
            <State tone={d.status === 'active' ? 'ok' : 'idle'} mark="dot">
              {ASSET_DOMAIN_STATUS_LABELS[d.status] ?? d.status}
            </State>
          ),
        },
        {
          key: 'correct',
          label: '',
          width: '96px',
          align: 'right',
          render: (d) => <Button variant="ghost" size="sm" onClick={() => onCorrect(d)}>更正状态</Button>,
        },
      ]}
    />
  )
}

export function MonitoringHistoryTable({ vpsId, links }: { vpsId: string; links: ArchiveReview['monitoring_instance_links'] }) {
  return (
    <DataTable
      rows={links}
      rowKey={(item) => item.monitoring_instance_id}
      emptyContent={<span className="empty-inline">暂无监控关联历史</span>}
      columns={[
        {
          key: 'identity',
          label: '监控实例',
          render: (item) => (
            <Link
              className="text-link"
              title={item.monitoring_instance_id}
              to={`/monitoring/${encodeURIComponent(item.monitoring_instance_id)}?return_vps=${encodeURIComponent(vpsId)}`}
            >
              {item.display_name}
            </Link>
          ),
        },
        {
          key: 'status',
          label: '状态',
          width: '150px',
          render: (item) => `${item.lifecycle_status || '状态未知'} / ${item.monitoring_status || '—'}`,
        },
        {
          key: 'health',
          label: '历史健康',
          render: (item) => item.current_primary_issue_summary || item.current_health_status || '—',
        },
      ]}
    />
  )
}

export function TargetHistoryTable({ targets }: { targets: ArchiveReview['target_links'] }) {
  return (
    <DataTable
      rows={targets}
      rowKey={(t) => t.target_id}
      emptyContent={<span className="empty-inline">暂无入口探测关联历史</span>}
      columns={[
        {
          key: 'identity',
          label: '入口探测',
          render: (t) => <strong title={t.target_id}>{t.name || t.target_id}</strong>,
        },
        {
          key: 'status',
          label: '状态',
          width: '108px',
          render: (t) => t.run_status || '状态未知',
        },
        {
          key: 'links',
          label: '关联',
          render: (t) => (
            <span className="hf-dim">
              服务 <MonoDigits>{t.service_ids.length}</MonoDigits> · 域名 <MonoDigits>{t.domain_ids.length}</MonoDigits>
            </span>
          ),
        },
      ]}
    />
  )
}

export function ArchiveTimeline({ entries }: { entries: ArchiveTimelineEntry[] }) {
  if (entries.length === 0) {
    return <ArchiveEmpty title="暂无变更时间线" hint="续费决策、价格调整、规格快照与 IP 变更会按时间汇总在此。" />
  }
  return (
    <Spine className="ar-timeline-spine">
      {entries.map((entry) => {
        const day = archiveDayLabel(entry.time)
        const shortDay = day.length >= 10 ? day.slice(5) : day
        return (
          <SpineItem
            key={entry.key}
            time={<span title={formatDateTime(entry.time)}>{shortDay}</span>}
            tone="idle"
            trail={<span className="hf-dim">{entry.kindLabel}</span>}
          >
            <div className="ar-tl-body">
              <strong>{entry.title}</strong>
              {entry.detail ? <span className="hf-dim">{entry.detail}</span> : null}
            </div>
          </SpineItem>
        )
      })}
    </Spine>
  )
}
