// Sidebar（§12.9）：200px 侧栏——搜索框（插件过滤）+ PluginCard 列表 +
// 底部设置入口。tags 分组随 G 段资产/tags 数据落地（本段先搜索过滤）。
import React, { useState } from 'react'
import { PluginCard } from '../components'

export interface SidebarPlugin {
  id: string
  name: string
  state?: string
}

function stateToTag(state?: string): 'on' | 'off' | 'done' | 'warn' {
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

export interface SidebarProps {
  plugins: SidebarPlugin[]
  activeId: string | null
  settingsOpen: boolean
  onSelect: (id: string) => void
  onOpenSettings: () => void
}

export function Sidebar({
  plugins,
  activeId,
  settingsOpen,
  onSelect,
  onOpenSettings,
}: SidebarProps): React.JSX.Element {
  const [query, setQuery] = useState('')
  const q = query.trim().toLowerCase()
  const visible = q ? plugins.filter((p) => p.name.toLowerCase().includes(q)) : plugins
  return (
    <aside className="sidebar">
      <div className="sidebar-search">
        <input
          className="field-input"
          placeholder="搜索插件"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
        />
      </div>
      <ul className="sidebar-list">
        {visible.map((p) => (
          <li key={p.id} style={{ listStyle: 'none' }}>
            <PluginCard
              name={p.name}
              status={stateToTag(p.state)}
              active={activeId === p.id}
              onSelect={() => onSelect(p.id)}
            />
          </li>
        ))}
        {visible.length === 0 && (
          // 区分两种空态：未搜索却空 = 插件未登记/无 app；搜索后空 = 无匹配。
          <li className="welcome-text">{q ? '无匹配插件' : '暂无可用插件'}</li>
        )}
      </ul>
      <div className="sidebar-foot">
        <button
          type="button"
          className={`btn btn-ghost${settingsOpen ? ' is-active' : ''}`}
          onClick={onOpenSettings}
        >
          设置
        </button>
      </div>
    </aside>
  )
}
