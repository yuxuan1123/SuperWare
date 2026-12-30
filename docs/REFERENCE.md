# REFERENCE — 生成物（勿手改）

> 由 `just gen`（tools/protogen）从 `schema/rpc.schema.json` + `schema/errors.json` 生成。
> 协议版本：2　方法：70　事件：11　错误码：25（含无数字码诊断码 2）

## 方法（§5.6 宿主→内核；§5.6.2 插件↔内核）

| 方法 | 方向 | 参数要点 | 结果要点 | 可返回错误 | 出处 |
|---|---|---|---|---|---|
| `$/stream.announce` | kernel-to-plugin | kind, maxFrameBytes, pipeName, streamId | object(任意) | — | §3.5/§5.6.2（E 段新增，文档外扩展见 PROBLEMS） |
| `$/stream.cancel` | host-to-kernel | streamId | object(任意) | — | §5.6 |
| `$/stream.close` | host-to-kernel | streamId | object(任意) | — | §5.6 |
| `$/stream.open` | host-to-kernel | kind, pluginId? | hostPipe?, maxFrameBytes?, pipeName?, streamId | E_PLUGIN_MISSING, E_PLUGIN_STATE, E_FRAME_TOO_LARGE, E_IO | §5.6/§3.5（M4 C 段双方向扩展，文档外扩展见 PROBLEMS） |
| `$/stream.write` | host-to-kernel | streamId, … | object(任意) | E_FRAME_TOO_LARGE | §5.6 |
| `<functions[].method>` | kernel-to-plugin | object(任意) | object(任意) | — | §5.6.2 |
| `command.list` | host-to-kernel | object(任意) | [commandRow] | — | §5.6 |
| `config.get` | host-to-kernel | key | value | — | §5.6 |
| `config.set` | host-to-kernel | key, value? | object(任意) | — | §5.6 |
| `deps.envs` | host-to-kernel | pluginId | object(任意) | E_PLUGIN_MISSING | §5.6 |
| `deps.getConfig` | host-to-kernel | object(任意) | cacheDir?, index?, … | — | §5.6 |
| `deps.install` | host-to-kernel | pluginId | object(任意) | E_PLUGIN_MISSING, E_DEPS_MISSING, E_DEPS_INSTALL_FAILED, E_DEPS_HASH_MISMATCH | §5.6 |
| `deps.preview` | host-to-kernel | pluginId | packages?, plan | E_PLUGIN_MISSING | §5.6 |
| `deps.setConfig` | host-to-kernel | cacheDir?, index? | object(任意) | — | §5.6 |
| `event.emit` | plugin-to-kernel | data, type | object(任意) | — | §5.6.2 |
| `gate.capture_audio` | plugin-to-kernel | object(任意) | object(任意) | E_PERMISSION_DENIED | §5.6.2 |
| `gate.capture_screen` | plugin-to-kernel | object(任意) | object(任意) | E_PERMISSION_DENIED | §5.6.2 |
| `gate.execute_command` | plugin-to-kernel | object(任意) | object(任意) | E_PERMISSION_DENIED, E_TIMEOUT, E_IO | §5.6.2 |
| `gate.file_exists` | plugin-to-kernel | object(任意) | object(任意) | E_PERMISSION_DENIED | §5.6.2 |
| `gate.file_read` | plugin-to-kernel | object(任意) | object(任意) | E_PERMISSION_DENIED, E_IO | §5.6.2 |
| `gate.file_write` | plugin-to-kernel | object(任意) | object(任意) | E_PERMISSION_DENIED, E_IO | §5.6.2 |
| `gate.model_acquire` | plugin-to-kernel | object(任意) | object(任意) | E_PERMISSION_DENIED, E_MODEL_NOT_READY, E_MODEL_LOAD_TIMEOUT, E_TIMEOUT | §5.6.2 |
| `gate.model_ensure` | plugin-to-kernel | object(任意) | object(任意) | E_PERMISSION_DENIED, E_MODEL_NOT_READY, E_MODEL_LOAD_TIMEOUT, E_VRAM_INSUFFICIENT | §5.6.2 |
| `gate.model_list` | plugin-to-kernel | object(任意) | object(任意) | E_PERMISSION_DENIED | §5.6.2 |
| `gate.model_release` | plugin-to-kernel | object(任意) | object(任意) | E_PERMISSION_DENIED | §5.6.2 |
| `gate.net_request` | plugin-to-kernel | object(任意) | object(任意) | E_PERMISSION_DENIED, E_TIMEOUT, E_IO | §5.6.2 |
| `gate.spawn` | plugin-to-kernel | object(任意) | object(任意) | E_PERMISSION_DENIED, E_TIMEOUT | §5.6.2 |
| `host.secrets.list` | host-to-kernel | pluginId? | [key, pluginId, set, updatedAt?] | E_IO | §13.3 |
| `host.secrets.remove` | host-to-kernel | key, pluginId | key, pluginId, set | E_INVALID_PARAMS, E_IO | §13.3 |
| `host.secrets.set` | host-to-kernel | key, pluginId, value | key, pluginId, set | E_INVALID_PARAMS, E_IO | §13.3 |
| `hotkeys.get` | host-to-kernel | object(任意) | object(任意) | — | §5.6 |
| `hotkeys.set` | host-to-kernel | combo?, hotkeyId, pluginId | object(任意) | E_HOTKEY_CONFLICT | §5.6 |
| `kernel.ping` | host-to-kernel | object(任意) | pong | — | §5.6 |
| `kernel.stats` | host-to-kernel | object(任意) | crashes24h, memBytes, plugins, running, … | — | §5.6 |
| `kernel.version` | host-to-kernel | object(任意) | protocolVersion, version | — | §5.6 |
| `perms.audit` | host-to-kernel | pluginId | [object(任意)] | E_PLUGIN_MISSING | §5.6 |
| `perms.authorize` | host-to-kernel | permission, pluginId | object(任意) | E_PLUGIN_MISSING, E_PERMISSION_DENIED | §5.6 |
| `perms.list` | host-to-kernel | object(任意) | [permsRow] | — | §5.6 |
| `perms.revoke` | host-to-kernel | permission, pluginId | object(任意) | E_PLUGIN_MISSING | §5.6 |
| `ping` | kernel-to-plugin | object(任意) | pong | — | §5.6.2 |
| `plugin.call` | host-to-kernel | method, params, pluginId, timeoutMs? | object(任意) | E_PLUGIN_DOWN, E_TIMEOUT, E_PLUGIN_CRASHED, E_PLUGIN_MISSING, E_PLUGIN_STATE | §5.6 |
| `plugin.contracts` | host-to-kernel | pluginId | commands, functions, hotkeys, settingsSchema | E_PLUGIN_MISSING | §5.6 |
| `plugin.details` | host-to-kernel | pluginId | object(任意) | E_PLUGIN_MISSING | §5.6 |
| `plugin.getSettings` | host-to-kernel | pluginId | object(任意) | E_PLUGIN_MISSING | §5.6 |
| `plugin.import` | host-to-kernel | contentSha256, packageSha256?, path | pluginId, state, version? | E_IO, E_DEPS_HASH_MISMATCH, E_INSTALL_HASH_MISMATCH, E_INVALID_PARAMS | §5.6 |
| `plugin.list` | host-to-kernel | detail? | [pluginSummary] | — | §5.6 |
| `plugin.remove` | host-to-kernel | deleteData?, pluginId | removed | E_PLUGIN_MISSING | §5.6 |
| `plugin.resources` | host-to-kernel | pluginId | object(任意) | E_PLUGIN_MISSING | §5.6 |
| `plugin.restart` | host-to-kernel | pluginId | state | E_PLUGIN_MISSING, E_PLUGIN_STATE | §5.6 |
| `plugin.rollback` | host-to-kernel | pluginId | pluginId, rolledBack, state, version | E_PLUGIN_MISSING, E_INVALID_PARAMS, E_IO | M5 段 A（裁决 4：保留最近 2 版，数据区不回滚） |
| `plugin.setSettings` | host-to-kernel | pluginId, settings | object(任意) | E_PLUGIN_MISSING | §5.6 |
| `plugin.start` | host-to-kernel | pluginId, profile? | state | E_PLUGIN_MISSING, E_PLUGIN_STATE, E_DEPS_MISSING | §5.6 |
| `plugin.stop` | host-to-kernel | graceMs?, pluginId | state | E_PLUGIN_MISSING | §5.6 |
| `registry.call` | host-to-kernel | from?, graph?, name?, params, timeoutMs?, to? | object(任意) | E_TIMEOUT, E_PLUGIN_DOWN, E_PLUGIN_MISSING | §5.6 |
| `registry.capabilities.list` | host-to-kernel | object(任意) | [capabilityView] | — | §5.6 |
| `registry.graph.edges` | host-to-kernel | from?, to? | object(任意) | — | §5.6 |
| `registry.graph.nodes` | host-to-kernel | from?, to? | object(任意) | — | §5.6 |
| `registry.graph.path` | host-to-kernel | from, to | hops, inPlace, totalEstMs | — | §5.6 |
| `registry.graph.reachable` | host-to-kernel | from? | object(任意) | — | §5.6 |
| `registry.list` | host-to-kernel | object(任意) | [registryRow] | — | §5.6 |
| `registry.models.acquire` | host-to-kernel | modelId | state | E_MODEL_LOAD_TIMEOUT, E_VRAM_INSUFFICIENT, E_MODEL_NOT_READY | §5.6 |
| `registry.models.list` | host-to-kernel | object(任意) | [modelSummary] | — | §5.6 |
| `registry.models.pin` | host-to-kernel | capability, modelId | object(任意) | — | §5.6 |
| `registry.models.pull` | host-to-kernel | modelId | object(任意) | — | §5.6 |
| `registry.models.release` | host-to-kernel | modelId | state | — | §5.6 |
| `registry.models.switch` | host-to-kernel | capability, toModelId | handover | E_HANDOVER_BUSY | §5.6 |
| `sdk.busy` | plugin-to-kernel | maxBusyMs | object(任意) | E_BUSY_TIMEOUT | §5.6.2 |
| `shutdown` | kernel-to-plugin | object(任意) | object(任意) | — | §5.6.2 |
| `ui.getSettings` | host-to-kernel | object(任意) | defaultPlugin?, sidebarOrder?, … | — | §5.6 |
| `ui.setSettings` | host-to-kernel | defaultPlugin?, sidebarOrder? | object(任意) | — | §5.6 |

