// overlay.test.ts：M6 A1 行为用例——选定/恢复穿透状态切换 + 事件转发过滤。
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const ipcHandlers = new Map<string, (...args: unknown[]) => unknown>()
const fakeWin = {
  webContents: { id: 77, send: vi.fn() },
  setIgnoreMouseEvents: vi.fn(),
  isDestroyed: vi.fn(() => false),
  on: vi.fn(),
  loadURL: vi.fn(),
  destroy: vi.fn(),
}

vi.mock('electron', () => ({
  ipcMain: {
    handle: (ch: string, fn: (...args: unknown[]) => unknown): void => {
      ipcHandlers.set(ch, fn)
    },
    on: vi.fn(),
  },
  dialog: { showOpenDialog: vi.fn() },
}))
vi.mock('./tray', () => ({ touchRecent: vi.fn() }))
vi.mock('./windows', () => ({ createWindow: vi.fn(() => fakeWin), raiseWindow: vi.fn() }))
vi.mock('./manifest', () => ({
  readManifestView: vi.fn(async (_root: string, id: string) => (id === 'translate_overlay' ? { id, kind: 'overlay' } : null)),
}))
vi.mock('./frame', () => ({
  loadUiDecl: vi.fn(() => ({ entry: 'ui/sel.html' })),
  FrameRegistry: class {},
  compileWhitelist: vi.fn(),
}))

function makeDeps(): Record<string, unknown> {
  const frames = {
    issueSession: () => ({ session: { sessionId: 'sess-1' } }),
    filter: () => ({ ok: true }),
    drop: vi.fn(),
    get: () => ({ pluginId: 'translate_overlay', sessionId: 'sess-1' }),
  }
  return {
    root: 'root',
    getWin: () => null,
    getOrigin: () => 'http://127.0.0.1:1',
    frames,
    audit: vi.fn(),
    kernel: { onEvent: vi.fn(), rpc: vi.fn() },
  }
}

beforeEach(() => {
  ipcHandlers.clear()
  fakeWin.webContents.send.mockClear()
  fakeWin.setIgnoreMouseEvents.mockClear()
  fakeWin.destroy.mockClear()
  vi.resetModules()
})

afterEach(() => {
  vi.useRealTimers()
})

describe('overlay 鼠标穿透与事件转发（M6 A1）', () => {
  it('open 默认穿透 → 选区 interactive 关穿透 → select/reset 恢复穿透', async () => {
    const mod = await import('./overlay')
    const deps = makeDeps()
    mod.initOverlay(deps as never)
    await mod.openOverlay(deps as never, 'translate_overlay', { timeoutMs: 60_000 })

    // 打开默认固定穿透。
    expect(fakeWin.setIgnoreMouseEvents).toHaveBeenCalledWith(true, { forward: true })
    expect(mod.isOverlayInteractive('translate_overlay')).toBe(false)

    // 选区阶段（begin 后页面请求交互）关闭穿透。
    const setInteractive = ipcHandlers.get('overlay:set-interactive') as (...a: unknown[]) => boolean
    expect(setInteractive({ sender: { id: 77 } }, true)).toBe(true)
    expect(fakeWin.setIgnoreMouseEvents).toHaveBeenLastCalledWith(false, { forward: true })
    expect(mod.isOverlayInteractive('translate_overlay')).toBe(true)
    expect((ipcHandlers.get('overlay:interactive-state') as (...a: unknown[]) => boolean)({ sender: { id: 77 } })).toBe(true)

    // 事件按归属转发：本插件事件投递 evt 帧。
    mod.forwardOverlayKernelEvent({ source: 'translate_overlay', type: 'translate.select.begin', data: { a: 1 } })
    expect(fakeWin.webContents.send).toHaveBeenCalledWith('overlay:frame-msg', {
      t: 'evt',
      name: 'translate.select.begin',
      data: { a: 1 },
    })

    // 其他插件/内核事件不广播。
    fakeWin.webContents.send.mockClear()
    mod.forwardOverlayKernelEvent({ source: 'home', type: 'x', data: {} })
    mod.forwardOverlayKernelEvent({ source: 'kernel', type: 'y', data: {} })
    expect(fakeWin.webContents.send).not.toHaveBeenCalled()

    // select 结束立即恢复穿透。
    expect(setInteractive({ sender: { id: 77 } }, false)).toBe(false)
    expect(fakeWin.setIgnoreMouseEvents).toHaveBeenLastCalledWith(true, { forward: true })
    expect(mod.isOverlayInteractive('translate_overlay')).toBe(false)

    // reset 再切回交互后，closeOverlay 取消也立即恢复穿透。
    setInteractive({ sender: { id: 77 } }, true)
    vi.useFakeTimers()
    const closing = mod.closeOverlay('translate_overlay')
    expect(fakeWin.setIgnoreMouseEvents).toHaveBeenLastCalledWith(true, { forward: true })
    expect(mod.isOverlayInteractive('translate_overlay')).toBe(false)
    await vi.advanceTimersByTimeAsync(700)
    await closing
  })

  it('事件转发仅匹配绑定会话，无会话不投递', async () => {
    const mod = await import('./overlay')
    mod.forwardOverlayKernelEvent({ source: 'translate_overlay', type: 'translate.select', data: {} })
    expect(fakeWin.webContents.send).not.toHaveBeenCalled()
  })
})
