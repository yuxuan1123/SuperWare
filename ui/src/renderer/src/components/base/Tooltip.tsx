// Tooltip（§12.10 A 表）：悬停 300ms 显示（§12.10 规格，时长字面量无令牌）。
import React, { useRef, useState } from 'react'

export interface TooltipProps {
  text: string
  children?: React.ReactNode
}

export function Tooltip({ text, children }: TooltipProps): React.JSX.Element {
  const [show, setShow] = useState(false)
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null)
  const enter = (): void => {
    timer.current = setTimeout(() => setShow(true), 300)
  }
  const leave = (): void => {
    if (timer.current) clearTimeout(timer.current)
    setShow(false)
  }
  return (
    <span className="tooltip-anchor" onMouseEnter={enter} onMouseLeave={leave}>
      {children}
      {show && <span className="tooltip">{text}</span>}
    </span>
  )
}
