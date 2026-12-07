// windows.test.ts：工厂参数快照断言（nodeIntegration:false 等五项）
// + CSP 字符串精确匹配（§12.2 防回归漂移）
// + U-1 raiseWindow 抬升序列（2026-12-03 拍板：show→置顶抬升→moveTop→focus）。
import { afterAll, beforeAll, describe, expect, it, vi } from 'vitest'

// U-3：捕获 BrowserWindow 构造参数，断言「只传明确给出的窗口级选项」。
const captured = vi.hoisted(() => ({ opts: [] as Record<string, unknown>[] }))

vi.mock('electron', () => ({
  BrowserWindow: class {
    webContents = { session: { webRequest: { onHeadersReceived: () => {} } } }
    once = () => {}
    show = () => {}
    loadFile = () => {}
    loadURL = () => {}
    constructor(opts: Record<string, unknown>) {
      captured.opts.push(opts)
    }
  },
  session: { defaultSession: { webRequest: { onHeadersReceived: () => {} } } },
}))

import { CSP, SECURE_PREFS, createWindow, raiseWindow } from './windows'

describe('§12.2 窗口安全工厂', () => {
  it('SECURE_PREFS 五项精确（文档顺序）', () => {
    expect(Object.keys(SECURE_PREFS)).toEqual([
      'nodeIntegration',
      'contextIsolation',
      'sandbox',
      'webSecurity',
      'preload',
    ])
    expect(SECURE_PREFS.nodeIntegration).toBe(false)
    expect(SECURE_PREFS.contextIsolation).toBe(true)
    expect(SECURE_PREFS.sandbox).toBe(true)
    expect(SECURE_PREFS.webSecurity).toBe(true)
    expect(SECURE_PREFS.preload).toMatch(/preload[\\/]index\.js$/)
  })

  it('CSP 字符串匹配（§12.2 原串 + frame-src 增补，矛盾待裁决见 windows.ts 注释）', () => {
    expect(CSP).toBe(
      "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; connect-src ws://127.0.0.1:*; frame-src http://127.0.0.1:*",
    )
  })
})

// ---------------------------------------------------------------------------
// U-1：raiseWindow 抬升序列（win32 非持久置顶抬升 + preserveAlwaysOnTop 豁免）

interface FakeWin {
  calls: string[]
  isVisible: () => boolean
  show: () => void
  setAlwaysOnTop: (v: boolean) => void
  moveTop: () => void
  isFocusable: () => boolean
  focus: () => void
}

function fakeWin(opts: { visible?: boolean; focusable?: boolean } = {}): FakeWin {
  const calls: string[] = []
  const w = {
    calls,
    isVisible: () => opts.visible ?? false,
    show: () => {
      calls.push('show')
    },
    setAlwaysOnTop: (v: boolean) => {
      calls.push(`setAlwaysOnTop(${v})`)
    },
    moveTop: () => {
      calls.push('moveTop')
    },
    isFocusable: () => opts.focusable ?? true,
    focus: () => {
      calls.push('focus')
    },
  }
  return w
}

describe('U-1 raiseWindow 抬升序列（win32）', () => {
  const original = Object.getOwnPropertyDescriptor(process, 'platform')
  beforeAll(() => {
    Object.defineProperty(process, 'platform', { value: 'win32' })
  })
  afterAll(() => {
    if (original) Object.defineProperty(process, 'platform', original)
  })

  it('不可见窗：show → 非持久置顶抬升 → moveTop → focus', () => {
    const w = fakeWin({ visible: false })
    raiseWindow(w as never)
    expect(w.calls).toEqual(['show', 'setAlwaysOnTop(true)', 'setAlwaysOnTop(false)', 'moveTop', 'focus'])
  })

  it('已可见窗：跳过 show，仍做置顶抬升与 focus（切回已开窗不被压住）', () => {
    const w = fakeWin({ visible: true })
    raiseWindow(w as never)
    expect(w.calls).toEqual(['setAlwaysOnTop(true)', 'setAlwaysOnTop(false)', 'moveTop', 'focus'])
  })

  it('preserveAlwaysOnTop（overlay 持久置顶）：跳过非持久抬升，置顶语义不被抹掉', () => {
    const w = fakeWin({ visible: false })
    raiseWindow(w as never, { preserveAlwaysOnTop: true })
    expect(w.calls).toEqual(['show', 'moveTop', 'focus'])
  })

  it('focusable=false（overlay）：不 focus，仍 moveTop', () => {
    const w = fakeWin({ visible: true, focusable: false })
    raiseWindow(w as never, { preserveAlwaysOnTop: true })
    expect(w.calls).toEqual(['moveTop'])
  })
})

// ---------------------------------------------------------------------------
// U-3：窗口级选项「只传明确给出的值」（2026-12-04 真机缺陷修复）
// 显式 key:undefined 会被 Chromium 侧当成 false：focusable:undefined →
// WS_EX_NOACTIVATE（主窗点不激活、点不到前台、键盘不进）；resizable:undefined
// → 主窗不可调整大小。

describe('U-3 窗口级选项不传 undefined', () => {
  it('主窗（无 winOpts）：不带 undefined 键，focusable 显式 true', () => {
    captured.opts.length = 0
    createWindow()
    const o = captured.opts.at(-1) as Record<string, unknown>
    const undef = Object.entries(o).filter(([, v]) => v === undefined).map(([k]) => k)
    expect(undef).toEqual([])
    expect(o.focusable).toBe(true)
    expect('frame' in o).toBe(false)
    expect('transparent' in o).toBe(false)
    expect('resizable' in o).toBe(false)
    expect('opacity' in o).toBe(false)
  })

  it('overlay（winOpts 全量）：明确值原样传入，focusable false', () => {
    captured.opts.length = 0
    createWindow({
      width: 1920,
      height: 1080,
      autoLoad: false,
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
    const o = captured.opts.at(-1) as Record<string, unknown>
    expect(o.focusable).toBe(false)
    expect(o.frame).toBe(false)
    expect(o.transparent).toBe(true)
    expect(o.fullscreen).toBe(true)
    expect(o.alwaysOnTop).toBe(true)
    expect(o.skipTaskbar).toBe(true)
    expect(o.resizable).toBe(false)
    const undef = Object.entries(o).filter(([, v]) => v === undefined).map(([k]) => k)
    expect(undef).toEqual([])
  })
})
