# PLAN-M6.md — M6 实施计划（M5 清零 · 2.0 发布就绪）

> 依据：CEO M6 立项与段 0 + 段 A 开工指令（2026-12-30）；`新项目设计.md` §4.5 / §13.3 / §15.2 / §15.3 / §18；`docs/ACCEPTANCE-M5.md` §6；`docs/PROBLEMS.md`。
> 基线：`d690182`（M5 收口回填，docs-only）；M5 最终代码提交 `d9786f1`，最终 HEAD `1dbaa2a`（停点 6 签字基线）。
> 角色：验收方已升级为项目 CEO（范围、优先级、里程碑与裁决权）；实现方负责落码与报验。
> 性质：**计划文档，不含生产代码**。本文件是 M6 范围与判据的唯一真源；停点 7/8/9 报验后停住等 CEO 裁决。

---

## 1. 角色、授权与继承纪律

- **CEO**：范围、优先级、里程碑与裁决权；红项不滚入下一阶段；预算不得由实现方自行放宽。
- **实现方**：按段落码、自测、显式 `git add` 独立提交、推送并报验。
- **M5 纪律全部继承**：
  - 显式 `git add <files>`，禁 `git add -A`；白名单 untracked（`新项目设计.md`、`老架构1.0/`、`plugins/oct.hello-go/`、`.workbuddy-ai/`、`logs/`、`start.bat`）不入库；`build/`、`.exe/.dll/.octx` 等产物不入库；
  - 不降判据、不 SKIP 空跑、不改 `TestColdStartP50` 预算/样本数、不删判据；
  - 跑 harness 前先 `just dev-build`；工具/依赖落 D 盘，禁写 C 盘；
  - **本机与 CI 一律禁止真实加载 Hy-MT2 权重**；`OCT_ENSURER_STUB` 默认 stub；
  - `plugins/capability-gateway` 零改动仍是硬判据（`git diff --stat 0fa87e1..HEAD -- plugins/capability-gateway` 为空）；
  - CI 判据只增不减；文档外扩展先报裁。
- **M6 已授权两项文档外扩展（无需再等）**：
  - **E1 宿主专属凭据管理 RPC**：仅宿主面，不进插件面 / iframe 白名单；明文不回显；审计只落键名。
  - **E2 更新检查**：配置化静态 manifest（URL 可配，默认关闭），只检查 + 提示，不做自动下载安装。

---

## 2. M6 目标与段落总览

### 2.1 目标

M5 全部 deferral 清零（除签名 / 真实权重类外），2.0 发布就绪。验收判据由本文件各段"完成判据"与停点 7/8/9 报验材料组成；最终汇总到 `docs/ACCEPTANCE-M6.md`（八章同 M5 口径）。

### 2.2 段落总览

| 段 | 内容 | 停点 | 依赖 |
|---|---|---|---|
| **0** | 计划与发布就绪审计（体积构成 / §15.3 现状与设计 / SBOM 偏差 / 版本策略）+ 设计 §18 补 M6 行 | 不停（随段 A 报验） | 无 |
| **A** | 宿主体验缺口：A1 overlay 事件转发 + 选区关穿透；A2 凭据设置面板（E1）；A3 CDP 冒烟脚本化 | **停点 7** | 0 |
| **B** | 数据面与配置实时性：B1 mdeditor 数据面流 + 宿主消费端；B2 ready models 字段消费 + env 白名单实时读 | 并入停点 8 | 0 |
| **C** | 发布工程化：C1 体积；C2 OCT_PORTABLE=1；C3 更新检查 + publish/manifest.json（E2）；C4 SBOM CycloneDX 1.5；C5 octctl init go:embed SDK | **停点 8** | 0 / B |
| **D** | 收尾：D1 netwatch 迁移；D2 外部环境验收脚本化；D3 ACCEPTANCE-M6 + PLAN-M6 回填 + PROBLEMS 更新 | **停点 9** | A–C |

执行节奏：段 0 → 段 A，**停点 7 停住报验**；段 B + 段 C 连续执行，**停点 8 停住报验**；段 D 完成后**停点 9 停住等签字**。每段独立 commit（显式 add）。

### 2.3 非目标

- 不做代码签名（PROBLEMS 256 继续 deferral：无证书/密钥）。
- 不真实加载模型权重（本机/CI 禁 Hy-MT2；其余权重按外部环境脚本检测）。
- 不实现自动下载/自动安装更新（E2 只检查 + 提示）。
- 不新增第三方依赖（SBOM 切 CycloneDX 用仓内 Go 手写序列化，不引 CycloneDX 库）。
- 不修改 `plugins/capability-gateway`；不改 M5 已验收的 harness 判据（只增不减）。
- 非 Windows 密钥库 `plain` 降级不改造（无 DPAPI 平台）；仍登记 deferral。

### 2.4 未验项处理口径（M6）

| 类别 | 口径 |
|---|---|
| 外部环境依赖（251 真实推理 / 242 oim TSF / 243 proxy 真实 Mihomo+注册表 / 244 真实 `.node` / 255 人工 GUI） | D2 各给一键脚本：检测环境 → 满足则 PASS、缺失则 **显式 SKIP 并打印缺失项**、环境满足但行为错误则 FAIL；禁止静默通过。结果记入 ACCEPTANCE-M6 §6。 |
| 真实锁屏 / 跨屏取色 / 真鼠标拖拽 / 多窗 z 序视觉 | 保留人工项（给出可复制步骤），不冒充自动化 PASS；记入 ACCEPTANCE-M6 §6 未验项。 |
| M5 deferral 清单去向 | 见 §3.4 表（逐条给 M6 落点或保留口径）。 |

---

## 3. 段 0：发布就绪审计（实测数据）

审计基线：`d690182`（工作区含 `just dev-build` 产物；本机 `just dist` 于 2026-12-30 重建）。**所有数字为实测字节数，1 MiB = 1,048,576 B，1 MB = 1,000,000 B；不估算。**

### 3.1 ① 分发包与安装占用构成分解

#### 3.1.1 分发产物（`build/dist/host`，`just dist` 实测）

| 产物 | 字节数 | MiB | 说明 |
|---|---:|---:|---|
| `SuperWare-Setup-2.0.0.exe` | 182,529,989 | 174.07 | NSIS 安装包（未签名） |
| `SuperWare-Portable-2.0.0.exe` | 155,188,582 | 148.00 | 便携单 exe |
| `SuperWare-Setup-2.0.0.exe.blockmap` | 192,590 | 0.18 | 增量块映射 |
| `builder-debug.yml` | 6,290 | 0.01 | electron-builder 调试信息 |
| **分发合计（本地 4 文件）** | 337,917,451 | 322.26 | — |
| **CI artifact `superware-installer`（M5 存档 run 52667690967）** | 321,650,448 | 306.75 | 即立项指令所称「307MB」artifact（Setup + Portable + blockmap/yml 的 zip） |

#### 3.1.2 安装占用构成（`win-unpacked` 解包实测，含 `just dev-build` 产出的 28 个插件目录）

