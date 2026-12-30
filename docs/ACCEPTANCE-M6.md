# ACCEPTANCE-M6.md — M6 验收自检（发布工程化 + 收尾）

> 实现方自检报告；最终验收结论由验收方裁决（停点 9，**签字栏留空**）。
> 成文日期：2026-12-30。基线：M5 验收签字 `0fa87e1` / 回填 `832ce4d`；
> M6 启动点 `d690182`；段 0 起点 `1c4abe8`；停点 7 基线 `ee01d08`；
> 停点 8 基线 `f464499`；C4 返修 `6345784`；段 D 提交链见 §2。
> **本文不宣告 M6 完成，不自行开始 M7；等待 CEO 在 §8 签字。**

## 1. 范围与基线

- **里程碑**：M6「发布工程化与收尾」（设计 §18 M6 行：宿主更新检查/版本策略、
  便携模式、SBOM CycloneDX、netwatch 迁入、外部环境验收脚本化、文档收口；
  完成判据 = 三 workflow 全绿、门禁全过、体积达标、未验项与 deferral 口径清晰）。
- **分支 / 基线**：`main`；M6 启动 `d690182` → 段 0 `1c4abe8` → 段 A `ee01d08` →
  段 B `7e659bb` → 段 C `f464499` → C4 返修 `6345784` → D1 `795c155` → D2 `c53ac8e` → D3（本文）。
- **日期**：2026-12-30（Asia/Shanghai）。
- **范围外（明确不做）**：代码签名（deferral）；非 Windows 密钥库 plain 降级（保留 deferral）；
  真实模式依赖自动联网下载（(a) 用户自备 venv 维持，(b) runtime provider 仍保留 deferral 并在
  停点 9 显式提交 CEO 裁决）；`plugins/capability-gateway` 零改动（硬判据）。
- **判据口径**：本机 CPU 为 Westmere（仅 SSE4.2，无 AVX/AVX2/AVX512F）——**本机与 CI
  一律禁止真实加载 Hy-MT2 权重**；三 provider/oim/proxy/napi 真实环境/人工 GUI 为未验项，
  D2 已脚本化（环境满足→PASS/FAIL；缺失→显式 SKIP 打印缺项；255 人工步骤 MANUAL）。

## 2. 交付物清单（提交链 + 产物）

| 段 | 提交（hash + message 摘要） | 主要内容 |
| --- | --- | --- |
| 0 | `1c4abe8` docs(M6-0): M6 计划与发布就绪审计（体积构成/§15.3/SBOM/版本策略） | `docs/PLAN-M6.md`、设计 §18 补 M6 行 |
| A | `ee01d08` feat(M6-A): overlay 事件转发与选区穿透切换 + 宿主凭据面板（E1）+ CDP 冒烟脚本 | A1 overlay 事件转发/选区关穿透；A2/E1 宿主凭据 RPC+设置面板 M；A3 `tools/host-smoke` |
| B | `7e659bb` feat(M6-B): R1 host-smoke 环境修复 + B1 mdeditor 数据面流与宿主消费端 + B2 配置实时性（167/168/229） | R1 剔除 `ELECTRON_RUN_AS_NODE`；B1 20MB 写→读字节一致 + 控制面 payload 断言；B2 ready.models 比对 + env 实时读 |
| C | `f464499` feat(M6-C): 发布工程化——体积瘦身与版本注入、OCT_PORTABLE、更新检查与 manifest、SBOM CycloneDX 1.5、octctl init go:embed SDK | C1–C5 全部落地 |
| C4 返修 | `6345784` fix(M6-C4): sbomgen 去重不再跳过子节点遍历（确定性回归） | `collectNodeComponents` 解耦去重/子遍历 + `node_test.go` 共享子树+稳定性；20 次指纹一致（66/69 组件） |
| D1 | `795c155` feat(M6-D1): netwatch 迁入 2.0（manifest v2 + 官方 SDK 协议重接 + 2 harness 用例 + 28 插件矩阵） | `plugins/netwatch`、`netwatch_cases_test.go`、justfile dev-build/28 断言、release.yml plugins=28、MIGRATE 28/28 |
| D2 | `c53ac8e` feat(M6-D2): 外部环境验收脚本化（251/242/243/244/255；显式 SKIP 与分层退出码） | `tools/env-check/main.mjs` + `just env-check`；0/1/2 退出码；结果表记 ACCEPTANCE-M6 §6 |
| D3 | `bd66178` docs(M6-D3): ACCEPTANCE-M6 八章 + PLAN/PROBLEMS/USER-GUIDE/SBOM/PLUGIN-DEV 收口 + 回收 230 权限声明白名单 | ACCEPTANCE-M6 八章；PLAN-M6/PROBLEMS/USER-GUIDE/SBOM/PLUGIN-DEV 收口；230 三项 legacy 权限位从 manifest 移除（`legacyAllow` 清空）；netwatch `permissions=[]`；`compareSemver` 注释与行为对齐；后接本文件 CI 回填 docs-only 提交（不触发 CI） |

