// windows.test.ts：工厂参数快照断言（nodeIntegration:false 等五项）
// + CSP 字符串精确匹配（§12.2 防回归漂移）。
import { describe, expect, it, vi } from 'vitest'

vi.mock('electron', () => ({
  BrowserWindow: class {
    webContents = { session: { webRequest: { onHeadersReceived: () => {} } } }
    once = () => {}
    show = () => {}
    loadFile = () => {}
    loadURL = () => {}
  },
  session: { defaultSession: { webRequest: { onHeadersReceived: () => {} } } },
}))

import { CSP, SECURE_PREFS } from './windows'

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
