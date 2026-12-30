// update.test.ts：M6 C3 更新检查（E2）——mock feed 三组：有更新 / 无更新 /
// 源不可达；另覆盖畸形 manifest、超时、默认关闭零请求、字段校验。
import { describe, expect, it, vi } from 'vitest'
import { checkForUpdate, compareVersions, startupUpdateCheck, validateManifest } from './update'

vi.mock('electron', () => ({
  app: { getVersion: () => '2.0.0' },
  ipcMain: { handle: vi.fn(), removeAllListeners: vi.fn() },
}))

function feed(body: unknown, status = 200) {
  return vi.fn(async () => ({
    ok: status >= 200 && status < 300,
    status,
    json: async () => body,
  }))
}

const manifest = {
  schema: 'superware-update/1',
  version: '2.1.0',
  generatedAt: '2026-12-30T00:00:00Z',
  notes: 'new',
  files: [{ name: 'SuperWare-Setup-2.1.0.exe', size: 123, sha256: 'a'.repeat(64) }],
}

describe('update.ts（E2 只检查+提示，不下载）', () => {
  it('有更新 → available=true', async () => {
    const f = feed(manifest)
    const r = await checkForUpdate({ current: '2.0.0', url: 'https://feed.example/manifest.json', fetchFn: f })
    expect(r.available).toBe(true)
    expect(r.latest).toBe('2.1.0')
    expect(f).toHaveBeenCalledTimes(1)
  })

  it('无更新（同版本/更低版本）→ available=false 且无 error', async () => {
    for (const v of ['2.0.0', '1.9.9']) {
      const r = await checkForUpdate({
        current: '2.0.0',
        url: 'https://feed.example/manifest.json',
        fetchFn: feed({ ...manifest, version: v }),
      })
      expect(r.available).toBe(false)
      expect(r.error).toBeUndefined()
      expect(r.latest).toBe(v)
    }
  })

  it('源不可达（网络异常 / HTTP 非 2xx / 超时）→ 可读 error、不抛', async () => {
    const r1 = await checkForUpdate({
      current: '2.0.0',
      url: 'https://feed.example/manifest.json',
      fetchFn: vi.fn(async () => {
        throw new Error('ENOTFOUND')
      }),
    })
    expect(r1.available).toBe(false)
    expect(r1.error).toContain('更新源不可达')
    const r2 = await checkForUpdate({
      current: '2.0.0',
      url: 'https://feed.example/manifest.json',
      fetchFn: feed({}, 503),
    })
    expect(r2.error).toContain('HTTP 503')
    const r3 = await checkForUpdate({
      current: '2.0.0',
      url: 'https://feed.example/manifest.json',
      fetchFn: vi.fn(
        (_u: string, init?: { signal?: AbortSignal }) =>
          new Promise<never>((_resolve, reject) => {
            init?.signal?.addEventListener('abort', () => {
              const e = new Error('aborted')
              e.name = 'AbortError'
              reject(e)
            })
          }),
      ),
      timeoutMs: 30,
    })
    expect(r3.error).toContain('超时')
  })

  it('畸形 manifest → 可读 error', async () => {
    const r = await checkForUpdate({
      current: '2.0.0',
      url: 'https://feed.example/manifest.json',
      fetchFn: feed({ schema: 'other', version: '9.9.9' }),
    })
    expect(r.available).toBe(false)
    expect(r.error).toContain('畸形')
    expect(validateManifest(manifest)).not.toBeNull()
    expect(validateManifest({ ...manifest, files: [{ name: 'x', size: 1, sha256: 'zz' }] })).toBeNull()
  })

  it('默认关闭（URL 空）→ 零网络请求、disabled', async () => {
    const f = feed(manifest)
    const r = await checkForUpdate({ current: '2.0.0', url: '', fetchFn: f })
    expect(r).toMatchObject({ available: false, disabled: true })
    expect(f).not.toHaveBeenCalled()
    const s = await startupUpdateCheck(() => null, { url: '', fetchFn: f })
    expect(s).toBeNull()
    expect(f).not.toHaveBeenCalled()
  })

  it('启动检查有更新 → 仅发 update.available 事件（不下载）', async () => {
    const send = vi.fn()
    const win = { isDestroyed: () => false, webContents: { send } }
    const r = await startupUpdateCheck(() => win as never, {
      current: '2.0.0',
      url: 'https://feed.example/manifest.json',
      fetchFn: feed(manifest),
    })
    expect(r?.available).toBe(true)
    expect(send).toHaveBeenCalledWith('kernel:event', {
      source: 'host',
      type: 'update.available',
      data: { current: '2.0.0', latest: '2.1.0', notes: 'new' },
    })
  })

  it('compareVersions 基本序', () => {
    expect(compareVersions('2.1.0', '2.0.0')).toBe(1)
    expect(compareVersions('2.0.0', '2.0.0')).toBe(0)
    expect(compareVersions('1.9.9', '2.0.0')).toBe(-1)
    expect(compareVersions('v2.0.1', '2.0.0')).toBe(1)
  })
})