| 项 | 字节数 | MiB | 占 win-unpacked | 备注 |
|---|---:|---:|---:|---|
| **win-unpacked 合计** | **500,191,684** | **477.02** | **100.00%** | 273 个文件 |
| ├ Electron 运行时（`resources/` 之外） | 374,607,745 | 357.25 | 74.89% | 见下表 |
| └ `resources/` | 125,583,939 | 119.77 | 25.11% | 见下表 |

**Electron 运行时（357.25 MiB / 74.89%）逐项：**

| 项 | 字节数 | MiB | 占 win-unpacked |
|---|---:|---:|---:|
| `OctPluginsHost.exe`（重命名 electron.exe） | 250,417,152 | 238.82 | 50.06% |
| `locales/`（54 个语言包） | 51,194,848 | 48.82 | 10.24% |
| `dxcompiler.dll` | 25,779,712 | 24.59 | 5.15% |
| `resources.pak` | 13,372,167 | 12.75 | 2.67% |
| `icudtl.dat` | 10,824,576 | 10.32 | 2.16% |
| `LICENSES.chromium.html` | 5,705,935 | 5.44 | 1.14% |
| `vk_swiftshader.dll` | 5,453,312 | 5.20 | 1.09% |
| `d3dcompiler_47.dll` | 4,753,864 | 4.53 | 0.95% |
| `ffmpeg.dll` | 3,097,600 | 2.95 | 0.62% |
| `vulkan-1.dll` | 957,440 | 0.91 | 0.19% |
| `chrome_200_percent.pak` | 927,818 | 0.88 | 0.19% |
| `v8_context_snapshot.bin` | 753,600 | 0.72 | 0.15% |
| `chrome_100_percent.pak` | 568,479 | 0.54 | 0.11% |
| `electron_wer.dll` | 425,472 | 0.41 | 0.09% |
| `snapshot_blob.bin` | 374,568 | 0.36 | 0.07% |
| 其他（`LICENSE.electron.txt`、`vk_swiftshader_icd.json`） | 1,202 | 0.00 | 0.00% |

**`resources/`（119.77 MiB / 25.11%）逐项：**

| 项 | 字节数 | MiB | 占 win-unpacked | 备注 |
|---|---:|---:|---:|---|
| `resources/plugins/` | 104,460,412 | 99.62 | 20.88% | 28 目录（27 首方 + 示例 `oct.hello-go`） |
| ├ 18 个 Go exe 插件目录（含示例） | 104,214,846 | 99.39 | 20.83% | 单插件 4.66–9.31 MiB；未加 `-s -w` |
| │ ├ `data-convert` | 9,762,169 | 9.31 | 1.95% | 最大 Go 插件 |
| │ ├ `mdeditor` | 8,873,810 | 8.46 | 1.77% | 含 `mdeditor.exe` 4.86 MiB + Monaco `monaco.js` 3.36 MiB |
| │ ├ `image-convert` | 7,278,603 | 6.94 | 1.46% | — |
| │ ├ `media-convert` | 5,608,485 | 5.35 | 1.12% | — |
| │ ├ `oim` | 5,572,565 | 5.31 | 1.11% | — |
| │ ├ `rapidocr-onnx` | 5,542,847 | 5.29 | 1.11% | 含 `dict.txt` |
| │ ├ `home` / `proxy` | 5,456,360 / 5,455,544 | 5.20 / 5.20 | 1.09 / 1.09% | — |
| │ ├ `colorpicker` / `seat-query` | 5,380,970 / 5,164,589 | 5.13 / 4.93 | 1.08 / 1.03% | — |
| │ ├ `oct.hello-go`（示例） | 5,161,555 | 4.92 | 1.03% | 打包 extraResources 未排除示例 |
| │ ├ `translate` / `capability-gateway` / `tree` | 5,078,733 / 5,056,582 / 5,053,404 | 4.84 / 4.82 / 4.82 | 1.02 / 1.01 / 1.01% | — |
| │ ├ `hashcheck` / `hardware` | 5,024,432 / 4,936,307 | 4.79 / 4.71 | 1.00 / 0.99% | — |
| │ └ `conversion` / `sync` | 4,923,381 / 4,884,510 | 4.70 / 4.66 | 0.98 / 0.98% | — |
| └ 其余 10 个轻插件目录（脚本/Node/Python/UI） | 245,566 | 0.23 | 0.05% | `screenlock`、`doc-convert`、`moss-tts-onnx`、`translate_overlay`、`napi_rs_tool`、`browser`、`sherpa-onnx`、`colorpicker_overlay`、`opus-mt-server`、`hy-mt-server` |
| `resources/kernel/octd.exe` | 13,828,608 | 13.19 | 2.76% | 单二进制，未加 `-s -w` |
| `resources/app.asar` | 6,350,175 | 6.06 | 1.27% | 宿主 JS/React bundle |
| `resources/resources/`（共享资源） | 944,744 | 0.90 | 0.19% | `fonts` 0.85 MiB、`icons` 0.02、`theme` 0.01、`logo` 0.01、`oct-frame.js` 0.01、`shanhe12` 0.01 |

> 复算命令（只读实测，可复制）：
> `node -e "const fs=require('fs'),p=require('path');const d='build/dist/host/win-unpacked';function s(x){let t=0;for(const e of fs.readdirSync(x,{withFileTypes:true})){const f=p.join(x,e.name);t+=e.isDirectory()?s(f):fs.statSync(f).size}return t}console.log(s(d),(s(d)/1048576).toFixed(2),'MiB')"`

#### 3.1.3 与 §15.2 `<180MB` 对照

- **结论：不达标（按十进制 180 MB 预算）**。`SuperWare-Setup-2.0.0.exe` 实测 **182,529,989 B（182.53 MB / 174.07 MiB）**，超出 180,000,000 B 预算 **2,529,989 B**；若按 180 MiB 宽松口径则已在界内——为避免口径自利，M6 采用**严格口径：CI 体积上限按十进制字节数 `180,000,000 B`**。
- **核心载荷（`resources/`，安装后非 Electron 运行时载荷）**：实测 **125,583,939 B（119.77 MiB）**，若核心预算定为 **180 MiB（188,743,680 B）** 则在界内；M6 C1 同时把该指标纳入 CI 上限（`resources/` ≤ 180 MiB）。
- mdeditor（Monaco）：Monaco 资产 `monaco.js` 3,525,052 B（3.36 MiB）+ `monaco.css` 125,963 B，**≤6MB 达标**（插件整体 8.46 MiB 主要为 Go exe，瘦身后下降）。
- 模型权重：未进包（0 B），符合 §15.2。
- proxy（mihomo）：按需下载/替身路径，无内嵌 mihomo 二进制（0 B）。

#### 3.1.4 瘦身方案（C1 执行；可执行、可验证，不降功能）

