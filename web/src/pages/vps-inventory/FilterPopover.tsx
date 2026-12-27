import { useEffect, useRef, useState } from 'react'

import { cx, Icon } from '../../ui'
import { Button } from '../../components/atoms'
import { FilterSelect, type FilterSelectOption } from '../../components/filters'
import type { VPSLifecycleStatus, VPSRenewalDecision } from '../../lib/types'
import { INITIAL_FILTER_STATE, LIFECYCLE_OPTIONS, RENEWAL_OPTIONS, type FilterState } from './inventoryModel'

/** Filters open beside their button instead of covering the list they narrow. Nothing applies until 应用筛选. */
export function FilterPopover({ filters, providers, usages, onApply }: {
  filters: FilterState
  providers: FilterSelectOption[]
  usages: FilterSelectOption[]
  onApply: (filters: FilterState) => void
}) {
  const [open, setOpen] = useState(false)
  const [draft, setDraft] = useState(filters)
  const root = useRef<HTMLDivElement>(null)
  const button = useRef<HTMLButtonElement>(null)
  const count = [filters.provider_id, filters.lifecycle_status, filters.usage_tag, filters.renewal_decision].filter(Boolean).length

  useEffect(() => {
    if (!open) return
    root.current?.querySelector<HTMLSelectElement>('select')?.focus()
    const outside = (event: PointerEvent) => {
      if (!root.current?.contains(event.target as Node)) setOpen(false)
    }
    const escape = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return
      setOpen(false)
      button.current?.focus()
    }
    document.addEventListener('pointerdown', outside)
    document.addEventListener('keydown', escape)
    return () => {
      document.removeEventListener('pointerdown', outside)
      document.removeEventListener('keydown', escape)
    }
  }, [open])

  function close() {
    setOpen(false)
    button.current?.focus()
  }

  return (
    <div className="inv-filter" ref={root}>
      <button
        ref={button}
        type="button"
        className={cx('btn md secondary', count > 0 && 'is-filtered')}
        aria-label="筛选"
        aria-haspopup="dialog"
        aria-expanded={open}
        onClick={() => {
          setDraft(filters)
          setOpen(!open)
        }}
      >
        <Icon name="filter" size={14} />筛选{count > 0 ? <span className="hf-count">{count}</span> : null}
      </button>
      {open ? (
        <div className="inv-filter__panel" role="dialog" aria-label="VPS 高级筛选">
          <FilterSelect label="服务商" value={draft.provider_id} options={providers} onChange={(value) => setDraft({ ...draft, provider_id: value })} />
          <FilterSelect label="用途" value={draft.usage_tag} options={usages} onChange={(value) => setDraft({ ...draft, usage_tag: value })} />
          <FilterSelect label="续费决策" value={draft.renewal_decision} options={RENEWAL_OPTIONS} onChange={(value) => setDraft({ ...draft, renewal_decision: value as VPSRenewalDecision | null })} />
          <FilterSelect label="生命周期" value={draft.lifecycle_status} options={LIFECYCLE_OPTIONS} onChange={(value) => setDraft({ ...draft, lifecycle_status: value as VPSLifecycleStatus | null })} />
          <div className="inv-filter__actions">
            <Button size="sm" variant="ghost" onClick={() => setDraft(INITIAL_FILTER_STATE)}>重置</Button>
            <Button size="sm" variant="secondary" onClick={() => { onApply(draft); close() }}>应用筛选</Button>
          </div>
        </div>
      ) : null}
    </div>
  )
}
