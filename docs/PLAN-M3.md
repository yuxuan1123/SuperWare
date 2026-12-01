# PLAN-M3.md — M3 实施计划（转化域与模型）

> 依据：§18 里程碑表 M3 行；§9.4–9.7、§10、§3.5、§5.6；现状与约束见 `docs/HANDOFF-M3.md`。
> 纪律：每段交付可编译可运行产物 + 对照文档验收自检 + 独立 commit；测试先行；
> 红项不滚入下一段。M3 不动宿主 UI 页面，全部落在 `kernel/` + `test/harness/` + `octctl graph`。
> **本文档待用户审批；审过才开写码。**

---

## 段落总览与依赖

```
A 段（基建）：lifecycle 拆分 + manifest 全量视图
   │
   ├──▶ B 段（图服务）：conversions 建图 + registry.graph.* + 多跳编排 + 结果缓存 + octctl graph
   ├──▶ C 段（模型登记）：models-root 解析序 + providesModels 聚合 + registry.models.list/pin
   │         │
   │         └──▶ D 段（能力链）：信号量 + switch/handover + 量化档 + ModelEnsurer mock 打通
   └──▶ E 段（数据面）：$/stream.* + NamedPipe/UDS + SDK 最小封装

F 段（收口）：§18 M3 验收行 3 项全绿 + ACCEPTANCE-M3 + CI 回写
（E′ 面板 RPC 收口已拍板不进 M3，挂 M4）
```

A 段先行理由：M3 每一段都要改 lifecycle/manifest，先把超限文件拆开、把 conversions/providesModels
字段补进视图，后续段不再触碰豁免白名单。B/C 与 E 互相独立可穿插；D 依赖 C。

**已拍板裁决（2026-11-30，写码前定案）**：
1. E′ 段（面板 E/G/H 依赖 RPC）不进 M3，挂 M4；plugin.import/remove、registry.list、
   plugin.details/settings、command.list、hotkeys、ui settings 继续 -32601 + PROBLEMS。
   `registry.capabilities.list` 是 M3 主线（D 段），≠ registry.list。
2. 能力信号量超限：内核端排队，超 request_timeout_ms 报 E_TIMEOUT（与 §7.3 一致）。
3. 结果缓存 file 语义：内容 sha256（§10.3）。
4. handover 中间态：独立 phase 字段，不动 Entry 状态枚举（最小侵入）。
5. mock ensurer + 不下载真实权重：同意，backend 对接留 M4。
6. B 段多跳必须复用 P1 的 lazy ensureRunning（中间跳 lazy 插件自动拉起），不得绕过。
7. C 段「路径归属语义校验」是文档外扩展，实现前先发裁决过目再落码。
8. A 段删 uicheck 白名单时，旧注释行数「558/551」一并清理（实际已涨到 592/607）。

---

## 1. A 段：lifecycle 拆分 + manifest 全量视图（deferral 收口 + M3 基建）

### 现状 → 目标

- **现状**：`lifecycle/manager.go`(592)/`plugin.go`(607) 超 §12.1 <500 行硬规则，uicheck
  白名单豁免（PROBLEMS 登记）；`lifecycle.Manifest` 只有调度字段子集，无
  `conversions/providesModels/requiresCapabilities/concurrency/dataChannel`。
- **目标**：拆至全文件 <500 行、豁免清零；Manifest 视图补齐 M3 所需字段（结构校验仍由
  validate 包把关，lifecycle 只做宽松解析）；`internal/conversions` 包文件先立（B 段填充）。

### 文件清单

| 文件 | 职责 |
| --- | --- |
| `kernel/internal/lifecycle/manager.go`（改） | 保留编排；拆出 stats/list 视图 |
| `kernel/internal/lifecycle/stats.go`（新） | kernel.stats 聚合（manager.Stats） |
| `kernel/internal/lifecycle/list.go`（新） | plugin.list 快照视图（manager.List） |
| `kernel/internal/lifecycle/plugin.go`（改） | 保留进程管理；拆出 rpc/health |
| `kernel/internal/lifecycle/rpc.go`（新） | plugin.call/start/stop 的 handler 逻辑 |
| `kernel/internal/lifecycle/health.go`（新） | 巡检/退避/关闭时序相关 |
| `kernel/internal/lifecycle/manifest.go`（改） | 增 conversions/providesModels/requiresCapabilities/concurrency/dataChannel 字段 |
| `tools/uicheck/main.go`（改） | 删除 manager.go/plugin.go 行数白名单条目；**旧注释里的行数「558/551」一并清理**（实际已涨到 592/607，用户要求） |
| `kernel/internal/conversions/graph.go`+`graph_test.go`（新，占位） | B 段填充；A 段只立类型与包边界 |
| `docs/PROBLEMS.md`（改） | 「uicheck 行数豁免」条改已解决 |

