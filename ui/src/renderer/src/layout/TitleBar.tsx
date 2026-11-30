// TitleBar（§12.9）：36px 无边框标题栏——左 logo + 标题（可拖动区），
// 右窗口控制「最小化 → 托盘 → 关闭」（用户裁决：中键=托盘，最小化+隐藏；
// toggleMaximize 保留给插件子窗 octWin）。关闭 hover 朱砂（theme.css）。
import React from 'react'

export interface TitleBarProps {
  title: string
  onMinimize: () => void
  onTray: () => void
  onClose: () => void
}

export function TitleBar({ title, onMinimize, onTray, onClose }: TitleBarProps): React.JSX.Element {
  return (
    <header className="titlebar">
      <span className="titlebar-logo" aria-hidden="true">
        ◇
      </span>
      <span className="titlebar-title">{title}</span>
      <div className="titlebar-ctrls">
        <button type="button" className="titlebar-btn" aria-label="最小化" onClick={onMinimize}>
          ─
        </button>
        <button type="button" className="titlebar-btn" aria-label="托盘" onClick={onTray}>
          ●
        </button>
        <button type="button" className="titlebar-btn is-close" aria-label="关闭" onClick={onClose}>
          ×
        </button>
      </div>
    </header>
  )
}
