# HANDOFF-M5.md — M5 交接文档（开工前必读）

> 依据：`新项目设计.md` §18 M5 行；`docs/ACCEPTANCE-M4.md`（M4 已完成，2026-12-07 验收签字）；`docs/PROBLEMS.md` 210–215。
> 性质：**本文档只做现状盘点与差距清单，不含生产代码、不含实施方案细节**（实施细节见 `docs/PLAN-M5.md`）。
> 基线：HEAD = `832ce4d`（M4 收口回填），远端 = 本地，CI 四 job 全绿。
> 纪律：文档外扩展先报裁；本机 perf/known-flaky 以 CI 为准；显式 add、严禁 `git add -A`。

---

## 1. M5 范围（§18 行 + M4 挂账）

### 1.1 §18 行原文

| 里程碑 | 内容 | 验收标准（自动检查） | 估算 |
|---|---|---|---|
| M5 分发与全量迁移 | octx 打包/安装/回滚、electron-builder 流水线、octctl（init/validate/dev/pack/graph/migrate）、剩余 19 个插件、docs | 27 个插件全部过 harness；SBOM 生成；问题清单清零 | 2 周 |

拆成四块可验收面：

1. **分发链**：octx 格式（打包/安装/回滚）+ electron-builder 流水线（产出可安装的宿主）；
2. **工具链**：octctl 六个子命令补齐（现只有 `validate`/`graph`）；
3. **全量迁移**：剩余插件迁到 27/27，全部过 harness；
4. **工程收尾**：docs、SBOM 生成、问题清单清零。

### 1.2 强制纳入的 M4 挂账（PROBLEMS + 验收遗留）

| 来源 | 内容 | 为何必须在 M5 解决 |
|---|---|---|
| PROBLEMS 214 | 三插件（data/image/media-convert）同格式自环声明 22 条 → 每次启动刷 22 行 warn | 掩盖真警告；「问题清单清零」要求 warn 面干净 |
| PROBLEMS 215 | `CallProcessBackend` 的 ctx 超时（`request_timeout_ms`=30s）与 `Ensure` 冷启动（`coldStartMs`=15s）共用预算 | M5 接**真实推理**必顶穿 30s，是功能阻塞项而非洁癖 |
| PROBLEMS 211 | `kernelpurity` 白名单检查工具未落地（`tools/` 无该目录、justfile 无 recipe）；procBackend 硬编码已删但白名单清理未做 | D 方案收尾项，验收方认可顺延至 M5 |
| U 类登记 | `oct-frame.js` 复制分发双源（`sdk/js-frame/oct-frame.js` → `resources/oct-frame.js`）存在漂移风险 | 分发链一动就会踩；应并入打包流程统一 |
| ACCEPTANCE-M4 §9 | 未验项：hy-mt 真实推理、rapidocr 真实 OCR 链 | 挂 CPU 指令全机器；M5 模型 provider 段必须在此机器上复验 |

---

## 2. 现状盘点（M4 收口后）

### 2.1 插件：9 / 27

已迁移（`plugins/` 下 9 个，全部过 harness + e2e）：

| 插件 | 类型 | 备注 |
|---|---|---|
| translate | app/Go | 22 RPC；screen/mic 链部分挂 M5 |
| conversion | app/Go | 图编排客户端 |
| capability-gateway | tool/Go | 四能力路由 + 降级链 |
| doc-convert | tool/Python | pandoc/soffice/pdf2docx |
| data-convert | tool/Go | json/yaml/csv/txt/xlsx/xls |
| image-convert | tool/Go | 含自写 BMP + svg 纯 Go 回落 |
| media-convert | tool/Go | ffmpeg profiles |
| rapidocr-onnx | tool/Go | purego ORT 绑定（真实推理未验） |
| hy-mt-server | provider/Python | `backend.kind=process`，stub 模式（真实推理未验） |

**未迁移 18 个**（按 §16 分类，M5 目标）：