### 完成判据

- [ ] `go vet ./... && go test ./...`（含 race）全绿，行为零回归（拆分不改逻辑）
- [ ] `just ui-check` 全绿且行数白名单豁免清零（uicheck ③零豁免）
- [ ] lifecycle 全部 .go 文件 <500 行（uicheck 实测通过）
- [ ] harness `TestContractMatrix` 全过（拆分后进程管理路径回归）
- [ ] `just gen` 零漂移（schema 未动也应干净）
- [ ] PROBLEMS「manager/plugin 超限」条关闭，带 commit

---

## 2. B 段：内核图服务（§10 + §5.6 registry.graph.*）

### 现状 → 目标

- **现状**：conversions 边散在 manifest（无聚合）；`registry.graph.*` 四方法与
  `registry.call` 的 graph 多跳在 route 全 -32601；无 `octctl graph`。
- **目标**：octd 登记时聚合全部 conversions 边建 `internal/conversions` 有向带权图
  （纯工具边/复合边进 BFS，能力边原地不进）；Dijkstra 最短路径（权重 costMs，
  缺省按格式估算——估算表为文档外扩展，标注）；四方法落地 + `registry.call
  {"graph":"shortest"}` 多跳编排（任一跳失败 `data.hop` 指明）；`octctl graph` 输出 mermaid。

### 文件清单

| 文件 | 职责 |
| --- | --- |
| `kernel/internal/conversions/graph.go`（填充） | 图结构、边分类（§10.2 三型）、BFS/Dijkstra、可达集 |
| `kernel/internal/conversions/graph_test.go` | 图正确性单测（小图全路径断言 + 边分类 + 原地边不进 BFS） |
| `kernel/internal/conversions/cache.go`+`cache_test.go`（新） | §10.3 结果缓存：`state/cache/conversions/<sha256(from|to|params|file)>`，file 取**内容 sha256**（已拍板）；TTL 7 天 + LRU；命中返回 `{cached:true}` |
| `kernel/internal/conversions/registry.go`（新） | 登记时聚合入口（遍历 registry 插件 → manifest.conversions） |
| `kernel/internal/ipc/server.go`（改） | route 增 graph.nodes/edges/path/reachable + registry.call graph 分支 |
| `kernel/internal/lifecycle/manager.go`（改） | 登记/注销时增删图边（热插拔即时反映）；多跳编排**复用 P1 的 lazy ensureRunning**（已拍板：中间跳 lazy 插件自动拉起，不得绕过） |
| `kernel/cmd/octctl/main.go`（改） | 新增 `octctl graph [--mermaid]`（§10.1 收益行） |
| `test/harness/*_test.go`（新用例） | graph-path 用例（多插件 conversions fixture：md→docx→pdf 三跳，**中间跳 lazy**）+ 缓存命中用例 |
| `docs/PROBLEMS.md`（改） | 登记 costMs 缺省估算表、缓存 file 语义（文档外扩展） |

### 完成判据

- [ ] graph_test 全绿：边三型分类、Dijkstra 最短路径、可达集、原地边（能力边）不产生格式可达性
- [ ] cache_test 全绿：内容 sha256 key、TTL 过期、LRU 上限、命中 `{cached:true}`
- [ ] harness `graph-path` 用例：两/三插件链式 conversions（**中间跳 lazy 插件**）→
      `registry.graph.path` 返回逐跳 `{pluginId,method,estMs}` 且路径最短；lazy 中间跳经
      ensureRunning 自动拉起；`registry.call graph:"shortest"` 端到端调用成功
- [ ] harness 失败路径：中跳插件崩溃/超时 → 错误沿链回传且 `data.hop` 指向失败跳
- [ ] 热插拔：plugin.remove 后图边同步消失（graph.edges 变化断言）
- [ ] `octctl graph` 输出 mermaid 文本（含节点/边/权重），`just validate-all`/`just build` 回归绿
- [ ] §18 验收行「graph.path 正确性测试」✅（本段判据即该项）

---

## 3. C 段：models-root 解析 + 模型登记（§9.7 + §9.5 解析序）

### 现状 → 目标

