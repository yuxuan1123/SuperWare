// win-proxy.test.ts：singleton 复用分支抬升契约（U-1，2026-12-03 拍板）。
// 复用已开窗必须 restore? → show → moveTop → focus（统一经 windows.raiseWindow），
// 不再散写 restore+focus——否则切回被主窗/先开窗压住。
import { beforeEach, describe, expect, it, vi } from 'vitest'

interface FakeBrowserWindow {
  calls: string[]
  isDestroyed: () => boolean
  isMinimized: () => boolean
  restore: () => void
  setTitle: (t: string) => void
  setMenuBarVisibility: (v: boolean) => void
  on: () => void
  loadURL: () => void
}

let made: FakeBrowserWindow[] = []
const raised: FakeBrowserWindow[] = []

vi.mock('./windows', () => ({
  createWindow: vi.fn(() => {
    const calls: string[] = []
    const w: FakeBrowserWindow = {
      calls,
      isDestroyed: () => false,
      isMinimized: () => false,
      restore: () => {
        calls.push('restore')
      },
      setTitle: () => {
        calls.push('setTitle')
      },
      setMenuBarVisibility: () => {
        calls.push('setMenuBarVisibility')
      },
      on: () => {},
      loadURL: () => {
        calls.push('loadURL')
      },
    }
    made.push(w)
    return w
  }),
  raiseWindow: vi.fn((w: FakeBrowserWindow) => {
    raised.push(w)
    w.calls.push('raiseWindow')
  }),
}))

import { openPluginWindow } from './win-proxy'

const base = {
  page: 'index.html',
  title: '翻译',
  origin: 'http://127.0.0.1:54668',
}

let baseOpts: typeof base & { pluginId: string }

beforeEach(() => {
  made = []
  raised.length = 0
  vi.clearAllMocks()
  // singletonWins 是模块级 Map：每次用例换 key，避免跨用例复用污染。
  baseOpts = { ...base, pluginId: `translate-${crypto.randomUUID()}` }
})

describe('win:openPluginWindow singleton 复用（U-1）', () => {
  it('首开：新建窗口、注册 singleton、不发 raiseWindow', () => {
    const win = openPluginWindow(baseOpts) as unknown as FakeBrowserWindow
    expect(made).toHaveLength(1)
    expect(made[0]).toBe(win)
    expect(raised).toHaveLength(0)
    expect(win.calls).toContain('loadURL')
  })

  it('复用（未最小化）：走 raiseWindow（show→moveTop→focus 统一序列），不再散写 focus', () => {
    const first = openPluginWindow(baseOpts) as unknown as FakeBrowserWindow
    const second = openPluginWindow(baseOpts) as unknown as FakeBrowserWindow
    expect(second).toBe(first)
    expect(made).toHaveLength(1)
    expect(raised).toEqual([first])
    expect(first.calls).toContain('raiseWindow')
    expect(first.calls).not.toContain('focus')
  })

  it('复用（最小化）：先 restore 再 raiseWindow（restore? → show → moveTop → focus）', () => {
    const first = openPluginWindow(baseOpts) as unknown as FakeBrowserWindow
    const origMin = first.isMinimized
    ;(first as { isMinimized: () => boolean }).isMinimized = () => true
    openPluginWindow(baseOpts)
    expect(first.calls).toContain('restore')
    expect(first.calls).toContain('raiseWindow')
    expect(first.calls.indexOf('restore')).toBeLessThan(first.calls.indexOf('raiseWindow'))
    first.isMinimized = origMin
  })

  it('singleton=false：不复用，每开新窗', () => {
    openPluginWindow({ ...baseOpts, singleton: false })
    openPluginWindow({ ...baseOpts, singleton: false })
    expect(made).toHaveLength(2)
    expect(raised).toHaveLength(0)
  })
})
