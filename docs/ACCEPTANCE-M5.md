# ACCEPTANCE-M5.md — M5 验收自检（分发链 + 工具链 + 全量迁移 + 工程收尾）

> 实现方自检报告；最终验收结论由验收方裁决（停点 6）。
> 成文日期：2026-12-30。基线：M4 验收签字 `0fa87e1` / 回填 `832ce4d`；
> M5 启动点 `7767ab7`；段 H 起点 `2d42cf7`。

## 1. 范围与基线

- **里程碑**：M5「分发与全量迁移」（设计 §18 M5 行：octx 打包/安装/回滚、
  electron-builder 流水线、octctl（init/validate/dev/pack/graph/migrate）、剩余 19 个插件、
  docs；完成判据 = 27 个插件全部过 harness、SBOM 生成、问题清单清零）。
- **分支 / 基线**：`main`；段 H 起点 `2d42cf7`（段 G 文档回填）；段 H 提交链见 §2。
- **日期**：2026-12-30（Asia/Shanghai）。
- **范围外（明确不做）**：`netwatch`（不纳入 M5，deferral）；代码签名（deferral）；
  真实模式依赖联网下载（不新增）；`plugins/capability-gateway` 零改动（硬判据）。
- **判据口径**：本机 CPU 为 Westmere（仅 SSE4.2，无 AVX/AVX2/AVX512F）——**本机与 CI
  一律禁止真实加载 Hy-MT2 权重**；三 provider 真实推理挂未验项（停点 5 裁决 1 认可）；
  本机环境性敏感用例 `TestColdStartP50` 以 CI 绿为准 + 本机采样记录（见 §4）。

## 2. 交付物清单（段 A–G 提交链 + 段 H + 产物）

| 段 | 提交（hash + message 摘要） | 主要内容 |
| --- | --- | --- |
| 启动 | `7767ab7` M5 启动：M4 收口状态回写 + HANDOFF-M5/PLAN-M5；`f2b1ac2` HANDOFF 数字回源 | 计划与交接文档 |
| 0 | `da82493` M5 段 0 清账：自环 warn 降级 + ensure/infer 预算分账 + kernelpurity 落地 + oct-frame 单源；`9c0ab89`/`8df7304` 回填 | 清账四条 + kernelpurity |
| A | `41e966b` M5 段 A：octx 分发链（打包/双 hash 安装/版本回滚）+ octctl pack + SPEC-OCTX；`8e187f0` 停点 2 收口；`a9f6519` CI 三红根因修复；`ea07cb6` CI annotation | .octx 格式/安装/回滚/zip bomb 防护/pack |
| B | `8c2e396` feat(M5-B): electron-builder 宿主打包流水线（nsis+portable / release.yml package job / SPEC §11）；`e60ca17` CI 回填 | NSIS + portable + release workflow |
| C | `bca8188` feat(M5-C): octctl init/dev/migrate 六子命令齐备（main.go 拆分 + 自举 harness + 1.0→2.0 结构迁移）；`5ca1f46` 回填 | octctl 6 子命令 + migrate |
| D | `d10b6a2` 关闭 PROBLEMS 217（soffice 优先 soffice.com + 120s 超时）；`3afca05` feat(M5-D): batch 1 六件套（tree/hashcheck/hardware/browser/screenlock/mdeditor）+ 权限面审计 + Node SDK 错误透传；`78e9813` 回填 | 6 插件 + 权限诚实审计 |
| E | `0261d19` feat(M5-E): §13.3 密钥库（DPAPI + octctl secret + gate 代签/代填）+ batch 2 五件套（home/colorpicker/colorpicker_overlay/translate_overlay/seat-query）；`90243ba` CI 收敛；`41bf22b` 段 E 裁决回写；`02d3554` CI 回填 | 5 插件 + secrets |
| F | `bfd85f9` ci: 三 workflow paths 白名单补 `VERSION`；`c600173` feat(M5-F): batch 3（napi_rs_tool/proxy/sync/oim）+ 权限面板四方法路由 + harness 8 用例；`e23e583` CI 回填 | 4 插件 + perms 四方法 |
| G | `9a02ea0` feat(M5-G): 模型 provider 3 个（opus-mt/sherpa/moss-tts）+ 降级链闭环；`56ba24f` fix: 强制进程型 backend UTF-8 stdio；`2d42cf7` docs：CI 回填 | 3 provider + 降级链 |
| H | `625013e` feat(M5-H): just sbom 离线三侧 SBOM 生成器 + release.yml sbom job；`79798d5` fix(M5-H): napi 夹具 size_t ABI + sbomgen provider 真实模式依赖标注；`7ff0772` test(M5-H): sbomgen provider 真实模式依赖口径单测；`d9786f1` chore(M5-H): sbomgen 口径注释与 docs/SBOM.md 同步（最终代码提交）；`82fa095` docs(M5-H): 四份文档 + PROBLEMS 清零 + ACCEPTANCE-M5 + PLAN-M5 回填；`1dbaa2a` docs(M5-H): 停点 6 返修 R1–R11（最终 HEAD）；注：`82fa095`/`1dbaa2a` 均为 docs-only，不触发 CI | SBOM + docs 4 份 + PROBLEMS 清零 + GUI 冒烟 + 收口 |

