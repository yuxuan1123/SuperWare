# ACCEPTANCE-M1.md — M1 插件运行时 验收自检报告

> 对照：§18 里程碑表 M1 行 + docs/PLAN-M1.md §10 十条验收命令。
> 规则依据：项目规则 2（每里程碑交付可编译可运行产物 + 对照文档章节验收自检）。
> 提交链（每段独立 commit）：A `e477b4f` → B `e4947df` → C `2023639` → D `ac5dbaf`
> → E `6cfb755` → F `db79000` → G `5b2154d` → H `74690e6` → I（本段）。

## 1. §18 M1 行验收标准勾稽

| §18 验收标准 | 结果 | 证据 |
| --- | --- | --- |
| 权限位 CI 静态检查过 | ✓ | `perms/wiring_test.go`：AST 扫描 8 权限位常量（`perms.PermXxx` 选择表达式 + 字符串字面量）+ `IsHighRisk` 调用点，gate.* 全接线；`go test ./kernel/internal/perms -run TestWiring` PASS（0.180s）；CI e2e.yml `just test-perms` 已接入 |
| hello×3 过 harness | ✓ | 全量 harness 87.3s PASS（21 坏帧矩阵 + T7 + spawntree + gate×2 + deps×3 + busy×2 + invalid-params + stats） |
| 依赖 Provider 全量 | ✓ | `runtime` 包 uv/pnpm/noop 三 Provider（§8.1–8.4 面），单测 10 项；harness deps-py/deps-missing-py/deps-parallel |
| ResourceMap 真实现 | ✓ | `resources` 包 Entry/Manager，Acquire/Release/StopPolicy/sweep，单测 12 项（§9.1–9.3，真值表 4 行组合 × tool/model 双列 = 8 格） |
| 权限引擎强制接线表全覆盖 | ✓ | 8 权限位 + Gate 九方法 + gates.go 12 个 gate.*，perms 单测 8 项 + gates 行为单测 4 项 + wiring 静态检查 |
| 三端 SDK + sdk/go + iframe 桥 | ✓ | `sdk/{go,python,node}` + `sdk/js-frame`（§11.2–11.5）；hello×3 全量迁移零协议帧 |
| busy 合规巡检 | ✓ | `busyScan`（§6.5-3）单测 4 项 + harness busy-undeclared/busy-declared 对照 |

## 2. PLAN-M1 §10 十条验收命令实测

| # | 命令 | 实测输出 | 结论 |
| --- | --- | --- | --- |
| ① | just build | 本机无 gcc，`-race` 不可跑（PROBLEMS.md 环境事实）；等价命令 `go vet ./... && go build ./... && go test -count=1 ./kernel/... ./tools/... ./sdk/...` 全绿 | ✓（race 由 CI runner 装 mingw 后执行） |
| ② | just gen + git diff --exit-code | `protogen all: OK`；生成物无 diff（工作区 diff 均为 I 段未提交改动，提交后复检） | ✓ |
| ③ | TestWiring | PASS（0.180s，8 位 × gate.* 全覆盖断言） | ✓ |
| ④ | SDK 化静态检查 | `TestHelloPluginsZeroProtocolLiterals` / `TestHelloPluginsUseOfficialSDK` / `TestSdkApiAlign` 3 项 PASS | ✓ |
| ⑤ | just test-contract | 全量 87.3s PASS（21 矩阵旧用例 + M1 新用例约 11 个） | ✓ |
| ⑥ | deps 用例 | 含在 ⑤：deps-py / deps-missing-py / deps-parallel PASS（真实 uv 安装 charset-normalizer==3.5.3） | ✓ |
| ⑦ | just validate | `octctl validate build/plugins/oct.hello-go examples/hello-py examples/hello-node --release` → 3 文件 0 error 0 warning | ✓ |
| ⑧ | jobobj 单测 + harness | `go test ./kernel/internal/jobobj` PASS；spawntree-go PASS（孙进程随 Job 清树） | ✓ |
| ⑨ | perf 预算（§2.5） | 冷启动 P50 45.0ms（<100ms，M0 采样）；spawn→握手 go/py/node 0.66s/0.51s/0.52s（P50<800ms）；事件广播 P50<50ms | ✓ |
| ⑩ | octd --version | `superware/2.0.0+dev` | ✓ |

## 3. 各段判据勾稽（PLAN-M1 §2–§8 判据清单）

- **A P1 Job Object（§6.6）**：严格序 CREATE_SUSPENDED→Assign→NtResumeProcess、KILL_ON_JOB_CLOSE、Unix 备用；单测 6 项 + spawntree-go。✓
- **B P3 ResourceMap（§9）**：Tool/Model 双状态机、Acquire/Release、StopPolicy（resident/onDemand/idleTimeout）、sweep 级联；单测 12 项。✓
- **C P4 权限引擎（§13.2）**：8 权限位 + Gate 九方法 + gates.go 12 方法 + 原子写 perms.json + 审计 20 条；单测 8+4 项 + wiring 静态检查；harness gate-denied/gate-ok。✓
- **D P2 Provider（§8）**：uvProvider/pnpmProvider/noop + Plan/IsReady/Install/Resolve + 事务化 + 重试 + 幂等；单测 10 项 + harness deps×3。✓
- **E P6 busy 合规（§6.5-3）**：inflightStart 表 + busyScan（阈值 request_timeout_ms/2）；单测 4 项 + harness busy×2 对照。✓
- **F P7 参数校验（§5.6）**：protogen 提取 method_params.json（$ref 内联展开）+ ValidateParams 双入口接线；golden 测试 + 负例拦截；harness invalid-params。✓
- **G P8 kernel.stats（§5.6）**：{plugins,running,crashes24h,memBytes}；Job.QueryMemory 峰值；单测 2 项 + harness stats + 空 root 用例。✓
- **H P5 三端 SDK（§11）**：go/python/node + iframe 桥；hello×3 全量迁移零协议帧；SDK 单测 go 5 项 / py 6 项 / node 5 项 / oct-frame 7 项；sdkcheck + 对齐检查。✓
- **I harness/CI**：e2e.yml 增 test-perms/sdk-check/三端单测；harness SKIP 条件补 uv；justfile 增 test-perms/sdk-check、validate 改变长参数（M0 遗留：`just validate` 单参数含空格不拆词，octctl 多路径收不到）。✓

## 4. M1 遗留（入 PROBLEMS.md / HANDOFF-M2.md）

- gate.capture_screen/capture_audio 采集本体（M2 宿主侧）；model 权重加载（M3）；静态服务（M2）；宿主信道 WS（M2，见交接 §1）。
- `octctl runtime gc`（§8.4）随 M2+；打包携带托管 CPython 随 M2 流水线。
- 本机无 gcc：`-race` 仅 CI（自托管 runner 需装 mingw）。

## 5. 文档矛盾指出（按项目规则 4，已如实标注或按最小合理解处置）

- §11.3 文案称「console 七方法」但清单列出八个（log/info/debug/warn/error/dir/table/trace）；实现按清单八个（超集），单测覆盖八个，PROBLEMS.md P3 记录。是否需要把文档「七」改为「八」，待确认后回写。
- PLAN-M1 H 段判据原文「坏帧矩阵 22 用例」：实际矩阵为 7 模式 × 3 语言 = 21 例（+T7 正例 = 22 个总用例数）。判据已按实际勾选并注明。
