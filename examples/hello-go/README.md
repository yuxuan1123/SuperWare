# hello-go（SuperWare 示例插件）

Go 形态示例插件（§7.1 go：直接执行预编译二进制），验证运行时闭环。
M1 H 段起**全量使用官方 SDK**（`superware/sdk/go`，§11.4）：
本文件零协议帧、无手写 NDJSON 收发，业务侧仅注册 handler。

## 行为

- 探活与优雅关闭由 SDK 读循环快路径处理（§11.1-2）
- `echo` 业务方法：`{text}→{text}`（§5.6.2）
- 忙碌声明与 gate 访问均经 SDK Channel（§6.5 / §13.2）
- 坏帧矩阵：`HELLO_MODE` 十模式（normal/contaminate/oversize/wrongtoken/
  silent/busyexceed/crash/spawntree/gatefile/echo-slow/echo-slow-busy，§14.2）

## 构建（§7.1 开发态）

```powershell
just dev-build   # 产出 build/plugins/oct.hello-go/oct.hello-go.exe + manifest.json
```

## 运行（由内核 spawn）

octd 扫描 `plugins/oct.hello-go/`（含 manifest.json 与本 exe）后，经
`plugin.start` + `plugin.call{method:"echo",params:{text:"hi"}}` 驱动。
