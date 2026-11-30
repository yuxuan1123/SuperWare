// hotkeys.test.ts：normalizeCombo 归一化（§12.5 MOD_ORDER/FKEYS/KEY_ALIAS）。
import { describe, expect, it, vi } from 'vitest'
import { normalizeCombo } from './hotkeys'

// 隔离 electron（main 进程模块 import globalShortcut 需 mock）。
vi.mock('electron', () => ({
  globalShortcut: {
    register: vi.fn(() => true),
    unregister: vi.fn(),
  },
}))
vi.mock('./win-proxy', () => ({ openPluginWindow: vi.fn() }))
vi.mock('./tray', () => ({ touchRecent: vi.fn() }))

describe('normalizeCombo（§12.5 归一化）', () => {
  it('MOD_ORDER 排序：Alt+M / Shift+Ctrl+K → 规范顺序', () => {
    expect(normalizeCombo('Alt+M')).toBe('Alt+M')
    expect(normalizeCombo('Shift+Ctrl+K')).toBe('Ctrl+Shift+K')
    expect(normalizeCombo('Super+Alt+T')).toBe('Alt+Super+T')
  })

  it('KEY_ALIAS：Esc/CmdOrCtrl/Enter → Escape/CommandOrControl/Return', () => {
    expect(normalizeCombo('CmdOrCtrl+P')).toBe('CommandOrControl+P')
    expect(normalizeCombo('Cmd+P')).toBe('CommandOrControl+P')
    expect(normalizeCombo('Esc')).toBe('Escape')
    expect(normalizeCombo('Enter')).toBe('Return')
  })

  it('FKEYS：F1–F24 无修饰合法', () => {
    expect(normalizeCombo('F1')).toBe('F1')
    expect(normalizeCombo('F24')).toBe('F24')
  })

  it('单键：字母/数字合法；非法主键拒绝', () => {
    expect(normalizeCombo('A')).toBe('A')
    expect(normalizeCombo('9')).toBe('9')
    expect(normalizeCombo('CapsLock')).toBeNull()
  })

  it('裸修饰键 / 多主键 / 空串 → null', () => {
    expect(normalizeCombo('Ctrl')).toBeNull()
    expect(normalizeCombo('Ctrl+Shift')).toBeNull()
    expect(normalizeCombo('Ctrl+A+B')).toBeNull()
    expect(normalizeCombo('')).toBeNull()
    expect(normalizeCombo('   ')).toBeNull()
  })
})
