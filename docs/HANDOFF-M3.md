# HANDOFF-M3.md — M3 交接文档（开工前必读）

> 目的：M3（转化域与模型，§18 里程碑表）开工前的模块现状 + 关键裁决 + deferral 影响面。
> 依据：《新项目设计.md》§9.4–9.7（资源/模型/能力/handover/models-root）、§10（转化域图服务）、
> §3.5（数据面）、§5.6（RPC 全表）、§18（M3 行）；代码现状以 `main@b5539c4` 为准。
> 状态：待用户审阅；审过才开 M3 写码（本文件与 PLAN-M3.md 同批审）。

---

## 1. M3 范围（§18 行，估算 1.5 周）

| 内容 | 验收标准（自动检查） |
| --- | --- |
| 内核图服务 + 权重 + 缓存 | graph.path 正确性测试 |
| 能力链 + handover | handover 测试 |
| models-root 解析 | 无绝对路径 CI 检查 |
| 量化探测 | （并入 handover/模型选择测试） |
| 数据面 | （并入 graph.path/handover 测试之外的 harness 用例） |

一句话：**M3 是内核的「模型与转化域」层，宿主 UI 不新增页面**（面板 J 健康/plugins 已就位），
全部工作落在 `kernel/internal/` 与 `test/harness/`，外加 `octctl graph`（§10.1 收益行）。

---

## 2. 模块现状盘点（要动的 + 已就位的）

### 2.1 内核 RPC 路由 `kernel/internal/ipc/server.go`（306 行）

已实现仅 7 个方法：`kernel.ping/stats/version`、`plugin.list/start/stop/call`；
`route` 默认分支统一 `-32601 MethodNotFound`。**M3 全部新方法走 `-32601` 落地**：

- 图服务：`registry.graph.nodes/edges/path/reachable`、`registry.call` 的 `graph:"shortest"` 多跳编排
- 模型面：`registry.models.list/acquire/release/switch/pull/pin`、`registry.capabilities.list`
- 数据面：`$/stream.open/write/close/cancel`
- 配置：`config.get/set`（modelsRoot 等）

schema 现状：以上方法**已在 `rpc.schema.json` 声明**（method_params.json 已由 protogen 生成，
参数校验 `ValidateParams` 在 route 入口自动生效——**新方法只需写 handler，schema 先行约束已满足**）。
`registry.models.switch` 响应 `{handover:{mode,phase}}`、`registry.graph.path` 逐跳
`{pluginId,method,estMs}`、`registry.models.list` 条目 `{id,capability,quant,state,...}`
均已在 schema defs 定义。

### 2.2 registry 包 `kernel/internal/registry/registry.go`（175 行）

现状：`PluginRec`/`ResourceRec`/`AuditRec`/`Data` + `Open/Mutate/Snapshot/AppendAudit`（registry.json 落盘）。
**没有**：models 登记、capabilities 视图、图数据（§10.1「octd 在登记时聚合 conversions 边建图」未实现）。
M3 要加：models 记录（id/capability/quant/state）、capability 汇总、pin 持久化。

### 2.3 resources 包（ResourceMap，§9.1–9.3；B 段 P3 真实现）

- `entry.go`（174 行）：`Kind{KindTool,KindModel}` 分开枚举；ToolState/ModelState 分开定义；
  `LastActive()` 与 `StopPolicy.Mode` 真实现；策略真值表（refCount 与 policy AND）已落地。
- `manager.go`（381 行）：`Register/Acquire/Release/sweepLoop/applyModelPolicy/unloadModel/stopTool/Close`。
- **M1 边界留下的缺口（M3 接棒）**：`ModelEnsurer` 接口存在，但模型权重加载/backend 启动缺席——
  `ensureModel` 默认返回 `E_MODEL_NOT_READY`（entry.go 头部注释明确「model 权重加载/backend 启动属 M3」）。
  `applyModelPolicy`/`unloadModel` 是占位骨架。
- 工具侧 runner 已由 C 段 `gate.spawn` 注入（ToolRunner 真实）。**M3 补 ModelEnsurer 实现**。

### 2.4 lifecycle 包

- `manager.go`（**592 行**）、`plugin.go`（**607 行**）——超 §12.1 每文件 <500 行硬规则，
  当前在 uicheck 行数白名单豁免（PROBLEMS 登记「M3 拆分」）。**M3 无论走哪条线都要改
  lifecycle（manifest 全量视图、图聚合入口、模型登记入口），拆分明智放在 M3 首段**。
