// Panel（§12.10 B 表）：内容区容器——占满 + 内边距 20px + 背景 --paper。
import React from 'react'

export function Panel({ children }: { children?: React.ReactNode }): React.JSX.Element {
  return <div className="panel">{children}</div>
}
