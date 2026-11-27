# M1 实施计划：插件运行时（§18 M1 行 + PROBLEMS.md P1–P4 关闭）

> 状态：**待确认，未动工**。基线 commit `280e35e`（M0 验收通过）。
> 依据：§18 M1 行；§6.5-3/§6.6/§8.1–8.4/§9.1–9.3/§11.1–11.5/§13.2/§5.6/§5.8/§14.2/§17 坑清单。
> 范围 = 用户指定 8 项，顺序按依赖排段；每段独立 commit（问题与 commit 绑定）。

## 0. 总览与阶段依赖

```
A. P1 Job Object 进程树回收        ← 底层，C 段 gate.spawn 依赖
B. P3 ResourceMap 真实现           ← 先于权限引擎，C 段 gate.model_* 直接接真实现
C. P4 权限引擎强制接线表全覆盖       ← 依赖 A（spawn 纳入 Job 树）与 B（model_* 真调用）
D. P2 依赖 Provider 全量           ← 独立（uv/pnpm/锁文件/缓存）
E. P6 busy 合规巡检                ← 内核增强（依赖 Call 路径在途表）
F. P7 RPC 参数 JSON Schema 校验    ← 生成器 + 路由层（先于 G：stats 也要进 schema）
G. P8 kernel.stats                 ← 依赖 A（Job 内存查询）与 F（schema）
H. P5 三端 SDK + 桥 + hello×3 迁移  ← 收尾（hello×3 全部改用官方 SDK）
I. harness/CI 扩展 + 验收自检
```

## 1. A 段：P1 Job Object 进程树回收（§6.6，P1 关闭）

### 文件清单

| 文件 | 职责 |
| --- | --- |
| `kernel/internal/jobobj/job.go`（新包） | Windows 实现：`CreateJob()`（`CreateJobObjectW`，无条件建 Job + `KILL_ON_JOB_CLOSE`）、`Assign(hJob, pid)`（`OpenProcess` 拿新句柄 → `AssignProcessToJobObject`）、`SetMemLimit(job, bytes)`（`JobObjectExtendedLimitInformation`，仅 `mem_bytes>0` 时叠加）、`Resume(pid)`（ntdll `NtResumeProcess`，经 `NewLazySystemDLL("ntdll.dll")`）、`Terminate(pid)`。全部错误经 `windows.RtlNtStatusToDosError` 转换。 |
| `kernel/internal/jobobj/job.go`（Unix 分支） | `Setpgid` + `kill(-pgid, sig)` 备用路径（本机 Windows 主验证，Unix 分支编译期可选）。 |
| `kernel/internal/jobobj/job_test.go` | 单测：建 Job → Assign 测试子进程 → 验证 `IsProcessInJob`；mem 限制生效；`Terminate` 杀孙进程（**这是进程树回收断言的首个落点**）。 |
| `kernel/internal/lifecycle/plugin.go`（改） | spawn 改严格时序：`exec.Cmd` + `SysProcAttr{CreationFlags: CREATE_SUSPENDED}` → `cmd.Start()`（挂起）→ `Assign(job, pid)` → `SetMemLimit`（如声明）→ `Resume(pid)`；**任一步失败 MUST 中止启动并 Terminate 已建进程**（§6.6「不得降级裸跑」+ §17-4 逃逸窗口）。`kill()` 替换为 `job.Terminate(pid)`。 |
| `examples/hello-go`（改） | 增 `spawn-tree` 测试模式（HELLO_MODE 第 8 模式，H 段迁移 SDK 时随 SDK 测试钩子一并保留）：握手后 spawn 孙进程（`cmd.exe /c ping -t 127.0.0.1`，cmd 为子、ping 为孙），hello 消息回带两个进程观察点。 |
| `test/harness/cases.go`（改） | 新增「进程树回收」用例（Windows only，Unix SKIP）：start hello-go `spawn-tree` → 基线记录 PING.EXE 进程数（start 前）→ stop 插件 → 轮询断言 PING.EXE 计数回到基线（孙进程随 Job 关闭消失）。 |
| `docs/PROBLEMS.md`（改） | P1 移入「已解决」，保留摘要。 |

