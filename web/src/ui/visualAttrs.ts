import type { CSSProperties } from 'react'
import { encodeMeasurement } from './geometryEncoding'

export const nativeMeasurements = typeof CSS !== 'undefined' && CSS.supports?.('left', 'attr(data-left type(<length-percentage>), auto)')

// Only numeric measurements and palette names cross the DOM boundary. The
// stylesheet owns their interpretation; strings never become CSS declarations.
const names: Record<string, string> = {
  '--tone': 'tone', '--ink': 'ink', '--slot-color': 'slot', '--lane': 'lane',
  '--days': 'days', '--at': 'at', '--near': 'near', '--i': 'index', '--share': 'share', '--cols': 'cols',
  minWidth: 'min-width', maxHeight: 'max-height', flexGrow: 'grow',
  marginLeft: 'gap-left', fontSize: 'size', fontWeight: 'weight', textAlign: 'align',
  gridColumn: 'column', borderColor: 'stroke',
}
const lengths: Record<string, true> = {left:true, right:true, top:true, bottom:true, height:true, width:true, minWidth:true, maxHeight:true}

export function visualAttrs(values: CSSProperties | undefined | false | '' | null) {
  if (!values) return undefined
  const attrs: Record<string, string | number> = {}
  for (const [key, raw] of Object.entries(values)) {
    if (raw == null) continue
    const name = names[key] ?? key
    if (typeof raw === 'number') {
      if (Number.isFinite(raw)) attrs['data-' + name] = lengths[key] ? `${raw}px` : raw
    } else if (typeof raw === 'string') {
      const token = /^var\(--([a-z0-9-]+)\)$/.exec(raw)
      attrs['data-' + name] = (name === 'tone' ? token?.[1]?.replace(/^t-/, '') : token?.[1]) ?? raw
    }
    if (!nativeMeasurements) {
      const value = attrs['data-' + name]
      const encoded = value == null ? undefined : encodeMeasurement(name, value)
      if (encoded) attrs['data-g-' + encoded.channel] = encoded.tokens
    }
  }
  return attrs
}
