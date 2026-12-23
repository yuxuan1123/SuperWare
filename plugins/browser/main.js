// browser：浏览器面板意图转发器（§16.1 app/Node，M5 段 D 迁移）。
//
// 职责边界：面板 / 标签 / webview 全由宿主壳实现；插件进程**不依赖 Electron**
// （不 require("electron")、不碰 BrowserWindow），只经事件总线发意图：
//   shell        → emit browser.shell（切到浏览器面板）
//   browse       → emit browser.open（宿主开标签，activate:false 后台打开）
//   closeTab     → emit browser.close-tab（宿主按 taskId/tabId 关标签）
//   browser.report  宿主回传打开结果（内部）
//   startup.list / startup.save  自启动清单（落 OCT_PLUGIN_DATA/startup.json）
//
// 协议细节由官方 SDK 承担（零协议帧）；stdout 为协议流，日志走 console.error。
"use strict";

const fs = require("fs");
const path = require("path");
const oct = require("./oct-sdk");

const DATA = process.env.OCT_PLUGIN_DATA || path.join(__dirname, "data");
const STARTUP_PATH = path.join(DATA, "startup.json");

const isHttpUrl = (u) => /^https?:\/\//i.test(String(u || "").trim());

function normalizeUrls(list) {
  return (Array.isArray(list) ? list : [])
    .map((u) => String(u || "").trim())
    .filter((u) => isHttpUrl(u));
}

function loadStartup() {
  try {
    const raw = JSON.parse(fs.readFileSync(STARTUP_PATH, "utf8"));
    const list = normalizeUrls(raw);
    if (list.length) return list;
  } catch (e) {
    /* 首次运行没有文件：回空清单 */
  }
  return [];
}

let startupUrls = loadStartup();

function saveStartup(list) {
  fs.mkdirSync(DATA, { recursive: true });
  const tmp = STARTUP_PATH + ".tmp";
  fs.writeFileSync(tmp, JSON.stringify(list, null, 2), "utf8");
  fs.renameSync(tmp, STARTUP_PATH);
}

function paramsErr(message) {
  return new oct.SDKError(-32602, message, "E_INVALID_PARAMS");
}

oct.register("shell", async () => {
  await oct.channel.emit("browser.shell", { ts: Date.now() });
  return { ok: true };
});

oct.register("browse", async (params) => {
  const p = params || {};
  const url = String(p.url || "").trim();
  if (!isHttpUrl(url)) {
    throw paramsErr("网址必须以 http(s):// 开头");
  }
  const taskId = "b-" + Date.now().toString(36);
  const activate = p.activate !== false;
  await oct.channel.emit("browser.open", {
    taskId,
    name: "浏览",
    url,
    activate,
    reportTo: "browser",
    reason: "browse",
  });
  return { ok: true, taskId, url, activate };
});

oct.register("closeTab", async (params) => {
  const p = params || {};
  const taskId = String(p.taskId || "").trim();
  const tabId = Number(p.tabId || 0);
  if (!taskId && !tabId) {
    throw paramsErr("需要 taskId 或 tabId");
  }
  await oct.channel.emit("browser.close-tab", taskId ? { taskId } : { tabId });
  return { ok: true, taskId, tabId };
});

oct.register("browser.report", (params) => {
  const r = params || {};
  return { ok: true, taskId: r.taskId || "", loaded: !!r.ok };
});

oct.register("startup.list", () => ({ ok: true, urls: startupUrls.slice() }));

oct.register("startup.save", (params) => {
  const list = normalizeUrls(params && params.urls);
  saveStartup(list);
  startupUrls = list;
  return { ok: true, urls: startupUrls.slice() };
});

oct.run({}, () => {});
