// hello-node：M0 示例插件（§14.2 sample 插件，§7.1 node 形态）。
//
// 手写最小协议客户端（SDK 属 M1 §11）：stdin/stdout NDJSON 行循环。
// 读 HELLO_MODE 切换行为（与 hello-go/hello-py 同构，坏帧矩阵 §14.2）。
// Node 默认 UTF-8，无需显式重配置（§5.2-5）。
"use strict";

const readline = require("readline");

const MODE = (process.env.HELLO_MODE || "normal").trim().toLowerCase();
const TOKEN = process.env.OCT_CHANNEL_TOKEN || "";
const DATA = process.env.OCT_PLUGIN_DATA || ".";
const MARKER = require("path").join(DATA, "hello-crashed.marker");
const fs = require("fs");

// send：写一行 JSON（§5.1 NDJSON；一切协议输出经此串行化，§5.2-9）。
function send(obj) {
  process.stdout.write(JSON.stringify(obj) + "\n");
}

// respond：成功帧（§5.1：id 原样回显）。
function respond(id, result) {
  send({ jsonrpc: "2.0", id, result });
}

// handshake：§5.3 握手帧。
function handshake(token) {
  send({
    jsonrpc: "2.0",
    method: "$/handshake",
    params: {
      protocolVersion: 2,
      token,
      capabilities: [],
      pluginVersion: "0.1.0",
    },
  });
}

// serve：读循环，应答 ping/echo，shutdown 优雅退出（§5.6.2）。
function serve(respondPing) {
  const rl = readline.createInterface({ input: process.stdin });
  rl.on("line", (line) => {
    let env;
    try {
      env = JSON.parse(line);
    } catch {
      return;
    }
    switch (env.method) {
      case "ping":
        if (respondPing) respond(env.id, { pong: true });
        break;
      case "echo":
        respond(env.id, { text: ((env.params || {}).text) || "" });
        break;
      case "shutdown":
        respond(env.id, {});
        process.exit(0);
    }
  });
}

switch (MODE) {
  case "silent":
    // 不发首帧，等内核 5s 超时（§5.3）。
    setTimeout(() => process.exit(0), 30000);
    break;
  case "contaminate":
    // §5.2-8 违规：先打一行非 JSON（内核立即终止）。
    process.stdout.write("LOG: hello-node banner（stdout 误用演示）\n");
    handshake(TOKEN);
    setTimeout(() => process.exit(0), 30000);
    break;
  case "oversize":
    // §5.2-7：>8MB 行；内核截断丢弃 + warn，不终止。
    process.stdout.write("x".repeat(9 * 1024 * 1024) + "\n");
    handshake(TOKEN);
    serve(true);
    break;
  case "wrongtoken":
    // §5.3：token 不符 → E_HANDSHAKE_REJECTED。
    handshake("0".repeat(48));
    setTimeout(() => process.exit(0), 30000);
    break;
  case "busyexceed":
    // §6.5：声明 busy 1500ms；超时后不回 ping → 强 ping 无响应被 Kill。
    handshake(TOKEN);
    send({ jsonrpc: "2.0", id: 1, method: "sdk.busy", params: { maxBusyMs: 1500 } });
    serve(false);
    break;
  case "crash": {
    // 第一次启动：握手成功后 exit(1)（§6.4 → 退避重启）；
    // 重启后（marker 存在）转 normal：二次握手成功证明 evExit→backoff 路径。
    if (fs.existsSync(MARKER)) {
      handshake(TOKEN);
      serve(true);
    } else {
      try {
        fs.mkdirSync(DATA, { recursive: true });
        fs.writeFileSync(MARKER, "crashed-once");
      } catch {}
      handshake(TOKEN);
      process.exit(1);
    }
    break;
  }
  default: // normal
    handshake(TOKEN);
    serve(true);
}
