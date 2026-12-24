// napi_rs_tool：napi 原生模块桥（§16.2 tool/Node，M5 段 F 迁移）。
//
// 能力面：load / call / subscribe / unload / list。
//
// 权限面（与 manifest 一一对应，TestPluginPermsHonest 校验）：
//   - file_read        → gate.file_exists / gate.file_read：加载前确认 .node
//                        文件存在并读取文件头（PE MZ / ELF）做格式预检；
//   - execute_command  → gate.execute_command：用目标 Node 运行时做 ABI 探测
//                        （node -p process.versions.modules），确认与插件进程
//                        一致后才 dlopen。
//
// 高危说明（§13.2）：任意 .node 加载 = 进程内任意原生代码执行，等价于
// execute_command 高危位；所有 gate 调用由内核 Check 并记审计（perms.audit
// 可查 check_denied / check_ok）。本插件不新增私有通道：只经官方 SDK 的
// gate.*，无自建 socket / 子进程 / 文件写入。
//
// 边界：仅接受绝对路径且扩展名为 .node 的模块；拒绝重复 id；订阅只记录并在
// 模块导出 on(event, cb) 时转发事件（napi.event），模块抛错归一为 -32004，
// 不崩溃插件进程。
"use strict";

const path = require("path");
const oct = require("./oct-sdk");

const gate = oct.channel.gate;

let seq = 0;
const modules = new Map(); // id -> entry

function paramsErr(message) {
  return new oct.SDKError(-32602, message, "E_INVALID_PARAMS");
}

function stateErr(message) {
  return new oct.SDKError(-32004, message, "E_PLUGIN_STATE");
}

function newId(prefix) {
  seq += 1;
  return prefix + "-" + seq.toString(36);
}

function isNativeMagic(text) {
  const s = String(text || "");
  // Windows PE（MZ）或 Linux ELF（\x7fELF）；macOS Mach-O 不在目标平台支持面。
  return s.startsWith("MZ") || s.startsWith("\x7fELF");
}

async function probeAbi() {
  let res;
  try {
    res = await gate.exec(
      [process.execPath, "-p", "process.versions.modules"],
      5000
    );
  } catch (e) {
    // 内核权限拒绝/密钥库等 SDKError 原样透传（-32005 等，不得包装成 -32004）。
    if (e instanceof oct.SDKError) {
      throw e;
    }
    throw stateErr("ABI 探测执行失败（gate.execute_command）: " + String((e && e.message) || e));
  }
  const r = res || {};
  if (Number(r.exitCode) !== 0) {
    throw stateErr(
      "ABI 探测进程非零退出（exitCode=" + String(r.exitCode) + "）: " +
        String(r.stderr || "").slice(0, 200)
    );
  }
  const abi = String(r.stdout || "").trim();
  if (!abi || abi !== String(process.versions.modules)) {
    throw stateErr(
      "运行时 ABI 不一致：探测=" + abi + " 当前=" + process.versions.modules
    );
  }
  return abi;
}

function exportNames(mod) {
  try {
    return Object.keys(mod || {}).filter((k) => typeof mod[k] === "function");
  } catch {
    return [];
  }
}

