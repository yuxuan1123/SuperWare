// ProgressBar（§12.10 A 表）：确定（percent）/ 不确定（条纹）；percent 文本。
// 确定态填充 --celadon；不确定条纹 --gold/--paper 交替（就近映射，PROBLEMS.md 已登记）。
import React from 'react'

export interface ProgressBarProps {
  /** 0-100；缺省为不确定（条纹动画）。 */
  percent?: number
}

export function ProgressBar({ percent }: ProgressBarProps): React.JSX.Element {
  const indeterminate = percent === undefined
  const clamped = indeterminate ? 0 : Math.max(0, Math.min(100, percent))
  return (
    <div className="progressbar" role="progressbar" aria-valuenow={indeterminate ? undefined : clamped}>
      <div className="progressbar-track">
        <div
          className={`progressbar-fill${indeterminate ? ' is-indeterminate' : ''}`}
          style={indeterminate ? undefined : { width: `${clamped}%` }}
        />
      </div>
      {!indeterminate && <span className="progressbar-text">{clamped}%</span>}
    </div>
  )
}
