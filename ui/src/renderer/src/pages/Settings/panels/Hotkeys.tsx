// L 热键（§12.4）：查看/编辑插件热键、冲突检测（§12.5 E_HOTKEY_CONFLICT
// 冲突项标红，F 段接线 store.hotkeyConflicts）。
// 数据面 manifest.hotkeys（宿主只读桥）；编辑随内核 hotkeys.get/set RPC
// 落地（schema 已声明、内核 handler 未落地 -32601，PROBLEMS.md 登记）。
// 本面板只读展示 + 冲突标红 + 编辑意图占位。
import React, { useEffect, useState } from 'react'
import { SettingsSection, SettingsRow, Field, FieldSelect, EmptyState, Tag } from '../../../components'
import { useKernelStore } from '../../../store/kernel'

interface PluginSummary {
  id?: string
  name?: string
}

interface HotkeyDecl {
  id?: string
  combo?: string
  method?: string
  window?: { page?: string }
  desc?: string
}

export function Hotkeys(): React.JSX.Element {
  const plugins = useKernelStore((s) => s.plugins) as PluginSummary[]
  const conflicts = useKernelStore((s) => s.hotkeyConflicts)
  const [sel, setSel] = useState('')
  const [keys, setKeys] = useState<HotkeyDecl[] | null>(null)
  useEffect(() => {
    setKeys(null)
    if (!sel) return
    void window.octHost.manifest.read(sel).then((mv) => {
      const view = mv as { hotkeys?: HotkeyDecl[] } | null
      setKeys(Array.isArray(view?.hotkeys) ? view.hotkeys : [])
    })
  }, [sel])

  const conflictOf = (hk: HotkeyDecl): string | null => {
    const c = conflicts.find((x) => x.pluginId === sel && (x.hotkeyId === (hk.id ?? '') || x.combo === hk.combo))
    return c ? c.reason : null
  }

  return (
    <SettingsSection title="热键">
      <SettingsRow name="选择插件">
        <Field>
          <FieldSelect value={sel} onChange={(e) => setSel(e.target.value)}>
            <option value="">— 选择插件 —</option>
            {plugins.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name ?? p.id}
              </option>
            ))}
          </FieldSelect>
        </Field>
      </SettingsRow>
      {sel && keys && keys.length === 0 && (
        <EmptyState message="该插件未声明热键（manifest.hotkeys）" />
      )}
      {sel &&
        keys &&
        keys.length > 0 &&
        keys.map((k) => {
          const conflict = conflictOf(k)
          return (
            <SettingsRow
              key={`${k.combo}-${k.method ?? ''}`}
              name={k.combo ?? '—'}
              desc={`绑定：${k.method ?? k.window?.page ?? '未声明'}${conflict ? '（冲突）' : ''}`}
            >
              {conflict ? (
                <Tag variant="warn">冲突：{conflict}</Tag>
              ) : (
                <Tag variant="done">无冲突</Tag>
              )}
            </SettingsRow>
          )
        })}
    </SettingsSection>
  )
}
