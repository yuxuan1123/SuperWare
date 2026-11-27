// ListItem（§12.10 A 表）：文本 + 勾选框（勾选=暗金底白勾）；done 划线弱化。
import React from 'react'

export interface ListItemProps {
  checked?: boolean
  onChange?: (checked: boolean) => void
  done?: boolean
  children?: React.ReactNode
}

export function ListItem({
  checked = false,
  onChange,
  done = false,
  children,
}: ListItemProps): React.JSX.Element {
  return (
    <li className={`item${done ? ' is-done' : ''}`}>
      <span
        className={`item-check${checked ? ' is-on' : ''}`}
        role="checkbox"
        aria-checked={checked}
        onClick={() => onChange?.(!checked)}
      >
        {checked ? '✓' : ''}
      </span>
      <span className="item-text">{children}</span>
    </li>
  )
}
