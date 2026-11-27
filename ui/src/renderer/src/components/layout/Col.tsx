// Col（§12.10 B 表）：flex 纵向，gap 10px。
import React from 'react'

export function Col({ children }: { children?: React.ReactNode }): React.JSX.Element {
  return <div className="col">{children}</div>
}
