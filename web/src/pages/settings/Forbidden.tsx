import { Panel } from '../../ui'

const COPY = {
  access: ['无权管理用户与权限', '当前账号没有用户与权限管理能力。'],
  deployment: ['无权查看部署配置', '当前账号没有部署配置查看能力。'],
  diagnostics: ['无权查看运行诊断', '只有当前有效的主管理员可以查看 Center 运行状态。'],
  backup: ['无权管理备份', '只有当前有效的主管理员可以查看备份状态、修改策略和下载备份。'],
  'record-trash': ['无权管理回收站策略', '只有当前有效的主管理员可以查看和修改回收站保留规则。'],
} as const
export type RestrictedKind = keyof typeof COPY

export function Forbidden({ kind }: { kind: RestrictedKind }) {
  return <Panel title={COPY[kind][0]}><p className="st-foot">{COPY[kind][1]}</p></Panel>
}
