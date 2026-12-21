// bridge.ts：ipcMain typed channels 注册表（§12.1/§13.1）。
// 白名单外 channel / RPC 方法一律拒绝——渲染进程被攻破时的最小暴露面。
import { dialog, ipcMain, type BrowserWindow } from 'electron'
import { createHash } from 'node:crypto'
import { readFile } from 'node:fs/promises'
import { join } from 'node:path'
import type { AuditRecord } from './audit'
import type { FrameRegistry } from './frame'
import type { KernelClient } from './kernel'
import { touchRecent } from './tray'

export const CHANNELS = {
  kernelRpc: 'kernel:rpc',
  kernelEvent: 'kernel:event',
  kernelStatus: 'kernel:status',
  winMinimize: 'win:minimize',
  winToggleMaximize: 'win:toggle-maximize',
  winTray: 'win:tray',
  winClose: 'win:close',
  winRpc: 'win:rpc',
  frameOpen: 'frame:open',
  frameHello: 'frame:hello',
  frameRpc: 'frame:rpc',
  frameClose: 'frame:close',
  pluginImportPick: 'plugin:import-pick',
} as const

/**
 * 渲染层可调用的 RPC 方法白名单（§13.1 最小面）。
 * M4 G 段扩展：E′ 面板七方法（PLAN-M4 §7）。
 */
