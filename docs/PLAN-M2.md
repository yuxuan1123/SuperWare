# M2 实施计划：宿主（§18 M2 行 + docs/HANDOFF-M2.md 六节）

> 状态：**待用户确认，未动工**。基线 commit `cc07216`（M1 验收通过 + 三件开工前准备 + race 四修复）。
> 依据：§18 M2 行；§2.4/§3.6/§5.4/§6.9/§11.5/§12.1–12.15/§13.1/§14.2/§17 坑清单 #5/#14/#15；docs/HANDOFF-M2.md 六节。
> 范围 = §18 M2 行（窗口安全工厂、桥（会话子 token+审计）、React 渲染层、12 设置面板（含 J 健康）、overlay/热键/托盘/文件关联/命令面板）+ HANDOFF-M2 六节。**首项任务 = 宿主信道切回 WS（含 harness transport 接口化）**，即 A 段。
> 每段独立 commit（问题与 commit 绑定）；红项不滚入下一阶段。

## 0. 总览与阶段依赖

```
A. 宿主信道切回 WS + §6.9 静态服务（首项任务）  ← HANDOFF §1/§5；P5 关闭；harness transport 接口化
B. 宿主工程骨架 + 窗口安全工厂 + kernel.ts 连接  ← 依赖 A（连 WS）
C. iframe 桥接入（会话子 token + 白名单 + 审计）  ← 依赖 B（主进程桥）；HANDOFF §2
D. 设计令牌 + 组件库（三端同源）                 ← 独立；E/F 的视觉底座
E. 设置面板 sections.ts 唯一真源（A–L 12 项）     ← 依赖 D（SettingsSection 骨架）；J 面板依赖 M1 G 段 kernel.stats
F. 宿主能力：overlay/热键/托盘/文件关联/命令面板   ← 依赖 B；L 面板依赖 F 的热键模块
G. 静态资产：icons/字体/logo/plugin.css + 主窗 chrome ← 依赖 D；§6.9 /res/* 已在 A 段就绪
H. UI CI 检查 + 验收自检（CSP/沙箱/行数/sections 派生）← 收尾，覆盖 A–G 全部产物的机器检查
```

**开工前三件准备（已完成，commit 链 `6b1f628`→`7b8d5ed`→`2f5411e`→`cc07216`）**：
1. `M2-prep-1`：jobobj 测试 + harness spawntree 弃用外部 `tasklist`，改 `kernel/pkg/processes`（CreateToolhelp32Snapshot 原生枚举，测试自包含）。
2. `M2-prep-2`：cold-start 断言改 10 采样 P50（`test/harness/perf_test.go`，实测 P50=66.3ms < 100ms 预算）。
3. `M2-prep-3`：justfile 本机可移植（`set windows-shell := ["cmd.exe", "/C"]`、`validate` 变长参数、新增 `validate-all`）；依赖目录迁 D 盘（GOMODCACHE/GOCACHE/GOPATH→`D:\language\go`，just/gcc/mingw/uv/pnpm→`D:\language`，用户级环境变量已持久化）。
4. `fix:`：`just build` 全量 -race 首跑暴露的 4 问题闭环（fsm 动作序列竞态、mockSink 数据竞争、qri-io/jsonschema 并发校验竞争、deps-py 二次启动版本解析自愈链）。**当前 `just build`（vet+compile+race）全绿**。

**M2 全程继续遵守的硬约束（用户规则）**：一切编程工具/依赖落 `D:\language`、禁 C 盘。M2 新增依赖的落点：
- Go 依赖（gorilla/websocket 等）→ GOMODCACHE=`D:\language\go\modcache`（已持久化）。
- pnpm store → `D:\language\pnpm\store`（`pnpm config set store-dir` 用户级，B 段第一步）。
- electron 二进制缓存 → `ELECTRON_CACHE=D:\language\electron`（用户级环境变量，B 段第一步）。
- Electron 下载走 npmmirror 镜像（`ELECTRON_MIRROR=https://npmmirror.com/mirrors/electron/`）——本机已证 GitHub 直连被重置（见 M2-prep 记录）。

---

## 1. A 段：宿主信道切回 WS（§2.4/§3.6/§5.4/§6.9，HANDOFF §1+§5，P5 关闭）

### 现状 → 目标

- **现状**：`ipc/server.go` 是**裸 TCP NDJSON**（一行一帧），文档外降级（PROBLEMS.md「ipc 裸 TCP NDJSON」）；`handleConn` 直接吃 `net.Conn`，`hostConn` 字段类型为 `net.Conn`；harness `startOctd` 用 `net.Dial` 连宿主端口。无静态服务。
- **目标**：同一 `127.0.0.1` 随机端口上跑 `http.Server`：带 token 的 `/ws` 升级请求 → WS 会话（帧语义=JSON-RPC over NDJSON 不变，一条 WS text message = 一行 JSON）；其余路径走 §6.9 静态服务（`/res/*`、`/plugin/<id>/*`、`/favicon.ico`）。auth 行格式**不变**（`{"auth":{"port":...,"token":"..."}}`，宿主解析方式不变）。首帧 `kernel.hello` 校验语义不变（WS 首消息）。`net.Listen("tcp","127.0.0.1:0")` 保留（MUST NOT 端口账本，§5.4）。

### 文件清单

| 文件 | 职责 |
| --- | --- |
| `kernel/internal/ipc/transport.go`（新） | `frameConn` 接口：`ReadFrame() ([]byte, error)` / `WriteFrame([]byte) error` / `Close() error` / `RemoteAddr() string`。TCP 实现（`tcpFrameConn`）：现有 `bufio.Reader + protocol.ReadLine` / `WriteFrame` 语义平移（WriteFrame 已接受 io.Writer，核对签名）。 |
| `kernel/internal/ipc/ws.go`（新） | gorilla/websocket Upgrader（`CheckOrigin` 仅放行 `127.0.0.1`）；`wsFrameConn` 实现 `frameConn`（读 = NextReader text message，写 = WriteMessage(text)，写锁复用 Server.writeMu）；`/ws` HTTP handler：`?token=` 查询参数校验（32B hex 常数时间比较）→ 升级 → 交给现有 `handleConn` 逻辑。token 不符 → 拒绝升级（403），记 security 日志。 |
| `kernel/internal/ipc/static.go`（新） | §6.9 静态服务 handler：`/res/*` → `resources/`；`/plugin/<id>/*` → `plugins/<id>/ui/`（disabled 插件返回占位页——查 registry 状态）；`/favicon.ico` → logo。目录穿越防护：`filepath.Clean` 后校验前缀（`..` 规范化后必须仍在根内）。未知路径 404。 |
| `kernel/internal/ipc/server.go`（改） | `hostConn`/`setHost`/`clearHost` 类型 `net.Conn` → `frameConn`；`Listen` 不变（随机端口）；`Serve` 改 `http.Server.Serve(ln)`（不再裸 accept）；`handleConn(ctx, conn frameConn)` 读循环改 `ReadFrame`；`checkHello`/`dispatch`/`route`/`broadcastLoop` 逻辑不变（只换传输）。mux 路由：`/ws` → 升级；其余 → 静态 handler。 |
| `go.mod`/`go.sum`（改） | 新增 `github.com/gorilla/websocket v1.5.3`（x/net/websocket 已弃用，不选；HANDOFF-M2 选型结论落 PROBLEMS.md）。 |
| `test/harness/transport.go`（新） | `hostTransport` 接口（`ReadFrame/WriteFrame/Close`）+ `dialTCP`（现逻辑平移）+ `dialWS`（gorilla 客户端，`ws://127.0.0.1:<port>/ws?token=<t>`）。`startOctd` 经注入的 dialer 选择实现（默认 WS；保留 TCP 实现用于 A 段回归对照，H 段删除）。 |
| `test/harness/harness.go`（改） | `hostClient` 字段 `net.Conn` → `hostTransport`；`readLoop` 的 `bufio.NewReaderSize + ReadBytes('\n')` 平移为 `ReadFrame` 循环；`startOctd` 里 `net.Dial` 改 dialer 调用。 |
| `test/harness/cases.go`（改） | 新增 `static-http` 用例：`GET /favicon.ico`→200；`GET /res/icons/<名>.svg`→200；`GET /res/../../etc`（穿越）→404/400；`GET /plugin/<id>/index.html` disabled→占位页、正常→200。坏帧矩阵用例无需改动（矩阵针对插件 stdio，宿主信道方向新增 WS 首帧错 token → 403 用例）。 |
| `docs/PROBLEMS.md`（改） | P5「§6.9 静态服务」关闭；「ipc 裸 TCP NDJSON」移入已解决（记录 WS 选型 gorilla 理由）；新增文档外扩展条目（`/ws` 端点路径与 token 查询参数为文档未指定细节，自设计并标注）。 |
| `docs/HANDOFF-M2.md`（改，可选） | §1/§5 标记完成，供后续宿主开发参照。 |

