// Toast（§12.10 A 表）：info/success/warn/error 四态；3s 自动消失；堆叠 ≤3。
// 四态色就近映射（§12.8 语义色）：info→ink-soft、success→celadon、
// warn→cinnabar-soft、error→cinnabar（PROBLEMS.md 已登记）。
import React, { useEffect } from 'react'

export type ToastVariant = 'info' | 'success' | 'warn' | 'error'

export interface ToastProps {
  variant: ToastVariant
  message: string
  /** 3s 后触发（§12.10）。 */
  onClose?: () => void
}

export function Toast({ variant, message, onClose }: ToastProps): React.JSX.Element {
  useEffect(() => {
    const t = setTimeout(() => onClose?.(), 3000)
    return () => clearTimeout(t)
  }, [onClose])
  return (
    <div className={`toast toast-${variant}`} role="status">
      {message}
    </div>
  )
}

export interface ToastItem extends ToastProps {
  id: string
}

export interface ToastHostProps {
  items: ToastItem[]
  onDismiss: (id: string) => void
}

/** 堆叠容器：最多渲染 3 条（§12.10：堆叠 ≤3，取最新）。 */
export function ToastHost({ items, onDismiss }: ToastHostProps): React.JSX.Element {
  const visible = items.slice(-3)
  return (
    <div className="toast-host">
      {visible.map((t) => (
        <Toast key={t.id} variant={t.variant} message={t.message} onClose={() => onDismiss(t.id)} />
      ))}
    </div>
  )
}
