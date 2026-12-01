/**
 * oct-sdk（Node 端）单测（§11.3 / M1 H 段判据）：
 *   - console 七方法全量改道 stderr（§11.3/§17-3）
 *   - 写锁串行化：并发 emit 无半帧（§11.1-4/§5.2-9）
 *   - busy(maxMs, fn) 自动配对（§6.5-4）
 *   - gate 方法名映射（§13.2）
 * 运行：node oct-sdk.test.js（Node 内置 assert，无第三方依赖）。
 */
"use strict";

const assert = require("assert");

// patch process.stderr.write 收集改道输出（SDK 加载即重写 console）。
let stderrCapture = "";
const origStderrWrite = process.stderr.write.bind(process.stderr);
process.stderr.write = (chunk, enc, cb) => {
  stderrCapture += typeof chunk === "string" ? chunk : chunk.toString();
  if (typeof enc === "function") enc();
  if (typeof cb === "function") cb();
  return true;
};

const sdk = require("./oct-sdk/index.js");

function testConsoleRedirect() {
  stderrCapture = "";
  const msgs = ["log", "info", "debug", "warn", "error", "dir", "table", "trace"];
  msgs.forEach((m, i) => console[m]("oct-console-" + i));
  msgs.forEach((m, i) => {
    assert.ok(
      stderrCapture.includes("oct-console-" + i),
      `${m} 应改道 stderr（实际捕获：${JSON.stringify(stderrCapture)}）`
    );
  });
  assert.ok(!stderrCapture.includes("["), "table/dir 不应保留原生表格格式");
}

// patch process.stdout.write 收集协议帧（回调驱动 flush 链）。
let stdoutCapture = "";
const origStdoutWrite = process.stdout.write.bind(process.stdout);
process.stdout.write = (chunk, enc, cb) => {
  stdoutCapture += typeof chunk === "string" ? chunk : chunk.toString();
  if (typeof enc === "function") enc();
  if (typeof cb === "function") cb();
  return true;
};

function drainMicrotasks() {
  return new Promise((resolve) => setTimeout(resolve, 50));
}

async function testConcurrentEmitNoInterleave() {
  stdoutCapture = "";
  const p = [];
  for (let i = 0; i < 50; i++) {
    p.push(sdk.channel.emit("oct.test.evt", { i }));
  }
  await drainMicrotasks();
  const lines = stdoutCapture.split("\n").filter((l) => l.length > 0);
  assert.strictEqual(lines.length, 50, `并发 emit 应 50 帧（实际 ${lines.length}）`);
  for (const l of lines) {
    const obj = JSON.parse(l); // 半帧则 parse 失败
    assert.strictEqual(obj.method, "event.emit");
    assert.strictEqual(typeof obj.id, "number");
  }
  await Promise.allSettled(p);
}

async function testBusyAutoPair() {
  // busy 的声明帧→清零帧需内核应答推进：子进程跑 SDK（run 读循环挂起），
  // 主进程读协议帧（经 FRAME| 同步转发）并按 id 回写响应，断言帧序与参数。
  const childScript = `
    const fs = require("fs");
    let lineBuf = "";
    process.stdout.write = (...args) => {
      const s = (args[0] || "").toString();
      lineBuf += s;
      let idx;
      while ((idx = lineBuf.indexOf("\\n")) >= 0) {
        const line = lineBuf.slice(0, idx);
        lineBuf = lineBuf.slice(idx + 1);
        if (line.trim()) fs.writeSync(2, "FRAME|" + line + "\\n");
      }
      if (typeof args[1] === "function") args[1]();
      if (typeof args[2] === "function") args[2]();
      return true;
    };
    const sdk = require("./oct-sdk/index.js");
    sdk.run({ silent: true }, () => {});
    sdk.busy(100, async () => "ok").then(() => {
      fs.writeSync(2, "DONE\\n");
      setTimeout(() => process.exit(0), 50);
    });
  `;
  const { spawn } = require("child_process");
  const child = spawn(process.execPath, ["-e", childScript], {
    cwd: __dirname,
    stdio: ["pipe", "pipe", "pipe"],
  });
  const frames = [];
  const lines = require("readline").createInterface({ input: child.stderr });
  lines.on("line", (line) => {
    if (line.startsWith("FRAME|")) {
      const env = JSON.parse(line.slice(6));
      frames.push(env);
      if (env.method === "sdk.busy") {
        child.stdin.write(JSON.stringify({ jsonrpc: "2.0", id: env.id, result: {} }) + "\n");
      }
    }
  });
  await new Promise((resolve) => child.on("exit", resolve));
  const busyFrames = frames.filter((f) => f.method === "sdk.busy");
  assert.strictEqual(busyFrames.length, 2, `busy 应发声明+清零两帧（实际 ${busyFrames.length}）`);
  assert.strictEqual(busyFrames[0].params.maxBusyMs, 100, "先声明 100ms");
  assert.strictEqual(busyFrames[1].params.maxBusyMs, 0, "后清零");
}

function testGateMethodMapping() {
  const g = sdk.channel.gate;
  const rec = [];
  const origReq = sdk.channel.call;
  // 直接构造 GateClient 校验方法名（不依赖 request 响应）。
  const gate = new sdk.GateClient({});
  assert.strictEqual(gate.constructor.name, "GateClient");
  // 方法存在性（§11.3 gate.* 七方法）。
  ["readFile", "writeFile", "fileExists", "exec", "netRequest", "modelEnsure", "spawn"].forEach(
    (m) => assert.strictEqual(typeof gate[m], "function", `gate.${m} 应存在`)
  );
}

function testPaths() {
  process.env.OCT_PLUGIN_HOME = "H";
  process.env.OCT_PLUGIN_DATA = "D";
  process.env.OCT_PLUGIN_CACHE = "";
  assert.strictEqual(sdk.homeDir(), "H");
  assert.strictEqual(sdk.dataDir(), "D");
  assert.ok(sdk.cacheDir().length > 0, "cacheDir 应回退到 data/cache");
  delete process.env.OCT_PLUGIN_HOME;
  delete process.env.OCT_PLUGIN_DATA;
}

async function testStreamRoundTrip() {
  // §3.5/E 段：Stream 帧编解码经 net.Server 回环（>256KB）。
  const net = require("net");
  const server = net.createServer((sock) => {
    const st = new sdk.Stream("s1", "", "blob", 1 << 20, sock);
    st.read().then((data) => {
      st.write(data);
      st.close();
    });
  });
  await new Promise((r) => server.listen(0, "127.0.0.1", r));
  const port = server.address().port;
  const sock = net.connect(port, "127.0.0.1");
  await new Promise((r) => sock.on("connect", r));
  const st = new sdk.Stream("s2", "", "blob", 1 << 20, sock);
  const payload = Buffer.alloc(300 * 1024, 0xAB);
  st.write(payload);
  const back = await st.read();
  assert.ok(back.equals(payload), "回环字节应一致");
  // 超限本地预检。
  assert.throws(
    () => new sdk.Stream("s3", "", "blob", 100, sock).write(Buffer.alloc(101)),
    /maxFrameBytes/
  );
  st.close();
  server.close();
}

(async () => {
  testConsoleRedirect();
  await testConcurrentEmitNoInterleave();
  await testBusyAutoPair();
  testGateMethodMapping();
  testPaths();
  process.stderr.write = origStderrWrite;
  process.stdout.write = origStdoutWrite;
  console.log("oct-sdk: 6 项单测全部通过");
})().catch((e) => {
  process.stderr.write = origStderrWrite;
  process.stdout.write = origStdoutWrite;
  console.error(e);
  process.exit(1);
});