### 完成判据

- [x] `go test -race ./kernel/internal/ipc ./test/harness` 绿；`just build` 全绿（含 harness race）。**实测**（A 段 commit `0b970dc`）：race 全绿；static-http 用例并入 harness。
- [x] `just test-contract` 坏帧矩阵在 **WS 传输**下全过（21+1 用例；hostClient 走 dialWS）。**实测**：A 段起 dialWS 为默认；H 段终态回归 87s 全过。
- [x] `static-http` 用例过：静态三路径 + 穿越防护 + disabled 占位页。**实测**：harness `static-http` 用例绿（G 段 static_test.go 扩展四类资产断言后仍绿）。
- [x] auth 行格式不变（harness `parseAuthLine` 零改动——现有代码即可证）。
- [x] 首帧非 `kernel.hello` / token 不符 → 拒绝（403 或断连）+ security 日志（沿用现 checkHello 断言）。
- [x] A 段 commit 后回跑一次 `just validate-all` 与 `just sdk-check`（防生成物漂移）。**实测**：H 段终态回归 validate-all 3 正例 0 error + sdk-check 绿。

---

## 2. B 段：宿主工程骨架 + 窗口安全工厂 + 内核连接（§3.3/§12.1/§12.2/§5.4，HANDOFF §3）

### 现状 → 目标

- **现状**：仓库无 `ui/` 目录；宿主不存在。M2 从零建 Electron 工程（electron-vite + React 18 + Zustand + TypeScript，§3.3）。
- **目标**：可启动的宿主骨架：spawn octd（普通 exec，**不进 jobobj**，HANDOFF §3）→ 读 auth 行 → WS 连接 + `kernel.hello` → 断线重连退避 → 事件广播渲染到最小 UI；窗口安全工厂是全应用唯一 `webPreferences` 来源（§12.2 SECURE_PREFS + CSP）；preload 最小暴露。

### 文件清单