### 完成判据

- [x] 单测：Assign 后孙进程在 Job 内；`Terminate` 后孙进程随树消失（用真实孙进程：插件 spawn `cmd.exe /c ping -t 127.0.0.1`）。
- [x] spawn 严格序错误注入：Assign 失败（测试用已关闭句柄）→ 启动中止、无孤儿进程。
- [x] harness 新增「进程树回收」用例（spawntree-go）：内核杀插件 → 孙进程不存在（M1 Job 落地后此断言合法，不再受 M0 降级约束）。
- [x] `mem_bytes>0` 时叠加 Job 内存上限（单测覆盖：内存上限经 python 子进程验证，见 PROBLEMS.md 环境事实）。

## 2. B 段：P3 ResourceMap 真实现（§9.1–9.3，P3 关闭）

### 文件清单

| 文件 | 职责 |
| --- | --- |
| `kernel/internal/resources/manager.go`（新包） | `ResourceMap` 统一抽象：`Entry{ID, Kind(tool|model), State, RefCount, Backend, StopPolicy, LastActiveAt}`；**状态枚举按 Kind 分开定义**（tool: registered→running→registered；model: unregistered→loading→ready/failed，§9.1 MUST「不做统一枚举」，`State` 读取前断言 Kind）；`Acquire(id)`（kind==model && Backend!="" → 级联 `Acquire(Backend)` + ensureModel；tool → 在跑则复用仅 +1，否则 spawnOrReuse）；`Release(id)`（RefCount--；model 归零 → 卸载不删盘 + `Release(Backend)`；tool 归零 → `applyStopPolicy`）；**`Entry.LastActive()` 与 `StopPolicy.Mode` 首版真实现，不做桩**（§9.3）；§9.3 真值表 4 行组合全实现（`refCount>0` 任意策略、`=0`×resident、`=0`×idleTimeout、`=0`×onDemand），tool/model 双列行为断言（共 8 格）。 |
| `kernel/internal/resources/manager_test.go` | 真值表 4 行 × 2 列共 8 格行为遍历 + 引用计数级联（多模型 backend 计数）+ 空闲到点关闭（短超时计时）+ onDemand 立即释放 + 复用不重开（spawn 计数断言）。 |
| `kernel/internal/app/app.go`（改） | §6.1 ⑥ `resources.NewManager()` 真装配（M0 是占位）。 |
| M1 边界标注：model 的**权重加载/backend 启动**（ollama 等）属 M3（§18 M3 行），M1 落状态机 + 引用计数 + 卸载语义，权重路径以 `E_MODEL_NOT_READY` 明确返回。gate.model_* 接线（Check local_model → ResourceMap）在 C 段权限引擎完成。 |

### 完成判据

- [x] 真值表单测全过（§9.3 全 4 行 × 2 列共 8 格）。
- [x] tool 空闲回收：Acquire → 空闲 → idleTimeout 到点 → 进程关闭（单测短超时计时覆盖；§9.3 真值表行为断言）。
- [x] 复用语义：两次 Acquire 只派生一次进程；两次 Release 后进程才停。
- [x] `LastActive()` 随使用刷新（Acquire/Call 后时间戳推进，单测）。

## 3. C 段：P4 权限引擎强制接线表全覆盖（§13.2，P4 关闭）

### 文件清单

