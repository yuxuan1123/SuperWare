// manifest.ts：插件 manifest 只读桥（§12.4 E/F/I/L 面板数据面）。
//
// 面板 E/F/I/L 需要 manifest 静态声明（settingsSchema/functions/hotkeys），
// 内核 plugin.details 尚未落地（-32601），此处宿主只读 plugins/<id>/manifest.json
// 作过渡面（文档外扩展，PROBLEMS.md 登记）。只读、不缓存状态、不直写设置
// （§12.5：用户覆盖经内核 RPC，宿主不直写文件）。
import { ipcMain } from 'electron'
import { readFile } from 'node:fs/promises'
import { resolve } from 'node:path'

/** 面板需要的 manifest 子集（settingsSchema/functions/hotkeys 静态声明）。 */
export interface ManifestView {
  id: string
  name: string
  version?: string
  settingsSchema?: Record<string, unknown>
  functions?: Array<{ method: string; description?: string }>
  hotkeys?: Array<{ combo: string; method?: string; window?: unknown }>
}

const PLUGIN_ID_RE = /^[a-z0-9][a-z0-9._-]*$/

/** 只读 manifest.json，返回面板子集；id 非法或文件缺失 → null（面板显示空态）。 */
export async function readManifestView(root: string, pluginId: string): Promise<ManifestView | null> {
  if (!PLUGIN_ID_RE.test(pluginId)) return null
  const path = resolve(root, 'plugins', pluginId, 'manifest.json')
  // 防穿越：解析后必须仍位于 plugins/<pluginId>/ 内。
  const dir = resolve(root, 'plugins', pluginId)
  if (!path.startsWith(dir + '\\') && !path.startsWith(dir + '/')) return null
  try {
    const raw = JSON.parse(await readFile(path, 'utf8')) as {
      id?: string
      name?: string
      version?: string
      settingsSchema?: Record<string, unknown>
      functions?: Array<{ method: string; description?: string }>
      hotkeys?: Array<{ combo: string; method?: string; window?: unknown }>
    }
    return {
      id: raw.id ?? pluginId,
      name: raw.name ?? pluginId,
      version: raw.version,
      settingsSchema: raw.settingsSchema,
      functions: raw.functions,
      hotkeys: raw.hotkeys,
    }
  } catch {
    return null
  }
}

/** initManifest：注册 manifest:read channel（渲染层经 octHost.manifest.read）。 */
export function initManifest(root: string): void {
  ipcMain.handle('manifest:read', async (_ev, pluginId: unknown) => {
    if (typeof pluginId !== 'string') return null
    return readManifestView(root, pluginId)
  })
}
