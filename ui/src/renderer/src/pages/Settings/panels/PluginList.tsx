// E 插件列表（§12.4）：安装/卸载/启用禁用/版本。
// 数据面 plugin.list（已有）；start/stop 经桥白名单 RPC；安装/卸载随
// 内核 plugin.import/remove 落地（PROBLEMS.md 登记占位）。
import React from 'react'
import { SettingsSection, SettingsRow, Tag, Button } from '../../../components'
import { useKernelStore } from '../../../store/kernel'

interface PluginSummary {
  id?: string
  name?: string
  version?: string
  state?: string
}

function stateTag(state?: string): 'on' | 'off' | 'done' | 'warn' {
  switch (state) {
    case 'running':
      return 'on'
    case 'stopped':
      return 'off'
    case 'crashed':
    case 'error':
      return 'warn'
    default:
      return 'off'
  }
}

export function PluginList(): React.JSX.Element {
  const plugins = useKernelStore((s) => s.plugins) as PluginSummary[]
  return (
    <SettingsSection title="插件列表">
      <SettingsRow name="已登记插件" desc={`共 ${plugins.length} 个（安装/卸载随内核 plugin.import/remove 落地）`}>
        <table className="health-table">
          <thead>
            <tr>
              <th>插件</th>
              <th>版本</th>
              <th>状态</th>
              <th>操作</th>
            </tr>
          </thead>
          <tbody>
            {plugins.map((p) => (
              <tr key={p.id}>
                <td>{p.name ?? p.id}</td>
                <td>{p.version ?? '—'}</td>
                <td>
                  <Tag variant={stateTag(p.state)}>{p.state ?? 'unknown'}</Tag>
                </td>
                <td>
                  {p.state === 'running' ? (
                    <Button variant="mini" onClick={() => void window.octHost.rpc('plugin.stop', { pluginId: p.id })}>
                      停止
                    </Button>
                  ) : (
                    <Button variant="mini" onClick={() => void window.octHost.rpc('plugin.start', { pluginId: p.id })}>
                      启动
                    </Button>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </SettingsRow>
    </SettingsSection>
  )
}
