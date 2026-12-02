# PROBLEMS.md — 已知问题 / 降级 / 环境事实（M0 → M1）

> 记录范围：里程碑内无法满足文档条款的降级处置、文档外扩展、环境限制。
> 每个条目绑定状态：M0 已知 → M1+ 修复优先级。
> 规则依据：项目规则 3「遵循文档硬约束」+ 规则 2「验收自检」；降级必须先记录后合入。

## 1. 降级处置（文档条款 → 占位实现）

### P1 [已解决：M1 A 段] §6.6 Job Object（进程树回收）
- **文档要求**：插件进程关入 Windows Job Object，`KillOnJobClose` 保证宿主崩溃时插件树整体回收。
- **M1 现状**：`kernel/internal/jobobj` 落地严格序 `CREATE_SUSPENDED → Assign → (mem 上限) → NtResumeProcess`；
  无条件建 Job + `KILL_ON_JOB_CLOSE`；任一步失败中止启动不裸跑；`waitLoop` 进程退出后关句柄兜底清树；
  Unix 分支 `Setpgid + kill(-pgid)`。`lifecycle.spawn/kill` 全量接入，`Process.Kill` 占位已移除。
- **验证**：jobobj 单测 6 项（严格序通路/Close 兜底杀树/Terminate 杀树/内存上限/无效句柄/Assign 注入）；
  harness 新增 `spawntree-go`（插件 spawn cmd→ping 孙进程 → stop 后孙进程随 Job 消失）。
- **遗留（已解决：M1 G 段）**：kernel.stats 的 memBytes 经 `Job.QueryMemory`
  （QueryInformationJobObject 峰值内存）实现，harness stats-go 断言 memBytes > 0。

### P2 [已解决：M1 D 段] §8.1 依赖 Provider（uv/pnpm）
- **M1 现状**：`runtime` 包 Provider 全量——`uvProvider`（OCTRUN_UV→PATH 探测；`uv pip compile` 生成
  start.lock；事务化 tmp→rename 安装、失败清理重试 3 次；幂等判据 venv 完整 + `uv pip check`；
  解释器版本进缓存目录名 `py-<ver>-<lockHash8>`）与 `pnpmProvider`（复用 pnpm-lock.yaml、单文件
  pnpm 下载兜底、`install --prod --ignore-scripts`、镜像源 `--registry` 注入）。lifecycle 接线：
  spawn 前 Plan→就绪检查→未就绪置 preparing 后台安装（不阻塞其他插件）→装完自动转启动；
  `plugin.deps.progress` 进度事件；四态 ready/missing/preparing/error 落 registry。
- **验证**：runtime 单测 10 项（变化矩阵 4 格/事务化/缓存复用/半装补装/重试耗尽/镜像注入/下载兜底）；
  harness `deps-py`（首装→ready→venv 布局→二次启动缓存复用）、`deps-missing-py`（PATH 污染→
  E_DEPS_MISSING + depsState:error）、`deps-parallel`（慢安装不阻塞 noop 插件）。
- **遗留（M2）**：打包流水线携带托管 CPython（`runtime/python/`）；octctl runtime gc（§8.4）。

### P3 [已解决：M1 H 段] §11 SDK 缺席
- **M0 现状**：examples/hello-{go,py,node}（步骤 3 交付）手写 NDJSON 协议客户端（每个约 30–60 行），
  不提供官方 SDK；插件侧 `echo` 方法手工组帧/解析帧。
- **M1 落地（commit `M1/H`）**：
  - `sdk/go/sdk.go`（§11.4）：`Main/Run`、`Channel{Call/Emit/Busy/Gate/HomeDir/DataDir/CacheDir}`、
    `GateClient` 七方法、读循环探活/关闭快路径、写锁串行化、六测试钩子 + OnReady。
  - `sdk/python/oct_sdk/__init__.py`（§11.2）：导入即 utf-8 reconfigure、`run/@register`、
    `busy(max_ms)` 上下文管理器（§6.5-4）、`gate.*` 七方法、paths。
  - `sdk/node/oct-sdk/index.js`（§11.3）：console 八方法全量改道 stderr（文档笔误称「七方法」，
    实际清单 log/info/debug/warn/error/dir/table/trace 共八个，按清单超集实现）、发送队列串行化、
    `busy(maxMs, fn)` 自动配对、`gate.*`、paths。
  - `sdk/js-frame/oct-frame.js`（§11.5 iframe 桥）：`connect/rpc/on/off/setWhitelist/setAudit`；
    白名单精确 + 前缀通配；宿主接入属 M2（§12.3）。
  - hello×3 全量改用官方 SDK（零协议帧，CI 静态检查 `sdkcheck_test.go` grep 0 命中）。
- **验证**：go 单测 5 项（探活快路径/写锁无半帧/busy 配对/事件往返/测试钩子）；node 单测 5 项
  （console 全改道/并发 emit 无半帧/busy 自动配对/gate 方法/paths）；python 单测 6 项
  （reconfigure/busy 配对/register/gate/channel/hooks）；oct-frame 单测 7 项（白名单过滤+审计回调）；
  三端 API 对齐静态检查；harness 全量 87.3s 通过（含坏帧矩阵 21 例）。

### P4 [已关闭 M1 E 段] §6.5 规则 3：busy 合规巡检（E_BUSY_UNDECLARED）
- **M0 现状**：busy 包实现规则 1/2（sdk.busy 声明 → 宽限；超时强 ping → Kill + E_BUSY_TIMEOUT）；
  规则 3「未声明 busy 却持续占用调用线程」的合规巡检未实现。
- **修复落地**（commit `M1/E`）：`plugin.go` Call 入口维护 `inflightStart map[seq]inflightCall`（起始时间表）；
  `busy.go` 新增 `busyScan`（heartbeatRound 内巡检）：在途调用持续 > `limits.request_timeout_ms/2`
  且 busyUntil 零值（未声明 busy）→ JSONL warn `E_BUSY_UNDECLARED`（warn 级不杀）+ registry audit +
  `plugin.health` 事件广播（busy_undeclared）；已声明 busy 的在途调用豁免。
  单测 4 项（阈值 900ms/1100ms 边界、豁免、过滤表、审计落盘）；harness 对照用例
  busy-undeclared-go / busy-declared-go（hello-go 新增 echo-slow / echo-slow-busy 模式，
  manifest 加 `limits.request_timeout_ms: 2000`）。

### P5 [已解决：M2 A 段] §6.9 静态服务
- **M0 现状**：内核不内嵌静态文件服务（宿主联调前无消费方）。
- **M2 落地（commit `M2/A`）**：`kernel/internal/ipc/static.go`——与 WS 同端口：
  `/res/*` → `resources/`、`/plugin/<id>/*` → `plugins/<id>/ui/`（disabled 插件占位页，
  不隐式启动进程）、`/favicon.ico` → logo；目录穿越防护（`safeJoin` Clean + 前缀校验）；
  MIME 表。单测（static_test.go：穿越矩阵/路由/占位页）+ harness 端到端
  `TestStaticHTTP`（真 octd 端口三路径 + 404）。

### P7 [已解决：M2 A 段后独立 commit] spawntree/jobobj 夹具自包含未完成
- **现状**：M2-prep-1 已把进程枚举换成原生（tasklist → `kernel/pkg/processes`），但夹具的
  **孙进程派生链仍依赖 System32 外部命令**：`examples/hello-go/main.go` `spawnTreeChild` 与
  `kernel/internal/jobobj/job_windows_test.go` `TestHelperProc("tree")` 均用
  `cmd.exe /c ping -t 127.0.0.1` 造孙进程；harness `spawntree-go` 与 jobobj 测试断言
  PING.EXE 进程计数。精简 PATH / 精简系统（无 cmd/ping）下夹具不可用，测试自包含目标未完全达成。
- **修复落地**：孙进程改用**测试二进制自身派生**（零外部命令）——
  - jobobj：`TestHelperProc("tree")` 改 `exec.Command(os.Args[0], "-test.run=TestHelperProc")` +
    `JOB_TEST_HELPER=grandchild`（新分支 sleep 60s）；断言计数改测试二进制名
    （`processes.Count(filepath.Base(os.Args[0]))`，基线含自身，spawn 后 +1、Close/Terminate 后回落）。
  - hello-go：`spawnTreeChild` 改派生自身（`os.Executable()` + `--spawn-tree-child` 参数，子再派生
    自身 `--spawn-tree-grandchild`，孙 sleep 60s；stdout/stderr 引 os.DevNull 防污染不变）；
    harness `spawntree-go` 断言计数改 OCT.HELLO-GO.EXE。
  - 独立小 commit（A 段 WS 改动之外，问题与 commit 绑定）。验证：jobobj race 测试 +
    harness spawntree-go（WS 信道下）全过。

### P6 [已回写文档] just 目标命名
- `test-contract`（坏帧矩阵 harness）与 `dev-build`（本地插件构建）原为计划自定名；
  已回写《新项目设计.md》§4.4 justfile 目标清单与 §4.1 注释，名实相符。

## 2. 文档外扩展（文档未覆盖，自设计并标注）

