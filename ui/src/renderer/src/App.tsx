// App.tsx：主窗布局（§12.9 titlebar/sidebar/content/statusbar）由 theme.css 类
// 与组件库拼装（§12.6 U2 组件即契约）；内容区承载插件 iframe（C 段）。
// F 段接线：titlebar 窗口控制（win-proxy min/max/close）、无边框窗口、
// 侧栏 tags 分组、命令面板。所有样式经令牌，禁散写色值（§12.6 U1）。
// E 段接线：主窗标题由 sectionsgen 派生（§12.4 唯一真源）；设置页路由
// #/settings/{a..l}，data-sec 锚点同源。
import { useEffect, useState } from 'react'
import { openFrame, makeEventForwarder } from './frame-bridge'
import { useKernelStore } from './store/kernel'
import { PluginCard, StatusBar, EmptyState } from './components'
import { SECTIONS, DEFAULT_ROUTE, deriveMainTitle } from '../generated/sections-derived'
import { SettingsPage } from './pages/Settings/SettingsPage'

interface PluginSummary {
  id?: string
  name?: string
  state?: string
}

/** FrameMount：把 frame-bridge 创建的 iframe 挂进 React 树（ref 回调挂载，
 * React 不直接管理该节点；unmount 时随容器移除）。 */
function FrameMount({ iframe }: { iframe: HTMLIFrameElement }): React.JSX.Element {
  const ref = (el: HTMLDivElement | null): void => {
    if (el && el.childElementCount === 0) el.appendChild(iframe)
  }
  return <div ref={ref} className="content-host" />
}

/** PluginHost：选中插件 → 懒加载 iframe（§12.3 方式 1；首次展开才设 src）。 */
function PluginHost({ pluginId }: { pluginId: string }): React.JSX.Element {
  const [opened, setOpened] = useState<{
    sessionId: string
    origin: string
    iframe: HTMLIFrameElement
  } | null>(null)
  const [failed, setFailed] = useState(false)

  useEffect(() => {
    let disposed = false
    let offFrame: (() => void) | null = null
    let offEvent: (() => void) | null = null
    setOpened(null)
    setFailed(false)
    void (async () => {
      try {
        const o = await openFrame(pluginId)
        if (disposed) {
          o.off()
          return
        }
        offFrame = o.off
        offEvent = window.octHost.onEvent(
          makeEventForwarder(o.sessionId, pluginId, o.origin),
        )
        setOpened({ sessionId: o.sessionId, origin: o.origin, iframe: o.iframe })
      } catch {
        if (!disposed) setFailed(true)
      }
    })()
    return () => {
      disposed = true
      offFrame?.()
      offEvent?.()
    }
  }, [pluginId])

  if (failed) return <p className="welcome-text">插件 UI 加载失败</p>
  if (!opened) return <p className="welcome-text">加载插件 UI…</p>
  return <FrameMount iframe={opened.iframe} />
}

/** 侧栏项状态点：映射 plugin.state → Tag 变体（§12.10 Tag 语义）。 */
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

/** 主窗标题：默认 + 设置页面板名后缀（sectionsgen 派生，禁手写）。 */
function titleFromHash(): string {
  const hash = window.location.hash.replace(/^#/, '')
  const sec = SECTIONS.find((s) => s.route === hash)
  return deriveMainTitle(sec?.title)
}

export default function App(): React.JSX.Element {
  const connected = useKernelStore((s) => s.connected)
  const port = useKernelStore((s) => s.port)
  const plugins = useKernelStore((s) => s.plugins) as PluginSummary[]
  const [activeId, setActiveId] = useState<string | null>(null)
  const [view, setView] = useState<'home' | 'settings'>('home')
  const [winTitle, setWinTitle] = useState<string>(titleFromHash)

  useEffect(() => useKernelStore.getState().init(), [])
  useEffect(() => {
    const sync = (): void => {
      const hash = window.location.hash.replace(/^#/, '')
      if (hash.startsWith('/settings/')) setView('settings')
      setWinTitle(titleFromHash())
    }
    window.addEventListener('hashchange', sync)
    return () => window.removeEventListener('hashchange', sync)
  }, [])

  const openSettings = (): void => {
    setView('settings')
    setWinTitle(deriveMainTitle())
    window.location.hash = DEFAULT_ROUTE
  }
  const backHome = (): void => {
    setView('home')
    setWinTitle(deriveMainTitle())
  }

  return (
    <div className="app-frame">
      <header className="titlebar">
        <span className="titlebar-logo" aria-hidden="true">
          ◇
        </span>
        <span className="titlebar-title">{winTitle}</span>
        <div className="titlebar-ctrls">
          <button type="button" className="titlebar-btn" aria-label="最小化">
            ─
          </button>
          <button type="button" className="titlebar-btn" aria-label="最大化">
            □
          </button>
          <button type="button" className="titlebar-btn is-close" aria-label="关闭">
            ×
          </button>
        </div>
      </header>
      <div className="app-body">
        <aside className="sidebar">
          <div className="sidebar-search">
            <input className="field-input" placeholder="搜索插件（F 段）" disabled />
          </div>
          <ul className="sidebar-list">
            {plugins.map((p) => (
              <li key={p.id} style={{ listStyle: 'none' }}>
                <PluginCard
                  name={p.name ?? p.id ?? ''}
                  status={stateToTag(p.state)}
                  active={activeId === p.id}
                  onSelect={() => {
                    setActiveId(p.id ?? null)
                    backHome()
                  }}
                />
              </li>
            ))}
          </ul>
          <div className="sidebar-foot">
            <button
              type="button"
              className={`btn btn-ghost${view === 'settings' ? ' is-active' : ''}`}
              onClick={openSettings}
            >
              设置
            </button>
          </div>
        </aside>
        <main className="content">
          {view === 'settings' ? (
            <SettingsPage />
          ) : activeId ? (
            <PluginHost pluginId={activeId} />
          ) : (
            <div className="welcome">
              <h2 className="welcome-title">SuperWare 宿主</h2>
              <EmptyState
                icon={<span aria-hidden="true">◇</span>}
                message="选中左侧插件打开其 UI；点「设置」打开设置面板（F 段：命令面板）"
              />
            </div>
          )}
        </main>
      </div>
      <StatusBar
        kernelHealthy={connected}
        pluginSummary={connected ? `内核已连接 :${port ?? '?'}` : '内核未连接（重连中…）'}
        version="octplugin-host 2.0.0"
      />
    </div>
  )
}
