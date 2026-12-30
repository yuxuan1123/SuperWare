// overlay.ts：overlay 窗（§12.3 方式 3：kind:"overlay" 插件，宿主开
// 全屏透明置顶、鼠标穿透窗；与普通插件相同的桥协议——会话子 token 由
// frame.ts 签发、白名单/审计走 bridge.ts dispatchFrameRpc，无私有通道）。
// M6 A1：内核事件按插件归属过滤转发（标准桥 evt 帧）+ 选区阶段交互模式
// （默认固定穿透，结束/取消/关窗立即恢复）。
// 超时自动回收（文档未给时长，自设计 30s，PROBLEMS.md 登记）。
// 暴露面（§12.3 方式 3）：openOverlay/closeOverlay/overlayPhase。
import { ipcMain, type BrowserWindow, type WebContents } from 'electron'
import { join } from 'node:path'
import { dispatchFrameHello, dispatchFrameRpc, pluginEventFrame, type BridgeDeps, type KernelEventLike } from './bridge'
import { loadUiDecl } from './frame'
import { readManifestView } from './manifest'
import { createWindow, raiseWindow } from './windows'

export type OverlayPhase = 'idle' | 'active' | 'closing'

/** overlay 窗与桥会话绑定（webContents.id → sessionId）。 */
const overlaySessions = new Map<number, { pluginId: string; sessionId: string }>()
/** pluginId → 当前 overlay 窗。 */
const overlayWins = new Map<string, BrowserWindow>()
const overlayPhases = new Map<string, OverlayPhase>()
/** pluginId → 当前是否处于交互模式（false = 固定鼠标穿透）。 */
const overlayInteractive = new Map<string, boolean>()

let defaultTimeoutMs = 30_000
let depsRef: OverlayDeps | null = null

export function setOverlayTimeout(ms: number): void {
  defaultTimeoutMs = ms
}

/** 相位变化广播（主窗 renderer 订阅）。 */
function broadcastPhase(
  pluginId: string,
  phase: OverlayPhase,
  getWin: () => BrowserWindow | null,
): void {
  const win = getWin()
  if (win && !win.isDestroyed()) {
    win.webContents.send('kernel:event', {
      source: 'host',
      type: 'overlay.phase',
      data: { pluginId, phase },
    })
  }
}

export function phaseOf(pluginId: string): OverlayPhase {
  return overlayPhases.get(pluginId) ?? 'idle'
}

/** isOverlayInteractive：当前 overlay 是否交互模式（false = 鼠标穿透）。 */
export function isOverlayInteractive(pluginId: string): boolean {
  return overlayInteractive.get(pluginId) === true
}

/** applyOverlayInteractive：切换选区交互/固定穿透（M6 A1）。
 *  interactive=true → setIgnoreMouseEvents(false)（可接收鼠标）；
 *  其余一律恢复 setIgnoreMouseEvents(true,{forward:true})。 */
function applyOverlayInteractive(pluginId: string, interactive: boolean): boolean {
  const win = overlayWins.get(pluginId)
  if (!win || win.isDestroyed()) {
    overlayInteractive.delete(pluginId)
    return false
  }
  overlayInteractive.set(pluginId, interactive)
  win.setIgnoreMouseEvents(!interactive, { forward: true })
  return interactive
}

/** forwardOverlayKernelEvent：按插件归属过滤内核事件并转发给对应 overlay 会话
 *  （M6 A1）。只投递 source === 该 overlay 插件的事件（标准桥 evt 帧），
 *  内核事件与其他插件事件不广播越权。 */
export function forwardOverlayKernelEvent(ev: KernelEventLike): void {
  for (const [wcId, binding] of overlaySessions) {
    const frame = pluginEventFrame(ev, binding.pluginId)
    if (!frame) continue
    const win = overlayWins.get(binding.pluginId)
    if (!win || win.isDestroyed() || win.webContents.id !== wcId) continue
    win.webContents.send('overlay:frame-msg', frame)
  }
}

export interface OverlayDeps extends BridgeDeps {
  root: string
  getWin: () => BrowserWindow | null
  getOrigin: () => string | null
}

