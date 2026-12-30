# PLAN-M5.md — M5 实施计划（分发链 + 工具链 + 全量迁移 + 工程收尾）

> 依据：`新项目设计.md` §18 M5 行；`docs/HANDOFF-M5.md` 差距清单；`docs/PROBLEMS.md` 210–215。
> 基线：HEAD `832ce4d`（M4 收口），9/27 插件已迁移，CI 四 job 全绿。
> 性质：**计划文档，不含生产代码**。裁决点见 `HANDOFF-M5.md` §4，**未拍板前不落码**。
> 节奏（沿用 M4 D–G）：连续推进不逐段停验；**关键段 / 裁决点 / 里程碑收口停**。

---

## 段落总览与依赖

| 段 | 内容 | 依赖 | 裁决点 |
|---|---|---|---|
| **0** | 清账：PROBLEMS 214 / 215 + kernelpurity + oct-frame 双源 | 无（先做，避免污染后续基线） | 9 |
| **A** | octx 格式 + `octctl pack` + 安装解包 + 版本回滚 | 0 | 2/3/4/6 |
| **B** | electron-builder 流水线 + CI 打包 job | A（包边界确定后） | 5/6 |
| **C** | octctl `init` / `dev` / `migrate` | A（pack 落地后 CLI 骨架成型） | — |
| **D** | 插件 batch 1：轻量纯逻辑 6 个 | 0（不依赖分发链） | 7 |
| **E** | 插件 batch 2：交互/系统集成 5 个 | D（复用 D 段用例模板） | 7 |
| **F** | 插件 batch 3：高危/重依赖 4 个 | E | 7 |
| **G** | 模型 provider 3 个（含真实推理复验） | F + CPU 指令全机器 | 7 |
| **H** | docs + SBOM + 问题清单清零 + 收口 | A–G 全绿 | 8/10 |

> D–G 与 A–C 无强耦合，可交错推进；但**每段收尾都必须过门禁**，红项不滚入下一段。

---

## 1. 段 0：清账（M4 挂账四条）

### 现状 → 目标

| 项 | 现状 | 目标 |
|---|---|---|
| PROBLEMS 214 | data/image/media-convert 三插件 conversions 声明同格式自环共 22 条（`png→png`、`json→json`、`mp3→mp3` 等），内核按 §10.2 判「退化自环」跳过并 warn，每次启动刷 22 行 | 自环声明归零（首选删声明）**或**内核侧降为 debug 级；启动 warn 面干净 |
| PROBLEMS 215 | `CallProcessBackend` 单一 ctx（`request_timeout_ms`=30s）同时喂 `Ensure`（`coldStartMs`=15s）与 `BackendCall` | 拆成两个预算：ensure = `coldStartMs` + 余量，infer = `request_timeout_ms`；stub 链路行为不变 |
| PROBLEMS 211 | `tools/kernelpurity` 未落地；procBackend 硬编码已删但白名单清理未做 | 工具落地 + justfile recipe + 对现有内核零违规 |
| U 类双源 | `sdk/js-frame/oct-frame.js` 与 `resources/oct-frame.js` 手工复制 | 单一真源 + 生成/校验步骤（`just gen` 覆盖或 `ui-check` 加一致性断言） |

### 文件清单

| 文件 | 动作 |
|---|---|
| `plugins/{data-convert,image-convert,media-convert}/manifest.json` | 删同格式自环边 |
| `kernel/internal/conversions/*.go`（自环判定处） | 若选降级路线：warn → debug |
| `kernel/internal/lifecycle/backend_call.go` | ensure/infer 预算拆分（两 ctx 或分阶段 deadline） |
| `kernel/internal/lifecycle/backend_call_test.go` | 补预算拆分单测（ensure 超时 ≠ infer 超时） |
| `kernel/internal/resources/ensurer_process.go` | 如需把 coldStart 预算下传，同步接口/调用 |
| `tools/kernelpurity/main.go`（新） | 禁止清单检查（如 `b == "<plugin-id>"` 硬编码、绝对路径、平台分支） |
| `justfile` | `kernelpurity` recipe |
| `resources/oct-frame.js` | 改为生成产物或加校验断言 |
| `tools/uicheck/main.go` | 若走校验路线：加 oct-frame 一致性检查 |

### 完成判据

1. 启动日志 warn 行数 = 0（自环项），且 `graph.edges` 展开边数不变（34→30 的既有结论不被回退）；
2. `TestContractMatrix` / conversions 单测全绿；
3. 新增预算拆分单测：ensure 超时回 `E_MODEL_NOT_READY`、infer 超时回 `E_TIMEOUT`，两者互不影响；
4. `just kernelpurity` 退出码 0，且故意注入一处 `b == "hy-mt-server"` 能被检出（负例自测）；
5. oct-frame 双源一致性检查进 `ui-check` 或 `gen` 校验，`just gen` 后零漂移；
6. `just build` / `just ui-check` / `just validate-all` 全绿。

### 段 0 执行记录（2026-12-09）

| 项 | 结论 | 证据 |
|---|---|---|
| 214 自环 warn | **按「warn 降级」落地（未删声明）** | `conversions/registry.go`：`from/to` 任一侧 >1 格式时自环对静默跳过（笛卡尔展开的结构性产物），单格式自环仍 warn；`TestBuildEdgesSetStyleSelfLoopSilent` 锁两侧语义（16 对 → 12 边、warn 仅 1 条） |
| 215 超时预算 | **ensure / infer 分账** | `lifecycle/backend_call.go`：`coldStartOf()` 取模型声明 `coldStartMs`，ensure = coldStartMs + `ensureMargin`(5s)（缺声明退化旧口径），infer = `request_timeout_ms`，两条 ctx 独立；`TestCallProcessBackendBudgetSplit`（两 deadline 差 ≈10s）、`TestColdStartOf` |
| 211 kernelpurity | **工具落地 + CI 接线** | `tools/kernelpurity/main.go`（KP001 插件 id 字面量 / KP002 绝对路径字面量，AST 扫字符串字面量，跳过注释与 `_test.go`，行级 `// purity:allow`）；`just kernelpurity` → **PASS 74 文件 0 违规**；负例自测注入 `"hy-mt-server"` + `"D:/models/x.gguf"` 命中 2 条后清理复跑 PASS；`.github/workflows/e2e.yml` verify job 增 step |
| oct-frame 双源 | **单源化（gen 生成）** | `justfile` gen 末步 `copy sdk\js-frame\oct-frame.js resources\oct-frame.js /Y`，纳入既有「gen 后零漂移」门禁；`gen` 前后 `git diff \| sha256sum` 一致 |

**数字回源**：三插件退化自环实为 **20 对**（data 5 + image 5 + media 10），原 PROBLEMS 记「22 条」不实（hy-mt-server 的 `txt→txt` 带 `requiresCapability: translate`，属能力边不告警）。已回写 PROBLEMS 214。

**门禁**（本机 2026-12-09）：`just build` 中 3 项环境性红——`TestColdStartP50`（P50 309.6ms vs 预算 100ms）、`TestContractMatrix/deps-py`（py 依赖安装期握手窗口）、`TestDocConvertFlow`（uv 冷缓存期 `plugin.start` 10s 窗口），三项**单跑均 PASS**（deps-py 89.7s / DocConvertFlow 188.3s，另 HEAD 对照 211.3s PASS 证非回归）；`just ui-check` 7/7、`just validate-all` 3 文件 0 error 0 warning、`just sdk-check` 78.0s ok、`just kernelpurity` PASS、`just gen` 零漂移。

**补测（同日复跑，soffice 环境定位）**：`TestDocConvertFlow` 在本机复现为间歇性失败（`gate.execute_command` / `E_PLUGIN_STATE`，一次挂起 >6min）；设 `OCT_SOFFICE_PATH=<LibreOffice>\program\soffice.com` 后单跑 PASS（213.3s），全量 harness 复跑 419.4s 且**仅 `TestColdStartP50` 红**（deps-py / DocConvertFlow 均绿）。根因疑为 `find_soffice()` 在本机解析到 GUI launcher 时 gate 代生的 stdio/退出时序不稳定，详见 PROBLEMS 对应条目（修复待裁，归 M5 段 D 前处理）。

**停点 1 待确认**：① 214 选「warn 降级」而非「删声明」——删声明需把集合式边拆成 62 条显式边对象（data 12 + image 8 + media 42），manifest 可读性崩坏；② kernelpurity 当前两条规则（KP001/KP002），是否需扩展（如禁 `os.Getenv` 白名单外的 OCT_* 读取、禁 `runtime.GOOS` 之外的平台分支）。