**主要产物**：

- 宿主打包：`just dist` → `build/dist/host/SuperWare-Setup-2.0.0.exe`、
  `SuperWare-Portable-2.0.0.exe`（未签名口径见 USER-GUIDE §1.2）；CI release artifact。
- 工具：`tools/buildinfo`（`octd --version = superware/2.0.0+<sha>`）、`tools/releasegen`
  （`just manifest` → `publish/manifest.json`，schema `superware-update/1`；仓库内为快照口径见
  USER-GUIDE §1.4/PLAN-M6 C3）、`tools/sbomgen`（CycloneDX 1.5 主格式 + sbom.json 并存）、
  `tools/env-check`（D2）、`tools/host-smoke`（A3）。
- 便携：`OCT_PORTABLE=1` / `--portable` / `--state-root` + `config.StateDir(root)`；
  `SuperWare-Portable-2.0.0.exe` 状态落程序目录 `state/`，resources 只读。
- 更新检查：`ui/src/main/update.ts`（默认关闭零请求；3s 超时；只提示不下载）。
- SBOM：`just sbom` → `build/sbom/sbom.json`（66 组件：go 33 / npm 6 / pypi 27）+
  `build/sbom/sbom.cdx.json`（CycloneDX 1.5，69 组件 = 66 依赖 + 3 文件）；CI artifact `sbom-<sha>`。
- 插件：`plugins/` 下 **28** 首方插件（app 15 / tool 11 / overlay 2；M6 D1 增 `netwatch`）；
  示例 `plugins/oct.hello-go/` 仍为白名单 untracked 不入库。
- 文档：`docs/ACCEPTANCE-M6.md`（本文件）、`docs/PLAN-M6.md`、`docs/PROBLEMS.md`、
  `docs/USER-GUIDE.md`、`docs/SBOM.md`、`docs/PLUGIN-DEV.md`、`docs/MIGRATE-1.0.md`。

## 3. 28 插件矩阵（27 → 28 口径）

**矩阵变更口径**：M5 收口为 27 首方插件（app 14 / tool 11 / overlay 2）。M6 D1 将第 28 个
1.0 插件 `netwatch` 迁入（`octctl migrate` 产物 + manifest v2 + 官方 Node SDK 协议重接 +
事件广播 + 2 harness 用例 + `permissions=[]` 如实声明），矩阵变为 **28（app 15 / tool 11 /
overlay 2）**：`just dev-build` 产出全部 28 个；`electron-builder.yml` 仍只排除示例
`oct.hello-go`（排除项不改）；`release.yml` Volume gate 断言 `plugins=28`；`just host-smoke`
断言 `plugin.list=28`（app 15 / tool 11 / overlay 2）；`MIGRATE-1.0.md` 结论 28/28 全部迁入。
同时 D3 回收 PROBLEMS 230：`translate` 未用权限位（file_read/file_write/mic）移除、保留
`screen,local_model`；`rapidocr-onnx` 移除 `file_write`、保留 `file_read,local_model`；
`hy-mt-server` 移除 `local_model`（`perm=[]`）；`legacyAllow` 清空。