| 文件 | 职责 |
| --- | --- |
| `kernel/internal/perms/perms.go`（改） | Gate 补全 §13.2 接口：`Check(pluginID, perm)`（授权即过；未声明 → `E_PERMISSION_DENIED`；已声明未授权 → `E_PERMISSION_DENIED` + 提示授权路径）、`CheckDeclared`、`Authorize`（仅限已声明项，写 perms.json）、`Revoke`（撤销即时生效）、`Audit(pluginID)`（审计事件列表，保留 20 条）、`IsHighRisk(perm)`（file_write/execute_command/spawn_process，**有真实调用点**：Authorize 前置二次确认标记）。持久化 perms.json 结构（授权集合 + 审计）。 |
| `kernel/internal/lifecycle/gates.go`（新） | `gate.*` 方法实现（§5.6 方法表 + §13.2 接线表）：`gate.file_read`（分页 offset/limit）、`gate.file_write`、`gate.file_exists`（同样 Check）、`gate.execute_command`（**不经 shell**、15s 默认超时、产物进程纳入 Job 树）、`gate.net_request`（统一出网代理：`http.Client` 最小实现 GET/POST/JSON，按 `net`/profile 放行；插件不得自建 socket——SDK 侧只暴露此通道）、`gate.spawn`（内核代生、纳入 Job 树、插件拿不到句柄）、`gate.model_*`（acquire/release/ensure/list，接 B 段 ResourceMap）、`gate.capture_screen`/`gate.capture_audio`（M1 内核侧注册 + Check；**采集动作本体属 M2 宿主**，M1 返回 `E_METHOD_NOT_FOUND` 级明确错误并在 PROBLEMS.md 记录）。每个实现入口第一行 `g.Check(pluginID, perm)`。 |
| `kernel/internal/transport/session.go`（改） | `routePluginRequest` 接 `gate.*` 方法路由（插件→内核方向已有分发点）。 |
| `kernel/internal/perms/wiring_test.go`（新） | **CI 静态检查**：`go/parser`+`go/ast` 扫描 `kernel/` 源码，收集全部 `Check(`/`CheckDeclared(` 调用点中的 perm 字面量参数，断言 8 位（file_read/file_write/network/execute_command/local_model/spawn_process/screen/mic）**每位至少一个调用点**，且 gate.* 方法名与接线表一一对应。缺位/错名即测试失败（§18 M1 验收词「权限位 CI 静态检查过」）。 |
| `kernel/internal/perms/perms_test.go`（补） | 授权/撤销/未声明拒绝/高危位二次确认/审计/持久化 round-trip。 |

### 完成判据

- [x] `go test ./kernel/internal/perms -run TestWiring` 过（AST 静态检查 8 位全覆盖 + IsHighRisk 调用点）。
- [x] harness：未授权 `gate.file_read` → `E_PERMISSION_DENIED`；harness 预写 `state/perms.json` 授权后成功（hello-go 加 file_read 权限用例）。
- [x] `gate.execute_command` 不经 shell（含空格参数不注入）、产物进程在 Job 树内（lifecycle/gates_test.go 4 项：拒绝响应/不经 shell/超时回收/孙进程随 Job 清树）。
- [x] 声明移除自动收回授权（manifest 变更 → 授权失效，单测）。
- [x] 高危位 `IsHighRisk` 真实调用点存在且 Authorize 路径命中（静态检查 + 单测）。

## 4. D 段：P2 依赖 Provider 全量（§8.1–8.4，P2 关闭）

### 文件清单

