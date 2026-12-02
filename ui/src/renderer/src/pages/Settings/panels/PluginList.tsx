// E 插件列表（§12.4）：安装/卸载/启用禁用/版本。
// M4 G 段：安装 = 主进程选目录 → sha256 → plugin.import；卸载 =
// plugin.remove（默认保留数据，§4.3）；启用禁用 = plugin.start/stop。
import React, { useState } from 'react'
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
  const refresh = useKernelStore((s) => s.refreshPlugins)
  const [notice, setNotice] = useState('')

  const install = async (): Promise<void> => {
    setNotice('')
    try {
      const res = (await window.octHost.plugin.importPick()) as { canceled?: boolean; pluginId?: string }
      if (res?.canceled) return
      setNotice(`已安装：${res?.pluginId ?? ''}`)
      refresh()
    } catch (err) {
      const e = err as { message?: string }
      setNotice(`安装失败：${e?.message ?? String(err)}`)
    }
  }

  const remove = async (id: string): Promise<void> => {
    setNotice('')
    try {
      await window.octHost.rpc('plugin.remove', { pluginId: id })
      setNotice(`已卸载：${id}（数据默认保留，§4.3）`)
      refresh()
    } catch (err) {
      const e = err as { message?: string }
      setNotice(`卸载失败：${e?.message ?? String(err)}`)
    }
  }

  return (
    <SettingsSection title="插件列表">
      <SettingsRow
        name="已登记插件"
        desc={`共 ${plugins.length} 个；安装走 plugin.import（目录 + manifest sha256），卸载走 plugin.remove`}
      >
        <Button variant="primary" onClick={() => void install()}>
          安装插件…
        </Button>
      </SettingsRow>
      {notice && (
        <SettingsRow name="操作结果">
          <span className="welcome-text">{notice}</span>
        </SettingsRow>
      )}
      <SettingsRow name="列表">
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
                  <Button variant="mini" onClick={() => void remove(p.id ?? '')}>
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