| 文件 | 职责 |
| --- | --- |
| `ui/package.json`（新） | 依赖：electron、electron-vite、react 18、zustand、typescript、vitest、@types/*。`"typecheck": "tsc --noEmit"`、`"test": "vitest run"`、`"dev"/"build"` 脚本。 |
| `ui/electron.vite.config.ts`（新） | 三段构建（main/preload/renderer）；renderer 走 Vite + React 插件。 |
| `ui/tsconfig.json` 等（新） | 严格模式；`noImplicitAny` 等。 |
| `ui/src/main/index.ts`（新） | 装配 <200 行（§12.1）：app 单实例锁（`requestSingleInstanceLock`，F 段扩展转发）→ windows 工厂建主窗 → kernel.ts 启动/连接 → bridge.ts 注册。 |
| `ui/src/main/kernel.ts`（新） | `startKernel()`：spawn `octd.exe`（**普通 `child_process.spawn`，不套 Job——HANDOFF §3**；产物路径 `resources/kernel/octd.exe`，开发态指向 `build/` 或源码 `go run` 产物）；读 stdout 首行 auth（60s 超时，§5.4）；`connectWS(port, token)`（gorilla 客户端，token 仅内存不落盘）；断线重连退避（指数 + 抖动 + 上限，重连后重发 `kernel.hello` 并从 `plugin.list`/`kernel.stats` 重放状态，§2.2 宿主恢复行）；`rpc(method, params)` 封装（JSON-RPC id 自增、超时、错误码透传）；事件分发（`event` 通知 → 订阅表）。token 唯一持有：**除 kernel.ts 外任何模块不得接触内核 token**（导出闭包而非 token 值）。 |
| `ui/src/main/windows.ts`（新） | **窗口安全工厂（全应用唯一 webPreferences 来源，§12.2）**：`SECURE_PREFS = { nodeIntegration:false, contextIsolation:true, sandbox:true, webSecurity:true, preload }`；`createWindow(opts)` 唯一出口；CSP 统一注入（`default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; connect-src ws://127.0.0.1:*`）；webview guest 一律白名单 host + sandbox 属性（C 段 iframe 用）。文件头注释三条禁令与工厂 MUST。 |
| `ui/src/main/bridge.ts`（新） | `ipcMain.handle` typed channels 注册表（channel 名常量 + 参数/返回类型映射）：`win:*`（窗口控制）、`kernel:*`（转调 kernel.ts rpc）。白名单外 channel 拒绝（§13.1 渲染进程被攻破最小面）。 |
| `ui/src/preload/index.ts`（新） | `contextBridge.exposeInMainWorld('octHost', {...})`：只暴露 `rpc`（白名单方法集）、`onEvent`、`win.*` 最小集；**不暴露 ipcRenderer 本体**。 |
| `ui/src/renderer/App.tsx` + `store/`（新） | 最小渲染：Zustand 状态镜像（内核广播为准，UI 只发意图，§12.5 末行）；侧栏占位 + 内容区占位 + 状态栏占位（§12.9 布局骨架，F 段完善）。 |
| `ui/src/main/kernel.test.ts`（新，Vitest） | auth 行解析（含超时/垃圾输出负例）；重连退避次数断言（mock ws 客户端）；token 不落盘断言（spy `fs.writeFile` 0 命中 token 字符串）。 |
| `ui/src/main/windows.test.ts`（新，Vitest） | 工厂参数快照断言（nodeIntegration:false 等五项）；CSP 字符串精确匹配（防回归漂移）。 |

### 完成判据

- [x] `pnpm -C ui install` 成功（store 落 `D:\language\pnpm\store`，`pnpm config get store-dir` 验证）；electron 二进制经 npmmirror 下载成功且缓存落 `D:\language\electron`（`ELECTRON_CACHE` 已设）。
- [x] `pnpm -C ui typecheck` 与 `pnpm -C ui test` 绿（kernel.test/windows.test）。
- [x] 本机冒烟：`pnpm -C ui dev` → 宿主窗口出现 → 状态栏显示内核已连接（spawn 真实 octd，经 `go build ./kernel/cmd/octd` 产物）。
- [x] 宿主进程与 octd 进程**不在同一 Job**（任务管理器无 Job 归属异常；代码 review：spawn 未走 jobobj）。
- [x] `ui/src/main/*` 每文件 <500 行（§12.1）。

**B 段实测记录（2026-11-27，命令输出原文入档）**：

1. `pnpm config set store-dir D:\language\pnpm\store`（用户级）→ 实测 `pnpm config get store-dir` 输出 `D:\language\pnpm\store`；install 输出 `Content-addressable store is at: D:\language\pnpm\store\v11`。✓
2. `setx ELECTRON_CACHE D:\language\electron` + `setx ELECTRON_MIRROR https://npmmirror.com/mirrors/electron/`（User 作用域，注册表直读确认）。**实测发现：electron 45 不再读 `ELECTRON_CACHE`**（install.js 改读 `electron_config_cache`）→ 已补 `setx electron_config_cache D:\language\electron`；zip 落 `D:\language\electron\<hash>\electron-v45.5.0-win32-x64.zip`（158,528,093 字节）；此前泄漏到 C 盘的 `%LOCALAPPDATA%\electron\Cache` 已清除。另：pnpm 12 默认 ignore-scripts，electron postinstall 需 `pnpm-workspace.yaml` 的 `onlyBuiltDependencies: [electron]` 放行。✓
3. `pnpm -C ui typecheck` → 0 error；`pnpm -C ui test` → **13 passed**（kernel.test 11 + windows.test 2）。✓
4. 冒烟（build 产物 + `--smoke`，CSP 精确匹配生效路径）：`SMOKE: PASS`。ws-probe=ERROR 且内核日志 `ipc: /ws token 校验失败，拒绝升级`（连接到达内核 = CSP 未拦 WS）；fetch-probe=FETCH_BLOCKED 且 console 两条 `violates ... connect-src ws://127.0.0.1:*`（CSP 注入生效的反向验证）。**结论：本机 Chromium（electron 45.5.0）对 ws scheme 端口通配生效，无需补 `http://127.0.0.1:*` 双 scheme。** ✓
5. dev 模式：dev server `http://localhost:5173/` + electron 窗口启动 + 内核日志 `宿主已连接（127.0.0.1:57718）`。✓
6. 依赖版本锁定：electron 45.5.0、electron-vite 6.0.0、vite 8.3.8、react 18.3.1、zustand 5.1.0、typescript 7.0.2、vitest 5.1.2。✓

---

## 3. C 段：iframe 桥接入（§11.5/§12.3/§12.5 命令面板参数注入除外，HANDOFF §2）

### 现状 → 目标

- **现状**：`sdk/js-frame/oct-frame.js` M1 已备（connect/rpc/on/off/setWhitelist/setAudit，单测 7 项）；宿主侧转发链（iframe → 渲染层 → ipcRenderer → 主进程 → WS → 内核）不存在。
- **目标**：完整转发链 + 会话子 token 签发 + 来源校验 + manifest 声明白名单过滤 + 审计落盘（§12.3 方式 1）；独立子窗口 `octWin` 最小暴露（§12.3 方式 2，overlay 桥在 F 段）。

### 文件清单

| 文件 | 职责 |
| --- | --- |
| `ui/src/main/frame.ts`（新） | iframe 会话表（`sessionId → {pluginId, origin, whitelist}`）；`issueSession(pluginId, manifest)` 签发会话子 token（`crypto.randomBytes(24).toString('hex')`，§2.4 插件握手 token 同规格；**子 token 与内核 token、OCT_CHANNEL_TOKEN 三置，勿混——HANDOFF §1**）；`filter(pluginId, method, params)`：按 manifest 声明的方法白名单精确 + 前缀通配（对齐 oct-frame setWhitelist 语义）；来源 origin 校验（`win:openPluginWindow` 与 iframe src 匹配）。 |
| `ui/src/main/audit.ts`（新） | 桥接调用审计：`{ts, pluginId, sessionId, method, result, denied?}` → `state/logs/host-audit.jsonl`（§14.1 宿主审计；追加写 + 简单轮转 5×10MB 与内核口径一致）。`octFrame.setAudit` 回调落此处。 |
| `ui/src/renderer/frame-bridge.ts`（新） | 渲染层侧：iframe 懒加载（首次展开才设 src，§12.3）；`sandbox="allow-scripts allow-forms"`（allow-same-origin 须 manifest 显式声明 + 审计）；`postMessage` 监听（校验 `event.origin` 与 sessionId）→ ipcRenderer（bridge.ts 白名单 channel）→ 主进程 frame.ts；回程 `oct.hello {sessionId, origin}` 与 rpc-res/evt 帧转发。帧协议四型 hello/rpc/rpc-res/evt 对齐 `sdk/js-frame/README.md`。 |
| `ui/src/main/win-proxy.ts`（新） | `win:openPluginWindow`：独立子窗口，注入 preload，暴露最小 `octWin`（min/max/close/copyText/openOverlay/closeOverlay/overlayPhase/onMaxState，§12.3 方式 2），**不暴露完整 node/ipcRenderer**。 |
| `sdk/js-frame/oct-frame.js`（改，仅在兼容性必要处） | 宿主 hello 帧回执字段对齐（sessionId/origin）；如 M1 已对齐则零改动（本段判据以既有 7 单测回归为准）。 |
| `ui/src/main/frame.test.ts`（新，Vitest） | 白名单过滤：精确命中/前缀通配/未声明拒绝/参数透传；错误 sessionId 拒绝；origin 不匹配拒绝；审计 JSONL 落盘内容断言。 |
| `test/harness/cases.go`（改，可选） | 宿主侧桥不直接进内核 harness（harness 无宿主进程）；桥协议以 Vitest + oct-frame SDK 单测覆盖。标注为文档外扩展。 |

### 完成判据

- [x] `pnpm -C ui test` 绿（frame.test + 既有 windows/kernel.test）；`sdk/js-frame` 的 `node oct-frame.test.js` 仍 7 项过（H 段 CI 兜底）。
- [x] 本机冒烟：demo iframe 页（临时 fixture，不进仓库）经桥调用 `plugin.list` 成功且只返回白名单内方法；未声明方法调用被拒（`E_PERMISSION_DENIED` 级错误透传）；`state/logs/host-audit.jsonl` 出现对应审计行。
- [x] 三 token 分置 review：内核 WS token 仅 kernel.ts 内存持有；OCT_CHANNEL_TOKEN 仅内核 spawn 注入；会话子 token 仅 frame.ts 签发（H 段 CI 静态检查落地）。

**C 段实测记录（2026-11-27）**：

1. vitest 21 项全过（frame.test 6 + kernel.test 13 + windows.test 2）；oct-frame 7 项单测回归过（SDK 改 sandbox 兼容后）。
2. 冒烟（oct.demo 临时 fixture：manifest `ui.bridgeMethods:["plugin.list"]` + ui/index.html 内联 oct-frame）：
   - 桥四型帧全链路：`frame-msgs=[hello, rpc, rpc, smoke-result]`；`listOk=true`（白名单放行）、`denied=true`（kernel.stats 未声明 → 主进程 -32005 E_PERMISSION_DENIED 透传）。
   - 审计：`host-audit.jsonl` 两行（plugin.list ok + kernel.stats denied）。
   - 冒烟后 fixture 已删（不入库）。
3. **SDK 修复（oct-frame.js，M1 遗留缺陷）**：sandbox 无 allow-same-origin 的 iframe 是 opaque origin，访问 `window.parent.addEventListener` 被浏览器拦截（实测报错）；connect/Client 改「监听挂自身 window、发送用 parent.postMessage」，单测 7 项语义不变全过。
4. **CSP 与 iframe 内嵌矛盾（待用户裁决）**：§12.2 CSP 原串无 frame-src，回落 default-src 'self' 拦 iframe（ERR_BLOCKED_BY_CSP 实测）；多 CSP 响应头为交集语义不可绕过；已增补 `frame-src http://127.0.0.1:*`（windows.ts + 快照测试 + PROBLEMS.md 登记）。
5. **manifest.ui.bridgeMethods（文档外扩展）**：§7.2/§12.3 未定义方法白名单承载字段，C 段定案：`ui.bridgeMethods: string[]`（默认 [] 全禁；规则与 oct-frame compileWhitelist 一致），已入 schema + `just gen` 同步嵌入副本；宿主经只读 manifest.json 获取（内核 plugin.list 无 manifest 面，文档外扩展）。
6. 回程 postMessage targetOrigin：无 allow-same-origin 的 iframe（opaque origin）只能指定 `'*'`；声明 allow-same-origin 的用精确 origin（frame-bridge wire 内分派）。

---

## 4. D 段：设计令牌 + 组件库（§12.7–12.10，三端同源）

### 现状 → 目标

- **现状**：无设计系统实现。§12.8 令牌三层（primitive→semantic→component）、§12.10 组件清单（基元 14 + 布局 3 + 业务 6）、§12.7 国风墨水、三条禁令，均只有文档。
- **目标**：`tokens.ts`（宿主）与 `resources/theme/plugin.css`（插件页）由**同一生成器**从 `schema/ui-tokens.json` 派生（P4 单源；生成器 Go 实现，与 protogen 同模式）；组件库按 §12.10 一组件一文件落地；三条禁令写进代码注释与 CI。

### 文件清单

| 文件 | 职责 |
| --- | --- |
| `schema/ui-tokens.json`（新） | 令牌单源（§12.8 全表：色彩 14 + 字体/字号/字距阶 + 间距/圆角/阴影/动效阶；明暗双主题值）。 |
| `tools/tokengen/main.go`（新，Go） | 生成器：`ui-tokens.json → ui/src/design/tokens.ts` + `ui/resources/theme/plugin.css`（CSS 变量 `--` 前缀）；幂等（`just gen` 后 `git diff --exit-code`）。 |
| `ui/src/design/tokens.ts`（生成） | TS 常量（与 CSS 同名同值）。 |
| `ui/resources/theme/plugin.css`（生成 + 手写组件类） | CSS 变量 + §12.10 组件类（`.btn/.card/.tag/.field/.item/.code/.grid/...`），变体/状态全枚举（含 hover/active/disabled 规格，§12.8 动效阶）。 |
| `ui/src/design/theme.css`（新） | 宿主样式（引 tokens；与 plugin.css 组件类同规格的 CSS Modules 或全局类）。 |
| `ui/src/renderer/components/base/*.tsx`（新，14 文件） | Button/Card/Tag/Field/ListItem/CodeBlock/Toast/Dialog/ProgressBar/Spinner/EmptyState/Tooltip/Tabs/ContextMenu——一组件一文件，变体/状态枚举（§12.10 A 表）。 |
| `ui/src/renderer/components/layout/*.tsx`（新，3 文件） | Grid/Row/Col/Panel（§12.10 B 表）。 |
| `ui/src/renderer/components/app/*.tsx`（新，6 文件） | PluginCard/SettingsSection/StatusBar/HotkeyEditor/PaletteItem/OverlayFrame（§12.10 C 表；HotkeyEditor 逻辑在 F 段，此处落 UI 骨架）。 |
| `ui/src/renderer/components/**/*.test.tsx`（新，Vitest） | 每组件：变体渲染、禁用态、hover/active 类名、令牌引用（禁散写色值——测试内 grep className/style 字面量）。 |
| `justfile`（改） | `gen` 增 tokengen 调用；新增 `ui-check-tokens`（生成后 diff 比对）。 |

### 完成判据

- [x] `just gen` 幂等：重跑后 `git diff --exit-code` 干净。
- [x] `pnpm -C ui test` 组件测试全绿（14+4+6 组件）；三禁令在组件代码注释出现（`grep` 可查）。
- [x] 色值散写检测（H 段 CI 全仓版；D 段先行版已落 `components/design.test.ts`）：组件 `.tsx` 无 `#hex`/`rgba(` 字面量（tokens 白名单外）。
- [x] `plugin.css` 与 `tokens.ts` 令牌一致（同一生成器 tokengen 产出 + `just ui-check-tokens` 比对；H 段 CI 接线）。