**主要产物**：

- 分发链：`.octx` 打包/校验/导入/回滚（`just pack` / `just pack-all` / `octctl pack`），
  SPEC 定稿 `docs/SPEC-OCTX.md`。
- 宿主打包：`just dist` → `build/dist/host/SuperWare-Setup-2.0.0.exe`、
  `SuperWare-Portable-2.0.0.exe`（未签名，SmartScreen 口径见 USER-GUIDE §1.2）；
  CI release job artifact `superware-installer` / `superware-portable`（约 296MB）。
- 工具链：`octctl` `init/validate/dev/pack/pack-all/graph/migrate/secret set|list|rm`。
- 插件：`plugins/` 下 27 个首方插件（14 app + 11 tool + 2 overlay），另白名单示例
  `plugins/oct.hello-go/` 不入库。
- 文档：`docs/USER-GUIDE.md`、`docs/PLUGIN-DEV.md`、`docs/MIGRATE-1.0.md`、
  `docs/SBOM.md`、本文件；`docs/PROBLEMS.md` 收口；`docs/PLAN-M5.md` 段 H 执行记录。
- SBOM：`just sbom` → `build/sbom/sbom.json`（66 组件：go 33 / npm 6 / pypi 27；
  `/build/` 已忽略不入库）；CI artifact `sbom-<sha>`。
- 门禁：`just build`、`just validate-all`、`just sdk-check`、`just ui-check`（7/7）、
  `just kernelpurity`（0 违规）、`just test-perms`、`just gen` 零漂移、`just test-contract`。

## 3. 27 插件矩阵

> 「harness 用例数」= `test/harness/*_test.go` 中函数体提及该插件 id 的 `Test*` 函数数
> （含跨插件共享用例）；每个插件同时满足 ≥2 个专属/边界用例。全部 27 个
> `octctl validate plugins/<id>/manifest.json --release` 与 `build/plugins/<id> --release`
> PASS（0 error 0 warning）。`oct.hello-go` 为 untracked 示例，不计入 27。

