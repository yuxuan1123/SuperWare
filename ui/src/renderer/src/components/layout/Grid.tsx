// Grid（§12.10 B 表）：双列自适应（>900px 双列，否则单列），gap 16px。
import React from 'react'

export function Grid({ children }: { children?: React.ReactNode }): React.JSX.Element {
  return <div className="grid">{children}</div>
}
