// frame-bridge.test.ts：wire 的 source 校验（confused-deputy 防护）。
// node 环境无 DOM：手写 fake window/iframe/MessageEvent，只测转发判定逻辑。
import { afterEach, describe, expect, it, vi } from 'vitest'
import { makeEventForwarder, wire } from './frame-bridge'

function makeEnv(): {
  win: { addEventListener: (t: string, f: (ev: unknown) => void) => void; octHost: unknown }
  handlers: Array<(ev: unknown) => void>
  hello: ReturnType<typeof vi.fn>
  rpc: ReturnType<typeof vi.fn>
  close: ReturnType<typeof vi.fn>
} {
  const handlers: Array<(ev: unknown) => void> = []
  const hello = vi.fn().mockResolvedValue({ t: 'hello', token: 'tok', scope: [] })
  const rpc = vi.fn().mockResolvedValue({ result: 1 })
  const close = vi.fn().mockResolvedValue(undefined)
  const win = {
    addEventListener: (_t: string, f: (ev: unknown) => void): void => {
      handlers.push(f)
    },
    removeEventListener: (_t: string, f: (ev: unknown) => void): void => {
      const i = handlers.indexOf(f)
      if (i >= 0) handlers.splice(i, 1)
    },
    octHost: { frame: { hello, rpc, close } },
  }
  return { win, handlers, hello, rpc, close }
}

/** 手造 MessageEvent 形状（只含 wire 读取的字段）。 */
function makeEv(
  origin: string,
  source: unknown,
  data: unknown,
): { origin: string; source: unknown; data: unknown } {
  return { origin, source, data }
}

function makeFrame(): { contentWindow: { postMessage: ReturnType<typeof vi.fn> } } {
  return { contentWindow: { postMessage: vi.fn() } }
}

describe('wire：source 精确匹配（A/B 会话隔离）', () => {
  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it('A iframe 发 hello：仅 A 的 handler 用 sessionA 转发，B 不处理', async () => {
    const env = makeEnv()
    vi.stubGlobal('window', env.win)
    const frameA = makeFrame()
    const frameB = makeFrame()
    wire(frameA as unknown as HTMLIFrameElement, 'sess-A', 'http://127.0.0.1:1', false)
    wire(frameB as unknown as HTMLIFrameElement, 'sess-B', 'http://127.0.0.1:1', false)

    // 两个 handler 都会收到 A 发的帧；opaque origin 均为 "null"。
    const ev = makeEv('null', frameA.contentWindow, { t: 'hello' })
    for (const h of env.handlers) h(ev)
    await new Promise((r) => setTimeout(r, 0))

    expect(env.hello).toHaveBeenCalledTimes(1)
    expect(env.hello).toHaveBeenCalledWith('sess-A')
  })

  it('source 匹配时才转发：B 自己的 rpc 帧走 sessionB', async () => {
    const env = makeEnv()
    vi.stubGlobal('window', env.win)
    const frameB = makeFrame()
    wire(frameB as unknown as HTMLIFrameElement, 'sess-B', 'http://127.0.0.1:1', false)

    const ev = makeEv('null', frameB.contentWindow, {
      t: 'rpc',
      id: '1',
      method: 'plugin.list',
      params: {},
    })
    for (const h of env.handlers) h(ev)
    await new Promise((r) => setTimeout(r, 0))

    expect(env.rpc).toHaveBeenCalledTimes(1)
    expect(env.rpc).toHaveBeenCalledWith('sess-B', 'plugin.list', {})
    expect(frameB.contentWindow.postMessage).toHaveBeenCalledWith(
      { t: 'rpc-res', id: '1', result: 1 },
      '*',
    )
  })
})

describe('makeEventForwarder：按插件归属过滤内核事件（M6 A1）', () => {
  afterEach(() => vi.unstubAllGlobals())

  it('仅投递 source===pluginId 的事件，不广播越权', () => {
    const frame = makeFrame()
    vi.stubGlobal('document', {
      querySelector: () => ({ contentWindow: frame.contentWindow }),
    })
    const fwd = makeEventForwarder('sess-A', 'translate_overlay', 'null')
    fwd({ source: 'home', type: 'evil', data: {} })
    fwd({ source: 'kernel', type: 'kernel.notice', data: {} })
    expect(frame.contentWindow.postMessage).not.toHaveBeenCalled()
    fwd({ source: 'translate_overlay', type: 'translate.select.begin', data: { phase: 'selecting' } })
    expect(frame.contentWindow.postMessage).toHaveBeenCalledWith(
      { t: 'evt', name: 'translate.select.begin', data: { phase: 'selecting' } },
      'null',
    )
  })
})
