// ★ 窗口安全工厂（§12.2）——全应用唯一 webPreferences 来源。
//
// 三条禁令（§12.6 总原则 + §12.2 MUST）：
//  1. 任何新窗口 / webview 必须经 createWindow 工厂，禁止散写 new BrowserWindow
//     （H 段 CI 用 AST/正则检查兜底）。
//  2. 禁止在任何模块重新打开 nodeIntegration、关闭 contextIsolation / sandbox /
//     webSecurity；SECURE_PREFS 是本文件唯一的 webPreferences 事实来源。
//  3. 禁止绕过本文件注入或改写 CSP —— CSP 字符串只在本文件维护，
//     windows.test.ts 做精确匹配防回归漂移。
//
// §12.3：webview guest 一律白名单 host + sandbox 属性（C 段 iframe 桥接入时
// 在 createWindow 的 opts 中传递，不经其它途径）。
import { BrowserWindow, session, type WebPreferences } from 'electron'
import { join } from 'node:path'

/** §12.2 SECURE_PREFS 五项（精确照文档，顺序即文档顺序）。 */
export const SECURE_PREFS: WebPreferences = {
  nodeIntegration: false,
  contextIsolation: true,
  sandbox: true,
  webSecurity: true,
  preload: join(__dirname, '../preload/index.js'),
}

/**
 * §12.2 CSP 统一注入。
 * connect-src ws://127.0.0.1:*：Chromium 对 ws scheme 的端口通配支持有限，
 * 冒烟（--smoke）实测若被拦，则显式补 http://127.0.0.1:* 双 scheme。
 * frame-src http://127.0.0.1:*：已裁决回写 §12.2 正文（§12.2 原串未含
 * frame-src，回落 default-src 'self' 拦截 §12.3 插件页 iframe；多 CSP
 * 头为交集语义不可绕过，只能增补本指令）。
 */
export const CSP =
  "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; connect-src ws://127.0.0.1:*; frame-src http://127.0.0.1:*"

export interface CreateWindowOpts {
  /** 附加 webPreferences（webview guest 白名单等，C 段用；不允许覆盖五项开关）。 */
  webPreferences?: WebPreferences
  width?: number
  height?: number
  /** 窗口级选项（overlay 等特殊形态；主窗不传走默认）。 */
  winOpts?: {
    frame?: boolean
    transparent?: boolean
    fullscreen?: boolean
    alwaysOnTop?: boolean
    skipTaskbar?: boolean
    resizable?: boolean
    focusable?: boolean
    opacity?: number
  }
  /** false：跳过默认 renderer 加载（overlay 窗自行 loadURL 插件页）。 */
  autoLoad?: boolean
}

/**
 * installCsp：经响应头注入 CSP（只对主窗生产加载 file:// 生效）。
 * dev 模式（ELECTRON_RENDERER_URL 走 Vite dev server）不注入——
 * HMR 的 ws://localhost:* 与 connect-src 冲突（文档外扩展，PROBLEMS.md）。
 */
export function installCsp(win: BrowserWindow): void {
  if (process.env['ELECTRON_RENDERER_URL']) return
  win.webContents.session.webRequest.onHeadersReceived(
    { urls: ['file://*'] },
    (details, callback) => {
      callback({
        responseHeaders: {
          ...details.responseHeaders,
          'Content-Security-Policy': [CSP],
        },
      })
    },
  )
}

/** createWindow：全应用唯一的 BrowserWindow 创建出口（§12.2 MUST）。 */
export function createWindow(opts: CreateWindowOpts = {}): BrowserWindow {
  const webPreferences: WebPreferences = {
    ...SECURE_PREFS,
    ...opts.webPreferences,
    // 五项开关不可被 opts 覆盖（工厂 MUST 的最后防线）。
    nodeIntegration: false,
    contextIsolation: true,
    sandbox: true,
    webSecurity: true,
  }
  const win = new BrowserWindow({
    width: opts.width ?? 1080,
    height: opts.height ?? 720,
    minWidth: 800,
    minHeight: 600,
    show: false,
    backgroundColor: opts.winOpts?.transparent ? '#00000000' : '#f6f2ec',
    frame: opts.winOpts?.frame,
    transparent: opts.winOpts?.transparent,
    fullscreen: opts.winOpts?.fullscreen,
    alwaysOnTop: opts.winOpts?.alwaysOnTop,
    skipTaskbar: opts.winOpts?.skipTaskbar,
    resizable: opts.winOpts?.resizable,
    focusable: opts.winOpts?.focusable,
    opacity: opts.winOpts?.opacity,
    webPreferences,
  })
  installCsp(win)
  win.once('ready-to-show', () => win.show())
  if (opts.autoLoad === false) return win
  if (process.env['ELECTRON_RENDERER_URL']) {
    void win.loadURL(process.env['ELECTRON_RENDERER_URL'])
  } else {
    void win.loadFile(join(__dirname, '../renderer/index.html'))
  }
  return win
}

/** 测试/冒烟辅助：清理注入的 CSP 监听（幂等，不影响生产路径）。 */
export function clearCspHooks(): void {
  session.defaultSession.webRequest.onHeadersReceived(null)
}
