// H 已安装库及版本（§12.4）：只读清单。
// M4 G 段：数据源 = registry.list（§5.6；含安装路径/版本/状态/审计条数）。
import React, { useEffect, useState } from 'react'
import { SettingsSection, SettingsRow, Tag, EmptyState } from '../../../components'

interface RegistryRow {
  id?: string
  name?: string
  version?: string
  path?: string
  state?: string
  depsState?: string
  audit?: unknown[]
}

export function InstalledLibs(): React.JSX.Element {
  const [rows, setRows] = useState<RegistryRow[] | null>(null)
  const load = (): void => {
    void window.octHost
      .rpc('registry.list')
      .then((v) => setRows(v as RegistryRow[]))
      .catch(() => setRows([]))
  }
  useEffect(load, [])

  if (rows === null) return <SettingsSection title="已安装库及版本" />
  if (rows.length === 0) {
    return (
      <SettingsSection title="已安装库及版本">
        <EmptyState message="暂无已安装插件（E 面板安装后此处展示库清单）" />
      </SettingsSection>
    )
  }
  return (
    <SettingsSection title="已安装库及版本">
      <SettingsRow name="registry.list 快照" desc={`共 ${rows.length} 条（§6.8 registry.json）`}>
        <table className="health-table">
          <thead>
            <tr>
              <th>插件</th>
              <th>版本</th>
              <th>状态</th>
              <th>依赖</th>
              <th>审计</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((r) => (
              <tr key={r.id}>
                <td>{r.name ?? r.id}</td>
                <td>{r.version ?? '—'}</td>
                <td>
                  <Tag variant={r.state === 'registered' ? 'done' : r.state === 'removed' ? 'off' : 'on'}>
                    {r.state ?? 'unknown'}
                  </Tag>
                </td>
                <td>{r.depsState ?? '—'}</td>
                <td>{r.audit?.length ?? 0} 条</td>
              </tr>
            ))}
          </tbody>
        </table>
      </SettingsRow>
    </SettingsSection>
  )
}