## 事件（§5.7）

| 事件 | data 要点 | 出处 |
|---|---|---|
| `<pluginId>.*` | object(任意) | §5.7 |
| `models.download.done` | modelId | §5.7 |
| `models.download.failed` | modelId | §5.7 |
| `models.download.progress` | bytes?, modelId, total? | §5.7 |
| `models.handover.failed` | capability, from?, phase, to? | §5.7 |
| `models.handover.ready` | capability, from?, phase, to? | §5.7 |
| `models.handover.started` | capability, from?, phase, to? | §5.7 |
| `models.relocate.*` | modelId, phase | §5.7 |
| `plugin.deps.progress` | message?, percent, phase, pluginId | §5.7 |
| `plugin.health` | inflightMs?, method?, pluginId, status, thresholdMs? | §6.5-3 |
| `plugin.state` | busyUntil?, detail?, pluginId, state | §5.7 |

## 帧信封（§5.6.1；统一 jsonrpc:"2.0"，请求/响应有 id，通知/事件无 id）

| 帧 | 要点 |
|---|---|
| `authLine` | auth |
| `error` | error, id, jsonrpc |
| `event` | jsonrpc, method, params |
| `handshake` | jsonrpc, method, params |
| `kernelHello` | id, jsonrpc, method, params |
| `notification` | jsonrpc, method, params |
| `request` | id, jsonrpc, meta?, method, params |
| `response` | id, jsonrpc, result |