/** openOverlay：校验 kind → 签发桥会话 → 建全屏透明穿透窗。 */
export async function openOverlay(
  deps: OverlayDeps,
  pluginId: string,
  opts?: { timeoutMs?: number },
): Promise<void> {
  const origin = deps.getOrigin()
  if (!origin) throw { code: -32_009, message: 'E_KERNEL_NOT_READY: 内核未就绪' }
  const existing = overlayWins.get(pluginId)
  if (existing && !existing.isDestroyed()) {
    // U-1：复用分支统一 raiseWindow（preserveAlwaysOnTop：overlay 持久置顶
    // 不可被非持久抬升序列抹掉；focusable:false 由 raiseWindow 内部跳过 focus）。
    raiseWindow(existing, { preserveAlwaysOnTop: true })
    return
  }
  const mv = await readManifestView(deps.root, pluginId)
  if (!mv || mv.kind !== 'overlay') {
    throw { code: -32_602, message: `E_INVALID_PARAMS: 插件非 overlay 形态: ${pluginId}` }
  }
  const issued = deps.frames.issueSession(pluginId)
  if ('error' in issued) throw { code: -32_009, message: issued.error }
  const decl = loadUiDecl(deps.root, pluginId)
  const win = createWindow({
    width: 1920,
    height: 1080,
    autoLoad: false,
    webPreferences: { preload: join(__dirname, '../preload/overlay.js') },
    winOpts: {
      frame: false,
      transparent: true,
      fullscreen: true,
      alwaysOnTop: true,
      skipTaskbar: true,
      resizable: false,
      focusable: false,
    },
  })
  const wcId = win.webContents.id
  const sessionId = issued.session.sessionId
  overlaySessions.set(wcId, { pluginId, sessionId })
  overlayWins.set(pluginId, win)
  overlayPhases.set(pluginId, 'active')
  overlayInteractive.set(pluginId, false)
  broadcastPhase(pluginId, 'active', deps.getWin)
  // §12.3：默认固定鼠标穿透（forward 供页面 hover 检测）；选区阶段由
  // overlay:set-interactive 切交互（M6 A1），结束/取消/关窗立即恢复。
  win.setIgnoreMouseEvents(true, { forward: true })
  // 静态服务映射（A 段）：/plugin/<id>/* → plugins/<id>/ui/；entry 去 ui/ 前缀。
  const urlEntry = decl.entry.replace(/^ui\//, '')
  void win.loadURL(`${origin}/plugin/${pluginId}/${urlEntry}`)
  win.on('closed', () => {
    // destroy 后不得再访问 win.webContents（已销毁会抛异常）；全用闭包值。
    overlaySessions.delete(wcId)
    if (overlayWins.get(pluginId) === win) overlayWins.delete(pluginId)
    overlayPhases.set(pluginId, 'idle')
    overlayInteractive.delete(pluginId)
    deps.frames.drop(sessionId)
    broadcastPhase(pluginId, 'idle', deps.getWin)
  })
  // 超时自动回收（§12.3；时长自设计 30s）。
  const timeoutMs = opts?.timeoutMs ?? defaultTimeoutMs
  setTimeout(() => {
    const w = overlayWins.get(pluginId)
    if (w && !w.isDestroyed() && overlayPhases.get(pluginId) === 'active') {
      void closeOverlay(pluginId)
    }
  }, timeoutMs)
}

/** closeOverlay：closing 相位 → 短暂停留后销毁（相位机 UI 契约）。 */
export async function closeOverlay(pluginId: string): Promise<void> {
  const deps = depsRef
  const win = overlayWins.get(pluginId)
  if (!win || win.isDestroyed()) return
  // 取消/关闭立即恢复固定鼠标穿透（M6 A1：选区结束/取消立即恢复）。
  applyOverlayInteractive(pluginId, false)
  overlayPhases.set(pluginId, 'closing')
  if (deps) broadcastPhase(pluginId, 'closing', deps.getWin)
  await new Promise((r) => setTimeout(r, 600))
  if (!win.isDestroyed()) win.destroy()
}

/** getOverlayWindow：冒烟/测试用（按 pluginId 查当前 overlay 窗）。 */
export function getOverlayWindow(pluginId: string): BrowserWindow | undefined {
  const w = overlayWins.get(pluginId)
  return w && !w.isDestroyed() ? w : undefined
}

/** initOverlay：注册 overlay 桥帧通道 + 相位/关闭查询。 */
export function initOverlay(deps: OverlayDeps): void {
  depsRef = deps
  // M6 A1：内核事件按 overlay 插件归属过滤转发（标准桥 evt 帧，不广播越权）。
  deps.kernel.onEvent((ev) => {
    forwardOverlayKernelEvent(ev as KernelEventLike)
  })
  // overlay 桥：帧经 overlay preload 直连（sessionId 按 sender 查）。
  ipcMain.on('overlay:frame-msg', (ev, msg: unknown) => {
    const m = msg as { t?: string; id?: string; method?: string; params?: unknown }
    const binding = overlaySessions.get(ev.sender.id)
    if (!binding) return
    if (m?.t === 'hello') {
      const reply = dispatchFrameHello(deps, binding.sessionId)
      ev.sender.send('overlay:frame-msg', reply)
      return
    }
    if (m?.t === 'rpc' && typeof m.id === 'string' && typeof m.method === 'string') {
      dispatchFrameRpc(deps, binding.sessionId, m.method, m.params)
        .then((res) => {
          ev.sender.send('overlay:frame-msg', { t: 'rpc-res', id: m.id, result: res.result })
        })
        .catch((err: { code?: number; message?: string; data?: unknown }) => {
          ev.sender.send('overlay:frame-msg', {
            t: 'rpc-res',
            id: m.id,
            error: {
              code: err?.code ?? -32_000,
              message: err?.message ?? 'bridge error',
              data: err?.data,
            },
          })
        })
      return
    }
    if (m?.t === 'close') {
      deps.frames.drop(binding.sessionId)
      void closeOverlay(binding.pluginId)
    }
  })
  // overlay 相位查询（overlay 页 octOverlay.phase / 子窗 octWin.overlayPhase）。
  ipcMain.handle('overlay:phase', (ev) => {
    const binding = overlaySessions.get(ev.sender.id)
    if (!binding) return 'idle'
    return overlayPhases.get(binding.pluginId) ?? 'idle'
  })
  // overlay 页自身请求关闭（octOverlay.close）。
  ipcMain.handle('overlay:close', (ev) => {
    const binding = overlaySessions.get(ev.sender.id)
    if (!binding) return
    void closeOverlay(binding.pluginId)
  })
  // M6 A1：选区阶段切换鼠标模式（仅本 overlay 会话可切；默认仍固定穿透）。
  ipcMain.handle('overlay:set-interactive', (ev, interactive: unknown) => {
    const binding = overlaySessions.get(ev.sender.id)
    if (!binding) return false
    return applyOverlayInteractive(binding.pluginId, interactive === true)
  })
  ipcMain.handle('overlay:interactive-state', (ev) => {
    const binding = overlaySessions.get(ev.sender.id)
    if (!binding) return false
    return isOverlayInteractive(binding.pluginId)
  })
  // 带 pluginId 入口：子窗 octWin 三件 / 主窗 octHost.win 三件。
  ipcMain.handle('overlay:open', (_ev, pluginId: string) => {
    return openOverlay(deps, String(pluginId ?? ''))
  })
  ipcMain.handle('overlay:close-any', (_ev, pluginId: string) => {
    return closeOverlay(String(pluginId ?? ''))
  })
  ipcMain.handle('overlay:phase-any', (_ev, pluginId: string) => {
    return phaseOf(String(pluginId ?? ''))
  })
}

/** overlaySessionOf：冒烟/测试用（查 webContents 绑定的会话）。 */
export function overlaySessionOf(
  wc: WebContents,
): { pluginId: string; sessionId: string } | undefined {
  return overlaySessions.get(wc.id)
}
