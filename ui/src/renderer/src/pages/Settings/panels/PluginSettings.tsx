// F 插件/tool 内部设置（§12.4）：settingsSchema 驱动渲染，只写 schema
// 声明字段。settingsSchema 经宿主 manifest 只读桥（manifest.ts）获取——
// 内核 plugin.details 未落地前的过渡面（PROBLEMS.md 登记）。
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
    if (!sel) return
    void window.octHost.manifest.read(sel).then((mv) => {
      const view = mv as { settingsSchema?: Record<string, SchemaField> } | null
      const sc = view?.settingsSchema
      if (!sc || typeof sc !== 'object') {
        setSchema(null)
        return
      }
      setSchema(sc)
      const init: Record<string, string> = {}
      for (const [k, f] of Object.entries(sc)) init[k] = String(f.default ?? '')
      setValues(init)
    })
  }, [sel])

  const save = (): void => {
    // 只写 schema 声明字段（§12.4 F：settingsSchema 驱动渲染，只写声明字段）。
    void window.octHost.settings.set(`perPlugin:${sel}.internal`, { ...values })
    setSaved(true)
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
      {sel && !schema && (
        <EmptyState message="该插件未声明 settingsSchema（§7.2）" />
      )}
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
          {saved && <span className="welcome-text">已保存（内存过渡面）</span>}
        </SettingsRow>
      )}
    </SettingsSection>
  )
}
