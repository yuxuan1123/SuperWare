// K 外部地址与内存（§12.4）：modelsRoot、内存上限、能力上限。
import React, { useEffect, useState } from 'react'
import { SettingsSection, SettingsRow, Field, FieldInput, Button } from '../../../components'

export function ModelsMemory(): React.JSX.Element {
  const [modelsRoot, setModelsRoot] = useState('')
  const [memLimit, setMemLimit] = useState('4096')
  const [capability, setCapability] = useState('100')
  const [saved, setSaved] = useState(false)
  useEffect(() => {
    void window.octHost.settings.get('modelsRoot').then((v) => setModelsRoot(String(v ?? '')))
    void window.octHost.settings.get('memoryLimitMb').then((v) => setMemLimit(String(v ?? '4096')))
    void window.octHost.settings.get('capabilityLimit').then((v) => setCapability(String(v ?? '100')))
  }, [])
  const save = (): void => {
    void window.octHost.settings.set('modelsRoot', modelsRoot)
    void window.octHost.settings.set('memoryLimitMb', Number(memLimit) || 4096)
    void window.octHost.settings.set('capabilityLimit', Number(capability) || 100)
    setSaved(true)
  }
  return (
    <SettingsSection title="外部地址与内存">
      <SettingsRow name="模型根目录" desc="外部模型文件根路径">
        <Field>
          <FieldInput value={modelsRoot} onChange={(e) => setModelsRoot(e.target.value)} />
        </Field>
      </SettingsRow>
      <SettingsRow name="内存上限（MB）" desc="插件总内存上限">
        <Field>
          <FieldInput type="number" value={memLimit} onChange={(e) => setMemLimit(e.target.value)} />
        </Field>
      </SettingsRow>
      <SettingsRow name="能力上限" desc="能力注册数量上限">
        <Field>
          <FieldInput type="number" value={capability} onChange={(e) => setCapability(e.target.value)} />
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
