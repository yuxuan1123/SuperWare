// Row（§12.10 B 表）：flex 横向，gap 10px。
import React from 'react'

export function Row({ children }: { children?: React.ReactNode }): React.JSX.Element {
  return <div className="row">{children}</div>
}