| 插件 id | 类型(kind) | 语言(type) | 权限 | harness 用例数 | 状态 | 未验项 |
| --- | --- | --- | --- | --- | --- | --- |
| `browser` | app | node | （无） | 2 | PASS（validate --release + harness） | — |
| `capability-gateway` | tool | go | local_model | 4 | PASS（validate --release + harness） | — |
| `colorpicker` | app | go | （无） | 2 | PASS（validate --release + harness） | 真实跨屏手动取色回传未验（钩子启停已验） |
| `colorpicker_overlay` | overlay | node | （无） | 2 | PASS（validate --release + harness） | 真实人工交互未验（overlay 鼠标穿透 deferral） |
| `conversion` | app | go | （无） | 2 | PASS（validate --release + harness） | — |
| `data-convert` | tool | go | file_read,file_write | 5 | PASS（validate --release + harness） | — |
| `doc-convert` | tool | python | file_read,file_write,execute_command | 3 | PASS（validate --release + harness） | — |
| `hardware` | app | go | execute_command | 2 | PASS（validate --release + harness） | — |
| `hashcheck` | app | go | file_read,file_write | 2 | PASS（validate --release + harness） | — |
| `home` | app | go | network,execute_command,spawn_process | 2 | PASS（validate --release + harness） | — |
| `hy-mt-server` | tool | python | local_model | 2 | PASS（validate --release + harness） | 真实推理未实现 + Hy-MT2 权重禁加载（真实译文未验） |
| `image-convert` | tool | go | file_read,file_write,execute_command | 3 | PASS（validate --release + harness） | — |
| `mdeditor` | app | go | file_read,file_write | 2 | PASS（validate --release + harness） | — |
| `media-convert` | tool | go | file_read,file_write,execute_command,network | 6 | PASS（validate --release + harness） | — |
| `moss-tts-onnx` | tool | python | （无） | 3 | PASS（validate --release + harness） | 真实推理（AVX2/权重/依赖）未验 |
| `napi_rs_tool` | tool | node | file_read,execute_command | 2 | PASS（validate --release + harness） | 真实业务 .node 未验 |
| `oim` | app | go | （无） | 2 | PASS（validate --release + harness） | 真实 TSF DLL⇄oimd(librime) 未验 |
| `opus-mt-server` | tool | python | （无） | 4 | PASS（validate --release + harness） | 真实推理（AVX2/权重/依赖）未验 |
| `proxy` | app | go | network,execute_command,file_write | 2 | PASS（validate --release + harness） | 真实 Mihomo 控制器/系统代理注册表未验 |
| `rapidocr-onnx` | tool | go | file_read,file_write,local_model | 4 | PASS（validate --release + harness） | — |
| `screenlock` | app | node | spawn_process | 2 | PASS（validate --release + harness） | 真实锁屏窗未验（仅 dry-run 已验） |
| `seat-query` | app | go | execute_command | 3 | PASS（validate --release + harness） | — |
| `sherpa-onnx` | tool | python | （无） | 3 | PASS（validate --release + harness） | 真实推理（AVX2/权重/依赖）未验 |
| `sync` | app | go | （无） | 2 | PASS（validate --release + harness） | — |
| `translate` | app | go | screen,mic,file_read,file_write,local_model | 14 | PASS（validate --release + harness） | — |
| `translate_overlay` | overlay | node | （无） | 2 | PASS（validate --release + harness） | 真实鼠标拖拽选区未验（overlay 鼠标穿透 deferral） |
| `tree` | app | go | file_read | 2 | PASS（validate --release + harness） | — |

合计：27 个（app 14 / tool 11 / overlay 2）；全部发布期校验 PASS。

## 4. PLAN-M5 §8（段 G）判据逐条对照

