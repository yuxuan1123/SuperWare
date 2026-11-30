/**
 * oct-frame：SuperWare iframe 桥 SDK（§11.5，js-oct-frame）。
 *
 * 插件 UI 页不得直连内核 WS（§12.3）：所有内核请求经宿主中转，
 * 宿主按「会话子 token + 来源 + manifest 声明」过滤白名单并审计。
 * M1 只落 SDK 侧协议与 rpc/on 客户端实现 + 白名单过滤函数 + 审计回调；
 * 宿主侧接入（oct.hello 注入、中转、审计落盘）属 M2（§12.3）。
 *
 * 桥内消息（postMessage，宿主负责与内核的协议换算）：
 *   请求   {t:"rpc", id, method, params}
 *   响应   {t:"rpc-res", id, result | error}
 *   事件   {t:"evt", name, data}
 *   握手   {t:"hello", token, scope}（宿主注入的会话子 token）
 *
 * 无第三方依赖，可被 node 直接加载做单测。
 */
(function (global) {
  "use strict";

  var COUNTER = 0;

  /**
   * compileWhitelist 把白名单规则编译为过滤函数（§12.3）。
   * 规则支持精确匹配 "plugin.call" 与前缀通配 "plugin.*"。
   * 返回 filter(method) -> boolean。
   */
  function compileWhitelist(rules) {
    var exact = {};
    var prefixes = [];
    (rules || []).forEach(function (r) {
      if (typeof r !== "string" || r.length === 0) return;
      if (r.slice(-1) === "*") prefixes.push(r.slice(0, -1));
      else exact[r] = true;
    });
    return function (method) {
      if (Object.prototype.hasOwnProperty.call(exact, method)) return true;
      for (var i = 0; i < prefixes.length; i++) {
        if (method.indexOf(prefixes[i]) === 0) return true;
      }
      return false;
    };
  }

  // auditSink：宿主注入的审计回调（§12.3 审计留痕）。
  var auditSink = null;
  function setAudit(fn) {
    auditSink = typeof fn === "function" ? fn : null;
  }
  function audit(rec) {
    if (auditSink) {
      try { auditSink(rec); } catch (e) { /* 审计失败不阻断业务 */ }
    }
  }

  /**
   * Client：桥客户端。rpc 按 id 匹配响应；on/off 订阅事件。
   * host = 发送目标（window.parent 或测试注入的 mock）；
   * listen = 消息监听对象（浏览器 sandbox iframe 为 opaque origin，
   * 不得访问 parent 的 addEventListener，监听一律挂自身 window）。
   */
  function Client(host, listen, origin, token, scope) {
    this.host = host;
    this.listen = listen;
    this.origin = origin;
    this.token = token || "";
    this.scope = scope || {};
    this.pending = {}; // id -> {resolve, reject, timer}
    this.listeners = {}; // event -> [fn]
    this.filter = null; // 白名单过滤函数（setWhitelist 后生效）
    var self = this;
    this._onMsg = function (ev) {
      self._handle(ev && ev.data ? ev.data : ev);
    };
    if (listen && typeof listen.addEventListener === "function") {
      listen.addEventListener("message", this._onMsg);
    }
  }

  Client.prototype._handle = function (msg) {
    if (!msg || typeof msg !== "object") return;
    if (msg.t === "rpc-res") {
      var p = this.pending[msg.id];
      if (!p) return;
      delete this.pending[msg.id];
      if (p.timer) clearTimeout(p.timer);
      if (msg.error) p.reject(toErr(msg.error));
      else p.resolve(msg.result);
    } else if (msg.t === "evt") {
      var fns = this.listeners[msg.name] || [];
      for (var i = 0; i < fns.length; i++) {
        try { fns[i](msg.data); } catch (e) { /* 订阅回调异常隔离 */ }
      }
    }
  };

  Client.prototype._post = function (msg) {
    var h = this.host;
    if (h && typeof h.postMessage === "function") {
      h.postMessage(msg, this.origin);
    } else {
      throw new Error("oct-frame: 宿主未提供 postMessage");
    }
  };

  /** rpc 发请求等响应（白名单过滤 + 审计）。 */
  Client.prototype.rpc = function (method, params) {
    var self = this;
    return new Promise(function (resolve, reject) {
      if (self.filter && !self.filter(method)) {
        reject(new Error("oct-frame: 方法不在白名单: " + method));
        return;
      }
      var id = "rpc-" + (++COUNTER);
      self.pending[id] = {
        resolve: resolve,
        reject: reject,
        timer: setTimeout(function () {
          delete self.pending[id];
          reject(new Error("oct-frame: 响应超时: " + method));
        }, 15000),
      };
      audit({ ts: Date.now(), token: self.token, method: method, params: params });
      self._post({ t: "rpc", id: id, method: method, params: params || {} });
    });
  };

  /** 设置白名单（宿主在 hello 阶段下发）。 */
  Client.prototype.setWhitelist = function (rules) {
    this.filter = compileWhitelist(rules);
    return this;
  };

  /** on 订阅事件；off 取消；close 解除宿主监听。 */
  Client.prototype.on = function (name, fn) {
    (this.listeners[name] = this.listeners[name] || []).push(fn);
    return this;
  };
  Client.prototype.off = function (name, fn) {
    var fns = this.listeners[name] || [];
    var i = fns.indexOf(fn);
    if (i >= 0) fns.splice(i, 1);
    return this;
  };
  Client.prototype.close = function () {
    if (this.listen && typeof this.listen.removeEventListener === "function") {
      this.listen.removeEventListener("message", this._onMsg);
    }
  };

  function toErr(e) {
    var err = new Error(e && e.message ? e.message : "oct-frame 错误");
    if (e && typeof e === "object") {
      err.code = e.code;
      err.data = e.data;
    }
    return err;
  }

  /**
   * connect：等待宿主 oct.hello（含会话子 token），建立 Client。
   * opts: {host, listen, origin, injected, helloTimeoutMs}
   * 浏览器 sandbox iframe（opaque origin）：host=window.parent（仅发消息），
   * listen=window（收消息）；不得跨 origin 访问 parent 属性。
   * overlay 窗（§12.3 方式 3）：injected 由 overlay preload 注入
   * （{postMessage, addEventListener, removeEventListener}，收发同一对象），
   * 与普通插件同一桥协议。
   */
  function connect(opts) {
    opts = opts || {};
    var hasWindow = typeof window !== "undefined";
    var injected = opts.injected || null;
    var host = injected || opts.host || (hasWindow ? window.parent : null);
    var listen = injected || opts.listen || opts.host || (hasWindow ? window : null);
    var origin = opts.origin || "*";
    var timeout = opts.helloTimeoutMs || 5000;
    return new Promise(function (resolve, reject) {
      if (!host) {
        reject(new Error("oct-frame: 无宿主环境"));
        return;
      }
      var timer = setTimeout(function () {
        cleanup();
        reject(new Error("oct-frame: 等待宿主 hello 超时"));
      }, timeout);
      var onMsg = function (ev) {
        var msg = ev && ev.data ? ev.data : ev;
        if (!msg || msg.t !== "hello" || !msg.token) return;
        cleanup();
        var c = new Client(host, listen, origin, msg.token, msg.scope);
        resolve(c);
      };
      function cleanup() {
        clearTimeout(timer);
        if (listen && typeof listen.removeEventListener === "function") {
          listen.removeEventListener("message", onMsg);
        }
      }
      if (listen && typeof listen.addEventListener === "function") {
        listen.addEventListener("message", onMsg);
      }
      if (typeof host.postMessage === "function") {
        host.postMessage({ t: "hello" }, origin);
      }
    });
  }

  var api = {
    connect: connect,
    Client: Client,
    compileWhitelist: compileWhitelist,
    setAudit: setAudit,
  };
  global.octFrame = api;
  if (typeof module !== "undefined" && module.exports) {
    module.exports = api;
  }
})(typeof window !== "undefined" ? window : globalThis);
