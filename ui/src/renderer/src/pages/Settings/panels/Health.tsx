// J 插件健康（§12.4）：三源——kernel.stats 概览 + plugin.list 明细 +
// busy 合规诊断（§6.5-3 plugin.health 事件，E_BUSY_UNDECLARED 标红）。
// healthEvents 由 store/kernel.ts 订阅内核事件累积（≤50 条）。
import React from 'react'
import { SettingsSection, SettingsRow, Tag, EmptyState } from '../../../components'
import { useKernelStore } from '../../../store/kernel'

interface PluginSummary {
  id?: string
  name?: string
  state?: string
  loadMode?: string
  depsState?: string
}

interface KernelStats {
  plugins?: number
  running?: number
  crashes24h?: number
  memBytes?: number
}

function fmtBytes(n?: number): string {
  if (typeof n !== 'number') return '—'
  return `${(n / 1024 / 1024).toFixed(1)} MB`
}

function stateTag(s?: string): 'on' | 'off' | 'done' | 'warn' {
  switch (s) {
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

export function Health(): React.JSX.Element {
  const stats = useKernelStore((s) => s.stats) as KernelStats | null
  const plugins = useKernelStore((s) => s.plugins) as PluginSummary[]
  const healthEvents = useKernelStore((s) => s.healthEvents)
  const violations = healthEvents.filter((e) => e.status === 'busy_undeclared')

  return (
    <SettingsSection title="插件健康">
      <SettingsRow name="内核概览" desc="kernel.stats">
        <div className="health-stat">
          <div className="health-stat-item">
            <span className="health-stat-value">{stats?.plugins ?? '—'}</span>
            <span className="health-stat-label">登记插件</span>
          </div>
          <div className="health-stat-item">
            <span className="health-stat-value">{stats?.running ?? '—'}</span>
            <span className="health-stat-label">运行中</span>
          </div>
          <div className="health-stat-item">
            <span className="health-stat-value">{stats?.crashes24h ?? '—'}</span>
            <span className="health-stat-label">24h 崩溃</span>
          </div>
          <div className="health-stat-item">
            <span className="health-stat-value">{fmtBytes(stats?.memBytes)}</span>
            <span className="health-stat-label">内核内存</span>
          </div>
        </div>
      </SettingsRow>
      <SettingsRow name="插件明细" desc="plugin.list（state/loadMode/depsState）">
        <table className="health-table">
          <thead>
            <tr>
              <th>插件</th>
              <th>状态</th>
              <th>loadMode</th>
              <th>depsState</th>
            </tr>
          </thead>
          <tbody>
            {plugins.map((p) => (
              <tr key={p.id}>
                <td>{p.name ?? p.id}</td>
                <td>
                  <Tag variant={stateTag(p.state)}>{p.state ?? 'unknown'}</Tag>
                </td>
                <td>{p.loadMode ?? '—'}</td>
                <td>{p.depsState ?? '—'}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </SettingsRow>
      <SettingsRow name="busy 合规诊断" desc="§6.5-3：超阈值未声明 busy 的在途调用 → E_BUSY_UNDECLARED（warn 不杀）">
        {violations.length === 0 ? (
          <EmptyState message="无违规：所有在途调用均声明 busy 或未超阈值" />
        ) : (
          <table className="health-table">
            <thead>
              <tr>
                <th>插件</th>
                <th>诊断</th>
                <th>方法</th>
                <th>在途耗时</th>
                <th>阈值</th>
              </tr>
            </thead>
            <tbody>
              {violations.map((e, i) => (
                <tr key={`${e.pluginId}-${i}`} className="health-violation">
                  <td>{e.pluginId}</td>
                  <td>
                    <Tag variant="warn">busy_undeclared</Tag>
                  </td>
                  <td>{e.method ?? '—'}</td>
                  <td>{e.inflightMs ?? '—'} ms</td>
                  <td>{e.thresholdMs ?? '—'} ms</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </SettingsRow>
    </SettingsSection>
  )
}
