# netwatch · 网络维护

每秒 ping 一次默认网关，记录网关断连的起止时间，断连记录滚动保留一周（7 天）。
插件进程常驻（`load_mode=always` + `recycle.background_tasks=true`），界面为侧栏 iframe。

## 实现要点

- **网关来源**：优先用户手动设置（`config.json` 的 `gateway`），否则自动探测——
  Windows 依次 `route print 0.0.0.0` / `ipconfig`，Unix 依次 `route -n get default` / `netstat -rn`。
  探测到的网关写运行时状态，不落盘（每次启动重探）；手动设置才落盘。
- **探测节奏**：`setInterval` 每 1000ms 调 `probeOnce()`；用 `inFlight` 防重入。
  单次 `ping -n 1 -w 1500`（Unix `-c 1 -W 1`），另加 2500ms 硬超时 kill 子进程。
  ping 走子进程管道，不阻塞 SDK 的 stdin 读循环，心跳快路径不受影响。
- **断连判定**：连续 2 次失败才判 `offline`（避免单次丢包误报），开始时间取第一次失败时刻。
  `online` 时立即闭合未结束事件并补 `durationMs`。状态只在翻转时写事件，不是每秒写。
- **一周保留**：每次写事件前 `pruneInPlace()` 丢弃 `start` 早于 `now-7d` 的记录；
  另有 10 分钟定时 `prune()`，即使长期无断连也会清理。

## 数据文件（均在 `OCT_PLUGIN_DATA` = `state/plugins/netwatch/`）

| 文件 | 内容 |
|---|---|
| `config.json` | `{gateway}` 手动网关覆盖，空=自动探测 |
| `events.json` | `{version, events:[{id,start,end,durationMs,gateway}]}` 断连记录 |
| `status.json` | 运行时状态快照（网关/状态/探测计数/最近探测） |
| `netwatch.log` | 上下线事件与异常 |
| `boot.log` | 每次启动一行（判断进程是否被拉起） |

## RPC 方法

| 方法 | 入参 | 返回 | 说明 |
|---|---|---|---|
| `status` | — | 网关/状态/持续时长/探测计数/近一周统计/最近 8 条 | 侧栏主面板 |
| `events` | `{days?, limit?}` | `{ok, days, count, events}` | 断连列表，days 限 1~7，limit 限 1~500 |
| `set_gateway` | `{gateway}` | `{ok, gateway, online}` | 空=恢复自动探测；非法 IPv4 报错 |
| `ping_now` | — | `{ok, gateway, online, rttMs, at}` | 立即探测一次 |
| `clear` | — | `{ok, cleared}` | 清空断连记录 |

`functions` 均以 `netwatch.` 前缀声明；命令 `/net` 调 `status`。

## 自检

```powershell
$env:OCT_PLUGIN_DATA = "$env:TEMP\netwatch-selftest"
$env:OCT_CHANNEL_TOKEN = "selftest"
# 用内核或测试脚本通过 stdin 发 NDJSON：
# {"jsonrpc":"2.0","id":1,"method":"$/handshake","params":{"protocolVersion":1,"token":"selftest"}}
# {"jsonrpc":"2.0","id":2,"method":"status","params":{}}
```

短时断网模拟：`set_gateway` 到一个不可达 IP，等 2 秒看 `status` 是否出现 `offline` 并记录事件；
再 `set_gateway` 回真实网关，确认事件被闭合（end 非空、durationMs 有值）。

## 边界

- 仅按 ICMP 判定；网关禁 ping 时会持续判离线（可换一个允许 ping 的地址）。
- 单次失败不记，连续 2 次才记，因此断连起始时间有约 1 秒误差。
- 插件进程被强杀期间的网络状态不连续（无记录）；重启后若有未闭合事件会接回它，恢复时补时长。
- `Ctrl` / 命令面板 `/net` 可直接看状态；断连不影响其它插件。

## 改 manifest 后必做

与 `screenlock` 同：内核篡改基线只在首次登记写入、之后不重钉（sha256 原始字节比对）。
**改 `manifest.json`（functions/commands/load_mode 等）后需清掉 `state\registry.json` 里 netwatch 的条目**，
否则 `plugin.call` 返回 `E_PLUGIN_DOWN`。改 `main.js` / `ui/*` 不受影响。
