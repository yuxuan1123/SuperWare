// kernel.test.ts（Vitest）：auth 行解析（含垃圾输出负例）、重连退避次数
// 断言（mock ws 客户端）、token 不落盘断言（spy fs 写函数 0 命中 token）。
import { EventEmitter } from 'node:events'
import { PassThrough } from 'node:stream'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { KernelClient, nextBackoff, parseAuthLine } from './kernel'

const AUTH = { port: 51917, token: 'a'.repeat(64) }
const AUTH_LINE = JSON.stringify({ auth: AUTH })

class FakeChild extends EventEmitter {
  stdout = new PassThrough()
  kill = (): boolean => true
}

class FakeWS extends EventEmitter {
  static instances: FakeWS[] = []
  readyState = 0
  sent: string[] = []
  constructor(readonly url: string) {
    super()
    FakeWS.instances.push(this)
    this.readyState = 1
  }
  addEventListener(type: string, cb: (...args: unknown[]) => void): void {
    this.on(type, cb)
  }
  removeEventListener(type: string, cb: (...args: unknown[]) => void): void {
    this.off(type, cb)
  }
  send(data: string): void {
    this.sent.push(data)
  }
  close(): void {
    this.readyState = 3
  }
}

function makeClient(opts?: {
  wsCtor?: typeof WebSocket
  rpcTimeoutMs?: number
}): { client: KernelClient; child: FakeChild } {
  const child = new FakeChild()
  const spawnFn = (() => child) as unknown as typeof import('node:child_process').spawn
  const client = new KernelClient({
    octdPath: 'C:\\fake\\octd.exe',
    root: 'C:\\fake\\root',
    spawnFn,
    wsCtor: opts?.wsCtor ?? (FakeWS as unknown as typeof WebSocket),
    authTimeoutMs: 5000,
    rpcTimeoutMs: opts?.rpcTimeoutMs ?? 1000,
  })
  return { client, child }
}

afterEach(() => {
  vi.useRealTimers()
  FakeWS.instances = []
})

describe('parseAuthLine（§5.4 auth 行）', () => {
  it('正例：标准 auth 行', () => {
    expect(parseAuthLine(AUTH_LINE)).toEqual(AUTH)
  })
  it('负例：垃圾输出', () => {
    expect(() => parseAuthLine('garbage output from octd')).toThrow(/非 JSON/)
  })
  it('负例：端口非法', () => {
    expect(() => parseAuthLine(JSON.stringify({ auth: { port: 0, token: AUTH.token } }))).toThrow(
      /端口非法/,
    )
  })
  it('负例：token 非 64 位 hex', () => {
    expect(() =>
      parseAuthLine(JSON.stringify({ auth: { port: 51917, token: 'not-hex' } })),
    ).toThrow(/token 非法/)
  })
})

describe('KernelClient.start', () => {
  it('读到 auth 行 → 建 WS 连接并发送 kernel.hello', async () => {
    const { client, child } = makeClient()
    const startP = client.start()
    child.stdout.write(AUTH_LINE + '\n')
    const auth = await startP
    expect(auth).toEqual(AUTH)
    const ws = FakeWS.instances[0]!
    expect(ws.url).toBe(`ws://127.0.0.1:51917/ws?token=${AUTH.token}`)
    ws.emit('open')
    expect(ws.sent[0]).toContain('"method":"kernel.hello"')
    expect(ws.sent[0]).toContain('"client":"octplugin-host"')
    client.stop()
  })

  it('auth 行超时 → reject 且杀掉进程', async () => {
    vi.useFakeTimers()
    const { client, child } = makeClient()
    const killSpy = vi.spyOn(child, 'kill').mockImplementation(() => true)
    const startP = client.start()
    const assertion = expect(startP).rejects.toThrow(/超时/)
    await vi.advanceTimersByTimeAsync(6000)
    await assertion
    expect(killSpy).toHaveBeenCalled()
    client.stop()
  })
})

