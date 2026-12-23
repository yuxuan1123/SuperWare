// colorpicker_overlay：取色放大镜 overlay 插件（§16.3，M5 段 E 迁移）。
//
// 形态：kind:"overlay"（宿主开全屏透明置顶、鼠标穿透窗，§12.3 方式 3）。
// 桥：与普通插件完全相同的标准桥协议（overlay preload 注入 bridge →
// oct-frame connect({injected}) → plugin.call），**无私有通道**。
//
// 职责：持有放大镜状态（当前颜色/位置/倍率），供 overlay 页经标准桥 rpc 读取
// （宿主当前未向 overlay 页转发内核事件，页面以轮询 state 呈现，见 PROBLEMS 登记）；
// show 发 overlay.request 事件请求宿主开窗。
"use strict";

const oct = require("./oct-sdk");

const HEX_RE = /^#[0-9a-fA-F]{6}$/;

let state = {
  hex: "#000000",
  rgb: [0, 0, 0],
  x: 0,
  y: 0,
  zoom: 8,
  updatedAt: 0,
};

function paramsErr(message) {
  return new oct.SDKError(-32602, message, "E_INVALID_PARAMS");
}

function hexToRgb(hex) {
  const h = hex.slice(1);
  return [
    parseInt(h.slice(0, 2), 16),
    parseInt(h.slice(2, 4), 16),
    parseInt(h.slice(4, 6), 16),
  ];
}

function snapshot() {
  return {
    hex: state.hex,
    rgb: state.rgb.slice(),
    x: state.x,
    y: state.y,
    zoom: state.zoom,
    updatedAt: state.updatedAt,
  };
}

oct.register("state", () => snapshot());

oct.register("set", (params) => {
  const p = params || {};
  const raw = String(p.hex || "").trim();
  if (!HEX_RE.test(raw)) {
    throw paramsErr("hex 必须为 #rrggbb 形式");
  }
  const hex = raw.toLowerCase();
  state.hex = hex;
  state.rgb = hexToRgb(hex);
  if (typeof p.x === "number" && Number.isFinite(p.x)) state.x = Math.round(p.x);
  if (typeof p.y === "number" && Number.isFinite(p.y)) state.y = Math.round(p.y);
  if (typeof p.zoom === "number" && Number.isFinite(p.zoom)) {
    state.zoom = Math.max(2, Math.min(32, Math.round(p.zoom)));
  }
  state.updatedAt = Date.now();
  return snapshot();
});

oct.register("reset", () => {
  state = { hex: "#000000", rgb: [0, 0, 0], x: 0, y: 0, zoom: 8, updatedAt: Date.now() };
  return snapshot();
});

oct.register("show", async () => {
  await oct.channel.emit("overlay.request", {
    pluginId: "colorpicker_overlay",
    action: "open",
    entry: "ui/overlay.html",
    ts: Date.now(),
  });
  return { ok: true, pluginId: "colorpicker_overlay", overlay: "ui/overlay.html", protocol: "oct-frame" };
});

oct.run({}, () => {});