- app 类 12 个：home、browser、mdeditor、tree、colorpicker、hardware、hashcheck、proxy、oim、seat-query、sync、screenlock
- tool 类 1 个：napi_rs_tool
- 模型 provider 3 个：opus-mt-server、sherpa-onnx、moss-tts-onnx
- overlay 2 个：colorpicker_overlay、translate_overlay

> **计数口径（裁决点 1，2026-12-09 复核）**：三套数字必须分开说——
> ① §16 规格 = **27**（14 app + 6 tool + 5 provider + 2 overlay）；
> ② 1.0 老项目 `plugins/` 实有 **28** 个目录（`D:\Project\ElectronProject\OctPlugins\plugins`，比 §16 多一个 `netwatch`）；
> ③ §18 M5 行写「剩余 19 个」= 27 − 8（M4 行只列 8 个核心插件），但 M4 实际同时交付第 9 个 hy-mt-server，故 §16 范围内真实待迁移 = **18**。
> **netwatch 待拍板**：`plugins/netwatch`（1.0 实存，不在 §16）——app/Node、`load_mode=always`、permissions `[network]`、1 command（`/net`）+ 5 functions（`status/events/set_gateway/ping_now/clear`），语义 = 网关连通状态与最近断连记录。纳入则 M5 目标 **19**（27 + netwatch），不纳入则 **18** 并在 §18 行注明「netwatch 不在 §16 规格，M5 不迁」。裁决前不计入批次。

### 2.2 内核能力面（`kernel/internal/`，17 个包 / 103 个 .go）

| 包 | M4 后形态 | M5 缺口 |
|---|---|---|
| `lifecycle` | 进程生命周期、依赖、manifest 校验、`backend_call.go` infer 隧道、`hostpanels_install.go`（import/remove/settings/hotkeys）、`procbackend.go` 声明化 | **octx 解包/校验**（现为文件拷贝版，见 `hostpanels_install.go:31` 注释）、**版本回滚**（registry 只有当前 `version`，无版本历史） |
| `models` / `resources` | `providesModels` 聚合、进程型 ensurer（ready/acquire/release/infer）、mock ensurer | 真实推理路径未跑通（stub only）；215 超时预算 |
| `conversions` | 图边构建、BFS 最短路、能力边/复合边 | 自环 warn 降级（214） |
| `registry` / `perms` / `datach` / `transport` / `validate` / `watch` / `ipc` / `jobobj` / `runtime` / `logx` / `config` / `app` / `errs` | M1–M4 已落地 | 无结构缺口 |

### 2.3 宿主与 UI（`ui/`，Electron + React）

- 已有：窗口安全工厂（U-3 `focusable` 修复）、preload 桥（`bridge.ts` RPC_WHITELIST 19 + `win:rpc`）、12 设置面板、E′ 四面板、命令面板、overlay/热键/托盘/文件关联。
- **缺口**：`ui/package.json` 只有 `"build": "electron-vite build"`，**无 electron-builder 依赖、无 `build` 段配置、无 nsis/portable 目标**。即「可运行的 dev 产物」有，「可安装的分发包」没有。

### 2.4 工具链

| 工具 | 现状 |
|---|---|
| `kernel/cmd/octctl` | `main.go` 单文件，`switch fs.Arg(0)` 仅 `validate`、`graph` 两分支（`main.go:62-65`） |
| `justfile` | 有 `gen`/`build`/`validate-all`/`sdk-check`/`ui-check`/`dev-build` 等；**无 pack/e2e 打包 recipe** |
| `tools/` | fontgen、icongen、protogen、sectionsgen、tokengen、uicheck；**无 kernelpurity** |

**octctl 缺 4 个子命令**：`init`（脚手架）、`dev`（开发态热载/联调）、`pack`（产出 .octx）、`migrate`（1.0 → 2.0 迁移）。

### 2.5 CI（`.github/workflows/`）

| workflow | job | 内容 |
|---|---|---|
| `build.yml` | `build` | vet + compile + `go test -race ./...` + gen 零漂移校验 |
| `e2e.yml` | `verify` | dev-build 插件、正/负/警告三档 validate、权限接线静态检查、SDK 迁移静态检查 |
| `e2e.yml` | `contract` | 坏帧矩阵 + 三端 SDK 单测 |
| `e2e.yml` | `ui` | typecheck + vitest + `just ui-check` |

