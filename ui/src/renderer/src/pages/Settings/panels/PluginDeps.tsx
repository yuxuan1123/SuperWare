// G 插件依赖（§12.4）：依赖列表、重装/卸载、depsState。
// 数据面 plugin.list.depsState（已有字段）；重装/卸载待内核
// plugin.import/remove 落地（PROBLEMS.md 登记占位）。
import React from 'react'
import { SettingsSection, SettingsRow, Tag, Button, EmptyState } from '../../../components'
import { useKernelStore } from '../../../store/kernel'

interface PluginSummary {
  id?: string
  name?: string
  depsState?: string
}

function depsTag(s?: string): 'on' | 'off' | 'done' | 'warn' {
  switch (s) {
    case 'ok':
      return 'done'
    case 'missing':
    case 'mismatch':
      return 'warn'
    default:
      return 'off'
  }
}

export function PluginDeps(): React.JSX.Element {
  const plugins = useKernelStore((s) => s.plugins) as PluginSummary[]
  const withDeps = plugins.filter((p) => p.depsState)
  if (withDeps.length === 0) {
    return (
      <SettingsSection title="插件依赖">
        <EmptyState message="暂无已声明依赖的插件（registry.list 落地后补充依赖明细）" />
      </SettingsSection>
    )
  }
  return (
    <SettingsSection title="插件依赖">
      <SettingsRow name="依赖状态" desc="重装/卸载随内核插件管理 RPC 落地">
        <table className="health-table">
          <thead>
            <tr>
              <th>插件</th>
              <th>依赖状态</th>
              <th>操作</th>
            </tr>
          </thead>
          <tbody>
            {withDeps.map((p) => (
              <tr key={p.id}>
                <td>{p.name ?? p.id}</td>
                <td>
                  <Tag variant={depsTag(p.depsState)}>{p.depsState}</Tag>
                </td>
                <td>
                  <Button variant="mini" disabled>
                    重装
                  </Button>{' '}
                  <Button variant="mini" disabled>
                    卸载
                  </Button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </SettingsRow>
    </SettingsSection>
  )
}
