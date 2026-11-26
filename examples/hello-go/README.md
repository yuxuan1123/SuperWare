# hello-go（M0 示例插件）

Go 形态示例插件（§7.1 go：直接执行预编译二进制），验证 M0 运行时闭环：

- §5.3 握手（token/protocolVersion/capabilities）
- §5.6.2 内核→插件：`ping`（探活快路径）、`echo`（业务方法，`echo:{text}→{text}`）、`shutdown`（优雅关闭）
- §6.5 插件→内核：`sdk.busy`（busy 协议）
- §14.2 坏帧矩阵：`HELLO_MODE` 七模式（normal/contaminate/oversize/wrongtoken/silent/busyexceed/crash）

## 构建（§7.1 开发态）

```powershell
just dev-build   # 产出 build/plugins/oct.hello-go/oct.hello-go.exe + manifest.json
```

## 运行（由内核 spawn）

octd 扫描 `plugins/oct.hello-go/`（含 manifest.json 与本 exe）后，经
`plugin.start` + `plugin.call{method:"echo",params:{text:"hi"}}` 驱动。
SDK 属 M1（§11），本插件手写最小协议客户端（约 120 行，§5.2-10 判定依据）。
