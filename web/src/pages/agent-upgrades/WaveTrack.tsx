import { cx } from '../../ui'
import { agentUpgradeStateCopy, groupByWave, waveLabel } from './agentUpgradePresentation'
import { targetSquareClass, type WaveSquareItem } from './waveTrackModel'

export function WaveSquares({
  targets,
  className,
}: {
  targets: readonly WaveSquareItem[]
  className?: string
}) {
  const waves = groupByWave(targets)
  return (
    <span className={cx('up-squares', className)} aria-hidden="true">
      {waves.map(({ wave, targets: items }) => (
        <span key={wave} className="up-squares__wave">
          {items.map((item) => {
            const label = agentUpgradeStateCopy('target', item.state).label
            const title = `${waveLabel(wave)} · ${item.name || item.instance_id} · ${label}`
            return (
              <i
                key={item.instance_id}
                className={cx('up-sq', targetSquareClass(item.state))}
                title={title}
              />
            )
          })}
        </span>
      ))}
    </span>
  )
}
