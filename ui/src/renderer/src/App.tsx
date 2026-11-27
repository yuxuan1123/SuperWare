// App.tsx：B 段最小渲染（§12.9 布局骨架占位；F 段补全主窗 chrome）。
// 侧栏占位 + 内容区占位 + 状态栏（内核连接状态点：已连接青瓷/未连接朱砂）。
import { useEffect } from 'react'
import { useKernelStore } from './store/kernel'

export default function App(): React.JSX.Element {
  const connected = useKernelStore((s) => s.connected)
  const port = useKernelStore((s) => s.port)
  const pluginCount = useKernelStore((s) => s.plugins.length)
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
          }}
        >
          <h3 style={{ margin: '0 0 12px' }}>插件（{pluginCount}）</h3>
          <p style={{ color: '#9a8f80', fontSize: 13 }}>侧栏占位（F 段：tags 分组 + PluginCard）</p>
        </aside>
        <main style={{ flex: 1, padding: 24, overflow: 'auto' }}>
          <h2 style={{ margin: 0 }}>SuperWare 宿主</h2>
          <p style={{ color: '#6d6457' }}>内容区占位（E 段：设置面板；F 段：命令面板）</p>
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
