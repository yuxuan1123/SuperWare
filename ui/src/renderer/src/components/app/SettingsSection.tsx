// SettingsSection（§12.10 C 表）：设置面板骨架——sett-head(标题) + sett-row(行：
// 名称+说明+sett-btn) + 表单区；12 个面板（§12.4 A–L）全部由它拼装。
import React from 'react'

export interface SettingsSectionProps {
  title: string
  children?: React.ReactNode
}

export function SettingsSection({ title, children }: SettingsSectionProps): React.JSX.Element {
  return (
    <section className="sett">
      <h2 className="sett-head">{title}</h2>
      {children}
    </section>
  )
}

export interface SettingsRowProps {
  name: string
  desc?: string
  children?: React.ReactNode
}

export function SettingsRow({ name, desc, children }: SettingsRowProps): React.JSX.Element {
  return (
    <div className="sett-row">
      <div className="sett-name">
        <span className="sett-title">{name}</span>
        {desc && <span className="sett-desc">{desc}</span>}
      </div>
      <div className="sett-btn">{children}</div>
    </div>
  )
}
