import { useId, useMemo, useState } from 'react'
import { Icon } from '../../ui'

import { Button, Select } from '../../components/atoms'
import { PageState } from '../../components/PageState'
import { ApiError } from '../../lib/apiRequest'
import {
  createRecordExport,
  downloadRecordExportContent,
  previewRecordExport,
} from '../../lib/recordsApi'
import type { RecordExportKind, RecordExportPreview } from '../../lib/types'
import { clockOf } from './recordSearchPresentation'

type ExportSurface = 'form' | 'revoked' | 'deleted'

const FORMATS: { kind: RecordExportKind; ext: string; label: string; use: string; evidence?: boolean }[] = [
  { kind: 'markdown', ext: 'MD', label: 'Markdown', use: '编辑或迁移到其他工具' },
  { kind: 'pdf', ext: 'PDF', label: 'PDF 派生展示', use: '阅读与分享' },
  { kind: 'archive', ext: 'ZIP', label: '机器归档 ZIP', use: '可再次导入候风' },
  { kind: 'comparison_json', ext: 'JSON', label: '比较结果 JSON', use: '横向比较的结论', evidence: true },
  { kind: 'evidence_json', ext: 'JSON', label: '证据 JSON', use: '单份证据快照', evidence: true },
]
const MATERIAL_LABELS: Record<string, string> = { evidence: '证据', attachment: '附件' }
const fileSize = (bytes: number) => bytes < 1000 ? `${bytes} B` : bytes < 1_000_000 ? `${(bytes / 1000).toFixed(1)} KB` : `${(bytes / 1_000_000).toFixed(1)} MB`

type RecordExportPanelProps = {
  recordId: string
  revisionId?: string
  snapshotIds?: readonly string[]
  recordLabel?: string
}

function describeExportFailure(error: unknown, hadPreview: boolean): string {
  if (error instanceof ApiError) {
    if (error.code === 'export_lease_revoked') return '下载租约已撤销，停止继续读取。'
    if (error.code === 'resource_not_found') {
      return hadPreview ? '导出目标已删除，当前预览已失效。' : '导出未开放或无权访问该材料。'
    }
    if (error.code === 'export_inventory_drift') return '导出清单已变化，请重新预览。'
    return error.message
  }
  if (error instanceof Error) return error.message
  return '导出失败'
}

function exportSurfaceFor(error: unknown, hadPreview: boolean): ExportSurface | null {
  if (!(error instanceof ApiError)) return null
  if (error.code === 'export_lease_revoked') return 'revoked'
  if (error.code === 'resource_not_found' && hadPreview) return 'deleted'
  return null
}