oct.register("load", async (params) => {
  const p = params || {};
  const modPath = String(p.path || "").trim();
  if (!modPath) {
    throw paramsErr("path 必填");
  }
  if (!path.isAbsolute(modPath)) {
    throw paramsErr("path 须为绝对路径");
  }
  if (path.extname(modPath).toLowerCase() !== ".node") {
    throw paramsErr("只允许加载 .node 原生模块");
  }
  const id = p.id === undefined || p.id === "" ? newId("mod") : String(p.id);
  if (!/^[A-Za-z0-9_.-]{1,64}$/.test(id)) {
    throw paramsErr("id 非法（仅允许字母数字 _ . -，1-64 字符）");
  }
  if (modules.has(id)) {
    throw paramsErr("模块 id 已存在: " + id);
  }

  // ① file_read：存在性 + 文件头预检（权限不足由内核回 -32005，原样透传）。
  const exists = await gate.fileExists(modPath);
  if (!exists) {
    throw stateErr("模块文件不存在: " + modPath);
  }
  const head = await gate.readFile(modPath);
  if (!isNativeMagic(head)) {
    throw stateErr("不是合法的原生模块（文件头非 PE/ELF）: " + modPath);
  }

  // ② execute_command：运行时 ABI 探测（高危位，内核审计）。
  const abi = await probeAbi();

  // ③ dlopen（require 原生模块）。
  let mod;
  try {
    const resolved = require.resolve(modPath);
    delete require.cache[resolved];
    mod = require(modPath);
  } catch (e) {
    throw stateErr("加载原生模块失败: " + String((e && e.message) || e));
  }

  const entry = {
    id,
    path: modPath,
    name: mod && typeof mod.name === "string" ? mod.name : path.basename(modPath),
    mod,
    exports: exportNames(mod),
    abi,
    loadedAt: Date.now(),
    subs: new Map(),
  };
  modules.set(id, entry);
  return {
    ok: true,
    id,
    path: entry.path,
    name: entry.name,
    exports: entry.exports,
    abi,
    loadedAt: entry.loadedAt,
  };
});

oct.register("call", async (params) => {
  const p = params || {};
  const id = String(p.id || "");
  const entry = modules.get(id);
  if (!entry) {
    throw stateErr("模块未加载: " + id);
  }
  const method = String(p.method || "");
  if (!method) {
    throw paramsErr("method 必填");
  }
  if (typeof entry.mod[method] !== "function") {
    throw paramsErr("模块未导出函数: " + method);
  }
  let args = [];
  if (p.args !== undefined) {
    if (!Array.isArray(p.args)) {
      throw paramsErr("args 须为数组");
    }
    args = p.args;
  }
  let result;
  try {
    result = await entry.mod[method](...args);
  } catch (e) {
    throw stateErr("调用失败（" + method + "）: " + String((e && e.message) || e));
  }
  return { ok: true, id, method, result: result === undefined ? null : result };
});

oct.register("subscribe", (params) => {
  const p = params || {};
  const id = String(p.id || "");
  const entry = modules.get(id);
  if (!entry) {
    throw stateErr("模块未加载: " + id);
  }
  const event = p.event === undefined || p.event === "" ? "event" : String(p.event);
  if (!/^[A-Za-z0-9_.:-]{1,64}$/.test(event)) {
    throw paramsErr("event 非法");
  }
  const subId = newId("sub");
  let active = false;
  if (typeof entry.mod.on === "function") {
    try {
      entry.mod.on(event, (payload) => {
        oct.channel
          .emit("napi.event", { moduleId: id, subId, event, payload })
          .catch(() => {});
      });
      active = true;
    } catch (e) {
      throw stateErr("订阅模块事件失败: " + String((e && e.message) || e));
    }
  }
  entry.subs.set(subId, { subId, event, active });
  return { ok: true, subId, moduleId: id, event, active };
});

oct.register("unload", (params) => {
  const p = params || {};
  const id = String(p.id || "");
  const entry = modules.get(id);
  if (!entry) {
    throw stateErr("模块未加载: " + id);
  }
  try {
    const resolved = require.resolve(entry.path);
    delete require.cache[resolved];
  } catch {
    /* 缓存已清理或路径不可解析：忽略 */
  }
  entry.subs.clear();
  modules.delete(id);
  return { ok: true, id, unloaded: true };
});

oct.register("list", () => {
  const list = [];
  for (const entry of modules.values()) {
    list.push({
      id: entry.id,
      path: entry.path,
      name: entry.name,
      exports: entry.exports.slice(),
      abi: entry.abi,
      loadedAt: entry.loadedAt,
      subscriptions: entry.subs.size,
    });
  }
  return { ok: true, count: list.length, modules: list };
});

oct.run({}, () => {});
