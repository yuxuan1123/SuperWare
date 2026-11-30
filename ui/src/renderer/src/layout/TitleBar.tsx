// TitleBar（§12.9）：36px 无边框标题栏——左 logo + 标题（可拖动区），
// 右窗口控制「最小化 → 托盘 → 关闭」（用户裁决：中键=托盘，最小化+隐藏；
// toggleMaximize 保留给插件子窗 octWin）。关闭 hover 朱砂（theme.css）。
// logo：§12.13 PNG 四档（标题栏 16px 档；@res 别名，file:// 下不写 /res/）。
import React from 'react'
import logo16 from '@res/logo/logo-16.png'

export interface TitleBarProps {
  title: string
  onMinimize: () => void
  onTray: () => void
  onClose: () => void
}

export function TitleBar({ title, onMinimize, onTray, onClose }: TitleBarProps): React.JSX.Element {
  return (
    <header className="titlebar">
      <img className="titlebar-logo" src={logo16} width={16} height={16} alt="" draggable={false} />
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
