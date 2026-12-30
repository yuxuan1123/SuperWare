// settings.ts：设置读写面（§12.4 面板 A–L 数据面；§12.5 末行 UI 只发意图）。
//
// sidebarOrder/defaultPlugin（面板 D）：正路 = 内核 ui.getSettings/setSettings
// RPC（config/user-settings.json，§4 目录树唯一人工可写配置，M4 G 段落地）。
// 其余键（面板 A/B/C/K + clipboardSyncMs）：内核无对应 RPC 面，维持内存
// 过渡面（PROBLEMS.md 登记），面板契约不变。
import { ipcMain } from 'electron'
import type { KernelClient } from './kernel'

/** 设置键（§12.4 A–L 面板的最小键集 + clipboardSyncMs；未知键拒绝）。
 *  clipboardSyncMs 为 F 段剪贴板轮询间隔（§12.5，文档外扩展键）。
 *  sidebarOrder/defaultPlugin 为 G 段内核 ui.* RPC 持久化键。 */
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
  | 'updateManifestUrl'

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
  'updateManifestUrl',
])

/** UI 偏好键（走内核 ui.* RPC，M4 G 段）。 */
const UI_RPC_KEYS: ReadonlySet<string> = new Set(['sidebarOrder', 'defaultPlugin'])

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
  ['updateManifestUrl', ''],
])

/** 键是否可写：精确键白名单，或 perPlugin:<id>.<field> 前缀（§12.4 C/F 面板）。 */
function knownKey(key: string): boolean {
  return KNOWN_KEYS.has(key) || /^perPlugin:[a-z0-9][a-z0-9._-]*\.[a-zA-Z0-9]+$/.test(key)
}

export function readSetting(key: string): unknown {
  if (!knownKey(key)) return undefined
  return mem.get(key)
}

/** 写设置（内存过渡面；ui 偏好键经内核 RPC 由 initSettings 通道处理）。 */
export function writeSetting(key: string, value: unknown): boolean {
  if (!knownKey(key)) return false
  if (UI_RPC_KEYS.has(key)) return false // 正路走内核 RPC，不写内存
  mem.set(key, value)
  return true
}

/** readUiSetting：经内核 ui.getSettings 读偏好键。 */
export async function readUiSetting(kernel: KernelClient, key: 'sidebarOrder' | 'defaultPlugin'): Promise<unknown> {
  try {
    const ui = (await kernel.rpc('ui.getSettings')) as Record<string, unknown>
    return ui?.[key]
  } catch {
    return mem.get(key) // 内核不可用回内存缺省
  }
}

/** writeUiSetting：经内核 ui.setSettings 合并写（同键集一次 RPC）。 */
export async function writeUiSetting(
  kernel: KernelClient,
  key: 'sidebarOrder' | 'defaultPlugin',
  value: unknown,
): Promise<boolean> {
  try {
    const ui = ((await kernel.rpc('ui.getSettings')) ?? {}) as Record<string, unknown>
    const params: Record<string, unknown> = { sidebarOrder: ui.sidebarOrder ?? [], defaultPlugin: ui.defaultPlugin ?? '' }
    if (key === 'sidebarOrder' && Array.isArray(value)) params.sidebarOrder = value
    if (key === 'defaultPlugin') params.defaultPlugin = typeof value === 'string' ? value : ''
    await kernel.rpc('ui.setSettings', params)
    return true
  } catch {
    return false
  }
}

/** initSettings：注册 settings:get/set channel（渲染层经 octHost.settings）。
 *  UI 偏好键（sidebarOrder/defaultPlugin）走内核 ui.* RPC（M4 G 段正路）。 */
export function initSettings(kernel: KernelClient): void {
  ipcMain.handle('settings:get', (_ev, key: unknown) => {
    if (typeof key !== 'string') return undefined
    if (key === 'sidebarOrder' || key === 'defaultPlugin') {
      return readUiSetting(kernel, key)
    }
    return readSetting(key)
  })
  ipcMain.handle('settings:set', (_ev, key: unknown, value: unknown) => {
    if (typeof key !== 'string') return false
    if (key === 'sidebarOrder' || key === 'defaultPlugin') {
      return writeUiSetting(kernel, key, value)
    }
    return writeSetting(key, value)
  })
}
