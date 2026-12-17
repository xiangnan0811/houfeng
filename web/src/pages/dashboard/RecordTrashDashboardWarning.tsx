import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'

import { Timestamp } from '../../components/atoms'
import { capabilityFlagsForSession, managementAccessForSession } from '../../lib/auth-client'
import { useAuth } from '../../lib/auth-context'
import { getRecordTrashPolicy } from '../../lib/recordTrashPolicyApi'
import type { RecordTrashPolicyStatus } from '../../lib/types'
import { recordTrashDashboardAttention } from '../records/trash/recordTrashPresentation'
import { recordTrashPagePath } from '../records/trash/recordTrashRoutes'

/**
 * 工作台回收站提醒：只有可管理回收站的账号、记录平台开启、自动清理已启用、
 * 宽限期内仍有到期或超容量记录时显示。不阻断任何操作；读取失败时静默不显示。
 * 时间与紧急程度只来自这些记录自己的最早清理时间，且只在自动清理正在运行时显示；暂停时只提示数量。
 */
export function RecordTrashDashboardWarning() {
  const auth = useAuth()
  const eligible = managementAccessForSession(auth) && capabilityFlagsForSession(auth).records
  // 读取时刻与状态一起保存，渲染时不读取时钟。
  const [reading, setReading] = useState<{ status: RecordTrashPolicyStatus; readAt: number } | null>(null)

  useEffect(() => {
    if (!eligible) return
    const controller = new AbortController()
    getRecordTrashPolicy({ signal: controller.signal })
      .then((status) => setReading({ status, readAt: Date.now() }))
      .catch(() => {
        // 提醒是辅助信息：读取失败不在工作台制造错误，设置页与回收站页会如实显示。
      })
    return () => controller.abort()
  }, [eligible])

  if (!eligible || !reading) return null
  const attention = recordTrashDashboardAttention(reading.status, reading.readAt)
  if (!attention) return null
  const tone = attention.urgency === 'imminent' ? 'danger' : 'warn'

  return (
    <div className={`inline-alert ${tone} record-trash-dashboard-warning`} role="status" data-testid="record-trash-dashboard-warning">
      <span>
        回收站有 {attention.attention_count} 条已到期或超出容量的记录仍在宽限期内
        {attention.cleanup_at ? (
          <>，最早 <Timestamp value={attention.cleanup_at} mode="both" /> 起可能被自动永久删除</>
        ) : null}
        {attention.urgency === 'imminent' ? '（24 小时内）' : attention.urgency === 'soon' ? '（7 天内）' : ''}
        {attention.active ? '' : '；自动清理当前暂停，暂不删除，也不给出清理时间'}。
      </span>
      <Link className="text-link" to={recordTrashPagePath({ filter: 'grace' })}>查看回收站</Link>
    </div>
  )
}
