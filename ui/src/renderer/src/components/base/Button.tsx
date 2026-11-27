// Button（§12.10 A 表）· 国风墨水三禁令之一：动作按钮用暗金（--gold），勿用绿色。
import React from 'react'
import { Spinner } from './Spinner'

export type ButtonVariant = 'primary' | 'ghost' | 'mini' | 'danger'

export interface ButtonProps {
  /** 变体（§12.10 枚举）：primary 暗金实底 / ghost 描边墨 / mini 小号 / danger 朱砂。 */
  variant?: ButtonVariant
  disabled?: boolean
  loading?: boolean
  onClick?: () => void
  children?: React.ReactNode
}

/** 基类 btn；变体类 btn-{variant}；loading 挂 .is-loading（§12.8 动效 .45 透明 + 转菊）。 */
export function Button({
  variant = 'ghost',
  disabled = false,
  loading = false,
  onClick,
  children,
}: ButtonProps): React.JSX.Element {
  const cls = `btn btn-${variant}${loading ? ' is-loading' : ''}`
  return (
    <button type="button" className={cls} disabled={disabled} onClick={onClick}>
      {loading && <Spinner />}
      {children}
    </button>
  )
}
