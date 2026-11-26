# hello-py（M0 示例插件）

Python 形态示例插件（§7.1 python：系统解释器执行 entry），验证 M0 运行时闭环。

- 首行 `sys.stdin/out/err.reconfigure(encoding="utf-8")`（§5.2-5：MUST NOT 依赖 PYTHONUTF8）
- §5.3 握手、§5.6.2 ping/echo/shutdown、§6.5 sdk.busy
- §14.2 坏帧矩阵：`HELLO_MODE` 七模式（同 hello-go/hello-node）

## 运行（由内核 spawn）

octd 扫描 `plugins/oct.hello-py/`（manifest.json + main.py）后经
`plugin.start` + `plugin.call{method:"echo"}` 驱动；依赖仅 Python 标准库
（Python 3.8+；`reconfigure` 需 3.7+）。SDK 属 M1（§11）。
