import type { EvidenceSnapshotRead } from '../../lib/types'
import type { Tone } from '../../ui'
import { decodeMonitoringEvidenceReadModel } from './evidence/evidenceReadModels'

export type EvidenceMiniInfo = {
  title: string
  kind: string
  windowLabel: string
  series: Array<number | null>
  tone: Tone
  partial: boolean
}

const pad2 = (n: number) => String(n).padStart(2, '0')

export function formatShortStamp(iso?: string | null): string {
  if (!iso) return '—'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const now = new Date()
  const hm = `${pad2(d.getHours())}:${pad2(d.getMinutes())}`
  if (d.getFullYear() === now.getFullYear() && d.getMonth() === now.getMonth() && d.getDate() === now.getDate()) return hm
  if (d.getFullYear() === now.getFullYear()) return `${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${hm}`
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}`
}

export function formatFullStamp(iso?: string | null): string {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return `${d.getFullYear()}/${pad2(d.getMonth() + 1)}/${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}:${pad2(d.getSeconds())}`
}

export function resolveAuthorLabel(authorId: string | null | undefined, lookup: ReadonlyMap<string, string>): string {
  if (!authorId) return '未知'
  const mapped = lookup.get(authorId)?.trim()
  if (mapped) return mapped
  if (/^usr_[a-f0-9]{12,}$/i.test(authorId)) return `成员 ${authorId.slice(4, 10)}`
  return authorId
}

export function formatRelativeTime(iso?: string | null): string {
  if (!iso) return '—'
  const ms = Date.parse(iso)
  if (!Number.isFinite(ms)) return '—'
  const diffMin = Math.max(0, Math.floor((Date.now() - ms) / 60_000))
  if (diffMin < 1) return '刚刚'
  if (diffMin < 60) return `${diffMin} 分钟前`
  const diffH = Math.floor(diffMin / 60)
  if (diffH < 24) return `${diffH} 小时前`
  const diffD = Math.floor(diffH / 24)
  if (diffD < 30) return `${diffD} 天前`
  return formatShortStamp(iso)
}

export function extractEvidenceMini(snapshot: EvidenceSnapshotRead): EvidenceMiniInfo {
  const version = snapshot.kind === 'monitoring.host' && snapshot.schema_version === 1 && snapshot.renderer_version === 'monitoring_host_v1'
    ? 'monitoring_host_read_model/v1'
    : snapshot.kind === 'monitoring.probe' && snapshot.schema_version === 2 && snapshot.renderer_version === 'monitoring_probe_v2'
      ? 'monitoring_probe_read_model/v1'
      : null
  const buckets = version ? decodeMonitoringEvidenceReadModel(snapshot.read_model, version)?.buckets ?? [] : []
  let series: Array<number | null> = []
  let tone: Tone = 'ok'

  if (buckets.length >= 2) {
    const firstMetricName = buckets.flatMap((b) => b.metrics ?? []).find((m) => typeof m.name === 'string')?.name
    if (firstMetricName) {
      series = buckets.map((b) => {
        const m = b.metrics?.find((item) => item.name === firstMetricName)
        if (!m) return null
        const v = m.average ?? m.max ?? m.min ?? m.p95 ?? null
        return typeof v === 'number' && Number.isFinite(v) ? v : null
      })
      const known = series.filter((v): v is number => v != null)
      if (firstMetricName === 'cpu_usage_pct' || firstMetricName === 'disk_used_pct' || firstMetricName === 'mem_used_pct') {
        const peak = known.length ? Math.max(...known) : 0
        if (peak >= 90) tone = 'critical'
        else if (peak >= 80) tone = 'alert'
      } else if (firstMetricName === 'latency_ms') {
        const peak = known.length ? Math.max(...known) : 0
        if (peak >= 350) tone = 'alert'
      }
    }
  }

  const start = snapshot.actual_window?.start ?? snapshot.requested_window?.start
  const end = snapshot.actual_window?.end ?? snapshot.requested_window?.end
  const windowLabel = start && end
    ? `${formatShortStamp(start)}–${formatShortStamp(end).slice(-5)}`
    : formatShortStamp(snapshot.captured_at)

  return {
    title: snapshot.title,
    kind: snapshot.kind,
    windowLabel,
    series: series.filter((v) => v != null).length >= 2 ? series : [],
    tone,
    partial: Boolean(snapshot.quality?.partial),
  }
}