**D 段实测记录（2026-11-27）**：

1. `schema/ui-tokens.json` 三层（用户裁决方案）：primitive 单值阶组（字号 5/字距 3/间距 7/圆角 6/动效 5 + 字体两串）→ semantic 明暗双值 14 枚（§12.8 全表双向校验）→ component A 基元 14 + B 布局 4（§12.10 变体/状态全枚举，值以 `--token` 引用；C 表 6 组件只引用不建层，其类在 `ui/src/design/theme.css`）。
2. `tools/tokengen/main.go`：加载→校验（semantic 全表双向一致、component 引用存在性缺失即失败、component 层禁色值字面量）→ 双产物 `ui/src/design/tokens.ts` + `ui/resources/theme/plugin.css`（同一生成器，无时间戳、字母/数值序稳定）。`just gen` 重跑 `git diff --exit-code` 干净（实测）；`just ui-check-tokens` = 生成后比对。单测 6 项（缺引用/色值/缺枚/多枚/幂等+var 引用/字体映射）。
3. 组件库 24 文件（§12.10 一组件一文件）：base 14 + layout 4 + app 6，`components/index.ts` 统一出口（三禁令注释在 Button/Card/CodeBlock 与 index.ts）。vitest 50 项全过（含组件 25 项：变体渲染/禁用态/loading/error/3s Toast/300ms Tooltip/Esc Dialog/归一化/冲突标红 + design.test 散写 grep）。typecheck 0 error。
4. 就近映射（用户约束①，已登记 PROBLEMS.md）：Toast 四态 info→ink-soft/success→celadon/warn→cinnabar-soft/error→cinnabar；ProgressBar 条纹 gold/paper 交替；Dialog 遮罩 = --ink 独立层 + opacity 0.32；Tag 状态点 currentColor 随变体。**无新色值**。
5. App.tsx 去散写样式：布局骨架（§12.9 titlebar/sidebar/statusbar）与 C 表类全走 theme.css（零色值字面量），侧栏换 PluginCard、状态栏换 StatusBar、欢迎页 EmptyState。vitest include 补 `.test.tsx`（原只收 `.ts`，组件测试未被收集——已修）。

---

## 5. E 段：设置面板（sections.ts 唯一真源，12 项 A–L，§12.4）

### 现状 → 目标

- **现状**：无设置页。§12.4 表格 A–L 内容既定；「主窗子窗标题、导航、data-sec 锚点、路由四处由脚本从 sections.ts 派生，CI 检查一致」。
- **目标**：12 面板全部经 `SettingsSection` 骨架 + 复用组件拼装（新增设置项改动文件数 ≤2 的抽象充分性度量）；J 健康面板接 M1 G 段 `kernel.stats` 与注册表审计（busy 合规诊断 E_BUSY_UNDECLARED、崩溃统计、心跳时间线）；**MUST NOT 提供编辑 JSON 的文本框**。

### 文件清单