- `manifest.go`（126 行）：`Manifest` 是调度字段子集，**没有** `providesModels/conversions/
  requiresCapabilities/concurrency/dataChannel` 字段。M3 图服务/模型登记需要这些字段，
  可扩展本结构或另立 `internal/conversions` 独立解析（§4.1 目录树已规划 `internal/conversions/`）。
- `gates.go`（415 行）：`gate.model_acquire/release/ensure/list` 已接 ResourceMap
  （acquire/release 走 `mgr.res.Acquire/Release`，perms `local_model` 位 Check 已接线）；
  ensure/list 受 ModelEnsurer 缺席影响返回 not-ready/空。**M3 权重加载落地后 gates 自动打通**。

### 2.5 validate 包（§7.4）

- `manifest.schema.json` 已含 `dataChannel/providesModels/conversions/concurrency` 字段 schema（L89/278/320/374）。
- `validate.go` release 规则⑧已拒绝绝对路径（entry/ui.entry/profiles.entry/providesModels.path/nativeLibs.path）。
- **M3 增量**：models 路径「只允许相对 models-root 或插件内相对路径」（§9.7 末行）的
  校验目前等价于「不得绝对」（release ⑧）——**「相对 models-root 还是相对插件目录」的语义
  校验（`/` 开头 vs 相对）尚未区分**，M3 需补：models 路径不得以盘符/根开头之外，
  还需判定解析归属（models-root 相对 vs 插件内相对）并进负例 fixtures。

### 2.6 数据面（§3.5 / §5.6 `$/stream.*`）——完全未开工

- `kernel/internal/ipc/transport.go`（23 行）只有 `frameConn` 抽象 + `ws.go`（85 行）WS 实现。
- 无 NamedPipe（Windows）/UDS（Unix）实现、无 `$/stream.*` handler、无
  `E_FRAME_TOO_LARGE`（-32020）触发路径、无 `dataChannel.maxFrameBytes` 上限执行。
- 三端 SDK 均无 stream 客户端封装（M3 需要的最小面：SDK 侧开流/读写 API，可按 §11.1
  通用约定最小实现；M4 插件迁移才真正用上大帧）。

### 2.7 量化探测与能力链——完全未开工

- §9.6：capActive/capReserved 能力信号量、`concurrency` 声明执行（超出排队或拒绝）无实现。
- §9.6 handover：窗口公式 `max(base, coldStartMs + 5s)`（base 10s、硬上限 300s）、
  显存账 `need = vram(from)+vram(target)`、`OCT_VRAM_GB` 未设/超预算 → 串行切换——无实现。
- §9.5 解析优先级（pin > default > 量化变体 > fallbacks > 宿主兜底）无实现；
  量化档选择（≥24G q8/fp16、≥12G q5_K_M、≥8G q4_K_M、不足退 fallbacks、探测失败退 fallbacks）无实现。
- `models-root` 解析序（§9.7：config.modelsRoot > OCT_MODELS_ROOT > 程序目录 models/ > 引导迁移
  state/models-root.map.json）无实现；`config.go`（69 行）无 modelsRoot 键。
- 结果缓存（§10.3 `state/cache/conversions/<sha256(...)>` TTL 7 天 + LRU）无实现。
- 联网隔离（§10.4 profiles net:false 执行）——perms `network` 位已有真实 Check 点（M1 C 段），
  profile 维度执行面待 M3/M4 插件侧验证，**M3 不动 profiles 选择 UI**。

### 2.8 宿主侧现状（M3 不改 UI，但要知道面板依赖什么）

- `ui/src/main/kernel.ts`（300 行）：KernelClient 已具备通用 `rpc(method, params, timeoutMs)`，
  新 RPC 落地后面板可直接调用；resync 目前只拉 plugin.list + kernel.stats。
- 面板占位（数据源切换点，M2 已登记 PROBLEMS）：
  - E 面板 PluginList/PluginDeps：`plugin.import/remove`、`registry.list`（空态占位文案）
  - G 面板 Hotkeys：`hotkeys.get/set`；F 段 palette.ts：`command.list`
  - H 面板 InstalledLibs：`registry.list`；PluginSettings：`plugin.details`
