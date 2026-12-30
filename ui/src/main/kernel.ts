// kernel.ts：octd 生命周期 + WS 客户端 + 事件分发（§5.4 / §2.2 / §2.4）。
//
// token 唯一持有（§2.4 + PLAN-M2 B 段）：内核 WS token 只在启动阶段从
// octd stdout 首行读入，之后仅存于本模块内存。本模块不导出 token 值；
// 除 kernel.ts 外任何模块不得接触内核 token。
import { spawn, type ChildProcess, type SpawnOptions } from 'node:child_process'
import { EventEmitter } from 'node:events'
import { createInterface } from 'node:readline'

/** §5.4 auth 行解析结果。 */
export interface KernelAuth {
  port: number
  token: string
}

export interface RpcError {
  code: number
  message: string
  data?: unknown
}

export interface KernelEvent {
  source: string
  type: string
  data: unknown
}

export interface KernelDeps {
  /** octd.exe 绝对路径（index.ts 解析：打包态 resources/kernel/octd.exe）。 */
  octdPath: string
  /** 项目根（--root：plugins/ state/ resources/ 所在目录）。 */
  root: string
  /** 状态根（M6 C2 --state-root：默认 <root>/state；便携模式落程序目录）。 */
  stateRoot?: string
  /** 测试注入：spawn 工厂。 */
  spawnFn?: typeof spawn
  /** 测试注入：WebSocket 工厂。 */
  wsCtor?: typeof WebSocket
  /** auth 行等待超时（§5.4：60s）。 */
  authTimeoutMs?: number
  /** RPC 默认超时。 */
  rpcTimeoutMs?: number
}

/** §5.4 auth 行格式：{"auth":{"port":51917,"token":"<32字节hex>"}} */
export function parseAuthLine(line: string): KernelAuth {
  let parsed: { auth?: { port?: unknown; token?: unknown } }
  try {
    parsed = JSON.parse(line)
  } catch (err) {
    throw new Error(`octd: auth 行非 JSON: ${line.slice(0, 120)}`)
  }
  const a = parsed.auth
  if (typeof a?.port !== 'number' || !Number.isInteger(a.port) || a.port <= 0) {
    throw new Error(`octd: auth 行端口非法: ${line.slice(0, 120)}`)
  }
  if (typeof a?.token !== 'string' || !/^[0-9a-f]{64}$/.test(a.token)) {
    throw new Error(`octd: auth 行 token 非法（须 32 字节 hex）: ${line.slice(0, 120)}`)
  }
  return { port: a.port, token: a.token }
}

interface PendingCall {
  resolve: (v: unknown) => void
  reject: (e: RpcError) => void
  timer: ReturnType<typeof setTimeout>
}

/** 内核→宿主请求处理器（M4 F 段，§13.2 OS 采集由宿主执行）。 */
export type HostRequestHandler = (params: unknown) => Promise<unknown>

const BACKOFF_BASE_MS = 500
const BACKOFF_MAX_MS = 30_000

/** 指数退避 + 全抖动（±20%），上限 30s（§2.2 宿主恢复行）。 */
export function nextBackoff(attempt: number): number {
  const exp = Math.min(BACKOFF_MAX_MS, BACKOFF_BASE_MS * 2 ** Math.max(0, attempt))
  const jitter = (Math.random() * 0.4 - 0.2) * exp
  return Math.round(exp + jitter)
}

export class KernelClient extends EventEmitter {
  private readonly deps: Required<Pick<KernelDeps, 'octdPath' | 'root'>> & KernelDeps
  private auth: KernelAuth | null = null
  private proc: ChildProcess | null = null
  private ws: WebSocket | null = null
  private nextId = 1
  private readonly pending = new Map<number, PendingCall>()
  private reconnectAttempt = 0
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null
  private stopped = false
  private authed = false
  private readonly requestHandlers = new Map<string, HostRequestHandler>()

  constructor(deps: KernelDeps) {
    super()
    this.deps = deps
  }

  /** 内核端口/是否连接（供窗口层展示；不含 token）。 */
  get port(): number | null {
    return this.auth?.port ?? null
  }

  get connected(): boolean {
    return this.ws !== null && this.ws.readyState === 1 && this.authed
  }