| # | 方案 | 预计收益（实测基线推算） | 验证方法 |
|---|---|---|---|
| 1 | `ui/electron-builder.yml` 增 `electronLanguages: [zh-CN, en-US]`，仅保留 2 个 locale | `locales/` 51,194,848 B → 约 1.2 MB；解包约省 **47.6 MiB**，Setup 压缩后预计省 10–20 MB | 重新 `just dist`：`locales/` 仅 2 个 `.pak` 且合计 < 1.3 MiB；`Get-ChildItem` 计数断言进 C1 脚本 |
| 2 | `justfile` 的 `dev-build` / `octd` 所有 Go 构建加 `-trimpath -ldflags "-s -w"` | 实测 `data-convert`：9,760,768 → **6,973,440 B（-28.6%）**；17 个首方 Go 插件 + `octd` 合计约省 **24–30 MiB** 解包 | 构建后对比产物字节；`just test-contract` 全量 harness 必须仍绿（不降功能/判据） |
| 3 | `extraResources` 插件过滤排除示例 `oct.hello-go/**`（打包保持 27 首方插件；示例仍留 `build/plugins` 供 validate/harness） | 解包省 **4.92 MiB** | 打包后 `win-unpacked/resources/plugins` 目录数 = 27；validate-all 仍覆盖 examples |
| 4 | `electron-builder.yml` 增 `compression: maximum`（nsis/portable） | 压缩率提升，Setup/Portable 体积进一步下降（C1 实测记录） | 重新 `just dist` 记录 before/after 字节；构建时长可接受 |
| 5 | （可选，C1 视余量决定）`dxcompiler.dll` 25.8 MB / `vk_swiftshader.dll` 5.5 MB 裁剪 | 潜在 -31 MiB 解包 | 仅在 1–4 仍不达标时评估；必须通过 GPU/WebGL 启动冒烟，不通过则不做，交 CEO 裁决 |

**C1 量化验收**：执行 1–4 后重跑 `just dist`，记录 `Setup ≤ 180,000,000 B` 且 `win-unpacked/resources/ ≤ 180 MiB`；**若达不到，不自行放宽预算，在停点 8 提交实测数据由 CEO 裁决**。CI 增加体积检查步骤（release.yml package job，超限直接红）。

### 3.2 ② §15.3 `OCT_PORTABLE` / 更新检查 / `publish/manifest.json` 现状与实现设计

**现状（实测/静态核对，均为未实现）：**

| 项 | 现状 | 证据 |
|---|---|---|
| `OCT_PORTABLE=1` | **未实现**。`kernel/internal/config/config.go` 仅解析 `--portable` 布尔字段，全仓无任何消费点；宿主 `ui/src/main/index.ts` 的 `resolveRoot` 只认 `OCT_ROOT`/打包态 `resourcesPath`；`kernel.ts` 仅传 `--root`；状态实际落 `<root>/state`（打包态 = `resources/state`） | grep `Portable|OCT_PORTABLE` 仅命中 config 定义与文档；无 env 读取逻辑 |
| 更新检查 | **未实现**。无启动检查/手动检查代码；`ui/electron-builder.yml` 为 `publish: null`；无 feed URL 配置；无提示 UI | grep `update` 无宿主代码 |
| `publish/manifest.json` | **未实现**。无清单生成器/无静态 manifest 文件；`release.yml` 只上传安装器 artifact，不产发布清单、不自动发 release | `release.yml`、`ui/electron-builder.yml` |

**实现设计（C2/C3）：**

- **C2 `OCT_PORTABLE=1`**：
  - 口径：程序根（只读资源 `kernel/`、`plugins/`、`resources/`）仍从 `process.resourcesPath` 解析；**状态根**（`state/` 下 `secrets.json`、`plugins/`、`logs/`、`registry.json`、`perm-versions`、`config/user-settings.json` 等所有可变数据）改落**程序目录**：优先 `PORTABLE_EXECUTABLE_DIR`（electron-builder portable SFX 注入），否则 `dirname(process.execPath)`；`OCT_PORTABLE=1` 时宿主把状态根经 `--state-root <dir>`（新增 octd 参数）传给内核，非便携模式保持现状（`<root>/state`）。
  - 内核侧把散落的 `filepath.Join(root, "state", ...)` 收敛到 `mgr.stateDir()`/`StateRoot`（只改路径解析，不改数据布局语义）；宿主 `resolveRoot`/`resolveStateRoot` 同步；`octd --portable` 与 env 二选一（env 由宿主统一注入优先）。
  - 判据：便携模式用例——临时目录放 `resources/` 只读拷贝 + `OCT_PORTABLE=1` 启动，调用 `plugin.call home`/`host.secrets.set`/`kernel.ping` 后断言所有新文件只出现在状态根、`resources/state` 不被写入；重启后状态保留；非便携模式回归用例仍通过。
- **C3 更新检查 + `publish/manifest.json`（E2）**：
  - 静态 manifest：`publish/manifest.json`，schema `superware-update/1`：`{schema, version, releasedAt, notes?, files:[{name, size, sha256}]}`；生成器从 `build/dist/host/` 的 `SuperWare-Setup-*.exe` / `SuperWare-Portable-*.exe` 实测大小与 SHA256 生成（仓内 Go 工具/脚本，无新依赖）；CI release workflow 产出并随 artifact（不自动发 release）。
  - 宿主 `ui/src/main/update.ts`：feed URL 配置化（用户设置 `updateManifestUrl` / env `OCT_UPDATE_URL`，默认空 = 关闭）；启动后异步检查（超时 ≤3s，失败静默仅记日志，绝不阻塞启动）；手动检查（`window.octHost.update.check()` host IPC）返回 `{available:boolean, current, latest?, files?}`；有更新只提示（主窗事件 `update.available`/状态栏提示），**不做下载/安装**。
  - 判据：mock feed 用例三组——有更新（latest > current → available:true 且字段完整）、无更新（相等/更低 → available:false）、源不可达/超时/畸形 manifest（不崩溃、不阻塞启动、错误可读；`update.check` 返回 `{available:false,error}`）；`publish/manifest.json` 的 `sha256` 与文件实测一致（单测/校验脚本）；离线默认关闭不发网络请求。
- **§4.5 版本策略**：见 §3.3。

### 3.3 ④ `octd --version` 与 §4.5 版本策略核对