| # | §8 判据 | 结论 | 证据（用例名 / 命令 / CI run） |
| --- | --- | --- | --- |
| 1 | 3 插件 validate PASS + `providesModels` 全字段（`coldStartMs`/`quant`/`languages`/`default`） | 满足 | `octctl validate plugins/{opus-mt-server,sherpa-onnx,moss-tts-onnx}/manifest.json --release` 3/3 PASS；`TestProvidersManifestStatic` 锁 `backend.kind=process` + 全字段 + path 非绝对；CI verify 的「Validate all built plugins (release rules)」步骤通过（run 52667690936 / run 52667690930 verify job） |
| 2 | `backend.kind=process` 声明齐备，走 D 方案 infer 隧道（不新增特化） | 满足 | 三 manifest `backend.kind=process`；`registry.call name=backend.method` → `ensurer.BackendCall` 既有隧道（`TestOpusMtBatchAndDirection` / `TestSherpaSttAndTts` / `TestMossTtsPaddingConcat` 经 `registry.call` 走真实进程）；`TestProcessEnsurerEntryFromManifest` 锁入口声明驱动 |
| 3 | **真实推理复验**（CPU 指令全机器）：hy-mt 真实译文、opus-mt 降级链、sherpa STT/TTS、moss-tts 多块 | 本机未验（判据 6 降级口径；停点 5 裁决 1 认可） | 本机 CPU 无 AVX/AVX2/AVX512F（Westmere），不能加载 ctranslate2/sherpa/onnxruntime；stub/semantic 用例：`TestOpusMtBatchAndDirection`、`TestOpusMtOverrideAndRealMode`、`TestSherpaSttAndTts`、`TestSherpaParamsModelOverride`、`TestMossTtsPaddingConcat`、`TestMossTtsCloneAndRealMode`、`TestTranslateFallbackChain`（CI e2e contract run 52667690930 contract job（5m58s success） 全绿）；真实推理未验项 + 可执行复验步骤见 PROBLEMS 251 与 USER-GUIDE §4.1；**本机与 CI 禁止真实加载 Hy-MT2 权重** |
| 4 | 降级链闭环：hy-mt `fallbacks` 指向 opusMT 后，warmup/降级用例绿 | 满足 | `plugins/hy-mt-server/manifest.json` `fallbacks=["opusMT-zh-en","opusMT-en-zh"]`（停点 5 裁决 2 认可）；`TestTranslateFallbackChain` 两场景（VRAM 足够走 hy-mt；探测失败退 opusMT-zh-en + warmup 拉起 opus-mt 进程）PASS |
| 5 | `capability-gateway` **零改动**（硬判据） | 满足 | `git diff --stat 0fa87e1..82fa095 -- plugins/capability-gateway` 为空（见 §7 自检记录）；CI verify/contract 绿 |
| 6 | 若本机 CPU 指令不全 → 用例以 stub/mock 承载语义，真实推理登记未验项并说明阻塞原因 | 满足 | 同上 stub 用例；PROBLEMS 第 251 条（未验项：项/原因（硬件+环境）/影响面/可执行复验步骤/复验前置条件）；USER-GUIDE §4.1（条件 A：前置 + 依赖缺口 + OCT_ENSURER_STUB=0 + OCTRUN_PYTHON + 每步期望 + 禁令）；SBOM.md 真实模式依赖标注 |

**停点 5 裁决回填（2026-12-30，通过）**：

1. 真实推理未验项认可：本机仅 SSE4.2、无 AVX/AVX2/AVX512F，按 §8 判据 6 由 stub 承载
   语义；条件 A（可执行复验步骤，含 OCTRUN_PYTHON/OCTRUN_UV 依赖缺口与「本机与 CI 一律
   禁止真实加载 Hy-MT2 权重」）落 USER-GUIDE §4.1；条件 B（真实模式依赖获取路径二选一）
   落 USER-GUIDE §4.1、SBOM.md、PROBLEMS 及下方结论：
   **采用 (a) 短期方案——用户自备 venv + `OCTRUN_PYTHON` 指向解释器；中期 (b) 接入
   runtime 依赖 provider 登记为 M6 deferral（PROBLEMS 第 258 条）；段 H 未加联网下载逻辑。**
2. `hy-mt` `fallbacks=["opusMT-zh-en","opusMT-en-zh"]` 认可（精确 id 匹配，写前缀会静默断链）。
3. `ProcessEnsurer` 入口由 manifest `entry/type` 驱动认可（校验 type=python / entry 非空/非绝对/不含 `..`/脚本在位）。
4. 段 F 追认：`perms.list/audit/authorize/revoke` 按既有 schema 接线、kernelpurity 跳过
   `ImportSpec` 修 KP001 误报、Node SDK `GateClient.exec` 契约修复，均认可；oim/proxy/napi
   真实环境留未验项。
5. `TestColdStartP50` 本机失败定性机器态：已补 10 样本数组与 P50/P90 到 PROBLEMS 第 247 条；
   ACCEPTANCE-M5 判据标注「机器态敏感，以 CI 绿为准 + 本机采样记录」；未改预算 100ms、
   未减样本数、未加 SKIP/环境变量开关。

**PLAN-M5 §9 段 H 判据对照**：

