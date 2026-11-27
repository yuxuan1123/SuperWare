// PaletteItem（§12.10 C 表）：命令面板项——icon + 命令名 + 插件名 + 快捷键徽。
import React from 'react'

export interface PaletteItemProps {
  icon?: React.ReactNode
  command: string
  pluginId: string
  shortcut?: string
  onSelect?: () => void
}

export function PaletteItem({
  icon,
  command,
  pluginId,
  shortcut,
  onSelect,
}: PaletteItemProps): React.JSX.Element {
  return (
    <div className="palette-item" onClick={onSelect}>
      <span className="palette-icon" aria-hidden="true">
        {icon ?? '◇'}
      </span>
      <span className="palette-command">{command}</span>
      <span className="palette-plugin">{pluginId}</span>
      {shortcut && <kbd className="palette-shortcut">{shortcut}</kbd>}
    </div>
  )
}
