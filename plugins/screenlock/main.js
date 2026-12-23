// screenlock：全屏锁屏留言插件（§16.1 app/Node，M5 段 D 迁移）。
//
// 实现范式：插件进程不做任何界面，只落盘语句 + 经 gate.spawn 让内核代生
// lock.ps1（PowerShell + WinForms 全屏窗，覆盖所有显示器、TopMost、无边框）。
//   - 进程经 gate.spawn 代生（声明 spawn_process）：纳入内核 Job 树，
//     octd 死则锁屏窗随之被回收，不留锁死屏幕；
//   - 解锁两条路：窗内输入密码（内置 "3"，不返回给任何 RPC）；或 unlock
//     写停止文件（lock.ps1 每 200ms 轮询）→ 窗正常退出并还原任务栏；
//   - 应急出口：Ctrl+Alt+Shift+Q，或左上角 80x80 连点 5 次（lock.ps1 内）；
//   - 崩溃自愈：锁定期间残留 lock-active.json → 下次启动 -RestoreOnly 还原任务栏；
//   - 定位：防误看非防破解（Ctrl+Alt+Del / Win+L / 断电挡不住，见 lock.ps1 头注）。
//
// 协议细节由官方 SDK 承担（零协议帧）；stdout 为协议流，日志走 console.error。
"use strict";

const fs = require("fs");
const path = require("path");
const oct = require("./oct-sdk");

const DATA = process.env.OCT_PLUGIN_DATA || path.join(__dirname, "data");
const TEXT_PATH = path.join(DATA, "lock-text.txt");
const READY_PATH = path.join(DATA, "lock-ready.txt");
const STATE_PATH = path.join(DATA, "lock-active.json");
const STOP_PATH = path.join(DATA, "lock-stop.txt");
const SCRIPT = path.join(__dirname, "lock.ps1");

// 内置密码（不返回给任何 RPC，只在启动锁屏窗时经命令行交给 lock.ps1）。
const PASSWORD = "3";
const DEFAULT_TEXT = "屏幕已锁定\n\n请在下方输入密码解锁";
const READY_TIMEOUT_MS = 8000;
const SPAWN_RPC_TIMEOUT_MS = 4 * 3600 * 1000; // 常驻窗口：RPC 预算放宽到 4h（内核侧 timeout_ms=0 无超时）
const IS_WIN = process.platform === "win32";

function psExe() {
  const root = process.env.SystemRoot || process.env.windir || "C:\\Windows";
  const p = path.join(root, "System32", "WindowsPowerShell", "v1.0", "powershell.exe");
  return fs.existsSync(p) ? p : "powershell.exe";
}

function readText() {
  try {
    const t = fs.readFileSync(TEXT_PATH, "utf8");
    if (t && t.trim()) return t;
  } catch (e) {
    /* 首次运行没有文件 */
  }
  return DEFAULT_TEXT;
}

function saveText(text) {
  fs.mkdirSync(DATA, { recursive: true });
  const tmp = TEXT_PATH + ".tmp";
  fs.writeFileSync(tmp, String(text), "utf8");
  fs.renameSync(tmp, TEXT_PATH); // 原子替换，避免半截文件被锁屏窗读到
}

function rmQuiet(p) {
  try {
    fs.rmSync(p, { force: true });
  } catch (e) {
    /* 不存在即忽略 */
  }
}

function tail(s, n = 400) {
  const t = String(s || "").trim();
  return t.length <= n ? t : t.slice(-n);
}

// launch：经 gate.spawn 代生锁屏窗（不 await——窗开着期间 promise 挂起）。
function launch(dryRun, previewSeconds) {
  const args = [
    "-NoProfile",
    "-ExecutionPolicy",
    "Bypass",
    "-File",
    SCRIPT,
    "-TextFile",
    TEXT_PATH,
    "-Password",
    PASSWORD,
    "-ReadyFile",
    READY_PATH,
    "-StateFile",
    STATE_PATH,
    "-StopFile",
    STOP_PATH,
  ];
  if (dryRun) args.push("-DryRun");
  if (previewSeconds > 0) args.push("-PreviewSeconds", String(previewSeconds));
  const st = { done: false, result: null, error: null };
  st.promise = oct.channel.gate.spawn(
    { command: psExe(), args, timeout_ms: 0 },
    SPAWN_RPC_TIMEOUT_MS
  );
  st.promise.then(
    (r) => {
      st.done = true;
      st.result = r || {};
    },
    (e) => {
      st.done = true;
      st.error = e;
    }
  );
  return st;
}