| # | §9 判据 | 结论 | 证据 |
| --- | --- | --- | --- |
| 1 | 27 插件全部过 harness（全量 `go test ./test/harness -count=1` 绿，含 18 个新插件用例） | 满足 | 本机 `just dev-build` + `just test-contract`：go test ./test/harness -count=1 -timeout 600s → ok superware/test/harness 324.991s（EXIT=0，全量用例含 TestColdStartP50 / TestNapiRsToolLifecycle / TestRapidocrOcr 全绿）；CI e2e contract job run 52667690930 contract job（5m58s success） 全绿（含全量 harness）；段 H 修复 napi 夹具 LLP64 `size_t` ABI 崩溃（PROBLEMS 第 254 条）后复跑绿 |
| 2 | SBOM 生成：一条 recipe 产出 SBOM，覆盖 Go/Node/Python，CI 可复现 | 满足 | `just sbom` → `build/sbom/sbom.json` 66 组件（go=33, npm=6, pypi=27，其中 real-mode-dependency 6）；CI release sbom job run 52667690967（sbom 54s success）；artifact `sbom-<sha>`（§5） |
| 3 | 问题清单清零：PROBLEMS 无 open 缺陷（仅明确 deferral 与未验项） | 满足 | PROBLEMS §6 收口总表（仅 deferral/未验项；未验项五要素齐全）；`grep` 口径见 §7 |
| 4 | 三份 docs 成文且示例命令可复制执行（本段落四份 + 定稿 SPEC-OCTX） | 满足 | `docs/USER-GUIDE.md`、`docs/PLUGIN-DEV.md`、`docs/MIGRATE-1.0.md`、`docs/SBOM.md`；命令自测记录见 §7；`docs/SPEC-OCTX.md` 已在段 A 定稿 |
| 5 | CI 五 job（原四 + 打包/SBOM）全绿 | 满足 | build / e2e verify / contract / ui / release package / sbom 全 success：build run 52667690936（build 1m46s）/ e2e run 52667690930（verify 1m51s / contract 5m58s / ui 54s）/ release run 52667690967（sbom 54s / package 6m10s） |
| 6 | `docs/ACCEPTANCE-M5.md` 成文，§18 M5 行三项逐条对齐 | 满足 | 本文件八章；§18 M5 三项 = ① 27 插件全部过 harness（§3 + §4）；② SBOM 生成（§4/§5）；③ 问题清单清零（PROBLEMS §6） |

**§18 M5 行三项对齐**：① 27 个插件全部过 harness → §3 矩阵 + §4（本机+CI contract）；
② SBOM 生成 → §4 表 + §5 artifact；③ 问题清单清零 → PROBLEMS §6 总表（仅 deferral/未验项）。

## 5. CI 记录（五 job run id、结果、时长、artifact sha256）

**最终代码提交**：`d9786f1`（`chore(M5-H): sbomgen 口径注释与 docs/SBOM.md 同步（重跑 CI）`；
段 H 代码链 `625013e` → `79798d5` → `7ff0772` → `d9786f1`，后接本 docs 回填提交）。

| workflow | run id | 结果 | job / 时长 | 链接 |
| --- | --- | --- | --- | --- |
| build | `52667690936` | success | build 1m46s（106s） | https://github.com/yuxuan1123/SuperWare/actions/runs/52667690936 |
| e2e | `52667690930` | success | verify 1m51s（111s）/ contract 5m58s（358s）/ ui 54s | https://github.com/yuxuan1123/SuperWare/actions/runs/52667690930 |
| release | `52667690967` | success | sbom 54s / package 6m10s（370s） | https://github.com/yuxuan1123/SuperWare/actions/runs/52667690967 |

- **contract 全绿**：e2e run `52667690930` contract job 含全量 harness（27 首方 + oct.hello-go，
  先 `just dev-build`）及三端 SDK 单测，全 success。