  /**
   * startKernel（§5.4）：普通 spawn octd（§2.3/HANDOFF §3：不进 jobobj），
   * 读 stdout 首行 auth（超时拒绝并杀掉进程）。
   */
  async start(): Promise<KernelAuth> {
    const args = ['--root', this.deps.root]
    if (this.deps.stateRoot) args.push('--state-root', this.deps.stateRoot)
    const spawnFn = this.deps.spawnFn ?? spawn
    const proc = spawnFn(this.deps.octdPath, args, {
      stdio: ['ignore', 'pipe', 'inherit'],
      windowsHide: true,
    } as SpawnOptions)
    this.proc = proc

    const auth = await new Promise<KernelAuth>((resolve, reject) => {
      let settled = false
      const fail = (err: Error): void => {
        if (settled) return
        settled = true
        this.killProc()
        reject(err)
      }
      proc.once('error', (err) => fail(new Error(`octd: spawn 失败: ${err.message}`)))
      const timeout = this.deps.authTimeoutMs ?? 60_000
      const rl = createInterface({ input: proc.stdout! })
      const timer = setTimeout(() => {
        if (settled) return
        fail(new Error(`octd: 等待 auth 行超时（${timeout}ms，§5.4 60s）`))
      }, timeout)
      rl.on('line', (line) => {
        if (settled) return
        settled = true
        clearTimeout(timer)
        rl.close()
        try {
          resolve(parseAuthLine(line))
        } catch (err) {
          this.killProc()
          reject(err)
        }
      })
      proc.once('exit', (code) => {
        if (settled) return
        settled = true
        clearTimeout(timer)
        rl.close()
        reject(new Error(`octd: 进程在 auth 行前退出（code=${code}）`))
      })
    })
    this.auth = auth
    await this.connect()
    return auth
  }

  /** connectWS（§2.4）：token 仅经查询参数，不落盘；失败进重连退避。 */
  private async connect(): Promise<void> {
    if (this.stopped || !this.auth) return
    const Ws = this.deps.wsCtor ?? WebSocket
    const url = `ws://127.0.0.1:${this.auth.port}/ws?token=${this.auth.token}`
    const ws = new Ws(url)
    this.ws = ws

    ws.addEventListener('open', () => {
      this.reconnectAttempt = 0
      // §5.4：连接后首帧必须 kernel.hello（唯一事件广播目标，§2.4）。
      // hello 是单向帧（§5.4 无响应）：不置 authed——authed 的 ack 条件是
      // 后续 resync 成功或收到内核事件/任意帧（hello 被拒 = 内核断连，
      // authed 保持 false，UI 不会误报已连接）。
      ws.send(
        JSON.stringify({
          jsonrpc: '2.0',
          id: 0,
          method: 'kernel.hello',
          params: { client: 'octplugin-host', token: this.auth!.token },
        }),
      )
      // §2.2 宿主恢复行：重连后重放状态；resync 成功即 hello 被内核接受的
      // 强信号（请求走通了同一条已认证连接）。
      void this.resync()
    })
    ws.addEventListener('message', (ev) => {
      this.handleMessage(String(ev.data))
    })
    ws.addEventListener('close', () => {
      const wasAuthed = this.authed
      this.authed = false
      if (!this.stopped) {
        if (wasAuthed) this.emit('disconnected')
        this.scheduleReconnect()
      }
    })
    ws.addEventListener('error', () => {
      /* close 事件随后到达，重连统一走 close 分支 */
    })
  }

  /** 重连后重放状态（§2.2）：plugin.list + kernel.stats 结果以事件转交渲染层。 */
  private async resync(): Promise<void> {
    try {
      const [plugins, stats] = await Promise.all([
        this.rpc('plugin.list'),
        this.rpc('kernel.stats'),
      ])
      // resync 成功 = hello 已被内核接受（ack 语义，见 connect.open）。
      if (!this.authed) {
        this.authed = true
        this.emit('connected')
      }
      this.emit('state-resync', { plugins, stats })
    } catch {
      /* 状态重放失败不致命：下次广播事件会刷新 */
    }
  }