| 文件 | 职责 |
| --- | --- |
| `kernel/internal/runtime/provider.go`（改） | §8.1 接口全量：`Plan`（jsonHash = sha256(codeDeps 规范化序列化) 64hex；lockHash = sha256(lockfile 内容)[:16]；CacheDir = `runtime/<langTag>-<interpVersion>-<lockHash8>`——**解释器版本进目录名**，§8.3 MUST）、`Install(ctx, mf, plan, progress)`（事务化：`cacheDir.tmp-<rand>` → 完成原子 rename；失败清理重试 3 次；progress 回调广播 `plugin.deps.progress`）、`Resolve` 返回带 venv/环境变量的 ExecSpec。 |
| `kernel/internal/runtime/python.go`（新） | uv 探测（`OCTRUN_UV` env → `bin/uv.exe` → PATH，全失败 `E_DEPS_MISSING` + 提示）；`GenerateLock`：`uv pip compile requirements.txt → start.lock`（jsonHash 变化或 lock 缺失时）；`Install`：`uv venv`（优先随包托管 CPython `runtime/python/`）→ `uv pip install -r requirements.txt`；幂等判据 = venv 完整 + 依赖全装（`uv pip check` 通过），半装 venv 判未就绪补装（§17-6）；镜像源 `deps.index` 注入 `UV_DEFAULT_INDEX`。 |
| `kernel/internal/runtime/node.go`（新） | pnpm 探测（缺失时内核下载单文件 pnpm 到 `runtime/tools/pnpm/`，sha256 校验）；复用 `pnpm-lock.yaml`（不强制生成，§8.3）；`Install`：`pnpm install --prod --ignore-scripts`；幂等判据同上。 |
| `kernel/internal/runtime/noop.go`（改） | go/rust：Plan 直返（无依赖面），Resolve 直跑 entry。 |
| `kernel/internal/lifecycle/plugin.go`+`manager.go`（改） | spawn 前：`Plan` → 缓存目录就绪检查 → 未就绪置 `depsState:preparing`（四态 ready/missing/preparing/error 写入 registry）→ **后台安装不阻塞其他插件** → 装完自动转启动（§8.3 MUST）；`progress` 回调经 `plugin.deps.progress` 事件广播（§8.3）；失败重试 3 次转 `depsState:error`（§8.3：重试后 disabled）。锁文件变更但 jsonHash 未变 → 按新 lock 重装（变化矩阵全 4 格覆盖）。 |
| `kernel/internal/runtime/provider_test.go`（新） | 变化矩阵 4 格单测 + 事务化（半装目录 → 补装）+ 缓存复用 + 解释器版本进目录名。 |
| `examples/hello-py`（改） | manifest 增 `codeDeps`（声明 1 个小依赖，如 `charset-normalizer`；`requirements.txt` + **预生成 `start.lock` 入库**——离线优先 §15.1：lock 随包）。 |
| `examples/hello-node`（改，可选） | 增 `codeDeps` + `pnpm-lock.yaml` 入库。**SKIP 条件 = CI 网络可达**（pnpm 安装 + registry 下载不可达则 harness 用例 SKIP 并标注）；Node Provider 逻辑以单测覆盖（pnpm 探测/参数传递/事务化，安装器注入 mock），Python 为 Provider e2e 主路径。 |

### 完成判据

- [x] hello-py 声明依赖 → 首次 spawn：`depsState preparing → ready`，venv 落在 `runtime/py-3.1x-<lockHash8>/`，进度事件广播（harness deps-py）。
- [x] 二次启动（同 root）：缓存复用，无第二次安装（deps-py：stop→start 无新增 progress 事件）。
- [x] 变化矩阵 4 格单测全过；半装 venv 判未就绪补装（§17-6 场景单测）。
- [x] 无 uv 环境 → `E_DEPS_MISSING` + 插件 `depsState:error`（harness deps-missing-py 用 PATH 污染模拟）。
- [x] `deps.index` 镜像配置对所有安装路径生效（单测注入假 index 验证参数传递）。
- [x] 安装不阻塞其他插件（harness deps-parallel：慢安装插件 + 同 root noop 插件正常 spawn 握手）。

## 5. E 段：P6 busy 合规巡检（§6.5-3，P4 关闭）

### 文件清单

| 文件 | 职责 |
| --- | --- |
| `kernel/internal/lifecycle/plugin.go`（改） | `Call` 入口维护在途表 `inflightStart map[seq]inflightCall`（与现有 inflight 计数同生命周期，含 `inflightOver` 阈值过滤）。 |
| `kernel/internal/lifecycle/busy.go`（改） | 巡检（heartbeatRound 内）：在途调用持续 > `limits.request_timeout_ms/2` 且 `busyUntil` 零值（未声明 busy）→ JSONL warn 记 `E_BUSY_UNDECLARED`（warn 级**不杀**，§6.5-3）+ registry audit + `plugin.health` 事件广播（「插件健康」面板数据源；面板 UI 属 M2 宿主）。已声明 busy 的在途调用豁免。 |
| `schema/rpc.schema.json`（改） | events 增 `plugin.health`（data: pluginId/status/method/inflightMs/thresholdMs）→ protogen 重新生成 `EventPluginHealth`。 |
| `examples/hello-go/main.go`（改） | 新增 `echo-slow`（首 echo 挂 5s 不声明 busy）与 `echo-slow-busy`（先 sdk.busy 再慢）模式。 |
| `examples/hello-go/manifest.json`（改） | `limits.request_timeout_ms: 2000`（巡检阈值 = 1s）。 |
| `test/harness/cases.go`（改，I 段配套） | 用例：`echo-slow` 模式（插件 SDK 挂起 5s 不声明 busy，request_timeout_ms 设 2s → 阈值 1s）→ 断言 JSONL `E_BUSY_UNDECLARED` warn 出现且**进程不被杀**；对照：`echo-slow-busy` 模式（用 SDK busy 上下文）→ 断言无该 warn。 |