- **SBOM artifact（最终 run `52667690967` 实测，验收方 2026-12-30 经 GitHub API 取得）**：
  - `sbom-d9786f1bc63b5a0183380c3ebceb5431d6dfe2c9`：`size_in_bytes=2525`（2525B），
    `digest=sha256:ba01f07e2f1fe79d3eb5f74fddb16abc477b632483c1485492eb3143cacc1ddb`
    （命令 `actions/upload-artifact@v4 name=sbom-${{ github.sha }}`、`if-no-files-found: error`）。
  - `superware-installer`：`size_in_bytes=321650448`（321650448B），
    `digest=sha256:8dd69cd81779ec06daef8207cd02cb991459d2ea52f804ef5069c19fe8686d9c`。
  - 说明：最终 HEAD `82fa095` 为 docs-only，不在三 workflow 的 paths 白名单内 → 按设计不触发
    CI；CI 判据以最终代码提交 `d9786f1` 的 run 为准。
  - **本机 `just sbom` 产物**：`build/sbom/sbom.json`，20151 字节，66 组件（go=33、
    npm=6、pypi=27；`real-mode-dependency` 6 项），
    SHA256=`a6aaab010b1df7ad933f3d2be89fe08c3d9b997bced10c99ca5dfd97a913e9da`。
- **过程记录（flake / 挂起，均未改判据）**：
  - `79798d5`：build `52663790033` success（2m37s）、release `52663789924` success
    （package 6m53s / sbom 46s）；e2e `52663790065` 的 contract step 自 02:34:34Z 起
    >14min 无进展（runner 侧挂起，同 PROBLEMS 216/239 类），随后续推送按
    `concurrency.cancel-in-progress` 自动 cancelled。
  - `7ff0772`：build `52665872674` success（2m08s）、release `52665872446` success
    （sbom 52s / package 5m20s）；e2e `52665872602` contract `failure`——check-run
    annotations 显示**唯一失败用例为 `TestColdStartP50`**（其余全绿，suite 256.059s）：
    采样×10 = `[34.8909 37.9983 38.0873 39.4858 48.498 137.9891 145.5057 159.0409 219.1734 538.0968]ms`，
    P50=137.9891ms / P90=219.1734ms > 100ms 预算 → 托管 runner 瞬时抖动，非逻辑回归
    （同 commit build/release success）；按纪律不改预算 100ms/不减样本/不加 SKIP，推送
    `d9786f1` 重跑 → 上述 build/e2e/release 全绿。该失败样本数组已补进 PROBLEMS 247。
  - 本机 `just test-contract`：`ok superware/test/harness 324.991s`（EXIT=0；全量用例含
    `TestColdStartP50` / `TestNapiRsToolLifecycle` / `TestRapidocrOcr` 全绿）。

## 6. 未验项与 deferral 清单

> 真源：`docs/PROBLEMS.md` 第 235/242/243/244/251/255/256/257/258 条及 §6 收口总表。
> 未验项每条五要素（项 / 原因含硬件或外部条件 / 影响面 / 可执行复验步骤（命令+期望）/
> 复验前置条件）均在 PROBLEMS 对应条目逐项写齐；此处为索引。

### 6.1 未验项（硬件 / 外部环境限制）

| 项 | 原因（硬件/外部条件） | 复验步骤位置 |
| --- | --- | --- |
| 三 provider 真实推理（opus-mt/sherpa-onnx/moss-tts）+ hy-mt 真实推理/Hy-MT2 权重 | 本机 CPU Westmere 仅 SSE4.2 无 AVX/AVX2；权重不在 models-root；依赖未装；hy-mt 真实推理未实现；**本机与 CI 禁止真实加载 Hy-MT2 权重** | PROBLEMS 251；USER-GUIDE §4.1（可直接复制命令 + 每步期望） |
| oim 真实 TSF DLL ⇄ oimd(librime) | 无真实 TSF 输入法 DLL 与 librime/oimd 环境（mock broker 承载语义已验） | PROBLEMS 242 |
| proxy 真实 Mihomo 控制器 / 系统代理注册表 / 按需下载 | 无真实 Mihomo 代理环境；安全策略拦截 reg.exe（fakereg/mihomo 替身已验） | PROBLEMS 243 |
| napi_rs_tool 真实业务 `.node` | 无 napi-rs 工具链与真实业务 .node（最小 N-API addon 已验，段 H 修夹具 ABI） | PROBLEMS 244 |
| Electron GUI 人工视觉/真鼠标冒烟（含 U-1 z 序复核、真实 overlay 拖拽选区、跨屏取色采样、真实锁屏） | 自动化无法替代真鼠标/视觉；真锁屏会阻断当前测试会话（自动化项已验，见 §7） | PROBLEMS 255 / U-1 |
| 真实模式依赖获取中期方案 runtime 依赖 provider | M6 立项（短期 (a) 用户自备 venv + OCTRUN_PYTHON 已落文档） | PROBLEMS 258；USER-GUIDE §4.1；SBOM.md |

