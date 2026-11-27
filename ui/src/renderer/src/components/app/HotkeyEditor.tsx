// HotkeyEditor（§12.10 C 表）：热键编辑 UI 骨架——捕获按键 → 归一化（组合键
// Ctrl/Alt/Shift 前缀 + 主键大写）→ 冲突标红（E_HOTKEY_CONFLICT 文案）。
// 注册/冲突检测的完整逻辑在 F 段落地（§12.5），此处按 §12.10 落 UI 契约。
import React, { useState } from 'react'
import { Field } from '../base/Field'

export interface HotkeyEditorProps {
  value: string
  conflict?: boolean
  onChange?: (value: string) => void
}

/** 捕获按键并归一化（§12.5 归一化规则的最小子集：Ctrl>Alt>Shift 顺序前缀）。 */
export function normalizeCombo(e: React.KeyboardEvent): string {
  const parts: string[] = []
  if (e.ctrlKey) parts.push('Ctrl')
  if (e.altKey) parts.push('Alt')
  if (e.shiftKey) parts.push('Shift')
  const key = e.key === ' ' ? 'Space' : e.key.length === 1 ? e.key.toUpperCase() : e.key
  parts.push(key)
  return parts.join('+')
}

export function HotkeyEditor({ value, conflict = false, onChange }: HotkeyEditorProps): React.JSX.Element {
  const [capturing, setCapturing] = useState(false)
  const onKeyDown = (e: React.KeyboardEvent): void => {
    e.preventDefault()
    const combo = normalizeCombo(e)
    if (combo.endsWith('Escape')) {
      setCapturing(false)
      return
    }
    onChange?.(combo)
    setCapturing(false)
  }
  return (
    <Field
      label="热键"
      error={conflict ? 'E_HOTKEY_CONFLICT：该组合已被占用' : undefined}
      hint={capturing ? '请按下新组合键（Esc 取消）' : '点击输入框后按下组合键'}
    >
      <div
        className={`hotkey-editor${conflict ? ' is-conflict' : ''}`}
        tabIndex={0}
        role="textbox"
        aria-label="热键"
        onFocus={() => setCapturing(true)}
        onBlur={() => setCapturing(false)}
        onKeyDown={onKeyDown}
      >
        {value}
      </div>
    </Field>
  )
}
