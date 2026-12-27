import { useSyncExternalStore } from 'react'

import { SegmentedControl } from '../../components/atoms'
import { isDarkOnlyPreset, resolveScheme, subscribeSystemScheme } from '../../lib/theme'
import { useThemeOptional, type Mode, type Preset } from '../../lib/theme-context'
import { Panel } from '../../ui'

const PRESETS: { value: Preset; label: string; note: string }[] = [
  { value: 'houfeng', label: '候风', note: '墨绿与薄荷，默认风格' },
  { value: 'precision', label: '精密', note: '深蓝灰与靛色' },
  { value: 'observatory', label: '观测台', note: '近黑底，直角，仅深色' },
]
const MODES: { value: Mode; label: string }[] = [
  { value: 'dark', label: '深色' },
  { value: 'light', label: '浅色' },
  { value: 'system', label: '跟随系统' },
]

function subscribeScheme(onChange: () => void): () => void {
  return subscribeSystemScheme(() => onChange())
}

/** 缩小的工作台：嵌套主题类直接取该风格的真实配色。 */
function Console() {
  return (
    <span className="st-console" aria-hidden="true">
      <span className="st-console__rail"><i /><i className="is-on" /><i /><i /><i /></span>
      <span className="st-console__main">
        <span className="st-console__card">
          <svg viewBox="0 0 120 44" preserveAspectRatio="none">
            <path className="st-console__limit" d="M0 12h120" />
            <path className="st-console__area" d="M0 34 12 31l10 4 12-6 11 3 12-7 11 4 12-8 10 3 8-15 22 1V44H0z" />
            <path className="st-console__line" d="M0 34 12 31l10 4 12-6 11 3 12-7 11 4 12-8 10 3 8-15 22 1" />
          </svg>
        </span>
        <span className="st-console__dial"><b /></span>
        <span className="st-console__rows"><i className="is-critical" /><i className="is-alert" /><i className="is-ok" /></span>
      </span>
    </span>
  )
}

export function ThemeSettingsSection() {
  const theme = useThemeOptional()
  // 跟随系统时订阅系统明暗变化，页面打开期间系统切换也会同步刷新预览。
  const systemScheme = useSyncExternalStore(subscribeScheme, () => resolveScheme('system'), () => 'dark' as const)
  if (!theme) return null
  const { preset, mode, setPreset, setMode } = theme
  const scheme = mode === 'system' ? systemScheme : mode
  return (
    <Panel
      title="主题"
      meta="只影响这台浏览器，点选后立即生效"
      action={<SegmentedControl<Mode> label="主题明暗" value={mode} onChange={setMode} items={MODES} />}
    >
      <div className="st-themes" role="group" aria-label="主题风格">
        {PRESETS.map((item) => (
          <button
            key={item.value}
            type="button"
            className="st-theme"
            aria-label={item.label}
            aria-describedby={`theme-${item.value}-note`}
            aria-pressed={item.value === preset}
            onClick={() => setPreset(item.value)}
          >
            <span className={`st-theme__view theme-${item.value}-${isDarkOnlyPreset(item.value) ? 'dark' : scheme}`}><Console /></span>
            <span className="st-theme__name">{item.label}</span>
            <span className="st-theme__note" id={`theme-${item.value}-note`}>{item.note}</span>
          </button>
        ))}
      </div>
      {isDarkOnlyPreset(preset) && scheme === 'light' ? (
        <p className="st-foot">观测台只有深色。当前为浅色，实际显示的是候风浅色。</p>
      ) : null}
    </Panel>
  )
}
