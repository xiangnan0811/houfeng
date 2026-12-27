import { Notice } from '../../ui'

import { Button } from '../../components/atoms'
import type { VPSVersionConflictState } from './vpsManagementHelpers'

export function VPSVersionConflictBanner({ conflict, onLoadLatest, loading = false }: { conflict: VPSVersionConflictState; onLoadLatest: () => void; loading?: boolean }) {
  return (
    <div className="as-conflict">
      <Notice tone={conflict.loaded ? 'notice' : 'alert'} action={conflict.loaded ? undefined : <Button size="sm" variant="secondary" onClick={onLoadLatest} disabled={loading}>{loading ? '正在加载最新版本' : '加载最新版本'}</Button>}>
        {conflict.loaded ? '已加载最新版本，保留你改过的字段，其余换成最新值。' : 'VPS 已被其他操作更新。请先加载最新版本，草稿会保留。'}
      </Notice>
      {conflict.compare.length > 0 ? (
        <table>
          <thead><tr><th>字段</th><th>你的草稿（将保存）</th><th>最新值</th></tr></thead>
          <tbody>{conflict.compare.map((row) => <tr key={row.field}><th scope="row">{row.field}</th><td>{row.yours || '（空）'}</td><td>{row.latest || '（空）'}</td></tr>)}</tbody>
        </table>
      ) : null}
    </div>
  )
}