## 错误码（§5.8，真源 schema/errors.json）

| 数字码 | 诊断码 | 含义 | 处置 | 出处 |
|---|---|---|---|---|
| -32700 | `E_PARSE` | JSON 解析失败 | 忽略该帧 | §5.8 |
| -32602 | `E_INVALID_PARAMS` | 参数不符 schema | 返回错误 | §5.8 |
| -32601 | `E_METHOD_NOT_FOUND` | 方法不存在 | 返回错误 | §5.8 |
| -32022 | `E_INSTALL_HASH_MISMATCH` | 安装内容哈希校验失败 | 拒绝安装，重新选择插件目录 | §5.8 |
| -32021 | `E_HANDOVER_BUSY` | 交接窗口内不可切换 | 稍后重试 | §5.8 |
| -32020 | `E_FRAME_TOO_LARGE` | 帧超限 | 改走数据面 | §5.8 |
| -32019 | `E_MODEL_NOT_READY` | 模型未加载 | 先 gate.model_ensure | §5.8 |
| -32018 | `E_VRAM_INSUFFICIENT` | 显存不足且无 fallback | 告知用户，转 disabled | §5.8 |
| -32017 | `E_MODEL_LOAD_TIMEOUT` | 模型就绪超时 | 卸载退 fallback | §5.8 |
| -32016 | `E_TOOL_UNAVAILABLE` | 工具三种定位均失败 | 提示配置，转 disabled | §5.8 |
| -32015 | `E_BUSY_TIMEOUT` | 超 maxBusyMs 且探活无响应 | 强制终止 | §5.8 |
| -32014 | `E_DEPS_HASH_MISMATCH` | 哈希不一致 | 后台重建 | §5.8 |
| -32013 | `E_STDOUT_CONTAMINATED` | stdout 混入非 JSON | 立即终止，回显前 200 字节 | §5.8 |
| -32012 | `E_HANDSHAKE_REJECTED` | token / 版本不符 | 终止，记安全事件 | §5.8 |
| -32011 | `E_HANDSHAKE_TIMEOUT` | 5s 无合法握手 | 终止并按策略重试 | §5.8 |
| -32010 | `E_IO` | IO 错误 | 返回错误 | §5.8 |
| -32008 | `E_DEPS_INSTALL_FAILED` | 安装失败 | 重试 3 次后转 disabled | §5.8 |
| -32007 | `E_DEPS_MISSING` | 依赖未装 | 触发安装 | §5.8 |
| -32006 | `E_HOTKEY_CONFLICT` | 热键冲突 | 不注册，设置页标红 | §5.8 |
| -32005 | `E_PERMISSION_DENIED` | 越权 | 拒绝并记录 | §5.8 |
| -32004 | `E_PLUGIN_STATE` | 状态不允许 | 返回错误 | §5.8 |
| -32003 | `E_PLUGIN_MISSING` | 插件不存在 | 返回错误 | §5.8 |
| -32002 | `E_PLUGIN_CRASHED` | 异常退出 | 退避重启 | §5.8 |
| -32001 | `E_TIMEOUT` | 调用超时 | 返回错误，不杀进程 | §5.8 |
| -32000 | `E_PLUGIN_DOWN` | 插件未运行 | 按需拉起 | §5.8 |