### 6.2 deferral（非阻塞，后续里程碑）

| 项 | 说明 |
| --- | --- |
| 安装包代码签名 | 无证书；SmartScreen 处理见 USER-GUIDE §1.2（PROBLEMS 256） |
| `netwatch` 不纳入 M5 | 28/28 结论 = 27 迁入 + 1 延后（PROBLEMS 257；MIGRATE-1.0 §3） |
| 非 Windows secrets plain 降级 + 宿主无凭据设置面板入口 | 生产仅 Windows DPAPI；管理面 `octctl secret`（PROBLEMS 235） |
| overlay 无内核事件转发 + 选区阶段鼠标穿透未关闭 | sel.js 轮询 state；穿透关闭随宿主能力 M6（PROBLEMS 234） |
| `octctl init` SDK 定位（仓库内或 `OCT_SDK_DIR`） | 保留 deferral；go:embed 列 M6（PROBLEMS 227） |
| `octctl dev --watch` 退出窗口观察项 | M5 未复现，出现即消抖修（PROBLEMS 228） |
| `mdeditor` 大文件控制面分页（数据面流） | 随宿主数据面流消费端 M6（PROBLEMS 229） |
| 权限审计 legacy 白名单三项 | M4 已验收插件不改声明，随接线回收（PROBLEMS 230） |
| ready 首帧 models 字段 Go 侧未消费 / env 白名单装配快照 | 随真实推理阶段与 settingsSchema 实时口径 M6（PROBLEMS 167/168） |

## 7. 人工冒烟结果（段 H 一次性执行，2026-12-30）

**执行方式**：本机 Windows 桌面，dev 宿主 `ui/out/main/index.js`（electron 45）+ staged
`OCT_ROOT=build/tmp-host-root`（27 个首方 dev-build 插件 + `resources/`）+ 真实
`build/kernel/octd.exe`；通过 Electron remote debugging CDP 驱动主窗与插件 RPC，并做
OS 层窗口样式枚举。自动截图本地 `build/h-logs/host-main.png`（不入库）。

| 清单项 | 结果 | 证据/现象 |
| --- | --- | --- |
| 宿主起得来 | **PASS** | Electron 主窗 target 标题「SuperWare 宿主」，kernel WS 握手成功；`plugin.list` 返回 27 个（app 14 / tool 11 / overlay 2） |
| 侧栏 27 插件可见 | **PASS（设计口径）** | 侧栏列出 14 个 `kind=app`（设计仅 app 进侧栏）；设置 E「插件列表」实测 27 行（27 个插件全部可见）；27 与内核 `plugin.list` 一致 |
| 面板可开启 | **PASS** | 点击设置打开 12 个面板（依赖源 / 全局策略 / 单插件策略 / 排序·默认页 / 插件列表 / 插件内部设置 / 插件依赖 / 已安装库 / 共享函数 / 插件健康 / 外部地址·内存 / 热键），逐个点击内容非空；E 面板 27 行 |
| 透明置顶窗 | **PASS** | `window.octHost.win.openOverlay('translate_overlay')` 后出现 overlay target「翻译选区」`sel.html`；OS 枚举窗口：`rect=0,0,1920,1080`（全屏）+ `WS_EX_TOPMOST=True` + `WS_EX_LAYERED=True`；phase `active`；关闭后 phase `idle` |
| 选区回传 | **部分 PASS / 人工项未验** | 协议链实测 `begin→select{rect}→result{text,translation}→state→reset`：phase selecting→result、text=hello、translation=你好、reset→idle（overlay 页实际 target 已加载）；**真实鼠标拖拽框选未验**：overlay 窗固定鼠标穿透（PROBLEMS 234 deferral，需宿主在选区阶段关闭穿透），登记未验项 255 |
| 取色钩子 | **PASS（启停）/ 人工采样未验** | `plugin.call colorpicker pick.start` 返回 `{ok:true,picking:true}`；state `{picking:true,platform:"windows",supported:true}`；`pick.stop` 返回 `{ok:true,picking:false,wasPicking:true}`；**跨屏真实鼠标取色采样未做**，登记未验项 255 |
| 锁屏窗 | **dry-run PASS / 真实锁屏未验** | `plugin.call screenlock lock {dryRun:true}` 返回 `{ok:true,dryRun:true,window:"dry-run",text:"屏幕已锁定\n\n请在下方输入密码解锁"}`（验证全屏表单脚本可生成）；**真实锁屏未执行**（会锁定当前测试桌面，避免阻断会话），登记未验项 255 并给出人工复验步骤 |

