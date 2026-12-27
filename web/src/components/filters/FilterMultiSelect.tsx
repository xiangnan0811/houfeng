import { visualAttrs } from '../../ui/visualAttrs'
import { useEffect, useId, useLayoutEffect, useRef, useState, type CSSProperties, type KeyboardEvent } from 'react'
import { createPortal } from 'react-dom'

export type FilterMultiSelectOption = {
  value: string
  label: string
}

export type FilterMultiSelectProps = {
  label: string
  values: string[]
  options: ReadonlyArray<FilterMultiSelectOption>
  onChange: (values: string[]) => void
  /** Optional label for the empty-options message. */
  emptyLabel?: string
  className?: string
  disabled?: boolean
}

export function FilterMultiSelect({
  label,
  values,
  options,
  onChange,
  emptyLabel = '暂无可选项',
  className = '',
  disabled,
}: FilterMultiSelectProps) {
  const [open, setOpen] = useState(false)
  const [place, setPlace] = useState<CSSProperties>({})
  const wrapperRef = useRef<HTMLDivElement | null>(null)
  const triggerRef = useRef<HTMLButtonElement | null>(null)
  const popoverRef = useRef<HTMLDivElement | null>(null)
  const baseId = useId()
  const labelId = `${baseId}-label`
  const summaryId = `${baseId}-summary`
  const popoverId = `${baseId}-popover`

  useLayoutEffect(() => {
    if (!open || !wrapperRef.current || !popoverRef.current) return
    const box = wrapperRef.current.getBoundingClientRect()
    const pop = popoverRef.current.getBoundingClientRect()
    const width = Math.max(pop.width, Math.max(210, box.width))
    const maxH = Math.min(320, Math.max(120, window.innerHeight - 16))
    const height = Math.min(pop.height || 160, maxH)
    const spaceBelow = window.innerHeight - box.bottom - 14
    const spaceAbove = box.top - 14
    const below = spaceBelow >= height || spaceBelow >= spaceAbove
    const top = below ? Math.min(box.bottom + 6, window.innerHeight - height - 8) : Math.max(8, box.top - 6 - height)
    const availH = below ? Math.max(120, window.innerHeight - top - 8) : Math.max(120, box.top - 14)
    const left = Math.max(8, Math.min(window.innerWidth - width - 8, box.left))
    setPlace({ top: Math.max(8, top), left, minWidth: Math.max(210, Math.round(box.width)), maxHeight: Math.min(maxH, availH) })
  }, [open, options.length])

  useEffect(() => {
    if (!open) return
    function handleClickOutside(event: MouseEvent) {
      const target = event.target as Node | null
      if (target && !wrapperRef.current?.contains(target) && !popoverRef.current?.contains(target)) {
        setOpen(false)
      }
    }
    function handleScroll(event: Event) {
      const target = event.target as Node | null
      if (target && popoverRef.current?.contains(target)) return
      setOpen(false)
    }
    const handleResize = () => setOpen(false)
    document.addEventListener('mousedown', handleClickOutside)
    document.addEventListener('scroll', handleScroll, true)
    window.addEventListener('resize', handleResize)
    return () => {
      document.removeEventListener('mousedown', handleClickOutside)
      document.removeEventListener('scroll', handleScroll, true)
      window.removeEventListener('resize', handleResize)
    }
  }, [open])

  function toggleValue(value: string) {
    if (values.includes(value)) {
      onChange(values.filter((item) => item !== value))
    } else {
      onChange([...values, value])
    }
  }

  function handlePopoverKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    if (event.key !== 'Escape') return
    event.preventDefault()
    event.stopPropagation()
    setOpen(false)
    triggerRef.current?.focus()
  }

  const classes = ['filter-multiselect', open && 'is-open', values.length > 0 && 'is-filtered', className].filter(Boolean).join(' ')
  const summary = values.length === 0 ? '全部' : `已选 ${values.length}`

  // 与 FilterSearchSelect 一致：按钮名称同时包含可见维度名与当前摘要（如“标签 全部”）。
  return (
    <div className={classes} ref={wrapperRef}>
      <span className="filter-multiselect__label" id={labelId}>{label}</span>
      <button
        ref={triggerRef}
        type="button"
        className="filter-multiselect__trigger"

        aria-expanded={open}
        aria-controls={open ? popoverId : undefined}
        aria-labelledby={`${labelId} ${summaryId}`}
        disabled={disabled}
        onClick={() => setOpen((current) => !current)}
        onKeyDown={(event) => {
          if (event.key === 'ArrowDown' && !open) {
            event.preventDefault()
            setOpen(true)
            requestAnimationFrame(() => popoverRef.current?.querySelector<HTMLInputElement>('input[type="checkbox"]')?.focus())
          } else if (event.key === 'Escape' && open) {
            event.preventDefault()
            event.stopPropagation()
            setOpen(false)
          }
        }}
      >
        <span id={summaryId}>{summary}</span>
      </button>
      {open ? createPortal(
        <div
          ref={popoverRef}
          id={popoverId}
          className="filter-multiselect__popover is-portal"
          role="group"
          aria-labelledby={labelId}
          {...visualAttrs(place)}
          onKeyDown={handlePopoverKeyDown}
        >
          {options.length === 0 ? (
            <p className="filter-multiselect__empty">{emptyLabel}</p>
          ) : (
            options.map((option) => {
              const checked = values.includes(option.value)
              return (
                <label key={option.value} className="filter-multiselect__option">
                  <input
                    type="checkbox"
                    checked={checked}
                    onChange={() => toggleValue(option.value)}
                  />
                  <span>{option.label}</span>
                </label>
              )
            })
          )}
        </div>,
        document.body,
      ) : null}
    </div>
  )
}