> 「harness 用例数」口径同 M5（`test/harness/*_test.go` 中函数体提及该插件 id 的 `Test*` 数）。
> 全部 28 个 `octctl validate build/plugins/<id> --release` PASS（0 error 0 warning）。

| 插件 id | 类型(kind) | 语言(type) | 权限 | harness 用例数 | 状态 | 未验项 |
| --- | --- | --- | --- | --- | --- | --- |
| `browser` | app | node | （无） | 2 | PASS（validate --release + harness） | — |
| `capability-gateway` | tool | go | local_model | 4 | PASS（validate --release + harness；**零改动**） | — |
| `colorpicker` | app | go | （无） | 2 | PASS | 真实跨屏手动取色回传未验（255，env-check 打印人工步骤） |
| `colorpicker_overlay` | overlay | node | （无） | 2 | PASS | 真实人工交互未验（255 / U-1） |
| `conversion` | app | go | （无） | 2 | PASS | — |
| `data-convert` | tool | go | file_read,file_write | 5 | PASS | — |
| `doc-convert` | tool | python | file_read,file_write,execute_command | 3 | PASS | — |
| `hardware` | app | go | execute_command | 2 | PASS | — |
| `hashcheck` | app | go | file_read,file_write | 2 | PASS | — |
| `home` | app | go | network,execute_command,spawn_process | 2 | PASS | — |
| `hy-mt-server` | tool | python | （无；D3 回收 local_model 声明） | 2 | PASS | 真实推理未实现 + Hy-MT2 权重禁加载（251） |
| `mdeditor` | app | go | file_read,file_write | 2 | PASS（含 B1 20MB 数据面流） | — |
| `media-convert` | tool | go | file_read,file_write,execute_command,network | 6 | PASS | — |
| `moss-tts-onnx` | tool | python | （无） | 3 | PASS | 真实推理（AVX2/权重/依赖）未验（251） |
| `napi_rs_tool` | tool | node | file_read,execute_command | 2 | PASS | 真实业务 .node 未验（244） |
| `netwatch` | app | node | （无；permissions=[] 如实声明） | 2 | PASS（M6 D1 迁入；`TestNetwatchEventsList` / `TestNetwatchDisconnectEvent`） | — |
| `oim` | app | go | （无） | 2 | PASS | 真实 TSF DLL⇄oimd(librime) 未验（242） |
| `opus-mt-server` | tool | python | （无） | 4 | PASS | 真实推理（AVX2/权重/依赖）未验（251） |
| `proxy` | app | go | network,execute_command,file_write | 2 | PASS | 真实 Mihomo/注册表未验（243） |
| `rapidocr-onnx` | tool | go | file_read,local_model（D3 回收 file_write） | 4 | PASS | — |
| `screenlock` | app | node | spawn_process | 2 | PASS | 真实锁屏窗未验（255，仅 dry-run 已验） |
| `seat-query` | app | go | execute_command | 3 | PASS | — |
| `sherpa-onnx` | tool | python | （无） | 3 | PASS | 真实推理（AVX2/权重/依赖）未验（251） |
| `sync` | app | go | （无） | 2 | PASS | — |
| `translate` | app | go | screen,local_model（D3 回收 file_read/file_write/mic） | 14 | PASS | — |
| `translate_overlay` | overlay | node | （无） | 2 | PASS | 真实鼠标拖拽选区未验（255，CDP 穿透状态已验） |
| `tree` | app | go | file_read | 2 | PASS | — |

合计：**28 个（app 15 / tool 11 / overlay 2）**；全部发布期校验 PASS。未验项收敛为 5 类
外部环境/人工 GUI（251/242/243/244/255 + U-1），D2 脚本显式 SKIP/MANUAL 记录见 §6。