**过程性修复（本段发现并关闭）**：全量 harness 首轮发现 `TestNapiRsToolLifecycle` 稳定失败，
定位为 harness 夹具 mock addon 在 Windows x64（LLP64）把 `napi_get_cb_info` 的 `size_t* argc`
写成 `unsigned long*`（32 位）导致栈越界崩溃（单跑 mock addon 复现 0xC0000005）；修复夹具
类型（`#include <stddef.h>` + `size_t`）后单测与全量 harness 绿（PROBLEMS 254）。
`TestRapidocrOcr` 首轮超时 1 次系段 H 并行执行其他构建/文档命令造成 CPU 饥饿，单跑 2.54s PASS；
第二次全量 harness 串行执行结果见 §4。

**命令自测记录（段 H，逐条验证）**：

- `octctl validate plugins/translate/manifest.json --release` → PASS；`octctl secret set/list/rm`
  （`--root build\tmp-secret`）→ 写入/列键名/删除均成功，`secrets.json` 值不存明文（DPAPI）。
- `octctl init demo --dir build\tmp-demo --force` → 生成 manifest.json/main.js/oct-sdk/ui/README；
  `validate --release` PASS；`octctl dev build\tmp-demo2 --octd build\kernel\octd.exe --root build\tmp-dev-root --call hello`
  → 装卸载与 hello 往返成功退出。
- `octctl pack`（build\tmp-demo → .octx --json）→ 输出 `manifestSha256`/`packageSha256`；
  通过文档内 `rpc.mjs`（文件参数 `@xxx.json`）实测 `plugin.import`（v1→v2）→ `plugin.rollback`
  → `perms.list` 成功（`result` 字段齐全；PowerShell 传 JSON 用文件参数避免引号剥离）。
- `octctl migrate kernel\cmd\octctl\testdata\legacy\colorpicker -o build\tmp-mig\colorpicker --force`
  → 结构迁移成功产出 schemaVersion=2 manifest，因 fixture 无 entry 文件按预期 release 校验
  exit 1（文档已注明为预期，供补 entry）；`origin==-o` 保护在代码路径。
- `just sbom` → `build/sbom/sbom.json`，66 组件（go=33,npm=6,pypi=27）；`go test ./tools/sbomgen -count=1` PASS。
- GUI 冒烟命令与结果见上表；`just gen` 零漂移 / `just ui-check` 7/7 / `just kernelpurity` /
  `just test-perms` / `just validate-all` 结果见 §4 与提交前门禁记录。
- `git diff --stat 0fa87e1..HEAD -- plugins/capability-gateway` → 为空（capability-gateway 零改动）。
- PROBLEMS open 口径自查：`docs/PROBLEMS.md` §6 总表仅列 deferral/未验项/机器态；缺陷条目
  均带「已关闭」；无 open 缺陷。

## 8. 签字栏

| 角色 | 结论 | 签字 / 日期 |
| --- | --- | --- |
| 实现方 AI | 段 H 完成，停点 6 报验：本机全量 harness（先 dev-build）绿；三 workflow 段 H 提交全绿；SBOM artifact 存在；docs 四份自测；PROBLEMS 无 open 缺陷；ACCEPTANCE-M5 八章齐全；人工 GUI 冒烟已执行并落结论 | 实现方 AI（2026-12-30） |
| 验收方 | 通过（2026-12-30，签字基线 1dbaa2a；R1–R11 返修已复核） | 验收方（2026-12-30） |