| 项 | 设计口径（§4.5） | 实测现状 | 处置（M6 落点） |
|---|---|---|---|
| `octd --version` | `superware/2.0.0+<commit>` | 本机 `build/kernel/octd.exe --version` 输出 **`superware/2.0.0+dev`**；`config.version="2.0.0"`、`commit="dev"` 为默认值，`justfile`/CI 的 `go build` 均未注入 `-ldflags -X superware/kernel/internal/config.commit=<sha>`（注释声称 CI 注入但实际无） | **C1 发布工程化补齐**：`octd`/release 构建注入 `-X ...commit=<git short sha>`、`-X ...version=<VERSION>`（发布脚本读取 `git rev-parse --short HEAD`）；判据：`octd --version` 输出匹配 `^superware/2\.0\.0\+[0-9a-f]{7,}$`，`kernel.version` 的 `version` 与仓库 `VERSION` 一致。开发态允许无 git 时 `+dev`，CI/发布不得为 `dev`。 |
| 插件版本单调递增 | 插件自身版本单调递增（降级安装被拒绝） | `ImportPlugin` **未做版本比较**：普通 `plugin.import` 可安装更低版本；`RollbackPlugin` 复用 `ImportPlugin` 将归档旧版装回（有意降级） | **张力说明**：§4.5 的"降级安装被拒绝"约束的是**用户/渠道安装入口**（防意外回退），而 `plugin.rollback` 是显式受控的回退能力，必须允许装回旧版；二者不是矛盾而是**同一条导入管道的两种语义**。**补齐方案（C1 附带，含单测）**：`ImportPlugin` 增加 `allowDowngrade bool`（或内部 `installPlugin(..., mode)`）：普通 `plugin.import` 比较 semver，目标版本 < 当前已装版本 → 拒绝 `E_INVALID_PARAMS`（同版本允许覆盖，保持 M5 裁决 1）；仅 `RollbackPlugin` 走 `allowDowngrade=true` 旁路（仍走双 hash/加载期校验，数据区不回滚）；负例：普通 import 旧版被拒且当前版本不变；正例：rollback 成功返回 `rolledBack:true`。`manifest.minHostVersion` 加载期校验保持现状。 |

### 3.4 ③ SBOM 偏差与 M5 deferral 去向

**SBOM 现状与偏差：**

- 设计 §15.1 ⑤ 要求 SBOM（**CycloneDX**）；M5 交付为自研 schema `superware-sbom/1`（`build/sbom/sbom.json`：`schema/component/components/notes`，组件字段 `name/version/ecosystem/source/license/scope/usedBy/note/replacedBy`）——**格式偏差**，字段信息可完整映射。
- **C4 切换方案（不引新依赖）**：`tools/sbomgen` 增 CycloneDX 1.5 JSON 输出 `build/sbom/sbom.cdx.json` 作为主格式，**并存**保留 `sbom.json`（兼容 M5 读取口径，`docs/SBOM.md` 写明主/兼容关系）：
  - 顶层：`bomFormat:"CycloneDX"`、`specVersion:"1.5"`、`version:1`、`metadata`（timestamp 可固定/省略保证可重复、tools、component=应用）、`components`；
  - 组件：`type:"library"`、`name`、`version`（unknown 保留）、`purl`（`pkg:golang/…`、`pkg:npm/…`、`pkg:pypi/…`，按 purl 规范编码）、`licenses`（`license.id` 或 `name`；unknown 用 `name:"unknown"`）、`properties`（`superware:ecosystem/scope/usedBy/source`）；
  - `hashes`：对仓内可定位产物组件（如 `octd.exe`、插件 exe/app.asar 若纳入 components 或 metadata 附加文件）计算 **SHA-256** 写入 `hashes:[{alg:"SHA-256",content:"…"}]`；无本地产物的外部依赖不伪造 hash，自检判据只要求存在 SHA-256 的组件其值与实测一致、且 `metadata`/产物文件 SHA-256 字段非空；
  - `just sbom` 与 `release.yml` sbom job 同步产出/上传（artifact 含两个文件）；判据：字段自检（`bomFormat`/`specVersion`/`components`/`purl`/`license`/`sha256`）单测通过、产物重复运行字节一致（无时间戳或固定）。
- 详细见 `docs/SBOM.md`（D3 更新）。

**M5 deferral 去向（M6 目标"清零，除签名/真实权重"）：**

| # | 内容 | M6 处置 |
|---|---|---|
| 234 | overlay 事件转发 + 选区关穿透 | **A1 清除** |
| 235 | 宿主凭据面板（+ 非 Windows plain） | **A2 清除宿主面板部分**；非 Windows `alg:"plain"` 保留 deferral（生产仅 Windows/DPAPI，范围外） |
| 229 | mdeditor 数据面流 + 宿主消费端 | **B1 清除** |
| 167 | ready 首帧 models 字段 Go 消费 | **B2 清除**（校验一致/告警口径） |
| 168 | env 白名单实时读 | **B2 清除**（改配置无需重启 octd） |
| 227 | octctl init SDK go:embed | **C5 清除** |
| 258 | 真实模式 Python 依赖获取路径 | **D2 外部环境脚本化**（依赖检测/打印缺项）+ 文档口径维持 (a) 用户自备 venv；E2 明确不做自动下载；(b) runtime provider 如仍保留 deferral，在停点 9 前提交 CEO 裁决（不静默保留） |
| 257 | netwatch 迁移 | **D1 清除**（迁移 + manifest v2/协议 + ≥2 用例 + 28 插件矩阵） |
| 228 | octctl dev --watch 观察项 | **D3 复核**：M6 全量 harness/单测重复验证，若仍不复现则关闭观察项并记录证据；若复现按消抖修 |
| 230 | legacy 权限声明白名单 | **D3 复核**：M6 不改 M4 已验收插件语义；核对白名单仍逐条有据，能安全回收的回收，不能回收的在停点 9 送 CEO 裁决 |
| 256 | 代码签名 | **保留 deferral**（无证书；属"除签名"） |
| 251 / 242 / 243 / 244 / 255 | 未验项（真实权重/外部环境/人工视觉） | **D2 脚本化 + 保留未验项**（环境缺失显式 SKIP 打印缺项；真实权重/人工项按口径记 ACCEPTANCE-M6 §6） |

---

## 4. 段 A：宿主体验缺口（停点 7）

### 4.1 A1 overlay 事件转发 + 选区阶段关闭鼠标穿透（PROBLEMS 234）

**实现范围：**

- 宿主事件转发：`ui/src/main/bridge.ts` 暴露按插件过滤的事件判定（`source === pluginId`，禁止跨插件/内核事件广播越权）；`ui/src/main/overlay.ts` 订阅 `kernel.onEvent`，仅把 `source === 当前 overlay 插件` 的事件按 `{t:'evt', name:type, data}`（标准桥协议帧）投递给对应 overlay 会话；iframe 侧沿用并在测试中固化同源过滤；插件只能在自身会话收到自身事件。
- 鼠标穿透切换：overlay 默认保持固定穿透 `setIgnoreMouseEvents(true,{forward:true})`；选区内（`begin`/`selecting`）切交互模式 `setIgnoreMouseEvents(false)` 接收鼠标；`select` 完成/`result`/`reset`/取消/关窗/超时回收立即恢复固定穿透。切换入口仅经 overlay preload 最小面（不暴露 node/ipcRenderer；内核 RPC 仍全走标准桥 `dispatchFrameRpc` 白名单+审计，无私有通道）。
- `translate_overlay`：`main.js` 的 `reset` 补发 `translate.select.reset` 事件；`ui/sel.js` 事件驱动 + 状态兜底切换鼠标模式并修正提示。
- 测试：harness 静态用例（事件转发过滤、穿透切换点、禁私有通道）+ UI 行为单测（穿透状态切换、事件过滤、reset 恢复）+ CDP 自动化。
- 真实鼠标拖拽保留人工项；`docs/USER-GUIDE.md` 给出可复制复验步骤（打开浮层→拖拽框选→确认译文/结果）。
- **完成判据**：
  1. 非本插件 `source` 的事件不会投递到该会话；本插件事件可按 `oct.on` 收到；响应/审计不泄露无关事件；
  2. `begin` 后鼠标穿透关闭（窗口可接收点击），`select`/`reset`/关窗后恢复固定穿透（含异常路径）；
  3. harness 静态 + 行为用例通过；禁私有通道断言通过（overlay 无直连 WS/额外内核 IPC，RPC 仍走 `dispatchFrameRpc`）；
  4. CDP 脚本实测 PASS：`openOverlay → begin → (穿透关闭) → select → result → (穿透恢复) → reset`，输出窗口样式/状态证据；
  5. 真鼠标拖拽人工复验步骤写入 USER-GUIDE，PROBLEMS 234/255 更新。