- **现状**：`config.go` 无 modelsRoot；§9.7 四级解析序无实现；`registry.models.list/pin`
  -32601；providesModels 只在 validate schema 层面存在，运行期不聚合。
- **目标**：models-root 四级解析序落地（config.modelsRoot > OCT_MODELS_ROOT > 程序目录
  models/ > 引导迁移 state/models-root.map.json）；octd 登记时聚合全部 providesModels 进
  registry models 视图（id/capability/quant/state/companion/default/fallbacks/downloadUrl）；
  `registry.models.list/pin` 落地（pin 持久化到 registry.json）；`config.get/set` 落地
  modelsRoot 键（set 触发重解析 + 迁移登记）；路径语义校验补强（相对 models-root vs
  插件内相对，§9.7 末行）并进负例 fixtures。

### 文件清单

| 文件 | 职责 |
| --- | --- |
| `kernel/internal/models/root.go`+`root_test.go`（新） | §9.7 四级解析序 + 迁移登记 map |
| `kernel/internal/models/registry.go`+`registry_test.go`（新） | providesModels 聚合、default/fallbacks/companion 语义、pin |
| `kernel/internal/config/config.go`（改） | Config 增 ModelsRoot（运行时经 config.get/set 覆盖，不占命令行） |
| `kernel/internal/ipc/server.go`（改） | route 增 registry.models.list/pin、config.get/set |
| `kernel/internal/validate/validate.go`（改） | models 路径归属语义校验（相对 models-root 或插件内相对，§9.7 末行） |
| `kernel/internal/models/classify.go`+`classify_test.go`（新） | ClassifyModelPath 归属判定纯函数（裁决方案 B 单一来源，validate ⑧ 与 D 段 ResolveModelPath 共用） |
| `test/fixtures/manifest-negative/models-path-escape`（新） | 负例：providesModels.path `../` 越界 → exit 1（CI 负例循环自动纳入） |
| `test/fixtures/manifest-negative/abs-path`（复用，M1 已建） | 负例：providesModels.path 盘符绝对 → exit 1（裁决：复用，不新建 models-path-abs） |
| `examples/modelplug/manifest-models.json`（改） | ocr-det/ocr-rec path 改 `./` 前缀（裁决补充 ① 正例，octctl release 校验 PASS） |
| `test/harness/*_test.go`（新用例） | models-list 聚合用例 + pin 覆盖 default + config.set modelsRoot 重解析 |
| `docs/PROBLEMS.md`（改） | 路径归属判定为文档外扩展（§9.7 未定义歧义路径的裁决） |

> **用户要求**：「路径归属语义校验」是文档外扩展，**实现前先把裁决方案发用户过目再落码**，
> 避免过度限制合法路径（如插件内相对路径的合法形态）。C 段写到该点时暂停报裁。

### 完成判据

- [x] root_test 全绿：四级优先级逐级断言（config > env > 程序目录 > 迁移映射）
- [x] registry_test 全绿：聚合/companion 不占能力上限/default 唯一/fallbacks 链/pin 持久化
- [x] harness `models-list`：装配带 providesModels 的 fixture → list 条目字段齐全（quant/state）
- [x] harness `models-pin`：pin 后 default 解析变化（§9.5 优先级第 1 档生效）
- [x] 负例 exit 1：`models-path-escape`（新，`../` 越界）+ `abs-path`（复用，盘符）本机负例循环 10/10；CI verify 负例循环目录扫描自动纳入
- [x] §18 验收行「无绝对路径 CI 检查」✅（release ⑧ 经 ClassifyModelPath 单一来源扩展语义校验；`./` 正例 octctl release 实测 PASS）

---

## 4. D 段：能力链 + handover + 量化（§9.6 + §9.5 量化变体）

### 现状 → 目标

- **现状**：能力信号量/并发声明执行/switch/handover/量化档选择全部未实现；
  ModelEnsurer 缺席（ensure 恒 E_MODEL_NOT_READY）。
- **目标**：
  1. 能力信号量：capActive/capReserved 按能力维度（缺省 1，manifest `concurrency`
     提升）；超上限**内核端排队**（超 request_timeout_ms 报 E_TIMEOUT——已拍板，与 §7.3 一致）；
  2. `registry.models.switch`：handover 窗口 `max(10s, coldStartMs+5s)` 硬上限 300s；
     显存账 `need = vram(from)+vram(target)`；OCT_VRAM_GB 未设或超预算 → 串行切换；
     响应 `{handover:{mode,phase}}`（mode: overlap|serial；phase 进度）；
     **中间态用独立 phase 字段表达（已拍板），不动 Entry 状态枚举**；
  3. 量化档选择：≥24G q8/fp16、≥12G q5_K_M、≥8G q4_K_M、不足/探测失败 MUST 退 fallbacks
     （§9.6 末行，安全硬约束）；
  4. ModelEnsurer mock 实现（内存假加载，backend 真对接留 M4）→ gates model_ensure 全链路通。

