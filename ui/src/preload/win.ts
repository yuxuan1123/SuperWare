// 插件独立子窗口 preload（§12.3 方式 2）：最小 octWin 暴露面。
// 绝不暴露完整 node/ipcRenderer（与主窗 preload 同原则）。
import { clipboard, contextBridge, ipcRenderer } from 'electron'

const octWin = {
  minimize: (): Promise<void> => ipcRenderer.invoke('win:minimize'),
  maximize: (): Promise<void> => ipcRenderer.invoke('win:toggle-maximize'),
  close: (): Promise<void> => ipcRenderer.invoke('win:close'),
  copyText: async (text: string): Promise<void> => {
    clipboard.writeText(String(text))
  },
  // overlay 三件属 F 段（宿主 overlay 能力落地后接线；当前 stub 占位）。
  openOverlay: (): Promise<never> =>
    Promise.reject(new Error('E_METHOD_NOT_FOUND: openOverlay（F 段落地）')),
  closeOverlay: (): Promise<never> =>
    Promise.reject(new Error('E_METHOD_NOT_FOUND: closeOverlay（F 段落地）')),
  overlayPhase: (): Promise<never> =>
    Promise.reject(new Error('E_METHOD_NOT_FOUND: overlayPhase（F 段落地）')),
  onMaxState: (): Promise<never> =>
    Promise.reject(new Error('E_METHOD_NOT_FOUND: onMaxState（F 段落地）')),
}

contextBridge.exposeInMainWorld('octWin', octWin)