## 4. PLAN-M6 判据逐条对照

**段 0**：发布就绪审计（实测体积构成、§15.3、SBOM 偏差、版本策略）落 `docs/PLAN-M6.md`；
设计 §18 补 M6 行；commit `1c4abe8`。

**段 A（停点 7 已裁决通过）**：

| # | 判据 | 结论 | 证据 |
| --- | --- | --- | --- |
| A1 | overlay 事件转发 + 选区阶段关闭鼠标穿透 | 满足 | `ui/src/main/{bridge,overlay}.ts`、`ui/src/preload/overlay.ts`、`translate_overlay` 事件驱动；harness `TestM6OverlayBridgeStatic`、UI 单测、CDP `isInteractive` true→false 与 OS `exStyle` 0x08000008↔0x08080028；commit `ee01d08` |
| A2/E1 | 宿主专属凭据 RPC + 设置面板 M + host-only 隔离 | 满足 | `host.secrets.list/set/remove`、`Credentials.tsx`、13 导航项；`TestM6HostSecretsRPC` 明文零泄露/不落盘 + 插件面拒绝；commit `ee01d08` |
| A3 | CDP 冒烟脚本化 + 复验步骤 | 满足 | `tools/host-smoke/cdp-smoke.mjs` + `just host-smoke` 7/7 PASS；USER-GUIDE §6（含 `--manual` 人工项）；commit `ee01d08` |

**段 B（停点 8 已裁决通过）**：

| # | 判据 | 结论 | 证据 |
| --- | --- | --- | --- |
| R1 | host-smoke 剔除子进程 `ELECTRON_RUN_AS_NODE` | 满足 | `cdp-smoke.mjs` 删除 childEnv 透传；`$env:ELECTRON_RUN_AS_NODE='1'; just host-smoke` 7/7 PASS；commit `7e659bb` |
| B1 | mdeditor >16MB 数据面流 + 宿主消费端 | 满足 | `TestMdeditorDataPlane20MB`（20MB 写→读 SHA-256/逐字节一致 + 控制面 payload ≤2KB/content 空）、`TestMdeditorStreamNoOverwriteOnMismatch`、小文件回归、`stream.test.ts`；commit `7e659bb` |
| B2 | 167 ready.models 消费 + 168 env 白名单实时读 | 满足 | `TestReadyModels{Consistent,Mismatch,Missing}`、`TestEnvWhitelistRealtimeRead`、harness `TestEnvWhitelistRealtime`；commit `7e659bb` |

**段 C（停点 8 有条件通过 + 红项 C4 已返修）**：

| # | 判据 | 结论 | 证据 |
| --- | --- | --- | --- |
| C1 | 体积达标 + 版本注入 + 降级拒绝/rollback | 满足 | Setup/Portable/resources/plugins=28 实测见 §7；`octd --version = superware/2.0.0+<sha>`；`TestImportRejectsDowngrade`；release Volume gate；commit `f464499` |
| C2 | `OCT_PORTABLE=1` 状态根便携 + 非便携回归 | 满足 | `config.StateDir`；`TestPortableStateRoot` / `TestPortableNonPortableRegression`；commit `f464499` |
| C3 | 更新检查 + `publish/manifest.json`（E2 三用例） | 满足 | `update.ts` 默认关闭零请求、3s 超时、只提示不下载；`update.test.ts` 7 项 + `releasegen` 单测；快照口径见 PLAN-M6 C3/USER-GUIDE §1.4；commit `f464499` |
| C4 | SBOM CycloneDX 1.5 主格式 + sbom.json 并存 + 确定性 | 满足（返修后） | `tools/sbomgen` 双格式；**修复 `seen[key]` 跳过子树缺陷（`collectNodeComponents` 解耦）**；`node_test.go` 共享子树 200 次 + 稳定性 50 次；连续 20 次 `just sbom` 指纹 20/20 一致：`sbom.json` `a6aaab01…13e9da`（66 组件 go33/npm6/pypi27 含 `js-tokens@4.0.0`），`sbom.cdx.json` `70e5b605…130bfb`（69 组件 = 66 + 3 文件）；commit `f464499` + 返修 `6345784` |
| C5 | `octctl init` go:embed SDK | 满足 | `sdk/embed.go`（`all:` 前缀）+ 三级定位；`TestInitOutsideRepoEmbedded` 仓库外 init+validate PASS；commit `f464499` |

