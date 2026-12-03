// win-proxy.ts：win:openPluginWindow（§12.3 方式 2）。
// 独立子窗口：经 windows.ts 工厂（五项开关强制），注入专用 preload
// （out/preload/win.js），暴露最小 octWin（§12.3 清单），绝不暴露完整
// node/ipcRenderer。
import type { BrowserWindow } from 'electron'
import { join } from 'node:path'
import { createWindow, raiseWindow } from './windows'

export interface PluginWindowOpts {
  pluginId: string
  page: string
  title: string
  width?: number
  height?: number
  frameless?: boolean
  /** 内核静态服务 origin（http://127.0.0.1:<port>）。 */
  origin: string
  /** singleton 默认 true（§12.5 HotkeyWindowDecl）：同一 pluginId+page 复用窗口。 */
  singleton?: boolean
}

const singletonWins = new Map<string, BrowserWindow>()

export function openPluginWindow(opts: PluginWindowOpts): BrowserWindow {
  const key = `${opts.pluginId}/${opts.page}`
  const existing = singletonWins.get(key)
  if (existing && opts.singleton !== false && !existing.isDestroyed()) {
    // U-1：复用分支 restore? → show → moveTop → focus（统一走 raiseWindow，
    // 不再散写 restore+focus——缺 show/moveTop 会导致切回被主窗/先开窗压住）。
    if (existing.isMinimized()) existing.restore()
    raiseWindow(existing)
    return existing
  }
  const win = createWindow({
    width: opts.width ?? 480,
    height: opts.height ?? 320,
    webPreferences: {
      preload: join(__dirname, '../preload/win.js'),
      // preload 读 process.argv 获得本窗 pluginId（octWin.openOverlay 缺省目标）。
      additionalArguments: [`--oct-plugin-id=${opts.pluginId}`],
    },
  })
  win.setTitle(opts.title)
  if (opts.frameless) {
    win.setMenuBarVisibility(false)
  }
  if (opts.singleton !== false) {
    singletonWins.set(key, win)
    win.on('closed', () => {
      if (singletonWins.get(key) === win) singletonWins.delete(key)
    })
  }
  void win.loadURL(`${opts.origin}/plugin/${opts.pluginId}/ui/${opts.page}`)
  return win
}
