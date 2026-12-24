// oct-sdk：SuperWare 官方 Node 插件 SDK（§11.3）。
//
// 约定（§11.1 MUST）：
//  1. 模块加载即接管 stdout（console 七方法全量重写 stderr，§11.3）
//  2. 探活/关闭走读循环快路径，业务 handler 不阻塞读循环
//  3. 写操作加锁串行化（§5.2-9）
//  4. busy 经 busy(maxMs, fn) 封装（§6.5-4 禁止手工配对）
//  5. 测试钩子经 runOpts 注入（生产插件不感知，§14.2 坏帧矩阵）
//
// 用法：
//   const oct = require("./oct-sdk");
//   oct.register("echo", (params, channel) => ({ text: params.text }));
//   oct.run({}, (channel, args) => {});
"use strict";

const readline = require("readline");
const net = require("net");

// §11.1-1：模块加载即接管 stdout——console 七方法全量重写 stderr
// （只改 log 会漏 info/debug，§11.3/§17-3）。
["log", "info", "debug", "warn", "error", "dir", "table", "trace"].forEach(
  (m) => (console[m] = (...args) =>
    process.stderr.write(
      args.map((a) =>
        typeof a === "string" ? a : safeStringify(a)
      ).join(" ") + "\n"
    ))
);

function safeStringify(v) {
  try {
    return JSON.stringify(v);
  } catch {
    return String(v);
  }
}

// ---- 协议发送（写锁串行化）----

const outLock = new (require("events").EventEmitter)();
let outBusy = false;
let outQueue = [];

function send(obj) {
  outQueue.push(JSON.stringify(obj) + "\n");
  flush();
}

function flush() {
  if (outBusy) return;
  const line = outQueue.shift();
  if (line === undefined) return;
  outBusy = true;
  process.stdout.write(line, () => {
    outBusy = false;
    flush();
  });
}

let seq = 0;
function nextId() {
  seq += 1;
  return seq;
}

// ---- 运行时 ----

const handlers = new Map();
const pending = new Map(); // id -> {resolve, reject}

class SDKError extends Error {
  constructor(code, message, diag) {
    super(message);
    this.code = code;
    this.diag = diag || "";
  }
}

function deliver(env) {
  const waiter = pending.get(String(env.id));
  if (!waiter) return;
  pending.delete(String(env.id));
  if (env.error) {
    const diag = (env.error.data && env.error.data.diag) || "";
    waiter.reject(new SDKError(env.error.code, env.error.message, diag));
  } else {
    waiter.resolve(env.result);
  }
}

function request(method, params, timeoutMs) {
  const id = nextId();
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => {
      pending.delete(String(id));
      reject(new Error(`${method} 响应超时`));
    }, timeoutMs || 30000);
    pending.set(String(id), {
      resolve: (v) => {
        clearTimeout(timer);
        resolve(v);
      },
      reject: (e) => {
        clearTimeout(timer);
        reject(e);
      },
    });
    send({ jsonrpc: "2.0", id, method, params });
  });
}

function respond(id, result) {
  send({ jsonrpc: "2.0", id, result });
}

function respondErr(id, code, message, diag) {
  const error = { code, message };
  if (diag) error.data = { diag };
  send({ jsonrpc: "2.0", id, error });
}

// ---- Channel / Gate ----