export const RPC_WHITELIST: ReadonlySet<string> = new Set([
  'kernel.ping',
  'kernel.version',
  'kernel.stats',
  'plugin.list',
  'plugin.start',
  'plugin.stop',
  'plugin.call',
  'plugin.details',
  'plugin.contracts',
  'plugin.getSettings',
  'plugin.setSettings',
  'plugin.import',
  'plugin.remove',
  'plugin.rollback',
  'registry.list',
  'command.list',
  'hotkeys.get',
  'hotkeys.set',
  'ui.getSettings',
  'ui.setSettings',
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

/**
 * dispatchFrameHello：hello 帧回执（oct-frame connect 消费 token/scope）。
 * iframe 桥（frame:hello）与 overlay 桥（§12.3 方式 3，同一桥协议）共用。
 */
export function dispatchFrameHello(
  deps: BridgeDeps,
  sessionId: string,
): unknown {
  const session = deps.frames.get(sessionId)
  if (!session) {
    return Promise.reject({ code: -32_005, message: 'E_PERMISSION_DENIED: 未知会话' })
  }
  return {
    t: 'hello',
    token: session.sessionId,
    scope: {
      sessionId: session.sessionId,
      origin: session.origin,
      whitelist: session.whitelist,
    },
  }
}

/**
 * dispatchFrameRpc：rpc 帧（白名单过滤 + 审计 + 内核转调）。
 * 成功返回 { result }；失败 reject {code, message, data}。iframe 桥与
 * overlay 桥共用（overlay 无私有通道，§12.3 方式 3）。
 */
export function dispatchFrameRpc(
  deps: BridgeDeps,
  sessionId: string,
  method: string,
  params?: unknown,
): Promise<{ result: unknown }> {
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
  return deps.kernel
    .rpc(method, params)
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
      throw { code: err?.code ?? -32_000, message: err?.message ?? 'bridge 转调失败', data: err?.data }
    })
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
    // 托盘「最近插件」：palette 执行 / 热键触发 / 文件拉起均经此白名单通道
    // 调 plugin.call/start，成功即记录（§12.5 菜单最近插件）。
    if (req.method === 'plugin.call' || req.method === 'plugin.start') {
      const pid = (req.params as { pluginId?: string } | undefined)?.pluginId
      if (typeof pid === 'string' && pid.length > 0) {
        return kernel.rpc(req.method, req.params).then((res) => {
          touchRecent(pid)
          return res
        })
      }
    }
    return kernel.rpc(req.method, req.params)
  })

  // 连接状态查询（M4 H 段修复：renderer store 挂载晚于 resync/connected
  // 事件，事件可能已错过——init 时主动查询一次，杜绝「已连接却显示
  // 内核未连接」的时序竞态）。
  ipcMain.handle(CHANNELS.kernelStatus, () => ({
    connected: kernel.connected,
    port: kernel.port,
  }))

  ipcMain.handle(CHANNELS.winMinimize, () => getWin()?.minimize())
  ipcMain.handle(CHANNELS.winToggleMaximize, () => {
    const win = getWin()
    if (!win) return
    if (win.isMaximized()) win.unmaximize()
    else win.maximize()
  })
  // §12.9「托盘」钮：最小化 + 隐藏（托盘菜单「显示」恢复）；toggleMaximize
  // 保留给插件子窗（§12.3 方式 2 octWin.maximize）。
  ipcMain.handle(CHANNELS.winTray, () => {
    const win = getWin()
    if (!win) return
    win.minimize()
    win.hide()
  })
  ipcMain.handle(CHANNELS.winClose, () => getWin()?.close())

  // 插件子窗桥（U-2 配套：§12.3 方式 2 子窗无 iframe 会话，经 win.js preload
  // 的 octWin.rpc 走本通道；pluginId 由宿主 additionalArguments 注入（页面不可
  // 伪造），方法仍过 RPC_WHITELIST——与主窗同白名单，无私有面）。
  ipcMain.handle(CHANNELS.winRpc, (_event, req: { pluginId: string; method: string; params?: unknown }) => {
    if (typeof req?.pluginId !== 'string' || !/^[\w.-]+$/.test(req.pluginId)) {
      return Promise.reject({ code: -32_602, message: 'E_INVALID_PARAMS: pluginId' })
    }
    if (typeof req?.method !== 'string' || !RPC_WHITELIST.has(req.method)) {
      return Promise.reject({
        code: -32_605,
        message: `E_PERMISSION_DENIED: 方法不在宿主白名单: ${req?.method ?? '<missing>'}`,
      })
    }
    return kernel.rpc(req.method, req.params)
  })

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
      hasUi: r.hasUi,
    }
  })

  ipcMain.handle(CHANNELS.frameHello, (_event, req: { sessionId: string }) => {
    return dispatchFrameHello(deps, String(req?.sessionId ?? ''))
  })

  ipcMain.handle(
    CHANNELS.frameRpc,
    (_event, req: { sessionId: string; method: string; params?: unknown }) => {
      const sessionId = String(req?.sessionId ?? '')
      const method = req?.method
      if (typeof method !== 'string' || method.length === 0) {
        return Promise.reject({ code: -32_602, message: 'E_INVALID_PARAMS: method' })
      }
      return dispatchFrameRpc(deps, sessionId, method, req.params)
    },
  )

  ipcMain.handle(CHANNELS.frameClose, (_event, req: { sessionId: string }) => {
    deps.frames.drop(String(req?.sessionId ?? ''))
  })

  // —— M4 G 段：E 面板安装（§12.4 面板 E）：目录选择 → manifest sha256
  // → plugin.import。文件读在主进程（renderer 无 fs 面）。
  ipcMain.handle(CHANNELS.pluginImportPick, async () => {
    const win = getWin()
    const picked = win
      ? await dialog.showOpenDialog(win, {
          title: '选择插件目录（含 manifest.json）',
          properties: ['openDirectory'],
        })
      : { canceled: true, filePaths: [] }
    if (picked.canceled || picked.filePaths.length === 0) {
      return { canceled: true }
    }
    const dir = picked.filePaths[0] ?? ''
    let manifestRaw: Buffer
    try {
      manifestRaw = await readFile(join(dir, 'manifest.json'))
    } catch {
      return Promise.reject({
        code: -32_010,
        message: 'E_IO: 所选目录缺少 manifest.json',
      })
    }
    const sha256 = createHash('sha256').update(manifestRaw).digest('hex')
    return kernel.rpc('plugin.import', { path: dir, contentSha256: sha256 })
  })
}

export function forwardKernelEvents(
  kernel: KernelClient,
  getWin: () => BrowserWindow | null,
): void {
  const send = (payload: unknown): void => {
    const win = getWin()
    if (win && !win.isDestroyed()) win.webContents.send(CHANNELS.kernelEvent, payload)
  }
  kernel.onEvent((ev) => {
    send(ev)
  })
  // state-resync / connected / disconnected → renderer kernel store
  // （§2.3 第 5 条：UI 状态以内核广播为准）。renderer 侧按
  // {source:'host', type:...} 分拣（store/kernel.ts），此处必须补包装；
  // M4 H 段修复：此前裸转发 payload 缺 source/type，connected 恒 false。
  kernel.on('state-resync', (payload: unknown) => {
    send({ source: 'host', type: 'state-resync', data: payload })
  })
  kernel.on('connected', () => {
    send({ source: 'host', type: 'kernel.status', data: { connected: true, port: kernel.port } })
  })
  kernel.on('disconnected', () => {
    send({ source: 'host', type: 'kernel.status', data: { connected: false, port: null } })
  })
}