### 无数字码诊断码（§5.8 诊断码全集：仅用于事件/停因/日志）

| 诊断码 | 用途 | 级别 | 出处 |
|---|---|---|---|
| `E_BUSY_UNDECLARED` | 长任务未声明 busy | warn | §6.5 |
| `E_DEPENDENCY_ERROR` | 依赖安装失败停因 | state-stop-reason | §6.2 |

### 规则（机器可校验）

- 数字码区间归内核；插件错误一律使用 -32003/-32004 家族 + data.pluginCode 自定义子码（禁止插件自定义数字码）（§5.8）
- 所有面向用户的错误 MUST 带 diag（§5.8）
- 有数字码的错误才有 error.code；事件与停因只带 diag（§5.8 诊断码全集）
- methods[].errors 引用本文件诊断码，生成器交叉校验引用存在（§5.6.1）

## octctl 子命令（§14；M5 段 C）

| 子命令 | 用法 | 说明 |
|---|---|---|
| `init` | `octctl init <id> [--dir <目录>] [--kind app|tool] [--type node|python] [--name <展示名>] [--force] [--json]` | 生成 2.0 插件脚手架（manifest + 入口 + SDK 副本 + ui/index.html + harness 用例模板），产物直接通过 validate --release |
| `validate` | `octctl validate <manifest.json|插件目录>... [--json] [--release] / --batch <plugins-root>` | §7.4 加载期/发布期静态校验（内核共享 validate 包） |
| `dev` | `octctl dev <插件目录> [--octd <路径>] [--root <目录>] [--call <method>] [--params <json>] [--watch] [--timeout 30s] [--keep] [--json]` | 装到临时 OCT_ROOT 并起 octd 握手（可选 plugin.call 冒烟）；--watch 监听改动自动重装重连 |
| `pack` | `octctl pack <插件目录> [-o 输出.octx] [--json]` | 打 .octx 分发包（docs/SPEC-OCTX.md） |
| `pack-all` | `octctl pack-all <plugins-root> [--out-dir build/dist] [--json]` | 批量打 .octx（产物 <id>-<version>.octx） |
| `graph` | `octctl graph <plugins-root> [--mermaid] [--path from,to]` | 转化域图视图（§10.1） |
| `migrate` | `octctl migrate <1.0-plugin-dir> [-o <输出目录>] [--kind app|tool|overlay] [--force] [--json]` | 1.0 manifest/目录 → 2.0 结构（只做结构迁移，不搬用户数据），产物跑 validate --release |

exit code：0 = 成功 / 全部通过；1 = 存在 error 级发现或执行失败；2 = 用法错误。各子命令 `--help` 输出用法与选项。
