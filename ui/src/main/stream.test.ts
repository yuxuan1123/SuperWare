// stream.test.ts：M6 B1 宿主数据面流消费端单测（Windows 命名管道真实建连）。
import net from 'node:net'
import { existsSync, mkdtempSync, readFileSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { randomBytes } from 'node:crypto'
import { afterEach, describe, expect, it } from 'vitest'
import {
  attachStreamConsumer,
  consumeWriteStream,
  parsePluginStreamEvent,
  type StreamConsumeResult,
} from './stream'

const servers: net.Server[] = []
afterEach(() => {
  for (const s of servers.splice(0)) s.close()
})

/** 建一个假 B 端管道：连上后按 4B LE 帧写入 payloads，然后优雅结束。 */
function fakePipe(payloads: Buffer[]): Promise<string> {
  const name = `\\\\.\\pipe\\oct-test-${randomBytes(6).toString('hex')}-h`
  const srv = net.createServer((sock) => {
    for (const p of payloads) {
      const head = Buffer.alloc(4)
      head.writeUInt32LE(p.length, 0)
      sock.write(head)
      sock.write(p)
    }
    sock.end()
  })
  servers.push(srv)
  return new Promise((resolve) => srv.listen(name, () => resolve(name)))
}

function frameJob(hostPipe: string, path: string, bytes: number) {
  return { pluginId: 'mdeditor', streamId: 's1', hostPipe, path, bytes }
}

describe('parsePluginStreamEvent：事件归属过滤（不广播越权）', () => {
  const okData = {
    streamId: 's1',
    hostPipe: '\\\\.\\pipe\\oct-s1-h',
    path: 'D:\\tmp\\out.bin',
    bytes: 10,
  }
  it('本插件事件合法解析', () => {
    expect(parsePluginStreamEvent({ source: 'mdeditor', type: 'mdeditor.stream', data: okData })).toEqual({
      pluginId: 'mdeditor',
      ...okData,
    })
  })
  it('其他插件/内核/非 stream 事件一律拒绝', () => {
    expect(parsePluginStreamEvent({ source: 'home', type: 'mdeditor.stream', data: okData })).toBeNull()
    expect(parsePluginStreamEvent({ source: 'mdeditor', type: 'home.stream', data: okData })).toBeNull()
    expect(parsePluginStreamEvent({ source: 'kernel', type: 'kernel.notice', data: okData })).toBeNull()
  })
  it('字段非法拒绝（管道非 oct-*-h / 相对路径 / 字节数非法）', () => {
    expect(
      parsePluginStreamEvent({ source: 'mdeditor', type: 'mdeditor.stream', data: { ...okData, hostPipe: '\\\\.\\pipe\\x' } }),
    ).toBeNull()
    expect(
      parsePluginStreamEvent({ source: 'mdeditor', type: 'mdeditor.stream', data: { ...okData, path: 'rel/a.bin' } }),
    ).toBeNull()
    expect(
      parsePluginStreamEvent({ source: 'mdeditor', type: 'mdeditor.stream', data: { ...okData, bytes: 0 } }),
    ).toBeNull()
  })
})

describe('consumeWriteStream：临时文件 + 字节数校验 + 原子 rename', () => {
  it('大 payload 分帧 → 目标字节一致、临时文件清理', async () => {
    const dir = mkdtempSync(join(tmpdir(), 'oct-stream-'))
    const target = join(dir, 'big.bin')
    const payload = randomBytes(2 * 1024 * 1024 + 123)
    const frames: Buffer[] = []
    for (let off = 0; off < payload.length; off += 512 * 1024) {
      frames.push(payload.subarray(off, Math.min(payload.length, off + 512 * 1024)))
    }
    const pipe = await fakePipe(frames)
    const r = await consumeWriteStream(frameJob(pipe, target, payload.length), { timeoutMs: 5000 })
    expect(r.ok).toBe(true)
    expect(readFileSync(target).equals(payload)).toBe(true)
    expect(existsSync(`${target}.oct-stream-s1.tmp`)).toBe(false)
  })

  it('字节数不符 → 不覆盖已有目标、临时文件清理', async () => {
    const dir = mkdtempSync(join(tmpdir(), 'oct-stream-'))
    const target = join(dir, 'keep.bin')
    writeFileSync(target, 'OLD-CONTENT')
    const pipe = await fakePipe([Buffer.from('short')])
    const r = await consumeWriteStream(frameJob(pipe, target, 100), { timeoutMs: 5000 })
    expect(r.ok).toBe(false)
    expect(r.error).toContain('字节数不符')
    expect(readFileSync(target, 'utf8')).toBe('OLD-CONTENT')
    expect(existsSync(`${target}.oct-stream-s1.tmp`)).toBe(false)
  })

  it('源不可达 → 失败且不触碰目标', async () => {
    const dir = mkdtempSync(join(tmpdir(), 'oct-stream-'))
    const target = join(dir, 'keep2.bin')
    writeFileSync(target, 'KEEP')
    const r = await consumeWriteStream(frameJob('\\\\.\\pipe\\oct-missing-zz-h', target, 10), { timeoutMs: 3000 })
    expect(r.ok).toBe(false)
    expect(readFileSync(target, 'utf8')).toBe('KEEP')
  })

  it('流中途断开（半帧/短流）→ 不覆盖目标', async () => {
    const dir = mkdtempSync(join(tmpdir(), 'oct-stream-'))
    const target = join(dir, 'keep3.bin')
    writeFileSync(target, 'KEEP3')
    const name = `\\\\.\\pipe\\oct-test-${randomBytes(6).toString('hex')}-h`
    const srv = net.createServer((sock) => {
      const head = Buffer.alloc(4)
      head.writeUInt32LE(8, 0)
      sock.write(head)
      sock.write(Buffer.from('abc')) // 半帧
      sock.destroy()
    })
    servers.push(srv)
    await new Promise<void>((resolve) => srv.listen(name, resolve))
    const r = await consumeWriteStream(frameJob(name, target, 8), { timeoutMs: 3000 })
    expect(r.ok).toBe(false)
    expect(readFileSync(target, 'utf8')).toBe('KEEP3')
  })
})

describe('attachStreamConsumer：按事件订阅消费', () => {
  it('订阅回调收到 mdeditor.stream 后完成落盘；越权事件被忽略', async () => {
    const dir = mkdtempSync(join(tmpdir(), 'oct-stream-'))
    const target = join(dir, 'via-event.bin')
    const payload = Buffer.from('hello-stream-consumer')
    const pipe = await fakePipe([payload])
    let handler: ((ev: { source: string; type: string; data: unknown }) => void) | null = null
    const results: StreamConsumeResult[] = []
    const detach = attachStreamConsumer({
      onEvent: (cb) => {
        handler = cb
        return () => {
          handler = null
        }
      },
      onResult: (r) => results.push(r),
      timeoutMs: 5000,
    })
    // 越权事件（source 不匹配）忽略，不产生结果。
    handler!({ source: 'home', type: 'mdeditor.stream', data: { streamId: 'x', hostPipe: pipe, path: target, bytes: 3 } })
    handler!({
      source: 'mdeditor',
      type: 'mdeditor.stream',
      data: { streamId: 's1', hostPipe: pipe, path: target, bytes: payload.length },
    })
    await new Promise<void>((resolve, reject) => {
      const t = setInterval(() => {
        if (results.length > 0) {
          clearInterval(t)
          resolve()
        }
      }, 20)
      setTimeout(() => {
        clearInterval(t)
        reject(new Error('等待消费结果超时'))
      }, 4000)
    })
    expect(results).toHaveLength(1)
    expect(results[0]?.ok).toBe(true)
    expect(readFileSync(target).equals(payload)).toBe(true)
    detach()
  })
})
