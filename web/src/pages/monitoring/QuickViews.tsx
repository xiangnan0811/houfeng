import { visualAttrs } from '../../ui/visualAttrs'
import { useRef, useState, type FocusEvent, type KeyboardEvent } from 'react'
import { cx, toneVar, type Tone } from '../../ui'
import { quickViewPanelId, quickViewTabId } from './monitoringListUrl'
import type { MonitoringInstanceQuickView } from './types'

export type QuickViewOption = {
  value: MonitoringInstanceQuickView
  label: string
  count?: number | undefined
  tone?: Tone | undefined
}

type Props = {
  idBase: string
  label: string
  value: MonitoringInstanceQuickView
  items: readonly QuickViewOption[]
  disabled?: boolean
  onChange: (next: MonitoringInstanceQuickView) => void
}

/** 快捷视图切换：保持 V8 紧凑胶囊观感，同时提供完整 tablist/tab 语义、锁定禁用与键盘导航。 */
export function QuickViews({ idBase, label, value, items, disabled = false, onChange }: Props) {
  const buttonRefs = useRef<Array<HTMLButtonElement | null>>([])
  const selectedIndex = items.findIndex((item) => item.value === value)
  const tabStopIndex = selectedIndex >= 0 ? selectedIndex : 0
  const [manualRover, setManualRover] = useState({ value, index: -1 })
  if (manualRover.value !== value) {
    setManualRover({ value, index: -1 })
  }
  const roverIndex = manualRover.index >= 0 ? manualRover.index : tabStopIndex
  const panelId = quickViewPanelId(idBase)

  function handleKeyDown(event: KeyboardEvent<HTMLButtonElement>, currentIndex: number) {
    if (disabled || items.length === 0) return
    let nextIndex: number
    switch (event.key) {
      case 'ArrowRight':
        nextIndex = (currentIndex + 1) % items.length
        break
      case 'ArrowLeft':
        nextIndex = (currentIndex - 1 + items.length) % items.length
        break
      case 'Home':
        nextIndex = 0
        break
      case 'End':
        nextIndex = items.length - 1
        break
      default:
        return
    }
    event.preventDefault()
    setManualRover({ value, index: nextIndex })
    buttonRefs.current[nextIndex]?.focus()
  }

  return (
    <div
      className={cx('fl-views', disabled && 'is-disabled')}
      role="tablist"
      aria-label={label}
      onBlur={(event: FocusEvent<HTMLDivElement>) => {
        const next = event.relatedTarget
        if (next instanceof Node && event.currentTarget.contains(next)) return
        setManualRover({ value, index: -1 })
      }}
    >
      {items.map((item, index) => {
        const selected = item.value === value
        const quietZero = item.value !== 'all' && item.count === 0 && !selected
        return (
          <button
            key={item.value}
            ref={(node) => {
              buttonRefs.current[index] = node
            }}
            id={quickViewTabId(idBase, item.value)}
            type="button"
            role="tab"
            aria-selected={selected}
            aria-controls={panelId}
            tabIndex={index === roverIndex ? 0 : -1}
            disabled={disabled}
            className={cx(selected && 'is-active', quietZero && 'is-zero')}
            onClick={() => {
              if (!disabled) onChange(item.value)
            }}
            onKeyDown={(event) => handleKeyDown(event, index)}
          >
            {item.tone && item.count ? <i {...visualAttrs({ background: toneVar(item.tone) })} aria-hidden="true" /> : null}
            <span>{item.label}</span>
            {item.count != null ? <span className="fl-views__count">{item.count}</span> : null}
          </button>
        )
      })}
    </div>
  )
}