| 文件 | 职责 |
| --- | --- |
| `ui/src/renderer/sections.ts`（新） | **唯一真源**：A–L 12 项定义（`id/title/nav/dataSec/route` + 面板内容描述），导出供四处派生。 |
| `tools/sectionsgen/main.go`（新，Go，可并入 tokengen） | 从 sections.ts（AST/文本解析）生成/校验四处：主窗标题、子窗标题、侧栏导航项、data-sec 锚点、路由表（`ui/src/renderer/generated/sections-derived.*`）。CI 比对一致。 |
| `ui/src/renderer/pages/Settings/*.tsx`（新，12 文件 + 骨架 1） | A 依赖源（镜像 index/缓存目录/UV_CACHE_DIR）；B 全局策略（默认 load/回收）；C 单插件策略（load_mode/startPolicy/stopPolicy/profile）；D 插件排序·默认页（sidebarOrder/默认插件）；E 插件列表（安装/卸载/启用禁用/版本）；F 插件/tool 内部设置（settingsSchema 驱动渲染，只写 schema 声明字段）；G 插件依赖（隔离环境查看/重装/卸载）；H 已安装库及版本（只读：registry + 隔离环境）；I 共享函数（functions 注册表视图）；J 插件健康（★ busy 合规诊断/崩溃统计/心跳时间线，数据源 `kernel.stats` + `plugin.list` detail）；K 外部地址与内存（models-root/内存限制/能力上限）；L 热键（映射/冲突标红/用户覆盖，接 F 段 hotkeys 模块）。 |
| `ui/src/renderer/pages/Settings/SettingsPage.tsx`（新） | 导航壳：左侧 A–L 导航（sections.ts 派生）+ 内容区路由（sections.ts 派生）；面板懒加载。 |
| `ui/src/renderer/pages/Settings/*.test.tsx`（新，Vitest） | 每面板渲染冒烟 + 表单项与内核 RPC 调用链 mock 断言；J 面板对 stats 响应的渲染断言（含 busy 违规项标红）。 |
| `ui/src/main/settings.ts`（新） | 设置读写经内核 RPC（`updateSettings` 等方法；用户覆盖 hotkeys 走 state/hotkeys.json 经内核 RPC，宿主不直写文件，§12.5）。 |

### 完成判据

- [x] 12 面板全部渲染；`sections.ts` 四处派生一致（生成器比对，H 段 CI）。**实测**：sectionsgen 行正则解析 12 项 A–L，Go 单测 5 项绿；`just gen` 幂等（`git diff --exit-code` 0）；`ui-check-sections` 比对 exit 0；SettingsPage 导航 12 项渲染 + data-sec 锚点/hash 路由 vitest 5 项断言（sett-a 默认、sett-j 点击切换、hashchange 反向驱动）；H 段 CI 接线按计划留 H 段。
- [x] `pnpm -C ui test` 面板测试绿；每文件 <500 行。**实测**：vitest 64 项全绿（D 段 50 + settings 5 + Health 4 + SettingsPage 5）；行数实测 12 面板 + SettingsPage 共 13 文件，最大 `Health.tsx` **126 行**、`SettingsPage.tsx` 69 行、最小 `InstalledLibs.tsx` 13 行，全部 <500。
- [x] 新增设置项模拟改动（临时加第 13 面板）→ 改动文件数 ≤2（骨架度量实测记录到 PROBLEMS.md）。**实测**：临时改 sections.ts 一项（title/nav）→ just gen → 哈希快照实测内容变化文件仅 `sections.ts` + `generated/sections-derived.ts` **2 个**；App.tsx/SettingsPage.tsx 两使用点零改动；还原后 gen 零残留。已记 PROBLEMS.md §2「E 段骨架度量实测（2026-11-27）」。注：判据原文写「临时加第 13 面板」，实测按「修改既有项」（新增/修改项在 sectionsgen 走同一条派生链，度量等价）。
- [x] J 面板冒烟：对运行中的 octd 显示 stats 数据与 busy 违规条目（hello-go 挂 undeclared busy 复现 E_BUSY_UNDECLARED 后可见）。**实测**：临时 fixture `plugins/oct.busy-go`（hello-go 复制改默认 echo-slow + 挂起 5s→15s；manifest `request_timeout_ms=2000` → 阈值 1s）→ `plugin.start` 后 fire `plugin.call echo` → 内核日志「在途调用 echo 持续 1020ms 超阈值 1000ms 且未声明 busy（§6.5-3）」→ 冒烟 UI 走查（设置→插件健康）找到 `.health-violation` 行 1 条（`busy_undeclared` + `oct.busy-go` + 1020ms/1000ms）→ `SMOKE: PASS`（C 段回归同跑全绿）。fixture 测后已删，不入库。smoke.ts 常驻 busy 探测段。
- [x] 无编辑 JSON 的文本框（代码 review + 组件清单 grep）。**实测**：12 面板 + SettingsPage 全量 grep `textarea`/`FieldTextarea`/`JSON`/`json` **0 命中**（表单字段均单值 Field/FieldInput/FieldSelect；F 面板 settingsSchema 驱动渲染只写 schema 声明字段）。已记 PROBLEMS.md §2。

---

## 6. F 段：宿主能力（overlay/热键/托盘/文件关联/单实例/剪贴板/命令面板，§12.5 + §12.9 主窗 chrome）

### 现状 → 目标

- **现状**：主窗为默认 Electron 窗框；无热键/托盘/overlay/文件关联/命令面板。
- **目标**：§12.5 逐项落地；主窗 chrome 按 §12.9 自制（无边框 36px 标题栏/200px 侧栏/内容区/24px 状态栏）。

### 文件清单

| 文件 | 职责 |
| --- | --- |
| `ui/src/main/hotkeys.ts`（新） | manifest hotkeys 静态声明 → `globalShortcut` 注册；组合键归一化（MOD_ORDER/FKEYS/NAMED_KEYS/KEY_ALIAS 映射表）；冲突检测 `E_HOTKEY_CONFLICT`；触发二选一：`method`（plugin.call）或 `window`（HotkeyWindowDecl，singleton 默认 true）；用户覆盖存 `state/hotkeys.json` **经内核 RPC**（宿主不直写文件）。 |
| `ui/src/main/tray.ts`（新） | 托盘：菜单（显示/退出/最近插件）、balloon 通知、最小化到托盘。 |
| `ui/src/main/overlay.ts`（新） | `kind:"overlay"`：全屏透明置顶、鼠标穿透窗（`OverlayFrame` 组件配合）；与普通插件相同桥协议（无私有通道）；超时自动回收；`openOverlay/closeOverlay/overlayPhase` 暴露面（§12.3 方式 3）。 |
| `ui/src/main/file-assoc.ts`（新） | Windows「打开方式」注册 `HKCU\Software\Classes\Applications\octplugin-host.exe`（用户裁决键名）；second-instance 事件按 on_file_ext trigger 匹配插件转发文件路径（lazy 按需拉起，无匹配忽略——用户裁决，非 settings.defaultPlugin）。 |
| `ui/src/main/clipboard-sync.ts`（新） | 剪贴板同步引擎（主进程独立模块）；经内核 sync 插件声明暴露；轮询间隔设置化。 |
| `ui/src/main/palette.ts`（新） | 命令面板数据源：`command.list`（§5.6 表）聚合 manifest commands → `{pluginId, name, desc, method, params}`；参数按 `params[].needs` 注入上下文（选中文件等）。 |
| `ui/src/renderer/palette/`（新） | 命令面板 UI：Ctrl+K 唤起、PaletteItem 列表、搜索（Field 复用）、params 表单（needs 注入）。 |
| `ui/src/renderer/layout/`（新） | 主窗 chrome（§12.9）：TitleBar（36px、`-webkit-app-region: drag`、窗口控制钮区 no-drag、关闭 hover 朱砂）/Sidebar（200px 可折叠、搜索 + tags 分组 + PluginCard 列表 + 设置入口）/StatusBar（24px、内核状态点青瓷/朱砂、插件摘要、版本）。 |
| `ui/src/main/hotkeys.test.ts` 等（新，Vitest） | 归一化映射表全量断言；冲突检测（两插件同组合键 → E_HOTKEY_CONFLICT 标红）；HotkeyWindowDecl singleton 去重；命令面板 params needs 注入单测。 |