**缺口**：无打包 job（octx 产物 / electron-builder 安装包）、无 SBOM job。M5 需新增且不拖慢现有四 job。

### 2.6 known-flaky / 环境性红（以 CI 为准）

| 用例 | 性质 | 现状处置 |
|---|---|---|
| `TestColdStartP50` | 本机沙箱 P50≈300ms vs 预算 100ms；CI 托管 runner 绿 | 环境性红，不改预算 |
| `TestContractMatrix/oversize-py` | CPU 饥饿击穿 6s 握手窗口 | harness 单次 20s 重试（`cases.go:815-833`），内核窗口未放宽 |
| `TestDocConvertFlow` | uv 冷缓存依赖安装约 295s 顶穿窗口 | 热缓存后 PASS；首跑可能红 |
| `TestTranslateScreenChain` | 事件窗口击穿 | 窗口 30s→45s、`app.start` 40s→60s |
| `TestHyMtMissingModel` | auth 等待窗口击穿 | 20s→45s（`harness.go`） |

---

## 3. 与 §18 M5 行的差距清单

| §18 要求 | 现状 | 差距 | 归属段（PLAN-M5） |
|---|---|---|---|
| octx 打包 | 无格式定义、无打包器 | 格式规格 + `octctl pack` + CI 产物 | A |
| octx 安装 | 文件拷贝版（`ImportPlugin`） | 解包 + 结构校验 + hash 校验（沿用 `contentSha256` 口径） | A |
| octx 回滚 | 无 | 版本历史 + 回滚语义 + registry 版本字段 | A |
| electron-builder 流水线 | 无 | 依赖 + `build` 配置 + 安装器目标 + CI job | B |
| octctl `init` | 无 | 脚手架（manifest + 入口 + ui 目录 + 最小用例） | C |
| octctl `dev` | 无 | 开发态装载/重载 | C |
| octctl `pack` | 无 | 见 A | A |
| octctl `migrate` | 无 | 1.0 manifest/目录 → 2.0 结构 | C |
| octctl `validate` / `graph` | 有 | 无 | — |
| 剩余 19（§16 范围内实为 18；含 netwatch 则 19）插件 | 9/27 | 18 个 §16 插件 + 各自 harness 用例；netwatch 待拍板 | D/E/F/G |
| docs | 有 M0–M4 验收/计划/问题文档 + `REFERENCE.md`（gen 产物） | 用户手册、插件开发指南、迁移指南、分发说明 | H |
| SBOM 生成 | 无（仅文档提及） | 工具选型 + 产物 + CI | H |
| 问题清单清零 | PROBLEMS 214/215 挂 M5；210–213 已关闭 | 214/215 关闭 + 本轮新增项清零 | 0 + H |
| 27 插件全过 harness | 9 个过 | 18 个新用例并入全量门禁 | H（收口判据） |

---

## 4. 待拍板裁决点（**未拍板前不写生产代码**）

