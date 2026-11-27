// I 共享函数（§12.4）：插件注册的共享函数清单。
// 数据面 manifest.functions（宿主只读桥）；registry 全量待 registry.list
// 落地（PROBLEMS.md 登记）。
import React, { useEffect, useState } from 'react'
import { SettingsSection, SettingsRow, Field, FieldSelect, EmptyState, Tag } from '../../../components'
import { useKernelStore } from '../../../store/kernel'

interface PluginSummary {
  id?: string
  name?: string
}

interface FnDecl {
  method?: string
  description?: string
}

export function Functions(): React.JSX.Element {
  const plugins = useKernelStore((s) => s.plugins) as PluginSummary[]
  const [sel, setSel] = useState('')
  const [fns, setFns] = useState<FnDecl[] | null>(null)
  useEffect(() => {
    setFns(null)
    if (!sel) return
    void window.octHost.manifest.read(sel).then((mv) => {
      const view = mv as { functions?: FnDecl[] } | null
      setFns(Array.isArray(view?.functions) ? view.functions : [])
    })
  }, [sel])
  return (
    <SettingsSection title="共享函数">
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
      {sel && fns && fns.length === 0 && (
        <EmptyState message="该插件未声明共享函数（manifest.functions）" />
      )}
      {sel &&
        fns &&
        fns.length > 0 &&
        fns.map((f) => (
          <SettingsRow key={f.method} name={f.method ?? '—'} desc={f.description ?? ''}>
            <Tag variant="done">注册</Tag>
          </SettingsRow>
        ))}
    </SettingsSection>
  )
}
