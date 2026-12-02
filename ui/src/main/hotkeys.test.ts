// hotkeys.test.ts：normalizeCombo 归一化（§12.5 MOD_ORDER/FKEYS/KEY_ALIAS）；
// M4 G 段：setOverride 走内核 hotkeys.get/set RPC（覆盖不再落内存直写）。
import { describe, expect, it, vi } from 'vitest'
import { createHotkeys, normalizeCombo, type HotkeyDeps } from './hotkeys'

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

describe('createHotkeys（M4 G 段：覆盖走内核 RPC）', () => {
  it('setOverride 成功 → kernel hotkeys.set；getOverride 从 hotkeys.get 拉取', async () => {
    let overrides: Record<string, string> = {}
    const rpc = vi.fn(async (method: string, params?: Record<string, unknown>) => {
      if (method === 'hotkeys.get') return { overrides: { ...overrides } }
      if (method === 'hotkeys.set') {
        const p = params as { pluginId: string; hotkeyId: string; combo: string }
        if (p.combo === '') delete overrides[`${p.pluginId}::${p.hotkeyId}`]
        else overrides[`${p.pluginId}::${p.hotkeyId}`] = p.combo
        return { ok: true }
      }
      return undefined
    })
    const deps: HotkeyDeps = {
      kernel: { rpc } as never,
      getWin: () => null,
      getOrigin: () => null,
      loadHotkeys: async () => [],
    }
    const reg = createHotkeys(deps)
    await reg.reload()
    const r1 = await reg.setOverride('p1', 'h1', 'Ctrl+Shift+K')
    expect(r1.ok).toBe(true)
    expect(rpc).toHaveBeenCalledWith('hotkeys.set', { pluginId: 'p1', hotkeyId: 'h1', combo: 'Ctrl+Shift+K' })
    await reg.reload()
    expect(reg.getOverride('p1', 'h1')).toBe('Ctrl+Shift+K')
    // 重置：combo null → 删除覆盖。
    const r2 = await reg.setOverride('p1', 'h1', null)
    expect(r2.ok).toBe(true)
    await reg.reload()
    expect(reg.getOverride('p1', 'h1')).toBeUndefined()
  })

  it('setOverride 内核 E_HOTKEY_CONFLICT → ok:false + conflict', async () => {
    const rpc = vi.fn(async (method: string) => {
      if (method === 'hotkeys.get') return { overrides: {} }
      if (method === 'hotkeys.set') {
        const err = new Error('E_HOTKEY_CONFLICT') as Error & { code?: number }
        err.code = -32_006
        throw err
      }
      return undefined
    })
    const reg = createHotkeys({
      kernel: { rpc } as never,
      getWin: () => null,
      getOrigin: () => null,
      loadHotkeys: async () => [],
    })
    const r = await reg.setOverride('p1', 'h1', 'Ctrl+K')
    expect(r.ok).toBe(false)
    expect(r.conflict?.reason).toBe('duplicate-in-host')
  })
})