### 4.2 A2 宿主凭据设置面板入口（PROBLEMS 235 / E1）

**实现范围：**

- 内核新增**宿主专属** RPC（`schema/rpc.schema.json` + `just gen` protogen 登记，`docs/REFERENCE.md` 同步；direction=`host-to-kernel`）：
  - `host.secrets.list`：入参 `{pluginId?}`；返回 `[{pluginId,key,set:true,updatedAt?}]`（只含键名/状态元数据，**绝不含值**）；
  - `host.secrets.set`：入参 `{pluginId,key,value}`；校验非空/键名格式；写密钥库（Windows DPAPI）；返回 `{pluginId,key,set:true}`（不回显 value）；
  - `host.secrets.remove`：入参 `{pluginId,key}`；删除；返回 `{pluginId,key,set:false}`（幂等）。
  - 内核 `secrets.Store` 增只读元数据枚举（不解密、不读明文）；路由与校验放在独立小文件（`server_secrets.go`，保持 server.go <500 行）；审计/日志只落 `pluginId + key`，严禁 value。
- 面隔离：`bridge.ts` 定义 `HOST_ONLY_RPC`，仅主窗 `kernel:rpc` 通道放行（供宿主设置面板）；**不进** `RPC_WHITELIST`（`win:rpc` 插件子窗拒绝）；`dispatchFrameRpc`（iframe/overlay 桥）显式拒绝宿主专属方法（即使 manifest `bridgeMethods` 写了也拒绝，`E_PERMISSION_DENIED` + 审计）；内核插件面 `OnPluginRequest` 仅接受既有 `sdk.busy/event.emit/gate.*/registry.*` 与声明 functions，`host.secrets.*` 回 `-32601`。
- 设置面板「凭据」页：`ui/src/renderer/sections.ts` 新增第 13 项 M（`id:'M'`、`title:'凭据'`、`nav:'凭据'`、`dataSec:'sett-m'`、`route:'/settings/m'`、`panel:'Credentials'`、icon 用现有图标集），`tools/sectionsgen` 校验从 12 项 A–L 扩为 13 项 A–M（同步测试与生成物；属 M6 授权面板扩展，在 ACCEPTANCE-M6 记录）；新增 `Credentials.tsx`：列表（键名 + 是否已设置 + 更新时间）、设置表单（pluginId/key/value，`type=password`，提交后清空不回显）、删除按钮；全部经 `window.octHost.rpc('host.secrets.*')`。
- 测试：
  - Go harness 正负例：`host.secrets.set` → `host.secrets.list` 只见键名/已设置 → `remove` → 列表消失；响应/内核日志/宿主审计文件扫描**不含明文**；`plugin.call`/插件面调用 `host.secrets.*` 被拒（-32601）；iframe/overlay 桥试探 `host.secrets.*` 被拒（-32005 且审计）；
  - UI 单测：凭据面板渲染/提交清空/删除；`bridge` 面隔离单测；
  - CDP 冒烟：设置 →「凭据」面板可开启、set→list→remove 流程与明文不回显断言；
  - 非 Windows plain 降级仍登记 deferral（PROBLEMS 235 保留该项）。
- **完成判据**：三条 RPC 正负例与明文零泄露扫描全过；面板可开启且可增删查；插件面/iframe/overlay 均无法调用宿主凭据 RPC；`just gen` 零漂移、`just test-perms`/`kernelpurity`/`ui-check` 全绿。

### 4.3 A3 CDP 冒烟脚本化（PROBLEMS 255）

- 新增仓内脚本（如 `tools/host-smoke/`，Node 内置 WebSocket + PowerShell/User32 窗口样式查询，零新依赖）：自动构建/装配临时 staged root（27 插件 + resources）、启动 Electron 宿主（随机 `--remote-debugging-port`）、CDP 驱动主窗与 overlay 页面，覆盖：
  - 宿主启动、`plugin.list` = 27、侧栏 app 数、设置 13 面板可开启（含 M 凭据）；
  - A1 链路 `openOverlay → begin → (穿透关闭) → select → result → (穿透恢复) → reset` + OS 窗口样式（`WS_EX_LAYERED`/`WS_EX_TOPMOST`/`WS_EX_TRANSPARENT`）证据；
  - A2 凭据面板 set→list→remove 与明文不回显；colorpicker pick.start/stop、screenlock dry-run 回归；
  - 输出 PASS/FAIL 摘要与 **可复制复验步骤**（写入 `docs/USER-GUIDE.md` 并在脚本 `--help`/输出打印）。
- 真锁屏 / 跨屏真实取色 / 真实鼠标拖拽仍留人工项（PROBLEMS 255 / D2 口径）。
- **完成判据**：本机执行脚本退出码 0 且输出 JSON 证据；harness 静态检查脚本存在与关键断言；USER-GUIDE 复验步骤可复制执行。

### 4.4 停点 7 报验材料

提交列表（每段独立 commit，显式 add）+ 段 0 审计数据（体积构成表）+ A1–A3 用例与 CDP 结果 + CI run id（build/e2e/release 三 workflow）+ 门禁输出（`just gen` 零漂移 / `just ui-check` / `just kernelpurity` / `just test-perms` / `just validate-all`）。**报验后停住等 CEO 裁决，不自行进入段 B。**

---

## 4.5 段 A 执行记录（停点 7 报验）

