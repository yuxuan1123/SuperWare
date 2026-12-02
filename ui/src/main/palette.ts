// palette.ts：命令面板数据源（§12.5「命令面板」）。
// M4 G 段：数据源切换内核 command.list（manifest commands 聚合，含 params
// 表单；替代 plugin.list + 宿主 manifest 只读桥过渡面）。
import { ipcMain } from 'electron'
import type { KernelClient } from './kernel'

export interface PaletteCommand {
  pluginId: string
  name: string
  desc?: string
  method: string
  params?: Array<{ name?: string; type?: string; needs?: string[] }>
}

/** collectCommands：内核 command.list（§5.6，M4 G 段）。 */
export async function collectCommands(kernel: KernelClient): Promise<PaletteCommand[]> {
  const rows = (await kernel.rpc('command.list')) as Array<Record<string, unknown>>
  const out: PaletteCommand[] = []
  for (const c of rows) {
    if (typeof c.method !== 'string' || c.method.length === 0) continue
    if (typeof c.pluginId !== 'string') continue
    out.push({
      pluginId: c.pluginId,
      name: typeof c.name === 'string' ? c.name : c.method,
      desc: typeof c.desc === 'string' ? c.desc : undefined,
      method: c.method,
      params: Array.isArray(c.params) ? (c.params as PaletteCommand['params']) : undefined,
    })
  }
  return out
}

/** initPalette：注册 palette:list channel（渲染层经 octHost.palette.list）。 */
export function initPalette(kernel: KernelClient): void {
  ipcMain.handle('palette:list', () => collectCommands(kernel))
}