describe('重连退避（§2.2 宿主恢复行）', () => {
  it('nextBackoff：指数增长 + 上限 30s', () => {
    const a = nextBackoff(0)
    const b = nextBackoff(1)
    expect(a).toBeGreaterThanOrEqual(400)
    expect(a).toBeLessThanOrEqual(600)
    expect(b).toBeGreaterThanOrEqual(800)
    expect(b).toBeLessThanOrEqual(1200)
    expect(nextBackoff(100)).toBeLessThanOrEqual(30_000 * 1.2)
  })

  it('连接断开 → 重连退避依次递增 → 重连成功后重发 kernel.hello', async () => {
    vi.useFakeTimers()
    const { client, child } = makeClient()
    const startP = client.start()
    child.stdout.write(AUTH_LINE + '\n')
    await startP
    const ws1 = FakeWS.instances[0]!
    ws1.emit('open')
    expect(ws1.sent[0]).toContain('kernel.hello')
    ws1.emit('close') // 断线
    await vi.advanceTimersByTimeAsync(600) // 第一次退避（500±20%）
    expect(FakeWS.instances.length).toBe(2)
    const ws2 = FakeWS.instances[1]!
    expect(ws2.url).toContain(`/ws?token=${AUTH.token}`)
    ws2.emit('open')
    expect(ws2.sent[0]).toContain('kernel.hello') // 重连后重发握手
    client.stop()
  })
  it('hello 被拒（内核断连）→ authed 不置位、connected 不 emit（ack 语义）', async () => {
    const { client, child } = makeClient()
    const startP = client.start()
    child.stdout.write(AUTH_LINE + '\n')
    await startP
    const ws = FakeWS.instances[0]!
    const connectedSpy = vi.fn()
    client.on('connected', connectedSpy)
    ws.emit('open') // 发 hello + resync 请求
    expect(ws.sent[0]).toContain('kernel.hello')
    // hello 被内核拒绝：断连（无任何响应/事件）。
    ws.emit('close')
    expect(client.connected).toBe(false)
    expect(connectedSpy).not.toHaveBeenCalled()
    client.stop()
  })

  it('resync 成功后 authed 置位 + connected emit（hello ack 正向）', async () => {
    const { client, child } = makeClient()
    const startP = client.start()
    child.stdout.write(AUTH_LINE + '\n')
    await startP
    const ws = FakeWS.instances[0]!
    const connectedSpy = vi.fn()
    client.on('connected', connectedSpy)
    ws.emit('open')
    expect(client.connected).toBe(false) // hello 单向，无 ack 前不算已连接
    // 回 resync 的两个请求。
    for (const s of ws.sent.filter((x) => x.includes('"id"') && !x.includes('kernel.hello'))) {
      const f = JSON.parse(s)
      ws.emit('message', {
        data: JSON.stringify({ jsonrpc: '2.0', id: f.id, result: f.method === 'plugin.list' ? [] : {} }),
      })
    }
    await new Promise((r) => setTimeout(r, 0)) // resync 的 await Promise.all 微任务
    expect(client.connected).toBe(true)
    expect(connectedSpy).toHaveBeenCalled()
    client.stop()
  })
})

describe('token 不落盘（§2.4/PLAN-M2 B 段）', () => {
  it('kernel.ts 源码不含文件写调用（token 落盘静态保证）', async () => {
    const src = await import('node:fs/promises').then((m) =>
      m.readFile(new URL('./kernel.ts', import.meta.url), 'utf-8'),
    )
    expect(src).not.toMatch(/writeFile|appendFile|createWriteStream/)
  })
})

describe('rpc 封装', () => {
  it('响应按 id 回显 resolve；错误对象透传 reject', async () => {
    const { client, child } = makeClient()
    const startP = client.start()
    child.stdout.write(AUTH_LINE + '\n')
    await startP
    const ws = FakeWS.instances[0]!
    ws.emit('open')
    const pong = client.rpc('kernel.ping')
    const pingFrame = ws.sent.find((s) => s.includes('"method":"kernel.ping"'))!
    const frame = JSON.parse(pingFrame)
    const reply = JSON.stringify({ jsonrpc: '2.0', id: frame.id, result: { pong: true } })
    ws.emit('message', { data: reply })
    await expect(pong).resolves.toEqual({ pong: true })

    const bad = client.rpc('plugin.call')
    const callFrame = ws.sent.find((s) => s.includes('"method":"plugin.call"'))!
    const frame2 = JSON.parse(callFrame)
    ws.emit('message', {
      data: JSON.stringify({
        jsonrpc: '2.0',
        id: frame2.id,
        error: { code: -32_005, message: 'E_PERMISSION_DENIED' },
      }),
    })
    await expect(bad).rejects.toMatchObject({ code: -32_005 })
    client.stop()
  })

  it('事件帧（method=event）→ onEvent 分发', async () => {
    const { client, child } = makeClient()
    const startP = client.start()
    child.stdout.write(AUTH_LINE + '\n')
    await startP
    const ws = FakeWS.instances[0]!
    ws.emit('open')
    const events: unknown[] = []
    client.onEvent((ev) => events.push(ev))
    ws.emit('message', {
      data: JSON.stringify({
        jsonrpc: '2.0',
        method: 'event',
        params: { source: 'plugin', type: 'plugin.state', data: { id: 'oct.demo', state: 'running' } },
      }),
    })
    expect(events).toHaveLength(1)
    client.stop()
  })
})