- **状态**：段 A 完成，停点 7 报验（2026-12-30）；等待 CEO 裁决，不自行开始段 B。
- **A1**：`ui/src/main/bridge.ts`（`pluginEventFrame` 归属过滤 + `HOST_ONLY_RPC` 面隔离）、`ui/src/main/overlay.ts`（`kernel.onEvent`→按插件转发 `evt` 帧；`overlay:set-interactive` 切 `setIgnoreMouseEvents(false)`，`select/result/reset/close/closed` 恢复 `setIgnoreMouseEvents(true,{forward:true})`）、`ui/src/preload/overlay.ts`（最小面 `setInteractive/isInteractive`；仅标准桥 `overlay:frame-msg`）、`plugins/translate_overlay/main.js`（reset 发 `translate.select.reset`）、`plugins/translate_overlay/ui/sel.js`（事件驱动 + 状态兜底切换鼠标模式）。
- **A2/E1**：`schema/rpc.schema.json` 新增 `host.secrets.list/set/remove`（host-to-kernel，`just gen` 零漂移）；`kernel/internal/secrets/secrets.go` 增元数据 `List`；新增 `kernel/internal/lifecycle/secrets_panels.go`、`kernel/internal/ipc/server_secrets.go`；设置面板新增 M「凭据」（13 项 A–M，`tools/sectionsgen` 校验与测试同步，`Credentials.tsx`）；`bridge.ts` 主窗 `kernel:rpc` 放行宿主专属方法并审计只落键名，`win:rpc`/`dispatchFrameRpc` 拒绝（`E_PERMISSION_DENIED: host-only-method`），插件面 -32601。
- **A1/A2 用例**：UI 单测 21 文件 112 tests 全绿（新增 `bridge.test.ts`、`overlay.test.ts`、`Credentials.test.tsx`，扩展 `frame-bridge.test.ts`/`SettingsPage.test.tsx`）；harness 新增 `test/harness/m6_host_cases_test.go`（`TestM6OverlayBridgeStatic`、`TestM6HostSecretsRPC`：set/list/remove 正负例 + 明文不回显/不落盘扫描 + 插件面静态核验）。
- **A3**：新增 `tools/host-smoke/cdp-smoke.mjs` + `just host-smoke`（自动 staging 27 首方插件 → Electron CDP → OS 窗口样式），本机实测 7/7 PASS；证据 `build/h-logs/m6-smoke.json`：overlay 页面 `isInteractive`（open/begin=true，select/result/reset=false）与 OS `exStyle` `0x08000008`↔`0x08080028`（透明位切换）一致；凭据 `frame.rpc` 被拒（`E_PERMISSION_DENIED: host-only-method`）、明文零泄露；设置 13 导航项与 M 面板可开启。真实鼠标拖拽 `--manual` 人工步骤与跨屏取色/真锁屏/多窗 z 序保留人工项，写入 `docs/USER-GUIDE.md` §6。
- **文档更新**：`docs/PROBLEMS.md` 234 关闭、235 宿主面板关闭（非 Windows plain 保留 deferral）、255 更新为 A3 脚本化结果与剩余人工项、§6 总表同步；`docs/USER-GUIDE.md` 新增 §6。
- **门禁/CI**：见停点 7 报验（gen/ui-check/kernelpurity/test-perms/validate-all + 三 workflow run id）。

---

## 5. 段 B：数据面与配置实时性（并入停点 8）

- **B1（PROBLEMS 229）**：mdeditor >16MB 文件读写改走 §3.5 数据面流；宿主 `ui/src/main` 增数据面流消费端（插件 `data-convert.stream` / mdeditor 大文件流事件 → 宿主读 A/B 端管道 → 分块落盘/读取，不经控制面分页搬运）；控制面只传元数据/流句柄。
  - **阈值口径（M6 B1 定稿）**：**>16 MiB（16,777,216 B）** 走数据面流；**≤16 MiB 保留控制面路径**（`gate.file_read` 512KB/页分页 / `gate.file_write` offset 分块，行为与 M5 一致）。
  - **写方向（宿主→插件落盘）**：宿主 `$/stream.open {pluginId, kind}`（M4 F 既有链路）；kind = `mdeditor.write:<bytes>:<base64url(relPath)>`；插件 `OnStream` 经 `gate.file_write` Check/建 `<target>.oct-tmp` → 读帧直写 → 字节数一致后 `os.Rename` 原子替换；中断/字节数不符删除临时文件、目标不动 → Emit `mdeditor.write.done`。
  - **读方向（插件→宿主落盘）**：插件 `OpenStream` 后先 Emit `<pluginId>.stream {streamId,hostPipe,path,bytes}`（`mdeditor.stream`，`path`=请求 `read.dest` 宿主落盘路径）再后台分帧写 A 端；宿主消费端 `ui/src/main/stream.ts` 按 `source===pluginId && type==="${pluginId}.stream"` 归属过滤（丢弃越权/畸形），连 `hostPipe`(B 端) 按 4B LE 帧读 → 落同目录临时文件 → 字节数校验一致后原子 rename，失败删临时文件不覆盖目标；控制面 `mdeditor.read` 仅回元数据（`content:""`、`via:"stream"`）。权限语义不变（读经 `gate.file_exists` Check file_read、写经 `gate.file_write` Check file_write；manifest 仍声明 `file_read/file_write`；`mdeditor` 增 `dataChannel.maxFrameBytes=2MB`）。
  - **判据/用例**：`TestMdeditorDataPlane20MB`（20MB 写→读 SHA-256/逐字节一致；控制面响应 ≤2KB 且 content 空断言；事件字段断言）；`TestMdeditorStreamNoOverwriteOnMismatch`（字节数不符不覆盖 + 无 `.oct-tmp` 残留 + 小文件控制面回归）；UI 单测 `ui/src/main/stream.test.ts`（8 tests：归属过滤/分帧落盘/字节数不符/不可达/半帧断流/订阅）；旧 `TestMdeditorFlow` 小文件回归保持绿。
- **B2（PROBLEMS 167/168）**：
  - 167：ready 首帧 `models` 字段 Go 侧消费——进程 ensurer 就绪帧解析 `models` 并与 manifest `providesModels` 一致性校验（不一致告警/明确诊断，stub/真实模式均不崩）；补单测正负例。
    - **口径（M6 B2/167 定稿）**：`wireFrame.models` 解析后与 backend 插件 `manifest.json` 的 `providesModels[].id` 集合比对（顺序无关）；manifest 有声明而 ready 缺失/空或集合不一致 → `logx.Warnf` 输出可读诊断（缺失/多余清单）并记入 `ProcessEnsurer.BackendModels()`；manifest 未声明而 ready 自报 → 告警；一致或双方皆空 → 不告警；**不阻断 Ensure**。`plugins/hy-mt-server/hy_mt_server.py` ready.models 对齐 manifest 为 `["hy_mt-v2"]`。用例：`ensurer_process_test.go` `TestReadyModels{Consistent,Mismatch,Missing}`。
  - 168：env 白名单实时读——修改 `env.*` 用户设置后无需重启 octd 生效（resolver 在 acquire/配置写回事件时重建或按需读取）；补单测：运行中改 env → 下次 acquire 生效、旧进程不受影响。
    - **口径（M6 B2/168 定稿）**：`resolveModelPath` 每次 acquire/解析按需读 `config/user-settings.json` 的 `env.*`（不缓存快照）；同一 Manager/同一 resolver 改配置后下一次 acquire 立即生效、无需重启 octd；运行中旧插件进程不受影响；系统保留变量黑名单（如 PATH）仍 E_PERMISSION_DENIED。用例：`models_test.go` `TestEnvWhitelistRealtimeRead`；harness `TestEnvWhitelistRealtime`（同一 octd：未配置失败 → 写 `config/user-settings.json` 后 acquire 成功 → 运行中再改 env 立即换新路径）。
- 判据：`just validate-all`/`just test-contract` 全绿 + 新增单测；PROBLEMS 167/168/229 标注关闭 commit。

