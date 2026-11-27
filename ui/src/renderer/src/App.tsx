// App.tsx：B 段最小渲染 + C 段 iframe 承载（§12.9 布局骨架占位；
// F 段补全主窗 chrome 与 PluginCard）。
// 侧栏：插件列表（plugin.list 镜像）→ 点击选中 → 内容区懒加载 iframe。
import { useEffect, useState } from 'react'
import { openFrame, makeEventForwarder } from './frame-bridge'
import { useKernelStore } from './store/kernel'

interface PluginSummary {
  id?: string
  name?: string
}

/** FrameMount：把 frame-bridge 创建的 iframe 挂进 React 树（ref 回调挂载，
 * React 不直接管理该节点；unmount 时随容器移除）。 */
function FrameMount({ iframe }: { iframe: HTMLIFrameElement }): React.JSX.Element {
  const ref = (el: HTMLDivElement | null): void => {
    if (el && el.childElementCount === 0) el.appendChild(iframe)
  }
  return <div ref={ref} style={{ height: '100%' }} />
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

  if (failed) return <p style={{ color: '#b6453c' }}>插件 UI 加载失败</p>
  if (!opened) return <p style={{ color: '#9a8f80' }}>加载插件 UI…</p>
  return <FrameMount iframe={opened.iframe} />
}

export default function App(): React.JSX.Element {
  const connected = useKernelStore((s) => s.connected)
  const port = useKernelStore((s) => s.port)
  const plugins = useKernelStore((s) => s.plugins) as PluginSummary[]
  const [activeId, setActiveId] = useState<string | null>(null)
  useEffect(() => useKernelStore.getState().init(), [])

  return (
    <div style={{ display: 'flex', flexDirection: 'column', height: '100vh' }}>
      <div style={{ display: 'flex', flex: 1, minHeight: 0 }}>
        <aside
          style={{
            width: 200,
            borderRight: '1px solid #e3dcd2',
            padding: 12,
            background: '#faf7f2',
            overflow: 'auto',
          }}
        >
          <h3 style={{ margin: '0 0 12px' }}>插件（{plugins.length}）</h3>
          {plugins.length === 0 && (
            <p style={{ color: '#9a8f80', fontSize: 13 }}>暂无插件（F 段：tags 分组 + PluginCard）</p>
          )}
          <ul style={{ listStyle: 'none', margin: 0, padding: 0 }}>
            {plugins.map((p) => (
              <li key={p.id}>
                <button
                  onClick={() => setActiveId(p.id ?? null)}
                  style={{
                    width: '100%',
                    textAlign: 'left',
                    padding: '6px 10px',
                    border: 'none',
                    borderRadius: 6,
                    cursor: 'pointer',
                    background: activeId === p.id ? '#e8e0d2' : 'transparent',
                  }}
                >
                  {p.name ?? p.id}
                </button>
              </li>
            ))}
          </ul>
        </aside>
        <main style={{ flex: 1, padding: 16, display: 'flex', flexDirection: 'column', overflow: 'hidden' }}>
          {activeId ? (
            <PluginHost pluginId={activeId} />
          ) : (
            <div style={{ padding: 8 }}>
              <h2 style={{ margin: 0 }}>SuperWare 宿主</h2>
              <p style={{ color: '#6d6457' }}>
                选中左侧插件打开其 UI（E 段：设置面板；F 段：命令面板）
              </p>
            </div>
          )}
        </main>
      </div>
      <footer
        style={{
          height: 24,
          borderTop: '1px solid #e3dcd2',
          display: 'flex',
          alignItems: 'center',
          gap: 8,
          padding: '0 12px',
          fontSize: 12,
          background: '#faf7f2',
        }}
      >
        <span
          style={{
            width: 8,
            height: 8,
            borderRadius: '50%',
            background: connected ? '#2f7d68' : '#b6453c',
          }}
        />
        <span>{connected ? `内核已连接 :${port ?? '?'}` : '内核未连接（重连中…）'}</span>
        <span style={{ marginLeft: 'auto', color: '#9a8f80' }}>octplugin-host 2.0.0</span>
      </footer>
    </div>
  )
}