class GateClient {
  constructor(channel) {
    this._ch = channel;
  }
  readFile(path, timeoutMs) {
    return request("gate.file_read", { path }, timeoutMs).then((r) => (r || {}).content || "");
  }
  writeFile(path, content, timeoutMs) {
    return request("gate.file_write", { path, content }, timeoutMs);
  }
  fileExists(path, timeoutMs) {
    return request("gate.file_exists", { path }, timeoutMs).then((r) => Boolean((r || {}).exists));
  }
  exec(argv, timeoutMs) {
    // 内核契约（§13.2 runProcGate）：{command,args,timeout_ms}，不经 shell；
    // argv[0] 为可执行名（内核按 PATH 查找），其余为参数（M5 段 F 与 Go/Python
    // SDK 对齐修正：旧实现发 {argv} 会被内核判 command 必填）。
    if (!Array.isArray(argv) || argv.length === 0) {
      return Promise.reject(new SDKError(-32602, "argv 不能为空（§13.2 不经 shell）", "E_INVALID_PARAMS"));
    }
    const params = { command: String(argv[0]), args: argv.slice(1).map(String) };
    if (timeoutMs > 0) params.timeout_ms = timeoutMs;
    return request("gate.execute_command", params);
  }
  modelEnsure(params, timeoutMs) {
    return request("gate.model_ensure", params, timeoutMs || 60000);
  }
  netRequest(params, timeoutMs) {
    return request("gate.net_request", params, timeoutMs);
  }
  spawn(params, timeoutMs) {
    return request("gate.spawn", params, timeoutMs);
  }
  modelAcquire(modelId, timeoutMs) {
    return request("gate.model_acquire", { modelId }, timeoutMs || 60000);
  }
  modelRelease(modelId, timeoutMs) {
    return request("gate.model_release", { modelId }, timeoutMs);
  }
  modelList(timeoutMs) {
    return request("gate.model_list", {}, timeoutMs).then(
      (r) => (r || {}).models || []
    );
  }
  /**
   * 截图（gate.capture_screen，§13.2 OS 采集由宿主执行，M4 F 段）。
   * 返回 {format,width,height,size,bytes}；bytes 恒为 PNG Buffer：小帧
   * 经 base64 解码；大帧（>256KB）自动连数据面 A 端逐帧读毕
   * （内核写完关流 → end 事件判结束，§3.5 拓扑）。
   */
  async captureScreen(timeoutMs) {
    const res = (await request("gate.capture_screen", {}, timeoutMs || 30000)) || {};
    if (res.bytes) {
      return {
        format: res.format || "png",
        width: res.width || 0,
        height: res.height || 0,
        size: res.size || 0,
        bytes: Buffer.from(res.bytes, "base64"),
      };
    }
    if (!res.streamId) {
      throw new SDKError(-32603, "capture 响应既无 bytes 也无 streamId（内核响应形态非法）", "E_IO");
    }
    const sock = net.connect(res.pipeName);
    const st = new Stream(res.streamId, res.pipeName, "capture", res.maxFrameBytes, sock);
    const chunks = [];
    try {
      for (;;) {
        try {
          chunks.push(await st.read());
        } catch (e) {
          if (/对端关闭/.test(String(e && e.message))) break; // EOF（内核写完关流）
          throw e;
        }
      }
    } finally {
      st.close();
    }
    const data = Buffer.concat(chunks);
    const size = res.size || 0;
    if (size && data.length !== size) {
      throw new SDKError(
        -32603,
        `截图字节校验失败（size=${size} 实读=${data.length}）`,
        "E_IO"
      );
    }
    return {
      format: res.format || "png",
      width: res.width || 0,
      height: res.height || 0,
      size: size || data.length,
      bytes: data,
    };
  }
}

class Channel {
  constructor() {
    this.gate = new GateClient(this);
  }
  call(target, params, timeoutMs) {
    return request("registry.call", { name: target, params }, timeoutMs);
  }
  emit(event, data, timeoutMs) {
    return request("event.emit", { type: event, data: data || {} }, timeoutMs);
  }
  busy(maxMs, timeoutMs) {
    return request("sdk.busy", { maxBusyMs: maxMs }, timeoutMs);
  }
  homeDir() {
    return process.env.OCT_PLUGIN_HOME || ".";
  }
  dataDir() {
    return process.env.OCT_PLUGIN_DATA || ".";
  }
  cacheDir() {
    return process.env.OCT_PLUGIN_CACHE ||
      require("path").join(this.dataDir(), "cache");
  }
}

const channel = new Channel();

// ---- 数据面流（§3.5 ADR-5；E 段最小面）----

// Stream：announce 到达后由 SDK 自动建连（net.connect 原生支持
// \\\\.\\pipe\\ 命名管道），回调 onStream。帧 = 4B LE 长度 + payload。
class Stream {
  constructor(streamId, pipeName, kind, maxFrameBytes, sock) {
    this.id = streamId;
    this.pipeName = pipeName;
    this.kind = kind;
    this.maxFrameBytes = maxFrameBytes > 0 ? maxFrameBytes : 1 << 20;
    this._sock = sock;
    this._closed = false;
  }

  write(payload) {
    // 本地超限预检（§3.5 上限执行）。
    if (this._closed) throw new Error(`oct-sdk: 流 ${this.id} 已关闭`);
    const buf = Buffer.isBuffer(payload) ? payload : Buffer.from(payload);
    if (buf.length > this.maxFrameBytes) {
      throw new Error(
        `oct-sdk: 帧 ${buf.length} 超 maxFrameBytes ${this.maxFrameBytes}（§3.5）`
      );
    }
    const head = Buffer.alloc(4);
    head.writeUInt32LE(buf.length, 0);
    this._sock.write(Buffer.concat([head, buf]));
    return buf.length;
  }

