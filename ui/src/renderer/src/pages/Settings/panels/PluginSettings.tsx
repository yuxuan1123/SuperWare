// F 插件/tool 内部设置（§12.4）：settingsSchema 驱动渲染，只写 schema
// 声明字段。M4 G 段：数据源 = 内核 plugin.contracts（settingsSchema）+
// plugin.getSettings/setSettings（state/settings/<id>.json 持久化，替代
// manifest 只读桥 + 内存过渡面）。
// U-2（2026-12-03 拍板）：本面板 = 设置页「工具」分组——数据源 store 层
// 派生的 tools（kind==='tool'），每项显示状态（running/idle/disabled）与
// settingsSchema 表单（capability-gateway 4 能力 × 三档在此可改并持久化）；
// overlay 不进本分组，只在管理面（E/H 面板）可见。
import React, { useEffect, useState } from 'react'
import { SettingsSection, SettingsRow, Field, FieldInput, FieldSelect, Button, EmptyState, Tag } from '../../../components'
import { useKernelStore, type PluginSummary } from '../../../store/kernel'

interface SchemaField {
  type?: string
  description?: string
  default?: unknown
  enum?: unknown[]
}

type SchemaShape = Record<string, SchemaField>

/** 状态 → tag 变体（§12.10 tag：on=celadon / done=gold / off=inkFaint / warn=朱砂）。 */
function stateTag(state?: string): { variant: 'on' | 'done' | 'off' | 'warn'; label: string } {
  switch (state) {
    case 'running':
      return { variant: 'on', label: 'running' }
    case 'idle':
      return { variant: 'done', label: 'idle' }
    case 'disabled':
      return { variant: 'off', label: 'disabled' }
    case 'error':
      return { variant: 'warn', label: 'error' }
    default:
      return { variant: 'off', label: state ?? '未知' }
  }
}

/** ToolCard：单个 kind=tool 插件的状态 + settingsSchema 表单 + 持久化。 */
function ToolCard({ plugin }: { plugin: PluginSummary }): React.JSX.Element {
  const [open, setOpen] = useState(false)
  const [schema, setSchema] = useState<SchemaShape | null>(null)
  const [meta, setSchemaMeta] = useState<{ title?: string; description?: string } | null>(null)
  const [values, setValues] = useState<Record<string, string>>({})
  const [saved, setSaved] = useState(false)
  const st = stateTag(plugin.state)

  const load = (): void => {
    setSchema(null)
    setSchemaMeta(null)
    setValues({})
    setSaved(false)
    void window.octHost
      .rpc('plugin.contracts', { pluginId: plugin.id })
      .then((res) => {
        const co = res as { settingsSchema?: Record<string, unknown> } | null
        const sc = co?.settingsSchema
        if (!sc || typeof sc !== 'object') {
          setSchema(null)
          return
        }
        // 兼容两种 schema 形态（§12.4）：JSON Schema（type/properties）取
        // properties 为字段表；flat map（key→{type,enum,default}）直接使用。
        const props = sc.properties
        const fields =
          props && typeof props === 'object' && !Array.isArray(props)
            ? (props as SchemaShape)
            : (sc as unknown as SchemaShape)
        setSchema(fields)
        setSchemaMeta(
          typeof sc.title === 'string' || typeof sc.description === 'string'
            ? { title: typeof sc.title === 'string' ? sc.title : undefined, description: typeof sc.description === 'string' ? sc.description : undefined }
            : null,
        )
        return window.octHost
          .rpc('plugin.getSettings', { pluginId: plugin.id })
          .then((stored) => {
            const sv = (stored as Record<string, unknown>) ?? {}
            const init: Record<string, string> = {}
            for (const [k, f] of Object.entries(fields)) {
              init[k] = String(sv[k] ?? f.default ?? '')
            }
            setValues(init)
          })
      })
      .catch(() => setSchema(null))
  }

  useEffect(() => {
    if (open) load()
  }, [open, plugin.id])

  const save = (): void => {
    // 只写 schema 声明字段（§12.4 F：settingsSchema 驱动渲染，只写声明字段）。
    const obj: Record<string, unknown> = {}
    for (const [k, f] of Object.entries(schema ?? {})) {
      obj[k] = f.type === 'boolean' ? values[k] === 'true' : values[k]
    }
    void window.octHost
      .rpc('plugin.setSettings', { pluginId: plugin.id, settings: obj })
      .then(() => {
        // 判据「改三档并回读成功」：保存后立即回读已持久化值刷新表单。
        return window.octHost.rpc('plugin.getSettings', { pluginId: plugin.id }).then((stored) => {
          const sv = (stored as Record<string, unknown>) ?? {}
          const back: Record<string, string> = {}
          for (const k of Object.keys(schema ?? {})) back[k] = String(sv[k] ?? '')
          setValues(back)
          setSaved(true)
        })
      })
      .catch(() => setSaved(false))
  }

  return (
    <div className="card">
      <div className="row">
        <button
          type="button"
          className="btn btn-ghost"
          onClick={() => {
            setOpen((v) => !v)
            setSaved(false)
          }}
        >
          {plugin.name}
        </button>
        <Tag variant={st.variant}>{st.label}</Tag>
        {plugin.loadMode && <span className="welcome-text">loadMode: {plugin.loadMode}</span>}
      </div>
      {open && (
        <div className="col">
          {!schema && <EmptyState message="该插件未声明 settingsSchema（§7.2）" />}
          {schema && meta && (meta.title || meta.description) && (
            <p className="welcome-text">
              {meta.title && <strong>{meta.title}</strong>}
              {meta.title && meta.description ? ' · ' : ''}
              {meta.description}
            </p>
          )}
          {schema &&
            Object.entries(schema).map(([k, f]) => (
              <SettingsRow key={k} name={k} desc={f.description ?? `类型：${f.type ?? 'string'}`}>
                <Field>
                  {f.type === 'boolean' ? (
                    <FieldSelect value={values[k]} onChange={(e) => setValues({ ...values, [k]: e.target.value })}>
                      <option value="true">true</option>
                      <option value="false">false</option>
                    </FieldSelect>
                  ) : f.enum && f.enum.length > 0 ? (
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
              {saved && <span className="welcome-text">已保存并回读一致（plugin.setSettings 持久化）</span>}
            </SettingsRow>
          )}
        </div>
      )}
    </div>
  )
}

export function PluginSettings(): React.JSX.Element {
  // U-2：数据源 = store 层派生的 tools（kind==='tool'），不再取 plugins 全量。
  const tools = useKernelStore((s) => s.tools)

  return (
    <SettingsSection title="工具（kind=tool）分组">
      <p className="welcome-text">
        侧边栏只列 kind=app；tool 插件在此分组管理（状态 + settingsSchema），overlay 仅在管理面可见（2026-12-03 拍板）。
      </p>
      {tools.length === 0 && <EmptyState message="无 kind=tool 插件" />}
      <div className="col">
        {tools.map((t) => (
          <ToolCard key={t.id} plugin={t} />
        ))}
      </div>
    </SettingsSection>
  )
}
