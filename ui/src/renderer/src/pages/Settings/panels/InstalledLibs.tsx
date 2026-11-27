// H 已安装库及版本（§12.4）：只读清单。
// 数据面 registry.list 内核未实现（-32601）；本面板空态占位，
// 落地后替换为 registry 库清单（PROBLEMS.md 登记）。
import React from 'react'
import { SettingsSection, EmptyState } from '../../../components'

export function InstalledLibs(): React.JSX.Element {
  return (
    <SettingsSection title="已安装库及版本">
      <EmptyState message="registry.list 内核面未实现（-32601）；落地后此处展示已安装库及版本清单" />
    </SettingsSection>
  )
}