**段 D（停点 9 本次报验）**：

| # | 判据 | 结论 | 证据 |
| --- | --- | --- | --- |
| D1 | netwatch 迁入 + manifest v2 + 协议重接 + ≥2 harness 用例 + 28 矩阵 | 满足 | `plugins/netwatch`（manifest v2、官方 SDK `sdk.register`/`channel.emit("netwatch.event")`、configEpoch 竞态修复）；`TestNetwatchEventsList`（127.0.0.1 正例 + 非法网关负例 + clear）与 `TestNetwatchDisconnectEvent`（192.0.2.1 → offline → ongoing 事件 + `netwatch.event down`）真实起进程 PASS；28 插件矩阵同步（§3）；commit `795c155`（D3 权限如实声明 `permissions=[]`） |
| D2 | 外部环境验收脚本化（251/242/243/244/255；显式 SKIP + 分层退出码） | 满足 | `tools/env-check/main.mjs` + `just env-check`（零新依赖）；子命令/all/--json；本机实跑结果表见 §6（4 SKIP 打印缺项 + 255 MANUAL，exit=2）；commit `c53ac8e` |
| D3 | 文档收口（ACCEPTANCE-M6 八章/PLAN/PROBLEMS/USER-GUIDE/SBOM/PLUGIN-DEV/manifest 口径） | 满足 | 本文件；`docs/PLAN-M6.md` §7 执行记录；`docs/PROBLEMS.md` 228 关闭记证据、230 回收清空白名单、257 关闭、258(b) 显式提交 CEO 裁决、汇总表与 M6 关闭项标 commit；USER-GUIDE §1.4/§6/§6.5；SBOM 双格式与确定性；PLUGIN-DEV 28 矩阵/embed init；D3 commit 见 §2 |
| 硬判据 | `plugins/capability-gateway` 零改动 | 满足 | `git diff --stat 0fa87e1..HEAD -- plugins/capability-gateway` 为空（§7） |

**设计 §18 M6 行对齐**：宿主更新检查/版本策略（C1/C3）→ §4 C1/C3 + §2；便携模式（C2）→ §4 C2；
SBOM CycloneDX（C4）→ §4 C4 + §7；netwatch 迁入（D1）→ §3/§4 D1；外部环境验收（D2）→ §6；
文档收口（D3）→ 本文件八章 + 四份 docs 更新。

## 5. CI 记录（三 workflow run id、结果、时长、artifact sha256）

**最终代码提交**：`bd66178`（`docs(M6-D3)`，含 D3 文档 + 权限声明回收 + compareSemver 注释；触发 CI）。
后接本文件 CI 回填 docs-only 提交（不触发 CI）。

| workflow | run id | 结果 | job / 时长 | 链接 |
| --- | --- | --- | --- | --- |
| build | `52719035694` | success | build 2m31s（151s，vet+compile+race test） | https://github.com/yuxuan1123/SuperWare/actions/runs/52719035694 |
| e2e | `52719035781` | success | verify 1m50s（110s）/ ui 48s / contract 6m57s（417s） | https://github.com/yuxuan1123/SuperWare/actions/runs/52719035781 |
| release | `52719035599` | success | package 6m35s（395s）/ sbom 49s | https://github.com/yuxuan1123/SuperWare/actions/runs/52719035599 |

**CI artifact**：

- release package artifact：`superware-installer` / `superware-portable`（体积见 §7）；
  `publish/manifest.json` 随 artifact 上传（CI 实测重新生成版本为准，committed 快照仅参考）。
