// OverlayFrame（§12.10 C 表）：overlay 窗骨架——透明 + 置顶 + 穿透策略 + 相位状态
// （§12.3 方式 3）。窗口级穿透策略（setIgnoreMouseEvents）与相位机在 F 段
// 接入 win-proxy；此处落 UI 相位契约：mounting → ready → closing。
import React from 'react'

export type OverlayPhase = 'mounting' | 'ready' | 'closing'

export interface OverlayFrameProps {
  phase: OverlayPhase
  children?: React.ReactNode
}

export function OverlayFrame({ phase, children }: OverlayFrameProps): React.JSX.Element {
  return <div className={`overlay-frame phase-${phase}`}>{children}</div>
}
