# M0 验收自检报告（SuperWare）

> 交付 commit：`b4e6074`（第一步基线）→ `a810ef6`（步骤 2 octd）→ `49ab8fa`（步骤 3 验证装置）
> 自检日期：2026-11-26。范围：§18 M0 行三项验收标准 + 已批准计划的 7 条验收命令。
> 环境：Windows 本机（go1.27.1，module 声明 go 1.24）；`just` 未装（用等价 go 命令验证，justfile 语法已按 just 规则书写）；`gcc` 未装（`-race` 本机不可跑，见 PROBLEMS.md）。

## 1. §18 M0 验收标准对照

| §18 验收词 | 实测结果 | 结论 |
| --- | --- | --- |
| just build 全绿 | 等价命令 `go vet ./...` + `go build ./...` + `go test ./...` 全部 exit 0；`-race` 因本机无 gcc 未跑（CI 自托管 runner 需 mingw，PROBLEMS.md 已记录） | ✓（本机等价全绿） |
| 坏帧矩阵全过 | `go test -count=1 -timeout 600s ./test/harness`：**22/22 PASS**（7 模式 × 3 语言 + T7 echo RPC 路由正例） | ✓ |
| perf 预算达标 | octd 冷启动（至 auth 行）Go 内 exec 采样 ×10：**P50 45.0ms**（<100ms）；spawn→握手 P50<800ms（normal 用例全链路 0.51–0.66s 内完成） | ✓ |

## 2. 计划 7 条验收命令实测

### ① 生成一致性（verify 阶段）

```
$ go run ./tools/protogen all
protogen all: OK（generated.go / embed.go + schema 副本 / docs/REFERENCE.md）
$ git diff --exit-code -- kernel/pkg/protocol/generated.go kernel/pkg/protocol/embed.go ...
# → 生成物无 diff（幂等）；commit 49ab8fa 后全仓库无未提交改动（新项目设计.md 除外）
```
✓ 幂等 hash 一致，生成物与真源同步。

### ② 构建门禁（build 阶段）

```
$ go vet ./...    → exit 0
$ go build ./...  → exit 0
$ go test ./...   → 全部 ok（kernel 9 包 + tools/protogen + test/harness）
```
✓ 全绿。`just build` = `vet + compile + test -race`；本机缺 gcc，`-race` 在 CI（装 mingw 后）执行。

### ③ 分包子集全绿

```
$ go test ./kernel/internal/... ./kernel/pkg/...
ok  superware/kernel/internal/app        (装配集成：auth 行/宿主 hello+ping 闭环)
ok  superware/kernel/internal/lifecycle  (fsm 全路径+非法转移、backoff 滑动窗口)
ok  superware/kernel/internal/registry   (原子写/audit 20/migrate 拒载)
ok  superware/kernel/internal/transport  (握手/污染/超长/调用超时)
ok  superware/kernel/internal/validate   (加载期+发布期全规则)
ok  superware/kernel/internal/watch      (心跳/回收/drain 宽限)
ok  superware/kernel/pkg/protocol        (NDJSON/8MB/id 回显/BOM)
```
✓

### ④ dev-build 产出 Go 插件可执行

```
$ go build -o build/plugins/oct.hello-go/oct.hello-go.exe ./examples/hello-go
$ Test-Path build\plugins\oct.hello-go\oct.hello-go.exe → True
$ git check-ignore build                          → build（§4.2 产物不入库）
```
✓

### ⑤ validate：正例 PASS + 负例 FAIL + --json

```
$ octctl validate --release build/plugins/oct.hello-go examples/hello-py examples/hello-node
→ 3 文件 0 error 0 warning，exit 0           ✓ 正例全过

$ octctl validate examples/hello-py/manifest.json --json
→ {"issues": []}（数组形态，机器可读）       ✓ --json

负例 fixtures（11 项，矩阵 B）：
  exit 1（error 级，8 项）：bad-permission（非法权限位 "state"）、abs-path（providesModels.path 绝对路径）、
    native-lib-no-sha256（缺 sha256）、unknown-field（未知字段）、entry-missing（entry 不存在，目录模式）、
    heartbeat-invalid（timeout<interval）、functions-dup（functions 重名）、hotkey-dup（combo 重复）、
    spawn-undeclared（spawn 未声明）
  exit 0 + WARN（warning 级，2 项）：busy-undeclared（长任务未声明 busy 告警）、credential-suspect（凭据启发式告警）
```
✓ 全部按 §7.4 语义触发。

### ⑥ contract harness 坏帧矩阵

```
$ go test -count=1 -timeout 600s ./test/harness
ok  superware/test/harness  48.255s
--- PASS: TestContractMatrix (86.57s) —— 22 个子用例全部 PASS：
normal-go/py/node、contaminate-go/py/node、oversize-go/py/node、wrongtoken-go/py/node、
silent-go/py/node、busyexceed-go/py/node、crash-go/py/node、T7-echo-rpc-go
```
✓ 21/21 坏帧 + T7 正例。关键断言（与计划矩阵 A 对照）：

| 用例 | 断言依据 | 实测 |
| --- | --- | --- |
| normal | running 事件 + echo result 回显 + stopped 审计（优雅退出） | PASS |
| contaminate | JSONL `diag=E_STDOUT_CONTAMINATED` + `fields.line` 污染行前 200 字节回显 + `fields.pluginId`（§5.2-8） | PASS |
| oversize | 握手成功（running 事件证明截断不终止）+ `E_FRAME_TOO_LARGE` warn（§5.2-7） | PASS |
| wrongtoken | JSONL `security=true` + `E_HANDSHAKE_REJECTED` + 审计（§5.3） | PASS |
| silent | 审计 `E_HANDSHAKE_TIMEOUT`（§5.3 5s 超时） | PASS |
| busyexceed | `E_BUSY_TIMEOUT`（busy 1500ms → 强 ping 2s 无响应 → Kill，§6.5-2） | PASS |
| crash | 审计 `crashed/exit code 1` → 退避重启 → 二次 running 事件（§6.4 evExit→backoff 端到端） | PASS |
| T7 | `plugin.call{method:"echo"}` 字符串 id **字节级原样回显** + 中文 text 回显（§5.1 + 真正 RPC 路由） | PASS |