- release sbom artifact：`sbom-<commit-sha>`（`build/sbom/` 含 `sbom.cdx.json` + `sbom.json`）。
- 说明：`6345784`（C4 fix）单独推送时 build/release success、e2e 因同分支连续推送被并发策略
  cancelled（非失败，最终以本表 D3 提交三 workflow 全绿为准）；`c53ac8e`（D2）build verify 失败
  原因：D1 遗留 netwatch `network` 声明未用触发 `TestPluginPermsHonest`——已在 D3 提交修复
  （netwatch `permissions=[]` + 230 白名单回收），由本表 D3 提交 `bd66178` 复验全绿（三 workflow success）。

## 6. 未验项与 deferral（含 D2 环境脚本实跑结果表）

### 6.1 未验项（外部环境 / 人工 GUI；五要素见 PROBLEMS 行 251/242/243/244/255）

D2 实跑（本机 2026-12-30，`node tools\env-check\main.mjs all`，退出码 **2 = 有 SKIP 无 FAIL**）：

| 项 | 状态 | 缺失项（脚本逐条打印） | 环境满足时的验收命令 |
| --- | --- | --- | --- |
| 251 三 provider 真实推理 | **SKIP** | CPU AVX2（本机 Westmere 无）；`OCT_MODELS_ROOT` 真实权重目录（本机与 CI 禁载 Hy-MT2 权重）；`OCTRUN_PYTHON`/venv 六依赖（ctranslate2/sentencepiece/sherpa_onnx/numpy/soundfile/onnxruntime） | `$env:OCT_ENSURER_STUB='0'; go test ./test/harness -run "TestOpusMt|TestSherpa|TestMossTts" -count=1` |
| 242 oim 真实 TSF + librime | **SKIP** | `OCT_OIMD_BIN`/PATH 中 oimd；`OCT_TSF_DLL` 真实 TSF DLL；`127.0.0.1:7474` 未监听 | `go test ./test/harness -run "TestOim" -count=1` |
| 243 proxy 真实 Mihomo + 注册表 | **SKIP** | `OCT_MIHOMO_BIN`/PATH 中真实 mihomo（HKCU 注册表检测通过） | `go test ./test/harness -run "TestProxy" -count=1` |
| 244 napi_rs_tool 真实 .node | **SKIP** | `OCT_REAL_NODE_MODULE` 真实业务 `.node` 路径 | `go test ./test/harness -run "TestNapiRsTool" -count=1` |
| 255 人工 GUI 复验 | **MANUAL** | 非自动项：打印 USER-GUIDE §6 步骤（真鼠标拖拽 `--manual` / 跨屏取色 / 真锁屏 / 多窗 z 序） | `node tools\host-smoke\cdp-smoke.mjs --manual` |

规则与退出码（`tools/env-check/main.mjs`）：环境满足 → 执行验收 PASS/FAIL；缺失 → 显式 SKIP
并打印缺什么（不静默通过）；退出码 `0`=无 FAIL/SKIP（含 MANUAL 打印）、`1`=有 FAIL、`2`=有 SKIP；
输出结果表 + 可复制命令（`--json` 机器可读）。本机 251/242/243/244 的真实环境缺失属硬件/外部
依赖限制，非插件逻辑缺陷。

### 6.2 deferral（非阻塞，需裁决/后续里程碑）

