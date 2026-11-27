// Dialog（§12.10 A 表）：confirm/alert/prompt（表单型）；遮罩 + Esc 关闭。
// 遮罩 = 独立层（.dialog-mask，--ink + opacity），面板 .dialog-panel 不嵌套其内。
import React, { useEffect } from 'react'
import { Button } from './Button'
import { Row } from '../layout/Row'
import { FieldInput } from './Field'

export type DialogKind = 'confirm' | 'alert' | 'prompt'

export interface DialogProps {
  kind: DialogKind
  title: string
  message?: string
  defaultValue?: string
  onConfirm?: (value?: string) => void
  onCancel?: () => void
}

export function Dialog({
  kind,
  title,
  message,
  defaultValue = '',
  onConfirm,
  onCancel,
}: DialogProps): React.JSX.Element {
  const [value, setValue] = React.useState(defaultValue)
  useEffect(() => {
    const onKey = (e: KeyboardEvent): void => {
      if (e.key === 'Escape') onCancel?.()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onCancel])
  return (
    <>
      <div className="dialog-mask" onClick={() => kind !== 'confirm' && onCancel?.()} />
      <div className="dialog-panel" role="dialog" aria-modal="true">
        <h3 className="dialog-title">{title}</h3>
        {message && <p className="dialog-text">{message}</p>}
        {kind === 'prompt' && (
          <FieldInput value={value} onChange={(e) => setValue(e.target.value)} autoFocus />
        )}
        <Row>
          <Button variant="ghost" onClick={onCancel}>
            取消
          </Button>
          <Button variant="primary" onClick={() => onConfirm?.(kind === 'prompt' ? value : undefined)}>
            {kind === 'confirm' ? '确认' : '确定'}
          </Button>
        </Row>
      </div>
    </>
  )
}
