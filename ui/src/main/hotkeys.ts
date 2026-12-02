// hotkeys.ts：全局热键（§12.5「全局热键」逐项行为）。
//
// manifest hotkeys 静态声明 → globalShortcut 注册；组合键归一化
// （MOD_ORDER/FKEYS/NAMED_KEYS/KEY_ALIAS 映射表）；冲突检测
// E_HOTKEY_CONFLICT（同宿主重复 combo + globalShortcut.register 失败），
// 冲突清单广播 renderer（L 面板标红）；触发二选一：method（plugin.call，
// lazy 插件由内核 P1 按需拉起）或 window（HotkeyWindowDecl，singleton
// 默认 true）。
//
// 用户覆盖（hotkeys.get/set）：M4 G 段正路 = 内核 RPC（state/hotkeys.json，
// 宿主不直写文件 §12.5）。reload 时从内核拉覆盖表合并 manifest 声明；
// setOverride 经内核校验冲突（E_HOTKEY_CONFLICT）后写盘。
import { globalShortcut } from 'electron'
import type { BrowserWindow } from 'electron'
import type { KernelClient } from './kernel'
import type { ManifestHotkey } from './manifest'
import { touchRecent } from './tray'
import { openPluginWindow } from './win-proxy'

/** 修饰键归一化顺序（§12.5 MOD_ORDER）：Ctrl → Alt → Shift → Super。 */
const MOD_ORDER = ['Ctrl', 'Alt', 'Shift', 'Super'] as const

/** F 键集合（§12.5 FKEYS）。 */
const FKEYS = new Set<string>(Array.from({ length: 24 }, (_, i) => `F${i + 1}`))

/** 命名键别名（§12.5 NAMED_KEYS/KEY_ALIAS）：manifest 写法 → accelerator。 */
const KEY_ALIAS: Record<string, string> = {
  Escape: 'Escape',
  Esc: 'Escape',
  Space: 'Space',
  Tab: 'Tab',
  Return: 'Return',
  Enter: 'Return',
  Backspace: 'Backspace',
  Delete: 'Delete',
  Insert: 'Insert',
  Home: 'Home',
  End: 'End',
  PageUp: 'PageUp',
  PageDown: 'PageDown',
  Up: 'Up',
  Down: 'Down',
  Left: 'Left',
  Right: 'Right',
  plus: 'Plus',
  Plus: 'Plus',
  Minus: 'Minus',
  'CmdOrCtrl': 'CommandOrControl',
  CommandOrControl: 'CommandOrControl',
  Command: 'CommandOrControl',
  Cmd: 'CommandOrControl',
  Win: 'Super',
  Super: 'Super',
}

/** 命名键集合（KEY_ALIAS 值中非修饰键；无修饰单键合法集）。 */
const NAMED_KEYS = new Set<string>(
  Object.values(KEY_ALIAS).filter(
    (v) => !['CommandOrControl', 'Super'].includes(v),
  ),
)

/**
 * normalizeCombo：manifest combo（如 "Alt+M"、"Ctrl+Shift+K"）→ Electron
 * accelerator（§12.5 归一化映射表）。非法组合 → null（跳过注册并记冲突）。
 */
export function normalizeCombo(combo: string): string | null {
  if (typeof combo !== 'string' || combo.trim().length === 0) return null
  const parts = combo
    .trim()
    .split(/[+\s]+/)
    .filter((p) => p.length > 0)
    .map((p) => KEY_ALIAS[p] ?? p)
  if (parts.length === 0) return null
  const mods: string[] = []
  let key: string | null = null
  for (const p of parts) {
    if (p === 'CommandOrControl' || p === 'Ctrl' || p === 'Alt' || p === 'Shift' || p === 'Super') {
      if (!mods.includes(p)) mods.push(p)
    } else if (key === null) {
      key = p
    } else {
      return null // 多个主键
    }
  }
  if (key === null) return null // 裸修饰键
  if (mods.length === 0) {
    // 无修饰键：单键热键须全局唯一，允许字母/数字/F 键/命名键（§12.5）。
    if (!FKEYS.has(key) && !NAMED_KEYS.has(key) && !/^[A-Z0-9]$/.test(key)) return null
    return key
  }
  // MOD_ORDER 排序后拼接（CommandOrControl 属 Ctrl 位，未命中时按序补充）。
  const ordered: string[] = MOD_ORDER.filter((m) => mods.includes(m))
  if (mods.includes('CommandOrControl') && !ordered.includes('Ctrl')) {
    ordered.push('CommandOrControl')
  }
  return [...ordered, key].join('+')
}

export interface HotkeyConflict {
  pluginId: string
  hotkeyId: string
  combo: string
  reason: 'duplicate-in-host' | 'registration-failed' | 'invalid-combo'
}

export interface HotkeyDeps {
  kernel: KernelClient
  getWin: () => BrowserWindow | null
  getOrigin: () => string | null
  /** 全部插件 id + manifest.hotkeys（由外部装配：plugin.list + manifest 桥）。 */
  loadHotkeys: () => Promise<Array<{ pluginId: string; hotkeys: ManifestHotkey[] }>>
}