### 完成判据

- [x] 未声明 → warn 出现、进程存活；声明 → 无 warn（harness busy-undeclared-go / busy-declared-go 对照 PASS）。
- [x] 阈值 = `request_timeout_ms/2` 精确生效（manifest 设 2s，1s 内完成调用不触发，单测 TestBusyScanThreshold）。

## 6. F 段：P7 RPC 参数 JSON Schema 校验（§5.6 MUST，P7 关闭）

### 文件清单

| 文件 | 职责 |
| --- | --- |
| `tools/protogen/internal/emit/params.go`（新） | 生成器新增：从 `rpc.schema.json` 提取每个 `methods[].params` 子 schema（`$ref` 递归展开为内联快照，自包含），产出 `kernel/pkg/protocol/method_params.json`（embed）。 |
| `tools/protogen/internal/gen/validate.go`（改） | `ParamsCrossValidate` + `collectRefs`：方法表 params 引用必须存在（悬空 `#/defs/*` → 生成期报错，与 errors 引用校验同风格）。 |
| `tools/protogen/internal/emit/emit.go` / `embed.go`（改） | 流水线接入 ParamsFile；embed 增 `MethodParamsJSON []byte`（//go:embed method_params.json）。 |
| `tools/protogen/main_test.go` + `testdata/gold/method_params.json.golden`（改/新） | 生成物纳入 golden（幂等）；悬空 `$ref` 负例（TestParamsCrossValidateNegative）。 |
| `kernel/pkg/protocol/embed.go`（改） | embed 增 method_params.json（生成）。 |
| `kernel/internal/validate/params.go`（新） | 编译 method_params 各子 schema（qri-io/jsonschema），`ValidateParams(method, params) *errs.Error`（无 params 声明的方法跳过；params 类型不符 → -32602 `E_INVALID_PARAMS`；null/缺省按空对象）。 |
| `kernel/internal/ipc/server.go`（改） | route 入口统一：`ValidateParams(method, env.Params)` → 失败返回 -32602（替换 M0 手工必填校验，requirePluginID 已删）。 |
| `kernel/internal/transport/session.go`（改） | 插件→内核方向（sdk.busy/event.emit/gate.*）同样校验。 |
| `schema/rpc.schema.json`（改） | M0 已定义完整（sdk.busy/event.emit/plugin.call/kernel.stats 均有 params schema），本段无改动；gate.* 参数细化随 H 段 SDK 落地。 |
| `kernel/internal/validate/params_test.go` | 非法 params（缺必填/类型错/未知字段/非法 JSON）→ -32602；合法 → 过；未注册方法跳过。 |
| `test/harness/cases.go`（改，I 段配套） | 用例 invalid-params-go：plugin.call 缺 pluginId → -32602；plugin.start 未知字段 → -32602；合法调用不误伤。 |

### 完成判据

- [x] harness 用例：`plugin.call` 缺 `pluginId` → `-32602 E_INVALID_PARAMS`（schema 驱动，不再是手工校验）；`plugin.start` 带未知字段 → 同样 -32602（invalid-params-go PASS）。
- [x] 生成器交叉校验：rpc.schema.json 中任何 params `$ref` 悬空 → protogen 报错（TestParamsCrossValidateNegative 注入坏 schema）。
- [x] `just gen` 幂等（新增生成物 method_params.json 纳入 golden：TestGoldenMethodParams）。

## 7. G 段：P8 kernel.stats（§5.6 表，P8 关闭）

### 文件清单

