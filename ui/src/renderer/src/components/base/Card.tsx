// Card（§12.10 A 表）· 国风墨水三禁令之二：卡片不用蓝底（--card 宣纸半透明 + 墨线描边）。
import React from 'react'

export interface CardProps {
  /** 标题（h3.card-title：暗金左竖线 + 字距 3px，§12.10）。 */
  title?: string
  children?: React.ReactNode
}

export function Card({ title, children }: CardProps): React.JSX.Element {
  return (
    <div className="card">
      {title && <h3 className="card-title">{title}</h3>}
      {children}
    </div>
  )
}