- `ui/src/main/manifest.ts`：宿主只读 `plugins/<id>/manifest.json`（plugin.details 未落地前的过渡面）。
- **M3 口径**：面板数据源切换不属 M3 主线（§18 M3 行不含宿主 UI）；但用户已在 PROBLEMS
  登记「面板 E/G/H 依赖 plugin.import/remove/registry.list」——**这三方法是否随 M3 落地
  需要用户在审 PLAN-M3 时拍板**（见 PLAN-M3 E 段可选收口）。

### 2.9 harness 现状（M3 测试载体）

- `TestContractMatrix`（harness_test.go:56）+ 坏帧矩阵用例；`startOctd` 全自动（go build octd →
  auth 行 → WS 连接）；`assemblePlugin` 支持 go/py/node 三语言 fixture 装配。
- M3 新增用例全部挂在这个框架下（graph 用例只需纯 Go fixture 插件，无需真实模型文件——
  图服务是纯数据结构层；模型登记/解析可 mock ModelEnsurer；handover 纯策略函数单测）。

---

## 3. M0–M2 关键裁决与约束（M3 必须遵守）

1. **schema 先行**：新 RPC 方法必须先出现在 `rpc.schema.json`（唯一真源），protogen 生成
   method_params.json 后 route 入口自动校验参数；写 handler 前先跑 `just gen`。
2. **测试先行**：每段先写测试再写实现（M1 惯例：fsm/backoff/watch 测试先行）。
3. **行数 <500**：§12.1 硬规则 + uicheck ③机器检查。M3 动 lifecycle 前先拆
   manager.go(592)/plugin.go(607)，否则白名单豁免会挡住新增代码。
4. **WS 信道**：宿主/内核/插件信令全部走 /ws（M2 A 段裁决）；数据面 NamedPipe 是新增旁路，
   不得改控制面帧格式（NDJSON 一行一帧，§5.1）。
5. **路径纪律**：models 路径相对 models-root 或插件目录；validator 拒绝绝对路径（release ⑧已就位）；
   无绝对路径 CI 检查（§18 M3 验收行）即在既有负例循环上扩展 fixtures。
6. **参数校验统一入口**：route/transport 两端 `ValidateParams` 已接线（M1 P7）——
   M3 新方法零手工必填校验代码。
7. **显存未知不得猜测**（§9.6）：`OCT_VRAM_GB` 未设或 need>budget 必须走串行切换；
   量化探测失败 MUST 退 fallbacks。这是安全硬约束，测试必须覆盖失败路径。
8. **CI 环境事实**（H-fix2/3/4/5/6 已修）：setup-go 1.26 + cache:false + Fix GOROOT step；
   pwsh step 尾部 LASTEXITCODE 泄漏坑（新 pwsh step 一律显式 exit）；
   harness WS 连接 15s 超时（新增网络代码同样带超时）。
9. **untracked 纪律**：《新项目设计.md》与 `老架构1.0/` 不 add；commit 显式加路径。
10. **每段交付**：可编译可运行 + 验收自检 + 独立 commit（项目规则 2）。

---

## 4. 已知 deferral 与 M3 的关系（重点）

### 4.1 lifecycle/manager.go(592)/plugin.go(607) 超限拆分 【M3 必做，建议首段】

uicheck 行数白名单豁免（PROBLEMS 登记「待 M3 拆分」）。M3 的图聚合、模型登记、
stream 路由都会往 lifecycle/ipc 加代码，**不拆则豁免继续扩大**。建议拆分方案（PLAN-M3 A 段）：

- `manager.go` → 保留生命周期编排；`stats.go`（kernel.stats 相关）、`list.go`（列表/快照视图）拆出
- `plugin.go` → 保留进程管理；`rpc.go`（plugin.call/start/stop 处理）、`health.go`（巡检/退避相关）拆出
- 拆分后 uicheck 白名单条目删除，机器检查恢复无豁免

### 4.2 内核 RPC 一批 -32601 【M3 落地图/模型/stream 子集；其余挂 M4（已拍板）】

**拍板（2026-11-30）**：M3 定位内核转化域（§18 不含宿主 UI），面板 E/G/H 数据源切换属
M4 插件迁移前置；plugin.import/remove、registry.list、plugin.details/settings、command.list、
hotkeys、ui settings 全部继续 -32601，PROBLEMS 挂 M4。**注意区分：`registry.capabilities.list`
是 M3 主线（D 段能力视图），与插件清单 `registry.list` 不是一回事。**