describe('内核→宿主请求桥（M4 F 段，§13.2 OS 采集由宿主执行）', () => {
  it('请求帧 → 注册处理器执行 → 响应帧原样回显 id', async () => {
    const { client, child } = makeClient()
    const startP = client.start()
    child.stdout.write(AUTH_LINE + '\n')
    await startP
    const ws = FakeWS.instances[0]!
    ws.emit('open')
    const handler = vi.fn(async (params: unknown) => ({ ...(params as object), ok: true }))
    client.onRequest('host.capture_screen', handler)
    ws.emit('message', {
      data: JSON.stringify({ jsonrpc: '2.0', id: 42, method: 'host.capture_screen', params: {} }),
    })
    await vi.waitFor(() => expect(handler).toHaveBeenCalledTimes(1))
    await vi.waitFor(() => {
      const reply = ws.sent.find((s) => s.includes('"id":42'))
      expect(reply).toBeDefined()
      expect(JSON.parse(reply!)).toMatchObject({ id: 42, result: { ok: true } })
    })
    client.stop()
  })

  it('handler 抛错 → 错误帧透传（code/message）', async () => {
    const { client, child } = makeClient()
    const startP = client.start()
    child.stdout.write(AUTH_LINE + '\n')
    await startP
    const ws = FakeWS.instances[0]!
    ws.emit('open')
    client.onRequest('host.capture_screen', async () => {
      throw { code: -32_016, message: '无屏幕源' }
    })
    ws.emit('message', {
      data: JSON.stringify({ jsonrpc: '2.0', id: 7, method: 'host.capture_screen', params: {} }),
    })
    await vi.waitFor(() => {
      const reply = ws.sent.find((s) => s.includes('"id":7'))
      expect(reply).toBeDefined()
      expect(JSON.parse(reply!).error).toMatchObject({ code: -32_016, message: '无屏幕源' })
    })
    client.stop()
  })

  it('未注册 method → -32601 错误帧', async () => {
    const { client, child } = makeClient()
    const startP = client.start()
    child.stdout.write(AUTH_LINE + '\n')
    await startP
    const ws = FakeWS.instances[0]!
    ws.emit('open')
    ws.emit('message', {
      data: JSON.stringify({ jsonrpc: '2.0', id: 9, method: 'host.unknown', params: {} }),
    })
    await vi.waitFor(() => {
      const reply = ws.sent.find((s) => s.includes('"id":9'))
      expect(reply).toBeDefined()
      expect(JSON.parse(reply!).error.code).toBe(-32_601)
    })
    client.stop()
  })

  it('注销处理器 → 后续请求回 -32601', async () => {
    const { client, child } = makeClient()
    const startP = client.start()
    child.stdout.write(AUTH_LINE + '\n')
    await startP
    const ws = FakeWS.instances[0]!
    ws.emit('open')
    const off = client.onRequest('host.capture_screen', async () => ({ ok: true }))
    off()
    ws.emit('message', {
      data: JSON.stringify({ jsonrpc: '2.0', id: 11, method: 'host.capture_screen', params: {} }),
    })
    await vi.waitFor(() => {
      const reply = ws.sent.find((s) => s.includes('"id":11'))
      expect(reply).toBeDefined()
      expect(JSON.parse(reply!).error.code).toBe(-32_601)
    })
    client.stop()
  })
})
