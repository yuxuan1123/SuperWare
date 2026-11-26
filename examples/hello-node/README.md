# hello-node（M0 示例插件）

Node 形态示例插件（§7.1 node：node 解释器执行 entry），验证 M0 运行时闭环。

- Node 默认 UTF-8（§5.2-5：无需重配置；内核仍清除 NODE_OPTIONS 等污染变量）
- §5.3 握手、§5.6.2 ping/echo/shutdown、§6.5 sdk.busy
- §14.2 坏帧矩阵：`HELLO_MODE` 七模式（同 hello-go/hello-py）

## 运行（由内核 spawn）

octd 扫描 `plugins/oct.hello-node/`（manifest.json + main.js）后经
`plugin.start` + `plugin.call{method:"echo"}` 驱动；仅用 Node 内置模块
（readline/fs/path）。SDK 属 M1（§11）。
