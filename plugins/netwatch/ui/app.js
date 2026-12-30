// netwatch 插件页桥客户端 —— 与 screenlock/tree 的 app.js 同构（§12.1）：
// 宿主 postMessage {port,token}（oct.hello）→ 本页直连内核 WS 鉴权（kernel.hello）→ plugin.call。
(() => {
  let ws = null;
  let seq = 0;
  const pending = new Map();
  const selfId = location.pathname.split("/")[2] || "netwatch";

  let resolveReady = null;
  let rejectReady = null;
  const ready = new Promise((res, rej) => { resolveReady = res; rejectReady = rej; });

  function rpc(method, params, timeout = 30000) {
    return new Promise((res, rej) => {
      if (!ws || ws.readyState !== 1) return rej(new Error("内核未连接"));
      const id = ++seq;
      pending.set(id, { res, rej });
      ws.send(JSON.stringify({ v: 1, jsonrpc: "2.0", id, method, params: params || {} }));
      setTimeout(() => {
        if (pending.has(id)) { pending.delete(id); rej(new Error(method + " 超时")); }
      }, timeout);
    });
  }

  window.addEventListener("message", (ev) => {
    const d = ev.data || {};
    if (d.type !== "oct.hello" || ws) return;
    try { ws = new WebSocket("ws://127.0.0.1:" + d.port); } catch (e) { rejectReady(e); return; }
    ws.onopen = () => {
      const id = ++seq;
      const t = setTimeout(() => rejectReady(new Error("鉴权超时")), 8000);
      pending.set(id, {
        res: () => { clearTimeout(t); resolveReady(); },
        rej: (e) => { clearTimeout(t); rejectReady(e); },
      });
      ws.send(JSON.stringify({
        v: 1, jsonrpc: "2.0", id, method: "kernel.hello",
        params: { client: selfId, token: d.token },
      }));
    };
    ws.onmessage = (m) => {
      let msg = null;
      try { msg = JSON.parse(m.data); } catch { return; }
      if (!msg.id || !pending.has(msg.id)) return;
      const { res, rej } = pending.get(msg.id);
      pending.delete(msg.id);
      if (msg.error) rej(Object.assign(new Error(msg.error.message), { data: msg.error.data }));
      else res(msg.result);
    };
    ws.onerror = () => { /* 关闭/重连由宿主负责 */ };
  });

  window.OCT = {
    pluginId: selfId,
    rpc,
    ready,
    call: (method, params) =>
      rpc("plugin.call", { pluginId: selfId, method, params: params || {} }).then((r) => r.result),
  };
})();
