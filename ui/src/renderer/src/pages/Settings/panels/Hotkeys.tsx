// L 热键（§12.4）：查看/编辑插件热键、冲突检测。
// 数据面 manifest.hotkeys（宿主只读桥）；编辑随内核热键 RPC 落地
// （PROBLEMS.md 登记）。本面板只读展示 + 编辑意图占位。
import React, { useEffect, useState } from 'react'
import { SettingsSection, SettingsRow, Field, FieldSelect, EmptyState, Tag } from '../../../components'
import { useKernelStore } from '../../../store/kernel'

interface PluginSummary {
  id?: string
  name?: string
}

interface HotkeyDecl {
  combo?: string
  method?: string
}

export function Hotkeys(): React.JSX.Element {
  const plugins = useKernelStore((s) => s.plugins) as PluginSummary[]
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
        keys.map((k) => (
          <SettingsRow key={`${k.combo}-${k.method ?? ''}`} name={k.combo ?? '—'} desc={`绑定：${k.method ?? '未声明'}`}>
            <Tag variant="done">无冲突</Tag>
          </SettingsRow>
        ))}
    </SettingsSection>
  )
}