/** Remount with `key={recordId}` when the target record changes so preview state cannot leak. */
export function RecordExportPanel({ recordId, revisionId, snapshotIds = [], recordLabel }: RecordExportPanelProps) {
  const comparisonSnapshots = useMemo(
    () => snapshotIds.filter((id) => id.startsWith('evs_')),
    [snapshotIds],
  )
  const groupName = useId()
  const [kind, setKind] = useState<RecordExportKind>('markdown')
  const [snapshotId, setSnapshotId] = useState(comparisonSnapshots[0] ?? '')
  const [preview, setPreview] = useState<RecordExportPreview | null>(null)
  const [busy, setBusy] = useState(false)
  const [message, setMessage] = useState('')
  const [surface, setSurface] = useState<ExportSurface>('form')

  function runPreview() {
    setBusy(true)
    setMessage('')
    void previewRecordExport({
      record_id: recordId,
      ...(revisionId ? { revision_id: revisionId } : {}),
      export_kind: kind,
      export_mode: 'safe',
      ...((kind === 'comparison_json' || kind === 'evidence_json' || kind === 'archive') && snapshotId
        ? { snapshot_id: snapshotId }
        : {}),
    }, crypto.randomUUID())
      .then((next) => {
        setPreview(next)
        if (next.unavailable.length > 0) {
          setMessage(`有 ${next.unavailable.length} 项材料不可用，已按名称列出。`)
        }
      })
      .catch((error: unknown) => {
        const next = exportSurfaceFor(error, preview != null)
        if (next) {
          setSurface(next)
          setPreview(null)
          return
        }
        setMessage(describeExportFailure(error, preview != null))
      })
      .finally(() => setBusy(false))
  }

  function runDownload() {
    if (!preview) return
    setBusy(true)
    setMessage('正在生成导出文件…')
    void createRecordExport({
      preview_id: preview.preview_id,
      preview_token: preview.preview_token,
      inventory_digest: preview.inventory_digest,
    }, crypto.randomUUID())
      .then((created) => downloadRecordExportContent(created.export_id))
      .then((blob) => {
        const file = preview.expected_files[0]
        const url = URL.createObjectURL(blob)
        const link = document.createElement('a')
        link.href = url
        link.download = file?.name ?? 'record-export'
        link.click()
        URL.revokeObjectURL(url)
        setMessage('')
      })
      .catch((error: unknown) => {
        const next = exportSurfaceFor(error, true)
        if (next) {
          setSurface(next)
          setPreview(null)
          return
        }
        setMessage(describeExportFailure(error, true))
      })
      .finally(() => setBusy(false))
  }

  if (surface === 'revoked') {
    return (
      <section className="rs-tool" aria-label="记录导出">
        <PageState kind="empty" title="导出访问已撤销" description="下载租约已撤销，停止继续读取。" />
      </section>
    )
  }
  if (surface === 'deleted') {
    return (
      <section className="rs-tool" aria-label="记录导出">
        <PageState kind="empty" title="导出目标已删除" description="当前预览已失效，记录或导出材料已不存在。" />
      </section>
    )
  }

  const needsSnapshot = kind === 'comparison_json' || kind === 'evidence_json' || (kind === 'archive' && comparisonSnapshots.length > 0)
  const formats = FORMATS.filter((format) => !format.evidence || comparisonSnapshots.length > 0)

  return (
    <section className="rs-tool" aria-label="记录导出">
      {recordLabel ? <p className="rs-tool__target hf-clip" title={recordLabel}>{recordLabel}</p> : null}
      <fieldset className="rs-formats" disabled={busy}>
        <legend className="visually-hidden">导出类型</legend>
        {formats.map((format) => (
          <label key={format.kind}>
            <input type="radio" name={groupName} className="visually-hidden" checked={kind === format.kind}
              onChange={() => { setKind(format.kind); setPreview(null); setMessage('') }} />
            <b>{format.ext}</b><span>{format.label}<small>{format.use}</small></span>
          </label>
        ))}
      </fieldset>
      {needsSnapshot ? (
        <Select
          label="证据快照"
          value={snapshotId}
          disabled={busy}
          onChange={(event) => {
            setSnapshotId(event.target.value)
            setPreview(null)
            setMessage('')
          }}
        >
          {comparisonSnapshots.map((id) => (
            <option key={id} value={id}>{id}</option>
          ))}
        </Select>
      ) : null}
      {preview ? (
        <div className="rs-files">
          {preview.expected_files.map((file) => (
            <div key={file.name}><Icon name="download" size={18} /><strong>{file.name}</strong><span title={`${file.byte_size} 字节`}>{fileSize(file.byte_size)}</span><small>{clockOf(preview.expires_at)} 前有效</small></div>
          ))}
          {preview.unavailable.length ? (
            <ul aria-label="不可用材料">
              {preview.unavailable.map((item) => (
                <li key={`${item.kind}-${item.id}`}><Icon name="unlink" size={13} /><span title={item.id}>{MATERIAL_LABELS[item.kind] ?? item.kind} <code>{item.id}</code></span><em>{item.reason}</em></li>
              ))}
            </ul>
          ) : null}
        </div>
      ) : null}
      <div className="rs-tool__foot">
        {message ? <p role="status">{message}</p> : null}
        <Button variant={preview ? 'ghost' : 'primary'} disabled={busy} onClick={runPreview}>{busy && !preview ? '正在生成预览…' : preview ? '重新预览' : '预览导出'}</Button>
        {preview ? <Button disabled={busy} onClick={runDownload}><Icon name="download" size={15} />下载</Button> : null}
      </div>
    </section>
  )
}
