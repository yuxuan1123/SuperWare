// F 插件/tool 内部设置（§12.4）：settingsSchema 驱动渲染，只写 schema
// 声明字段。M4 G 段：数据源 = 内核 plugin.contracts（settingsSchema）+
// plugin.getSettings/setSettings（state/settings/<id>.json 持久化，替代
// manifest 只读桥 + 内存过渡面）。
import React, { useEffect, useState } from 'react'
import { SettingsSection, SettingsRow, Field, FieldInput, FieldSelect, Button, EmptyState } from '../../../components'
import { useKernelStore } from '../../../store/kernel'

interface PluginSummary {
  id?: string
  name?: string
}

interface SchemaField {
  type?: string
  description?: string
  default?: unknown
  enum?: unknown[]
}

type SchemaShape = Record<string, SchemaField>

export function PluginSettings(): React.JSX.Element {
  const plugins = useKernelStore((s) => s.plugins) as PluginSummary[]
  const [sel, setSel] = useState('')
  const [schema, setSchema] = useState<SchemaShape | null>(null)
  const [values, setValues] = useState<Record<string, string>>({})
  const [saved, setSaved] = useState(false)

  useEffect(() => {
    setSchema(null)
    setValues({})
    setSaved(false)
    if (!sel) return
    void window.octHost
      .rpc('plugin.contracts', { pluginId: sel })
      .then((res) => {
        const co = res as { settingsSchema?: SchemaShape } | null
        const sc = co?.settingsSchema
        if (!sc || typeof sc !== 'object') {
          setSchema(null)
          return
        }
        setSchema(sc)
        // 初值 = 已持久化设置（plugin.getSettings），缺失键回 schema default。
        return window.octHost
          .rpc('plugin.getSettings', { pluginId: sel })
          .then((stored) => {
            const sv = (stored as Record<string, unknown>) ?? {}
            const init: Record<string, string> = {}
            for (const [k, f] of Object.entries(sc)) {
              init[k] = String(sv[k] ?? f.default ?? '')
            }
            setValues(init)
          })
      })
      .catch(() => setSchema(null))
  }, [sel])

  const save = (): void => {
    // 只写 schema 声明字段（§12.4 F：settingsSchema 驱动渲染，只写声明字段）。
    const obj: Record<string, unknown> = {}
    for (const k of Object.keys(schema ?? {})) obj[k] = values[k]
    void window.octHost
      .rpc('plugin.setSettings', { pluginId: sel, settings: obj })
      .then(() => setSaved(true))
      .catch(() => setSaved(false))
  }

  return (
    <SettingsSection title="插件/tool 内部设置">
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
      {sel && !schema && <EmptyState message="该插件未声明 settingsSchema（§7.2）" />}
      {schema &&
        Object.entries(schema).map(([k, f]) => (
          <SettingsRow key={k} name={k} desc={f.description ?? `类型：${f.type ?? 'string'}`}>
            <Field>
              {f.enum && f.enum.length > 0 ? (
                <FieldSelect value={values[k]} onChange={(e) => setValues({ ...values, [k]: e.target.value })}>
                  {f.enum.map((v) => (
                    <option key={String(v)} value={String(v)}>
                      {String(v)}
                    </option>
                  ))}
                </FieldSelect>
              ) : (
                <FieldInput value={values[k]} onChange={(e) => setValues({ ...values, [k]: e.target.value })} />
              )}
            </Field>
          </SettingsRow>
        ))}
      {schema && (
        <SettingsRow name="保存">
          <Button variant="primary" onClick={save}>
            保存
          </Button>
          {saved && <span className="welcome-text">已保存（plugin.setSettings 持久化）</span>}
        </SettingsRow>
      )}
    </SettingsSection>
  )
}