| 文件 | 职责 |
| --- | --- |
| `kernel/internal/lifecycle/manager.go`（改） | `Stats() KernelStats`：plugins（登记数）、running（fsm StateRunning 计数）、crashes24h（registry audit 24h 窗口内 `crashed`/`E_*` 终止类条目计数）、memBytes（running 插件 Job 内存查询聚合——依赖 A 段 Job；无 Job 数据时 0 并注记）；`within24h` 窗口判定。 |
| `kernel/internal/jobobj/job_windows.go` / `job_unix.go`（改） | `(j *Job) QueryMemory()`：Windows 经 QueryInformationJobObject 读 PeakJobMemoryUsed；Unix 备用路径恒 0（文档外扩展）。 |
| `kernel/internal/lifecycle/plugin.go`（改） | `MemBytes()`（Job 峰值内存读取，Job 未建/查询失败时 0）。 |
| `kernel/internal/ipc/server.go`（改） | route `kernel.stats` → `{plugins,running,crashes24h,memBytes}`（§5.6 表响应要点）。 |
| `schema/rpc.schema.json` | `kernel.stats` result 定义 M0 已存在（F 段核对无需改动）。 |
| `kernel/internal/lifecycle/stats_test.go`（新） | within24h 边界单测 + Stats 汇总口径单测。 |
| `test/harness/`（改，I 段配套） | stats-go 用例 + TestKernelStatsEmpty（空 root）；crashCase 内加 crashes24h ≥ 1 断言。 |

### 完成判据

- [x] harness T8 用例：空 root → `{plugins:0,running:0,...}`（TestKernelStatsEmpty）；hello-go 启动后 → `plugins:1,running:1`（stats-go）；crash 用例后 crashed24h ≥ 1（crashCase 内断言）；memBytes > 0（Job 查询真实值，stats-go PASS）。
- [x] 单测：24h 窗口边界（23h59m 计入、24h1m 不计，TestWithin24h）；Stats 汇总口径（TestStatsAggregate：crashed/E_* 24h 窗口计数，25h 前与普通条目不计）。

## 8. H 段：P5 三端 SDK + iframe 桥 + hello×3 迁移（§11，P3 关闭）

### 文件清单

| 文件 | 职责 |
| --- | --- |
| `sdk/go/sdk.go`（新） | §11.4：`Main(handlers map[string]Handler)`（首行 `log.SetOutput(os.Stderr)` + 接管 stdout、握手、读循环、**ping/shutdown 快路径独立 goroutine**、写锁串行化）；`Run(ctx, pluginDir, main)`；`Channel{Call/Emit/Busy}`；`Gate` 客户端（read_file/write_file/file_exists/exec/net_request/model_ensure/spawn）；`HomeDir/DataDir/CacheDir`（读 OCT_* 环境变量）；`Busy(ctx, max)(release)`。**测试钩子（§14.2 需要）**：`MainOpts{HELLOMode string}` 或 `WithTestMode(mode)` 支持 7 模式坏帧注入（生产插件不感知；contaminate/oversize/silent/wrongtoken 经此注入）。 |
| `sdk/python/oct_sdk/__init__.py`（新） | §11.2：导入即接管 stdout（win32 `reconfigure(encoding="utf-8")` 显式设置）、`run(main, args)`、`@register(method)`、`channel.{call,emit,busy}`、`busy(max_ms)` 上下文管理器（§6.5-4 禁止手工 enter/exit）、`gate.*`、`home_dir/data_dir/cache_dir`、fd3 结构化 logger；测试模式钩子同上。 |
| `sdk/node/oct-sdk/index.js`（新） | §11.3：`run(handler, args)`、`register`、`channel`、`gate`、`busy(maxMs, fn)`、`homeDir/dataDir/cacheDir`；**console 七方法全量重写 stderr**（log/info/debug/warn/error/dir/table/trace，§11.3/§17-3）；测试模式钩子同上。 |
| `sdk/js-frame/oct-frame.js`（新） | §11.5 iframe 桥 SDK：`octFrame.connect()`（等待宿主 `oct.hello` 含会话子 token——M1 只落 SDK 侧协议与 `rpc/on` 客户端实现 + 白名单过滤函数），宿主接入属 M2（§12.3）。配套 `oct-frame.test.js` 单测（帧构造/白名单/审计过滤）。 |
| `examples/hello-go/main.go`（重写） | **全部改用官方 SDK**：`sdk.Main(map[string]sdk.Handler{"echo": ...})` + SDK 测试模式钩子承载 7 模式；删除全部手写 NDJSON/握手/读循环代码。 |
| `examples/hello-py/main.py`（重写） | 同上（`from oct_sdk import ...`，PYTHONPATH 注入 sdk 目录——本地开发经 harness 设置，打包布局 §15.1 `resources/sdk/`）。 |
| `examples/hello-node/main.js`（重写） | 同上（Node 相对路径 require sdk）。 |
| `sdk/*/README.md` | 三端 API 对齐说明 + 差异仅限语言习惯层。 |

