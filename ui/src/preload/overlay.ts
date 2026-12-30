// preload/overlay.ts：overlay 窗 preload（§12.3 方式 3）。
// 暴露最小 octOverlay：桥注入（oct-frame.js connect({injected}) 消费）+
// 相位查询 + 自身关闭。绝不暴露 node/ipcRenderer 全量。
// 桥协议与普通插件完全一致：会话子 token 主进程签发，白名单/审计走
// bridge.ts dispatchFrameRpc（无私有通道）。
import { contextBridge, ipcRenderer } from 'electron'

// injected bridge：oct-frame.js Client 需要 {postMessage, addEventListener,
// removeEventListener} 三件（host=listen=injected）。
const listeners = new Map<(ev: { data: unknown }) => void, () => void>()
const bridge = {
  postMessage: (msg: unknown): void => {
    ipcRenderer.send('overlay:frame-msg', msg)
  },
  addEventListener: (type: string, fn: (ev: { data: unknown }) => void): void => {
    if (type !== 'message' || listeners.has(fn)) return
    const relay = (_e: unknown, msg: unknown): void => {
      fn({ data: msg })
    }
    ipcRenderer.on('overlay:frame-msg', relay)
    listeners.set(fn, () => ipcRenderer.removeListener('overlay:frame-msg', relay))
  },
  removeEventListener: (type: string, fn: (ev: { data: unknown }) => void): void => {
    if (type !== 'message') return
    const off = listeners.get(fn)
    if (off) {
      off()
      listeners.delete(fn)
    }
  },
}

contextBridge.exposeInMainWorld('octOverlay', {
  /** oct-frame.js 注入桥：connect({ injected: window.octOverlay.bridge })。 */
  bridge,
  /** 当前 overlay 相位（idle/active/closing）。 */
  phase: (): Promise<string> => ipcRenderer.invoke('overlay:phase'),
  /** 页面主动请求关闭（closing 相位后宿主销毁窗口）。 */
  close: (): Promise<void> => ipcRenderer.invoke('overlay:close'),
  /** 选区阶段切换鼠标模式（true=接收鼠标；false=恢复固定穿透，M6 A1）。 */
  setInteractive: (interactive: boolean): Promise<boolean> =>
    ipcRenderer.invoke('overlay:set-interactive', interactive === true),
  /** 查询当前交互模式（诊断/自动化验证用）。 */
  isInteractive: (): Promise<boolean> => ipcRenderer.invoke('overlay:interactive-state'),
})
