// stream.ts：宿主数据面流消费端（M6 B1 / PROBLEMS 229）。
//
// 插件写方向（插件 OpenStream → Emit "<pluginId>.stream" {streamId,hostPipe,
// path,bytes}）→ 宿主订阅内核事件 → 按 pluginId 归属过滤（仅 source===pluginId
// 且 type===`${pluginId}.stream`，不广播越权）→ 连 hostPipe（B 端）→ 按 4B LE
// 帧长头读帧 → 流式写同目录临时文件 → 结束时校验字节数：一致则原子 rename
// 覆盖目标；中断/字节数不符/超时删除临时文件，目标文件保持原样。
//
// 帧格式与内核 datach 一致：4B LE uint32 长度 + 原始字节（PROBLEMS 登记）。
import net from 'node:net'
import { closeSync, mkdirSync, openSync, renameSync, rmSync, writeSync } from 'node:fs'
import { dirname, isAbsolute } from 'node:path'

export interface PluginStreamJob {
  pluginId: string
  streamId: string
  hostPipe: string
  path: string
  bytes: number
}

export interface StreamConsumeResult {
  ok: boolean
  pluginId: string
  streamId: string
  path: string
  bytes: number
  error?: string
}

export interface StreamConsumerDeps {
  /** 内核事件订阅（KernelClient.onEvent 兼容）。 */
  onEvent: (cb: (ev: { source: string; type: string; data: unknown }) => void) => () => void
  /** 消费结果回调（默认仅失败时 console.warn）。 */
  onResult?: (r: StreamConsumeResult) => void
  /** 单流总超时（默认 120s）。 */
  timeoutMs?: number
  /** 单帧长度硬上限（防异常声明；默认 16MB）。 */
  maxFrameBytes?: number
}

const PLUGIN_ID_RE = /^[a-z0-9][a-z0-9._-]*$/
const STREAM_ID_RE = /^[A-Za-z0-9_-]+$/
const HOST_PIPE_PREFIX = '\\\\.\\pipe\\oct-'
const MAX_DECLARED_BYTES = 1 << 30 // 1GB

/**
 * parsePluginStreamEvent：严格解析 "<pluginId>.stream" 事件。
 * 归属规则：事件 source 必须等于 type 中声明的 pluginId（防跨插件伪造/
 * 广播越权）；字段非法一律丢弃（返回 null）。
 */
export function parsePluginStreamEvent(ev: {
  source?: unknown
  type?: unknown
  data?: unknown
}): PluginStreamJob | null {
  const source = typeof ev?.source === 'string' ? ev.source : ''
  const type = typeof ev?.type === 'string' ? ev.type : ''
  if (!PLUGIN_ID_RE.test(source)) return null
  if (type !== `${source}.stream`) return null
  const d = ev.data as Record<string, unknown> | null
  if (!d || typeof d !== 'object') return null
  const streamId = typeof d.streamId === 'string' ? d.streamId : ''
  const hostPipe = typeof d.hostPipe === 'string' ? d.hostPipe : ''
  const path = typeof d.path === 'string' ? d.path : ''
  const bytes = typeof d.bytes === 'number' ? d.bytes : NaN
  if (!STREAM_ID_RE.test(streamId)) return null
  if (!hostPipe.startsWith(HOST_PIPE_PREFIX) || !hostPipe.endsWith('-h')) return null
  if (!path || path.includes('\0') || !isAbsolute(path)) return null
  if (!Number.isInteger(bytes) || bytes <= 0 || bytes > MAX_DECLARED_BYTES) return null
  return { pluginId: source, streamId, hostPipe, path, bytes }
}

/**
 * consumeWriteStream：连接 hostPipe（B 端）读帧落临时文件，字节数校验后
 * 原子 rename。任何失败都不触碰目标文件（目标保持原样），并清理临时文件。
 */