---

## 6. 段 C：发布工程化（停点 8）

- **C1 体积**：按 §3.1.4 执行瘦身（locales 收敛、`-s -w -trimpath`、排除示例插件、`compression: maximum`；可选 dxcompiler 裁剪须 GPU 冒烟通过），CI `release.yml` 增体积上限检查（Setup ≤ 180,000,000 B；`resources/` ≤ 180 MiB）；记录 before/after 实测字节；同时落地 §3.3 的 `octd --version` ldflags 注入与插件降级拒绝/rollback 旁路单测。**达不到上限提交数据由 CEO 裁决，不自行放宽。**
  - **C1 落地结果（2026-12-30 本机 `just dist` 实测，未裁剪 dxcompiler/dl）**：
    - Setup: `182,529,989 B → 139,969,359 B`（−42,560,630 B，−23.3%；**≤ 180,000,000 B 达标**）；Portable: `155,188,582 B → 114,990,813 B`。
    - `win-unpacked/resources`: `125,583,939 B → 84,680,406 B`（80.76 MiB；**≤ 180 MiB 达标**）；`resources/plugins`: `104,460,412 B → 67,694,413 B`（27 目录，无 `oct.hello-go`）；`kernel/octd.exe`: `13,828,608 B → 9,560,576 B`；`win-unpacked` 合计 `500,191,684 B → 409,285,682 B`。
    - `locales/`：54 个 51,194,848 B → 2 个（`en-US.pak` + `zh-CN.pak`）1,192,379 B。
    - `octd --version` = `superware/2.0.0+<git短sha>`（`tools/buildinfo` 注入 `config.version`/`config.commit`；旧 `dev` 不再出现）；`plugin.import` 普通降级拒（E_INVALID_PARAMS）/`plugin.rollback` `allowDowngrade=true` 旁路/同版本覆盖允许（`TestImportRejectsDowngrade`）。
    - CI：`release.yml` Volume gate（Setup ≤ 180,000,000、resources ≤ 180 MiB=188,743,680、locales ≤2、plugins=28（M6 D1 后；M5 基线为 27））+ `just manifest` 生成并随 artifact 上传 `publish/manifest.json`。
  - 注：`electron-builder` 在 `build/dist/host` 留下 `octplugin-host-2.0.0-x64*.nsis.7z` 中间文件（未入库）。
- **C2 `OCT_PORTABLE=1`**：按 §3.2 实现（状态根落程序目录，resources 只读），补便携模式用例 + 非便携回归。
  - 落地：`config.StateDir(root)` 统一解析（`OCT_STATE_ROOT`/`--state-root` > `OCT_PORTABLE=1`/`--portable` → 程序目录 `state/` > `<root>/state`）；内核状态/缓存/插件数据/日志与 `config/user-settings.json`（便携时 `<stateRoot>/config`）全部收敛；宿主 `resolveStateRoot` 优先 `PORTABLE_EXECUTABLE_DIR` 否则 `dirname(execPath)` 并传 `--state-root` + 宿主审计目录。用例：harness `TestPortableStateRoot`（resources 只读拷贝：registry/logs/secrets 只落程序目录 state、`resources/state` 不存在、重启 secrets 保留）+ `TestPortableNonPortableRegression`；单测 `config/state_test.go`。
- **C3 更新检查 + `publish/manifest.json`（E2）**：按 §3.2 实现静态 manifest 生成 + 宿主启动/手动检查 + mock feed 三用例（有更新/无更新/源不可达）；只提示不下载安装；离线不阻塞启动。
  - 落地：`ui/src/main/update.ts`（`checkForUpdate`/`validateManifest`/`compareVersions`/`startupUpdateCheck`/`initUpdateIpc`）；URL = `OCT_UPDATE_URL` 或设置 `updateManifestUrl`，默认为空关闭零请求；超时 3s；响应 `{available,current,latest,notes,files}` 或 `{available:false,error}`；有更新仅发 `update.available` 事件 + 日志，不下载不安装。工具 `tools/releasegen` + `just manifest` 从实测 dist 生成 `publish/manifest.json`（sha256/size 与 dist 文件实测一致，重复字节一致）；release.yml 打包 job 生成并上传。用例：`update.test.ts`（7）、`releasegen` 单测（2）。
  - **口径（D3 写清）**：仓库内提交的 `publish/manifest.json` 仅为生成快照（本机 dist 采样，供字段/工具回归）；**发版以 release workflow 打包 job 用该次 CI 实际产物重新生成并随 artifact 上传的那份为准**；不得声称 committed sha256/size 与 CI 产物一致。
- **C4 SBOM CycloneDX 1.5**：按 §3.4 切换（主 `sbom.cdx.json`，并存 `sbom.json`，零新依赖），`just sbom` 与 release.yml sbom job 同步；字段自检单测（bomFormat/specVersion/components/purl/license/sha256）+ 可重复性。
  - 落地：`tools/sbomgen/cdx.go`（CycloneDX 1.5 手写序列化；purl golang/npm/pypi；license SPDX id 或 name=unknown；SHA-256：metadata.component=sha256(VERSION) + file 组件 go.mod / ui/pnpm-lock.yaml / VERSION；生成期 `validateCDX` 自检）。
  - **C4 确定性返修（2026-12-30，`fix(M6-C4)`）**：首版 `node.go` 在 `seen[key]` 命中时连同子遍历一起跳过；pnpm 树中 `loose-envify@1.4.0` 在 `react` 下带 `js-tokens@4.0.0`、在 `react-dom/scheduler` 下同 path 无子依赖，map 遍历随机导致偶发丢 `js-tokens`（sbom.json 65 组件 / npm=5；cdx 68）。修复：`collectNodeComponents` 去重只门控 `out` 追加，`walk(d.Dependencies)` 无条件展开；`node_test.go` 共享子树 fixture（修复前必红、修复后 200 次 + 稳定性 50 次全绿，`-count=5` 全绿）。**修复后复验（连续 20 次 `just sbom`）**：20/20 指纹一致；`sbom.json` sha256 `a6aaab010b1df7ad933f3d2be89fe08c3d9b997bced10c99ca5dfd97a913e9da`（组件 66 = go 33 / npm 6 / pypi 27，npm 含 `js-tokens@4.0.0`、`loose-envify@1.4.0`、`react`、`react-dom`、`scheduler`、`zustand`）；`sbom.cdx.json` sha256 `70e5b605273bcd41eebeee5b52922228e4a83460293e007d22d08d98ac130bfb`（组件 69 = 66 依赖 + 3 文件）。
- **C5 octctl init go:embed SDK（PROBLEMS 227）**：`kernel/cmd/octctl` 用 `go:embed` 内嵌 `sdk/node`（与 `sdk/python` 最小骨架）——仓库外（临时目录/独立 octctl.exe）执行 `octctl init` 成功生成骨架并可 `octctl validate`；原仓内 / `OCT_SDK_DIR` 路径仍兼容；补单测。
  - 落地：`sdk/embed.go`（`//go:embed all:node/oct-sdk all:python/oct_sdk`，`all:` 确保 `__init__.py` 被嵌入）；`locateSDK` 三级（`OCT_SDK_DIR` → 仓库磁盘 → 嵌入回退）；`TestInitOutsideRepoEmbedded`（chdir 仓库外 node/python init + `validate --release` 通过）。
