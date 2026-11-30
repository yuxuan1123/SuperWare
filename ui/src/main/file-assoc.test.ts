// file-assoc.test.ts：on_file_ext 后缀归一化与路由（§12.5 行 1261 用户裁决版）
// + registerFileAssoc argv 数组断言（F 段 must-fix：/d 值单元素、不 split）。
import { afterEach, describe, expect, it, vi } from 'vitest'
import { normalizeExt, registerFileAssoc, routeOpenedFiles } from './file-assoc'

// promisify(execFile) 回调式 mock：捕获 argv 供断言。
const execFileMock = vi.hoisted(() =>
  vi.fn((_f: string, _a: string[], cb?: (e: null, o: string, s: string) => void) => {
    if (cb) cb(null, '', '')
  }),
)

vi.mock('electron', () => ({ ipcMain: { handle: vi.fn(), on: vi.fn() } }))
vi.mock('node:child_process', () => ({ execFile: execFileMock }))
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

describe('registerFileAssoc（argv 数组，F 段 must-fix）', () => {
  it('open\command 的 /d 值作为单个 argv 元素（含引号字符、无转义反斜杠、不 split）', async () => {
    const exe = 'C:\\Program Files\\App\\app.exe'
    const calls = await registerFileAssoc(exe, ['.md'])
    // 返回的 argv 清单中 command 键调用：key 无字面引号包裹、/d 值单元素。
    const cmdCall = calls.find((c) => c[1] === 'HKCU\\Software\\Classes\\Applications\\octplugin-host.exe\\shell\\open\\command')
    expect(cmdCall).toBeDefined()
    expect(cmdCall![0]).toBe('add')
    const dIdx = cmdCall!.indexOf('/d')
    expect(dIdx).toBeGreaterThan(0)
    expect(cmdCall![dIdx + 1]).toBe(`"${exe}" "%1"`)
    expect(cmdCall![cmdCall!.length - 1]).toBe('/f')
    // 实际执行 argv 与返回清单一致（mock execFile 捕获）。
    expect(execFileMock).toHaveBeenCalledWith(
      'reg.exe',
      expect.arrayContaining([`"${exe}" "%1"`]),
      expect.any(Function),
    )
    // 无 split 痕迹：argv 元素不含字面反斜杠引号（旧实现损坏特征）。
    expect(cmdCall!.some((a) => String(a).includes('\\"'))).toBe(false)
    // 其余元素（key/开关/值）均无空格（split 会在此产生多元素）。
    for (const a of cmdCall!) {
      if (a === `"${exe}" "%1"`) continue // /d 数据允许空格
      expect(String(a)).not.toContain(' ')
    }
  })

  it('FriendlyAppName 与后缀 OpenWithProgids 亦为显式 argv', async () => {
    const calls = await registerFileAssoc('C:\\App\\x.exe', ['.md', 'MD', '.txt'])
    const friendly = calls.find((c) => c.includes('FriendlyAppName'))
    expect(friendly).toBeDefined()
    expect(friendly!.indexOf('/d')).toBeGreaterThan(0)
    expect(friendly![friendly!.indexOf('/d') + 1]).toBe('SuperWare')
    const extCalls = calls.filter((c) => String(c[1]).includes('OpenWithProgids'))
    expect(extCalls.map((c) => c[1])).toEqual([
      'HKCU\\Software\\Classes\\.md\\OpenWithProgids',
      'HKCU\\Software\\Classes\\.txt\\OpenWithProgids',
    ])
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
