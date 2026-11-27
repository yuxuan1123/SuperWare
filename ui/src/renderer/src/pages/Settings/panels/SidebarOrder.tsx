// D 插件排序·默认页（§12.4）：sidebarOrder、默认插件。
// 排序拖拽 F 段落地；本面板为顺序列表 + 默认插件选择（写 settings）。
import React, { useEffect, useState } from 'react'
import { SettingsSection, SettingsRow, Field, FieldSelect, Button } from '../../../components'
import { useKernelStore } from '../../../store/kernel'

interface PluginSummary {
  id?: string
  name?: string
}

export function SidebarOrder(): React.JSX.Element {
  const plugins = useKernelStore((s) => s.plugins) as PluginSummary[]
  const [order, setOrder] = useState<string[]>([])
  const [defaultPlugin, setDefaultPlugin] = useState('')
  const [saved, setSaved] = useState(false)
  useEffect(() => {
    void window.octHost.settings.get('sidebarOrder').then((v) => {
      if (Array.isArray(v)) setOrder(v as string[])
    })
    void window.octHost.settings.get('defaultPlugin').then((v) => setDefaultPlugin(String(v ?? '')))
  }, [])
  const save = (): void => {
    void window.octHost.settings.set('sidebarOrder', order)
    void window.octHost.settings.set('defaultPlugin', defaultPlugin)
    setSaved(true)
  }
  return (
    <SettingsSection title="插件排序·默认页">
      <SettingsRow name="侧栏排序" desc="当前顺序（拖拽排序 F 段落地）">
        <Field>
          <ol className="sett-order">
            {order.length === 0 && <li className="welcome-text">未设置（按插件注册顺序）</li>}
            {order.map((id) => (
              <li key={id}>{id}</li>
            ))}
          </ol>
        </Field>
      </SettingsRow>
      <SettingsRow name="默认插件" desc="宿主启动后默认打开的插件页">
        <Field>
          <FieldSelect value={defaultPlugin} onChange={(e) => setDefaultPlugin(e.target.value)}>
            <option value="">— 无 —</option>
            {plugins.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name ?? p.id}
              </option>
            ))}
          </FieldSelect>
        </Field>
      </SettingsRow>
      <SettingsRow name="保存">
        <Button variant="primary" onClick={save}>
          保存
        </Button>
        {saved && <span className="welcome-text">已保存（内存过渡面）</span>}
      </SettingsRow>
    </SettingsSection>
  )
}
