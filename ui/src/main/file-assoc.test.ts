// file-assoc.test.ts：on_file_ext 后缀归一化与路由（§12.5 行 1261 用户裁决版）。
import { afterEach, describe, expect, it, vi } from 'vitest'
import { normalizeExt, routeOpenedFiles } from './file-assoc'

vi.mock('electron', () => ({ ipcMain: { handle: vi.fn(), on: vi.fn() } }))
vi.mock('./tray', () => ({ touchRecent: vi.fn() }))
vi.mock('./manifest', () => ({
  readManifestView: vi.fn(async (_root: string, pluginId: string) => {
    if (pluginId === 'oct.md-view') return { id: 'oct.md-view', triggers: { on_file_ext: ['.md', 'markdown'] } }
    if (pluginId === 'oct.notes') return { id: 'oct.notes', triggers: { on_file_ext: ['txt'] } }
    return { id: pluginId }
  }),
}))
import { readManifestView } from './manifest'

afterEach(() => vi.clearAllMocks())

describe('normalizeExt', () => {
  it('无点自动补、统一小写、去空白', () => {
    expect(normalizeExt('md')).toBe('.md')
    expect(normalizeExt('.MD')).toBe('.md')
    expect(normalizeExt('  txt ')).toBe('.txt')
    expect(normalizeExt('')).toBe('')
  })
})

describe('routeOpenedFiles（on_file_ext 路由，无匹配忽略）', () => {
  const mkDeps = (ids: string[]) => ({
    root: 'R',
    kernel: {
      rpc: vi.fn(async (method: string) => {
        if (method === 'plugin.list') return ids.map((id) => ({ id }))
        return { ok: true }
      }),
    },
    getWin: () => null,
  })

  it('后缀匹配：.md 命中 md-view，txt 命中 notes，多插件各自转发', async () => {
    const deps = mkDeps(['oct.md-view', 'oct.notes', 'oct.other'])
    const out = await routeOpenedFiles(
      deps as never,
      ['app.exe', 'a.md', 'b.txt'],
    )
    expect(out.map((m) => m.pluginId).sort()).toEqual(['oct.md-view', 'oct.notes'])
    expect(out.find((m) => m.pluginId === 'oct.md-view')?.paths).toEqual(['a.md'])
    expect(out.find((m) => m.pluginId === 'oct.notes')?.paths).toEqual(['b.txt'])
    // 匹配插件 lazy 拉起（plugin.start 调用）。
    expect(deps.kernel.rpc).toHaveBeenCalledWith('plugin.start', { pluginId: 'oct.md-view' })
    expect(deps.kernel.rpc).toHaveBeenCalledWith('plugin.start', { pluginId: 'oct.notes' })
  })

  it('无匹配：不拉起任何插件，返回空', async () => {
    const deps = mkDeps(['oct.md-view', 'oct.notes'])
    const out = await routeOpenedFiles(deps as never, ['app.exe', 'x.png'])
    expect(out).toEqual([])
    expect(readManifestView).toHaveBeenCalled()
    expect(deps.kernel.rpc).not.toHaveBeenCalledWith('plugin.start', expect.anything())
  })

  it('纯 flags 参数：无文件路径 → 空', async () => {
    const deps = mkDeps(['oct.md-view'])
    const out = await routeOpenedFiles(deps as never, ['app.exe', '--smoke'])
    expect(out).toEqual([])
  })
})