  // read(n)：读一帧（Promise；插件侧读宿主写来的帧）。
  read() {
    return new Promise((resolve, reject) => {
      if (this._closed) return reject(new Error("oct-sdk: 流已关闭"));
      let head = Buffer.alloc(0);
      const onData = (chunk) => {
        head = Buffer.concat([head, chunk]);
        if (head.length < 4) return;
        const n = head.readUInt32LE(0);
        if (n > this.maxFrameBytes) {
          this._sock.removeListener("data", onData);
          return reject(
            new Error(`oct-sdk: 帧 ${n} 超 maxFrameBytes ${this.maxFrameBytes}`)
          );
        }
        if (head.length < 4 + n) return;
        this._sock.removeListener("data", onData);
        const payload = head.subarray(4, 4 + n);
        if (head.length > 4 + n) {
          this._sock.unshift(head.subarray(4 + n)); // 剩余字节塞回（多帧连读）
        }
        resolve(payload);
      };
      this._sock.on("data", onData);
      this._sock.once("error", reject);
      this._sock.once("end", () =>
        reject(new Error("oct-sdk: 数据面流对端关闭"))
      );
    });
  }

  close() {
    if (this._closed) return;
    this._closed = true;
    this._sock.destroy();
  }
}

// ---- 公开 API ----

function register(method, fn) {
  handlers.set(method, fn);
  return fn;
}

// runOpts：测试钩子（§14.2）。生产插件不传。
function run(runOpts, main) {
  const opts = runOpts || {};
  // 坏帧注入必须在握手之前。
  if (opts.contaminate) {
    process.stdout.write(opts.contaminate + "\n");
  }
  if (opts.oversize) {
    process.stdout.write("x".repeat(9 * 1024 * 1024) + "\n");
  }
  if (!opts.silent) {
    const token = opts.wrongToken
      ? "0".repeat(48)
      : process.env.OCT_CHANNEL_TOKEN || "";
    send({
      jsonrpc: "2.0",
      method: "$/handshake",
      params: { protocolVersion: 2, token, capabilities: ["dataChannel", "busyV2"] },
    });
  }
  if (opts.crashAfterHandshake) {
    process.exit(1);
  }
  if (opts.onReady) {
    Promise.resolve(opts.onReady(channel)).catch((e) =>
      console.error("onReady:", e && e.message)
    );
  }
  if (main) {
    Promise.resolve(main(channel, process.argv.slice(2))).catch((e) =>
      console.error("main:", e && e.message)
    );
  }
  const rl = readline.createInterface({ input: process.stdin });
  rl.on("line", (line) => {
    let env;
    try {
      env = JSON.parse(line);
    } catch {
      return;
    }
    if (!env.method) {
      deliver(env);
      return;
    }
    switch (env.method) {
      case "ping":
        // 快路径：直接应答，不被业务 handler 阻塞（§11.1-2）。
        if (!opts.disablePing) respond(env.id, { pong: true });
        break;
      case "shutdown":
        respond(env.id, {});
        process.exit(0);
        break;
      case "$/stream.announce": {
        // 数据面开流通知（§3.5）：net.connect 原生支持 Windows 命名
        // 管道路径（\\\\.\\pipe\\xxx），自动建连 → 应答 → onStream。
        const p = env.params || {};
        const sock = net.connect(p.pipeName);
        sock.on("connect", () => {
          respond(env.id, { ok: true });
          if (opts.onStream) {
            const st = new Stream(
              p.streamId, p.pipeName, p.kind, p.maxFrameBytes, sock
            );
            Promise.resolve(opts.onStream(st)).catch((e) =>
              console.error("onStream:", e && e.message)
            );
          }
        });
        sock.on("error", (e) => {
          respondErr(env.id, -32603, "数据面连接失败: " + e.message);
        });
        break;
      }
      default: {
        const fn = handlers.get(env.method);
        if (!fn) {
          respondErr(env.id, -32601, "method not found: " + env.method);
          break;
        }
        // 业务 handler 异步执行（§11.1-3：长任务不阻塞读循环）；
        // then 包装同步 throw（handler 非 async 时抛 SDKError 不再崩溃进程）。
        Promise.resolve()
          .then(() => fn(env.params || {}, channel))
          .then((result) => respond(env.id, result))
          .catch((e) => {
            if (e instanceof SDKError) {
              respondErr(env.id, e.code, e.message, e.diag);
            } else {
              respondErr(env.id, -32603, String(e && e.message));
            }
          });
      }
    }
  });
}

// busy(maxMs, fn)：执行 fn 前声明忙碌，结束后清零（§6.5-4 自动配对）。
async function busy(maxMs, fn) {
  await channel.busy(maxMs);
  try {
    return await fn();
  } finally {
    await channel.busy(0);
  }
}

module.exports = {
  run,
  register,
  busy,
  channel,
  Channel,
  GateClient,
  SDKError,
  Stream,
  homeDir: () => process.env.OCT_PLUGIN_HOME || ".",
  dataDir: () => process.env.OCT_PLUGIN_DATA || ".",
  cacheDir: () => channel.cacheDir(),
};