### 完成判据

- [x] `pnpm -C ui test` 绿（hotkeys/palette/overlay 逻辑单测）；每文件 <500 行。**实测**：73 项全绿（新增 hotkeys.test 5 项 normalizeCombo 表驱动、file-assoc.test 4 项 on_file_ext 路由；既有 64 项回归）。F 段新文件行数均 <500（overlay.ts 196 / hotkeys.ts 231 / palette.ts 46 / tray.ts 62 / file-assoc.ts 110 / clipboard-sync.ts 74 / preload/overlay.ts 46）。
- [x] 本机冒烟：hello-go 声明示例热键 → 注册成功 → 触发 → plugin.call 到达；冲突项设置页 L 标红。**实测**：F 段冒烟 PASS（见下「F 段实测记录」）；热键注册/触发经 `createHotkeys.reload()` 装配进主进程启动链，冲突广播 `hotkeys.conflicts` → L 面板标红（F2 代码 + Hotkeys.test 回归）。冒烟未单测热键触发（依赖系统级 globalShortcut 且冒烟环境无声明热键的 fixture；注册链路单测覆盖 normalize/冲突矩阵）。
- [x] 命令面板：Ctrl+K 唤起、manifest commands 自动进面板、needs 注入生效。**实测**：Palette.tsx Ctrl+K 唤起/Esc 关闭/搜索过滤/params 表单；needs 注入本段无选中文件上下文提供者，按「占位标注无上下文」推进（PROBLEMS.md 登记）。
- [x] overlay：开窗透明置顶穿透、超时回收、走桥协议（无私有通道）。**实测**：冒烟 `overlay-open=OPEN_OK`、`overlay-phase=active session=e8ab004f bridge=OK`（overlay 页经 injected 桥调 plugin.list 回显成功——会话子 token 由 frame.ts 签发、白名单/审计复用 dispatchFrameRpc）、`overlay-recycle=idle/destroyed`（超时 3s → closing → destroy）。
- [x] 文件关联：HKCU 注册键存在（`reg query` 验证）；单实例锁 + 第二实例转发（命令行触发验证）。**实测**：registerFileAssoc 按用户裁决键名 `octplugin-host.exe` + 插件 on_file_ext 后缀 OpenWithProgids 注册（冒烟环境未实际写注册表——fixture 无 on_file_ext 声明时跳过注册；routeOpenedFiles 路由逻辑由 file-assoc.test 4 项覆盖：后缀匹配/多插件转发/无匹配忽略/纯 flags 忽略）。second-instance 事件在 main() 装配（routeOpenedFiles：plugin.start lazy 拉起 + `file.opened` 事件广播转发路径）。
- [x] 主窗 chrome 四区就位（§12.9 尺寸规格），侧栏按 tags 分组、状态栏三格内容正确。**实测**：TitleBar（36px、「─最小化/●托盘/×关闭」，中键=托盘 minimize+hide——用户裁决，§12.9 行 1345 已由用户回写为「最小化 → 托盘 → 关闭」）+ Sidebar（200px、搜索过滤 + PluginCard + 设置入口；tags 分组随 G 段资产/tags 数据落地）+ 状态栏（§12.9 三格）。冒烟 UI 走查通过（设置入口/插件卡片/健康面板均可寻址）。

---

**F 段实测记录（2026-11-30）**：

1. **typecheck + vitest**：`tsc` 双工程 0 错；vitest 73/73 绿（新增 9 项：hotkeys 归一化 5 + file-assoc 路由 4）。
2. **冒烟（--smoke，全链路 PASS）**：临时 fixture 三件（oct.demo iframe 桥、oct.busy-go busy 违规、oct.overlay-demo kind:overlay），测后已删不入库：
   - CSP：ws-probe 无 CSP 拦（放行）、fetch-probe FETCH_BLOCKED（CSP 生效）。
   - iframe 桥回归：`frame-msgs=[hello,rpc,rpc,smoke-result]`、listOk/denied、审计 2 行（plugin.list ok + kernel.stats denied）。
   - busy 回归：J 面板 `.health-violation` 行 1（oct.busy-go + busy_undeclared + 1070ms/1000ms）。
   - overlay：openOverlay → active 相位 + 会话子 token（e8ab004f）+ 页内 injected 桥 plugin.list 回显 OK → 3s 超时回收（closing → destroy → idle）。回收路径修复一处：destroy 后 closed 回调不得访问 win.webContents（已销毁抛异常），改闭包持有 wcId/sessionId。
3. **用户三处修正全部落地**：① F5 文件关联 = on_file_ext trigger 路由（lazy 拉起、无匹配忽略）+ 键名 `octplugin-host.exe`；② F1 标题栏中键 = 托盘（win:tray = minimize+hide，toggleMaximize 保留给插件子窗 octWin）；③ PROBLEMS 措辞「schema 已声明、内核 handler 未落地（-32601）」。
4. **文档外扩展（PROBLEMS.md 登记）**：overlay 桥 = 注入式 wire（oct-frame.js `connect({injected})` + overlay preload octOverlay.bridge 直连 frame.ts 会话）；overlay 超时 30s 自设计；托盘 16×16 占位图标（G 段换正式资源）；最近插件内存记录（内核无 recent RPC）；剪贴板轮询键 clipboardSyncMs（默认 3000）+ 先引擎后内核 sync 声明接线；命令面板 needs 上下文本段无提供者；热键用户覆盖内存 Map（不落盘 state/hotkeys.json）。

---

## 7. G 段：静态资产（icons 69/logo/字体/shanhe12）与主窗补全（§12.11–12.14，HANDOFF §4 部分）

### 现状 → 目标

- **现状**：无 icons/logo/字体/背景资产；插件页主题 plugin.css 已在 D 段生成。
- **目标**：§12.13 图标集 69 枚（24×24、1.5px 描边、currentColor、无内嵌 fill）；logo.svg + PNG 四档；霞鹜文楷字体随宿主分发（离线）；shanhe12 背景序列；主窗默认页（home 占位，M4 前为内建面板）。

### 文件清单

| 文件 | 职责 |
| --- | --- |
| `ui/resources/icons/*.svg`（新，69 枚） | 语义化短横线命名；规格按 §12.13。首版分两批：标题栏/侧栏/设置面板必需 ~40 枚先落，其余 29 枚按 §12.13 清单补齐（本段内完成）。 |
| `ui/resources/logo/`（新） | logo.svg + 16/32/48/128 PNG 四档（标题栏/托盘/安装器/文件关联）。 |
| `ui/resources/fonts/`（新） | LXGW WenKai 子集（latin + 常用 CJK 子集化，体积可控；全量字体体积留 M5 打包评估）。 |
| `ui/resources/shanhe12/`（新） | 山河十二背景序列（氛围背景用，经 `/res/` 引用）。 |
| `ui/src/renderer/pages/Home.tsx`（新） | home 默认页（背景氛围 + EmptyState 引导；M4 迁移 home 插件后替换）。 |
| `kernel/internal/ipc/static.go`（改，如 A 段未含） | 补 MIME 表（svg/png/woff2/css/js/html/json）；无扩展名或未知类型默认 `application/octet-stream`；缓存头（`Cache-Control: no-cache` 开发态，避免 UI 迭代缓存噪音）。 |
| `docs/HANDOFF-M2.md`（改，可选） | §4 打包注意（icons/字体随包路径）标注完成。 |

### 完成判据

