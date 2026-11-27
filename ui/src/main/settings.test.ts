// settings.ts 契约测试：键白名单（精确 + perPlugin: 前缀）、默认值、
// 未知键拒绝、写读回环。ipcMain 以 mock 隔离（vitest node 环境）。
import { describe, expect, it, vi } from 'vitest'

vi.mock('electron', () => ({
  ipcMain: { handle: vi.fn() },
}))

import { initSettings, readSetting, writeSetting } from './settings'

describe('settings.ts（§12.4 面板数据面；内核 settings RPC 落地前内存过渡面）', () => {
  it('默认值（10 键）', () => {
    expect(readSetting('mirrorIndex')).toBe('https://registry.npmmirror.com')
    expect(readSetting('defaultLoadMode')).toBe('lazy')
    expect(readSetting('defaultStopPolicy')).toBe('graceful')
    expect(readSetting('memoryLimitMb')).toBe(4096)
    expect(readSetting('capabilityLimit')).toBe(100)
  })

  it('写读回环（精确键）', () => {
    expect(writeSetting('mirrorIndex', 'https://mirror.example.com')).toBe(true)
    expect(readSetting('mirrorIndex')).toBe('https://mirror.example.com')
  })

  it('perPlugin:<id>.<field> 前缀键可写（§12.4 C/F 面板）', () => {
    expect(writeSetting('perPlugin:hello-go.loadMode', 'auto')).toBe(true)
    expect(readSetting('perPlugin:hello-go.loadMode')).toBe('auto')
    expect(writeSetting('perPlugin:hello-go.internal', { k: 'v' })).toBe(true)
  })

  it('未知键拒绝', () => {
    expect(writeSetting('not-a-key', 1)).toBe(false)
    expect(readSetting('not-a-key')).toBeUndefined()
    expect(writeSetting('perPlugin:../escape.loadMode', 'x')).toBe(false)
  })

  it('initSettings 注册 get/set channel', () => {
    expect(() => initSettings()).not.toThrow()
  })
})