| # | 裁决点 | 建议 | 影响面 |
|---|---|---|---|
| 1 | 插件计数口径：§18 写「剩余 19」，§16 范围内实为 18；1.0 另有 netwatch（第 28 个，不在 §16） | 按 §16 的 **18** 执行；netwatch 单独裁决（纳入则 19 并补 §16 规格，不纳入则在 §18 行注明） | 验收判据文字 + 批次划分 |
| 2 | octx 格式细节：zip 结构、`manifest.json` 位置、是否含 `ui/`、是否含二进制产物 | 顶层 `manifest.json` + `files/` + 可选 `ui/`；不含构建产物（构建期生成） | A 段全部 |
| 3 | octx 完整性校验强度：仅 `contentSha256`（= manifest.json sha256，G 段口径）还是整包 sha256 + 签名 | 首版 = 整包 sha256 + manifest hash 双校验，签名留 deferral（无证书） | A 段 |
| 4 | 回滚语义：保留 N 个历史版本？数据区是否回滚？registry 是否留版本历史 | 保留最近 2 版；**数据区不回滚**（避免误删用户数据）；registry 增 `versions[]` | A 段 |
| 5 | electron-builder 产物形态：nsis 安装器 / portable / 免安装目录 | **nsis + portable 双目标**；本机无签名证书 → 明示未签名 | B 段 |
| 6 | 打包边界：`octctl pack` 只出 .octx，安装包只由 electron-builder 出？还是 octctl 也能出宿主包 | 分工：`octctl pack` = 插件包；electron-builder = 宿主安装包（内嵌 octd + resources） | A/B 段 |
| 7 | 剩余 18 插件分批顺序 | D（轻量 6）→ E（交互/系统 5）→ F（高危重依赖 4）→ G（模型 provider 3） | D–G 段 |
| 8 | SBOM 工具选型与落点 | Go 侧 `cyclonedx-gomod`（或 gen 脚本内嵌）；Node/Python 侧合并进同一 SBOM 文件 | H 段 |
| 9 | `kernelpurity` 工具是否本轮落地 | 落地（D 方案遗留 + 后续插件增多后必须防回归） | 0 段 |
| 10 | `docs` 范围 | 用户手册 + 插件开发指南 + 1.0→2.0 迁移指南三件；验收/计划文档沿用现有体例 | H 段 |

---

## 5. 迁移纪律（沿用 M4，逐条复述）

1. **commit 显式 add，严禁 `git add -A`**；每个可验收单元单列 commit。
2. **永不入库**：`新项目设计.md`、`老架构1.0/`、`plugins/oct.hello-go/`（遗留 exe）、`.workbuddy-ai/`、`logs/`、`start.bat` 保持 untracked。
3. **文档外扩展先报裁**：协议/错误码/权限面/目录布局任一项偏离 §5–§13 必须先登记裁决。
4. **红项不滚入下一段**：每段完成即跑门禁；仅 perf/时序类且 CI 绿者可标「环境性红」。
5. **生成物零漂移**：`just gen` 后 `git diff` 必须无新增（用 `git diff | sha256sum` 前后比对，避免与在改文件混淆）。
6. **判据回源**：用例名/文件行号引用必须能在仓库内找到，禁止凭记忆写断言。
7. **真实插件集优先**：禁止再用 fixture 补证掩盖真实插件集不通（M4 D 方案教训，PROBLEMS 210）。

---

## 6. deferral（M5 明确不做）

| 项 | 原因 |
|---|---|
| 代码签名证书 | 无证书；明示未签名安装包 |
| 自动更新（auto-update） | §18 未列；依赖签名与分发通道 |
| 真实 STT 链（sherpa STT 端到端 + VAD 调参） | 需 CPU 指令全机器 + 音频设备；仅落 harness 语义 |
| `tools/kernelpurity` 的 CI 强门禁 | 首版先落本地 recipe，CI 化视误报率再定 |
| 1.0 全量数据迁移（用户配置/历史） | `octctl migrate` 只做结构迁移，不做用户数据搬迁 |

---

## 7. 主要引用（审阅对照用）

| 文档/文件 | 用途 |
|---|---|
| `新项目设计.md` §16 | 27 插件功能规格（迁移唯一依据） |
| `新项目设计.md` §18 | M5 行验收标准 |
| `新项目设计.md` §4 / §6.8 / §13.2 | 目录树、安装协议、权限面 |
| `docs/ACCEPTANCE-M4.md` | M4 判据体例 + §9 未验项 + §11 收口记录 |
| `docs/PLAN-M4.md` §8/§9 | 段判据与验收命令总表体例 |
| `docs/PROBLEMS.md` 210–215 | 挂账与裁决记录 |
| `kernel/internal/lifecycle/hostpanels_install.go` | 现安装实现（文件拷贝版）与 G 段决策①–⑥ |
| `kernel/cmd/octctl/main.go` | 现有 `validate`/`graph` 实现 |
| `justfile` | 门禁 recipe |
| `.github/workflows/{build,e2e}.yml` | 四 job 现状 |
