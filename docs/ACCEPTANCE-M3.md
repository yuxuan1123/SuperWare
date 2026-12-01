# M3 验收自检（§18 M3 行 + PLAN-M3 §6 判据）

> 依据：§18 里程碑表 M3 行；PLAN-M3 A–F 段完成判据；§9.4–9.7、§10、§3.5、§5.6。
> 口径：验收命令全部本机 Windows 实测（2026-12-01）；CI 四 job（build/verify/contract/ui）
> 真机结果见 §5（push 后触发，报验时回填）。
> M3 commit 链（新→旧）：`f82660e`(E) → `4146093`(D) → `1e62c84`(C-fix) → `ac8a16e`(C) →
> `a945179`(B) → `b4d49c6`(A) → `20f8d09`(M3 准备)。
> D+E push 放行：2026-12-01 用户验收后放行（`1e62c84..f82660e`）。

## 1. §18 M3 行验收标准（自动检查）三项

| 验收行 | 载体 | 实测 |
| --- | --- | --- |
| graph.path 正确性测试 | B 段判据 + harness `graph-path` 用例 | ✅ `a945179`：graph_test 边三型分类/Dijkstra 最短路径/可达集全绿；harness 两/三插件链式 conversions（**中间跳 lazy**）→ `registry.graph.path` 逐跳 `{pluginId,method,estMs}` 最短路径 + lazy 中间跳 ensureRunning 自动拉起 + `registry.call graph:"shortest"` 端到端；失败路径 `data.hop` 指向失败跳；热插拔 graph.edges 同步消失（B-4/B-5 验收实测） |
| handover 测试 | D 段判据 + harness `switch-handover` 用例 | ✅ `4146093`：handover_test 窗口 `max(10s, coldStartMs+5s)`/300s 硬上限/显存账三格全绿；harness TestModelsSwitchOverlap/SerialBudget/SerialUnset（overlap + serial×2）+ TestModelEnsureEndToEnd（ensure 端到端 4 用例）全过，D 段 harness 全量 94s 绿 |
| 无绝对路径 CI 检查 | C 段 release ⑧ + 负例 fixtures + CI verify 负例循环 | ✅ `ac8a16e`：`models-path-escape`（`../` 越界）+ `abs-path`（盘符，M1 复用）本机负例循环 10/10 exit 1；`./` 正例 octctl release 实测 PASS；判定单一来源 = `models.ClassifyModelPath`（validate ⑧ 与 D 段 ResolveModelPath 共用，无第二处实现） |

## 2. PLAN-M3 逐段判据

| 段 | 判据（摘要） | 状态 | 实测 / commit |
| --- | --- | --- | --- |
| A lifecycle 拆分 + manifest 全量视图 | vet+test(race) 全绿；ui-check 行数白名单豁免清零；lifecycle 全文件 <500 行；TestContractMatrix 全过；gen 零漂移；PROBLEMS 超限条关闭 | ✅ | `b4d49c6`；F 段复测：`just ui-check` 7/7（line-limit ok）、`just gen` 后 `git diff --exit-code`=0、TestContractMatrix 单跑 96.9s 全过、`just build` race 全量绿 |
| B 内核图服务 | graph_test/cache_test 全绿；harness graph-path（lazy 中间跳 + call 多跳）；失败 data.hop；热插拔；octctl graph mermaid | ✅ | `a945179`；§18 行「graph.path 正确性测试」✅（见 §1） |
| C models-root + 模型登记 | root_test 四级序；registry_test 聚合/pin；harness models-list/models-pin；负例 exit 1（10/10）；release ⑧ 路径语义 | ✅ | `ac8a16e`(+`1e62c84`)；§18 行「无绝对路径 CI 检查」✅（见 §1）；路径归属裁决方案 B（用户拍板） |
| D 能力链 + handover + 量化 | handover_test/quant_test/caps_test 全绿；harness switch-handover（overlap/serial×2）+ ensure 端到端；race 全量 | ✅ | `4146093`；§18 行「handover 测试」✅（见 §1）；harness 全量 94s 绿 |
| E 数据面 $/stream.* | server_test 全绿；harness stream-large/stream-overlimit/未声明拒绝；GOOS=linux 编译守门；坏帧矩阵回归；SDK 三端 stream 单测 | ✅ | `f82660e`；harness 全量 111.9s 绿；GOOS=linux `go build ./...` exit 0；SDK go/py 7/node 6 全绿 |
| F 验收自检 + CI 回写 | §18 三项全绿；just build/test-contract/validate-all/sdk-check/ui-check 回归；CI 四 job 真机全绿；ACCEPTANCE-M3 成文 | ✅（CI 见 §5） | 本 commit；判据见 §4 命令记录 |

## 3. 已知 flaky 记录（如实登记，M4 前修，不阻塞 M3）

