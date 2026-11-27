// B 启动与资源·全局策略（§12.4）：全局默认 load 策略、回收策略。
import React, { useEffect, useState } from 'react'
import { SettingsSection, SettingsRow, Field, FieldSelect, Button } from '../../../components'

export function GlobalPolicy(): React.JSX.Element {
  const [loadMode, setLoadMode] = useState('lazy')
  const [stopPolicy, setStopPolicy] = useState('graceful')
  const [saved, setSaved] = useState(false)
  useEffect(() => {
    void window.octHost.settings.get('defaultLoadMode').then((v) => setLoadMode(String(v ?? 'lazy')))
    void window.octHost.settings.get('defaultStopPolicy').then((v) => setStopPolicy(String(v ?? 'graceful')))
  }, [])
  const save = (): void => {
    void window.octHost.settings.set('defaultLoadMode', loadMode)
    void window.octHost.settings.set('defaultStopPolicy', stopPolicy)
    setSaved(true)
  }
  return (
    <SettingsSection title="启动与资源·全局策略">
      <SettingsRow name="默认 load 策略" desc="未单独配置的插件沿用此策略">
        <Field>
          <FieldSelect value={loadMode} onChange={(e) => setLoadMode(e.target.value)}>
            <option value="lazy">lazy（首次调用拉起）</option>
            <option value="auto">auto（宿主启动即拉起）</option>
            <option value="disabled">disabled（禁止启动）</option>
          </FieldSelect>
        </Field>
      </SettingsRow>
      <SettingsRow name="回收策略" desc="空闲/关闭时的停止方式">
        <Field>
          <FieldSelect value={stopPolicy} onChange={(e) => setStopPolicy(e.target.value)}>
            <option value="graceful">graceful（阶梯关闭）</option>
            <option value="force">force（立即终止）</option>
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
