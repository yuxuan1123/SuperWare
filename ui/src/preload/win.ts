// 插件独立子窗口 preload（§12.3 方式 2）：最小 octWin 暴露面。
// 绝不暴露完整 node/ipcRenderer（与主窗 preload 同原则）。
import { clipboard, contextBridge, ipcRenderer } from 'electron'

// 本窗插件 id（win-proxy additionalArguments 注入；缺省空串 → 无缺省目标）。
const pluginIdArg = (process.argv.find((a) => a.startsWith('--oct-plugin-id=')) ?? '').slice(
  '--oct-plugin-id='.length,
)

const octWin = {
  minimize: (): Promise<void> => ipcRenderer.invoke('win:minimize'),
  maximize: (): Promise<void> => ipcRenderer.invoke('win:toggle-maximize'),
  close: (): Promise<void> => ipcRenderer.invoke('win:close'),
  copyText: async (text: string): Promise<void> => {
    clipboard.writeText(String(text))
  },
  // 子窗桥（U-2 配套，文档外扩展）：子窗无 iframe 会话，经 win:rpc 走宿主
  // RPC_WHITELIST（pluginId 由宿主注入，页面不可伪造）。
  rpc: (method: string, params?: unknown): Promise<unknown> =>
    ipcRenderer.invoke('win:rpc', { pluginId: pluginIdArg, method, params }),
  // overlay 三件（§12.3 方式 3）：宿主 overlay 能力落地（F 段）后接线。
  openOverlay: (pluginId?: string): Promise<void> =>
    ipcRenderer.invoke('overlay:open', String(pluginId ?? pluginIdArg)),
  closeOverlay: (pluginId?: string): Promise<void> =>
    ipcRenderer.invoke('overlay:close-any', String(pluginId ?? pluginIdArg)),
  overlayPhase: (pluginId?: string): Promise<string> =>
    ipcRenderer.invoke('overlay:phase-any', String(pluginId ?? pluginIdArg)),
  onMaxState: (): Promise<never> =>
    Promise.reject(new Error('E_METHOD_NOT_FOUND: onMaxState（F 段落地）')),
}

contextBridge.exposeInMainWorld('octWin', octWin)
