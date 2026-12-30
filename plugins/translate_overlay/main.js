// translate_overlay：翻译选区 overlay 插件（§16.3，M5 段 E 迁移）。
//
// 形态：kind:"overlay"（宿主开全屏透明置顶、鼠标穿透窗，§12.3 方式 3）。
// 桥：标准桥协议（overlay preload 注入 bridge → oct-frame connect({injected})
// → plugin.call），**无私有通道**。
//
// 职责：选区状态机（idle → selecting → result）与意图转发：
//   begin  → 发 translate.select.begin 事件（宿主据此切交互模式：接收鼠标）
//   select → 校验矩形后发 translate.select 事件（宿主据此恢复固定穿透）
//   result → 回填译文（来自 translate 侧或宿主）
//   reset  → 回到 idle 并清空；发 translate.select.reset 事件（取消/结束恢复穿透）
// 与 translate 插件复用采集面：本插件不直接碰 gate.capture_screen。
"use strict";

const oct = require("./oct-sdk");

const PHASES = new Set(["idle", "selecting", "result"]);

let state = {
  phase: "idle",
  rect: null,
  text: "",
  translation: "",
  error: "",
  updatedAt: 0,
};

function paramsErr(message) {
  return new oct.SDKError(-32602, message, "E_INVALID_PARAMS");
}

function snapshot() {
  return {
    phase: state.phase,
    rect: state.rect ? { x: state.rect.x, y: state.rect.y, w: state.rect.w, h: state.rect.h } : null,
    text: state.text,
    translation: state.translation,
    error: state.error,
    updatedAt: state.updatedAt,
  };
}

function touch() {
  state.updatedAt = Date.now();
  return snapshot();
}

oct.register("state", () => snapshot());

oct.register("begin", async () => {
  state.phase = "selecting";
  state.rect = null;
  state.text = "";
  state.translation = "";
  state.error = "";
  const out = touch();
  await oct.channel.emit("translate.select.begin", { pluginId: "translate_overlay", ts: state.updatedAt });
  return out;
});

oct.register("select", async (params) => {
  const p = params || {};
  const r = p.rect || p;
  const x = Number(r && r.x);
  const y = Number(r && r.y);
  const w = Number(r && r.w);
  const h = Number(r && r.h);
  if (![x, y, w, h].every((v) => Number.isFinite(v))) {
    throw paramsErr("rect 需要数值字段 x/y/w/h");
  }
  if (w <= 0 || h <= 0) {
    throw paramsErr("选区宽高必须为正数");
  }
  if (w > 10000 || h > 10000) {
    throw paramsErr("选区过大（宽高上限 10000）");
  }
  if (x < 0 || y < 0) {
    throw paramsErr("选区坐标不能为负");
  }
  if (state.phase === "idle") {
    throw paramsErr("当前未进入选区阶段（先调用 begin）");
  }
  state.phase = "result";
  state.rect = { x: Math.round(x), y: Math.round(y), w: Math.round(w), h: Math.round(h) };
  state.text = "";
  state.translation = "";
  state.error = "";
  const out = touch();
  await oct.channel.emit("translate.select", {
    pluginId: "translate_overlay",
    rect: state.rect,
    ts: state.updatedAt,
  });
  return out;
});

oct.register("result", (params) => {
  const p = params || {};
  if (state.phase !== "result") {
    throw paramsErr("当前不在结果阶段（先 select）");
  }
  if (typeof p.text === "string") state.text = p.text;
  if (typeof p.translation === "string") state.translation = p.translation;
  if (typeof p.error === "string") state.error = p.error;
  return touch();
});

oct.register("reset", async () => {
  state = { phase: "idle", rect: null, text: "", translation: "", error: "", updatedAt: 0 };
  const out = touch();
  await oct.channel.emit("translate.select.reset", { pluginId: "translate_overlay", ts: out.updatedAt });
  return out;
});

oct.register("show", async () => {
  await oct.channel.emit("overlay.request", {
    pluginId: "translate_overlay",
    action: "open",
    entry: "ui/sel.html",
    ts: Date.now(),
  });
  return { ok: true, pluginId: "translate_overlay", overlay: "ui/sel.html", protocol: "oct-frame" };
});

oct.run({}, () => {});