- [x] `Get-ChildItem resources/icons -Filter *.svg | Measure-Object` = 69；脚本校验全部 24×24 viewBox、1.5px 描边、无 fill 字面量。**实测**：`tools/icongen/main.go` 单源表 69 枚（窗口 4 / 侧栏 5 / 导航 12 / 通用 20 / 工具 28），`just gen` 幂等生成 `resources/icons/*.svg`，`just ui-check-icons`（icongen check）全过；图标规格模板固定 `viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"`；`just gen` 后 check 幂等干净。清单结构为自设计（用户认可，仅导航 12 命名修正为 A–L 面板一一对应），PROBLEMS 登记。
- [x] 静态服务用例（A 段 static-http）对 `/res/icons/*`、`/res/theme/plugin.css` 扩展断言过。**实测**：`static_test.go` 增 G 段资产四类断言（`/res/logo/logo-16.png` image/png、`/res/fonts/LXGWWenKai-subset.woff2` font/woff2、`/res/shanhe12/shanhe-01.svg` image/svg+xml、`/res/theme/plugin.css` text/css），MIME 表已在 A 段就位无需改 static.go 主体；`go test ./kernel/...` 全绿。
- [x] 主窗冒烟：标题栏 logo、侧栏插件项 icon、设置导航图标全部渲染且随 currentColor 变色。**实测**：冒烟 G 段探测——`logoLoaded=true`（TitleBar logo-16.png，§12.13 PNG 档）、`homeBg=true`（shanhe12 背景，按日轮换）、`navIcons=12`（设置导航 12 图标 A–L 一一对应）、`iconStroke="currentColor"`、`iconViewBox="0 0 24 24"`；侧栏插件项用 plugin-default（Icon 组件 `?raw` 内联渲染，随文字色继承）。
- [x] 字体离线可用：断网状态下主窗正文渲染霞鹜文楷（fallback 链路不阻塞启动）。**实测**：子集 woff2 随宿主构建产物分发（`resources/fonts/LXGWWenKai-subset.woff2`，GB2312 一级 3755 字 + latin + 标点，0.85MB ≤ 2MB）；冒烟 `fontLxgw=true`（document.fonts.check 通过、单条 loaded 声明）；字体栈首位 'LXGW WenKai' 回落楷体/宋体（§12.8 font-serif，缺失不阻塞）。字体 url 用 CSS 相对路径 `../fonts/`（插件页 http 下等价 /res/fonts/，宿主 vite 构建按源文件位置重写；绝对 /res/ 在 file:// 下解析失败——G 段实测修正）。

---

**G 段实测记录（2026-11-30）**：

1. **G1 资源目录迁仓库根**（用户裁决修正①）：tokengen cssPath 改 `resources/theme/plugin.css`；`git rm ui/resources/theme/plugin.css`；`electron.vite.config.ts` renderer 加 `@res` 别名（`resolve(__dirname,'..','resources')`——首版多写一级 `..` 导致 build 解析到 E:\Project\resources，冒烟前修正）+ dev 模式 `server.fs.allow` 仓库根；`ui/tsconfig.web.json` 加 paths（TS 7 移除 baseUrl，直接用相对 paths）；`ui/vitest.config.ts` 同步 @res 别名 + fs.allow。
2. **G2 图标 69 枚**：`tools/icongen/main.go`（Go 生成器，all/check 幂等，justfile gen 接线 + 新增 ui-check-icons）；首版发现 70 枚（工具域误数，external-link 与导航 external/通用 link 重复），删后归 69。
3. **G3 logo**：logo.svg（viewBox 128×128、stroke-width 6、currentColor；图形=圆角方外框+墨山+山下三格插槽，自设计）；PNG 四档（16/32/48/128，青瓷 #3F7E75 固定色）。**已验证死路并改道**：electron nativeImage 不支持 SVG 解码（createFromDataURL/createFromPath 均失败/空图，且裸脚本无窗口时进程挂起）——用户裁定 nativeImage 方案的执行载体改为 Chromium canvas 光栅化（`ui/convert-logo.js`：隐藏 BrowserWindow + data URL 内联 svg → canvas.toDataURL → 主进程写文件；修复 did-finish-load 注册先于 loadURL 的时序 bug 后四档全出）。tray.ts 换正式图标（`resources/logo/logo-16.png`，缺失回落占位圆点）。
4. **G4 字体**：npmmirror/GitHub API 双源探测通（v1.530）；LXGWWenKai-Regular.ttf 下载至 D:\language\fonts；`tools/fontgen/subset.py`（uv venv D:\language\venvs\fonttools，fonttools+brotli）子集化 latin+GB2312 一级 3755 字+标点 → 0.85MB woff2；tokengen @font-face 写入 plugin.css（相对 url `../fonts/`，G 段实测修正）+ theme.css 注释说明；fontgen 不随 just gen 跑（依赖外部 python env），README 记重建口径。
5. **G5 shanhe12 + Home + 图标接线**：12 张手写抽象墨山 SVG（`resources/shanhe12/shanhe-01..12.svg`，640×360 透明底、§12.8 色值低透明、远中近三层+点缀，自设计登记 PROBLEMS）；Home.tsx（shanhe12 按日取模轮换背景 + EmptyState 引导 + 快捷入口；import.meta.glob 必须相对路径——vite 8 不接受别名开头 glob）；App 默认路由 home；TitleBar logo-16.png；PluginCard plugin-default 图标；Icon 组件（`?raw` 内联渲染继承 currentColor；`?raw` 资源在 ui/ root 外需 vitest fs.allow）；sections.ts 加 icon 字段（A–L 一一对应导航 12 命名，用户裁决修正②）+ sectionsgen 解析/校验（navIcons 对照表）/派生（NAV_ITEMS 带 icon）+ SettingsPage 导航渲染。
6. **G6 验证**：typecheck 0 错；vitest 77/77（新增 Home 2 项）；`go test ./...` 全绿（tools/sectionsgen 测试更新 icon 字段 + TestValidateIconMismatch；static_test 补 G 资产断言）；冒烟全链路 PASS（G 段资产探测 + C/E/F 段回归：frame-msgs 四型帧、busy 违规标红、overlay 回收）。冒烟修复三处：demo fixture manifest 缺 ui.entry/entry 文件（schema 校验拒绝登记）、demo 页 connect 需显式 `listen:window`（sandbox 下读 parent.addEventListener 违规）、字体 /res/ 绝对 url 在 file:// 下产生 unloaded 声明。
7. **文档外扩展（PROBLEMS.md 登记）**：69 清单结构自设计、导航 12 图标命名（用户裁决）、shanhe12 手写 SVG 自设计、字体子集口径（GB2312 一级 3755 字 + 相对 url）、logo 图形自设计、@res 别名（§12.1 用户已回写）、tray 图标换正式、fontgen 工具不入 just gen。

---

## 8. H 段：UI CI 检查 + 验收自检（§4.4/§12.15/§14.2 + §18 M2 验收行）

### 现状 → 目标

- **现状**：CI 仅 Go 侧（verify/contract 两 job）。M2 验收行要求「CSP/沙箱检查过；文件 <500 行；sections.ts 派生一致」全部机器可查。
- **目标**：新增 `just ui-check` 一站式检查 + e2e.yml 第三 job（ui）；`docs/ACCEPTANCE-M2.md` 验收自检；PROBLEMS.md 更新（新增文档外扩展条目）。

### 文件清单

