// Spinner（§12.10 A 表）：12px 菊轮（§12.8 动效；旋转时长 .8s 无令牌，PROBLEMS.md 已登记）。
import React from 'react'

export function Spinner(): React.JSX.Element {
  return <span className="spinner" role="progressbar" aria-label="加载中" />
}
