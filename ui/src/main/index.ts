// 宿主主进程装配（§12.1：本文件 <200 行；§12.2：窗口一律经 windows.ts 工厂）。
// 时序（§6.1 宿主侧视角）：单实例锁 → spawn octd → 读 auth 行 → WS 连接
// + kernel.hello → 建窗 → 桥注册 → 事件转发。octd 是普通子进程
// （§2.3/HANDOFF §3：不进 jobobj，宿主与插件 Job 无交集）。
import { app } from 'electron'
import { join } from 'node:path'
import { initAudit } from './audit'
import { registerBridge, forwardKernelEvents } from './bridge'
import { FrameRegistry } from './frame'
import { KernelClient } from './kernel'
import { initManifest } from './manifest'
import { initSettings } from './settings'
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

/** 项目根（--root）：打包态 userData；开发态仓库根（plugins/ state/ resources/）。 */
function resolveRoot(): string {
  if (process.env['OCT_ROOT']) return process.env['OCT_ROOT']
  if (app.isPackaged) return app.getPath('userData')
  return join(__dirname, '..', '..', '..')
}

const SMOKE = process.argv.includes('--smoke')

async function main(): Promise<void> {
  const root = resolveRoot()
  const kernel = new KernelClient({ octdPath: resolveOctdPath(), root })
  try {
    await kernel.start()
  } catch (err) {
    console.error('宿主启动失败：octd 不可用', err)
    app.exit(1)
    return
  }
  // iframe 桥：会话表（子 token 仅 frame.ts 签发）+ 审计（§14.1 host-audit.jsonl）。
  const frames = new FrameRegistry(root, () => (kernel.port === null ? null : `http://127.0.0.1:${kernel.port}`))
  const audit = initAudit(root)
  const win = createWindow()
  registerBridge(kernel, () => (win.isDestroyed() ? null : win), { kernel, frames, audit })
  forwardKernelEvents(kernel, () => (win.isDestroyed() ? null : win))
  initManifest(root)
  initSettings()
  win.webContents.on('did-finish-load', () => {
    win.webContents.send('kernel:event', {
      source: 'host',
      type: 'kernel.status',
      data: { connected: kernel.connected, port: kernel.port },
    })
  })
  if (SMOKE) {
    const { runSmoke } = await import('./smoke')
    const ok = await runSmoke(win, kernel, { root, demoPluginReady: true, busyPluginReady: true })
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
