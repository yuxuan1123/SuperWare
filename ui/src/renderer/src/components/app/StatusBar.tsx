// StatusBar（§12.10 C 表）：状态栏三格布局（§12.9：内核状态点 · 插件状态摘要 · 版本）。
// 状态点：青瓷=健康 / 朱砂=异常（§12.8 语义色，无新色值）。
import React from 'react'
import { Tag } from '../base/Tag'

export interface StatusBarProps {
  kernelHealthy: boolean
  pluginSummary: string
  version: string
}

export function StatusBar({
  kernelHealthy,
  pluginSummary,
  version,
}: StatusBarProps): React.JSX.Element {
  return (
    <footer className="statusbar">
      <div className="statusbar-left">
        <span className={`status-dot${kernelHealthy ? ' is-healthy' : ' is-error'}`} aria-hidden="true" />
        <Tag variant={kernelHealthy ? 'on' : 'warn'}>{kernelHealthy ? '内核健康' : '内核异常'}</Tag>
      </div>
      <div className="statusbar-center">{pluginSummary}</div>
      <div className="statusbar-right">{version}</div>
    </footer>
  )
}