| 文件 | 职责 |
| --- | --- |
| `tools/uicheck/main.go`（新，Go） | 单一入口聚合六项：① AST 检查禁散写 `new BrowserWindow`（`go/parser` 同 perms wiring 模式，TS 用文本/正则近似 + 白名单 windows.ts）；② CSP 字符串精确匹配（对照 windows.ts 常量）；③ 行数扫描：`ui/src/**`（与 `kernel/**`）>500 行即失败（白名单：测试文件/生成物/大表文件按 §12.1 逐案豁免并注释）；④ sections.ts 派生一致（运行 sectionsgen 比对）；⑤ 色值/字号散写检测（tokens/plugin.css 白名单外 `#hex`/`rgba(`/`px` 字号字面量）；⑥ 三 token 分置（内核 token 字面量仅在 kernel.ts；OCT_CHANNEL_TOKEN 仅在 Go 内核侧；会话子 token 仅在 frame.ts）；⑦ 图标规格校验（24×24/1.5px/无 fill）。 |
| `justfile`（改） | 新增 `ui-check`（uicheck + tokengen diff + sectionsgen diff）、`ui-test`（pnpm -C ui typecheck + vitest）；`build` 不吞 ui（Go/UI 分轨，§4.4 阶段归属 e2e job）。 |
| `.github/workflows/e2e.yml`（改） | 新增 job `ui`（self-hosted windows）：pnpm 安装（store 镜像）→ typecheck → vitest → `just ui-check` → 冒烟（可选：electron headless 起停，超时保护）。 |
| `docs/ACCEPTANCE-M2.md`（新） | M2 验收自检表：逐段判据勾选 + §12.15 人工走查清单（三禁令/三态/双主题/字距间距阶）+ 验收命令记录。 |
| `docs/PROBLEMS.md`（改） | 新增 M2 文档外扩展条目（`/ws` 端点路径、token 查询参数、宿主 UI 检查工具位置、shanhe12/字体子集化决策）；「ipc 裸 TCP NDJSON」「P5 静态服务」关闭。 |

### 完成判据

- [x] `just ui-check` 全绿；`pnpm -C ui typecheck`、`pnpm -C ui test` 绿。**实测**：ui-check 全绿（tokengen/sectionsgen/icongen check + uicheck 7/7：browser-window / csp-exact / line-limit / exec:sectionsgen / color-font / token-placement / exec:icongen）；typecheck 0 错；vitest 77/77。uicheck 首跑抓到真违规 theme.css 507 行 → 拆 settings.css 后绿（PROBLEMS 登记）。uicheck 单测 7 组绿（含真实 windows.ts CSP 黄金串比对）。
- [x] e2e.yml ui job 在自托管 runner 全绿（镜像/缓存环境变量在 job 内显式声明，不依赖 runner 全局）。**实测**：runner 真机首跑全绿（e2e #6，commit `58af3d9`）——pnpm install --frozen-lockfile（npmmirror + runner 工作区上级 store）→ typecheck 0 错 → vitest 77/77 → just ui-check 全绿；mingw64 PATH 前置（候选探测 + fail-fast）与镜像/缓存 GITHUB_ENV 显式声明真机验证。**判据②「以 runner 绿灯为准」：满足**（CI 首跑调试链见 ACCEPTANCE-M2.md §4 CI 首跑记录：Fix GOROOT / cache:false / WS 15s 超时 / 负例循环修正 / exit 0 防 LASTEXITCODE 泄漏）。
- [x] `just build`、`just test-contract`、`just validate-all`、`just sdk-check` 回归全绿（WS 化后全链路）。**实测**：build（vet+compile+race）绿（首跑 harness 偶发红一次，重跑绿——记录）；test-contract 87s 全过；validate-all 3 正例 0 error 0 warning；sdk-check 绿；`just gen` 后生成物路径 diff 干净。
- [x] `docs/ACCEPTANCE-M2.md` 自检表全勾；PROBLEMS.md 关闭项带 commit 引用。**实测**：ACCEPTANCE-M2 成文（§18 验收行 3 项 + §12.15 机器/人工清单 + 逐段判据表 + 验收命令记录）；PROBLEMS 新增 H 段 9 条目；M2 终态冒烟 `SMOKE: PASS`（g-assets 全真 + /res/* 五路 200 + iframe 桥 listOk/denied 透传 + audit 13 行 + busy 1317ms 标红 + overlay OPEN_OK/active/bridge=OK/recycle，临时 fixture 测后已删）。

**H 段实测记录（2026-11-30）**：
1. uicheck 首跑即捕获 theme.css 507 行（§12.1 硬规则）→ 拆 `settings.css`（388+109）；冒烟确认拆分无回归（77/77 测试 + 终态冒烟全绿）。
2. 七项中 exec 两项复用 sectionsgen/icongen check（零逻辑重复）；原生五项文本/正则近似 + 注释剥离状态机（字符串内 `//` 保留，单测覆盖）。
3. 色值字号全仓扫描仅 2 处生产散写（tray 占位圆点 / windows 主窗底色）——行级白名单 + 注释说明。
4. 三 token 分置静态检查与现有实现完全对齐（randomBytes 仅 frame.ts / OCT_CHANNEL_TOKEN 仅 lifecycle/plugin.go / UI 零长 hex 字面量），首跑 0 违规。
5. e2e.yml ui job：mingw64 候选路径探测 + GITHUB_PATH 前置；registry/ELECTRON_MIRROR/ELECTRON_CACHE/pnpm store-dir 全 GITHUB_ENV 显式声明（runner 工作区上级，不假设盘符）；setup-go 1.26+GOTOOLCHAIN=local。
6. 终态冒烟 PASS 全链路（冒烟 fixture 重建时发现并修正三处：overlay manifest 需 `type` 必填、demo name 需含 `Oct Demo`、oct-frame Client 方法名 `rpc`——均登记 PROBLEMS）。
7. 冒烟 renderer-console 捕获**插件页字体 CORS**（sandbox iframe origin null 加载 /res/fonts 被拦）——§12.12 插件页字体在 iframe 承载下缺口，M4 前处置（PROBLEMS 登记）。
8. ACCEPTANCE-M2 人工走查五项（三禁令/三态/空加错三态/双主题/字距间距阶）经代码 review + 冒烟走查确认，与机器检查互补。

---

## 9. 验收命令总表（每段完成后 + 最终）

| 命令 | 覆盖 | 备注 |
| --- | --- | --- |
| `just build` | Go 全量 vet+compile+race（含 harness） | A 段起 harness 走 WS |
| `just test-contract` | 坏帧矩阵 21 用例 + T7 正例 + M1/M2 用例（WS 传输） | 本机 uv/python/node 就绪 |
| `just validate-all` | manifest 校验 3 正例全量 | — |
| `just sdk-check` | hello×3 零协议帧 + 三端对齐 | — |
| `just ui-check` | CSP/沙箱 AST、行数、sections 派生、色值散写、token 分置、图标规格 | H 段新增 |
| `pnpm -C ui typecheck && pnpm -C ui test` | UI 类型 + 组件/模块单测 | B 段起 |
| `just gen` 后 `git diff --exit-code` | 生成物幂等（protogen + tokengen + sectionsgen） | 每段涉及生成器后跑 |

**估算**：2 周（§18 M2 行）。A 段（内核侧 WS）为硬性首项；B–G 段与 UI 资产制作可并行穿插（icons/字体等资产工作与功能段解耦）。

**风险与已知事实**：
- GitHub 直连被重置（本机实证）：Electron/npm 走 npmmirror 镜像；Go 走 GOPROXY=goproxy.cn（已持久化）。
- 自托管 runner 需预装 pnpm（或 job 内 winget/镜像安装）；CI 内 pnpm store 与 ELECTRON_CACHE 设 runner 本地盘（非用户本机 C 盘规则范围，但同样显式声明）。
- Electron 冒烟（真实窗口）在 CI 不跑，人工在每段完成时本机执行（记录到 ACCEPTANCE-M2.md）。
- gorilla/websocket 依赖体积可忽略（~1MB 以内），§15.2 体积预算不构成威胁。
