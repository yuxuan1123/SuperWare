// bridge.ts：ipcMain typed channels 注册表（§12.1/§13.1）。
// 白名单外 channel / RPC 方法一律拒绝——渲染进程被攻破时的最小暴露面。
import { ipcMain, type BrowserWindow } from 'electron'
import type { KernelClient } from './kernel'

export const CHANNELS = {
  kernelRpc: 'kernel:rpc',
  kernelEvent: 'kernel:event',
  winMinimize: 'win:minimize',
  winToggleMaximize: 'win:toggle-maximize',
  winClose: 'win:close',
} as const

/**
 * 渲染层可调用的 RPC 方法白名单（§13.1 最小面）。
 * B 段：状态查询 + 基本控制；后续段落按需扩展（改动点仅此一处）。
 */
export const RPC_WHITELIST: ReadonlySet<string> = new Set([
  'kernel.ping',
  'kernel.version',
  'kernel.stats',
  'plugin.list',
  'plugin.start',
  'plugin.stop',
  'plugin.call',
])

interface RpcRequest {
  method: string
  params?: unknown
}

export function registerBridge(kernel: KernelClient, getWin: () => BrowserWindow | null): void {
  ipcMain.handle(CHANNELS.kernelRpc, (_event, req: RpcRequest) => {
    if (typeof req?.method !== 'string' || !RPC_WHITELIST.has(req.method)) {
      return Promise.reject({
        code: -32_605,
        message: `E_PERMISSION_DENIED: 方法不在宿主白名单: ${req?.method ?? '<missing>'}`,
      })
    }
    return kernel.rpc(req.method, req.params)
  })

  ipcMain.handle(CHANNELS.winMinimize, () => getWin()?.minimize())
  ipcMain.handle(CHANNELS.winToggleMaximize, () => {
    const win = getWin()
    if (!win) return
    if (win.isMaximized()) win.unmaximize()
    else win.maximize()
  })
  ipcMain.handle(CHANNELS.winClose, () => getWin()?.close())
}

export function forwardKernelEvents(
  kernel: KernelClient,
  getWin: () => BrowserWindow | null,
): void {
  kernel.onEvent((ev) => {
    const win = getWin()
    if (win && !win.isDestroyed()) win.webContents.send(CHANNELS.kernelEvent, ev)
  })
  kernel.on('state-resync', (payload: unknown) => {
    const win = getWin()
    if (win && !win.isDestroyed()) win.webContents.send(CHANNELS.kernelEvent, payload)
  })
}
