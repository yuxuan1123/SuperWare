// clipboard-sync.ts：剪贴板同步（§12.5：主进程轮询，间隔设置化）。
//
// 文档要求「经内核 sync 插件声明暴露」——内核 sync 插件声明 RPC 尚未落地
// （schema 已声明、handler 未落地，-32601），本段先落引擎 + 事件广播
// （kernel:event 宿主源），内核 sync 声明接线后续里程碑替换（文档外扩展，
// PROBLEMS.md 登记）。轮询间隔键 clipboardSyncMs（§12.4 键集外新增，
// 文档外扩展），默认 3000。Electron 45 clipboard.readText 为 async API。
import { clipboard, type BrowserWindow } from 'electron'

export interface ClipboardSyncDeps {
  getWin: () => BrowserWindow | null
  getIntervalMs: () => number
}

let timer: NodeJS.Timeout | null = null
let lastText: string | null = null
/** 宿主/插件写入的文本（writeText 后抑制一次误报变更）。 */
let suppressText: string | null = null

/** 宿主侧写入剪贴板（记录抑制值，避免下一轮误报「外部变更」）。 */
export function hostWriteText(text: string): void {
  void clipboard.writeText(String(text))
  suppressText = String(text)
}

export function startClipboardSync(deps: ClipboardSyncDeps): void {
  if (timer) return
  void (async () => {
    lastText = await clipboard.readText()
  })()
  timer = setInterval(() => {
    void (async () => {
      const text = await clipboard.readText()
      if (text === lastText) return
      const changed = text
      lastText = text
      if (suppressText !== null) {
        if (suppressText === text) {
          suppressText = null
          return
        }
        suppressText = null
      }
      const win = deps.getWin()
      if (win && !win.isDestroyed()) {
        win.webContents.send('kernel:event', {
          source: 'host',
          type: 'clipboard.changed',
          data: { text: changed, ts: Date.now() },
        })
      }
    })()
  }, deps.getIntervalMs())
}

export function stopClipboardSync(): void {
  if (timer) {
    clearInterval(timer)
    timer = null
  }
}
