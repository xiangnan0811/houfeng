import { visualAttrs } from '../../ui/visualAttrs'
import type { CSSProperties } from 'react'

import type { InventoryOverview, OverviewCount } from './inventoryOverview'

/** One dimension as one bar: the parts always add up to the list, the legend carries the numbers. Renewal dates live on the time axis above. */
function Shares({ title, items }: { title: string; items: OverviewCount[] }) {
  const sum = items.reduce((total, item) => total + item.count, 0) || 1
  return (
    <section className="inv-shares" aria-labelledby={`vps-overview-${title}`}>
      <h3 id={`vps-overview-${title}`}>{title}</h3>
      <div className="inv-shares__bar" aria-hidden="true">{items.map((item, index) => <i key={item.key} {...visualAttrs({ '--share': item.count / sum, '--ink': ink(item, index) } as CSSProperties)} />)}</div>
      <dl>
        {items.map((item, index) => (
          <div key={item.key} {...visualAttrs({ '--ink': ink(item, index) } as CSSProperties)}><dt title={item.label}>{item.label.split(' / ')[0]}</dt><dd>{item.count}</dd></div>
        ))}
      </dl>
    </section>
  )
}
const ink = (item: OverviewCount, index: number) => item.key === 'aggregate:rest' ? 'var(--line-2)' : `var(--chart-${index % 6 + 1})`

export function VPSInventoryOverview({ overview, notice }: { overview: InventoryOverview; notice: string | null }) {
  return (
    <div className="inv-overview">
      <header><h2>构成</h2><p>选一台机器查看详情</p></header>
      {notice ? <p className="inv-overview__notice">{notice}</p> : null}
      <Shares title="续费意向" items={overview.renewalDecisions} />
      <Shares title="服务商" items={overview.providers} />
      <Shares title="地区" items={overview.regions} />
      <Shares title="用途" items={overview.usages} />
    </div>
  )
}
