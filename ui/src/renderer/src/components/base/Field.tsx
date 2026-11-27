// Field（§12.10 A 表）：label + input/select/textarea + hint；状态枚举
// default / focus(描边转暗金) / disabled / error(朱砂描边+提示)。
import React from 'react'

export interface FieldProps {
  label?: string
  hint?: string
  /** error 非空 → 输入框与提示均挂 .is-error（朱砂）。 */
  error?: string
  disabled?: boolean
  children?: React.ReactNode
}

export function Field({ label, hint, error, disabled, children }: FieldProps): React.JSX.Element {
  return (
    <div className="field">
      {label && <label className="field-label">{label}</label>}
      {children}
      {(hint || error) && (
        <span className={`field-hint${error ? ' is-error' : ''}`}>{error || hint}</span>
      )}
      {disabled && <span className="sr-only">disabled</span>}
    </div>
  )
}

export function FieldInput({
  error = false,
  ...rest
}: React.InputHTMLAttributes<HTMLInputElement> & { error?: boolean }): React.JSX.Element {
  return <input className={`field-input${error ? ' is-error' : ''}`} {...rest} />
}

export function FieldSelect({
  error = false,
  ...rest
}: React.SelectHTMLAttributes<HTMLSelectElement> & { error?: boolean }): React.JSX.Element {
  return <select className={`field-input${error ? ' is-error' : ''}`} {...rest} />
}

export function FieldTextarea({
  error = false,
  ...rest
}: React.TextareaHTMLAttributes<HTMLTextAreaElement> & { error?: boolean }): React.JSX.Element {
  return <textarea className={`field-input field-textarea${error ? ' is-error' : ''}`} {...rest} />
}
