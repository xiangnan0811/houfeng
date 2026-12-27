import type { ReactNode } from 'react'
import { Icon, State, type IconName, type Tone } from '../../ui'
import './VPSDialogs.css'

/** 一个关联对象：名称与状态一行，事实两列，操作留在右上角。 */
export function VPSObjectCard({ icon, name, mono, tone, status, sub, actions, children, id }: {
  icon: IconName
  name: ReactNode
  mono?: boolean
  tone: Tone
  status: ReactNode
  sub?: ReactNode
  actions?: ReactNode
  children?: ReactNode
  id?: string
}) {
  return (
    <li className="as-object" title={id}>
      <Icon name={icon} size={18} />
      <div className="as-object__head">
        <h4 className={mono ? 'mono' : undefined}>{name}</h4>
        <State tone={tone}>{status}</State>
        {sub ? <span className="as-object__sub">{sub}</span> : null}
        {actions ? <div className="as-object__do">{actions}</div> : null}
      </div>
      {children}
    </li>
  )
}