### 文件清单

| 文件 | 职责 |
| --- | --- |
| `kernel/internal/models/caps.go`+`caps_test.go`（新） | 能力信号量 + 排队/超限（含并发声明解析） |
| `kernel/internal/models/handover.go`+`handover_test.go`（新） | 窗口公式/硬上限/显存账/串行回退/phase 状态机 |
| `kernel/internal/models/quant.go`+`quant_test.go`（新） | 量化档选择表 + 探测失败退 fallbacks（§9.6） |
| `kernel/internal/resources/ensurer_mock.go`（新） | ModelEnsurer 内存实现（开发/测试用；生产 impl 待 M4 backend） |
| `kernel/internal/ipc/server.go`（改） | route 增 registry.models.switch/acquire/release、capabilities.list |
| `kernel/internal/lifecycle/gates.go`（改） | gate.model_ensure/list 接新 ensurer（E_MODEL_NOT_READY 路径收敛） |
| `test/harness/*_test.go`（新用例） | switch-handover 用例（mock ensurer 双模型）+ 超预算串行断言 |
| `docs/PROBLEMS.md`（改） | 排队 vs 拒绝裁决（文档外扩展）；ensurer mock 边界 |

### 完成判据

- [x] handover_test 全绿：窗口 `max(base, coldStart+5s)`/300s 硬上限/显存账三格
      （预算内 overlap、超预算 serial、OCT_VRAM_GB 未设 serial）
- [x] quant_test 全绿：24/12/8 三档映射 + 不足退 fallbacks + 探测失败退 fallbacks
- [x] caps_test 全绿：声明提升/缺省 1/排队超时 E_TIMEOUT
- [x] harness `switch-handover`：mock 双模型 switch → phase 推进 → 完成；显存超预算 →
      mode:serial 断言（§18 验收行「handover 测试」✅）
      （TestModelsSwitchOverlap / SerialBudget / SerialUnset + TestModelEnsureEndToEnd，
      harness 全量 94s 绿）
- [x] gate.model_ensure 端到端：插件 SDK ensure → 内核 mock ensurer 就绪 → acquire 成功
- [x] `just build`（race 全量）+ `just test-contract` 回归绿
      （kernel+sdk+harness 全量回归；race 全仓见 D-7 自检记录）

---

## 5. E 段：数据面（§3.5 / §5.6 `$/stream.*`）

### 现状 → 目标

- **现状**：无 NamedPipe/UDS、无 stream RPC、无 E_FRAME_TOO_LARGE 执行、SDK 无 stream 封装。
- **目标**：插件声明 `dataChannel.maxFrameBytes` 后内核按需建管道；`$/stream.open`
  `{pluginId,kind}` → `{streamId,pipeName?}`；write/close/cancel 全落地；数据面帧长
  prefix、超 maxFrameBytes 返回 `E_FRAME_TOO_LARGE`(-32020)；控制面 >256KB 建议分流
  不变（控制面 8MB 硬上限已有）；SDK 三端最小 stream 封装（open/write/close，
  §11.1 通用约定；大帧真实用途留 M4 插件）。

### 文件清单

| 文件 | 职责 |
| --- | --- |
| `kernel/internal/datach/pipe_windows.go`+`pipe_unix.go`（新） | NamedPipe/UDS 服务端（每流一管道，streamId 映射） |
| `kernel/internal/datach/server.go`+`server_test.go`（新） | stream 注册表 + 帧长 prefix 编解码 + 上限执行 |
| `kernel/internal/ipc/server.go`（改） | route 增 $/stream.open/write/close/cancel |
| `kernel/internal/transport/session.go`（改） | 插件握手 capabilities 已含 dataChannel——open 时校验声明才建管（未声明 → E_FRAME_TOO_LARGE 引导） |
| `sdk/python/oct_sdk/stream.py`、`sdk/node/oct-sdk/stream.js`、`sdk/go/…`（新） | 三端最小封装（open/write/close，零序列化成本） |
| `test/harness/*_test.go`（新用例） | stream 大帧回环（go 插件 1MB 帧 → 宿主侧读回比对齐）+ 超限负例 |
| `docs/PROBLEMS.md`（改） | stream 客户端三端对齐细节（文档外扩展） |

