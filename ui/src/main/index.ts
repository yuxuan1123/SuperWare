// 宿主主进程装配（§12.1：本文件 <200 行；§12.2：窗口一律经 windows.ts 工厂）。
// 时序（§6.1 宿主侧视角）：单实例锁 → spawn octd → 读 auth 行 → WS 连接
// + kernel.hello → 建窗 → 桥注册 → 事件转发。octd 是普通子进程
// （§2.3/HANDOFF §3：不进 jobobj，宿主与插件 Job 无交集）。
import { app, ipcMain } from 'electron'
import { dirname, join } from 'node:path'
import { initAudit } from './audit'
import { registerBridge, forwardKernelEvents, CHANNELS } from './bridge'
import { registerCaptureHandlers } from './capture'
import { startClipboardSync, stopClipboardSync } from './clipboard-sync'
import { collectFileExts, registerFileAssoc, routeOpenedFiles } from './file-assoc'
import { FrameRegistry } from './frame'
import { createHotkeys, type HotkeyConflict } from './hotkeys'
import { KernelClient } from './kernel'
import { initManifest, type ManifestHotkey } from './manifest'
import { initOverlay } from './overlay'
import { initPalette } from './palette'
import { initSettings, readSetting } from './settings'
import { attachStreamConsumer } from './stream'
import { createTray } from './tray'
import { initUpdateIpc, startupUpdateCheck } from './update'
import { createWindow } from './windows'

// 开发态：electron 运行时缓存/用户数据迁 D 盘（用户规则禁 C 盘；
// 打包态 userData 保留默认——§4.3 数据目录由内核 root 承载）。
// setPath 必须在 app ready 之前（顶层执行即满足）。
if (!app.isPackaged) {
  app.setPath('userData', 'D:\\language\\octplugin\\userdata')
}

/** 开发态 octd 产物（B 段冒烟前 go build -o build/kernel/octd.exe ./kernel/cmd/octd）。 */
function resolveOctdPath(): string {
  if (process.env['OCT_OCTD_PATH']) return process.env['OCT_OCTD_PATH']
  if (app.isPackaged) return join(process.resourcesPath, 'kernel', 'octd.exe')
  // 未打包：__dirname=ui/out/main → 仓库根/build/kernel/octd.exe。
  return join(__dirname, '..', '..', '..', 'build', 'kernel', 'octd.exe')
}

/** 项目根（--root）：打包态 resourcesPath（含 kernel/ plugins/ resources/）；开发态仓库根。 */
function resolveRoot(): string {
  if (process.env['OCT_ROOT']) return process.env['OCT_ROOT']
  if (app.isPackaged) return process.resourcesPath // 打包态：含 kernel/ plugins/ resources/（SPEC §11.2）
  return join(__dirname, '..', '..', '..')
}

/** 便携模式（M6 C2 / §15.3）：OCT_PORTABLE=1 时状态根落程序目录 state/。
 *  程序目录优先 PORTABLE_EXECUTABLE_DIR（electron-builder portable SFX），
 *  否则 dirname(process.execPath)。非便携返回 <root>/state（现状）。 */
function resolveStateRoot(root: string): string {
  if (process.env['OCT_PORTABLE'] !== '1') return join(root, 'state')
  const base = process.env['PORTABLE_EXECUTABLE_DIR'] || dirname(process.execPath)
  return join(base, 'state')
}

const SMOKE = process.argv.includes('--smoke')