  /** §5.6.1：请求有 id 原样回显；事件/通知无 id。 */
  private handleMessage(text: string): void {
    let frame: { id?: unknown; result?: unknown; error?: RpcError; method?: string; params?: unknown }
    try {
      frame = JSON.parse(text)
    } catch {
      return
    }
    if (frame.method === 'event') {
      const p = frame.params as KernelEvent
      // 事件帧只发给已认证的宿主连接（§2.4）——收到即 hello 被接受的 ack。
      if (!this.authed) {
        this.authed = true
        this.emit('connected')
      }
      this.emit('event', p)
      return
    }
    if (typeof frame.id === 'number' && this.pending.has(frame.id)) {
      const call = this.pending.get(frame.id)!
      this.pending.delete(frame.id)
      clearTimeout(call.timer)
      if (frame.error) call.reject(frame.error)
      else call.resolve(frame.result)
      return
    }
    // 内核→宿主请求帧（M4 F 段，§13.2）：id 不在 pending 且有 method →
    // 交给注册的请求处理器，响应帧原样回显 id。
    if (typeof frame.id === 'number' && typeof frame.method === 'string') {
      const handler = this.requestHandlers.get(frame.method)
      if (!handler) {
        this.replyHostError(frame.id, { code: -32_601, message: `宿主未注册请求处理器: ${frame.method}` })
        return
      }
      void handler(frame.params).then(
        (result) => {
          this.sendFrame({ jsonrpc: '2.0', id: frame.id, result })
        },
        (err) => {
          const e = err as RpcError
          this.replyHostError(frame.id, {
            code: typeof e?.code === 'number' ? e.code : -32_000,
            message: typeof e?.message === 'string' ? e.message : String(err),
          })
        },
      )
    }
  }

  /** 回宿主错误帧（原样回显 id，§5.6.1）。 */
  private replyHostError(id: unknown, error: RpcError): void {
    this.sendFrame({ jsonrpc: '2.0', id, error })
  }

  private sendFrame(frame: unknown): void {
    if (!this.ws || this.ws.readyState !== 1) return
    this.ws.send(JSON.stringify(frame))
  }

  /**
   * 注册内核→宿主请求处理器（M4 F 段，§13.2）。
   * 返回注销函数；同一 method 重复注册后者覆盖前者。
   */
  onRequest(method: string, handler: HostRequestHandler): () => void {
    this.requestHandlers.set(method, handler)
    return () => {
      if (this.requestHandlers.get(method) === handler) this.requestHandlers.delete(method)
    }
  }

  /** rpc 封装：JSON-RPC id 自增、超时、错误码透传（§2.2 宿主恢复行/§5.6）。 */
  rpc(method: string, params?: unknown, timeoutMs?: number): Promise<unknown> {
    if (!this.ws || this.ws.readyState !== 1) {
      return Promise.reject({ code: -32_009, message: '内核未连接' } as RpcError)
    }
    const id = this.nextId++
    const timeout = timeoutMs ?? this.deps.rpcTimeoutMs ?? 10_000
    return new Promise<unknown>((resolve, reject) => {
      const timer = setTimeout(() => {
        this.pending.delete(id)
        reject({ code: -32_001, message: `RPC 超时: ${method}` } as RpcError)
      }, timeout)
      this.pending.set(id, { resolve, reject, timer })
      this.ws!.send(
        JSON.stringify({
          jsonrpc: '2.0',
          id,
          method,
          params: params ?? {},
        }),
      )
    })
  }

  /** 事件订阅（KernelEvent: {source,type,data}，§5.7）。 */
  onEvent(handler: (ev: KernelEvent) => void): () => void {
    this.on('event', handler)
    return () => this.off('event', handler)
  }

  private scheduleReconnect(): void {
    if (this.stopped) return
    if (this.reconnectTimer) clearTimeout(this.reconnectTimer)
    const delay = nextBackoff(this.reconnectAttempt++)
    this.reconnectTimer = setTimeout(() => {
      void this.connect().catch(() => {
        /* close 事件会再次调度 */
      })
    }, delay)
  }

  private killProc(): void {
    this.proc?.kill()
    this.proc = null
  }

  stop(): void {
    this.stopped = true
    if (this.reconnectTimer) clearTimeout(this.reconnectTimer)
    for (const [, call] of this.pending) {
      clearTimeout(call.timer)
      call.reject({ code: -32_009, message: '内核已停止' })
    }
    this.pending.clear()
    this.ws?.close()
    this.killProc()
  }
}