export function consumeWriteStream(
  job: PluginStreamJob,
  opts: { timeoutMs?: number; maxFrameBytes?: number } = {},
): Promise<StreamConsumeResult> {
  const timeoutMs = opts.timeoutMs ?? 120_000
  const maxFrame = opts.maxFrameBytes ?? 16 * 1024 * 1024
  const tmp = `${job.path}.oct-stream-${job.streamId}.tmp`
  const fail = (error: string): StreamConsumeResult => {
    try {
      rmSync(tmp, { force: true })
    } catch {
      /* 清理失败不掩盖主错误 */
    }
    return { ok: false, pluginId: job.pluginId, streamId: job.streamId, path: job.path, bytes: job.bytes, error }
  }
  return new Promise<StreamConsumeResult>((resolve) => {
    let settled = false
    let fd = -1
    let total = 0
    let buf: Buffer<ArrayBufferLike> = Buffer.alloc(0)
    let sock: net.Socket | null = null
    const finish = (r: StreamConsumeResult): void => {
      if (settled) return
      settled = true
      clearTimeout(timer)
      if (fd >= 0) {
        try {
          closeSync(fd)
        } catch {
          /* ignore */
        }
        fd = -1
      }
      try {
        sock?.destroy()
      } catch {
        /* ignore */
      }
      resolve(r)
    }
    const timer = setTimeout(() => finish(fail(`数据面流消费超时（${timeoutMs}ms）`)), timeoutMs)
    try {
      mkdirSync(dirname(job.path), { recursive: true })
      fd = openSync(tmp, 'w')
    } catch (err) {
      finish(fail(`创建临时文件失败: ${(err as Error).message}`))
      return
    }
    sock = net.createConnection(job.hostPipe)
    sock.on('connect', () => {
      /* 连接建立后等帧 */
    })
    sock.on('data', (chunk: Buffer) => {
      try {
        buf = buf.length === 0 ? chunk : Buffer.concat([buf, chunk])
        for (;;) {
          if (buf.length < 4) break
          const n = buf.readUInt32LE(0)
          if (n > maxFrame) {
            finish(fail(`帧长 ${n} 超上限 ${maxFrame}`))
            return
          }
          if (buf.length < 4 + n) break
          if (n > 0) {
            if (total + n > job.bytes) {
              finish(fail(`字节数超出声明（${total + n} > ${job.bytes}）`))
              return
            }
            writeSync(fd, buf.subarray(4, 4 + n))
            total += n
          }
          buf = buf.subarray(4 + n)
        }
      } catch (err) {
        finish(fail(`读帧/落盘失败: ${(err as Error).message}`))
      }
    })
    sock.on('end', () => {
      // 半帧/尾部残留 → 视为异常终止，不覆盖目标。
      if (buf.length > 0) {
        finish(fail(`流尾残留 ${buf.length} 字节不完整帧`))
        return
      }
      if (total !== job.bytes) {
        finish(fail(`字节数不符（声明 ${job.bytes}，实际 ${total}）`))
        return
      }
      try {
        closeSync(fd)
        fd = -1
        renameSync(tmp, job.path)
      } catch (err) {
        finish(fail(`原子替换失败: ${(err as Error).message}`))
        return
      }
      finish({ ok: true, pluginId: job.pluginId, streamId: job.streamId, path: job.path, bytes: total })
    })
    sock.on('error', (err) => {
      finish(fail(`连接/读流失败: ${err.message}`))
    })
    sock.on('close', () => {
      // 未收到 end 即关闭（连接被重置等）按失败处理。
      if (!settled) finish(fail(`流在字节数校验前关闭（已收 ${total}/${job.bytes}）`))
    })
  })
}

/**
 * attachStreamConsumer：订阅内核事件并消费插件写方向数据面流。
 * 返回退订函数。
 */
export function attachStreamConsumer(deps: StreamConsumerDeps): () => void {
  const onResult =
    deps.onResult ??
    ((r: StreamConsumeResult) => {
      if (!r.ok) console.warn(`数据面流消费失败（${r.pluginId}/${r.streamId}）: ${r.error}`)
    })
  return deps.onEvent((ev) => {
    const job = parsePluginStreamEvent(ev)
    if (!job) return
    void consumeWriteStream(job, { timeoutMs: deps.timeoutMs, maxFrameBytes: deps.maxFrameBytes }).then(onResult)
  })
}