async function main(): Promise<void> {
  const root = resolveRoot()
  // 非便携模式保持现状（octd 默认 <root>/state，不传 --state-root，避免
  // config/user-settings.json 路径从 <root>/config 被改变）；仅便携模式覆盖。
  const portable = process.env['OCT_PORTABLE'] === '1'
  const portableStateRoot = portable ? resolveStateRoot(root) : undefined
  if (portableStateRoot) process.env['OCT_STATE_ROOT'] = portableStateRoot
  const kernel = new KernelClient({
    octdPath: resolveOctdPath(),
    root,
    ...(portableStateRoot ? { stateRoot: portableStateRoot } : {}),
  })
  try {
    await kernel.start()
  } catch (err) {
    console.error('宿主启动失败：octd 不可用', err)
    app.exit(1)
    return
  }
  // iframe 桥：会话表（子 token 仅 frame.ts 签发）+ 审计（§14.1 host-audit.jsonl）。
  const frames = new FrameRegistry(root, () => (kernel.port === null ? null : `http://127.0.0.1:${kernel.port}`))
  const audit = initAudit(root, portableStateRoot)
  // 主窗：无边框（§12.9 36px 自定义 titlebar，拖动区由 theme.css app-region 提供）。
  // U-3：frame 必须显式 false——之前靠 undefined 被误转成 false 才“碰巧”无边框，
  // 修掉 focusable 后此副作用消失，需显式声明。
  const win = createWindow({ winOpts: { frame: false } })
  // M4 F 段：OS 采集请求桥（§13.2 由宿主执行；gate.capture_screen 经
  // 内核请求帧到达 → desktopCapturer 截图回内核）。
  registerCaptureHandlers(kernel)
  registerBridge(kernel, () => (win.isDestroyed() ? null : win), { kernel, frames, audit })
  forwardKernelEvents(kernel, () => (win.isDestroyed() ? null : win))
  // M6 B1：宿主数据面流消费端（插件 "<pluginId>.stream" 大文件流 → 临时文件 →
  // 字节数校验 → 原子 rename；详见 stream.ts）。
  attachStreamConsumer({ onEvent: (cb) => kernel.onEvent(cb) })
  // M6 C3 / E2：更新检查（默认关闭：未配置 URL 不发请求；启动异步不阻塞；只提示）。
  initUpdateIpc({ getWindow: () => (win.isDestroyed() ? null : win) })
  void startupUpdateCheck(() => (win.isDestroyed() ? null : win)).catch(() => {})
  initManifest(root)
  initSettings(kernel)
  initPalette(kernel)
  // —— F 段：overlay 窗（§12.3 方式 3）：同一桥协议（白名单/审计复用），
  // 会话子 token 由 frame.ts 签发，无私有通道。
  initOverlay({
    root,
    kernel,
    frames,
    audit,
    getWin: () => (win.isDestroyed() ? null : win),
    getOrigin: () => (kernel.port === null ? null : `http://127.0.0.1:${kernel.port}`),
  })
  // —— F 段：全局热键（§12.5）——manifest hotkeys → globalShortcut；
  // 冲突清单广播 renderer（L 面板标红）；内核 resync 后重载（插件集变化）。
  // M4 G 段：数据源 = plugin.contracts（替代 manifest 只读桥）；用户覆盖
  // 经内核 hotkeys.get/set（宿主不直写文件）。
  const hotkeys = createHotkeys({
    kernel,
    getWin: () => (win.isDestroyed() ? null : win),
    getOrigin: () => (kernel.port === null ? null : `http://127.0.0.1:${kernel.port}`),
    loadHotkeys: async () => {
      const plugins = (await kernel.rpc('plugin.list')) as Array<{ id?: string }>
      const out: Array<{ pluginId: string; hotkeys: ManifestHotkey[] }> = []
      for (const p of plugins) {
        if (!p.id) continue
        const co = (await kernel.rpc('plugin.contracts', { pluginId: p.id })) as {
          hotkeys?: ManifestHotkey[]
        }
        if (co?.hotkeys && co.hotkeys.length > 0) {
          out.push({ pluginId: p.id, hotkeys: co.hotkeys })
        }
      }
      return out
    },
  })
  const broadcastConflicts = (conflicts: HotkeyConflict[]): void => {
    if (!win.isDestroyed()) {
      win.webContents.send(CHANNELS.kernelEvent, {
        source: 'host',
        type: 'hotkeys.conflicts',
        data: conflicts,
      })
    }
  }
  void hotkeys.reload().then(broadcastConflicts).catch(() => {})
  kernel.on('state-resync', () => {
    void hotkeys.reload().then(broadcastConflicts).catch(() => {})
  })
  // —— M4 G 段：L 面板热键编辑 channel（§12.5 编辑语义：renderer 只发意图，
  // 主进程执行 RPC → 重载注册 → 广播冲突清单）。renderer 不直连 hotkeys.set
  // 以便覆盖变更后立即重载 globalShortcut。
  ipcMain.handle('hotkeys:set', async (_ev, req: { pluginId?: string; hotkeyId?: string; combo?: string | null }) => {
    const { pluginId = '', hotkeyId = '', combo = '' } = req ?? {}
    const r = await hotkeys.setOverride(pluginId, hotkeyId, combo === '' ? null : combo)
    const conflicts = await hotkeys.reload()
    broadcastConflicts(conflicts)
    return { ok: r.ok, conflict: r.conflict, conflicts }
  })
  app.on('will-quit', () => {
    hotkeys.dispose()
    stopClipboardSync()
  })
  // —— F 段：托盘（§12.5：菜单 显示/退出/最近插件；balloon）。托盘存在
  // 期间主窗关闭即退出（§12.9 关闭按钮语义，§12.5 退出走托盘菜单）。
  void createTray({
    root,
    getWin: () => (win.isDestroyed() ? null : win),
    quit: () => {
      kernel.stop()
      app.quit()
    },
  })
  // —— F 段：剪贴板同步（§12.5：主进程轮询，间隔设置化）。
  startClipboardSync({
    getWin: () => (win.isDestroyed() ? null : win),
    getIntervalMs: () => {
      const v = readSetting('clipboardSyncMs')
      return typeof v === 'number' && v >= 500 ? v : 3000
    },
  })
  // —— F 段：文件关联注册（§12.5：octplugin-host.exe 键；exts 来自插件
  // on_file_ext 声明）。注册失败不阻断宿主启动（仅告警）。
  void kernel
    .rpc('plugin.list')
    .then(async (plugins) => {
      const exts = await collectFileExts(root, plugins as Array<{ id?: string }>)
      if (exts.length > 0) {
        await registerFileAssoc(process.execPath, exts).catch((err) => {
          console.warn('文件关联注册失败（不阻断宿主）：', err)
        })
      }
    })
    .catch(() => {})
  // —— F 段：second-instance 文件参数 → on_file_ext 路由（用户裁决版），
  // 无匹配忽略（§12.5 行 1261）。
  app.on('second-instance', (_event, argv) => {
    void routeOpenedFiles({
      root,
      kernel,
      getWin: () => (win.isDestroyed() ? null : win),
    }, argv)
  })
  win.webContents.on('did-finish-load', () => {
    win.webContents.send('kernel:event', {
      source: 'host',
      type: 'kernel.status',
      data: { connected: kernel.connected, port: kernel.port },
    })
  })
  if (SMOKE) {
    const { runSmoke } = await import('./smoke')
    const ok = await runSmoke(win, kernel, {
      root,
      demoPluginReady: true,
      busyPluginReady: true,
      overlayPluginReady: true,
    })
    kernel.stop()
    app.exit(ok ? 0 : 1)
  }
  app.on('window-all-closed', () => {
    kernel.stop()
    app.quit()
  })
}

if (!app.requestSingleInstanceLock()) {
  app.quit()
} else {
  void app.whenReady().then(main)
}