export interface HotkeyRegistry {
  /** 注册全部插件热键；返回冲突清单（广播 renderer 由调用方做）。 */
  reload(): Promise<HotkeyConflict[]>
  /** 用户覆盖（内核 hotkeys.get/set 正路，§12.5，M4 G 段）。 */
  getOverride(pluginId: string, hotkeyId: string): string | undefined
  setOverride(
    pluginId: string,
    hotkeyId: string,
    combo: string | null,
  ): Promise<{ ok: boolean; conflict: HotkeyConflict | null }>
  /** 卸载全部注册（app will-quit）。 */
  dispose(): void
}

const overrideMem = new Map<string, string>()

function overrideKey(pluginId: string, hotkeyId: string): string {
  return `${pluginId}::${hotkeyId}`
}

export function createHotkeys(deps: HotkeyDeps): HotkeyRegistry {
  /** 已注册 accelerator → 归属（同宿主重复检测）。 */
  const registered = new Map<string, { pluginId: string; hotkeyId: string }>()
  const activeRegistrations = new Set<string>()

  /** syncOverrides：从内核拉覆盖表填内存（§12.5 宿主不直写文件）。 */
  async function syncOverrides(): Promise<void> {
    try {
      const res = (await deps.kernel.rpc('hotkeys.get')) as { overrides?: Record<string, string> }
      overrideMem.clear()
      for (const [k, v] of Object.entries(res?.overrides ?? {})) {
        if (typeof v === 'string' && v.length > 0) overrideMem.set(k, v)
      }
    } catch {
      // 内核面不可用：保留现状（测试环境 mock）。
    }
  }

  async function reload(): Promise<HotkeyConflict[]> {
    const conflicts: HotkeyConflict[] = []
    // 先清旧注册（插件集变化时重载）。
    for (const accel of activeRegistrations) {
      try {
        globalShortcut.unregister(accel)
      } catch {
        // 已注销/系统异常忽略
      }
    }
    activeRegistrations.clear()
    registered.clear()
    await syncOverrides()

    const all = await deps.loadHotkeys()
    for (const { pluginId, hotkeys } of all) {
      for (const hk of hotkeys) {
        const hotkeyId = hk.id ?? `${pluginId}#${hk.combo ?? 'anon'}`
        const combo = overrideMem.get(overrideKey(pluginId, hotkeyId)) ?? hk.combo
        if (!combo) continue
        const accel = normalizeCombo(combo)
        if (!accel) {
          conflicts.push({ pluginId, hotkeyId, combo, reason: 'invalid-combo' })
          continue
        }
        if (registered.has(accel)) {
          const prev = registered.get(accel)
          conflicts.push({ pluginId, hotkeyId, combo: accel, reason: 'duplicate-in-host' })
          if (prev) {
            conflicts.push({ pluginId: prev.pluginId, hotkeyId: prev.hotkeyId, combo: accel, reason: 'duplicate-in-host' })
          }
          continue
        }
        let ok = false
        try {
          ok = globalShortcut.register(accel, () => void trigger(pluginId, hk))
        } catch {
          ok = false
        }
        if (!ok) {
          conflicts.push({ pluginId, hotkeyId, combo: accel, reason: 'registration-failed' })
          continue
        }
        registered.set(accel, { pluginId, hotkeyId })
        activeRegistrations.add(accel)
      }
    }
    return conflicts
  }

  /** 触发二选一（§12.5）：method（plugin.call）或 window（HotkeyWindowDecl）。 */
  async function trigger(pluginId: string, hk: ManifestHotkey): Promise<void> {
    if (hk.window?.page) {
      const origin = deps.getOrigin()
      if (!origin) return
      touchRecent(pluginId)
      openPluginWindow({
        pluginId,
        page: hk.window.page,
        title: hk.window.title ?? pluginId,
        width: hk.window.width,
        height: hk.window.height,
        frameless: hk.window.frameless === true,
        origin,
        // singleton 默认 true（§12.5）：同一 window.page 复用窗口。
        singleton: hk.window.singleton !== false,
      })
      return
    }
    if (hk.method) {
      await deps.kernel.rpc('plugin.call', {
        pluginId,
        method: hk.method,
        params: hk.params ?? {},
        timeoutMs: hk.timeoutMs,
      })
    }
  }

  return {
    reload,
    getOverride: (pluginId, hotkeyId) => overrideMem.get(overrideKey(pluginId, hotkeyId)),
    setOverride: async (pluginId, hotkeyId, combo) => {
      const k = overrideKey(pluginId, hotkeyId)
      try {
        await deps.kernel.rpc('hotkeys.set', {
          pluginId,
          hotkeyId,
          combo: combo ?? '',
        })
      } catch (err) {
        const e = err as { code?: number; message?: string }
        return {
          ok: false,
          conflict: {
            pluginId,
            hotkeyId,
            combo: combo ?? '',
            reason: e?.code === -32_006 ? 'duplicate-in-host' : 'registration-failed',
          } satisfies HotkeyConflict,
        }
      }
      if (combo === null) overrideMem.delete(k)
      else overrideMem.set(k, combo)
      return { ok: true, conflict: null }
    },
    dispose: () => {
      for (const accel of activeRegistrations) {
        try {
          globalShortcut.unregister(accel)
        } catch {
          // 忽略
        }
      }
      activeRegistrations.clear()
      registered.clear()
    },
  }
}

export { MOD_ORDER, FKEYS, KEY_ALIAS }
