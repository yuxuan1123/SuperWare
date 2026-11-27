# hello-node（SuperWare 示例插件）

Node 形态示例插件（§7.1 node：pnpm Provider 管理的解释器执行 entry，§8.1）。
M1 H 段起**全量使用官方 SDK**（`oct-sdk` 目录，§11.3，随插件装配）：
本文件零协议帧、无手写 NDJSON 收发。

## 行为

- 握手/读循环/console 改道由 SDK 承担（§11.1-1：stdout 专属协议流）
- `echo` 业务方法：`{text}→{text}`（§5.6.2）
- 忙碌声明与 gate 访问均经 SDK（§6.5 / §13.2）
- 坏帧矩阵：`HELLO_MODE` 九模式（normal/contaminate/oversize/wrongtoken/
  silent/busyexceed/crash/gatefile/echo-slow/echo-slow-busy，§14.2）

## 运行（由内核 spawn）

octd 扫描 `plugins/oct.hello-node/`（manifest.json + main.js + oct-sdk/）
后经 `plugin.start` + `plugin.call{method:"echo"}` 驱动；仅用 Node 内置模块。