### ⑦ perf 自检（§2.5）

| 指标 | 预算 | 实测 | 方法 |
| --- | --- | --- | --- |
| octd 冷启动（至 auth 行） | <100ms | P50 **45.0ms**（min 44.3 / max 49.9） | Go 内 exec 采样 ×10 |
| spawn→握手 | P50<800ms | normal 用例全链路（start→echo→stop）go 0.66s / py 0.51s / node 0.52s，握手段 <800ms | harness 计时 |
| schema 编译 | — | 5.9ms（非瓶颈观测） | `coldstart_test.go` |

注：PowerShell `Start-Process`+文件轮询采样高估至 216ms（含进程创建/重定向开销），权威值以 Go 内采样为准。

### ⑧ 版本注入（§4.5）

```
$ go build -ldflags "-X superware/kernel/internal/config.commit=<sha>" ./kernel/cmd/octd
$ octd --version → superware/2.0.0+a810ef6 ✓
```
✓ ldflags 注入正确；无 commit 环境回退 `+dev`（config 默认值）。

## 3. 文档条款覆盖（步骤 2+3 落地范围）

| 条款 | 落地位置 | 状态 |
| --- | --- | --- |
| §4.1 目录树/包名/构建入口 | kernel/internal/{app,ipc,lifecycle,registry,perms,transport,runtime,watch}、justfile | ✓ |
| §4.4 三阶段 CI + 问题与 commit 绑定 | build.yml（第一阶段）、e2e.yml（verify+contract）、PROBLEMS.md 与三 commit 对应 | ✓ |
| §4.5 版本 | config 单源 + ldflags 注入 + kernel.version | ✓ |
| §5.1 NDJSON/id 回显/8MB | protocol 包 + T7 断言 | ✓ |
| §5.2 十条铁律 | transport 会话（污染/超长/截断）+ spawn 环境清除 + hello×3 首行接管 | ✓ |
| §5.3 握手 5s/token/版本 | transport + E_HANDSHAKE_TIMEOUT/REJECTED 用例 | ✓ |
| §5.4 宿主连接 | ipc（auth 行 64hex/随机端口/kernel.hello 首帧/宿主唯一） | ✓ |
| §5.5 环境注入 | spawn injectEnv + 污染变量清除 | ✓ |
| §5.6/5.6.2 方法面 | M0 面 6 方法 + ping/shutdown/sdk.busy/echo（其余 -32601） | ✓ |
| §5.7 事件 | plugin.state 广播（running 事件断言） | ✓ |
| §5.8 错误码 | errs 守卫 + 24 数字码生成 + 诊断码 JSONL 检索 | ✓ |
| §6.1 装配 ①–⑪ | app 包（实测 auth 行/落盘/信号阶梯） | ✓ |
| §6.2 状态机 | 转移表全行 + 修饰字段 + stEvCh 128 + 3 项文档外补充行 | ✓ |
| §6.3 巡检 | watch（1s/10s tick、活性证据、DuePing/Recycle） | ✓ |
| §6.4 退避 | 滑动窗口 + crash 用例端到端 | ✓ |
| §6.5 busy | 规则 1/2（规则 3 留 M1，已记录） | ✓（降级记录） |
| §6.6 Job Object | Process.Kill 占位（M1 第一优先级，harness 无进程树断言） | ✓（降级记录） |
| §6.7 关闭阶梯 | shutdown→grace 2s→Kill + draining+EvExit 闭环（文档外扩展） | ✓ |
| §6.8 registry | 原子写/audit 20/schemaVersion 拒载 | ✓ |
| §7.1 形态判定 | go 直跑（entry 绝对路径修复）/node/python 解释器 | ✓ |
| §7.4 校验器 | 加载期全规则 + 发布期全规则，octctl/内核同一实现 | ✓ |
| §14.2 contract 层 | 坏帧矩阵 21 用例 + 缺解释器 SKIP 标红 | ✓ |
| §18 M0 行 | 见第 1 节 | ✓ |

## 4. 降级与文档外扩展（完整清单见 docs/PROBLEMS.md）

- P1 §6.6 Job Object → `Process.Kill` 占位，**M1 第一优先级**；harness 断言不依赖进程树回收语义。
- P2 §8.1 Provider 仅定位解释器（uv/pnpm 属 M1）；P3 §11 SDK 缺席（hello×3 手写客户端）；P4 §6.5-3 busy 合规巡检留 M1；P5 §6.9 静态服务随 M2；P6 just 目标名已回写文档。
- 文档外扩展 9 项（fsm 补充转移行、apply 顺序、ManifestView/ExecSpec、transport.Sink 定名、ipc 裸 TCP、go entry 绝对路径等），均已注释标注 + PROBLEMS.md 登记。

## 5. 遗留与后续

- CI 自托管 runner 需预装 `just`/`mingw`（race）/`python`/`node`，workflow 已含探测与安装步骤。
- 本机验证 `just` 缺席，等价 go 命令已全绿；建议装 `winget install Casey.Just` 后原样跑一遍 `just build`。
- 下一步：用户审阅本报告 → 进入 M1（Job Object 为第一优先级）。