| 条目 | 现象与机理 | 单跑证据 | 处置 |
| --- | --- | --- | --- |
| matrix oversize 偶发失败（M1 既有窗口，PROBLEMS「M3 A 段 harness matrix oversize 偶发失败」） | oversize 用例 20s 内无 running 事件（spawn 严格序挂起窗口撞上 case Fatal 后 cleanup 硬杀 octd，残留挂起态插件进程） | 2026-12-01 F 段单跑 `TestContractMatrix -count=1` **96.9s 全过**（含 oversize-go/py/node 全部子用例）；E-5 全量 harness 111.9s 全过；D 段 harness 94s 全过 | 挂 M4 前修：cleanup 先优雅停 octd 再 Kill + harness 兜底扫杀残留进程 |
| wrongtoken 审计时序偶发（M1 既有窗口，PROBLEMS「M3 C 段 harness TestContractMatrix/wrongtoken-node 偶发 flaky」） | 握手被拒行为正确（octd 日志可见），审计事件落盘异步与查询存在时序窗口 → 查询落空 | 同上单跑全过；行为本身正确，纯断言时序 | 挂 M4 前修：审计查询前加 waitFor 轮询/重试窗口，与 oversize 同批处理 |

## 4. 验收命令记录（2026-12-01 本机实测，F 段收口）

| 命令 | 结果 |
| --- | --- |
| `just build`（vet + compile + `go test -race ./...`） | ✅ 全绿：23 包 `ok`，0 FAIL，0 DATA RACE |
| `just test-contract`（`go test ./test/harness -count=1`） | ✅ 全量 111.9s 绿（坏帧矩阵 + graph-path/models-list/switch-handover/stream-\* 全过） |
| `just validate-all` | ✅ 三正例（oct.hello-go/hello-py/hello-node）0 error 0 warning |
| `just sdk-check` | ✅ `TestHelloPlugins\|TestSdkApiAlign` 18.2s ok |
| `just ui-check` | ✅ 7/7 全绿（browser-window/csp-exact/line-limit/color-font/token-placement + exec:sectionsgen + exec:icongen；tokengen check OK） |
| `just gen` 后 `git diff --exit-code` | ✅ exit 0 零漂移（protogen/tokengen/sectionsgen/icongen 生成物幂等） |
| 负例循环（本机） | ✅ models-path-escape + abs-path exit 1（C 段验收 10/10；CI verify job 目录扫描自动纳入） |
| `GOOS=linux go build ./...` | ✅ exit 0（E 段 UDS 分支编译守门） |
| `go test -run TestContractMatrix -count=1`（flaky 单跑取证） | ✅ 96.9s 全过（见 §3） |

## 5. CI 四 job（2026-12-01 真机，push `a1377d7` 触发）

| job | run | 结果 |
| --- | --- | --- |
| build | [46581314028](https://github.com/yuxuan1123/SuperWare/actions/runs/46581314028) | ✅ success |
| verify | [46581314036](https://github.com/yuxuan1123/SuperWare/actions/runs/46581314036) | ✅ success |
| contract | 同上（e2e run） | ✅ success |
| ui | 同上（e2e run） | ✅ success（**首跑失败 → rerun 后 success**） |

**ui 首跑失败记录（非代码问题，已定位并重跑通过）**：setup-go action 本体从
`codeload.github.com` 下载超时（HttpClient 100s 超时，3 次重试失败）；此时 runner
本地尚无 setup-go v5 缓存。build job 先跑成功、runner 缓存落盘后 rerun ui，
不再下载 → success。登记 PROBLEMS「M3 F 段 setup-go action 下载超时」。

## 6. PROBLEMS 关闭核查与 M4 前待办

**M3 关闭项**（带 commit）：
- 拆分豁免：`H 段 uicheck 行数豁免（M1 遗留）[已解决：M3 A 段]`——白名单清零，全仓行数零豁免（commit `b4d49c6`）；
- 生成物漂移：F 段实测 `just gen` 幂等零漂移（`git diff --exit-code`=0；E 段 protogen 已重跑，C 段 fix `1e62c84` 副本同步闭环）；
- 插件错误外来输入 panic：`[已修复：D 段]`（errs.PluginError 兜底，commit `4146093`）；
- crash 路径会话未关挂起：B-4 修复（OnCrash closeSession + data.hop int，commit `a945179`）。

**M4 前待办（保留挂账，不阻塞 M3）**：
1. oversize spawn 竞态（cleanup 优雅停 + 兜底扫杀，PROBLEMS「M3 A 段 harness matrix oversize」）；
2. wrongtoken 审计时序 flaky（查询前重试/轮询，PROBLEMS「M3 C 段 wrongtoken-node」）；
3. `env:` 模型路径语义授权 + ResolveModelPath 解析口径（KindEnvRef 明确报错，PROBLEMS「M3 D 段 env: 暂不支持」）；
4. 真实模型 backend（hy-mt-server 对接，mock ensurer 替换，PROBLEMS「M3 D 段能力链/交接」⑧）；
5. E′ 段面板 RPC 收口（plugin.import/remove、registry.list、plugin.details/settings、command.list、hotkeys、ui settings，PLAN-M3 §7 挂 M4）；
6. 其余存量：插件页字体 CORS（static.go）、审计查询时序（同 2）。
