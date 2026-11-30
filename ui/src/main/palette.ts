// palette.ts：命令面板数据源（§12.5「命令面板」）。
// 聚合 manifest commands → {pluginId, name, desc, method, params}。
// command.list 内核 RPC schema 已声明、handler 未落地（-32601）——
// 过渡面：plugin.list + 宿主 manifest 只读桥聚合（PROBLEMS.md 登记），
// 内核 command.list 落地后替换数据源，面板契约不变。
import { ipcMain } from 'electron'
import type { KernelClient } from './kernel'
import { readManifestView } from './manifest'

export interface PaletteCommand {
  pluginId: string
  name: string
  desc?: string
  method: string
  params?: Array<{ name?: string; type?: string; needs?: string[] }>
}

/** collectCommands：plugin.list → 各插件 manifest.commands 聚合。 */
export async function collectCommands(
  kernel: KernelClient,
  root: string,
): Promise<PaletteCommand[]> {
  const plugins = (await kernel.rpc('plugin.list')) as Array<{ id?: string }>
  const out: PaletteCommand[] = []
  for (const p of plugins) {
    if (!p.id) continue
    const mv = await readManifestView(root, p.id)
    for (const c of mv?.commands ?? []) {
      if (typeof c.method !== 'string' || c.method.length === 0) continue
      out.push({
        pluginId: mv?.id ?? p.id,
        name: c.name ?? c.method,
        desc: c.desc,
        method: c.method,
        params: c.params,
      })
    }
  }
  return out
}

/** initPalette：注册 palette:list channel（渲染层经 octHost.palette.list）。 */
export function initPalette(kernel: KernelClient, root: string): void {
  ipcMain.handle('palette:list', () => collectCommands(kernel, root))
}
