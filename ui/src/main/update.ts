// update.ts：更新检查（M6 C3 / E2，§15.3）——配置化静态 manifest，只检查 +
// 提示，不下载、不安装。
//   - feed URL：env OCT_UPDATE_URL（优先）或设置 updateManifestUrl；默认空 = 关闭
//     （不发任何网络请求）。
//   - 宿主启动后异步检查（超时 ≤3s；离线/无源/畸形 manifest 不阻塞启动、不崩溃，
//     仅在配置了 URL 时提示 update.available 事件）。
//   - 手动检查：ipc 'update:check'（preload octHost.update.check()）。
import { app, ipcMain, type BrowserWindow } from 'electron'
import { readSetting } from './settings'

export interface UpdateFile {
  name: string
  size: number
  sha256: string
}

export interface UpdateManifest {
  schema: 'superware-update/1'
  version: string
  generatedAt?: string
  notes?: string
  files?: UpdateFile[]
}

export interface UpdateCheckResult {
  available: boolean
  current: string
  latest?: string
  notes?: string
  files?: UpdateFile[]
  disabled?: boolean
  error?: string
}

export type UpdateFetch = (
  url: string,
  init?: { signal?: AbortSignal },
) => Promise<{ ok: boolean; status: number; json: () => Promise<unknown> }>

const SHA256_RE = /^[0-9a-f]{64}$/

/** compareVersions：语义版本比较（主.次.修订；忽略 -预发布 后缀）。 */
export function compareVersions(a: string, b: string): number {
  const parse = (v: string): number[] =>
    v
      .trim()
      .replace(/^v/i, '')
      .split(/[-+]/)[0]!
      .split('.')
      .map((x) => {
        const n = Number.parseInt(x, 10)
        return Number.isFinite(n) ? n : 0
      })
  const pa = parse(a)
  const pb = parse(b)
  const n = Math.max(pa.length, pb.length)
  for (let i = 0; i < n; i++) {
    const x = pa[i] ?? 0
    const y = pb[i] ?? 0
    if (x < y) return -1
    if (x > y) return 1
  }
  return 0
}

/** validateManifest：静态 manifest 字段自检（schema/version/files）。 */
export function validateManifest(raw: unknown): UpdateManifest | null {
  if (!raw || typeof raw !== 'object') return null
  const m = raw as Record<string, unknown>
  if (m['schema'] !== 'superware-update/1') return null
  if (typeof m['version'] !== 'string' || !/^\d+\.\d+\.\d+/.test(m['version'].trim())) return null
  let files: UpdateFile[] | undefined
  if (m['files'] !== undefined) {
    if (!Array.isArray(m['files'])) return null
    files = []
    for (const f of m['files']) {
      if (!f || typeof f !== 'object') return null
      const x = f as Record<string, unknown>
      if (typeof x['name'] !== 'string' || !x['name']) return null
      if (typeof x['size'] !== 'number' || !Number.isFinite(x['size']) || x['size'] < 0) return null
      if (typeof x['sha256'] !== 'string' || !SHA256_RE.test(x['sha256'].toLowerCase())) return null
      files.push({ name: x['name'], size: x['size'], sha256: x['sha256'].toLowerCase() })
    }
  }
  return {
    schema: 'superware-update/1',
    version: m['version'].trim(),
    generatedAt: typeof m['generatedAt'] === 'string' ? m['generatedAt'] : undefined,
    notes: typeof m['notes'] === 'string' ? m['notes'] : undefined,
    files,
  }
}

/** checkForUpdate：只检查（不下载不安装）；任何错误转为可读 error，不抛。 */
export async function checkForUpdate(opts: {
  current: string
  url: string
  fetchFn?: UpdateFetch
  timeoutMs?: number
}): Promise<UpdateCheckResult> {
  const current = opts.current
  const url = (opts.url || '').trim()
  if (!url) return { available: false, current, disabled: true }
  if (!/^https?:\/\//i.test(url)) {
    return { available: false, current, error: `更新源 URL 非法（需 http/https）: ${url}` }
  }
  const timeoutMs = opts.timeoutMs ?? 3000
  const fetchFn: UpdateFetch = opts.fetchFn ?? ((u, init) => fetch(u, init) as never)
  const controller = new AbortController()
  const timer = setTimeout(() => controller.abort(), timeoutMs)
  try {
    const resp = await fetchFn(url, { signal: controller.signal })
    if (!resp.ok) {
      return { available: false, current, error: `更新源不可达（HTTP ${resp.status}）` }
    }
    let raw: unknown
    try {
      raw = await resp.json()
    } catch {
      return { available: false, current, error: '更新源返回非法 JSON' }
    }
    const mf = validateManifest(raw)
    if (!mf) return { available: false, current, error: '更新 manifest 畸形或字段缺失（需 superware-update/1 + version）' }
    const available = compareVersions(mf.version, current) > 0
    return { available, current, latest: mf.version, notes: mf.notes, files: mf.files }
  } catch (err) {
    const e = err as { name?: string; message?: string }
    const msg = e?.name === 'AbortError' ? `更新检查超时（${timeoutMs}ms）` : `更新源不可达: ${e?.message ?? String(err)}`
    return { available: false, current, error: msg }
  } finally {
    clearTimeout(timer)
  }
}

/** resolveUpdateUrl：env OCT_UPDATE_URL 优先，其次设置 updateManifestUrl；空 = 关闭。 */
export function resolveUpdateUrl(): string {
  const env = (process.env['OCT_UPDATE_URL'] ?? '').trim()
  if (env) return env
  const s = readSetting('updateManifestUrl')
  return typeof s === 'string' ? s.trim() : ''
}

/** startupUpdateCheck：启动后异步检查；有更新仅发 update.available 事件提示。 */
export async function startupUpdateCheck(
  getWindow: () => BrowserWindow | null,
  opts: { current?: string; url?: string; fetchFn?: UpdateFetch } = {},
): Promise<UpdateCheckResult | null> {
  const url = opts.url ?? resolveUpdateUrl()
  if (!url) return null // 默认关闭：不发网络请求
  const r = await checkForUpdate({
    current: opts.current ?? app.getVersion(),
    url,
    fetchFn: opts.fetchFn,
  })
  if (r.available) {
    const win = getWindow()
    if (win && !win.isDestroyed()) {
      win.webContents.send('kernel:event', {
        source: 'host',
        type: 'update.available',
        data: { current: r.current, latest: r.latest, notes: r.notes },
      })
    }
    console.log(`[update] 发现新版本 ${r.latest}（当前 ${r.current}）——仅提示，不自动下载`)
  } else if (r.error) {
    console.warn(`[update] 检查失败（不阻塞启动）: ${r.error}`)
  }
  return r
}

/** initUpdateIpc：注册手动检查通道 'update:check'（只检查+返回结果，不下载）。 */
export function initUpdateIpc(opts: { getWindow: () => BrowserWindow | null }): void {
  ipcMain.handle('update:check', async () =>
    checkForUpdate({ current: app.getVersion(), url: resolveUpdateUrl() }),
  )
  ipcMain.removeAllListeners('update:startup') // no-op 占位，避免重复注册语义歧义
  void opts
}
