/**
 * oct-frame 桥 SDK 单测（§11.5 / M1 H 段判据：白名单过滤 + 审计回调）。
 * 运行：node oct-frame.test.js（Node 内置 assert，无第三方依赖）。
 */
"use strict";

const assert = require("assert");
const octFrame = require("./oct-frame.js");

/** MockHost：模拟宿主 postMessage / 事件订阅（§12.3 宿主 M2，此处仅协议面）。 */
class MockHost {
  constructor() {
    this.sent = [];
    this.listeners = {};
  }
  postMessage(msg, origin) {
    this.sent.push({ msg, origin });
  }
  addEventListener(name, fn) {
    (this.listeners[name] = this.listeners[name] || []).push(fn);
  }
  removeEventListener(name, fn) {
    const l = this.listeners[name] || [];
    const i = l.indexOf(fn);
    if (i >= 0) l.splice(i, 1);
  }
  emit(name, payload) {
    (this.listeners[name] || []).forEach((fn) => fn({ data: payload }));
  }
  getRpc() {
    return this.sent.find((s) => s.msg.t === "rpc");
  }
  reply(msg, data) {
    this.emit("message", { t: "rpc-res", id: msg.id, result: data });
  }
}

async function testConnectHello() {
  const host = new MockHost();
  const p = octFrame.connect({ host, origin: "http://host.local" });
  assert.strictEqual(host.sent.length, 1, "connect 应先发 hello 帧");
  assert.strictEqual(host.sent[0].msg.t, "hello");
  assert.strictEqual(host.sent[0].origin, "http://host.local");
  host.emit("message", { t: "hello", token: "sub-tok-1", scope: { pluginId: "oct.md-editor" } });
  const client = await p;
  assert.strictEqual(client.token, "sub-tok-1", "应取到会话子 token");
  assert.strictEqual(client.scope.pluginId, "oct.md-editor");
  client.close();
}

async function testHelloTimeout() {
  const host = new MockHost();
  await assert.rejects(
    () => octFrame.connect({ host, helloTimeoutMs: 50 }),
    /超时/,
    "宿主不回 hello 应在超时后 reject"
  );
}

async function testRpcRoundtrip() {
  const host = new MockHost();
  const p = octFrame.connect({ host });
  host.emit("message", { t: "hello", token: "t" });
  const client = await p;
  const rp = client.rpc("plugin.call", { pluginId: "oct.md-editor", method: "open" });
  const rpc = host.getRpc();
  assert.ok(rpc, "应发出 rpc 帧");
  assert.strictEqual(rpc.msg.method, "plugin.call");
  assert.deepStrictEqual(rpc.msg.params, { pluginId: "oct.md-editor", method: "open" });
  host.reply(rpc.msg, { ok: true });
  const res = await rp;
  assert.deepStrictEqual(res, { ok: true });
  client.close();
}

async function testWhitelistFilter() {
  const host = new MockHost();
  const p = octFrame.connect({ host });
  host.emit("message", { t: "hello", token: "t" });
  const client = await p;
  client.setWhitelist(["plugin.call", "event.*"]);
  const denied = [];
  const rp = client.rpc("plugin.call", {});
  const rpc = host.getRpc();
  host.reply(rpc.msg, { ok: true });
  await rp.catch((e) => denied.push(e.message));
  assert.strictEqual(denied.length, 0, "白名单内方法应放行");
  await assert.rejects(() => client.rpc("plugin.stop", {}), /不在白名单/, "白名单外方法应拒绝");
  // 直接过滤函数
  const filter = octFrame.compileWhitelist(["a.b", "c.*"]);
  assert.strictEqual(filter("a.b"), true);
  assert.strictEqual(filter("a.c"), false);
  assert.strictEqual(filter("c.x.y"), true);
  assert.strictEqual(filter("d"), false);
  client.close();
}

async function testAuditCallback() {
  const host = new MockHost();
  const calls = [];
  octFrame.setAudit((rec) => calls.push(rec));
  const p = octFrame.connect({ host });
  host.emit("message", { t: "hello", token: "audit-tok" });
  const client = await p;
  client.rpc("plugin.call", { k: 1 }).catch(() => {});
  assert.strictEqual(calls.length, 1, "rpc 前应触发审计回调");
  assert.strictEqual(calls[0].token, "audit-tok");
  assert.strictEqual(calls[0].method, "plugin.call");
  assert.strictEqual(typeof calls[0].ts, "number");
  octFrame.setAudit(null);
  client.close();
}

async function testEventSubscriptions() {
  const host = new MockHost();
  const p = octFrame.connect({ host });
  host.emit("message", { t: "hello", token: "t" });
  const client = await p;
  const got = [];
  const fn = (d) => got.push(d);
  client.on("plugin.health", fn);
  host.emit("message", { t: "evt", name: "plugin.health", data: { busy: true } });
  assert.deepStrictEqual(got, [{ busy: true }]);
  client.off("plugin.health", fn);
  host.emit("message", { t: "evt", name: "plugin.health", data: { busy: false } });
  assert.strictEqual(got.length, 1, "off 后不再接收");
  client.close();
}

async function testRpcErrorPath() {
  const host = new MockHost();
  const p = octFrame.connect({ host });
  host.emit("message", { t: "hello", token: "t" });
  const client = await p;
  const rp = client.rpc("plugin.call", {});
  const rpc = host.getRpc();
  host.emit("message", {
    t: "rpc-res",
    id: rpc.msg.id,
    error: { code: -32005, message: "无权限", data: { diag: "E_PERMISSION_DENIED" } },
  });
  await assert.rejects(() => rp, (e) => {
    assert.strictEqual(e.code, -32005, "错误码应透传");
    assert.strictEqual(e.data.diag, "E_PERMISSION_DENIED");
    return true;
  });
  client.close();
}

(async () => {
  await testConnectHello();
  await testHelloTimeout();
  await testRpcRoundtrip();
  await testWhitelistFilter();
  await testAuditCallback();
  await testEventSubscriptions();
  await testRpcErrorPath();
  console.log("oct-frame: 7 项单测全部通过");
})().catch((e) => {
  console.error(e);
  process.exit(1);
});
