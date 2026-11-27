# hello-py（SuperWare 示例插件）

Python 形态示例插件（§7.1 python：Provider 管理的解释器执行 entry，§8.1）。
M1 H 段起**全量使用官方 SDK**（`oct_sdk` 包，§11.2，随插件装配）：
本文件零协议帧、无手写 NDJSON 收发。

## 行为

- 编码初始化（§5.2-5）与握手/读循环由 SDK 承担
- `echo` 业务方法：`{text}→{text}`（§5.6.2）
- 忙碌声明与 gate 访问均经 SDK（§6.5 / §13.2）
- 坏帧矩阵：`HELLO_MODE` 九模式（normal/contaminate/oversize/wrongtoken/
  silent/busyexceed/crash/gatefile/echo-slow/echo-slow-busy，§14.2）
- 依赖面：`requirements.txt` + 预生成 `start.lock`（§8.3；`uv` 管理）

## 运行（由内核 spawn）

octd 扫描 `plugins/oct.hello-py/`（manifest.json + main.py + oct_sdk/）
后经 `plugin.start` + `plugin.call{method:"echo"}` 驱动；依赖经 uv venv
装至 runtime 目录（§8.2 幂等判据）。
