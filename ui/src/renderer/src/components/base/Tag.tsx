// Tag（§12.10 A 表）：状态徽标，带状态点（CSS ::before，色随变体 currentColor）。
import React from 'react'

export type TagVariant = 'on' | 'off' | 'done' | 'warn'

export interface TagProps {
  variant: TagVariant
  children?: React.ReactNode
}

export function Tag({ variant, children }: TagProps): React.JSX.Element {
  return <span className={`tag tag-${variant}`}>{children}</span>
}
