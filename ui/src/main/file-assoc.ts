// file-assoc.ts：文件关联（§12.5 行 1261 用户已回写版）。
// 注册键名 octplugin-host.exe（HKCU\Software\Classes\Applications\octplugin-host.exe）；
// 单实例锁 second-instance 按 on_file_ext trigger 匹配插件并转发文件路径
// （lazy 按需拉起），无匹配忽略。注册经 reg.exe（宿主不自建注册表库）。
import { execFile } from 'node:child_process'
import { promisify } from 'node:util'
import { readManifestView } from './manifest'
import type { KernelClient } from './kernel'
import type { BrowserWindow } from 'electron'
import { touchRecent } from './tray'

const execFileP = promisify(execFile)

/** 注册应用打开方式 + 各插件声明的后缀 OpenWithProgids。
 *  开发态 process.execPath 为 electron.exe（command 值按实际路径写，
 *  打包后即 octplugin-host.exe）；键名固定按文档。
 *  全部 reg.exe 调用走显式 argv 数组（不拼命令串、不 split）：
 *  /d 数据作为单个 argv 元素（值内引号为普通字符），实测写入值
 *  = `"C:\...\app.exe" "%1"`（标准打开方式格式，无反斜杠转义残留）。 */
export async function registerFileAssoc(
  execPath: string,
  exts: string[],
): Promise<string[][]> {
  const calls: string[][] = [
    ['add', 'HKCU\\Software\\Classes\\Applications\\octplugin-host.exe', '/v', 'FriendlyAppName', '/t', 'REG_SZ', '/d', 'SuperWare', '/f'],
    [
      'add',
      'HKCU\\Software\\Classes\\Applications\\octplugin-host.exe\\shell\\open\\command',
      '/ve',
      '/t',
      'REG_SZ',
      '/d',
      `"${execPath}" "%1"`,
      '/f',
    ],
  ]
  for (const ext of new Set(exts.map(normalizeExt).filter(Boolean))) {
    calls.push([
      'add',
      `HKCU\\Software\\Classes\\${ext}\\OpenWithProgids`,
      '/v',
      'octplugin-host.exe',
      '/t',
      'REG_NONE',
      '/f',
    ])
  }
  for (const argv of calls) {
    await execFileP('reg.exe', argv)
  }
  return calls
}

/** 后缀归一化：'.md' → .md（无点自动补）。 */
export function normalizeExt(ext: string): string {
  const t = String(ext).trim().toLowerCase()
  if (!t) return ''
  return t.startsWith('.') ? t : `.${t}`
}

/** 收集所有插件声明的 on_file_ext（resync 时全量重注册）。 */
export async function collectFileExts(root: string, plugins: Array<{ id?: string }>): Promise<string[]> {
  const exts: string[] = []
  for (const p of plugins) {
    if (!p.id) continue
    const mv = await readManifestView(root, p.id)
    for (const e of mv?.triggers?.on_file_ext ?? []) {
      const n = normalizeExt(e)
      if (n) exts.push(n)
    }
  }
  return exts
}

export interface FileAssocDeps {
  root: string
  kernel: KernelClient
  getWin: () => BrowserWindow | null
}

/** second-instance 文件参数 → on_file_ext 匹配 → 拉起 + 转发，无匹配忽略。
 *  （用户裁决版：不是 settings.defaultPlugin 路由。） */
export async function routeOpenedFiles(
  deps: FileAssocDeps,
  argv: string[],
): Promise<Array<{ pluginId: string; paths: string[] }>> {
  const paths = argv
    .slice(1)
    .filter((a) => !a.startsWith('-'))
    .filter((a) => a.length > 0)
  if (paths.length === 0) return []
  const plugins = (await deps.kernel.rpc('plugin.list')) as Array<{ id?: string }>
  const matched: Array<{ pluginId: string; paths: string[] }> = []
  for (const p of plugins) {
    if (!p.id) continue
    const mv = await readManifestView(deps.root, p.id)
    const exts = (mv?.triggers?.on_file_ext ?? []).map(normalizeExt).filter(Boolean)
    if (exts.length === 0) continue
    const hit = paths.filter((path) => exts.some((e) => path.toLowerCase().endsWith(e)))
    if (hit.length === 0) continue
    matched.push({ pluginId: mv?.id ?? p.id, paths: hit })
    touchRecent(mv?.id ?? p.id)
    // §7.3：on_file_ext 是 lazy 拉起条件（CallPlugin 内部按需拉起）。
    await deps.kernel.rpc('plugin.start', { pluginId: p.id }).catch(() => {})
    const win = deps.getWin()
    if (win && !win.isDestroyed()) {
      win.webContents.send('kernel:event', {
        source: p.id,
        type: 'file.opened',
        data: { paths: hit },
      })
    }
  }
  return matched
}