| 项 | 状态 | 说明 / 停点 9 口径 |
| --- | --- | --- |
| **PROBLEMS 258 (b) 中期 runtime 依赖 provider** | **open（停点 9 显式提交 CEO 裁决）** | 短期 (a) 用户自备 venv + `OCTRUN_PYTHON` 已落 USER-GUIDE §4.1；M6 未实现 (b)、未加联网下载；D2 `env-check 251` 检测 venv 缺项。**不在停点 9 静默保留：提交 CEO 裁决是否顺延/立项/取消。** |
| 安装包代码签名 | open（deferral） | 无签名证书；SmartScreen 处理 USER-GUIDE §1.2 |
| 非 Windows 密钥库 plain 降级 | open（仅 plain 保留） | Windows DPAPI 为生产路径；宿主凭据面板 M 已关闭（A2/E1） |
| PROBLEMS 228 `octctl dev --watch` 观察项 | **closed（D3 复核关闭）** | M5 + M6 多轮全量 harness/单测重复均未复现退出窗口；证据见 PROBLEMS 行 228 |
| PROBLEMS 230 legacy 权限白名单 | **closed（D3 回收）** | 三项未用声明从 manifest 移除，白名单清空，test-perms PASS |
| PROBLEMS 257 netwatch | **closed（D1，`795c155`）** | 已迁入 28 插件矩阵 + 2 harness 用例 |

## 7. 门禁、体积、SBOM 与人工/脚本验证记录

### 7.1 本机门禁（D3 提交前复跑）

| 门禁 | 结果 | 输出摘要 |
| --- | --- | --- |
| `just gen`（零漂移） | PASS（零漂移） | `just gen` 后 `git status --porcelain` 无 generated/ 变更（仅本段预期 docs/代码/权限声明） |
| `just ui-check` | PASS 7/7 | `uicheck: 7/7 全绿`（browser-window / csp-exact / line-limit / sectionsgen / color-font / token-placement / icongen） |
| `just kernelpurity` | PASS | `kernelpurity: PASS（96 文件，0 违规）` |
| `just test-perms` | PASS | `ok superware/kernel/internal/perms 0.197s`（含 `TestPluginPermsHonest`；`legacyAllow` 已清空） |
| `just validate-all` | PASS | `just validate-all` → 3 文件 0 error 0 warning；另 29 个 `build/plugins` 目录逐个 `--release`：`validated plugins: 29, failures: 0`（28 首方 + 示例 `oct.hello-go`） |
| `just dev-build` | PASS | `just dev-build` 产出 `build/plugins` 28 首方（含 netwatch）+ 示例 `oct.hello-go`；`just dist` exit 0 |
| `just test-contract`（全量） | PASS | `ok superware/test/harness 348.307s`（全量 `-count=1 -timeout 600s`，含 `TestNetwatchEventsList` / `TestNetwatchDisconnectEvent`） |
| `go test ./tools/...` | PASS | `buildinfo` / `protogen` / `releasegen` / `sbomgen` / `sectionsgen` / `tokengen` / `uicheck` 全 ok（其余 `[no test files]`） |
| `pnpm -C ui typecheck && pnpm -C ui test` | PASS | `pnpm -C ui typecheck` 通过；`23 passed (23)` 文件 / `127 passed (127)` 用例（6.01s） |
| `$env:ELECTRON_RUN_AS_NODE='1'; just host-smoke` | PASS 7/7 | 7 行 PASS：staging 28 首方；`plugin.list=28`（app 15/tool 11/overlay 2）；设置 13 导航含 M；E1 凭据 set/list/remove + 明文零泄露；A1 overlay `exStyle` `0x8000008`↔`0x8080028`、`phaseAfterClose=idle`；exit 0 |
| `just sbom` × 20 sha256 | PASS 20/20 一致 | 连续 20 次 `just sbom`：`sbom.json` sha256 唯一值 `a6aaab010b1df7ad933f3d2be89fe08c3d9b997bced10c99ca5dfd97a913e9da`（66 组件 go 33/npm 6/pypi 27，`js-tokens@4.0.0` 在位）；`sbom.cdx.json` sha256 唯一值 `70e5b605273bcd41eebeee5b52922228e4a83460293e007d22d08d98ac130bfb`（CycloneDX 1.5，69 组件） |
| `capability-gateway` 零改动 | PASS（diff 空） | `git diff --stat 0fa87e1..HEAD -- plugins/capability-gateway` 输出为空 |

### 7.2 体积实测（28 插件，`just dist`）

