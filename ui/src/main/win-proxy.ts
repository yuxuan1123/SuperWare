// win-proxy.ts：win:openPluginWindow（§12.3 方式 2）。
// 独立子窗口：经 windows.ts 工厂（五项开关强制），注入专用 preload
// （out/preload/win.js），暴露最小 octWin（§12.3 清单），绝不暴露完整
// node/ipcRenderer。
import type { BrowserWindow } from 'electron'
import { join } from 'node:path'
import { createWindow } from './windows'

export interface PluginWindowOpts {
  pluginId: string
  page: string
  title: string
  width?: number
  height?: number
  frameless?: boolean
  /** 内核静态服务 origin（http://127.0.0.1:<port>）。 */
  origin: string
}

export function openPluginWindow(opts: PluginWindowOpts): BrowserWindow {
  const win = createWindow({
    width: opts.width ?? 480,
    height: opts.height ?? 320,
    webPreferences: { preload: join(__dirname, '../preload/win.js') },
  })
  win.setTitle(opts.title)
  if (opts.frameless) {
    win.setMenuBarVisibility(false)
  }
  void win.loadURL(`${opts.origin}/plugin/${opts.pluginId}/ui/${opts.page}`)
  return win
}
