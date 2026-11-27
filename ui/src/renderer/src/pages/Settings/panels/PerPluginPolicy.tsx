// C 启动与资源·单插件策略（§12.4）：每插件 load_mode/startPolicy/stopPolicy/profile。
// 设置键：perPlugin:<id>.<field>（settings.ts 前缀白名单）。
import React, { useEffect, useState } from 'react'
import { SettingsSection, SettingsRow, Field, FieldSelect, FieldInput, Button } from '../../../components'
import { useKernelStore } from '../../../store/kernel'

interface PluginSummary {
  id?: string
  name?: string
}

export function PerPluginPolicy(): React.JSX.Element {
  const plugins = useKernelStore((s) => s.plugins) as PluginSummary[]
  const [sel, setSel] = useState('')
  const [loadMode, setLoadMode] = useState('lazy')
  const [startPolicy, setStartPolicy] = useState('')
  const [stopPolicy, setStopPolicy] = useState('')
  const [profile, setProfile] = useState('')
  const [saved, setSaved] = useState(false)

  useEffect(() => {
    if (!sel) return
    const k = (f: string): string => `perPlugin:${sel}.${f}`
    void window.octHost.settings.get(k('loadMode')).then((v) => setLoadMode(String(v ?? 'lazy')))
    void window.octHost.settings.get(k('startPolicy')).then((v) => setStartPolicy(String(v ?? '')))
    void window.octHost.settings.get(k('stopPolicy')).then((v) => setStopPolicy(String(v ?? '')))
    void window.octHost.settings.get(k('profile')).then((v) => setProfile(String(v ?? '')))
  }, [sel])

  const save = (): void => {
    if (!sel) return
    const k = (f: string): string => `perPlugin:${sel}.${f}`
    void window.octHost.settings.set(k('loadMode'), loadMode)
    void window.octHost.settings.set(k('startPolicy'), startPolicy)
    void window.octHost.settings.set(k('stopPolicy'), stopPolicy)
    void window.octHost.settings.set(k('profile'), profile)
    setSaved(true)
  }

  return (
    <SettingsSection title="启动与资源·单插件策略">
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
      {sel && (
        <>
          <SettingsRow name="load_mode" desc="覆盖全局 load 策略">
            <Field>
              <FieldSelect value={loadMode} onChange={(e) => setLoadMode(e.target.value)}>
                <option value="lazy">lazy</option>
                <option value="auto">auto</option>
                <option value="disabled">disabled</option>
              </FieldSelect>
            </Field>
          </SettingsRow>
          <SettingsRow name="startPolicy" desc="启动策略（空 = 默认）">
            <Field>
              <FieldInput value={startPolicy} onChange={(e) => setStartPolicy(e.target.value)} />
            </Field>
          </SettingsRow>
          <SettingsRow name="stopPolicy" desc="停止策略（空 = 默认）">
            <Field>
              <FieldInput value={stopPolicy} onChange={(e) => setStopPolicy(e.target.value)} />
            </Field>
          </SettingsRow>
          <SettingsRow name="profile" desc="运行 profile">
            <Field>
              <FieldInput value={profile} onChange={(e) => setProfile(e.target.value)} />
            </Field>
          </SettingsRow>
          <SettingsRow name="保存">
            <Button variant="primary" onClick={save}>
              保存
            </Button>
            {saved && <span className="welcome-text">已保存（内存过渡面）</span>}
          </SettingsRow>
        </>
      )}
    </SettingsSection>
  )
}
