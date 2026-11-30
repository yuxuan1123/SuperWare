// settings.ts：设置读写面（§12.4 面板 A–L 数据面；§12.5 末行 UI 只发意图）。
//
// 持久化正路：内核 user-settings.json（§6.8 唯一人工可写配置）经内核 RPC
// （kernel.updateSettings）落盘，宿主不直写文件。内核 settings RPC 面尚未
// 实现（文档外扩展，PROBLEMS.md 登记）：本模块当前为内存实现 + IPC 面，
// 待内核 RPC 落地后替换 write 路径，面板契约不变。
import { ipcMain } from 'electron'

/** 设置键（§12.4 A–L 面板的最小键集 + clipboardSyncMs；未知键拒绝）。
 *  clipboardSyncMs 为 F 段剪贴板轮询间隔（§12.5，文档外扩展键）。 */
export type SettingsKey =
  | 'mirrorIndex'
  | 'mirrorCacheDir'
  | 'uvCacheDir'
  | 'defaultLoadMode'
  | 'defaultStopPolicy'
  | 'sidebarOrder'
  | 'defaultPlugin'
  | 'modelsRoot'
  | 'memoryLimitMb'
  | 'capabilityLimit'
  | 'clipboardSyncMs'

const KNOWN_KEYS: ReadonlySet<string> = new Set([
  'mirrorIndex',
  'mirrorCacheDir',
  'uvCacheDir',
  'defaultLoadMode',
  'defaultStopPolicy',
  'sidebarOrder',
  'defaultPlugin',
  'modelsRoot',
  'memoryLimitMb',
  'capabilityLimit',
  'clipboardSyncMs',
])

const mem = new Map<string, unknown>([
  ['mirrorIndex', 'https://registry.npmmirror.com'],
  ['mirrorCacheDir', ''],
  ['uvCacheDir', ''],
  ['defaultLoadMode', 'lazy'],
  ['defaultStopPolicy', 'graceful'],
  ['sidebarOrder', []],
  ['defaultPlugin', ''],
  ['modelsRoot', ''],
  ['memoryLimitMb', 4096],
  ['capabilityLimit', 100],
  ['clipboardSyncMs', 3000],
])

/** 键是否可写：精确键白名单，或 perPlugin:<id>.<field> 前缀（§12.4 C/F 面板）。 */
function knownKey(key: string): boolean {
  return KNOWN_KEYS.has(key) || /^perPlugin:[a-z0-9][a-z0-9._-]*\.[a-zA-Z0-9]+$/.test(key)
}

export function readSetting(key: string): unknown {
  if (!knownKey(key)) return undefined
  return mem.get(key)
}

/** 写设置（内存实现；内核 RPC 落地前为过渡面，不落盘）。 */
export function writeSetting(key: string, value: unknown): boolean {
  if (!knownKey(key)) return false
  mem.set(key, value)
  return true
}

/** initSettings：注册 settings:get/set channel（渲染层经 octHost.settings）。 */
export function initSettings(): void {
  ipcMain.handle('settings:get', (_ev, key: unknown) => {
    if (typeof key !== 'string') return undefined
    return readSetting(key)
  })
  ipcMain.handle('settings:set', (_ev, key: unknown, value: unknown) => {
    if (typeof key !== 'string') return false
    return writeSetting(key, value)
  })
}
