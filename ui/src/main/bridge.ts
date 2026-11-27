// bridge.ts：ipcMain typed channels 注册表（§12.1/§13.1）。
// 白名单外 channel / RPC 方法一律拒绝——渲染进程被攻破时的最小暴露面。
import { ipcMain, type BrowserWindow } from 'electron'
import type { AuditRecord } from './audit'
import type { FrameRegistry } from './frame'
import type { KernelClient } from './kernel'

export const CHANNELS = {
  kernelRpc: 'kernel:rpc',
  kernelEvent: 'kernel:event',
  winMinimize: 'win:minimize',
  winToggleMaximize: 'win:toggle-maximize',
  winClose: 'win:close',
  frameOpen: 'frame:open',
  frameHello: 'frame:hello',
  frameRpc: 'frame:rpc',
  frameClose: 'frame:close',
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

export interface BridgeDeps {
  kernel: KernelClient
  frames: FrameRegistry
  audit: (rec: AuditRecord) => void
}

export function registerBridge(
  kernel: KernelClient,
  getWin: () => BrowserWindow | null,
  deps: BridgeDeps,
): void {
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

  // —— iframe 桥（§12.3 方式 1：iframe → 渲染层 → preload → 主进程 → WS → 内核）——
  ipcMain.handle(CHANNELS.frameOpen, (_event, req: { pluginId: string }) => {
    if (typeof req?.pluginId !== 'string' || !/^[\w.-]+$/.test(req.pluginId)) {
      return Promise.reject({ code: -32_602, message: 'E_INVALID_PARAMS: pluginId' })
    }
    const r = deps.frames.issueSession(req.pluginId)
    if ('error' in r) return Promise.reject({ code: -32_009, message: r.error })
    return {
      sessionId: r.session.sessionId,
      src: r.src,
      whitelist: r.session.whitelist,
      origin: r.session.origin,
      allowSameOrigin: r.allowSameOrigin,
    }
  })

  ipcMain.handle(CHANNELS.frameHello, (_event, req: { sessionId: string }) => {
    const session = deps.frames.get(String(req?.sessionId ?? ''))
    if (!session) return Promise.reject({ code: -32_005, message: 'E_PERMISSION_DENIED: 未知会话' })
    // oct.hello 回执（oct-frame connect 消费 msg.token/msg.scope）。
    return {
      t: 'hello',
      token: session.sessionId,
      scope: {
        sessionId: session.sessionId,
        origin: session.origin,
        whitelist: session.whitelist,
      },
    }
  })

  ipcMain.handle(
    CHANNELS.frameRpc,
    (_event, req: { sessionId: string; method: string; params?: unknown }) => {
      const sessionId = String(req?.sessionId ?? '')
      const method = req?.method
      if (typeof method !== 'string' || method.length === 0) {
        return Promise.reject({ code: -32_602, message: 'E_INVALID_PARAMS: method' })
      }
      const verdict = deps.frames.filter(sessionId, method)
      if (!verdict.ok) {
        deps.audit({
          ts: Date.now(),
          pluginId: verdict.session?.pluginId ?? '',
          sessionId,
          method,
          result: verdict.reason === 'unknown-session' ? 'unknown-session' : 'denied',
          detail: verdict.reason,
        })
        return Promise.reject({
          code: -32_005,
          message: `E_PERMISSION_DENIED: ${verdict.reason}: ${method}`,
        })
      }
      const session = verdict.session
      return kernel
        .rpc(method, req.params)
        .then((result) => {
          deps.audit({
            ts: Date.now(),
            pluginId: session.pluginId,
            sessionId,
            method,
            result: 'ok',
          })
          return { result }
        })
        .catch((err: { code?: number; message?: string; data?: unknown }) => {
          deps.audit({
            ts: Date.now(),
            pluginId: session.pluginId,
            sessionId,
            method,
            result: 'error',
            detail: { code: err?.code, message: err?.message },
          })
          throw { code: err?.code ?? -32_000, message: err?.message ?? 'bridge 转调失败' }
        })
    },
  )

  ipcMain.handle(CHANNELS.frameClose, (_event, req: { sessionId: string }) => {
    deps.frames.drop(String(req?.sessionId ?? ''))
  })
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