| 扩展 | 位置 | 说明 |
| --- | --- | --- |
| jobobj.OpenProc | `jobobj/job_windows.go` | Go runtime 私持 CreateProcess 句柄（`os.Process` 无导出 Handle），内核按 pid 自开句柄（PROCESS_SET_QUOTA\|PROCESS_TERMINATE\|PROCESS_SUSPEND_RESUME），用毕即关。 |
| CloseHandle 退出码事实 | `jobobj/job_windows_test.go` | `KILL_ON_JOB_CLOSE`（关句柄兜底）杀进程的退出码为 0（`cmd.Wait` 返回 nil）；测试断言用「限时退出」而非退出码。 |
| 内存上限验证载体 | `jobobj/job_windows_test.go` | `go test` 二进制在 Job 内存限制下会挂起（runtime 与 Job commit 限制交互异常），内存上限单测改用 python 子进程（malloc 失败 → MemoryError）。 |
| FSM 修饰字段通道 | `lifecycle/fsm.go` | `EvBusyDeclared`/`EvActivity` 不触发状态转移、仅更新修饰字段（§6.2 只列 11 行转移），作为内部事件走 stEvCh。 |
| FSM 补充转移 | `lifecycle/fsm.go` | `stopped + EvStart` 重试通道（失败后直接重拉）、`stopped + EvExit` 忽略重复退出、`draining + EvExit` 进程主动退出（在途为 0 → EvDrainDone，§6.7 关闭阶梯闭环）；均已单测/坏帧矩阵覆盖。 |
| apply 顺序 | `lifecycle/fsm.go` | 状态机先迁移状态再执行动作：动作内读 `State()` 必须反映转移后状态（否则 `plugin.state` 事件永远滞后一个状态，harness 实测捕获）。 |
| ManifestView / ExecSpec | `lifecycle/manifest.go`、`runtime/provider.go` | manifest 运行时视图与执行规格结构（§7.2/§7.1 无代码级定义）。 |
| transport.Sink | `transport/session.go` | 插件会话回调定名 `OnSessionHandshake`（避免与 `fsm.Handler.OnHandshake` 同名冲突）。 |
| ipc 宿主信道 WS 化 | `ipc/server.go`、`ipc/transport.go`、`ipc/ws.go` | M0 裸 TCP NDJSON 已随 M2 A 段替换：同一随机端口 `http.Server` 承载 `/ws`（token 查询参数 → gorilla/websocket 升级，text message = 一行 JSON）与 §6.9 静态服务；auth 行与 kernel.hello 语义不变。**M0 纯 TCP 直连客户端不可再连**（NDJSON 首行被 http.Server 判非法请求断连），无向后兼容。`/ws` 端点路径与 token 查询参数为文档未指定细节（文档外扩展）。 |
| kernel.stats 已实现 | `ipc/server.go`、`lifecycle/manager.go` | §5.6 方法表含 kernel.stats，M1 G 段落地：`{plugins,running,crashes24h,memBytes}`（running=StateRunning 计数；crashes24h=registry 审计 24h 窗口 crashed/E_* 计数；memBytes=Job 峰值内存聚合，Unix 备用路径恒 0）。 |
| gate 采集本体 | `lifecycle/gates.go` | `gate.capture_screen`/`gate.capture_audio` M1 只做 Check screen/mic + `-32601`（§13.2 接线），OS 采集动作本体随 M2 宿主（采集进程在宿主侧）落地。 |
| gate.net 放行粒度 | `lifecycle/gates.go` | `gate.net_request` 以 network 位为执行闸（§13.2）；net/profile 细粒度放行规则随 M2+ 细化（文档外扩展）。 |
| go 形态 entry 绝对路径 | `lifecycle/plugin.go` | Windows `exec.Command` 相对名只搜 PATH 不搜 `cmd.Dir`，spawn 时拼 `Dir/entry` 绝对路径（§7.1 开发态流程落地细节）。 |
| 宿主 CSP dev 豁免 | `ui/src/main/windows.ts` | §12.2 CSP 经 onHeadersReceived 仅对生产加载（file://）注入；dev 模式（Vite dev server）不注入——HMR 的 `ws://localhost:*` 与 `connect-src ws://127.0.0.1:*` 冲突。冒烟/验收在 build 产物执行，CSP 行为与生产一致（B 段实测）。 |
| CSP 与 iframe 内嵌矛盾（**已裁决：回写 §12.2**） | `ui/src/main/windows.ts` | §12.2 CSP 原串未含 frame-src，回落 default-src 'self' 拦截 §12.3 插件页 iframe（实测 `ERR_BLOCKED_BY_CSP`）；多 CSP 响应头为交集语义，无法用第二头放行。M2 C 段执行已增补 `frame-src http://127.0.0.1:*`（windows.test 快照同步）。已裁决：回写 §12.2 正文。 |
| 宿主冒烟探针 | `ui/src/main/smoke.ts` | `--smoke` 模式：主窗加载后注入 WS/fetch 探测脚本 + console CSP violation 采集，验证「CSP 生效且不拦 WS」。B 段起随 build 产物运行（`electron out/main/index.js --smoke`），文档未规定冒烟载体，自设计。 |
| D 段组件就近映射（§12.10 无精确色值处，M2 D 段定案） | `schema/ui-tokens.json` | 按用户约束「只用 §12.8 已有语义色就近落」：Toast 四态 info→--ink-soft / success→--celadon / warn→--cinnabar-soft / error→--cinnabar（warn 与 Tag.warn=朱砂同系浅色区分）；ProgressBar 确定填充→--celadon、不确定条纹→--gold/--paper 交替；Dialog 遮罩→--ink 独立层 + opacity 0.32；Tag 状态点→currentColor 随变体。 |
| D 段无令牌数值字面量 | `schema/ui-tokens.json` | §12.8 动效阶只含 .18s/.06s：Spinner 旋转 .8s、不确定条纹 1s、Tooltip 300ms（JS 侧）、Dialog 遮罩 opacity 0.32、minWidth 320px 等为组件规格字面量（非色值，散写检测只查色值/字号）。 |
| shadow 暗色值 | `schema/ui-tokens.json` | §12.8 表「--shadow 暗：同参数加深」未给精确值，就近取 `0 10px 30px -18px rgba(0,0,0,.55)`（同参数、色加深）。 |
| E 段宿主 manifest 只读桥（M2 E 段定案过渡面） | `ui/src/main/manifest.ts` | 面板 F（settingsSchema 驱动）/I（functions 注册表）/L（hotkeys 静态声明）需要 manifest 静态声明；内核 `plugin.details` 尚未落地（-32601）。宿主只读 `plugins/<id>/manifest.json`（pluginId 白名单格式校验 + 路径前缀防穿越），返回 ManifestView 子集；内核 plugin.details 落地后替换数据源，面板契约不变。 |
| E 段 settings 内存实现（M2 E 段定案过渡面） | `ui/src/main/settings.ts` | §12.5「用户覆盖经内核 RPC 存 state/hotkeys.json，宿主不直写文件」与内核 settings RPC 面（未实现）落差：当前为内存 Map + IPC 面（`settings:get/set`，10 精确键 + `perPlugin:<id>.<field>` 前缀白名单），不落盘；内核 RPC 落地后替换 write 路径。 |
| E 段面板数据面占位 | `ui/src/renderer/src/pages/Settings/panels/` | E（安装/卸载）/G（重装/卸载）/H（registry 库清单）依赖内核 `plugin.import/remove/registry.list`（均 -32601）：E/G 以 plugin.list 现有字段 + 禁用按钮占位，H 空态占位，均待内核落地。 |
| 内核 plugin.call lazy 按需拉起（**已解决：E 段验收后独立 commit**） | `kernel/internal/lifecycle/manager.go` | E 段冒烟实测：CallPlugin 对非 running 插件直接 `-32000 E_PLUGIN_DOWN`（§7.3 lazy「首次调用拉起」未落地）。修复：非 running 且 `LoadMode=="lazy"` → `ensureRunning`（复用 startPlugin spawn + §6.4 退避；轮询 running，超时取 manifest request_timeout_ms——文档外扩展细节；超时/失败返回 E_PLUGIN_DOWN）。disabled 不拉起；always/prewarm 非 running 维持 E_PLUGIN_DOWN。harness 新用例 `lazy-call-go`（skipAutoStart 跳过公共 plugin.start，直接 plugin.call → 自动拉起并回显，不得 E_PLUGIN_DOWN）实测 PASS；normal-go/busy-undeclared-go/invalid-params-go/stats-go 回归全绿。 |
| E 段冒烟 busy 诊断探测 | `ui/src/main/smoke.ts` | `--smoke` 增 busy 段：`plugin.start` → fire `plugin.call echo`（fixture 挂 15s 不声明 busy）→ 等 heartbeat 巡检（5s 周期）→ UI 走查点「设置→插件健康」→ 断言 `.health-violation` 行含 `busy_undeclared` + 插件 id。fixture 为 `plugins/oct.busy-go/`（hello-go 复制改默认 echo-slow + 挂起 5s→15s，manifest request_timeout_ms=2000 → 阈值 1s），临时不入库、测后删。 |
| E 段骨架度量实测（2026-11-27） | — | ① 每面板 <500 行：12 面板 + SettingsPage 共 13 文件，最大 `Health.tsx` 126 行、`SettingsPage.tsx` 69 行、最小 `InstalledLibs.tsx` 13 行，全达标；② 禁止 JSON 编辑文本框：panels 全量 grep `textarea/FieldTextarea/JSON/json` 0 命中（表单字段均单值 Field/FieldInput/FieldSelect）；③ 新增设置项改动文件数 ≤2：临时改 sections.ts 一项（title/nav）→ just gen → 哈希快照实测仅 `sections.ts` + `generated/sections-derived.ts` 两个文件内容变化（App.tsx/SettingsPage.tsx 两使用点零改动），达标；还原后 gen 零残留。 |
| F 段 §12.9 行 1345 与行 1335 内部矛盾（**用户裁决：中键=托盘**） | `ui/src/main/bridge.ts` | §12.9 图（行 1335）标「右：最小化/托盘/关闭」，行 1345 文字原写「最小化 → 最大化/还原 → 关闭」。用户裁决：主窗标题栏中键 = 托盘（`win:tray` = minimize+hide），`toggleMaximize` 保留给插件子窗（§12.3 方式 2 octWin）。**行 1345 文字已由用户回写为「最小化 → 托盘 → 关闭」，文档矛盾已消解**；执行按裁决落地。 |
| F 段命令面板 needs 注入无提供者 | `ui/src/renderer/src/palette/Palette.tsx` | §12.5 params[].needs 注入上下文（选中文件）本段无提供者（选中文件上下文随 G/H 段落地），params 表单 needs 非空时标注「无上下文」占位。 |
| F 段热键用户覆盖内存过渡面 | `ui/src/main/hotkeys.ts` | hotkeys.get/set 内核 RPC「schema 已声明、内核 handler 未落地（-32601）」：覆盖存内存 Map（不落盘 state/hotkeys.json，宿主不直写文件）；内核 RPC 落地后替换读写路径。 |
| F 段命令面板数据源过渡面 | `ui/src/main/palette.ts` | command.list 内核 RPC「schema 已声明、内核 handler 未落地（-32601）」：palette 由 plugin.list + manifest 只读桥聚合 commands；内核 command.list 落地后替换数据源，面板契约不变。 |
| F 段 overlay 桥 = 注入式 wire（文档外扩展） | `ui/src/main/overlay.ts`、`ui/src/preload/overlay.ts`、`sdk/js-frame/oct-frame.js` | §12.3 方式 3「overlay 走与普通插件相同的桥协议，无私有通道」：overlay 独立窗无主窗 renderer wire，定案为 overlay 专用 preload 承担 wire 职责——`oct-frame.js` connect 增 `opts.injected`（`{postMessage, addEventListener, removeEventListener}` 三件，host=listen=injected），overlay preload 暴露 `octOverlay.bridge` 直连主进程 `overlay:frame-msg`；主进程侧 hello/rpc 帧复用 `dispatchFrameHello/dispatchFrameRpc`（bridge.ts 抽出共享函数），会话子 token 仍仅 frame.ts 签发、白名单/审计同一路径，无私有通道。iframe 桥（方式 1）默认 host=window.parent 行为不变，SDK 向后兼容。 |
| F 段 overlay 超时时长 | `ui/src/main/overlay.ts` | §12.3「超时自动回收」未给时长，自设计 30s（冒烟用 `setOverlayTimeout` 缩短验证）。相位机：idle → active → closing（600ms 停留，UI 过渡契约）→ destroy → idle；相位广播 `overlay.phase`（宿主源事件）。 |
| F 段托盘图标占位 | `ui/src/main/tray.ts` | 仓库无托盘图标资源，16×16 数据图占位（青瓷圆点）。**G 段已换正式资源**（`resources/logo/logo-16.png`，加载失败回落占位圆点，防御不阻断托盘）。 |
| F 段「最近插件」内存记录 | `ui/src/main/tray.ts` | 内核无 recent RPC，托盘菜单「最近插件」由宿主内存记录（plugin.call/start 成功即 touchRecent，上限 5，仅显示）。 |
| F 段剪贴板：先引擎后内核 sync 声明 | `ui/src/main/clipboard-sync.ts` | §12.5「经内核 sync 插件声明暴露」——内核 sync 插件声明 RPC「schema 已声明、内核 handler 未落地（-32601）」：本段落引擎（轮询 + `clipboard.changed` 宿主源事件广播 + hostWriteText 写入抑制），内核 sync 声明接线后续里程碑替换。轮询间隔键 `clipboardSyncMs`（§12.4 键集外新增，默认 3000，下限 500）。 |
| F 段 Electron 45 clipboard async API | `ui/src/main/clipboard-sync.ts` | Electron 45 类型定义 `clipboard.readText(): Promise<string>`（async API），轮询实现按 Promise 处理。 |
| F 段文件关联注册经 reg.exe | `ui/src/main/file-assoc.ts` | 键名 `octplugin-host.exe`（用户裁决，§12.5 行 1261 已回写）：`HKCU\Software\Classes\Applications\octplugin-host.exe`（FriendlyAppName + shell\open\command）+ 各插件 on_file_ext 后缀 `OpenWithProgids`。开发态 process.execPath 为 electron.exe（command 值按实际路径写，打包后即 octplugin-host.exe）。注册在插件列表就绪后异步执行，失败仅告警不阻断宿主。**must-fix（验收后小 commit）**：注册调用由命令串 `args.split(' ')` 改为显式 argv 数组——`/d` 值作为单个元素 `"${execPath}" "%1"`（不 split、不掺字面反斜杠引号）；reg.exe 实测三形式（A 引号字符 / B 无引号 / C 反斜杠转义）仅 A 写入标准值 `"C:\...\app.exe" "%1"`，C（旧实现）写入含 `\"` 字面量损坏；单测 mock execFile 断言 argv。 |
| F 段 second-instance 转发载体 | `ui/src/main/file-assoc.ts` | 路由（用户裁决）：second-instance argv 文件参数 → 各插件 triggers.on_file_ext 后缀匹配 → plugin.start（lazy 由内核 P1 按需拉起）+ `file.opened` 事件广播（source=pluginId，经 forwardKernelEvents 送达该插件 iframe）；无匹配忽略。事件名 `file.opened` 为文档未定义细节（§12.5 只说「转发文件路径」）。 |
| F 段 overlay 窗工厂参数 | `ui/src/main/windows.ts` | createWindow 增 `winOpts`（frame/transparent/fullscreen/alwaysOnTop/skipTaskbar/resizable/focusable/opacity）与 `autoLoad:false`（跳过默认 renderer 加载，overlay 自行 loadURL 插件页）；五项开关仍强制不可覆盖。 |
| G 段资源目录迁仓库根（**用户裁决，§12.1 行 1213 已回写**） | `tools/tokengen/main.go`、`ui/electron.vite.config.ts`、`ui/tsconfig.web.json`、`ui/vitest.config.ts` | 共享资源统一仓库根 `resources/`（与 plugins/state 同级）：theme/plugin.css、icons/69、logo/（svg+PNG 四档）、fonts/、shanhe12/。宿主渲染层经 electron-vite 别名 `@res` 引入（file:// 下写 /res/ 绝对路径会错）；插件页经 `/res/*`（§12.12/§12.13 不变）。dev 模式需 `server.fs.allow` 放开仓库根（resources 在 ui/ root 之外）；vitest 同步 @res 别名 + fs.allow（`?raw` 图标 glob 与 logo import 均在 ui/ root 之外，默认拒绝）。 |
| G 段 69 图标清单结构（自设计，用户认可） | `tools/icongen/main.go` | §12.13 只给规格与示例，无全量清单：69 枚分窗口 4（minimize/tray/maximize/close）+ 侧栏 5（layout-sidebar-left-collapse/search/settings/plugin-default/tag）+ 导航 12 + 通用 20 + 工具 28；首版 70 枚（工具域误数，external-link 与导航 external、通用 link 重复）删后归 69。**导航 12 图标为用户裁决修正：A–L 面板一一对应（非字段图标）**——settings-source/global-policy/plugin-policy/default/plugins/plugin-settings/plugin-deps/libraries/functions/health/external/hotkeys。 |
| G 段 logo 图形（自设计） | `resources/logo/logo.svg` | §12.13 只定「logo.svg + PNG 四档」无图形规格：128×128 viewBox、stroke-width 6、currentColor；图形=圆角方外框 + 墨山 + 山下三格插槽（暗喻插件平台）。PNG 四档固定青瓷 #3F7E75（§12.8 celadon 系）。 |
| G 段 logo PNG 转换载体（用户裁定 nativeImage，执行改道 canvas） | `ui/convert-logo.js` | 用户裁定「electron nativeImage 一次性脚本，不新增重依赖」——**实测 nativeImage 不支持 SVG 解码**（createFromDataURL/createFromPath 均失败/空图，electron 仅解码位图；且无窗口裸脚本下调用使进程挂起）。执行载体改 Chromium canvas 光栅化：隐藏 BrowserWindow（offscreen）+ data URL 内联 svg（先替换 currentColor→#3F7E75）→ canvas.drawImage → toDataURL → executeJavaScript 取 base64 → 主进程写 PNG 四档。脚本为一次性资产工具，不入 just gen。 |
| G 段 shanhe12 手写 SVG（自设计，用户裁定方案 A） | `resources/shanhe12/shanhe-01..12.svg` | §12.12 只定「山水画卷序列供 home 氛围」，无张数/图形规格：12 张抽象墨山（640×360、透明底、远中近三层低透明墨色 rgba(30,27,23,α) + 日/月/舟/亭/塔/飞鸟点缀，点缀取 §12.8 celadon/gold/cinnabar 低透明），home 页按「日」取模 12 轮换（同日稳定，测试可测）。 |
| G 段字体子集口径（用户裁定） | `tools/fontgen/subset.py`、`resources/fonts/LXGWWenKai-subset.woff2` | §12.12 只定「字体内嵌霞鹜文楷随宿主分发离线可用」：子集 = latin basic（U+0020-007E）+ GB2312 一级汉字区（B0A1-D7F9，3755 常用字，覆盖现代汉语常用字 3500）+ 中文常用标点/全角标点 → woff2 0.85MB（≤2MB 预算）。源 LXGWWenKai-Regular.ttf v1.530（GitHub releases 直连成功，备选 ghfast.top/mirror.ghproxy.com）；fonttools+brotli 装 D:\language\venvs\fonttools（用户规则禁 C 盘）。fontgen 依赖外部 python env，**不入 just gen**（README 记重建口径）；若源/工具全失败，降级预案=只落 @font-face+fallback 栈（PROBLEMS 登记字体文件待 M5 打包）——本次未触发。 |
| G 段字体 url 相对路径（G 段实测修正） | `tools/tokengen/main.go` | @font-face 的 src 用 CSS 相对路径 `url('../fonts/LXGWWenKai-subset.woff2')`：插件页（http://127.0.0.1:\*/res/theme/plugin.css）解析后等价 /res/fonts/；宿主（file:// + vite 构建）按 CSS 源文件位置重写为构建产物相对路径。绝对 `/res/` 写法在宿主 file:// 下解析失败，产生同 family unloaded 声明导致 `document.fonts.check` 恒 false（冒烟实测捕获）。 |
| G 段 Icon 组件内联渲染 | `ui/src/renderer/src/components/base/Icon.tsx` | 图标 currentColor 依赖继承：`<img>` 方式 currentColor 解析为黑（暗色主题不可见），宿主用 `import.meta.glob('…resources/icons/*.svg', { query: '?raw' })` 构建期全量内联 + dangerouslySetInnerHTML 渲染，随文字色继承。glob 必须相对路径（vite 8 不接受别名开头）；`?raw` 资源在 ui/ root 之外需 vitest `server.fs.allow`。插件页按 §12.13 用 `<img src="/res/icons/<name>.svg">`，不经本组件。 |
| G 段 App 默认路由 home（文档外扩展细节） | `ui/src/renderer/src/App.tsx`、`pages/Home.tsx` | §12.12 说 shanhe12「供 home 等面板氛围」，未定义默认视图：定案主窗初始/未选插件时显示 Home（shanhe12 背景 + EmptyState 引导 + 设置/命令面板快捷入口）；M4 home 插件落地后替换。 |
| G 段 sections.ts icon 字段（用户裁决修正） | `ui/src/renderer/sections.ts`、`tools/sectionsgen/main.go` | §12.4 sections 单源未含图标字段：加 `icon`（A–L 一一对应导航 12 命名，sectionsgen 校验 navIcons 对照表 + NAV_ITEMS 派生）；SettingsPage 导航渲染 Icon。 |
| H 段 UI 检查工具位置（自设计） | `tools/uicheck/main.go` | §12.15 只定「机器可查」目标，未指定工具形态：定案 Go 单一入口 uicheck 聚合七项（BrowserWindow 散写/CSP 精确/行数/色值字号/三 token 分置为原生文本扫描，sections 派生与图标规格 exec 复用 sectionsgen/icongen check）；`just ui-check` = tokengen/sectionsgen/icongen check + uicheck，落 e2e.yml ui job。TS 检查用去注释文本/正则近似（PLAN-M2 §8 授权），非 AST。 |
| H 段 uicheck 行数豁免（M1 遗留）**[已解决：M3 A 段]** | `tools/uicheck/main.go` lineLimitAllow | §12.1「每文件 <500 行」原文覆盖 ui/ 树；kernel/** 是 PLAN-M2 §8 加严面：`lifecycle/manager.go`(592)/`plugin.go`(607) 为 M1 已验收产物，M3 A 段拆分——manager.go→329（stats/list/health/rpc 拆出）、plugin.go→336（proc/rpc/stats 拆出），白名单清零，全仓行数零豁免；token 注入点白名单随拆分迁 proc.go。 |
| H 段 uicheck 色值行级白名单 | `tools/uicheck/main.go` colorAllowLines | 全仓扫描首跑仅 2 处生产散写（tray.ts 占位圆点 / windows.ts 主窗底色）——均为 BrowserWindow/主进程原生属性，无 CSS 变量可用，行级白名单（文件+行号）固定豁免；源码改动行号漂移需同步本表（注释明示）。 |
| H 段 theme.css 拆 settings.css（uicheck 首跑实测违规） | `ui/src/design/settings.css` | uicheck 行数检查首跑抓到 **theme.css 507 行**（§12.1 硬规则）：设置页/健康面板样式拆至 settings.css（388+109 行），theme.css `@import './settings.css'`（App 入口只引 theme.css 不变）。 |
| H 段 e2e ui job 环境（用户裁决两点） | `.github/workflows/e2e.yml` | ① PATH 显式前置 mingw64\bin（候选路径探测 + 找不到 fail-fast；go/race 相关 cgo 不依赖 runner 全局）；② 镜像/缓存显式声明：npm registry=npmmirror、ELECTRON_MIRROR=ELECTRON_CACHE、pnpm store-dir 落 runner 工作区上级（GITHUB_ENV，跨 job 稳定不假设盘符）；runner 需预装 pnpm（winget 兜底安装）。ui job 用 setup-go 1.26+GOTOOLCHAIN=local。Electron 真实窗口冒烟不跑（§8 风险行：人工本机执行记录 ACCEPTANCE-M2）。 |
| H 段 CI Go 版本不一致 **[已解决：M2/H-fix 收尾]** | `.github/workflows/build.yml`、`e2e.yml` | H 段初版 build.yml 与 verify/contract job 的 setup-go 仍为 1.24，与 go.mod 基线 1.26（B-prep-2 裁决）不符（靠 GOTOOLCHAIN auto 网络下载工具链，断网即红）。收尾 commit 统一四处 job（build/verify/contract/ui）：setup-go 1.26 + job 级 `GOTOOLCHAIN: local`（local 要求已装工具链 ≥ go.mod 基线，setup-go 1.26.x 满足）。 |
| H 段插件页字体 CORS（冒烟实测发现） | `kernel/internal/ipc/static.go`（待 M4 前修） | 冒烟 renderer-console 实测：sandbox iframe（origin null）内插件页加载 `/res/fonts/*.woff2` 被 CORS 拦截（static.go 响应无 ACAO 头），**插件页 UI 字体在 iframe 承载下不可用**（宿主主窗 file:// 不受影响，fontLxgw=true）。§12.12「插件页字体」待 M4 插件迁移前处置（static.go 加 CORS 头或 iframe 加载策略调整）。 |
| H 段 §12.15 插件页引用检查依赖 M4 | — | §12.15「插件页引用 /res/theme/plugin.css 且无全套私有样式、图标仅 /res/icons/」针对插件页资产——现无正式插件页，冒烟 fixture 演示约定；M4 首批插件迁移时逐个走查（ACCEPTANCE-M2 §5 已列）。 |
| H 段冒烟 fixture 重建要点补遗 | `ui/src/main/smoke.ts` 探测约定 | 冒烟 fixture 除 G 段已记要点外：① manifest `type` 必填（overlay 同样，缺则加载期拒登 `"type" value is required`）；② demo 插件 `name` 须含 `Oct Demo`（smoke.ts 按 `.plugin-card` 文本匹配点击）；③ oct-frame Client 的 RPC 方法名是 `rpc`（非 call）。fixture 测后已删，不入库。 |
| M3 A 段 harness matrix oversize 偶发失败（A 段验收实测，M1 既有窗口） | `test/harness/harness.go` cleanup | A 段验收期 TestContractMatrix 6 跑 2 挂，失败点漂移（oversize-py 20.6s / oversize-go 21.5s）：现象 = oversize 用例 20s 内无 running 事件（伴随 E_HANDSHAKE_TIMEOUT 与重启），断言失败后 `t.TempDir` 清理报 exe Access denied，且**残留挂起态 oct.hello-go 进程**（实测 PID 存活 30 分钟）。机理：spawn 严格序（§6.6 CREATE_SUSPENDED → Job Assign → Resume）的挂起窗口撞上 case Fatal 后 cleanup 硬杀 octd——重启进程恰在 Assign 前挂起，octd 死亡后无人 Resume/回收，KILL_ON_JOB_CLOSE 未覆盖（进程未入 Job）。拆分纯移动不涉及该路径；处置：已手杀残留，**登记挂 M4 前修**（cleanup 先优雅停 octd 再 Kill，或 harness 侧兜底扫杀残留插件进程）。 |
| M3 B 段 costMs 缺省估算表（文档外扩展，**规则已发用户过目并拍板定稿**） | `kernel/internal/conversions/graph.go` | §10.2 只说「缺省按格式估算」，未给估算表。定稿规则：① 生效条件 = `conversions[].costMs` 缺省或 ≤0（显式正值优先）；② format 归一化（小写/去空白/去前导 `.`），空值边不参与寻路并登记 warn；③ 公式 `costMs = 200 + dist(from,to) + mediaPenalty`，dist 三层 = 同族 50 / 近邻族 600（markup↔text、markup↔office、office↔text、text↔data、office↔data）/ 跨族 1500；④ **audio/video 合并为单一 media 家族**（家族表两行并一行），mediaPenalty = **任一端属 media** 再 +1000（mp4→mp3=1250 自洽，mp4→txt / md→wav 仍 2700）；⑤ 多跳口径 = **每条边各含一个基价 200，路径成本为各边之和**（txt→md→wav = 800+2700 = 3500，非 3700），实现与单测均按此；⑥ 家族开放集合（text/markup/office/data/image/media/code/archive/binary/unknown，unknown 兜底）；⑦ 数值无物理依据，**只保相对序不承诺绝对值**（同族 < 近邻 < 跨族单调序，Dijkstra 只比大小），后续用实测执行时长校准；⑧ `ts` 双指裁决：TypeScript（代码）与 MPEG-TS（媒体）冲突——保留 media.ts，code 家族删除 ts（TypeScript 归 unknown），graph.go 注释已注明。 |
| M3 B 段 图服务实现细节（文档外扩展，§10.2/§10.3 未覆盖部分） | `kernel/internal/lifecycle/graph.go`、`internal/ipc/server.go`、`internal/conversions/registry.go` | ① `registry.call` 的 `graph:"shortest"` 分支与 `name` 互斥，name 模式（functions 注册表）挂 M4 继续 -32601；graph 模式 from/to 必填（缺 → E_INVALID_PARAMS）。② graph 四方法响应形态：nodes=`{nodes:[{format,family}]}`、edges=`{edges:[{from,to,type,pluginId,method,costMs,cacheable,requiresCapability}]}`、path=`{from,to,hops:[{pluginId,method,estMs}],totalEstMs,inPlace,found}`（hop 附加 from/to/cached 字段已登记 schema 未禁附加字段）、reachable=`{from,to:[...]}`。③ 多跳编排：params **原样传递每一跳**，最终结果=最后一跳；每跳独立 timeout；cacheable 边先查缓存，命中跳过调用并标 cached；任一跳失败错误沿链回传，`data.hop` = 失败跳**序号（integer，0-based 对应 path.hops 下标，§10.2/schema 权威）**。④ 多跳不可达无专用错误码（码表不动），用 E_TOOL_UNAVAILABLE。⑤ 热插拔：RegisterAll 尾部 rebuildGraphLocked 重建边集（增删插件即图更新），端到端断言挂 M4，聚合正确性由 registry_test 单测覆盖。⑥ BuildEdges 输入中性结构（PluginDecl/ConvDecl），避免 conversions 反向依赖 lifecycle；退化自环（无能力且 from==to）跳过+warn。⑦ 结果缓存 file 语义 = **内容 sha256**（params 顶层 file 为 string 路径时读内容哈希参与 key，读取失败按无 file），key = `sha256(from \x00 to \x00 params \x00 fileSha256Hex)`，内存 LRU 256 / 磁盘 1024 / TTL 7 天。⑧ 多跳复用 P1 lazy `ensureRunning` 拉起中间跳（不得绕过，hard 约束）。 |
| M3 B 段 crash 路径会话未关 → 挂起（B-4 实测定位并修复） | `kernel/internal/lifecycle/plugin.go` OnCrash、`errs/errors.go` JSONRPC | 现象：TestGraphHopFailure 20s 超时。根因两条：① fsm 崩溃转移（running/starting+EvExit → stopped）只调 OnCrash，**未 closeSession**——旧 Session.Call 的 select 无 `closed` 信号只能等 ctx（3s），把本应 E_PLUGIN_CRASHED 的失败拖成 E_TIMEOUT；② 即便错误帧发出，CallGraph 曾以 map 传 `data.hop`，与 protocol.ErrorData.Hop（*int，schema integer 权威）类型冲突——json.Unmarshal 失败留下已分配的零值指针，序列化输出 `"hop":0`，宿主侧信封 Hop 按对象解析失败整帧丢弃 → 挂满 20s。修复：OnCrash 增加 closeSession（崩溃即会话终结，pending 调用秒回 E_PLUGIN_CRASHED）；hop 改传失败跳序号 int。 |
| M3 C 段 providesModels.path 路径归属语义（**文档外扩展，用户裁决方案 B 已拍板，2026-12-01**） | `kernel/internal/models/classify.go`、`kernel/internal/validate/validate.go` ⑧ | §9.7 只写「相对 models-root 或插件内相对，validator 拒绝绝对路径」，未定义前缀语法与判定细节。裁决方案 B（A 显式前缀引入新词、C 存在性探测退化静态校验，均排除）：**默认无前缀 = 相对 models-root；`./` 或 `.\` 前缀 = 插件内相对；插件目录 = manifest 所在目录（打包后 manifest 位于子目录时以 manifest 为准，已写进 schema path description）；拒绝盘符/根/UNC 绝对路径；`../x`、`./../x` 越界拒绝；`a/../b` 归一化后仍在根内则合法**。落码补充四点：① `./` 正例（modelplug fixture det/rec path 改 `./ocr/…`，validate 单测 + octctl release 实测 PASS）；② 判定单一来源 = `models.ClassifyModelPath(path) → (Kind, error)` 纯函数（validate release ⑧ 与 D 段 ResolveModelPath 共用，禁止两处各自实现；C 段只落 classify，ResolveModelPath 留 D 段）；③ 「插件目录 = manifest 所在目录」写进 `schema/manifest.schema.json` providesModels.path description；④ 盘符负例复用已有 fixture `abs-path`（M1 建，providesModels.path=`C:\models\abs\model.gguf`），负例增量 = `models-path-escape`（`../outside/model.gguf`，CI 负例循环自动纳入）。Kind 三值：KindModelsRoot / KindPluginRelative / KindEnvRef；`X:` 开头（含驱动器相对形态 `X:foo`）按 Windows 绝对语义拒绝；判定纯字符串实现不依赖 OS（Linux CI 上对 Windows 盘符路径判定一致）。 |
| M3 C 段 `env:` 前缀模型路径语义待议 **[已解决：M4 B 段]** | `kernel/internal/models/classify.go` | providesModels.path 的 `env:` 前缀现状是 checkRel 通用放行（非 models 语义授权），C 段保持现状不扩——ClassifyModelPath 对 `env:` 返回 KindEnvRef 放行，是否授权为模型路径语义、D 段 ResolveModelPath 的解析口径（哪一级展开）待后续里程碑裁决。 |
| M3 C 段 registry.Data 增 ModelPins（文档外扩展，向后兼容） | `kernel/internal/registry/registry.go` | §9.5 pin 持久化载体未指定落点：registry.json 增 `modelPins map[string]string`（`json:"modelPins,omitempty"`，capability→modelId），Snapshot 同步拷贝；旧 registry.json 无此字段可正常加载，schemaVersion 不升。 |
| M3 C 段 models-root 解析实现细节（文档外扩展） | `kernel/internal/models/root.go`、`kernel/internal/lifecycle/models.go` | ① 用户设置/环境变量中的 models-root 若为相对路径，相对 rootDir 绝对化（§9.7 未定义）；② 四级全 miss 时 Source=default（rootDir 本身，Diagnostic 标注），plugin 目录聚合照常；③ 迁移登记 Map{root,history} 上限 20，同值不记流水；④ config.set modelsRoot 顺序 = 先取旧 root → 写盘 → 登记迁移（否则读到新值不登记）；⑤ §9.5 default 解析 C 段面 = pin > 作者 default（唯一）> 宿主兜底（同能力最快 coldStartMs）；多个作者 default 或全无 → 兜底 + 诊断；companion 不参与；悬空 pin（重建后模型消失）忽略 + 诊断；同 id 多插件声明首登记者优先 + warn；⑥ PinModel 持久化到 registry.json modelPins，rebuildModelsLocked 先 SetPins 恢复再聚合（C-4 实测重启后 pin 需恢复）。 |
| M3 C 段 harness TestContractMatrix/wrongtoken-node 偶发 flaky（C 段验收实测，既有、与 C 段无关） | `test/harness/` | 现象：矩阵偶发失败「registry 审计未出现 E_HANDSHAKE_REJECTED」；octd 日志已见握手被拒（行为正确），审计事件查询落空。机理：审计事件写入与查询存在时序窗口（事件落盘异步，查询时尚未可见）。单跑即过；处置：挂 M4 前修（审计查询前加重试窗口或 waitFor 轮询，与 oversize flaky 同批处理）。 |
| M3 D 段能力链/交接实现细节（文档外扩展，§9.6 未覆盖部分） | `kernel/internal/models/{caps,handover,quant}.go`、`kernel/internal/lifecycle/models.go` | ① 宿主面模型操作排队/加载超时固定 `HostModelOpTimeout=30s`（§7.2 示例 default 30000 对齐；gate.model_* 用插件 manifest request_timeout_ms）；② 多插件声明同一能力时信号量上限取 **min**（各声明上限的保守交集）；③ `registry.models.switch` 完成后目标模型为运行时 active（高于 pin、不持久化，重启回落 pin/作者 default）；④ serial 切换的 from 卸载尊重 §9.3 refCount>0 不卸载硬约束（尽力 res.Release + warn，如「refCount>0 时保持」）；⑤ 显存探测 = `OCT_VRAM_GB` 环境变量（未设/非法/负 → 探测失败；真 GPU 探测留 M4）；⑥ 量化档识别 = quant 字符串 token 匹配（q8/fp16 → 全档，q5_K_M → Q5 系+Q4 系，q4_K_M → Q4 系，候选序按 manifest 声明序取第一个「档位允许且 minVramGB≤budget」）；⑦ handover phase 枚举值 = preparing/loading/retiring/ready/failed（独立 phase 字段，不动 Entry 状态枚举）；⑧ backend 级联（§9.2 model.backend→Acquire(backend)）D 段 mock 面注册空 backend，级联留 M4。 |
| M3 D 段 `env:` 前缀暂不支持（按用户拍板：明确报错，不实现解析）**[已解决：M4 B 段]** | `kernel/internal/models/classify.go` ResolveModelPath | 用户拍板：D 段 mock ensurer 不支持 KindEnvRef，`ResolveModelPath` 遇 `env:` 返回明确错误 `ErrModelEnvRef`（复用 ClassifyModelPath 归属判定，无第二处实现），**env: 解析挂 M4**（承接 M3 C 段条目「env: 前缀模型路径语义待议」）。 |
| M3 D 段 插件错误外来输入致内核 panic **[已修复：D 段]** | `kernel/internal/lifecycle/rpc.go`、`kernel/internal/errs/errors.go` | D-6 harness 实测：插件回传错误帧 diag 为空/未知时，CallPlugin 原样 `errs.New(code, diag, …)` 触发单源守卫 panic（外来输入打崩 octd）。修复：§5.8 L591 落地——diag 在 errors.json 单源且 code↔diag 匹配时透传，否则兜底包装为 E_PLUGIN_STATE（-32004）+ `data.pluginCode` 原码（新增 `errs.PluginError`）；errs.New 单源守卫保持（内部一致性不变），单测 TestPluginError/TestNewUnknownDiagPanics。 |
| M3 E 段 数据面拓扑/帧格式/管道实现（文档外扩展，§3.5 ADR-5 未覆盖部分） | `kernel/internal/datach/{server,frame,pipe_windows,pipe_unix,util}.go`、`sdk/*` | ① 拓扑 = 内核为服务端，每流建**双监听实例**：A 插件端 `oct-<id>-p`、B 宿主端 `oct-<id>-h`，内核在 A/B 间逐帧转发（§3.5 只写「内核数据面」未给拓扑）；② 帧格式 = **4B LE uint32 长度前缀 + 原始字节**，零序列化，maxFrameBytes 超限断流（E_FRAME_TOO_LARGE -32020）；③ streamId = 8B crypto/rand hex——NamedPipe 无 token 鉴权，随机 ID 防本地进程抢占；④ NamedPipe 载体 = `github.com/Microsoft/go-winio v0.6.2`（Docker 同源），**`ListenPipe MessageMode:false` 必须**——默认 message 模式按 message 边界吞帧致「The pipe has been ended」；Unix 分支 UDS（GOOS=linux 编译守门，运行验证挂 CI 矩阵）；⑤ 宿主 open 即拿 B 端连接名直连（`$/stream.open` 响应 pipeName），插件经内核 notify **`$/stream.announce`**（kernel-to-plugin，schema 新方法，params={streamId,pipeName,kind,maxFrameBytes}）被动连 A——插件主动 open **[已解决：M4 C 段]**（插件面 `$/stream.open` 双方向扩展落地，详见下 M4 C 段条目）；⑥ 未声明 dataChannel → `$/stream.open` 拒绝 -32020 引导（PLAN-M3 §5 定案）；⑦ 控制面 `$/stream.write` payload = base64 `data` 字段（控制面 JSON 通道，解码失败 E_INVALID_PARAMS）；`close`/`cancel` 同实现 = 立即断双端（关闭阶梯语义留 M4）；⑧ SDK 三端 stream 最小面：Go 原生 pipe + 本地超限预检、Node `net.connect` 原生支持 `\\\\.\\pipe\\`、**Python ctypes 直连 CreateFileW/ReadFile/WriteFile（零外部依赖，不引 pywin32；Unix AF_UNIX）**——本机系统 python 老版本无 AF_UNIX，测试用 socket.socketpair 回环。 |
| M3 F 段 setup-go action 下载超时（CI 网络，非代码） | runner `_work/_actions` | F 段验收 CI 首跑：ui job 的 setup-go action 本体从 `codeload.github.com` 下载超时（HttpClient 100s、3 次重试失败）——此时 runner 本地无 setup-go v5 缓存（build job 先跑成功落缓存）。rerun-failed-jobs 后 ui 用缓存零下载 → success，四 job 全绿。处置：环境事实记录（与「proxy.golang.org 卡顿」同类）；若再次发生可考虑 action 镜像或固定版本缓存预热。 |
| M4 B 段 backend 工具「就绪协议」（**文档外扩展，用户拍板 2026-12-01**） | `kernel/internal/resources/ensurer_process.go`、`plugins/hy-mt-server/hy_mt_server.py` | §9.5「宿主登记、宿主加载」未定义 backend 进程协议。定稿：hy-mt-server 为第 9 插件（plugins/ 目录 + manifest，load_mode=disabled 只登记不进 StartAll），由内核 ensurer_process 按 bundled 定位直接拉起（§9.4 语义，进程入 Job 树）。stdio NDJSON 行帧（不新增端口）：ready 首帧 `{"v":1,"type":"ready","backend":…,"stub":bool}`；请求 `{"id":N,"method":"acquire|release","params":{…}}`；响应 `{"id":N,"ok":true,"result":{…}}` / `{"id":N,"ok":false,"error":{"code":…,"message":…}}`；shutdown 单向 `{"method":"shutdown"}`。**预算窗口（拍板）：ready 首帧与每次 acquire/release 响应各自独立 loadTimeoutMs（默认 30s，OCT_ENSURER_LOAD_TIMEOUT_MS 收窄），各自超时各自杀进程 → E_MODEL_LOAD_TIMEOUT(-32017)**；release 为请求-响应（卸载完回 ok，预算对齐 loadTimeoutMs），shutdown 单向无响应。RefCount 语义：内核 Entry.refCount 是唯一真相（§9.2），backend 侧仅镜像；归零且策略到点 → release 帧 → 卸载权重，**进程常驻**（防 gguf 冷启动重复加载）；octd §6.7 阶梯关闭 → shutdown → 2s → kill。错误传播：backend 崩溃/EOF → 在途全部 E_MODEL_NOT_READY，下次 acquire 自动重启；错误帧码白名单透传（-32017/-32019/-32018，防伪造码），其余包装 E_MODEL_NOT_READY。backend 启动命令探测链 = OCTRUN_PYTHON（测试钩子）→ uv run --no-project python（复用 §8.3 uv 探测语义）→ PATH python。 |
| M4 B 段 env: 白名单口径（**文档外扩展，用户拍板 2026-12-01**，关闭挂账③） | `kernel/internal/models/classify.go`、`kernel/internal/lifecycle/models.go` | providesModels.path 的 `env:KEY/subpath` 解析口径定稿：**白名单来源 = 用户设置键（`env.` 前缀），不采用 manifest 声明清单**（插件作者不可声明任意系统变量，授权面失控）；**保留枚举 `OCT_MODELS_ROOT` = models-root 四级解析最终值（复用 resolveModelsRoot 单一来源，不读进程环境变量原值，杜绝两套语义漂移——拍板）**；不读进程环境变量（PATH 等不可控、跨机漂移）。**错误码边界（拍板）：KEY 命中系统保留变量黑名单（PATH/SystemRoot/TEMP/TMP/APPDATA/USERPROFILE/ProgramFiles/WINDIR/HOME/SHELL 等 39 项，大小写不敏感）→ E_PERMISSION_DENIED(-32005) 越权；KEY 形式合法、不在黑名单、但用户设置未配 `env.KEY` → E_TOOL_UNAVAILABLE(-32016) 提示配置**。展开值 = 用户授权路径根（可为绝对），subpath 越界（.. 逃出展开根）仍拒绝；判定复用 ClassifyModelPath 单一来源不变。 |
| M4 B 段 占位推理开关 + ModelEnsurer 接口演化（**文档外扩展，用户拍板 2026-12-01**，关闭挂账④） | `kernel/internal/resources/{ensurer,ensurer_process,ensurer_mock,manager}.go`、`plugins/hy-mt-server/` | ① **OCT_ENSURER_STUB 默认占位（未设或非 "0"）**，显式 "0" 才走真实路径——本机 CPU 指令集不完整，默认真实会使本机/CI 意外加载 Hy-MT2 权重失败；stub 模式 acquire 立即 ok（warmMs=1）、不读路径不校验权重在位性；真实模式仅做文件系统存在性校验（缺失回 E_MODEL_NOT_READY），**严禁本机真实加载权重推理，「真实译文」挂 CPU 指令全机器复验，不阻塞 M4**。② ModelEnsurer 函数型 → 接口 `{Ensure, Unload, Close}`（§9.2 伪代码有 unload 动作但 M3 接口未建模），unloadModel 调 Unload 发 release 帧，Manager.Close 调 ens.Close 回收 backend 进程；mock 保留（测试面零改动）。③ 资源层 backend 口径：rebuildModelsLocked 注册模型仍传空 backend（tool 级联留外置 backend 场景），进程型 backend 由 ensurer 经 resolver 直管——模型注册 backend 字段仅为声明语义。 |
| M4 B 段 ready 首帧 models 字段 Go 侧未消费（低优先级，挂真实推理阶段） | `kernel/internal/resources/ensurer_process.go` | 就绪协议 ready 帧含 `models` 清单字段（backend 声明模型集），hy_mt_server.py 已发出，但 Go 侧只消费 v/type/backend/stub，未校验 models 与 manifest providesModels 一致性。M4 阶段 stub 模式无实际权重，一致性校验无收益；真实推理阶段（CPU 指令全机器）再定是否校验及口径（枚举/匹配/告警）。 |
| M4 B 段 env 白名单为装配时快照（低优先级，挂 settingsSchema 落地） | `kernel/internal/lifecycle/models.go` buildModelResolver | env 白名单在 AttachProcessEnsurer 装配时读一次用户设置（config.LoadUserSettings）固化；运行中新增/修改 `env.*` 键须重启 octd 生效。settingsSchema 表单落地时再定实时读方案（设置写回事件 → resolver 重建，或 acquire 时按需读）。 |
| M4 C 段 控制面二进制承载 + 协议元模型双方向 + SDK 对齐（文档外扩展） | `kernel/internal/lifecycle/gates.go`、`schema/rpc.schema.json`、`tools/protogen/**`、`kernel/internal/transport/session.go`、`sdk/go/sdk.go` | ① `gate.file_read`/`gate.file_write` 加可选 `encoding:"base64"`（默认不变）——string content 通道经 Go json.Marshal 会把非 UTF-8 字节替换为 U+FFFD，≤256KB 二进制经 base64 无损过控制面（read 分页上限按 6MB 原文折算 base64 膨胀 4/3）；② `gate.net_request` 请求带 `encoding:"base64"` 时响应 body 同编码承载（二进制媒体无损，同 U+FFFD 根因）；③ 协议元模型 `Method.Directions` 双方向扩展：`$/stream.open` 声明 host-to-kernel + plugin-to-kernel 双方向（插件面 params 仅 `kind`，pluginId 宿主面必填/插件面省略；result 含 streamId/pipeName(A端)/hostPipe(B端)/maxFrameBytes），`routePluginRequest` 方向校验改 `Allows(plugin-to-kernel)`，protogen 生成 `Allows(d)` 方法（Directions 非空时）；④ SDK `GateClient.Exec` 参数对齐内核 runProcGate 契约 `{command,args,timeout_ms}`（argv[0]=command、argv[1:]=args）；⑤ SDK `respondSdkErr`：插件错误帧带 `data.diag`（§5.8「面向用户错误 MUST 带 diag」）。 |
| M4 C 段 插件面 `$/stream.open` + 大文件写侧数据面链路（文档外扩展，关闭 M3 E 段 PROBLEMS ⑧「插件主动 open 留 M4」） | `kernel/internal/lifecycle/{stream,rpc,gates}.go`、`sdk/go/sdk.go` | `OpenPluginStream` 校验 dataChannel 声明 + running → datach.Open → 返回 `{streamId,pipeName(A端插件自连),hostPipe(B端宿主连接名),maxFrameBytes}`，**跳过 announce**（请求方即插件，M3 E 段被动 announce 路径保留）。>256KB 产物写方向：插件 `ch.OpenStream` → `Emit("<pluginId>.stream",{streamId,hostPipe,path,bytes})` 事件先发（宿主连 B）→ `st.Write` 单帧 → `st.Close`（datach 双端 listener 排队不丢连接，serve 串行 accept A/B 各 10s，pump 双端齐后启动）。大文件读侧（host→plugin 流）M4 内由 F 段截图链路覆盖。另修复 `respondGate` typed-nil 陷阱：`(*errs.Error)(nil)` 转 error 接口后 `err!=nil` 但解引用为空，走错误帧分支致 result 变 `{}`——加 typed-nil 防护按成功响应处理。 |
| M4 C 段 三插件统一 convert 契约与口径（文档外扩展） | `plugins/{data-convert,image-convert,media-convert}/` | ① 参数契约 `{"input":{"path"}|{"text"}|{"data":"<b64>"},"from","to","output":{"path"}|缺省 inline}` → `{"from","to","output":{"path","bytes"}|{"text"}|{"data"}}`；② 错误码口径：解码/参数非法 -32602 E_INVALID_PARAMS（§16 禁混旧 codeParse）、IO -32010 E_IO、outtool 缺失 -32016 E_TOOL_UNAVAILABLE、越权 -32005 E_PERMISSION_DENIED；**gate 权限拒绝 -32005 原样透传**（修复初版被 ioErr/toolMissing 包装成 E_IO/E_TOOL_UNAVAILABLE 的伪装——C 段验收前实测发现）；③ 三插件 conversions 边不重叠：gif↔png 起止边全归 media-convert，image-convert 边1 from/to 不含 gif（功能面 decode/encode 仍支持，直调可用）；④ csv/xlsx 以「首行表头」二维表映射（首行为表头）；json/yaml→表格式时表头**字典序稳定排序**（json.Unmarshal 到 map 丢键序，排序保证列序确定性）；⑤ xls 仅读（extrame/xls 无写），写 xls → -32016 不伪装成功；⑥ 内核 `gate.execute_command` exitCode≠0 也回 ok 帧（runProcGate 语义），插件 `runTool` 必须解析 `exitCode` 判成败；resvg 位置参数 `resvg in out`、rsvg-convert `-o out`、ffmpeg `-y -i in out`；⑦ outtool 定位 = externalDependencies optional locate:env（本机 ffmpeg n7.1.2 `D:\language\ffmpeg\bin`）；m3u8 拉流落盘名 `stream.<from>`（profile 只决定联网许可，不决定内容格式）。 |
| M4 C 段 graph 多跳判据口径顺延 | `docs/PLAN-M4.md` C 段判据 | C 段三域（data/image/media）边集均单跳直达、图内无天然多跳（不构造假 costMs）；「registry.call graph 多跳端到端」顺延 D 段 doc 边（md→docx→pdf）验证——M3 B 段 graph 多跳 harness 用例已覆盖编排机制，C 段 commit 据此如实说明。 |
| M4 D 段 gate.* 异步处理（**文档外扩展**） | `kernel/internal/lifecycle/rpc.go` OnPluginRequest | §6.3 心跳以「任何协议行」为活性证据，而 `gate.execute_command` 长请求（soffice 转换 25–300s）若在会话读循环内同步执行，插件 pong 帧堆积无法被读到 → 15s 心跳误判超时 → 误杀插件（doc-convert docx→pdf 实测复现，E_PLUGIN_CRASHED）。修复：default 分支 gate.* 改 `go p.handleGate(...)` 投 worker；响应经 session.Respond 写出（写锁串行、失败静默），§5.1 id 匹配使乱序无害。§6.3 未覆盖此点，按项目规则 1 标文档外扩展。 |
| M4 D 段 gate.model_acquire 响应带 path + resolveModelPath 单源（**文档外扩展**） | `kernel/internal/lifecycle/{gates,models}.go`、`sdk/go/sdk.go` | 进程内推理插件（rapidocr-onnx）需要权重绝对路径读文件，§9.5 gate.model_acquire 响应未定义 path 字段：响应增 `path`（models-root 解析后绝对路径）；`resolveModelPath` 从 buildModelResolver 抽出为单一来源（ensurer 解析与 acquire path 响应共用，禁止两处实现）；**先解析后 Acquire**（解析失败不占信号量/引用，防 refCount 泄漏）。SDK Go 增 `ModelAcquire/ModelRelease`（State!="ready" 或 path 空 → 错误）。 |
| M4 D 段 gate.file_write offset 顺序追加（**文档外扩展**） | `kernel/internal/lifecycle/gates_file.go` | SDK Python `write_file_bytes` 分页写需要续写语义：`offset` 0/缺省 = O_TRUNC 截断重写；>0 必须等于当前文件大小（O_APPEND 顺序追加，禁止中间插入歧义，不等 → E_INVALID_PARAMS）。read/write 分页口径 = 6MB 原文/base64 后 8MB 行内。 |
| M4 D 段 rapidocr ORT 绑定策略（**文档外扩展**） | `plugins/rapidocr-onnx/ort.go` | purego v0.8.4 在 Windows 无 Dlopen/Dlsym，且 onnxruntime.dll 只导出 OrtGetApiBase 等入口、无具名 API：绑定 = `syscall.NewLazyDLL`（延迟加载、进程级缓存、加载后永不卸载——契合 §16 use-after-free 面 ①）+ `NewProc("OrtGetApiBase")` + purego.RegisterFunc；ORT_API_VERSION=28 vtable 413 成员序位内嵌（ortIdx* 常量按 nuget 1.28.0 头文件逐字对齐），GetApiBase→GetApi(28)→slot 取址；CreateEnv logid=NULL 崩（须传非空 bytePtr）。dll sha256 强制校验（放错 DLL 拒绝加载）。Go 1.27 vet 对 uintptr→Pointer 转换报错：API 指针全程 unsafe.Pointer 承载（RegisterFunc 签名返回 unsafe.Pointer）+ unsafe.Add 偏移。 |
| M4 D 段 nativeLibs.sha256 凭据启发式排除（**文档外扩展**） | `kernel/internal/validate/validate.go` ⑩ | 凭据启发式（≥40 字符 hex/base64 串）会把 nativeLibs[].sha256 正当校验值（规则⑨强制 64hex）误报为凭据：扫描文本先挖除全部 nativeLibs.sha256 值再匹配。 |
| M4 D 段 TestDeadlineFields flaky 修复（存量测试，M4 主线「存量 Flaky 修复」） | `kernel/internal/lifecycle/fsm_test.go` | 原断言 deadline ∈ [before+4s, before+6s]（drain ∈ [now+1s, now+3s]）：全仓并行/CI 负载下动作执行延迟 >1s 时上界击穿（just build 实测 FAIL）。修复：基准取 Send 返回后，下界保语义（deadline=now+timeout 只晚不早）、上界放宽 60s 只防「未设 deadline」回归。 |
| M4 D 段 gates.go 拆 gates_file.go（§12.1 行数） | `kernel/internal/lifecycle/{gates,gates_file}.go` | D 段 file_write offset/file_read base64 等增量使 gates.go 507 行超 §12.1 每文件 <500 行（uicheck 阻断）：gate.file_* 三方法拆 gates_file.go（368+147 行），白名单保持零豁免。 |
| M4 D 段 doc-convert 长任务 busy + harness 并发唯一 id（测试面） | `plugins/doc-convert/main.py`、`test/harness/docrapid_cases_test.go` | ① doc-convert convert 声明 busy(600000)（§6.5-4 豁免强探活）；② harness `docConvertCall` 固定请求 id=2 在双并发 soffice 用例下 inflight 同键互相覆盖 → 一方 300s 超时（插件/内核/ipc 全链路已证实正常，断点在测试客户端）：包级 `callSeq atomic.Int64` 唯一 id（rapidocrConvert 同款）。 |
| M4 D 段 rapidocr 并发修复（acquirePaths 缓存 + busy） | `plugins/rapidocr-onnx/main.go` | ① handleConvert 声明 `ch.Busy(ctx, 120s)`（20 并发排队时在途超 request_timeout 一半被强探活误判）；② `acquirePaths()` 进程内 once 缓存 det/rec 模型路径（首次 gate.model_acquire 后缓存，后续 convert 直接复用，避免 20 并发 ×2 acquire 排队触发信号量 30s 超时）。 |
| M4 E 段 functions 注册表 + 插件面 registry.* 开放集（**文档外扩展**） | `kernel/internal/lifecycle/{functions,registry_plugin,rpc,manager}.go`、`kernel/internal/ipc/server.go`、`schema/rpc.schema.json` | ① functions 注册表：name 必须 `<pluginId>.` 前缀（否则跳过 + warn）、**重名冲突 = 后登记覆盖 + warn 审计**（§5.6.2 未规定 name 唯一性，跨插件 name 天然带前缀不冲突）；registry.call 未登记 → E_PLUGIN_MISSING（§5.6 错误面），name/graph 同给时 name 优先（§5.6 name 是规格主体）。② 插件面 registry.* 开放集 = call（name+graph 两模式）/ graph.nodes/edges/path/reachable / capabilities.list / models.list 共 6 方法（与宿主面同响应形态）；models.pin/acquire/release/switch 不开放（宿主面专属，插件走 gate.*）。③ `rpc.schema.json` 六方法加 `directions` 双方向声明（宿主面 + 插件面，同 $/stream.open 元模型机制），protogen 重新生成 MethodMeta；`routePluginRequest` 方向白名单校验通过。④ registry.* 插件面处理**投 worker**（与 D 段 gate.* 同根因：registry.call 跨插件调用可达分钟级，同步会占死读循环 → 心跳误杀）。 |
| M4 E 段 SDK 批量并发与编排封装（**文档外扩展**） | `sdk/go/sdk.go` | ① **waitFor 多路分派改造**：原丢弃式单路等待，conversion 批量并发调用会互相丢帧死等——runner 加 waitMu + waiters map[int64][]chan，响应按 id 广播给全部 waiter；② 新增 `CallGraph(ctx,from,to,params,timeoutMs)`（graph:shortest，返回内核完整响应 {result,path,cached}）与 `CallKernel(ctx,method,params)`（通用内核请求，编排类插件调图视图/能力视图用）；③ `Call` 错误帧补 data.diag 解析（网关降级判断需要，此前只带 code/message）；④ **Call 解包 registry.call 响应 result 字段**（§5.6 响应 = {result:被调方返回值}，调用方直接拿 provider 返回值）。 |
| M4 E 段 gateway 持久化位置口径修正（**判据原文修正，用户已拍板口径**） | `plugins/capability-gateway/prefs.go`、`docs/PLAN-M4.md` E 段判据 | setPreference 持久化落 **OCT_PLUGIN_DATA/gateway-preferences.json（插件数据区，原子写 tmp+rename）**，而非判据原文 user-settings.json——user-settings.json 是内核 config 目录文件（config.LoadUserSettings 读），插件 env 只注入 OCT_PLUGIN_HOME/OCT_PLUGIN_DATA/OCT_CHANNEL_TOKEN（§5.5 proc.go），无内核 root 通道；§12.5 设置写回经内核 RPC（G 段 plugin.setSettings 落地后由宿主推值）。已回写 PLAN-M4 E 段判据注明。 |
| M4 E 段 gateway invoke 失败形态与降级口径（**文档外扩展**） | `plugins/capability-gateway/{main,gateway}.go` | ① invoke 全挂与业务错误统一回 **ok:false 响应体**（provider/hop/tried/error 标注），错误帧仅用于网关自身参数错误——§5.8 错误帧 data 只透传 diag，标注走响应体更完整；② 降级触发集合 = E_PLUGIN_DOWN/E_PLUGIN_CRASHED/E_TIMEOUT/E_PLUGIN_MISSING/E_MODEL_NOT_READY/E_MODEL_LOAD_TIMEOUT/E_VRAM_INSUFFICIENT；业务错误（E_INVALID_PARAMS/E_IO/E_TOOL_UNAVAILABLE/E_PERMISSION_DENIED）直接回传不降级（换 provider 无意义）；③ 无 provider 能力（capabilities.list 无 providers）也回 ok:false 响应体（E_TOOL_UNAVAILABLE），与降级穷尽同形态。 |
| M4 E 段 能力视图 providers 字段 + 存量 schema 缺口修复（**文档外扩展**） | `kernel/internal/models/registry.go`、`schema/{rpc.schema.json,manifest.schema.json}`、`kernel/internal/conversions/graph.go` | ① CapView 增 **providers 字段**（该能力提供模型的插件 id 去重、default 模型所属插件排最前）——gateway 第三回退源用它；default 字段保持模型 id 语义，fallbacks 仍为模型 id 不做 provider 展开（降级链只能经 setPreference.providerChain 显式配置）；② **manifest.schema.json 补 requiresCapabilities 字段**（§7.5 已规定「只写能力维度」，内核 Manifest 早有该字段但 schema 未落地——gateway manifest 校验失败暴露，存量缺口）；③ **Edge 补 json tag 小驼峰**（§10.2 规定 edges 条目 from/to/pluginId/costMs 等字段名，此前无 tag 序列化为 Go 大驼峰，conversion 参数补全消费时暴露，B 段 harness 未断言 edges 字段形态故未发现）；④ gwplug fixture 冷启动 400ms/500ms 区分默认与降级 provider（探测失败最快兜底平局时确定性选默认）。 |

## 3. M0 方法面（按已批准计划）

实现：`kernel.ping` / `kernel.version` / `plugin.list` / `plugin.start` / `plugin.stop` / `plugin.call`。
其余 §5.6 方法统一 `-32601 E_METHOD_NOT_FOUND`（§5.8）。`kernel.hello` 为单向握手帧（§5.4，无响应帧）。
路由层参数 JSON Schema 校验（§5.6 MUST）已随 M1 F 段接入（commit `M1/F`）：
`tools/protogen` 从 rpc.schema.json 提取 `methods[].params` 渲染为 `method_params.json`
（`$ref` 展开为内联快照 + 悬空引用生成期拦截），`validate.ValidateParams` 在
ipc.route（宿主→内核）与 transport.routePluginRequest（插件→内核）统一入口执行，
失败 `-32602 E_INVALID_PARAMS`；M0 各方法手工必填校验已移除。

## 4. 环境事实（本机 / CI）

| 事实 | 状态 | 处置 |
| --- | --- | --- |
| `just` 未安装 | 本机 | justfile 已写好；本机验证用等价 go 命令；安装 `winget install Casey.Just` 后可原样执行。 |
| `gcc` 未安装 | 本机 | `go test -race` 不可跑（`-race requires cgo`）；本机用 `go vet ./... && go build ./... && go test ./...` 代替。 |
| `go test -race` | CI | 自托管 runner 需装 mingw 后才能开 race 检测；当前 workflow 未启用 `-race`。 |
| `proxy.golang.org` 卡顿 | 本机 | 拉取依赖必须 `GOPROXY=https://goproxy.cn,direct`。 |
| Go 模块缓存位置 | 本机 | 用户规则：编程工具/依赖一律落 `D:\language`（`GOMODCACHE=D:\language\gomodcache`）；go 命令须带该环境变量（shell 不跨调用保持）。 |
| Go 基线 1.26（对齐裁决） | 仓库 | §4.1 原写「基线 1.24」与 go.mod `go 1.26.0` 不符；实测 `go mod edit -go=1.24` 后 `go mod tidy` 强制拉回 1.26.0（`x/sys v0.50.0` 声明 go 1.26.0）。**裁决：回退不可行，同步文档 §4.1 基线为 1.26**（本机 go1.27.1 编译无碍；低版本工具链需自动下载或不可用）。 |
| electron 45 缓存 env 更名 | 本机 | electron 45 的 install.js 不再读 `ELECTRON_CACHE`（改读 `electron_config_cache`），两者均已 setx 到 User 作用域（`D:\language\electron`）；pnpm 12 默认 ignore-scripts，electron postinstall 需 `pnpm-workspace.yaml` `onlyBuiltDependencies: [electron]` 放行。实测 zip 158MB 落 `D:\language\electron\<hash>\electron-v45.5.0-win32-x64.zip`，C 盘无泄漏。 |
| 设计文档未入库 | 仓库 | 《新项目设计.md》与 `老架构1.0/` 维持 untracked（用户未要求纳入版本控制）。 |
| runner 继承本机 GOROOT 污染 **[已解决：M2/H-fix2 `2b92d8f`]** | CI | 自托管 runner 继承用户环境 `GOROOT=D:\language\go\go127`（trimmed go 1.27 残留）；setup-go 仅对 go<1.9 设置 GOROOT，导致 1.26.11 工具链错配（"does not match go tool version"）。四处 job 的 setup-go 后新增「Fix GOROOT for setup-go」pwsh step：`(Get-Command go).Source` 反推 GOROOT 写 GITHUB_ENV 显式覆盖。 |
| setup-go GitHub cache restore 拖慢 job **[已解决：M2/H-fix3 `89a4b4b`]** | CI | CI 首跑实测 setup-go 606s：GitHub cache restore 188MB 在慢网络下超时。自托管 runner `_tool` 已持久缓存 go 1.26.11（setup-go 日志 Found in cache），GitHub 缓存冗余 → 四处 job 加 `cache: false`，实测 setup-go 606s → 2s。 |
| verify 负例循环 LASTEXITCODE 泄漏 **[已解决：M2/H-fix6 `58af3d9`]** | CI | actions/runner 对 `shell: pwsh` 的 step 在脚本尾自动追加 `exit $LASTEXITCODE`；负例循环全部正确 exit 1（fail=0）时最后一个 go run 的合法 exit 1 泄漏成 step 红。修法：循环尾部显式 `exit 0`（fail>0 仍 exit 1），并逐 fixture 打印 name/exit 便于诊断。同批修复：负例循环传目录（entry 存在检查仅目录模式生效）+ 排除两个 §7.4 WARN 级 fixture（busy-undeclared/credential-suspect，exit 0 设计使然，由 Warning-level 步骤单独验证，`ef17e8b`）；harness `dialHostWS` 加 15s 连接超时（runner 上 ConnectEx 挂起 9 分钟拖死 600s 全局超时，`279abaf`）。 |
| **guard（低优先级）**：test-contract 不校验 `build/plugins` 产物新鲜度 | 验收流程 | M4-A 验收方首两轮复跑 oversize FAIL，对照 47abb98 基线同 FAIL、重新 dev-build 后 20/20 复绿——根因是 `build/plugins/oct.hello-go.exe` 为 untracked 本地产物，不随 checkout 更新，验收用了陈旧 exe 产生假结果。建议：test-contract 前置 dev-build，或加产物新鲜度断言（对 build/plugins 下 exe 比对源码 mtime/hash），防陈旧产物静默产生假结果。 |

## 5. perf 记录（§2.5，M0 验收）

| 指标 | 预算 | 实测（本机 Windows） | 结论 |
| --- | --- | --- | --- |
| octd 冷启动（至 auth 行） | <100ms | Go 内 exec 采样 ×10：P50 **45.0ms**，min 44.3ms，max 49.9ms | ✓ 达标 |
| spawn→握手 | P50<800ms（记录报告） | harness normal 用例（start→echo→stop 全链路）go/py/node 分别 0.66s/0.51s/0.52s，握手段远低于预算 | ✓ 达标 |
| schema 编译成本 | — | `loadSchema`（文件读+编译）5.9ms；纯编译 3.8ms（`coldstart_test.go` 观测） | 非瓶颈 |

测量方法说明：PowerShell `Start-Process` + 文件轮询采样会高估（216ms P50，含进程创建与重定向开销），
权威值以 Go 内 exec 采样为准；CI 侧采用 harness 的 `cold-start` 日志 + 阈值断言。

## 5. 记录方式

- 每个里程碑结束更新本文件；条目被修复后移入「已解决（里程碑/commit）」小节并保留摘要。
- 验收自检引用条目编号（如「P1 已按降级记录，harness 无进程树断言」）。