| 项 | M5 基线 | M6 C1（27 插件） | M6 D1 后（28 插件，本次实测） |
| --- | --- | --- | --- |
| Setup exe | 182,529,989 B | 139,969,359 B | 139,986,350 B（≤180,000,000 达标；较 M6 C1 +16,991 B） |
| Portable exe | 155,188,582 B | 114,990,813 B | 115,001,943 B（较 M6 C1 +11,130 B） |
| `resources/` | 125,583,939 B | 84,680,406 B | 84,725,234 B（80.80 MiB；≤180 MiB 达标；较 C1 +44,828 B） |
| `resources/plugins/` | 104,460,412 B | 67,694,413 B | 67,739,137 B（28 目录；较 C1 +44,724 B，净增 netwatch） |
| `locales/` | 51,194,848 B（54） | 1,192,379 B（2：zh-CN/en-US） | 1,192,379 B（2：zh-CN/en-US） |
| `kernel/octd.exe` | 13,828,608 B | 9,560,576 B | 9,560,576 B |
| `win-unpacked` 合计 | 500,191,684 B | 409,285,682 B | 409,330,510 B（较 C1 +44,828 B） |
| plugins 数量 | 28 目录(27+示例) | 27 | **28**（无 oct.hello-go） |

Volume gate（`release.yml`）：Setup ≤180,000,000 B、resources ≤180 MiB（188,743,680 B）、
locales ≤2、plugins=28。

### 7.3 其他证据

- **SBOM 确定性**：连续 20 次 `just sbom` 每次 `sha256sum build/sbom/sbom.cdx.json build/sbom/sbom.json`
  完全一致（20/20）；`sbom.json` 66 组件（go 33 / npm 6 / pypi 27，npm 含 `js-tokens@4.0.0`、
  `loose-envify@1.4.0`、`react`、`react-dom`、`scheduler`、`zustand`）；`sbom.cdx.json` 69 组件
  （66 依赖 + 3 文件）。详见 §4 C4 与 PROBLEMS C4 行。
- **capability-gateway 零改动**：`git diff --stat 0fa87e1..HEAD -- plugins/capability-gateway`
  输出为空（提交链 `1c4abe8..HEAD` 无该目录变更）。
- **A3 自动化冒烟**：`$env:ELECTRON_RUN_AS_NODE='1'; just host-smoke` 7/7 PASS，含
  `plugin.list = 28（app 15 / tool 11 / overlay 2）`、设置 M 凭据面板、明文零泄露、overlay
  穿透切换与 `exStyle` 断言；证据 JSON `build/h-logs/m6-smoke.json`（ignored）。
- **外部环境脚本**：见 §6.1 实跑表；`just env-check` 退出码 2（4 SKIP + 1 MANUAL，无 FAIL）。
- **PROBLEMS 清零口径**：§6 总表仅剩未验项（6 行：251/242/243/244/255/U-1）与 deferral
  （258(b) 停点 9 提交 CEO 裁决 / 代码签名 / 非 Windows plain）；全部缺陷与 M6 关闭项已标 commit，
  保留项五要素齐全。
- **仓库卫生**：显式 `git add`（禁 `git add -A`）；白名单 untracked（`新项目设计.md` /
  `老架构1.0/` / `plugins/oct.hello-go/` / `.workbuddy-ai/` / `logs/` / `start.bat`）不入库；
  产物（`.exe`/`.dll`/`.octx`/`build/`）不入库。

## 8. 签字栏

> **停点 9 停住：等待 CEO（验收方）签字裁决。**
> 实现方不自行宣告 M6 完成，不自行开始 M7。

| 角色 | 结论（通过 / 有条件通过 / 退回） | 签字 / 日期 | 意见 |
| --- | --- | --- | --- |
| 实现方（自检） | 已提交报验材料（本文件 + §7 门禁/CI/体积/SBOM/脚本证据） | 2026-12-30 | — |
| 验收方（CEO） |  |  |  |
