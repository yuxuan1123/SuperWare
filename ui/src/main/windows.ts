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

/**
 * raiseWindow：窗口抬升统一序列（U-1 修复，2026-12-03 拍板）。
 * 顺序：不可见则 show →（Windows）一次非持久置顶抬升 → moveTop → 可聚焦则 focus。
 * 新窗 ready-to-show 与 win-proxy/overlay 复用分支统一走本函数，禁止散写
 * show/focus 短序列（此前复用分支只有 restore+focus，已开窗被主窗/先开窗压住）。
 *
 * preserveAlwaysOnTop：持久置顶窗（overlay，§12.3）必须传 true——跳过非持久
 * 抬升，否则 setAlwaysOnTop(false) 会抹掉 overlay 的持久置顶语义。
 */
export function raiseWindow(
  win: BrowserWindow,
  opts?: { preserveAlwaysOnTop?: boolean },
): void {
  if (!win.isVisible()) win.show()
  // Windows：置顶后立即取消，仅改变 z-order 一次，不留持久 alwaysOnTop（overlay 除外）。
  if (process.platform === 'win32' && !opts?.preserveAlwaysOnTop) {
    win.setAlwaysOnTop(true)
    win.setAlwaysOnTop(false)
  }
  win.moveTop()
  if (win.isFocusable()) win.focus()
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
  // U-3 修复（2026-12-04）：窗口级选项只在调用方**明确给出**时才传进构造器。
  // 显式 `key: undefined` 会被 Chromium 侧的类型转换当成 false（实测：
  // focusable:undefined → WS_EX_NOACTIVATE，主窗点不激活、点不到前台、键盘不进），
  // 因此这里改为条件展开 + focusable 默认 true（仅 overlay 传 false）。
  const wo = opts.winOpts
  const winOpts: Record<string, unknown> = {}
  if (wo?.frame !== undefined) winOpts.frame = wo.frame
  if (wo?.transparent !== undefined) winOpts.transparent = wo.transparent
  if (wo?.fullscreen !== undefined) winOpts.fullscreen = wo.fullscreen
  if (wo?.alwaysOnTop !== undefined) winOpts.alwaysOnTop = wo.alwaysOnTop
  if (wo?.skipTaskbar !== undefined) winOpts.skipTaskbar = wo.skipTaskbar
  if (wo?.resizable !== undefined) winOpts.resizable = wo.resizable
  if (wo?.opacity !== undefined) winOpts.opacity = wo.opacity
  winOpts.focusable = wo?.focusable ?? true
  const win = new BrowserWindow({
    width: opts.width ?? 1080,
    height: opts.height ?? 720,
    minWidth: 800,
    minHeight: 600,
    show: false,
    backgroundColor: wo?.transparent ? '#00000000' : '#f6f2ec',
    ...winOpts,
    webPreferences,
  } as Electron.BrowserWindowConstructorOptions)
  installCsp(win)
  // U-1：ready-to-show 统一走 raiseWindow（只 show 会落在已有窗之下）。
  win.once('ready-to-show', () =>
    raiseWindow(win, { preserveAlwaysOnTop: opts.winOpts?.alwaysOnTop === true }),
  )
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
