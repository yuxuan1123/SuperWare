// hello-node：SuperWare 示例插件（§14.2 sample 插件，§7.1 node 形态）。
//
// 全部协议细节由官方 SDK 承担（M1 §11.3）；本文件零协议帧
// （CI 静态检查：协议帧字面量 0 命中）。读 HELLO_MODE 切换行为
// （与 hello-go/hello-py 同构，坏帧矩阵 §14.2）。
"use strict";

const fs = require("fs");
const path = require("path");
const oct = require("./oct-sdk");

const MODE = (process.env.HELLO_MODE || "normal").trim().toLowerCase();
const DATA = process.env.OCT_PLUGIN_DATA || ".";
const MARKER = path.join(DATA, "hello-crashed.marker");

let echoSlowed = false;

oct.register("echo", (params) => {
  const text = ((params || {}).text) || "";
  if (MODE.startsWith("echo-slow") && !echoSlowed) {
    // 长任务模拟（§6.5-3 合规巡检靶子；仅第一次慢，供存活断言）。
    echoSlowed = true;
    return new Promise((resolve) =>
      setTimeout(() => resolve({ text }), 5000)
    );
  }
  return { text };
});

function declareBusy(maxMs) {
  return () => oct.channel.busy(maxMs);
}

function gateRead() {
  // M1 P4 权限引擎用例：经 SDK gate 读文件（§13.2 声明-授权分离）。
  return oct.channel.gate
    .readFile(path.join(DATA, "hello-data.txt"))
    .then((content) =>
      oct.channel.emit("gate-file-read-ok", { content })
    )
    .catch((e) =>
      oct.channel.emit("gate-file-read-denied", { diag: e.diag || "UNKNOWN" })
    );
}

const opts = {};
switch (MODE) {
  case "silent":
    opts.silent = true;
    break;
  case "contaminate":
    opts.contaminate = "LOG: hello-node banner（stdout 误用演示）";
    break;
  case "oversize":
    opts.oversize = true;
    break;
  case "wrongtoken":
    opts.wrongToken = true;
    break;
  case "busyexceed":
    // §6.5：声明忙碌 1500ms；超时后不回探活 → 强探活无响应被 Kill。
    opts.disablePing = true;
    opts.onReady = declareBusy(1500);
    break;
  case "crash":
    // 第一次启动：写 marker 后握手成功即退出（§6.4 → 退避重启）。
    if (!fs.existsSync(MARKER)) {
      try {
        fs.mkdirSync(DATA, { recursive: true });
        fs.writeFileSync(MARKER, "crashed-once");
      } catch {}
      opts.crashAfterHandshake = true;
    }
    break;
  case "gatefile":
    opts.onReady = gateRead;
    break;
  case "echo-slow":
    // §6.5-3 合规巡检靶子：长任务不声明忙碌（echo handler 内挂 5s）。
    break;
  case "echo-slow-busy":
    // §6.5-3 对照：先声明忙碌再长任务 → 豁免。
    opts.onReady = declareBusy(10000);
    break;
}

oct.run(opts, () => {});