### 完成判据

- [x] **hello×3 源码零协议帧**：CI 静态检查（`test/harness/sdkcheck_test.go`）grep `jsonrpc`/`$/handshake`/`sdk.busy` 字面量在 examples/hello-* 中为 0 命中（协议细节全在 SDK 内）；7 模式行为经 SDK 测试钩子保持。
- [x] 坏帧矩阵 21 用例全过（go/py/node × normal/contaminate/oversize/wrongtoken/silent/busyexceed/crash；迁移后行为不回归，全量 harness 87.3s）。
- [x] SDK 单测：ping 快路径（业务 handler 阻塞 5s 时 ping 仍 500ms 内应答，独立 goroutine 验证）；busy 上下文管理器自动配对；写锁串行化（多 goroutine 并发 emit 无半帧）；console 全量改道（文档清单实际八个方法 log/info/debug/warn/error/dir/table/trace，按清单超集实现并单测覆盖八个）。
- [x] 三端 API 对齐：同名能力（run/register/call/emit/busy/gate/paths）各自存在且语义一致（TestSdkApiAlign 对齐测试清单）。
- [x] 桥 SDK 单测过（白名单过滤 + 审计回调，7 项）。

## 9. I 段：harness / CI 扩展 + 验收

### 文件清单

| 文件 | 职责 |
| --- | --- |
| `test/harness/cases.go`/`harness.go`（改） | 新增用例：① 进程树回收回归（A 段已落地）；② gate 权限拒绝/授权（C 段）；③ deps 安装/缓存复用/不阻塞（D 段）；④ busy 合规 ×2（E 段）；⑤ 参数校验 -32602 ×2（F 段）；⑥ T8 kernel.stats（G 段）。HELLO_MODE 新增 `echo-slow`/`echo-slow-busy` 模式（SDK 测试钩子）。 |
| `test/harness/sdkcheck_test.go`（新） | 静态检查：examples/hello-* 零协议字面量（H 段判据）。 |
| `.github/workflows/e2e.yml`（改） | 增：`perms TestWiring`（权限位静态检查）、SDK 化检查、deps 用例（CI runner 需 uv/pnpm 或注入 SKIP 条件）。 |
| `justfile`（改） | 增 `sdk-check`（hello×3 零协议帧 + 三端对齐检查）、`test-perms`（接线表静态检查）目标名并回写《新项目设计.md》§4.4（与 M0 的 test-contract 同款处置）。 |
| `docs/PROBLEMS.md`（改） | P1–P4 关闭记录；M1 新遗留：gate.capture_* 采集动作待 M2 宿主、model 权重加载待 M3、静态服务待 M2、宿主信道 WS 待 M2（见交接）。 |
| `docs/ACCEPTANCE-M1.md`（新） | 验收自检报告（M1 完成后）。 |

## 10. 验收命令（M1 收尾实测）