| 方法 | M3 是否落地 | 说明 |
| --- | --- | --- |
| registry.graph.nodes/edges/path/reachable | **是** | §10.1 M3 核心（B 段） |
| registry.models.list/acquire/release/switch/pull/pin | **是** | §9.5/9.6 M3 核心（C/D 段；pull 先进度事件骨架） |
| registry.capabilities.list | **是** | §5.6 能力视图，D 段（≠ registry.list） |
| config.get/set | **是（modelsRoot 键）** | §9.7 解析序需要（C 段） |
| $/stream.open/write/close/cancel | **是** | §3.5 数据面（E 段） |
| plugin.details/settings、command.list、hotkeys.get/set、ui.getSettings/setSettings | **否（挂 M4）** | 面板 E/G/H/palette 数据源；M2 已登记占位，PROBLEMS 继续挂 M4 |
| plugin.import/remove、registry.list | **否（挂 M4）** | 面板 E/H 依赖；同上 |

### 4.3 面板 E/G/H 数据源切换 【已拍板：不进 M3，挂 M4】

面板保持空态占位（M2 现状），PROBLEMS 条目继续挂 M4 插件迁移。M3 不新增 UI 改动。

### 4.4 字体 CORS / 插件页样式（M4 前待办）【M3 不阻塞】

- 插件页字体 CORS（`kernel/internal/ipc/static.go` 需加 ACAO 头，sandbox iframe origin null 被拦）
- §12.15「插件页引用 /res/theme/plugin.css 且无全套私有样式」逐个走查
- 两者都是 M4 插件迁移的前置，M3 段末检查一下是否顺手做掉（各是一个小改动，不属主线）。

---

## 5. 风险与开放问题

1. **真实模型加载依赖外部世界**：ModelEnsurer 实现需要真实 backend（llama.cpp/ollama）。
   M3 开发态用 mock ensurer（内存假加载）过 harness；真实 backend 对接放 M4 插件迁移时
   用 hy-mt-server 验（§16.2 主力模型）。**M3 不下载任何真实权重**（体积预算 §15.2）。
2. **NamedPipe 平台细节**：Windows NamedPipe server 端并发/句柄生命周期需要
   认真处理（每流一管道 + 内核侧按 streamId 映射）；Unix UDS 分支同步实现（build 跨平台编译守门）。
3. **能力信号量的语义**（已拍板）：内核端排队（超 request_timeout_ms 报 E_TIMEOUT），
   与 §7.3 一致。D 段实现，PROBLEMS 登记为文档外扩展。
4. **handover 与资源引用计数的交互**（已拍板）：切换期间 from/to 两个模型同时占用
   （显存账），使用**独立 phase 字段**表达中间态，不动 Entry 状态枚举（最小侵入）；
   D 段实现时确认。
5. **结果缓存 key 的 file 参数**（已拍板）：**内容 sha256**（路径 hash 会在文件变化时误命中）。
   B 段实现，PROBLEMS 登记。
6. **路径归属语义校验**（C 段，文档外扩展）：实现前先把裁决发给用户过目再落码，
   避免过度限制合法路径。
7. **多跳编排的拉起路径**（B 段，用户补充要求）：registry.call graph:"shortest" 必须复用
   P1 的 lazy ensureRunning，不得绕过——中间跳是 lazy 插件要能自动拉起。
8. **A 段白名单清理**（用户补充要求）：删 uicheck 白名单时，注释里的旧行数「558/551」
   一并清理（实际已涨到 592/607）。

---

## 6. 参考锚点（快速定位）

- 文档：§18 行 L1648；§9.4–9.7 L1034–1076；§10 L1078–1104；§3.5 数据面 L206–208；
  §5.6 表 L442–483；§5.6.2 L523–540；§7.2 模型字段 L844–857；§16.2 hy-mt-server L1601。
- 代码：`kernel/internal/ipc/server.go:217`（route）、`resources/entry.go`（M1 边界注释）、
  `resources/manager.go:35`（NewManager 三参数）、`lifecycle/gates.go:334`（gate.model_*）、
  `lifecycle/manifest.go:13`（调度字段子集）、`validate/validate.go:258`（release 规则）。
- 测试：`test/harness/harness_test.go:56`（TestContractMatrix 挂载点）、
  `test/fixtures/manifest-negative/`（负例循环，CI verify job）。
