// frame.ts：iframe 桥会话管理（§12.3 方式 1 / §11.5）。
// 三 token 分置（HANDOFF §1，勿混）：
//  - 内核 WS token：仅 kernel.ts（octd stdout auth 行，32B hex）。
//  - 插件握手 token（OCT_CHANNEL_TOKEN）：仅内核 spawn 注入（宿主不接触）。
//  - iframe 会话子 token：**仅本文件签发**（crypto.randomBytes(24)，§2.4
//    插件握手 token 同规格 24B hex）。任何其它模块不得调用 randomBytes
//    生成桥 token。
import { randomBytes } from 'node:crypto'
import { readFileSync } from 'node:fs'
import { join } from 'node:path'

export interface FrameSession {
  sessionId: string
  pluginId: string
  /** iframe 加载 origin（内核静态服务）：http://127.0.0.1:<port>。 */
  origin: string
  /** manifest.ui.bridgeMethods（默认 [] 全禁）。 */
  whitelist: string[]
  createdAt: number
}

/** 与 oct-frame compileWhitelist 完全一致：精确命中 + * 后缀前缀通配。 */
export function compileWhitelist(rules: string[]): (method: string) => boolean {
  const exact = new Set<string>()
  const prefixes: string[] = []
  for (const r of rules) {
    if (typeof r !== 'string' || r.length === 0) continue
    if (r.endsWith('*')) prefixes.push(r.slice(0, -1))
    else exact.add(r)
  }
  return (method: string): boolean => {
    if (exact.has(method)) return true
    return prefixes.some((p) => method.startsWith(p))
  }
}

export interface UiDecl {
  entry: string
  bridgeMethods: string[]
  allowSameOrigin: boolean
  /** manifest 是否显式声明 ui（U-2：app 无 ui 声明走宿主内置入口页）。 */
  declared: boolean
}

/** loadUiDecl：宿主只读 manifest.json 取 ui 声明（文档外扩展：
 * 内核 plugin.list 不含 manifest 面；分发态 state/plugins-installed/
 * 查找顺序随 E 段安装功能扩展）。文件缺失/字段非法 → 保守默认（全禁）。
 * declared 区分「无声明」（false，宿主内置入口页）与「声明但字段非法」
 * （true，仍按保守默认渲染插件页）。 */
export function loadUiDecl(root: string, pluginId: string): UiDecl {
  const fallback: UiDecl = {
    entry: 'ui/index.html',
    bridgeMethods: [],
    allowSameOrigin: false,
    declared: false,
  }
  try {
    const raw = JSON.parse(
      readFileSync(join(root, 'plugins', pluginId, 'manifest.json'), 'utf-8'),
    ) as { ui?: Partial<UiDecl> }
    const ui = raw.ui
    if (!ui) return fallback
    return {
      entry: typeof ui.entry === 'string' && ui.entry.length > 0 ? ui.entry : fallback.entry,
      bridgeMethods: Array.isArray(ui.bridgeMethods)
        ? ui.bridgeMethods.filter((m): m is string => typeof m === 'string')
        : [],
      allowSameOrigin: ui.allowSameOrigin === true,
      declared: true,
    }
  } catch {
    return fallback
  }
}

export class FrameRegistry {
  private readonly sessions = new Map<string, FrameSession>()
  private readonly root: string
  private readonly originOf: () => string | null

  constructor(root: string, originOf: () => string | null) {
    this.root = root
    this.originOf = originOf
  }

  /** issueSession：签发会话子 token（24B hex，§2.4 同规格；仅本文件）。 */
  issueSession(pluginId: string):
    | { session: FrameSession; src: string; allowSameOrigin: boolean; hasUi: boolean }
    | { error: string } {
    const origin = this.originOf()
    if (!origin) return { error: '内核未连接' }
    const decl = loadUiDecl(this.root, pluginId)
    const sessionId = randomBytes(24).toString('hex')
    const session: FrameSession = {
      sessionId,
      pluginId,
      origin,
      whitelist: decl.bridgeMethods,
      createdAt: Date.now(),
    }
    this.sessions.set(sessionId, session)
    // 静态服务映射（A 段）：/plugin/<id>/* → plugins/<id>/ui/；manifest.ui.entry
    // 相对插件根（§7.2 示例 ui/index.html），URL 面需剥 ui/ 前缀。
    const urlEntry = decl.entry.replace(/^ui\//, '')
    const src = `${origin}/plugin/${pluginId}/${urlEntry}`
    // U-2：hasUi=false 时渲染层走宿主内置入口页（app 无 ui 声明不得白屏）。
    return { session, src, allowSameOrigin: decl.allowSameOrigin, hasUi: decl.declared }
  }

  get(sessionId: string): FrameSession | undefined {
    return this.sessions.get(sessionId)
  }

  /**
   * filter：sessionId 存在性 + 方法白名单（精确/前缀通配，对齐
   * oct-frame setWhitelist 语义）。denied 返回原因（审计用）。
   */
  filter(
    sessionId: string,
    method: string,
  ): { ok: true; session: FrameSession } | { ok: false; reason: string; session?: FrameSession } {
    const session = this.sessions.get(sessionId)
    if (!session) return { ok: false, reason: 'unknown-session' }
    if (!compileWhitelist(session.whitelist)(method)) {
      return { ok: false, reason: 'method-not-in-whitelist', session }
    }
    return { ok: true, session }
  }

  drop(sessionId: string): void {
    this.sessions.delete(sessionId)
  }

  /** 全部会话（冒烟/测试用）。 */
  list(): FrameSession[] {
    return [...this.sessions.values()]
  }
}