### 完成判据

- [x] server_test 全绿：帧长 prefix 边界/超限 E_FRAME_TOO_LARGE/未声明拒绝
- [x] harness `stream-large`：>256KB 帧经数据面回环字节一致；`stream-overlimit`：
      超过 maxFrameBytes → -32020
- [x] 跨平台编译守门：`GOOS=linux go build ./...`（UDS 分支编译过，运行验证靠 CI 矩阵后续）
- [x] 控制面回归：坏帧矩阵全过（数据面不得影响控制面）
- [x] SDK 三端 stream 单测绿（各端最小面）

---

## 6. F 段：验收自检 + CI 回写（§18 M3 行收口）

### 文件清单

| 文件 | 职责 |
| --- | --- |
| `docs/ACCEPTANCE-M3.md`（新） | §18 M3 验收行 3 项 + 逐段判据表 + 验收命令记录 |
| `docs/PLAN-M3.md`（改） | 各段判据勾选回写 |
| `docs/PROBLEMS.md`（改） | 关闭 M3 条目（拆分豁免等），保留 M4 前待办 |
| `.github/workflows/e2e.yml`（改） | 负例循环自动覆盖新 fixture（无需改）；如 B 段 octctl graph 需 CI 检查再加一行 |

### 完成判据

- [ ] §18 M3 验收行 3 项全绿：graph.path 正确性测试 / handover 测试 / 无绝对路径 CI 检查
- [ ] `just build`（race 全量）、`just test-contract`、`just validate-all`、`just sdk-check`、
      `just ui-check` 回归全绿
- [ ] CI 四 job 真机全绿（build/verify/contract/ui）
- [ ] ACCEPTANCE-M3 成文（每段判据勾选 + 命令记录 + PROBLEMS 关闭带 commit）

---

## 7. E′ 段（已拍板：不进 M3，挂 M4）

面板 E/G/H 依赖的 RPC 收口（plugin.import/remove、registry.list、plugin.details/settings、
command.list、hotkeys、ui settings）**不进 M3**：M3 定位内核转化域（§18 不含宿主 UI），
主线 A–F 已 1.5 周满负荷；这些方法与面板数据源切换整体挂 M4（插件迁移前置），
PROBLEMS 继续挂账。**注意区分**：`registry.capabilities.list` 是 M3 主线（D 段能力视图），
不是插件清单 `registry.list`。

---

## 8. 验收命令总表（每段完成后 + 最终）

| 命令 | 覆盖 |
| --- | --- |
| `just build` | Go 全量 vet+compile+race（含新包 models/conversions/datach） |
| `just test-contract` | 坏帧矩阵 + M3 新用例（graph-path/models-list/switch-handover/stream-*） |
| `just validate-all` + CI 负例循环 | 正例 + 负例（新增 models-path-abs） |
| `just sdk-check` | hello×3 + 三端 stream 封装对齐 |
| `just ui-check` | 行数零豁免（A 段起）+ 其余六项 |
| `just gen` 后 `git diff --exit-code` | 生成物幂等（schema 未改时零漂移） |
| `octctl graph` | mermaid 输出人工抽查 |

**估算**：1.5 周（§18 行）。A 段 1.5 天；B 段 2 天；C 段 2 天；D 段 2.5 天；E 段 2 天；F 段 1 天。
（不含 E′ 段；+E′ 再 3~4 天。）

**里程碑审批点**：
1. 本文档审过即开 A 段；
2. **A 段 commit 后停下报验再往下**（用户确认照做：拆分回归面最大，先过一眼）；
3. B–E 段各自 commit + 自检记录，可连续推进（C 段「路径归属语义校验」实现前暂停报裁）；
4. F 段完成 = M3 整体验收，按 §18 行 3 项 + CI 四 job 绿灯报验。

**风险与已知事实**（细节见 HANDOFF-M3 §5）：
- 真实模型 backend 留 M4（hy-mt-server 对接），M3 用 mock ensurer——本里程碑不下载真实权重；
- NamedPipe/UDS 跨平台编译守门，UDS 运行验证留 CI linux 矩阵（后续里程碑）；
- 「排队 vs 拒绝」「结果缓存 file 语义」「handover phase」三处已拍板（见总览裁决 2/3/4）；
  「costMs 缺省估算表」「路径归属歧义」两处文档外扩展，实现时标注并登记 PROBLEMS
  （路径归属先报裁再落码）。
