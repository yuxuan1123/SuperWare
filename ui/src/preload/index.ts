// preload：contextBridge 最小暴露（§12.1/§13.1）。
// 只暴露 rpc（白名单方法集由主进程 bridge.ts 二次校验）、onEvent、
// win.* 最小集；绝不暴露 ipcRenderer 本体（§12.3 方式 2 同原则）。
import { contextBridge, ipcRenderer } from 'electron'

export interface KernelEventPayload {
  source: string
  type: string
  data: unknown
}

const octHost = {
  /** 调内核 RPC（方法白名单在主进程 bridge.ts；未知方法 E_PERMISSION_DENIED）。 */
  rpc: (method: string, params?: unknown): Promise<unknown> =>
    ipcRenderer.invoke('kernel:rpc', { method, params }),
  /** 订阅内核事件广播；返回退订函数。 */
  onEvent: (cb: (ev: KernelEventPayload) => void): (() => void) => {
    const listener = (_event: unknown, ev: KernelEventPayload): void => cb(ev)
    ipcRenderer.on('kernel:event', listener)
    return () => {
      ipcRenderer.removeListener('kernel:event', listener)
    }
  },
  win: {
    minimize: (): Promise<void> => ipcRenderer.invoke('win:minimize'),
    toggleMaximize: (): Promise<void> => ipcRenderer.invoke('win:toggle-maximize'),
    close: (): Promise<void> => ipcRenderer.invoke('win:close'),
  },
  // iframe 桥（§12.3 方式 1）：渲染层是透明管道，主进程 frame.ts 做
  // sessionId/白名单/审计校验。hello 回执含会话子 token（frame.ts 签发），
  // 渲染层只透传不解析。
  frame: {
    open: (pluginId: string): Promise<{
      sessionId: string
      src: string
      whitelist: string[]
      origin: string
      allowSameOrigin: boolean
    }> => ipcRenderer.invoke('frame:open', { pluginId }),
    hello: (sessionId: string): Promise<unknown> =>
      ipcRenderer.invoke('frame:hello', { sessionId }),
    rpc: (sessionId: string, method: string, params?: unknown): Promise<unknown> =>
      ipcRenderer.invoke('frame:rpc', { sessionId, method, params }),
    close: (sessionId: string): Promise<void> =>
      ipcRenderer.invoke('frame:close', { sessionId }),
  },
  // manifest 只读桥（§12.4 E/F/I/L 面板静态声明；主进程 manifest.ts 校验）。
  manifest: {
    read: (pluginId: string): Promise<unknown> =>
      ipcRenderer.invoke('manifest:read', pluginId),
  },
  // 设置读写（§12.4 面板；主进程 settings.ts——内核 settings RPC 落地前内存过渡面）。
  settings: {
    get: (key: string): Promise<unknown> => ipcRenderer.invoke('settings:get', key),
    set: (key: string, value: unknown): Promise<boolean> =>
      ipcRenderer.invoke('settings:set', key, value),
  },
}

export type OctHostApi = typeof octHost

contextBridge.exposeInMainWorld('octHost', octHost)
