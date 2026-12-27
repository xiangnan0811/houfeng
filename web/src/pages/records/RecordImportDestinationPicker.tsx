import { useEffect, useEffectEvent, useId, useMemo, useState } from 'react'

import { Button, Select } from '../../components/atoms'
import { listMonitoringInstances, listTargets, listVPSAssets } from '../../lib/api'
import { ApiError } from '../../lib/apiRequest'
import type {
  MonitoringInstanceRecord,
  RecordSubjectKind,
  TargetRecord,
  VPSAssetRecord,
} from '../../lib/types'
import { labelOptions, RECORD_SUBJECT_KIND_LABELS } from './recordLabels'
import './RecordSearch.css'

export type RecordImportCatalog = {
  kind: RecordSubjectKind
  ids: readonly string[]
}

type CatalogSubject = {
  id: string
  label: string
  detail: string
}

type CatalogStatus = 'idle' | 'loading' | 'ready' | 'empty' | 'unreadable' | 'error'

type CatalogPage = {
  identity: object
  status: Exclude<CatalogStatus, 'idle' | 'loading'>
  message: string | null
  items: CatalogSubject[]
}

type RecordImportDestinationPickerProps = {
  disabled: boolean
  kind: RecordSubjectKind | ''
  subjectId: string
  onKindChange: (kind: RecordSubjectKind | '') => void
  onSubjectChange: (subject: { id: string; label: string } | null) => void
  onCatalogChange: (catalog: RecordImportCatalog | null) => void
  notice?: string
}

function named(value: string | undefined, fallback: string): string {
  const trimmed = value?.trim() ?? ''
  return trimmed || fallback
}

function vpsSubject(record: VPSAssetRecord): CatalogSubject {
  return {
    id: record.vps_id,
    label: named(record.display_name, '未命名 VPS'),
    detail: [record.provider_name, record.region].filter(Boolean).join(' · '),
  }
}

function instanceSubject(record: MonitoringInstanceRecord): CatalogSubject {
  return {
    id: record.monitoring_instance_id,
    label: named(record.display_name, '未命名监控实例'),
    detail: [record.provider, record.region].filter(Boolean).join(' · '),
  }
}

function targetSubject(record: TargetRecord): CatalogSubject {
  return {
    id: record.target_id,
    label: named(record.name, '未命名探测目标'),
    detail: named(record.host, ''),
  }
}

function emptyCatalogMessage(kind: RecordSubjectKind): string {
  if (kind === 'vps') return '暂无 VPS。'
  if (kind === 'monitoring_instance') return '暂无监控实例。'
  return '暂无探测目标。'
}

async function loadSubjects(kind: RecordSubjectKind): Promise<CatalogSubject[]> {
  if (kind === 'vps') return (await listVPSAssets()).map(vpsSubject)
  if (kind === 'monitoring_instance') return (await listMonitoringInstances()).map(instanceSubject)
  return (await listTargets()).map(targetSubject)
}

function describeCatalogFailure(error: unknown): { status: 'unreadable' | 'error'; message: string } {
  if (error instanceof ApiError && (error.status === 404 || error.status === 403)) {
    return { status: 'unreadable', message: '这些资产无法读取。' }
  }
  return { status: 'error', message: '无法读取资产，请重试' }
}

function optionLabel(item: CatalogSubject, items: readonly CatalogSubject[]): string {
  const duplicated = items.some((other) => other.id !== item.id && other.label === item.label)
  return duplicated ? `${item.label}（${item.id}）` : item.label
}

function parseKind(value: string): RecordSubjectKind | '' {
  if (value === 'vps' || value === 'monitoring_instance' || value === 'target') return value
  return ''
}

export function RecordImportDestinationPicker({
  disabled,
  kind,
  subjectId,
  onKindChange,
  onSubjectChange,
  onCatalogChange,
  notice = '归档内所有记录将关联此主体。',
}: RecordImportDestinationPickerProps) {
  const noticeId = useId()
  const [attempt, setAttempt] = useState(0)
  const [page, setPage] = useState<CatalogPage | null>(null)
  const identity = useMemo(() => ({ kind, attempt }), [kind, attempt])
  const visible = page?.identity === identity ? page : null
  const status: CatalogStatus = !kind ? 'idle' : visible ? visible.status : 'loading'
  const items = visible?.items ?? []
  const selected = items.find((item) => item.id === subjectId) ?? null

  // Each kind transition and retry gets a distinct identity, including A → B → A.
  useEffect(() => {
    if (!kind) return undefined
    const requestedKind = kind
    const requestedIdentity = identity
    let active = true
    void loadSubjects(requestedKind)
      .then((next) => {
        if (!active) return
        setPage({
          identity: requestedIdentity,
          status: next.length === 0 ? 'empty' : 'ready',
          message: next.length === 0 ? emptyCatalogMessage(requestedKind) : null,
          items: next,
        })
      })
      .catch((error: unknown) => {
        if (!active) return
        const failure = describeCatalogFailure(error)
        setPage({
          identity: requestedIdentity,
          status: failure.status,
          message: failure.message,
          items: [],
        })
      })
    return () => {
      active = false
    }
  }, [kind, identity])

  const reportCatalog = useEffectEvent(onCatalogChange)

  useEffect(() => {
    reportCatalog(visible?.status === 'ready' && kind !== ''
      ? { kind, ids: visible.items.map((item) => item.id) }
      : null)
  }, [visible, kind])

  const retry = <Button size="sm" variant="secondary" disabled={disabled} onClick={() => { onCatalogChange(null); setAttempt((value) => value + 1) }}>重试</Button>

  return (
    <div className="rs-dest">
      <Select
        label="主体类型"
        aria-describedby={noticeId}
        value={kind}
        disabled={disabled}
        onChange={(event) => onKindChange(parseKind(event.target.value))}
      >
        <option value="">请选择主体类型</option>
        {labelOptions(RECORD_SUBJECT_KIND_LABELS).map((option) => (
          <option key={option.value} value={option.value}>{option.label}</option>
        ))}
      </Select>
      {status === 'unreadable' || status === 'error' ? (
        <div className="rs-dest__state is-error" role="alert"><span>{visible?.message}</span>{retry}</div>
      ) : status === 'empty' ? (
        <p className="rs-dest__state">{visible?.message}</p>
      ) : (
        <Select
          label="目标主体"
          aria-describedby={noticeId}
          aria-busy={status === 'loading' || undefined}
          value={selected ? selected.id : ''}
          disabled={disabled || status !== 'ready'}
          onChange={(event) => {
            const id = event.target.value
            if (!id) {
              onSubjectChange(null)
              return
            }
            const match = items.find((item) => item.id === id)
            if (!match) return
            onSubjectChange({ id: match.id, label: match.label })
          }}
        >
          <option value="">{status === 'loading' ? '正在读取…' : status === 'idle' ? '先选择主体类型' : '请选择对象'}</option>
          {items.map((item) => (
            <option key={item.id} value={item.id}>{optionLabel(item, items)}</option>
          ))}
        </Select>
      )}
      <p id={noticeId} className="rs-dest__note">{selected ? <><strong>{selected.label}</strong>{selected.detail ? <span>{selected.detail}</span> : null}<code>{selected.id}</code></> : notice}</p>
    </div>
  )
}