**CI 回填**（`da82493`，2026-12-09）：四 job 全 success——build 186s（[48223612887](https://github.com/yuxuan1123/SuperWare/actions/runs/48223612887)）/ verify 98s、contract 234s、ui 50s（[48223612975](https://github.com/yuxuan1123/SuperWare/actions/runs/48223612975)）。前一轮 `f2b1ac2`（纯文档）的 contract job 在 step 8 挂 46 分钟后被超时终止，本轮同用例 234s 通过 → 判定 CI 侧瞬时卡顿，非代码问题。

---

## 2. 段 A：octx 格式 + 打包 + 安装解包 + 回滚

### 现状 → 目标

- 现状：`ImportPlugin`（`kernel/internal/lifecycle/hostpanels_install.go:31` 注释明确）为**文件拷贝版**，入参是插件目录；无 `.octx` 格式定义、无打包器、无版本历史（`state/registry.json` 只有单个 `version` 字段）。
- 目标：`.octx`（zip）成为唯一分发单元；`octctl pack` 产出；内核安装走解包 + 结构校验 + 双 hash 校验；`registry` 记版本历史并支持回滚到上一版。

### 文件清单

| 文件 | 动作 |
|---|---|
| `docs/SPEC-OCTX.md`（新） | 格式规格：zip 布局、`manifest.json` 位置、`files/`、可选 `ui/`、校验字段、版本约定 |
| `kernel/cmd/octctl/main.go` | 增 `pack` 分支（后续 C 段拆分子命令文件） |
| `kernel/internal/lifecycle/octx.go`（新） | 解包、路径穿越防护（`..`/绝对路径/符号链接）、结构校验、hash 校验 |
| `kernel/internal/lifecycle/octx_test.go`（新） | 解包/坏包/穿越/hash 不符单测 |
| `kernel/internal/lifecycle/hostpanels_install.go` | `ImportPlugin` 支持 `.octx` 输入；registry 增 `versions[]` |
| `kernel/internal/lifecycle/registry*.go` | 版本历史读写 |
| `kernel/internal/lifecycle/hostpanels.go` | 新增 `plugin.rollback` 方法（RPC 白名单同步） |
| `schema/rpc.schema.json` | `plugin.rollback` 定义 |
| `schema/errors.json` | 坏包/校验失败错误码（复用 `E_INSTALL_HASH_MISMATCH -32022` 或新增，需裁决） |
| `test/harness/hostpanels_install_cases_test.go` | pack→import→rollback 端到端用例 |

### 完成判据

1. `octctl pack plugins/translate -o build/dist/translate-<ver>.octx` 产出可安装包，重复打包字节稳定（时间戳归零）；
2. 内核安装 `.octx` 与安装源目录语义等价（`plugin.list` 输出一致）；
3. 坏包矩阵全过：缺 manifest / 多余顶层项 / 路径穿越 / hash 不符 / 版本重复，各回明确错误码；
4. 回滚：装 v2 后回滚回 v1，`plugin.list` 版本正确、数据区未丢（`state/plugins/<id>/` 保留）；
5. `plugin.rollback` 进 RPC 白名单且 harness 覆盖正负例；
6. `just gen` 零漂移（rpc.schema / errors.json 改动已生成）。

### 段 A 执行记录（2026-12-21）

| 项 | 结论 | 证据 |
|---|---|---|
| octx 格式（裁决 2） | **zip：顶层 `manifest.json` + `files/**`**，文件名 `<id>-<version>.octx` | `docs/SPEC-OCTX.md` §1；`octx.go` `octxManifestEntry/octxFilesPrefix` |
| 发布产物携带（裁决 2，2026-12-21 修复） | 排除表只留 VCS/缓存目录 + `.pyc/.pyo`；`.exe/.dll` 一律进包；`PackOctx` 校验 `manifest.entry` 在包内（缺失报错并提示先 `just dev-build`） | `octx.go` `octxExcludeDirs/octxExcludeSuffixes`；`TestPackOctxDeterministic`（files=3）/`TestPackOctxCarriesExeAndNativeLibs`/`TestPackOctxRequiresEntry` |
| 双 hash 校验（裁决 3） | 整包 `packageSha256` + `manifest.json` `contentSha256`（= `manifestSha256`）；不符 → `-32022 E_INSTALL_HASH_MISMATCH`；签名 deferral | `TestOctxImportPackage`；`hostpanels_octx_cases_test.go` `TestOctxPackImportRollback` 步骤 2/3 |
| 版本回滚（裁决 4） | 覆盖安装归档到 `state/plugin-versions/<id>/<ver>/`，保留最近 2 版；数据区不动；registry 增 `versions[]`/`packageHash`；`plugin.rollback` 双向、白名单已加 | `plugin_versions.go`；`TestRollbackToPreviousVersion`/`TestRollbackNoHistory`；`server.go` route case 补 `plugin.rollback`；`RegistryList` 行补 `packageHash`/`versions` |
| octctl pack + harness | `octctl pack <dir> [-o] [--json]`；`just pack <id>` / `just pack-all`；harness 端到端 pack→import→list→call→覆盖归档→rollback→数据区保留→坏包矩阵 | `cmd_pack.go`；`test/harness/hostpanels_octx_cases_test.go`（`TestOctxPackImportRollback` 9.7s / `TestOctxBadPackageMatrix` 0.7s PASS） |
| 门禁（本机 2026-12-21） | `go build ./...` 过；`Just gen` 零漂移（diff sha 前后一致）；`just validate-all` 3 文件 0 error 0 warning；`just kernelpurity` PASS（77 文件 0 违规）；`just ui-check` 7/7；`just test-perms` 绿；`just build` 见下方环境性红 | `just pack oct.hello-go` → `build/dist/oct.hello-go.octx`（3.0MB，files=1） |

**停点 2 裁决（2026-12-21，已通过）**：格式定稿确认——裁决 1（octx 格式认，与 `docs/SPEC-OCTX.md` 一致）、裁决 2（缺陷方向认：`.exe/.dll` 进包 + entry 缺失报错 + 打包源 `build/plugins/<id>`）、裁决 3（产物命名**不认** `build/dist/<id>.octx`，统一为 `build/dist/<id>-<version>.octx`，`just pack <id>` 从 `build/plugins/<id>/manifest.json` 取 version 拼名，justfile 与 SPEC §9 同步改）。段 A 未闭合 7 项一并收口（见下「段 A 停点 2 收口」）。

### 段 A 停点 2 收口（2026-12-21，commit `fix(M5-A)`）

| 项 | 变更 | 证据 |
|---|---|---|
| PackageHash 陈旧（真缺陷） | 覆盖安装每次无条件重写 `rec.PackageHash`（`.octx` 来源取新 hash，目录/归档来源置空）；`RollbackPlugin` 回滚源（目录）后 `packageHash` 为空 | `hostpanels_install.go`；`TestRollbackToPreviousVersion` 断言回滚到 v1 后 `PackageHash == ""` |
| 同版本重复覆盖归档 | `archiveCurrentVersion` 遍历 `rec.Versions` 已有同号即跳过复制（不重复入链） | `plugin_versions.go`；`TestSameVersionReinstallNoDuplicateArchive` |
| 归档失败被吞 | 区分「源码态 `rec.Path` 不存在（可跳过）」与 IO 失败 → `errs.IO` 中止安装（`-32010`），registry 保持旧版 | `plugin_versions.go` 返回 `errs.IO`；`hostpanels_install.go` 归档失败即返回；`TestArchiveFailureAbortsImport` |
| 目录安装覆盖无两槽 | 先拷贝到 `state/tmp/install-<ts>` 暂存再 rename 到 `state/plugins-installed/<id>`，失败清理暂存 | `hostpanels_install.go` |
| SPEC 文字对齐 | §1/§8/§9 文件名统一 `<id>-<version>.octx`；§8 去掉不存在的 §5.8 引用改「错误码面见 `kernel/pkg/protocol` 生成表」；§9 写明 `files` 计数不含顶层 `manifest.json`；§1 宿主包 vs 插件包边界 | `docs/SPEC-OCTX.md` |
| 测试缺口 | zip bomb 两条上限（条目 >20000 / 解压 >2GiB）、符号链接拒绝、错误码封顶 `{-32602,-32022,-32003,-32010}`、版本保留上限（3 版后 versions ≤2 且超限目录删）、回滚后 `state/plugins/<id>/` 完整、真实 `.octx` 含 `.dll` 安装在场 | `TestUnpackOctxRejectsTooManyEntries`、`TestUnpackOctxRejectsUnpackedSizeBomb`、`TestUnpackOctxRejectsSymlink`、`TestOctxImportErrorCodeCeiling`、`TestOctxInstalledCarriesNativeLibs`、`TestRollbackToPreviousVersion`（扩容版） |
| `just pack` 拼名 | `octctl pack -o` 支持 `<version>` 占位符（替换 manifest.version）；新增 `octctl pack-all <plugins-root> [--out-dir]`（跨平台替代 cmd `for /d`）；`just pack` → `build/dist/<id>-<version>.octx` | `cmd_pack.go`、`cmd_packall.go`、`justfile`；实测 `just pack oct.hello-go` → `oct.hello-go-0.1.0.octx`，`just pack-all` → 10 个 `.octx` |
| CI 产物校验 | `release.yml` 打包 job 加 `just pack-all` 产物存在性校验（段 B 同文件） | `.github/workflows/release.yml` |

### 段 B 执行记录（2026-12-21，commit `feat(M5-B)`）

| 项 | 变更 | 证据 |
|---|---|---|
| 配置形态（B1 二选一） | **独立文件 `ui/electron-builder.yml`**（未内联进 `ui/package.json`）：appId `com.superware.host`、`productName: SuperWare`、`directories.output: ../build/dist/host`、`files: [out/**, package.json, !**/*.map, !**/*.ts, !**/*.md]`、`extraResources`（`../build/kernel/octd.exe`→`kernel/octd.exe`、`../build/plugins`→`plugins`、`../resources`→`resources`）、`asar: true`、`win.target: [nsis x64, portable x64]`、`signAndEditExecutable: false`、`nsis.artifactName: ${productName}-Setup-${version}.${ext}`、`portable.artifactName: ${productName}-Portable-${version}.${ext}`、`publish: null` | `ui/electron-builder.yml` |
| devDep | `ui/package.json` devDependencies 增 `"electron-builder": "26.18.0"`（固定版本，无 `^`）；`pnpm-workspace.yaml` `allowBuilds: {electron, electron-winstaller}`（pnpm 12 `approve-builds` 产物） | `ui/package.json`、`ui/pnpm-workspace.yaml`、`ui/pnpm-lock.yaml` |
| justfile | 新增 `octd`（`build/kernel/octd.exe`）、`ui-build`（先清 `ui/out` 再 `electron-vite build`）、`dist: dev-build octd ui-build`（nsis+portable）、`dist-portable`；本机缓存 env 内联 `ELECTRON_CACHE=D:\language\electron` / `ELECTRON_BUILDER_CACHE=D:\language\electron-builder-cache`（单行 `&&` 连接，just 每行独立 cmd） | `justfile` L116–137 |
| 打包态 root | `ui/src/main/index.ts` `resolveRoot()` 打包态 `process.resourcesPath`（原 `app.getPath('userData')` → 内核看不到 `plugins/`、`resources/`）；开发态仓库根 | `ui/src/main/index.ts` L38–42（199 行 < 500） |
| 产物（本机 `just dist`） | `build/dist/host/SuperWare-Setup-2.0.0.exe`（154,951,337 B ≈ 148MB）+ `SuperWare-Setup-2.0.0.exe.blockmap` + `SuperWare-Portable-2.0.0.exe`（135,522,957 B ≈ 130MB）+ `win-unpacked/`（424MB 解包目录）；**均 ≤400MB** | `logs/dist-run7.log`（`DIST_EXIT=0`，5m31s；本机沙箱 safe-delete shim 需 `rm -rf build/dist/host` 后以全新 shell 跑——非产品缺陷，CI 无此问题） |
| 包内核查（B3） | `win-unpacked/resources/` = `app.asar`（6.35MB）+ `kernel/octd.exe`（13.77MB）+ `plugins/`（10 个内置插件目录）+ `resources/`（fonts/icons/logo/oct-frame.js/shanhe12/theme）；app.asar 清单 158 项：顶层仅 `out`/`package.json`/`node_modules`；asar 内 node_modules 仅 `react/react-dom/zustand/scheduler/loose-envify/js-tokens` 6 个**生产**包（0 个 devDep：无 electron/electron-builder/vite/vitest/typescript）；`.map` 计数 **0**（asar 内 + 磁盘 resources 目录均 0）；`plugins/` 下 `node_modules` 目录 0 个；`resources/oct-frame.js` sha256 = `sdk/js-frame/oct-frame.js`（单源一致） | `node @electron/asar list … app.asar`；`find … -name '*.map'` |
| 打包态握手（B3 判据 1） | 用 `win-unpacked/resources/kernel/octd.exe --root <win-unpacked/resources>` 实跑：auth 行 port+token → WS `/ws?token=` → `kernel.hello` → `plugin.list` 返回 **10 个插件**（capability-gateway/conversion/data-convert/doc-convert/hy-mt-server/image-convert/media-convert/oct.hello-go/rapidocr-onnx/translate，state=registered）；JSON-RPC 走 WS（非裸 TCP） | `.tmp-ci/probe`（临时探测脚本，未入库）；日志 `plugins 已登记 ×10` |
| 未签名明示 | `README.md` 新增「宿主安装包」节写明「**安装器未签名**……SmartScreen 可能提示『未知发布者』」；`docs/SPEC-OCTX.md` 新增 §11.1 签名 deferral；`release.yml` 顶部注释同口径 | `README.md`、`docs/SPEC-OCTX.md` §11 |
| SPEC 宿主包边界 | `docs/SPEC-OCTX.md` §11.2「宿主包 vs 插件包」对照表（产出者/产物/内容/安装位置/版本）+ B2 硬约束（files 白名单、devDep 不进包、`.map` 排除、`extraResources` 三源、缓存 env、产物不入库）+ §11.3 构建命令；§1 保留一句指引 | `docs/SPEC-OCTX.md` |
| release.yml | `package` job：checkout → setup-go(1.26) → setup-just → **pnpm/action-setup@v4 (version 9)** → mingw64 → `just dev-build` → `just pack-all` → Assert pack-all artifacts → `pnpm -C ui install --frozen-lockfile` → `just dist` → Assert host installer artifacts（nsis≥1、portable≥1、`resources/kernel/octd.exe`、`app.asar`、plugins≥1）→ upload-artifact `superware-installer`（`build/dist/host/SuperWare-Setup-*.exe`、`SuperWare-Portable-*.exe`、`*.yml`、`*.blockmap`，if-no-files-found: error）；env 加 `ELECTRON_MIRROR` / `ELECTRON_BUILDER_BINARIES_MIRROR`（镜像），不设 ELECTRON_CACHE（托管 runner 默认，注释写明）；不新增 secrets、不自动发 release | `.github/workflows/release.yml`（YAML 解析通过，12 steps） |
| 本机门禁 | `just ui-check` 7/7 全绿；`tsc --noEmit -p tsconfig.node.json` 0 错；`gofmt` 既有文件未动 | 命令输出 |

**段 B CI 回填（2026-12-22，HEAD `a9f6519`）**：

| run | job | 结论 | 时长 | 链接 |
|---|---|---|---|---|
| build | build（vet + compile + `go test -race ./...`） | **success** | 199s（run 203s） | https://github.com/yuxuan1123/SuperWare/actions/runs/50942907935 |
| e2e | verify / ui / contract | **success / success / success** | 88s / 62s / 199s | https://github.com/yuxuan1123/SuperWare/actions/runs/50942907821 |
| release | package（`just dev-build` → `pack-all` → `pnpm install` → `just dist` → 断言 → upload） | **success** | 289s（run 293s） | https://github.com/yuxuan1123/SuperWare/actions/runs/50942907857 |

- artifact `superware-installer` 282,663,437 B（≈282MB；含 `SuperWare-Setup-2.0.0.exe` + `SuperWare-Portable-2.0.0.exe` + blockmap/yml），上传成功（01:20:32Z）。
- 段 B 提交（`8c2e396`）后 build/e2e 仍红：继承段 A 引入的三个缺陷（详见 `docs/PROBLEMS.md` 2026-12-22 三行），`a9f6519` 全部修复——
  ① 运行中插件覆盖安装/回滚 `-32010 Access is denied`（Stop 异步 → 删目录前未等进程退出；`waitPluginStopped` + `removeAllRetry`）；
  ② zip bomb 防御先整条读入内存（`readZipEntry` io.ReadAll 2GiB+1 → -race 下 ThreadSanitizer 分配 4.3GB 失败；改中央目录声明大小预检 + 流式落盘 `extractZipEntry`）；
  ③ octx harness 用例依赖 `build/plugins` 预产物（build job 无 dev-build → 改读 harness TestMain 自建 `goExe`）。
- 定位手段（`ea07cb6`）：job 日志下载需仓库权限，改为 build/contract 步骤把 go test 失败行以 `::error::` 输出（check-run annotations 匿名可读）；重定向用 `cmd.exe` 原生文件重定向（shell 管道会被残留孙进程写端挂死）。

**停点 3 验收裁决：通过（2026-12-23）**——安装器形态认可（nsis per-user、`oneClick:false`、可选安装目录 + portable；产物 `SuperWare-Setup-<ver>.exe` / `SuperWare-Portable-<ver>.exe`；`executableName=OctPluginsHost` 合 §15.1）；签名 deferral 认可（`signAndEditExecutable:false`、不配 `CSC_LINK`、CI 无新增 secrets；未签名已明示于 README + SPEC §11.1；签名启用与发版留段 H/发版时人工裁决）；包内核查接受（asar 6 个生产依赖包、devDep 0、`.map` 0；extraResources 三源齐；`resources/oct-frame.js` 与 sdk 单源一致；打包态握手 10 插件可见）。保留意见（不阻塞，仅记录）：asar 内 `package.json` 带 `devDependencies` 字段（仅元数据、无模块）；本机 `just dist` 需先清 `build/dist/host` 属沙箱 safe-delete 环境问题，CI 无此问题。

---
## 3. 段 B：electron-builder 流水线

### 现状 → 目标

- 现状：`ui/package.json` 仅 `"build": "electron-vite build"`；无 electron-builder 依赖、无 `build` 段、无安装器目标；`build/` 下是 dev 产物（octd + 插件 + resources），不是安装包。
- 目标：一条命令产出可安装的 Windows 包（nsis + portable），内嵌 octd 与 resources；CI 增打包 job 并上传 artifact。

### 文件清单

| 文件 | 动作 |
|---|---|
| `ui/package.json` | 增 `electron-builder` devDep + `build` 段（appId/productName/nsis/portable/extraResources） |
| `ui/electron-builder.yml`（或 package.json 内联） | 打包配置：`extraResources` 带 `octd.exe`、`resources/`、`plugins/` 分发策略 |
| `justfile` | `dist` / `dist-portable` recipe |
| `.github/workflows/release.yml`（新） | 打包 job：dev-build → electron-builder → artifact 上传（不自动发 release） |
| `docs/SPEC-OCTX.md` | 补「宿主包 vs 插件包」边界说明 |

### 完成判据

1. `just dist` 本机产出 `.exe` 安装器 + portable 包，安装后能起宿主、`octd` 握手成功、9 个内置插件可见；
2. 安装包内**不含** `node_modules` 开发依赖、不含 `.map`（或明示保留策略）；
3. 未签名状态在 README/安装说明中明示（deferral）；
4. CI 新 job 绿且总时长不拖垮现有四 job（可并行）；
5. artifact 可下载，解包后目录结构与 §4 目录树一致。

---

## 4. 段 C：octctl `init` / `dev` / `migrate`

### 现状 → 目标

- 现状：`main.go` 单文件 `switch` 仅 `validate`、`graph`（`main.go:62-65`）。
- 目标：六子命令齐备，`main.go` 拆为 `cmd_*.go`（每文件 <500 行，§12.1）。

### 文件清单

| 文件 | 动作 |
|---|---|
| `kernel/cmd/octctl/main.go` | 只留分发与 usage |
| `kernel/cmd/octctl/cmd_validate.go` / `cmd_graph.go` | 从 main.go 迁出 |
| `kernel/cmd/octctl/cmd_init.go`（新） | 脚手架：manifest + 入口 + `ui/index.html` + 最小 harness 用例 |
| `kernel/cmd/octctl/cmd_pack.go`（新） | 复用 A 段打包逻辑 |
| `kernel/cmd/octctl/cmd_dev.go`（新） | 开发态：装载指定插件目录 + 热重载（或至少「装→改→重装」一键） |
| `kernel/cmd/octctl/cmd_migrate.go`（新） | 1.0 manifest/目录 → 2.0 结构（只做结构迁移） |
| `docs/REFERENCE.md` | 由 gen 产出，补 octctl 用法（若 gen 覆盖该节则改模板） |

### 完成判据

1. `octctl init demo` 产出的骨架能直接 `octctl validate --release` PASS 且过 harness（自举用例）；
2. `octctl dev <plugin-dir>` 能装到临时 `OCT_ROOT` 并起 octd 握手；
3. `octctl migrate <1.0-plugin-dir>` 对至少 2 个 1.0 真实插件（只读参考 `老架构1.0/`）产出可通过 `validate --release` 的 2.0 目录；
4. 六子命令 `--help` 齐备，`main.go` <200 行、各 `cmd_*.go` <500 行；
5. `just ui-check`（含行数检查）绿。

### 段 C 执行记录（2026-12-22，commit `feat(M5-C)`）

| 项 | 变更 | 证据 |
|---|---|---|
| 拆分（§12.1） | `main.go` 只留分发 + usage（148 行 <200）；迁出 `cmd_validate.go`（169）、`cmd_graph.go`（160）；新增 `cmd_init.go`（368）、`cmd_dev.go`（445）、`cmd_migrate.go`（366）+ `cmd_migrate_rules.go`（153）、`cmd_common.go`（211，仓库根/SDK 定位、拷贝、删除重试、参数重排）；`cmd_pack.go`（104）/`cmd_packall.go`（115）改统一 `parseFlagSet` + 自定义 usage。全部 `cmd_*.go` <500 行 | `wc -l kernel/cmd/octctl/*.go`；`just ui-check` line-limit 绿 |
| 子命令 `--help` 齐备 | init / validate / dev / pack / pack-all / graph / migrate 均有中文 usage + `--help`/`-h` 退出 0（`flag.ErrHelp` 不再误报 2）；顶层 `--help`/`help` 同口径 | `TestSubcommandHelp`（`kernel/cmd/octctl/main_test.go`） |
| `octctl init` | `init <id> [--dir] [--kind app\|tool] [--type node\|python] [--name] [--force] [--json]`：manifest v2 最小合法集（schemaVersion 2 / minHostVersion 2.0.0 / kind / type / entry / functions / ui / load_mode / limits / recycle）+ 入口（main.js 或 main.py，官方 SDK 零协议帧）+ SDK 副本（`oct-sdk/` 或 `oct_sdk/`，`OCT_SDK_DIR` 可覆盖）+ `ui/index.html`（kind=app）+ README + `test/harness/<id>_cases_test.go.tmpl`（最小 harness 用例模板，`.tmpl` 后缀避免被 `go test ./...` 编译）；示例方法名 **`hello`**（`ping` 为协议探活保留方法，已避让） | `octctl init demo --dir …` → `octctl validate … --release` PASS；`TestInitScaffoldNode` / `TestInitScaffoldPythonTool` / `TestInitRejectsBadArgs` |
| 自举 harness 用例 | 新增 `TestInitScaffoldBootstrap`：`octctl init demo` → `validate --release` PASS → 装入临时 OCT_ROOT → octd 握手 → `plugin.list` 见 demo → `plugin.call hello` 返回 `{ok:true,id:"demo"}`；harness `TestMain` 增建 `octctlExe` | `test/harness/init_cases_test.go`（PASS 0.57s，`-race` 同过） |
| `octctl dev` | `dev <dir> [--octd] [--root] [--call] [--params] [--watch] [--timeout 30s] [--keep] [--json]`：校验加载期规则 → 拷贝到 `<root>/plugins/<id>`（缺省临时 root）→ 起 octd 读 auth 行 → WS `/ws?token=` → `kernel.hello` → `plugin.list` 校验可见 → 可选 `plugin.call` 冒烟；退出 kill octd + 重试清理临时 root；`--watch` 轮询目录指纹（路径+大小+mtime）改动后停旧会话→重装→重启握手 | `TestDevHandshake`（init 脚手架 → `dev --octd <octdExe> --call hello`，PASS 0.31s）；本机手工 `--watch` 改 `main.js` → 输出「检测到插件目录改动…重载完成」 |
| `octctl migrate` | `migrate <1.0-dir> [-o] [--kind] [--force] [--json]`：1.0→2.0 结构迁移——补 schemaVersion=2/minHostVersion；type 小写（Go→go）；kind 缺失按 ui 推断（有 ui→app，否则 tool，`--kind` 覆盖）；移除 dependencies（python 无 codeDeps 时由 requirements.txt 合成）；权限过滤 §13.2 八位（1.0 `state` 移除并注记）；profiles 补 entry；nativeLibs/providesModels/commands/hotkeys/externalDependencies/conversions/functions/ui 按 2.0 schema 过滤 1.0 专有字段（如 `nativeLibs.default`、`providesModels.sizeBytes/license`）；providesModels 绝对路径转相对 models-root 并告警人工核对；迁移后自动跑 `validate --release`，有 error 即 exit 1（产物保留） | 5 个真实 1.0 manifest 夹具（`kernel/cmd/octctl/testdata/legacy/{hashcheck,netwatch,colorpicker,rapidocr-onnx,conversion}`）：`TestMigrateFixtures` PASS；**全部 28 个真实 1.0 插件**（只读 `D:/Project/ElectronProject/OctPlugins/plugins`）实跑 migrate → validate --release **28/28 PASS**（`TOTAL_FAILS=0`） |
| `docs/REFERENCE.md` | protogen 模板（`tools/protogen/internal/emit/reference.go`）新增「octctl 子命令（§14；M5 段 C）」表（7 子命令用法 + exit code 约定）；`just gen` 重新生成，零漂移（除 REFERENCE 外无生成物改动） | `docs/REFERENCE.md`；`just gen` 输出 |
| 本机门禁（2026-12-22） | `go vet ./...`、`go build ./...` 过；`go test -race ./kernel/cmd/octctl` PASS（1.4s）；`go test -race ./test/harness -run 'TestInitScaffoldBootstrap\|TestDevHandshake'` PASS（27.4s）；`just validate-all` 3 文件 0 error 0 warning；`just ui-check` 7/7；`just kernelpurity` PASS（85 文件 0 违规） | 命令输出 |

**段 C CI 回填（2026-12-22，HEAD `bca8188`）**：

| run | job | 结论 | 时长 | 链接 |
|---|---|---|---|---|
| build | build（vet + compile + `go test -race ./...`） | **success** | 3m45s（run 3m49s） | https://github.com/yuxuan1123/SuperWare/actions/runs/50948192740 |
| e2e | verify / ui / contract | **success / success / success** | 1m30s / 53s / 3m24s | https://github.com/yuxuan1123/SuperWare/actions/runs/50948192793 |
| release | package（`just dev-build` → `pack-all` → `pnpm install` → `just dist` → 断言 → upload） | **success** | 5m29s（run 5m32s） | https://github.com/yuxuan1123/SuperWare/actions/runs/50948192746 |

- 段 C 一次全绿（build/e2e/release 均 success，无新增红项）；本机验证与 CI 一致。

**段 C 验收裁决：通过（2026-12-23）**——验收方独立实测 HEAD `5ca1f46`：`go build ./...`、`go test ./kernel/cmd/octctl`（1.17s）、行数（main.go 148 <200、各 `cmd_*.go` 均 <500）、`octctl init demo` → `validate --release` PASS、七子命令 `--help` exit 0、`just gen` 零漂移、`kernelpurity` 85 文件 0 违规、`ui-check` 7/7、`validate-all` 3 文件 0/0、CI 三 run 均过；`migrate` 只写 `-o` 输出目录（不写 1.0 源）已读码确认；28/28 真实 1.0 插件覆盖超过判据（≥2）。待办（不阻塞段 D，必须落）：① `octctl init` 的 SDK 副本靠仓库根（或 `OCT_SDK_DIR`）定位，脱离仓库（打包后的 `octctl.exe`）会报「未找到仓库根」→ 段 H 的 README/PLUGIN-DEV 写明「`octctl init` 需在仓库内或设 `OCT_SDK_DIR`」，`docs/PROBLEMS.md` 登记 deferral（段 H 前评估是否 `go:embed` sdk 进 octctl）；② `octctl dev --watch` 重装依赖 `removeAllRetry`，若插件进程仍在退出窗口内撞锁偶发失败，按消抖（等终态）处理，不得 SKIP/吞错（观察项，出现即修）。

---

## 5. 段 D：插件 batch 1（轻量纯逻辑 6 个）

### 范围

| 插件 | §16 规格要点 | 迁移难点 |
|---|---|---|
| `tree` | 目录扫描、生成文本树、文件预览；UI 经 iframe 桥 | 大目录性能与路径校验 |
| `hashcheck` | 文件哈希/校验清单；异步任务（start/status/results/cancel）、导出、已知向量自检 | 异步任务模型（taskId + 进度快照） |
| `hardware` | OS/CPU/内存/磁盘/GPU + 系统报错日志 + 全量快照 | 平台信息采集面收敛 |
| `browser` | 浏览器面板意图转发（open/close-tab/shell 事件） | 插件进程不得依赖 Electron |
| `screenlock` | 全屏锁屏留言 + 密码解锁 + 热键 Alt+L + 应急出口 | 锁屏进程纳入 Job 树 |
| `mdeditor` | Monaco MD 编辑器：目录扫描、编辑、原子写、预览 | Monaco 定制构建 ≤6MB；大文件走数据面 |

### 文件清单（每个插件统一五件套）

`plugins/<id>/manifest.json` + 入口源码 + `ui/`（如需要）+ `test/harness/<x>_cases_test.go` + `e2e` 冒烟条目。

### 完成判据

1. 6 个插件 `octctl validate <manifest> --release` PASS（0 error 0 warning）；
2. 每插件 ≥2 用例（正例 + 一个负例/边界），全量 `go test ./test/harness -count=1` 绿；
3. 权限面如实声明，`verify` job 的权限接线静态检查通过（不出现「声明了不用」或「用了没声明」）；
4. `just ui-check` 文件行数与色值检查绿；
5. 真机冒烟：6 插件装入后侧栏可见、面板可开、无启动 warn。

### 执行记录（段 D，2026-12-23）

- **交付（六插件五件套）**：
  - `tree`（Go，`file_read`）：`scan` / `preview`；root 绝对路径校验（拒 UNC/盘符根/`..`）、相对路径拒绝穿越/盘符/绝对路径并经 `filepath.Rel` 复核；扫描深度默认 8（硬 32）/条目默认 2000（硬 10000），超限回 `-32602` 明确错误，不跟随符号链接；预览经 `gate.file_exists` + `gate.file_read`（默认 64KB / 硬 1MB，UTF-8 安全截断）。
  - `hashcheck`（Go，`file_read`+`file_write`）：异步任务 `taskId` + 进度快照（`start/status/results/cancel/export/selftest`）；后台 `ch.Busy(10min)` 声明忙碌、逐文件流式哈希；导出 text/csv/json（`outPath` 经 `gate.file_write`）；已知向量自检 6 条（sha256 空串/abc/1,000,000 个 a、md5 空串/abc、sha1 abc）。
  - `hardware`（Go，`execute_command`）：平台分支收敛到 `collectHost`（`collect_windows.go` / `collect_other.go` 构建标签分文件）；Windows 侧 OS/CPU/内存/磁盘/GPU 走 `x/sys/windows` 原生 API + 注册表，系统事件经 `gate.execute_command` 调 PowerShell 读 System 日志（失败降级为空列表 + `warnings`，不影响其余字段）；快照 3s 缓存；`overview/cpu/memory/disk/gpu/events/snapshot`。
  - `browser`（Node，权限 0）：纯意图转发（`browser.shell` / `browser.open` / `browser.close-tab` 事件），插件进程不 require Electron；`browse` 仅允许 `http(s)://`；`startup.list/save` 原子写 `OCT_PLUGIN_DATA/startup.json`。
  - `screenlock`（Node，`spawn_process`）：语句落盘原子写；锁屏窗经 `gate.spawn` 由内核代生 `lock.ps1`（纳入 Job 树，octd 死则锁屏窗死）；`lock.ps1` 新增 `-StopFile` 200ms 轮询实现 `unlock`；保留密码解锁（内置不返 RPC）、`Alt+L` 热键、`Ctrl+Alt+Shift+Q` / 左上角连点 5 次应急出口、`-RestoreOnly` 任务栏自愈；`dryRun` 自检。
  - `mdeditor`（Go，`file_read`+`file_write`）：`state/setroot/list/read/write`；目录扫描 `.md/.markdown`（深度 ≤8、条目 ≤5000、跳过隐藏目录/符号链接）；`read` 经 `gate.file_read` 分页（默认 512KB/页、硬 4MB/页）；`write` 原子写（同目录 `<target>.oct-tmp` 经 `gate.file_write` 写/按 offset 追加，完成后 `os.Rename` 覆盖目标，失败不碰目标）；Monaco 定制构建 `ui/lib/monaco/`（monaco-editor 0.52.2 + esbuild 0.25.0，editor core + editor.all contributions + markdown，worker 源码内嵌经 Blob URL 启动适配 sandbox iframe；`monaco.js` 3.53MB + `monaco.css` 126KB ≈ 3.7MB ≤ 6MB，构建说明 `ui/lib/monaco/BUILD.md`）；预览用 markdown-it（MIT，116KB）。
- **SDK 修正**：`sdk/node/oct-sdk/index.js` `respondErr` 透传 `error.data.diag`（插件错误按 §5.8 单源码透传，不再一律被包装成 -32004）；handler 调用改 `Promise.resolve().then(() => fn(...))`，同步 throw 的 `SDKError` 不再崩进程（screenlock `set` 空语句崩溃根因）。
- **权限面审计**：`kernel/internal/perms/plugin_perm_test.go` 新增 `TestPluginPermsHonest`（Go AST 识别 `Gate()` 变量/直调 + JS/Python `gate.<method>(` 文本识别，比对 manifest `permissions`），接入 `just test-perms`（`-run "TestWiring|TestIsHighRisk|TestPluginPermsHonest"`）；段 D 六插件 0 偏差；M4 既有三项「声明了不用」在 `legacyAllow` 显式登记并在 `docs/PROBLEMS.md` 记基线。
- **构建与遗留**：`justfile dev-build` 补 6 插件（4 个 Go 编译 + manifest/ui 复制；2 个 Node 复制 main.js/manifest/ui/`sdk/node/oct-sdk`；screenlock 带 `lock.ps1`）；`mdeditor` 大文件走控制面分页、数据面流未接（宿主无流消费端），已在 `docs/PROBLEMS.md` 登记 deferral。
- **验证**：
  - `octctl validate plugins/<id>/manifest.json --release`：6/6 PASS（0 error 0 warning）；
  - `test/harness/batch1_cases_test.go`：12 用例（每插件 2：正例 + 负例/边界）全 PASS；全量 `go test ./test/harness -count=1` 本机 PASS（283.659s）；tree `preview` 改分页读取后 tree 两用例重跑 PASS；CI（`3afca05`）：build `51272200402` success、e2e `51272200504` success（verify/contract/ui 全 success）、release `51272200388` package success（artifact 上传成功）；
  - `just test-perms` PASS（含 `TestPluginPermsHonest`）；`just kernelpurity` PASS（85 文件 0 违规）；`just ui-check` 7/7；`just gen` 零漂移；
  - 冒烟（`build/kernel/octd.exe --root build`）：6 插件全部登记（browser/screenlock 握手成功、无插件专属启动 warn；既有 models 显存探测 warn 属 rapidocr/translate 预存）；6 个 `/plugin/<id>/ui/index.html` 均 200，`mdeditor` 的 `monaco.js` 200（3,525,052 字节）。
- **状态**：段 D 完成，停点 4 待验收方裁决（插件用例密度 ≥2 是否够 + e2e 冒烟口径；真机 Electron 面板侧栏/面板开启未做 GUI 实测，仅做 build-root octd 登记 + UI 静态资源 200 冒烟）。
- **停点 4 裁决（2026-12-23）：通过**。验收方独立实测 HEAD `0261d19`：`go build ./...` 过、`just dev-build` 产出 21 个插件目录；段 D 六插件 + 段 E 五插件 harness 22 用例全 PASS（213.7s）；六插件 `manifest.json --release` 全 PASS；`just test-perms`（含 `TestPluginPermsHonest`）PASS；`just kernelpurity` PASS（90 文件 0 违规）；`just ui-check` 7/7；`just gen` 零漂移。裁决口径（以后各段沿用）：① 用例密度每插件 ≥2（正例 + 负例/边界）为下限，不再加码；② e2e 冒烟以 harness 端到端（真实 octd + 真实插件进程 + WS RPC）为准，Electron GUI（侧栏可见/面板开/透明置顶窗/选区回传/取色钩子/锁屏窗）列为本机人工冒烟清单，段 H 收口前一次性补做并记入 ACCEPTANCE-M5，起不来的登记未验项 + 原因；③ validate 口径 = `plugins/<id>/manifest.json --release`（schema/发布规则）+ `build/plugins/<id>`（entry 存在），源目录直接 validate 报 entry 缺失为预期，CI verify 已加全量 `build/plugins/*` 校验。

---

## 6. 段 E：插件 batch 2（交互/系统集成 5 个）

### 范围

| 插件 | §16 规格要点 | 迁移难点 |
|---|---|---|
| `home` | 考勤打卡（checkin API + 冗余打卡）、工作模式脚本开关、网络状态、隐私黑屏 | 凭据走 §13.3 密钥库；`load_mode=always` |
| `colorpicker` | 全局取色 + 历史持久化（Rust napi） | napi 模块构建与权限面 |
| `colorpicker_overlay` | 取色放大镜：透明置顶窗 + 放大预览 + 取色回传 | §12.3 标准桥协议；禁宿主私有 IPC |
| `translate_overlay` | 翻译选区：全屏选区截取 + 结果浮窗 | 同上 + 与 translate 采集面复用 |
| `seat-query` | 座位表查询：lark-cli 导出 xlsx → python 转 JSON → 缓存 + 查询/自动刷新 | 表格 token 走密钥库；保留样式 |

### 完成判据

1. 5 插件 validate PASS；overlay 两件必须有 commands/functions 自描述（不许零声明壳）；
2. 密钥库链路有正负例（凭据缺失 → 明确错误码，不崩不伪造）；
3. `home` 的 `load_mode=always` 冷启动不影响 `TestColdStartP50` 预算（必要时分轮采样）；
4. 每插件 ≥2 用例；overlay 走标准桥协议的断言（禁止私有通道）；
5. 真机冒烟：透明置顶窗可见、选区回传成功、取色历史落 `OCT_PLUGIN_DATA`。

### 执行记录（段 E，2026-12-23）

- **§13.3 密钥库（内核侧基础设施）**：
  - `kernel/internal/secrets/`：`Store`（`state/secrets.json`，0600，原子写 tmp+rename）；按 `pluginId` 分桶；`Set/Get/Delete/Names`；值经 Windows DPAPI（`CryptProtectData/CryptUnprotectData`，`dpapi_windows.go`）加密后 base64 落盘，非 Windows 降级 `"plain"`（仅本地开发/测试口径，`dpapi_other.go`）；每次操作从磁盘读最新内容，`octctl secret set` 在 octd 运行期写入即时生效。
  - `kernel/internal/app/app.go` 装配 `state/secrets.json`（打开失败仅 warn，不阻塞启动）；`kernel/internal/lifecycle/manager.go` 增 `SetSecrets()/secretsStore()`。
  - `gate.net_request` 新增 `useSecret`：内核从该插件分桶取凭据注入 `Authorization: Bearer <secret>`（覆盖调用方自带 Authorization）；缺失/损坏回 `-32004 E_PLUGIN_STATE`（消息含 `octctl secret set <pluginId> <key>` 提示），不崩不伪造。
  - `gate.execute_command`/`gate.spawn`（`gates_proc.go`，由 `gates.go` 拆出以满足 <500 行）：args/command 支持 `{{secret:KEY}}` 占位符由内核代填（CLI 如 lark-cli 只能从命令行取令牌；缺凭据回 `-32004` 且不启动进程；审计只落键名不落明文）+ 可选 `cwd`（lark-cli 只允许写当前工作目录/账户临时目录）。**属文档外扩展（内核 gate 参数面），已在 `docs/PROBLEMS.md` 登记待验收方追认**。
  - `octctl secret set|list|rm`（`kernel/cmd/octctl/cmd_secret.go`）：`set` 支持 `--value` 或 stdin 单行（不进命令行历史）；`list` 只列键名不读明文；`--root` 默认仓库根。
  - 单测：`secrets_test.go`（持久化/权限与无明文/损坏文件/空值拒绝）；`gates_secret_test.go`（占位符代填 + cwd 正例、缺凭据不启动进程负例、net_request useSecret 正负例）。
- **五插件五件套**：
  - `home`（Go，`network + execute_command + spawn_process`，`load_mode=always`）：`state/task.*/clockin.state/clockin.refresh/workmode/blackout/blackout.state/net.status/net.toggle`；任务/打卡状态落 `OCT_PLUGIN_DATA/home_state.json`（原子写）；考勤监听（时间线计划 0.5s/60s、17:30 单次探测）经 `gate.net_request` + `useSecret:"CHECKIN_TOKEN"` 由内核代签；工作模式/网络切换/网络探测经 `gate.execute_command`；`blackout.ps1` 经 `gate.spawn` 纳入 Job 树（UTF-8 BOM 保留，单实例互斥体/逃生口沿用 1.0）；配置 `OCT_PLUGIN_DATA/home.json`（缺省走默认值，不含任何凭据）。
  - `colorpicker`（Go，权限 `[]`）：全局取色改 Go 原生 Win32 `WH_MOUSE_LL` 低级鼠标钩子 + `GetPixel`（`pick_windows.go`，独立 OS 线程消息循环、右键取色/双击右键或 Esc 退出、线程级 DPI 感知；非 Windows 回明确不支持错误）；历史 `OCT_PLUGIN_DATA/color_state.json`（去重前置、上限 200、原子写）；事件 `colorpick.color` / `colorpick.end`。1.0 Rust napi 模块与 2.0 Go 插件进程模型不兼容 → napi 原生模块桥接归段 F `napi_rs_tool`（PROBLEMS 登记）。
  - `colorpicker_overlay`（Node，`kind:"overlay"`，权限 `[]`）：`state/set/reset/show` + `/magnifier`；`show` 发 `overlay.request` 事件请求宿主开窗；`ui/overlay.html` 经 `oct-frame.connect({injected: window.octOverlay.bridge})` 走 `plugin.call` 白名单（无私有通道），轮询 `state` 渲染放大镜浮层。
  - `translate_overlay`（Node，`kind:"overlay"`，权限 `[]`）：`state/begin/select/result/reset/show` + `/translate-select`；选区状态机 `idle → selecting → result`；`begin`/`select` 发 `translate.select.begin`/`translate.select` 意图事件（采集/OCR/翻译由 translate 采集面承接，本插件不碰 `gate.capture_screen`）；矩形校验（数值/正宽高/上限 10000/非负坐标/须先 begin）。
  - `seat-query`（Go，`execute_command`，`load_mode=always`）：`state/data/refresh/query`；`refresh` 经 `gate.execute_command` 调 lark-cli `sheets +workbook-export --spreadsheet-token {{secret:SPREADSHEET_TOKEN}}`（cwd=临时目录）→ 复制 `seat-latest.xlsx` → python `_xlsx_to_json.py` 转 `floor-data.json`（保留 fill/fontColor/bold/合并/行高列宽，脚本沿用 1.0 并随插件分发）；令牌只在密钥库（源码/配置/插件内存均无明文）；候选 lark-cli/python 解析（显式配置唯一候选，不静默回退）；后台 30s ticker 检查 `nextRefresh` 自动刷新；`data`/非空 `query` 在无 payload 时回 `-32004` 不伪造；`cache.json` 记 `updatedAt/nextRefresh/revision`。
- **构建与 harness**：`justfile dev-build` 补段 E 五插件（3 个 Go 编译 + 2 个 Node 复制 main.js/manifest/ui/oct-sdk + home `blackout.ps1` + seat-query `_xlsx_to_json.py`）；`test/harness/harness.go` + `harness_test.go` 增 `homeExe/colorpickerExe/seatQueryExe` 构建；新增 `test/harness/batch2_cases_test.go` 10 用例（home 2 / colorpicker 2 / colorpicker_overlay 1 + overlay 静态协议 1 / translate_overlay 1 / seat-query 3）。
- **实现期修复**：`home` 插件 `gate` 响应解码缺陷——SDK `GateClient.Exec/Spawn/NetRequest` 返回 `json.RawMessage`，初版直接断言 `map[string]any` 导致考勤/脚本结果恒判失败（harness 密钥库正例抓出）；改为统一 `asMap` 解码（`ops.go`）后正负例均绿。
- **验证**：
  - `octctl validate plugins/<id>/manifest.json --release`：5/5 PASS（0 error 0 warning）；
  - 内核单测：`go test ./kernel/... ./sdk/... -count=1` PASS（含 secrets / gates_secret 新用例）；
  - 段 E harness 用例（10 个）全 PASS；全量 `go test ./test/harness -count=1` 本机 PASS（279.856s）；
  - `just test-perms`（含 `TestPluginPermsHonest`）PASS（段 E 五插件 0 偏差）；`just kernelpurity` PASS（90 文件 0 违规）；`just ui-check` 7/7 绿；`just gen` 零漂移；
  - `TestColdStartP50` 口径：空 root 采样，不受 `home`/`seat-query` 的 `load_mode=always` 影响（判据 3 满足，全量 harness 内 PASS）；
  - 冒烟（`build/kernel/octd.exe --root build`）：`home`/`seat-query` spawn + 握手成功（running），`colorpicker`/`colorpicker_overlay`/`translate_overlay` 登记为 lazy（registered），无段 E 插件启动 warn；5 个 `/plugin/<id>/ui/*` 均 200。
- **状态**：段 E 完成，待验收方裁决（内核 gate 扩展追认 + 用例密度 + 真机 GUI 冒烟口径；透明置顶窗/选区回传/取色钩子未做真机 GUI 实测，仅 build-root octd 登记 + UI 资源 200 冒烟 + 状态机/协议用例）。
- **段 E 裁决（2026-12-23）：通过（含文档外扩展追认）**。验收方独立实测同停点 4（HEAD `0261d19`）：§13.3 密钥库（`secrets.Store`，DPAPI 加密、0600、按 `pluginId` 分桶、每次读盘最新）追认；`octctl secret set/list/rm` 追认（`set` 走 stdin 避免进历史、`list` 只列键名）。文档外扩展追认（`docs/PROBLEMS.md` 保留原文并补追认）：① `gate.net_request.useSecret` → `Authorization: Bearer <secret>`，缺凭据 `-32004` 不崩不伪造；② `gate.execute_command`/`gate.spawn` 的 `command`/`args` 支持 `{{secret:KEY}}` 内核代填 + 可选 `cwd`。追认约束：占位符只允许出现在 `command`/`args`（与 `net_request.useSecret`），不得扩展到任意字段；缺凭据必须 `-32004` 且不启动进程；审计只落键名不落明文；明文不得进日志/错误信息。deferral 认可：非 Windows `plain` 降级（仅开发/测试）；宿主设置面板凭据入口未做（段 H 文档写明限制并评估）。

---

## 7. 段 F：插件 batch 3（高危/重依赖 4 个）

### 范围

| 插件 | §16 规格要点 | 迁移难点 |
|---|---|---|
| `napi_rs_tool` | napi 原生模块桥：load/call/subscribe/unload/list | **权限面必须如实声明**（任意 `.node` 执行 = 高危，走 §13.2 审计） |
| `proxy` | Mihomo 控制台：策略组/节点切换、延迟测试、Rule/Global/Direct、系统代理开关 | 节点凭据走密钥库；mihomo 按需下载（网络面） |
| `sync` | 剪贴板跨设备同步：引擎在主进程，插件为声明与设置面 | 引擎属宿主模块，不属插件逃逸 |
| `oim` | OCT 输入法：TSF DLL ⇄ oimd broker(librime) ⇄ 插件 TCP 桥；词库、热键部署、剪贴板桥、上屏历史 | 双向通道 + 上行事件广播；最小权限；最重 |

### 完成判据

1. 4 插件 validate PASS；`napi_rs_tool` 的权限声明与审计日志有正负例（越权调用被拒且留审计）；
2. `proxy` 的网络面声明显式（离线默认，联网需显式 profile，与 media-convert m3u8 同口径）；
3. `sync` 引擎接线不破坏宿主既有模块边界（插件侧只有声明/设置面，无逃逸通道）；
4. `oim` 双向通道有最小连通用例（无真实 TSF 环境时用 mock broker 承载语义，并登记未验项）；
5. 每插件 ≥2 用例；全量 harness 绿；真机冒烟（能起则起，起不来的登记未验项 + 原因）。

### 执行记录（段 F，2026-12-24）

- **四插件五件套 + UI**：
  - `napi_rs_tool`（Node，`kind=tool`，`permissions=["file_read","execute_command"]`，`load_mode=lazy`）：`load/call/subscribe/unload/list`。`load` 仅收绝对路径 `.node`，先 `gate.file_exists` + `gate.file_read` 校验 PE/ELF 魔数头，再经 `gate.execute_command` 跑 `node -p process.versions.modules` 做 NODE_MODULE_VERSION 探测（ABI 不符拒绝加载），最后 `require` 加载；`call` 调导出函数（未导出方法 `-32602`）；`subscribe` 仅在模块导出 `on` 时转发 `napi.event`；`unload` 清 require 缓存（未知模块 `-32004`）；`list` 返回已载模块与订阅数。**权限面如实声明**（任意 `.node` 执行 = 高危），未新增私有通道/权限位/gate；内核 `-32005` 权限拒绝原样透传（不包装成 `-32004`）。
  - `proxy`（Go，`kind=app`，`permissions=["network","execute_command","file_write"]`，`net=false`）：13 个函数（`state/config.get/config.save/groups/select/delay/mode/rules/sysproxy.on/off/status/mihomo.ensure/version`）。网络面显式：顶层 `net=false`，`profiles.default.net=false`（离线默认）、`profiles.online.net=true,optional=true`；离线调用联网/执行操作回 `-32005/E_PERMISSION_DENIED`（与 `media-convert` m3u8 同口径），须显式传 `profile="online"`。控制器请求走 `gate.net_request` + `useSecret`（内核代签 `Authorization: Bearer`，缺凭据 `-32004` 且提示 `octctl secret set`）；配置 `OCT_PLUGIN_DATA/proxy.json` 只存**密钥库键名**（`controllerSecretKey/nodeSecretKey`），拒绝明文凭据字段、非 http(s) controller、非法键名（`-32602`），源码/配置零明文、明文不进日志；系统代理开关走 `gate.execute_command`（默认 `reg.exe`，`sysproxyTool` 可显式配置候选）；`mihomo.ensure` 走 `gate.net_request` 4MB `Range` 分块 + `gate.file_write` 追加落盘 + sha256 校验，`mihomo.version` 经 `gate.execute_command` 执行 `-v`。
  - `sync`（Go，`kind=app`，`permissions=[]`，`net=false`）：仅声明与设置面，3 个函数 `state/validate/events`；`state` 声明引擎归属宿主主进程（`host:clipboard-sync` / `ui/src/main/clipboard-sync.ts`，间隔键 `clipboardSyncMs`，事件 `clipboard.changed`，`permissions=[]`、`escapeChannels=[]`）；`validate` 规范化并校验 `enabled/intervalMs(500–60000)/deviceName(≤64)/maxTextBytes(≥1)/includeImages`，越界/非法类型/未知字段 `-32602`；源码无 `gate.*`、无 `os/exec`、无 socket/net/http、不落盘用户数据。宿主引擎 `ui/src/main/clipboard-sync.ts` 与 `index.ts` 接线未改动（边界由静态用例锁定）。
  - `oim`（Go，`kind=app`，`permissions=[]`，`net=false`）：16 个函数（`state/connect/disconnect/engine.status/candidates/commit/lexicon.{list,add,remove,import}/deploy/hotkey.set/clipboard.bridge/history.{list,clear}/events`）；仅允许回环地址（`127.0.0.1/localhost/::1`，非回环 `-32602`）；下行 JSON-lines RPC（id 关联 + 超时），上行 broker 事件入环形缓冲并经 `ch.Emit("oim.event")` 广播；broker 不在线/断开明确 `-32004` 且插件不崩、`state.lastError` 记录；`disconnect` 不 close 通道（非阻塞写断开错误，避免 send-on-closed 竞态）。TSF DLL ⇄ `oimd` broker(librime) 真实链路未验（见下）。
- **内核接线补齐（按既有 schema 声明，非新增通道）**：
  - `schema/rpc.schema.json` / `docs/REFERENCE.md` 早已声明 `perms.list / perms.audit / perms.authorize / perms.revoke`，但 `kernel/internal/ipc/server.go` 路由缺失（-32601）。本轮补齐：`perms.Gate.Declared()`、`kernel/internal/lifecycle/perms_panels.go`（`PermsList/PermsAudit/PermsAuthorize/PermsRevoke`）、`kernel/internal/ipc/server_perms.go`（`routePerms`）+ `server.go` case 转发。未新增权限位/新 gate/私有通道；`docs/PROBLEMS.md` 登记待验收方确认。
- **SDK 修复**：`sdk/node/oct-sdk/index.js` 的 `GateClient.exec(argv, timeoutMs)` 旧实现发 `{argv}`，与内核 `gate.execute_command` 期望的 `{command,args,timeout_ms}` 不匹配；改为 `{command: argv[0], args: argv.slice(1), timeout_ms}`（空 argv `-32602/E_INVALID_PARAMS`），与 Go/Python SDK 对齐。
- **构建与 harness**：`justfile dev-build` 补段 F 四插件；`test/harness/harness.go` + `harness_test.go` 增 `proxyExe/syncExe/oimExe/fakeRegExe/fakeMihomoExe` 构建（`examples/faketool` 同源按 exe 名扮演 `fakereg`（reg 替身）与 `mihomo`（`-v` 打印 mock 版本））；新增 `test/harness/batch3_cases_test.go` 8 用例（`TestNapiRsToolPermsAudit` / `TestNapiRsToolLifecycle` / `TestProxyOfflineAndController` / `TestProxySysproxyAndMihomo` / `TestSyncDeclarationValidate` / `TestSyncBoundaryStatic` / `TestOimMockBrokerBidirectional` / `TestOimBrokerDown`）。`napi_rs_tool` 用 mingw gcc + dlltool 针对 `node.exe` 导出表编译最小 N-API `.node` 夹具（不依赖第三方 napi-rs 构建）。
- **静态门禁修正（检查工具识别缺口，非削弱规则）**：
  - `kernel/internal/perms/plugin_perm_test.go`：`gateMethodPerm` 缺协议方法名字面量 `gate.file_read / gate.file_write` 映射（`CallKernel("gate.file_write")` 形态未被计入）→ 补 `file_read / file_read_bytes / file_write`；`proxy` 声明 `file_write` 与 `mihomo.ensure` 实际调用一致。
  - `tools/kernelpurity/main.go`：KP001 扫描跳过 `ast.ImportSpec`（import 路径不是插件身份字面量；否则新插件 id `sync` 与 Go 标准库 `import "sync"` 冲突产生 22 处误报）；KP001 对真实插件 id 字面量规则不变。
- **实现期修复**：① `napi_rs_tool` `probeAbi()` catch 把内核 `-32005` 包装成 `-32004` → 对 `oct.SDKError` 原样透传；② 安全策略程序黑名单拦截名为 `reg.exe` 的进程（含测试替身）→ 替身改名 `fakereg.exe` + `proxy` 增 `sysproxyTool` 显式配置项，测试经 `gate.execute_command` 调替身，不触碰真实注册表；③ `oim` `disconnect` close 通道与读循环竞态 → 非阻塞写错误响应。
- **验证**：
  - `octctl validate plugins/<id>/manifest.json --release` 与 `build/plugins/<id> --release`：4/4 PASS（0 error 0 warning）；`build/plugins/*` 全量 25 目录 release 校验 0 fail；
  - `just test-perms` PASS；`just kernelpurity` PASS（92 文件 0 违规）；`just sdk-check` PASS；`just ui-check` 7/7 绿；`just gen` 零漂移；`just validate-all` PASS；
  - 段 F harness 8 用例全 PASS（`TestNapiRsToolPermsAudit` 14.14s、`TestProxySysproxyAndMihomo` 24.61s 单跑复证）；全量 `go test ./test/harness -count=1`：除 `TestColdStartP50` 外全 PASS（含 `TestDocConvertFlow`）。`TestColdStartP50` 本机失败为**机器态**：同机一个仅 `fmt.Println("ok")` 的空 Go 程序启动即需 ~215ms（Defender/进程创建开销），octd 启动 ~350ms（其中自身初始化 ~130ms），样本 296–337ms 远超 100ms 预算；非段 F 回归（段 F 未触碰 octd 启动路径），待 CI contract job 复验。
- **真机冒烟**：`build/kernel/octd.exe --root build` 可起；4 插件 `validate` + harness 真实 octd/WS/插件进程链路覆盖；真机依赖未验项见 `docs/PROBLEMS.md`（`oim` 真实 TSF/librime、`proxy` 真实 Mihomo/真实注册表、`napi_rs_tool` 业务 `.node`、Electron GUI 面板归段 H 人工清单）。
- **状态**：段 F 完成，待验收方裁决（`perms.*` 路由按既有声明补齐是否需追认 + 真机依赖未验项口径）。
- **CI 实测（`c600173`，三 workflow 全 success）**：build `51557038095`（137s）；e2e `51557038059`（verify 112s / contract 394s / ui 62s）；release `51557038148`（package 292s）。contract 全量 harness（含 `TestColdStartP50`）绿 → 反向证实本机 perf 红为机器态，非段 F 回归。`bfd85f9`（VERSION 白名单补丁）随推送同批触发并绿。

---

## 8. 段 G：模型 provider 3 个（含真实推理复验）

### 范围

| 插件 | §16 规格要点 | 迁移难点 |
|---|---|---|
| `opus-mt-server` | opus-mt zh↔en 降级（ctranslate2 int8，冷启动 3s） | 双方向模型；batch>1（禁止逐行推理）；迁完给 hy-mt `fallbacks` 补 `["opusMT"]` |
| `sherpa-onnx` | SenseVoiceSmall STT + Kokoro TTS（53 音色） | 双能力；`params.model` 覆盖必须生效；音色默认值 |
| `moss-tts-onnx` | MOSS-TTS-Nano：18 音色 + 参考音频克隆 | **分块拼接用 padding，禁止 min_len 截断** |

### 完成判据

1. 3 插件 validate PASS + `providesModels` 全字段（含 `coldStartMs` / `quant` / `languages` / `default`）；
2. `backend.kind=process` 声明齐备，走 D 方案 infer 隧道（不新增特化）；
3. **真实推理复验**（CPU 指令全机器）：hy-mt 真实译文、opus-mt 降级链、sherpa STT/TTS、moss-tts 多块拼接输出完整；
4. 降级链闭环：hy-mt `fallbacks` 指向 `opusMT` 后，warmup/降级用例绿；
5. `capability-gateway` **零改动**（硬判据：`git diff --stat -- plugins/capability-gateway` 为空）；
6. 若本机 CPU 指令不全 → 用例以 stub/mock 承载语义，真实推理登记未验项并说明阻塞原因。

### 执行记录（段 G，2026-12-25）

- **三插件落码（manifest + `main.py` + `convert.py`，1.0 语义迁移 + 去绝对路径）**：
  - `opus-mt-server`（`type=python`，`entry=main.py`，`kind=tool`，`load_mode=disabled`，`permissions=[]`，`backend.kind=process`）：`providesModels` 双方向 `opusMT-zh-en` / `opusMT-en-zh`（`capability=translate`、`backend=opus-mt-server`、`path=opusMT/opus-mt-{zh-en,en-zh}-ct2`、`quant=int8`、`languages=["zh","en"]`、`coldStartMs=3000`、`default=false`）+ `conversions` txt→txt 能力边（method `convert`）。**batch>1（禁止逐行推理）**：非空行按 `batchSize`（默认 8，参数可调 1–64）分组，每批一次 `translate_batch`；stub 同样按批计数回传 `batches/batchSize/lines`；空行保留原位不送推理。方向解析 `from/to`（或 `source/target`，缺省按中文字符占比自动判定），非法方向（非 zh↔en）`-32602`；模型目录 `params.model` 覆盖 > acquire 交付路径 > 兄弟方向推导（`sibling`）；真实模式保留 1.0 的 `source.spm/target.spm` + `shared_vocabulary.json` 词表配套校验；真实依赖 `ctranslate2/sentencepiece` 懒加载。
  - `sherpa-onnx`（同上声明）：`providesModels` = `SenseVoiceSmall`（`capability=stt`、`quant=int8`、`coldStartMs=3000`、`default=true`）+ `kokoro`（`capability=tts`、`quant=fp32`、`coldStartMs=5000`、`default=true`、`fallbacks=["MOSS-TTS-Nano-100M-ONNX"]`）；`settingsSchema.speakerId` 默认 `zf_xiaobei` + 53 音色 enum。**`params.model` 覆盖必须生效**（`override` > acquire `acquired`，真实模式下覆盖目录不存在 `-32019`）；`speakerId` 支持整数/音色名归一，越界/未知名回退默认 45（`zf_xiaobei`）；STT 16kHz / TTS 24kHz（stub 落最小 24kHz 单声道 PCM WAV）；真实依赖 `sherpa_onnx/soundfile/numpy` 懒加载。
  - `moss-tts-onnx`（同上声明）：`providesModels` = `MOSS-TTS-Nano-100M-ONNX`（`capability=tts`、`quant=fp32`、`coldStartMs=15000`）+ companion `MOSS-Audio-Tokenizer-Nano-ONNX`（`capability=codecDependency`、`companion=true`、`coldStartMs=8000`）；18 内置音色（默认 `Junhao`）+ `promptAudio` 参考音频克隆（优先于内置音色）；48kHz 立体声。**多块拼接用 padding，禁止 min_len 截断**：块按 token 预算切分（`maxChunkTokens` 可调），每块补零对齐到最长块后再按块序拼接，块间 0.24s 静音；stub 回传 `chunks/chunkFrames/padFrames/pauseFrames` 并落 48kHz 立体声 WAV（块长递增 + 尾部 30000 非静音标记，供 harness 断言未截断）；真实模式保留 1.0 的 prefill/fixed_sampled_frame/decode_step/codec decode_full 与 `encode_reference_audio` 链路（`onnxruntime/sentencepiece/soundfile/numpy` 懒加载）。
- **内核唯一改动（入口声明驱动，非新增特化）**：`ProcessEnsurer.spawn` 原硬编码 `plugins/<backend>/hy_mt_server.py`，新增 provider 无法启动。改为 `plugins/<backend>/manifest.json` 的 `entry/type` 声明驱动（`backendEntry`：`type` 必须 `python`、`entry` 非空/非绝对/不含 `..`、脚本文件在位，否则 `E_MODEL_NOT_READY`）；拆 `ensurer_entry.go` 控 `ensurer_process.go` <500 行（§12.1）。单测 `TestProcessEnsurerEntryFromManifest`（自定义 entry / 缺 manifest / entry 越界三子例）。**`capability-gateway` 零改动**（`git diff --stat -- plugins/capability-gateway` 为空）。
- **降级链闭环**：`plugins/hy-mt-server/manifest.json` 的 `hy_mt-v2.fallbacks` 补 `["opusMT-zh-en","opusMT-en-zh"]`。口径说明：PLAN/§16 写「`fallbacks→opusMT`」，而内核 `registry.resolveDefaultsLocked` 按**精确模型 id** 解析 fallbacks（`s.entries[fid]` 且同 capability；写 `"opusMT"` 无对应条目会被静默跳过、链断裂），1.0 `插件设计规范.md` 同形态即 `["opusMT-zh-en","opusMT-en-zh"]` → 落具体双方向模型 id（未新增字段/语义）。效果：预算内（`OCT_VRAM_GB=24`）translate default=`hy_mt-v2`、能力视图 fallbacks 指向 opusMT 双方向、gateway invoke 走 `hy-mt-server`、warmup 使 `hy_mt-v2` 就绪；探测失败（未设/空）§9.6 MUST 退 fallbacks → default=`opusMT-zh-en`、providers 首位 `opus-mt-server`、warmup 经 manifest entry 拉起 opus-mt 进程并就绪、invoke 走 `opus-mt-server`（hop 0，stub `OPUS:` 译文）。
- **构建与 harness**：`justfile dev-build` 补 3 provider（`manifest.json` + `main.py` + `convert.py`）；新增 `test/harness/batch4_cases_test.go` 8 用例：`TestProvidersManifestStatic`（三 manifest `backend.kind=process` + `providesModels` 全字段 + path 非绝对）、`TestOpusMtBatchAndDirection`（双方向 acquired/sibling + 11 行 batchSize=4 → 3 批 + 空行保留 + 空输入/非法方向负例）、`TestOpusMtOverrideAndRealMode`（`params.model` override + 真实模式权重缺失 `-32019`/state=failed）、`TestSherpaSttAndTts`（STT/TTS 正例 + 24kHz 单声道 WAV 实体 + 默认音色 45 + 音色名归一 11 + 空文本/缺 input 负例）、`TestSherpaParamsModelOverride`（`params.model` 覆盖生效 + 音色越界回退 45 + status 53 音色）、`TestMossTtsPaddingConcat`（3 块 padding 布局 WAV 逐段实体断言：块首幅值/块尾 30000 标记保留/padding 零段/块间静音/总帧 44640 ≠ min_len 截断 30240）、`TestMossTtsCloneAndRealMode`（克隆 + model/codecModel override + status + 真实模式 `-32019`）、`TestTranslateFallbackChain`（降级链两场景闭环）。
- **真实推理复验（判据 3/6）**：本机 CPU 实测 `platform.processor()=Intel64 Family 6 Model 44 Stepping 2, GenuineIntel`，`IsProcessorFeaturePresent`：SSE4_2=True、AVX=False、AVX2=False、AVX512F=False（Westmere 级）→ 不满足 ctranslate2 / sherpa-onnx / onnxruntime 的 AVX/AVX2 要求。按判据 6 用例以 **stub 承载推理语义**（批计数、方向/兄弟目录、`params.model` 覆盖、音色归一、padding 拼接 WAV 实体断言），真实推理挂未验项（`docs/PROBLEMS.md` 登记阻塞原因）；另以 `OCT_ENSURER_STUB=0` 负例验证三插件真实模式权重缺失路径（`-32019` + `state=failed`，不加载权重）。
- **验证（本机 2026-12-25）**：`octctl validate plugins/<id>/manifest.json --release` 与 `build/plugins/<id> --release`：3/3 PASS（0 error 0 warning；含 hy-mt manifest 修改后复验）；`just validate-all` PASS；`just test-perms` PASS；`just kernelpurity` PASS（92 文件 0 违规）；`just ui-check` 7/7 绿（拆分后 `ensurer_process.go` 478 行）；`just gen` 零漂移；`go vet ./...` / `go build ./...` 0 错；`go test ./kernel/internal/resources ./kernel/internal/lifecycle ./kernel/internal/models ./kernel/internal/perms -count=1` 全 PASS；段 G harness 8 用例全 PASS（140.6s 含 TestMain 构建）。
- **CI 修复（2026-12-25，`9a02ea0` e2e contract 失败）**：现象——build/release success、verify/ui success，contract step 8 失败：`TestOpusMtBatchAndDirection` 报错误消息未保留 backend `-32602`（`模型未就绪: opus-mt-server`）、`TestMossTtsPaddingConcat` 报 `chunks:1 chunkFrames:[2400]`。根因——托管 `windows-latest` 为英文 Windows，Python stdio 默认 `cp1252`，后端进程读中文 UTF-8 NDJSON 行抛 `UnicodeDecodeError` 崩溃；本机 `PYTHONUTF8=1`/`PYTHONIOENCODING=utf-8` 掩盖了该问题。修复（两层）：① `kernel/internal/resources/ensurer_process.go` 的 `spawn` 给子进程 `cmd.Env` 追加 `PYTHONUTF8=1` + `PYTHONIOENCODING=utf-8`；② 三 provider `main.py` 新增 `_force_utf8()`（`main()` 首行 `reconfigure(encoding="utf-8", errors="replace")`）兜底。本地 `PYTHONUTF8=0 PYTHONIOENCODING=cp1252` 复现原崩溃并验证修复后 moss 返回 `chunks:3 chunkFrames:[2400,4800,7200] padFrames:7200`；复跑段 G harness 8 用例与门禁全 PASS。**CI 复验（`56ba24f`）三 workflow 全 success**：build `51732264492`、e2e `51732264445`（verify/ui/contract 三 job 全 success，384s）、release `51732264480`。
- **状态**：段 G 完成，停点 5 已裁决通过（见下）。

### 停点 5 裁决（2026-12-30，验收方：通过）

1. **真实推理未验项：认可**。本机仅 SSE4.2、无 AVX/AVX2/AVX512F，按 §8 判据 6 由 stub 承载语义；条件 A（段 H 必落文档）：USER-GUIDE 给出可执行复验步骤（前置：AVX2 CPU、权重就位、解释器装 ctranslate2/sentencepiece/sherpa_onnx/onnxruntime/soundfile/numpy；写明依赖缺口 `ensurer_entry.go` 的 `pythonCmd` 默认 `uv run --no-project python`，真实模式需 `OCTRUN_PYTHON` 指向已装依赖解释器、`OCTRUN_UV` 可换 uv 路径；复验命令 `OCT_ENSURER_STUB=0` + `OCTRUN_PYTHON=...` 每步写期望；**写死：本机与 CI 一律禁止真实加载 Hy-MT2 权重**）。条件 B（段 H 必落结论）：真实模式依赖获取路径二选一写明——短期 (a) 文档给用户自备 venv 创建命令 + `OCTRUN_PYTHON` 指过去；或中期 (b) 接 runtime 依赖 provider 登记为 M6 deferral（写进 PROBLEMS）；两者都禁止在段 H 加联网下载逻辑。
2. **`hy-mt` `fallbacks=["opusMT-zh-en","opusMT-en-zh"]`：认可**。`resolveDefaultsLocked` 按 `s.entries[fid]` 精确 id 匹配，写 `"opusMT"` 会静默断链，落具体 id 是正确修法。
3. **ProcessEnsurer 入口由 manifest `entry/type` 驱动：认可**。校验 `type=python` / `entry` 非空非绝对不含 `..` / 脚本在位；`capability-gateway` 零改动已核。
4. **段 F 追认**：`perms.list/audit/authorize/revoke` 按既有 schema 接线、kernelpurity 跳过 `ImportSpec` 修 KP001 误报、Node SDK `GateClient.exec` 契约修复，均认可；oim 真实 TSF / proxy 真实 Mihomo+注册表 / napi 真实 `.node` 继续留未验项。
5. **TestColdStartP50 本机全量失败：定性机器态**（预热加固来自 M4 `0417ec9`，非段 G 改动），不阻断；段 H 要求：把 10 样本数组与 P50/P90 补进 PROBLEMS 该条（保留证据链）；ACCEPTANCE-M5 判据对照如实标注「机器态敏感，以 CI 绿为准 + 本机采样记录」；不得改预算 100ms、不得减样本数、不得加 SKIP/环境变量开关。

---

## 9. 段 H：docs + SBOM + 问题清单清零 + 收口

### 文件清单

| 文件 | 动作 |
|---|---|
| `docs/USER-GUIDE.md`（新） | 用户手册：安装、首启、插件管理、热键、设置、故障排查 |
| `docs/PLUGIN-DEV.md`（新） | 插件开发指南：manifest、协议、SDK 三端、harness 写法、`octctl init/dev/pack` |
| `docs/MIGRATE-1.0.md`（新） | 1.0 → 2.0 迁移指南（含 `octctl migrate` 边界与不迁移项） |
| `docs/SPEC-OCTX.md` | A 段产出，此处定稿 |
| `docs/SBOM.md`（新） | SBOM 生成方式、产物位置、更新时机 |
| `justfile` | `sbom` recipe |
| `.github/workflows/*.yml` | SBOM job（或并入 build job） |
| `docs/PROBLEMS.md` | 214/215 关闭 + 本轮新增清零 |
| `docs/ACCEPTANCE-M5.md`（新） | M5 验收自检（体例沿用 ACCEPTANCE-M4） |

### 完成判据

1. **27 插件全部过 harness**（全量 `go test ./test/harness -count=1` 绿，含 18 个新插件用例）；
2. **SBOM 生成**：一条 recipe 产出 SBOM 文件（覆盖 Go / Node / Python 三侧依赖），CI 可复现；
3. **问题清单清零**：PROBLEMS 无 open 项（仅保留明确 deferral 与「CPU 指令全机器」未验项）；
4. 三份 docs 成文且示例命令可复制执行；
5. CI 五 job（原四 + 打包/SBOM）全绿；
6. `docs/ACCEPTANCE-M5.md` 成文，§18 M5 行三项逐条对齐。

### 段 H 执行记录（2026-12-30，基线 `2d42cf7`）

- **提交链**：`625013e` feat(M5-H): `just sbom` 离线三侧 SBOM 生成器（`tools/sbomgen`，Go `go list -m -json all` / ui `pnpm list --prod` 生产树 / Python `doc-convert/start.lock` + `plugins/*/*.py` 第三方 import 扫描；`build/sbom/sbom.json` 不入库）+ `release.yml` 独立 `sbom` job（仅 push main + workflow_dispatch，artifact `sbom-<sha>`，不自动发 release，不扩 e2e 触发面）；`79798d5` fix(M5-H): napi 夹具 LLP64 `size_t` ABI 修复（原 `unsigned long* argc` 踩栈崩溃，改为 `#include <stddef.h>` + `size_t`）+ sbomgen provider 真实模式依赖（numpy/onnxruntime 已由 doc-convert 锁覆盖时仍标 `real-mode-dependency`）；`7ff0772` test(M5-H): sbomgen provider 真实模式依赖口径单测（重跑 CI）；`d9786f1` chore(M5-H): sbomgen 口径注释与 docs/SBOM.md 同步（最终代码提交，重跑 CI 绿）；`82fa095` docs(M5-H): 四份文档 + PROBLEMS 清零 + ACCEPTANCE-M5 + 本回填（docs-only，最终 HEAD）。
- **docs 四份（中文，命令逐条自测）**：`docs/USER-GUIDE.md`（未签名安装器 + SmartScreen、首启、插件管理含 `.octx` 导入/`plugin.rollback`/`perms.*` 四方法 RPC 脚本、密钥库 `octctl secret set/list/rm`、模型 provider 与降级链、真实推理复验步骤（条件 A + 依赖缺口 + 禁令）、故障排查含 cp1252/UTF-8）；`docs/PLUGIN-DEV.md`（manifest v2 全字段表、八位权限与 gate 接线、`useSecret`/`{{secret:KEY}}` 仅 command/args、octctl 全子命令、harness 写法、`just dev-build` 前置、§12.1 行数门禁 <500 与 kernelpurity KP001/KP002）；`docs/MIGRATE-1.0.md`（1.0→2.0 映射表、migrate 用法只写 `-o` 不改源目录、28/28 结论 = 27 迁入 + netwatch 延后、人工确认项）；`docs/SBOM.md`（生成方式/覆盖范围/JSON 读取/CI 产物位置/未覆盖项）。
- **SBOM**：`just sbom` 本机 66 组件（go=33、npm=6、pypi=27，其中 pypi `plugin-dependency` 21 + `real-mode-dependency` 6）；名/版本/来源/许可齐全，许可取不到标 `unknown`（Go 间接模块未下载源码时、provider 未锁版本时），不编造；离线可重复跑（无时间戳、排序确定）；CI `release.yml` sbom job 已随段 H 提交运行（run 见下）。
- **全量 harness（先 `just dev-build`）**：`just test-contract` 结果 go test ./test/harness -count=1 -timeout 600s → ok superware/test/harness 324.991s（EXIT=0 全绿）。首轮发现并修复 `TestNapiRsToolLifecycle` 夹具 ABI 崩溃（PROBLEMS 254）；`TestRapidocrOcr` 首轮 60s 超时系段 H 并行执行构建/文档命令导致本机 CPU 饥饿，单跑 2.54s PASS，第二轮串行全量见 ACCEPTANCE-M5 §4/§7。门禁：`just gen` 零漂移、`just ui-check` 7/7、`just kernelpurity` 0 违规、`just test-perms` PASS、`just validate-all` PASS、`just build` PASS（CI build job 含 race）。`TestColdStartP50` 本机单跑 2026-12-30：10 样本 `[57.8766 57.9053 58.0826 60.9803 65.1304 65.7028 66.2258 71.9621 82.3955 84.7733]ms`、P50=65.7028ms / P90=82.3955ms PASS；段 F 失败样本区间 296–337ms 与本次数组均已回填 PROBLEMS 247（未改预算/样本数/无 SKIP）。
- **人工 GUI 冒烟（一次性，自动化 CDP + OS 窗口样式枚举）**：宿主起得来 PASS；`plugin.list` 27 个（app 14 / tool 11 / overlay 2）、侧栏 14 app（设计口径）、E 面板 27 行 PASS；12 个设置面板逐一点开非空 PASS；`translate_overlay` 透明置顶窗 PASS（fullscreen 1920×1080、`WS_EX_TOPMOST`+`WS_EX_LAYERED`、target「翻译选区」、phase active→idle）；选区协议链 begin→select→result→state→reset PASS，真实鼠标拖拽因 overlay 固定鼠标穿透（PROBLEMS 234）留人工未验；`colorpicker pick.start/stop` 钩子启停 PASS，跨屏人工取色采样留未验；`screenlock lock {dryRun:true}` PASS，真实锁屏避免锁会话留人工未验。结果落 ACCEPTANCE-M5 §7 与 PROBLEMS 255。
- **PROBLEMS 清零**：§2 存量条目分类完毕——缺陷全部「已关闭」（含段 H 夹具修复 254、历史 flaky 150/158、guard 285）；open 仅 deferral（227/228/229/230/234/235/256/257/258/167/168）与未验项（209/242/243/244/251/255）两类；未验项五要素（项/原因/影响面/可执行复验步骤/复验前置条件）齐全；新增 §6「M5 收口 open 状态总表」。条件 B 结论：短期 (a) 用户自备 venv + `OCTRUN_PYTHON` 已落 USER-GUIDE/SBOM；中期 (b) runtime 依赖 provider 登记 M6 deferral（PROBLEMS 258）；段 H 未加联网下载逻辑。
- **CI 实测（段 H 提交 `d9786f1`）**：三 workflow 全绿——build run `52667690936` success（build 1m46s）；e2e run `52667690930` success（verify 1m51s / contract 5m58s / ui 54s）；release run `52667690967` success（sbom 54s / package 6m10s）。SBOM artifact `sbom-<sha>` 存在（`sbom` job success；最终 run `52667690967` 实测：`sbom-d9786f1bc63b5a0183380c3ebceb5431d6dfe2c9` size=2525B digest=`sha256:ba01f07e2f1fe79d3eb5f74fddb16abc477b632483c1485492eb3143cacc1ddb`；`superware-installer` size=321650448B digest=`sha256:8dd69cd81779ec06daef8207cd02cb991459d2ea52f804ef5069c19fe8686d9c`；最终 HEAD docs-only（`82fa095` / `1dbaa2a` / 本次停点 6 收口回填）不触发 CI，判据以最终代码提交 `d9786f1` run 为准；详见 ACCEPTANCE-M5 §5）。过程：`79798d5` 的 e2e run `52663790065` contract step runner 侧挂起 >10min 被后续推送并发取消；`7ff0772` 的 e2e run `52665872602` 唯一失败 `TestColdStartP50`（runner 抖动：10 样本 `[34.8909 37.9983 38.0873 39.4858 48.498 137.9891 145.5057 159.0409 219.1734 538.0968]ms`、P50=137.9891ms / P90=219.1734ms，已补 PROBLEMS 247），不改预算/样本/SKIP，按重跑 CI 绿为准。
- **状态**：M5 收口完成（停点 6 通过，2026-12-30，基线 `1dbaa2a`）。

### 停点 6 裁决（2026-12-30，验收方：通过）

- **结论**：停点 6 通过，M5 验收通过。签字基线 `1dbaa2a`（2026-12-30）；R1–R11 与 S1/S2 返修落点逐条复核无误（`1dbaa2a` docs-only 无代码/测试/工作流改动，按设计不重跑 CI）。
- **交付基线**：最终代码提交 `d9786f1`（build `52667690936` / e2e `52667690930` / release `52667690967` 三 workflow 全绿，artifact digest 见 ACCEPTANCE-M5 §5）；最终 HEAD `1dbaa2a`（docs-only）。
- **未验项 / deferral**：未验项 251 / 242 / 243 / 244 / 255（+U-1）；deferral 256 / 257 / 258 / 235 / 234 / 227 / 228 / 229 / 230 / 167 / 168。
- **硬判据**：`capability-gateway` 零改动（`git diff --stat 0fa87e1..1dbaa2a -- plugins/capability-gateway` 为空）。
- **收口**：停点 6 签字回填完成（本提交 docs-only，`docs(M5): 停点 6 验收签字回填与 M5 收口`）；M5 收口；后续停住等 M6 立项，不自行开始 M6。

---

## 10. 验收命令总表（每段完成后 + 最终）

| 命令 | 覆盖 | 频率 |
|---|---|---|
| `just build` | vet + compile + `go test -race` 全包（2026-12-23 起排除 `./test/harness`，harness 由 e2e contract 非 race 全量承担） | 每段 |
| `just validate-all` | 三正例路径（禁用无路径 `octctl validate --release`，那是 0 文件假绿） | 每段 |
| `just sdk-check` | SDK 三端对齐 | 段 A/B/C/D–G 涉及 SDK 时 |
| `just ui-check` | 行数/色值/CSP/token/生成一致性 | 每段 |
| `just gen` + `git diff \| sha256sum` 前后比对 | 生成物零漂移 | 每段 |
| `just kernelpurity` | 内核硬编码/绝对路径禁令（段 0 落地） | 每段 |
| `octctl validate plugins/<id>/manifest.json --release` | 单插件发布规则 | 每插件 |
| `just dist` | electron-builder 产物 | 段 B、H |
| `just sbom` | SBOM 产物 | 段 H |

**环境例外条款**（沿用 M4，本机红一律以 CI 为准、不停手）：`TestColdStartP50`、`oversize-py` 饥饿、`TestDocConvertFlow` 冷缓存；仅「编译错误」或「不在清单内的逻辑/契约/数据断言失败」才停手上报。

---

## 11. 段间裁决停点

| 停点 | 时机 | 需要拍板的事 |
|---|---|---|
| 停点 1 | 段 0 完成 | 214 走「删声明」还是「warn 降级」；kernelpurity 检查清单范围 |
| 停点 2 | 段 A 完成 | octx 格式定稿（裁决 2/3/4）是否与实现一致 |
| 停点 3 | 段 B 完成 | 安装器形态与签名 deferral 是否认可 |
| 停点 4 | 段 D 完成 | 插件迁移用例密度（≥2 是否够）与 e2e 冒烟口径 |
| 停点 5 | 段 G 完成 | 真实推理复验结论（本机能否覆盖，哪些挂全机器） |
| 停点 6 | 段 H 收口 | M5 验收签字（2026-12-30 通过，签字基线 1dbaa2a） |

---

## 12. CI 收敛回填（2026-12-23）

- **commit**：`90243ba ci: 收敛触发面与去重（不降判据）`；文档回填 `41bf22b`。
- **改动**：① `release.yml` 去 `pull_request`、push main 加 paths 白名单、保留 `workflow_dispatch`；② `build.yml`/`e2e.yml` 触发加 paths 白名单（docs-only 不触发，gen 零漂移由 review 兜底）；③ `justfile test` 的 race 排除 `./test/harness`（显式包集合 `./examples/... ./kernel/... ./plugins/... ./sdk/... ./tools/...`），`build.yml` 加守卫步骤断言除 `superware/test/harness` 外无包逃逸 race；④ verify job 预构建 `build/bin/octctl.exe`（负例循环/告警 fixtures 不再 `go run`）+ 新增 `build/plugins/*` 全量发布校验（21 插件 0 error 0 warning）。
- **同 commit 5 job 时长对比**（墙钟）：
  - build：200s → **148s**（race step 178s → 105s）
  - verify：92s → **107s**（新增 octctl 构建 9s + 全量插件校验 1s；负例循环 3s → 1s；相对 `0261d19` 的 115s 为 107s）
  - contract：230s → **292s**（contract 步骤未改；harness 129s → 180s、dev-build 32s → 39s，runner 波动；**未再挂起**）
  - ui：60s → **57s**
  - release：311s → **368s**（installer 214s → 249s 波动；PR 不再触发）
- **run 链接**：build [51290431503](https://github.com/yuxuan1123/SuperWare/actions/runs/51290431503) success / e2e [51290431485](https://github.com/yuxuan1123/SuperWare/actions/runs/51290431485) success（verify/contract/ui 全 success）/ release [51290431508](https://github.com/yuxuan1123/SuperWare/actions/runs/51290431508) success。
- **触发面验证**：`41bf22b`（docs-only）实测 0 run 触发（基线 `78e9813` docs-only 触发 5 job ≈14.9 runner-min）。
- **e2e #41 挂起定性**：`0261d19` contract job 挂起 >8h（日志 BlobNotFound、普通 cancel 无效、force-cancel 生效）→ 同 harness 在 `90243ba` contract 292s success + 本机 279.856s PASS → runner 侧瞬时挂起，非段 E 回归（PROBLEMS 已登记）。
- **P1 评估**：mingw64 探测已在托管 runner 命中 `C://msys64//mingw64//bin`（step 1s，无 choco）；pnpm store 缓存 / contract 拆并行 / dev-build 产物缓存未做（收益小或陈旧产物风险）。
