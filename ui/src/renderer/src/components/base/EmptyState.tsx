// EmptyState（§12.10 A 表）：图标 + 一句引导 + 可选动作钮。
import React from 'react'

export interface EmptyStateProps {
  icon?: React.ReactNode
  message: string
  action?: React.ReactNode
}

export function EmptyState({ icon, message, action }: EmptyStateProps): React.JSX.Element {
  return (
    <div className="empty">
      {icon && <span className="empty-icon">{icon}</span>}
      <p className="empty-text">{message}</p>
      {action}
    </div>
  )
}