- **停点 8 报验**：C 各 commit + 体积 before/after 表 + 便携/更新/SBOM/go:embed 用例与门禁 + CI 三 workflow run id。

---

## 7. 段 D：收尾（停点 9）

- **D1 netwatch 迁移（PROBLEMS 257）**：`octctl migrate` 迁入 `netwatch` → 补 manifest v2 / 协议重接（事件/命令/权限声明按 §7）→ harness ≥2 用例（事件列表/断连场景正负例）→ 纳入 28 插件矩阵；矩阵口径变更（27→28）在 ACCEPTANCE-M6 写清，`just dev-build`/validate/release 资产同步。
- **D2 外部环境验收脚本化（251/242/243/244/255）**：各给一键脚本（仓内 `tools/env-check/` 或 `scripts/`，零新依赖）：检测环境（CPU 指令/权重/venv 依赖/oimd/TSF/Mihomo/注册表权限/真实 `.node`/交互桌面）→ 满足则运行验收 PASS、缺失则**显式 SKIP 并打印缺什么**、环境满足但行为不符 FAIL；输出可复制命令与结果表；真锁屏/跨屏取色/真鼠标拖拽仍留人工步骤。
- **D1 后 28 插件体积（2026-12-30 本机 `just dist` 实测）**：Setup `139,986,350 B`（≤180,000,000）、
  Portable `115,001,943 B`、`resources/` `84,725,234 B`（80.80 MiB ≤180 MiB）、`resources/plugins/`
  `67,739,137 B`（28 目录）、`locales/` `1,192,379 B`（2 包）、`kernel/octd.exe` `9,560,576 B`、
  `win-unpacked` `409,330,510 B`。
- **D3 文档收口**：`docs/ACCEPTANCE-M6.md`（八章同 M5：交付物/提交链/门禁/CI artifact/未验项与 deferral/PROBLEMS 清零/签字栏）+ `docs/PLAN-M6.md` 回填 + `docs/PROBLEMS.md` 更新（228/230/258 复核结论、所有 M6 关闭项标 commit、保留项五要素齐全）+ `docs/USER-GUIDE.md`/`SBOM.md`/`PLUGIN-DEV.md` 同步（A3 复验步骤、SBOM 双格式、28 插件矩阵、便携/更新说明）。
- **停点 9**：ACCEPTANCE-M6 成文后停住等 CEO 签字；不自行宣告 M6 完成，不自行开始 M7。

### 段 D 执行记录（2026-12-30）

- **C4 返修（红项 R1，commit `6345784`）**：`fix(M6-C4): sbomgen 去重不再跳过子节点遍历（确定性回归）`。
  `tools/sbomgen/node.go` 提取 `collectNodeComponents`：去重只门控 `out` 追加，`walk(d.Dependencies)` 无条件展开；
  新增 `node_test.go`（共享子树 fixture 200 次 + 稳定性 50 次，`-count=5` 绿）；连续 20 次 `just sbom` 20/20 指纹一致
  （`sbom.json` `a6aaab01…13e9da` 66 组件 go33/npm6/pypi27 含 `js-tokens@4.0.0`；`sbom.cdx.json` `70e5b605…130bfb` 69 组件）；
  §6 C4 与 PROBLEMS C4 行已改为修复后实测数字并注明修复前采样作废。
- **D1 netwatch（commit `795c155`；D3 权限如实声明 `permissions=[]`）**：`plugins/netwatch` 迁入（manifest v2、
  官方 Node SDK `sdk.register`/`channel.emit("netwatch.event")`、configEpoch 竞态修复）；harness
  `TestNetwatchEventsList`（127.0.0.1 正例 + 非法网关负例 + clear）与 `TestNetwatchDisconnectEvent`
  （192.0.2.1 → offline → ongoing 事件 + `netwatch.event down`）真实起进程 PASS；28 插件矩阵同步
  （`justfile` dev-build netwatch 分支、`cdp-smoke.mjs` 28/15/11/2、`release.yml` Volume gate plugins=28、
  `MIGRATE-1.0.md` 28/28、ACCEPTANCE-M6 §3）；`plugins/capability-gateway` 零改动。
- **D2 env-check（commit `c53ac8e`）**：`tools/env-check/main.mjs`（零新依赖，Node 22 内置模块）+ `just env-check`；
  子命令 251/242/243/244/255/all/--json；环境满足→跑验收 PASS/FAIL，缺失→显式 SKIP 打印缺项，255 打印人工步骤标
  MANUAL；退出码 0=PASS（含 MANUAL）/1=FAIL/2=SKIP。本机实跑：251/242/243/244=SKIP（缺 AVX2、权重、OCTRUN_PYTHON、
  oimd/TSF、mihomo、真实 `.node`），255=MANUAL，exit=2；结果表记入 ACCEPTANCE-M6 §6。
- **D3 文档收口**：ACCEPTANCE-M6 八章；PROBLEMS：228 多轮全量 harness/单测未复现 → 关闭观察项并记证据；230 三项
  legacy 权限声明确认无 gate 使用 → 从 manifest 移除未用权限位（translate→`screen,local_model`；rapidocr-onnx→
  `file_read,local_model`；hy-mt-server→`[]`）回收白名单（`legacyAllow` 清空，test-perms PASS）；257 关闭标 `795c155`；
  258 (b) 中期 runtime 依赖 provider 仍保留 deferral → 停点 9 显式提交 CEO 裁决；汇总表与 167/168/227/229/234/235/
  C1–C5 标 commit；USER-GUIDE（A3 复验/便携/更新/manifest 快照口径/28 插件）、SBOM（双格式+确定性口径）、
  PLUGIN-DEV（28 矩阵/init embed）同步；`compareSemver` 非数字段退化为整串字典序比较的注释与行为对齐。

---

## 8. 全门禁与 CI 口径（每段收口必过）

- 本机门禁：`just gen`（零漂移）→ `just ui-check` → `just kernelpurity` → `just test-perms` → `just validate-all` → `just dev-build` → `just test-contract`（全量非 race harness）→ `go test ./tools/...` → `pnpm -C ui typecheck && pnpm -C ui test`（受改动影响时）。
- CI：`build.yml` / `e2e.yml` / `release.yml` 三 workflow 全绿；判据只增不减；`docs-only` 提交不触发 CI 属设计；`capability-gateway` 零改动硬判据在停点与收口复核（`git diff --stat 0fa87e1..HEAD -- plugins/capability-gateway` 为空）。
- 本机环境变量与工具链沿用 M5 口径（D 盘缓存/工具；本机 CPU 无 AVX/AVX2/AVX512F；严禁真实加载 Hy-MT2 权重；`OCT_ENSURER_STUB` 默认 stub）。