```powershell
# ① 构建门禁（§18 M1 行「just build 全绿」；本机无 gcc 时 race 仅 CI）
just build                        # vet + compile + test -race（CI runner 装 mingw）

# ② 生成一致性（rpc.schema.json 变更后）
just gen
git diff --exit-code -- . ':!新项目设计.md'

# ③ 权限位静态检查（§18 M1 行「权限位 CI 静态检查过」）
go test ./kernel/internal/perms -run TestWiring -v     # 8 位 × gate.* 全覆盖断言

# ④ SDK 化静态检查（hello×3 零协议帧）
go test ./test/harness -run TestHelloUsesSDK -v

# ⑤ 坏帧矩阵 + M1 新用例（hello×3 官方 SDK 下全过）
just test-contract                # 22 旧用例 + 约 10 新用例

# ⑥ Provider e2e（安装/缓存复用/事务化/不阻塞）
go test -count=1 -timeout 600s ./test/harness -run 'TestContractMatrix/deps' -v

# ⑦ octctl validate（hello manifest 变更后正例 + fixtures 负例）
just validate

# ⑧ Job 树回收单测 + harness
go test -count=1 ./kernel/internal/jobobj -v

# ⑨ perf 预算（§2.5：冷启动 <100ms、spawn→握手 P50<800ms、事件广播 P50<50ms）
#    harness cold-start 日志 + 事件广播计时（M0 已有采样脚本，M1 补广播端到端计时）

# ⑩ 版本注入抽查
octd --version                    # superware/2.0.0+<commit>
```

## 11. 不做（M1 明确排除，防范围漂移）

- `octctl runtime gc`（§8.4 GC 命令）——用户 8 项未含，缓存布局已落、GC 命令随 M2+（记录 PROBLEMS.md）。
- model 权重加载 / backend 启动 / models-root 解析（§9.4–9.7）——属 §18 M3 行；M1 只落 ResourceMap 抽象与状态机。
- `gate.capture_screen/capture_audio` 采集动作本体——OS 采集由宿主执行（§13.2），宿主 M2 落地；M1 内核侧注册 + Check + 明确错误码。
- 静态服务（§6.9）与宿主信道 WS（§2.4/§3.6）——M2（见交接）。
- 遥测（§14.3）、凭据治理 DPAPI（§13.3）——后续里程碑。

## 12. 交接注意事项（M2 宿主接手前必读）

1. **宿主信道切回 WS（§2.4/§3.6）**：M0/M1 宿主信道为裸 TCP NDJSON（文档外降级，PROBLEMS.md 已记录）。M2 宿主联调时 `ipc/server.go` 传输层替换为 WS（`127.0.0.1` 随机端口 + 32B hex token，auth 行格式不变）；**同端口承载 §6.9 静态服务**（WS 升级失败回退 HTTP 静态文件）。切换点收敛在 ipc 包，manager/lifecycle 不感知。harness 的 TCP 宿主客户端需同步抽成 transport 接口（M2 首项任务），否则坏帧矩阵在 WS 下不可跑。
2. **iframe 桥**：`sdk/js-frame/oct-frame.js` M1 已备（rpc/on/白名单过滤），M2 宿主接入「iframe → 渲染层 → ipcRenderer → 主进程 → WS → 内核」转发链（§3.6）；会话子 token 由宿主签发（≠ 内核 token ≠ 插件握手 token，三种 token 分置，勿混）。
3. **Job 树约束不变**：M2 宿主进程**不得**纳入插件 Job；`gate.spawn` 代生进程必须继续走 jobobj 包（P1 后所有内核派生路径统一入口，M2 宿主 spawn octd 用普通 exec）。
4. **依赖缓存与打包**：§15.1 打包需携带 `runtime/python/` 托管 CPython 与已装 venv（离线优先）——M2 打包流水线引用 C 段 cacheDir 布局，不要另起目录约定。
5. **内核 token 语义**：WS 化后 token 仍只经 stdout auth 行传递（§2.4），不要因宿主改造把 token 落盘或写配置。

## 13. 提交与验收纪律

- A–I 每段独立 commit（段内问题与 commit 绑定，§4.4）；段完成即跑该段判据清单 + 全量回归。
- 全部段完成后交 `docs/ACCEPTANCE-M1.md`（对照 §18 M1 行 + 本计划 §10 十条验收命令实测输出 + 每 P 项判据逐条勾稽），用户审完再进 M2。
- 发现文档内部矛盾先指出询问，不擅自决定（项目规则 4）。
