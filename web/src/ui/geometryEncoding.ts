// The browser and the Vite stylesheet generator share the same measurement vocabulary.
export const measurements = {
  left: 'left', right: 'right', top: 'top', bottom: 'bottom', width: 'width', height: 'height',
  'min-width': 'min-width', 'max-height': 'max-height', transform: 'transform',
  grow: 'flex-grow', flex: 'flex', order: 'order', opacity: 'opacity', 'gap-left': 'margin-left',
  cols: '--cols', index: '--i', days: '--days', at: '--at', near: '--near', lane: '--lane', share: '--share',
} as const

// Each axis is independent. A menu can set left, top, min-width and max-height together.
export const channels = {
  x: ['left', 'transform', 'at', 'days', 'index', 'order', 'flex', 'grow', 'cols', 'share', 'gap-left'],
  y: ['top', 'bottom', 'near', 'lane'],
  w: ['width', 'min-width', 'right'],
  h: ['height', 'max-height', 'opacity'],
} as const satisfies Record<string, readonly (keyof typeof measurements)[]>
const channelFor = new Map<string, string>(Object.entries(channels).flatMap(([key, names]) =>
  names.map(name => [name, key] as const)))

// Four fractional digits preserve small shares. Leading digits are sparse, including for large counts.
export const places = 'abcdefghijklmnopqrst'
export const decimals = 4

export function encodeMeasurement(name: string, raw: string | number) {
  const channel = channelFor.get(name)
  if (!channel) return undefined
  let unit = name === 'gap-left' ? 'px' : 'number'
  let value = raw
  if (typeof raw === 'string') {
    const plain = /^(-?[\d.e+-]+)(px|%)$/.exec(raw)
    const inset = /^calc\(([\d.e+-]+)% - ([12])px\)$/.exec(raw)
    const clamp = /^clamp\(40px, ([\d.e+-]+)%, calc\(100% - 40px\)\)$/.exec(raw)
    const shift = /^translateX\(([\d.e+-]+)px\)$/.exec(raw)
    if (plain) { value = plain[1]!; unit = plain[2] === '%' ? 'pct' : 'px' }
    else if (inset) { value = inset[1]!; unit = `inset${inset[2]}` }
    else if (clamp) { value = clamp[1]!; unit = 'clamp' }
    else if (shift) { value = shift[1]!; unit = 'shift' }
    else return undefined
  }
  const n = Number(value)
  if (!Number.isFinite(n)) return undefined
  const digits = Math.abs(n).toFixed(decimals).replace('.', '')
  if (digits.length > places.length || digits.includes('e')) return undefined
  let result = n < 0 ? `${unit} neg` : unit
  for (let i = 0; i < digits.length; i++) {
    const digit = digits[digits.length - 1 - i]
    if (digit !== '0') result += ` ${places[i]}${digit}`
  }
  return { channel, tokens: `${name}-${result}` }
}
