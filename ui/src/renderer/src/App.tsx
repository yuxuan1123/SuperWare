// App.tsx：主窗布局（§12.9 titlebar/sidebar/content/statusbar）由 theme.css 类
// 与组件库拼装（§12.6 U2 组件即契约）；内容区承载插件 iframe（C 段）。
// F 段接线：titlebar 窗口控制（win-proxy min/max/close）、无边框窗口、
// 侧栏 tags 分组、命令面板。所有样式经令牌，禁散写色值（§12.6 U1）。
// E 段接线：主窗标题由 sectionsgen 派生（§12.4 唯一真源）；设置页路由
// #/settings/{a..l}，data-sec 锚点同源。
import { useEffect, useState } from 'react'
import { openFrame, makeEventForwarder } from './frame-bridge'
import { useKernelStore } from './store/kernel'
import { StatusBar } from './components'
import { TitleBar } from './layout/TitleBar'
import { Sidebar } from './layout/Sidebar'
import { SECTIONS, DEFAULT_ROUTE, deriveMainTitle } from '../generated/sections-derived'
import { SettingsPage } from './pages/Settings/SettingsPage'
import { Home } from './pages/Home'
import { Palette } from './palette/Palette'
import { BuiltinEntry } from './pages/BuiltinEntry'

/** FrameMount：把 frame-bridge 创建的 iframe 挂进 React 树（ref 回调挂载，
 * React 不直接管理该节点；unmount 时随容器移除）。 */
function FrameMount({ iframe }: { iframe: HTMLIFrameElement }): React.JSX.Element {
  const ref = (el: HTMLDivElement | null): void => {
    if (el && el.childElementCount === 0) el.appendChild(iframe)
  }
  return <div ref={ref} className="content-host" />
}

/** PluginHost：选中插件 → 懒加载 iframe（§12.3 方式 1；首次展开才设 src）。
 *  U-2：manifest 无 ui 声明的 app（如 conversion）走宿主内置入口页（BuiltinEntry），
 *  不渲染 iframe、不白屏。 */
function PluginHost({ pluginId, pluginName }: { pluginId: string; pluginName?: string }): React.JSX.Element {
  const [opened, setOpened] = useState<{
    sessionId: string
    origin: string
    hasUi: boolean
    iframe: HTMLIFrameElement | null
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
        if (o.hasUi && o.iframe) {
          offEvent = window.octHost.onEvent(
            makeEventForwarder(o.sessionId, pluginId, o.origin),
          )
        }
        setOpened({
          sessionId: o.sessionId,
          origin: o.origin,
          hasUi: o.hasUi,
          iframe: o.iframe,
        })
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
  if (!opened.hasUi || !opened.iframe) {
    return <BuiltinEntry pluginId={pluginId} pluginName={pluginName} />
  }
  return <FrameMount iframe={opened.iframe} />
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
  // U-2（2026-12-03 拍板）：侧边栏数据源 = store 层派生的 apps（kind==='app'），
  // tool/overlay 不在 store 层进侧栏，渲染层不撒 if。
  const apps = useKernelStore((s) => s.apps)
  const [activeId, setActiveId] = useState<string | null>(null)
  const [view, setView] = useState<'home' | 'settings'>('home')
  const [winTitle, setWinTitle] = useState<string>(titleFromHash)
  const [paletteOpen, setPaletteOpen] = useState(false)

  useEffect(() => useKernelStore.getState().init(), [])
  useEffect(() => {
    const onKey = (e: KeyboardEvent): void => {
      // §12.5：Ctrl+K 命令面板（Esc 关闭由 Palette 内部处理）。
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault()
        setPaletteOpen((v) => !v)
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])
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
      <TitleBar
        title={winTitle}
        onMinimize={() => void window.octHost.win.minimize()}
        onTray={() => void window.octHost.win.tray()}
        onClose={() => void window.octHost.win.close()}
      />
      <div className="app-body">
        <Sidebar
          plugins={apps}
          activeId={activeId}
          settingsOpen={view === 'settings'}
          onSelect={(id) => {
            setActiveId(id)
            backHome()
          }}
          onOpenSettings={openSettings}
        />
        <main className="content">
          {view === 'settings' ? (
            <SettingsPage />
          ) : activeId ? (
            <PluginHost
              pluginId={activeId}
              pluginName={apps.find((p) => p.id === activeId)?.name}
            />
          ) : (
            <Home
              onOpenSettings={openSettings}
              onOpenPalette={() => setPaletteOpen(true)}
            />
          )}
        </main>
      </div>
      <StatusBar
        kernelHealthy={connected}
        pluginSummary={connected ? `内核已连接 :${port ?? '?'}` : '内核未连接（重连中…）'}
        version="octplugin-host 2.0.0"
      />
      {paletteOpen && <Palette onClose={() => setPaletteOpen(false)} />}
    </div>
  )
}
