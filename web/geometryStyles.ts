import { channels, decimals, measurements, places } from './src/ui/geometryEncoding.ts'

/** Build-time constants only. Each axis can be updated without changing any other axis. */
export function geometryStyles() {
  const rules: string[] = []
  for (const [axis, fields] of Object.entries(channels)) {
    const attr = `data-g-${axis}`
    const match = (token: string) => `[${attr}~="${token}"]`
    const prefix = `--g${axis}`
    const components = Array.from(places, place => prefix + place)
    // Reset every position: a chart nested in another chart must not inherit digits.
    const reset = components.map(key => `${key}:initial;`).join('')
    const sum = components.map(key => `var(${key},0)`).join(' + ')
    const value = `var(${prefix}-value)`
    rules.push(`[${attr}]{${reset}${prefix}-sign:1;${prefix}-value:calc((${sum}) * var(${prefix}-sign) / ${10 ** decimals})}`)
    rules.push(`${match('neg')}{${prefix}-sign:-1}`)
    components.forEach((component, i) => {
      for (let digit = 1; digit <= 9; digit++) {
        rules.push(`${match(places[i] + String(digit))}{${component}:${digit * 10 ** i}}`)
      }
    })
    for (const name of fields) {
      const put = (unit: string, expr: string) => rules.push(`${match(`${name}-${unit}`)}{${measurements[name]}:${expr}}`)
      if (['left', 'right', 'width', 'height', 'bottom', 'top', 'at'].includes(name)) put('pct', `calc(${value} * 1%)`)
      if (['left', 'right', 'width', 'height', 'bottom', 'top', 'min-width', 'max-height', 'gap-left'].includes(name)) put('px', `calc(${value} * 1px)`)
      else if (name === 'transform') put('shift', `translateX(calc(${value} * 1px))`)
      else if (name !== 'at') put('number', value)
      if (name === 'left') put('clamp', `clamp(40px, calc(${value} * 1%), calc(100% - 40px))`)
      if (name === 'width') for (const px of [1, 2]) put(`inset${px}`, `calc(${value} * 1% - ${px}px)`)
      if (name === 'order') rules.push(`.hf-dial__reach${match('order-number')}{animation-delay:calc(${value} * 22ms)}`)
    }
  }
  return `@layer geometry {${rules.join('\n')}}`
}