function waitDone(st, timeoutMs) {
  if (st.done) return Promise.resolve(true);
  return new Promise((resolve) => {
    const t0 = Date.now();
    const tick = () => {
      if (st.done) return resolve(true);
      if (Date.now() - t0 > timeoutMs) return resolve(false);
      setTimeout(tick, 50);
    };
    tick();
  });
}

// waitReady：等 lock.ps1 在 Add_Shown 里写就绪文件；进程先退或超时即判失败。
function waitReady(st, timeoutMs) {
  return new Promise((resolve) => {
    const t0 = Date.now();
    const tick = () => {
      if (fs.existsSync(READY_PATH)) return resolve({ ok: true });
      if (st.done) return resolve({ ok: false, reason: "exited" });
      if (Date.now() - t0 > timeoutMs) return resolve({ ok: false, reason: "timeout" });
      setTimeout(tick, 80);
    };
    tick();
  });
}

function readReadyInfo() {
  try {
    const raw = fs.readFileSync(READY_PATH, "utf8").trim();
    return { raw, hook: /hook=true/i.test(raw) };
  } catch (e) {
    return { raw: "", hook: false };
  }
}

// restoreStale：上次锁定被强杀残留 lock-active.json → 启动时无条件还原任务栏。
async function restoreStale() {
  if (!IS_WIN || !fs.existsSync(STATE_PATH)) return;
  try {
    const r = await oct.channel.gate.spawn(
      {
        command: psExe(),
        args: [
          "-NoProfile",
          "-ExecutionPolicy",
          "Bypass",
          "-File",
          SCRIPT,
          "-RestoreOnly",
          "-StateFile",
          STATE_PATH,
        ],
        timeout_ms: 30000,
      },
      40000
    );
    if (r && r.exitCode === 0) rmQuiet(STATE_PATH);
  } catch (e) {
    console.error("screenlock restore:", (e && e.message) || e);
  }
}

let active = null; // 当前锁屏窗（st）

oct.register("lock", async (params) => {
  if (!IS_WIN) {
    throw new oct.SDKError(-32016, "screenlock 仅支持 Windows", "E_TOOL_UNAVAILABLE");
  }
  const p = params || {};
  if (typeof p.text === "string" && p.text.trim()) saveText(p.text);
  const text = readText();
  const previewSeconds =
    Number(p.previewSeconds) > 0 ? Math.min(Number(p.previewSeconds), 30) : 0;

  rmQuiet(READY_PATH);
  rmQuiet(STOP_PATH);
  const st = launch(!!p.dryRun, previewSeconds);
  active = st;
  const clear = () => {
    if (active === st) active = null;
  };
  st.promise.then(clear, clear);

  if (p.dryRun) {
    const done = await waitDone(st, 15000);
    if (active === st) active = null;
    if (!done) return { ok: false, text, error: "dry-run 15 秒内未结束" };
    const r = st.result || {};
    if (r.exitCode === 0 && /dry-run-ok/.test(String(r.stdout || ""))) {
      return { ok: true, text, dryRun: true, window: "dry-run" };
    }
    return {
      ok: false,
      text,
      error: `dry-run 失败（exit=${r.exitCode}${st.error ? " " + st.error.message : ""}）`,
      stderr: tail(r.stderr),
    };
  }

  const r = await waitReady(st, READY_TIMEOUT_MS);
  if (r.ok) {
    const info = readReadyInfo();
    return { ok: true, text, window: "shown", previewSeconds, hook: info.hook };
  }
  await waitDone(st, 2000);
  if (active === st) active = null;
  const res = st.result || {};
  return {
    ok: false,
    text,
    error:
      r.reason === "exited"
        ? `锁屏窗进程提前退出（exit=${res.exitCode}）`
        : "锁屏窗 8 秒内未出现",
    log: tail(res.stderr),
  };
});

oct.register("get", () => ({ ok: true, text: readText() }));

oct.register("set", (params) => {
  const text = String((params && params.text) || "");
  if (!text.trim()) {
    throw new oct.SDKError(-32602, "锁屏语句不能为空", "E_INVALID_PARAMS");
  }
  saveText(text);
  return { ok: true, text };
});

oct.register("unlock", async () => {
  if (!active) return { ok: false, error: "当前没有锁屏窗" };
  const st = active;
  fs.mkdirSync(DATA, { recursive: true });
  fs.writeFileSync(STOP_PATH, String(Date.now()), "utf8");
  const done = await waitDone(st, 5000);
  rmQuiet(STOP_PATH);
  if (!done) return { ok: false, error: "锁屏窗 5 秒内未退出" };
  active = null;
  return { ok: true, exited: true };
});

oct.run({ onReady: restoreStale }, () => {});
