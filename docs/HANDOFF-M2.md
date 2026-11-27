# HANDOFF-M2.md — M1 → M2 宿主 交接注意事项

> 读者：M2 宿主（Electron 主进程/渲染层）开发。
> 来源：docs/PLAN-M1.md §12 + docs/ACCEPTANCE-M1.md §4；每项均有代码位置可循。

## 1. 宿主信道切回 WS（§2.4/§3.6）——M2 首项任务

- **现状**：M0/M1 宿主信道为**裸 TCP NDJSON**（一行一帧），是文档外降级（PROBLEMS.md §2「ipc 裸 TCP NDJSON」已记录）。`ipc/server.go` 监听 127.0.0.1 随机端口，token 经 octd stdout 的 auth 行输出（`auth <host> <port> <32B-hex-token>`）。
- **M2 要求**：`ipc/server.go` 传输层替换为 **WebSocket**（127.0.0.1 随机端口 + 32B hex token 查询参数或首帧鉴权）；**同端口承载 §6.9 静态服务**——WS 升级失败回退 HTTP 静态文件。auth 行格式不变（宿主解析方式不变）。
- **切换点收敛在 ipc 包**：manager/lifecycle/schema 不感知传输形态；帧语义（NDJSON JSON-RPC）不变。
- **harness 联动（M2 首项任务之二）**：`test/harness/harness.go` 的 TCP 宿主客户端必须同步抽成 transport 接口（TCP/WS 双实现），否则坏帧矩阵在 WS 下不可跑。WS 客户端可用 `golang.org/x/net/websocket` 或 `github.com/gorilla/websocket`（选型时确认依赖落 `D:\language\gomodcache` 环境规则不影响 CI）。
- **三种 token 分置**（勿混）：内核 WS token（octd stdout auth 行）≠ 插件握手 token（OCT_CHANNEL_TOKEN）≠ iframe 会话子 token（宿主签发）。

## 2. iframe 桥接入（§11.5/§12.3）

- `sdk/js-frame/oct-frame.js` M1 已备：`connect()`（等宿主 `oct.hello` 回执含会话子 token）、`rpc/on/off`、`setWhitelist`、`setAudit`。单测 7 项。
- M2 宿主接入转发链：**iframe → 渲染层 → ipcRenderer → 主进程 → WS → 内核**（§3.6）。宿主按「会话子 token + 来源 origin + manifest 声明」过滤方法白名单并审计（§12.3）；审计回调 `octFrame.setAudit` 落宿主侧存储。
- 桥内消息协议见 `sdk/js-frame/README.md`（rpc/rpc-res/evt/hello 四帧）。

## 3. Job 树约束不变（§6.6）

- M2 宿主进程**不得**纳入插件 Job（宿主 spawn octd 用普通 exec，不进 jobobj）。
- `gate.spawn` 代生进程必须继续走 `kernel/internal/jobobj`（P1 后内核派生路径统一入口）。

## 4. 依赖缓存与打包（§8/§15.1）

- 打包流水线需携带 `runtime/python/` 托管 CPython 与已装 venv（离线优先）；引用 D 段 cacheDir 布局 `py-<ver>-<lockHash8>`，不要另起目录约定。
- `octctl runtime gc`（§8.4）M2+ 补。

## 5. 采集类 gate 与静态服务

- `gate.capture_screen/capture_audio`：内核侧已注册 + Check（screen/mic 位）+ `-32601`；OS 采集动作本体由宿主执行，M2 落地接线。
- §6.9 静态服务：M2 与 WS 同端口落地（见 §1）。

## 6. 收尾状态（M1 结束点）

- hello×3 已全量改用官方 SDK（零协议帧，CI `just sdk-check` 守护）；新插件一律从 `sdk/` 出发，禁止手写协议帧。
- 全量回归命令：`just build`（CI race）+ `just test-contract`（本机 uv/python/node 可用，约 87s）+ `just validate` + `just sdk-check`。
- M1 commit 链：`e477b4f`→…→`5b2154d`→`74690e6`→I 段 commit。
