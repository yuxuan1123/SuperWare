// ContextMenu（§12.10 A 表）：右键菜单（与系统一致）；危险项朱砂 .is-danger。
import React, { useEffect } from 'react'

export interface ContextMenuItem {
  label: string
  danger?: boolean
  onClick?: () => void
}

export interface ContextMenuProps {
  x: number
  y: number
  items: ContextMenuItem[]
  onClose?: () => void
}

export function ContextMenu({ x, y, items, onClose }: ContextMenuProps): React.JSX.Element {
  useEffect(() => {
    const close = (): void => onClose?.()
    window.addEventListener('click', close)
    window.addEventListener('contextmenu', close)
    return () => {
      window.removeEventListener('click', close)
      window.removeEventListener('contextmenu', close)
    }
  }, [onClose])
  return (
    <div className="contextmenu" style={{ left: x, top: y }}>
      {items.map((it, i) => (
        <button
          key={i}
          type="button"
          className={`contextmenu-item${it.danger ? ' is-danger' : ''}`}
          onClick={() => it.onClick?.()}
        >
          {it.label}
        </button>
      ))}
    </div>
  )
}
