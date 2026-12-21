# SPEC-OCTX.md — `.octx` 插件分发包格式规格（M5 段 A）

> 状态：**段 A 产出 + 停点 2 裁决通过；段 B 回填 §11（宿主包 vs 插件包 / 签名 deferral）**。实现真源：`kernel/internal/lifecycle/octx.go`
> （打包/解包/校验）与 `kernel/internal/lifecycle/plugin_versions.go`（版本归档/回滚）。
> 依据：`新项目设计.md` §7.1（发布包必须携带预编译 `.exe`）、§18 M5 行；裁决 2/3/4/6（2026-12-09 拍板，
> 2026-12-21 缺陷方向复核）。

---

## 1. 格式总览（裁决 2）

`.octx` 是 **zip 容器**，文件名 `<id>-<version>.octx`，存放于 `build/dist/`（产物不入库）。
zip 内布局固定为两类条目：

```
<id>-<version>.octx            # zip（Deflate）
├── manifest.json             # 插件 manifest（顶层必需，与目录安装同一文件内容）
└── files/                    # 插件文件树（相对 srcDir 原样展开）
    ├── <entry>               # manifest.entry 声明的入口（如 oct.hello-go.exe / main.py）
    ├── ui/...                # 可选：插件 UI 资源（§12.3 iframe 桥加载）
    ├── <nativeLibs>          # 可选：native 依赖（如 rapidocr 的 onnxruntime.dll）
    └── ...                   # 其余运行期文件（dict.txt、脚本、配置等）
```

- **唯一分发单元**：插件安装（`plugin.import`）接受 `.octx` 路径或插件目录路径两种来源；
  `.octx` 是发布与运维口径，目录安装是开发态兼容路径（语义等价：解包后走同一拷贝/登记流程）。
- **宿主包 vs 插件包边界（裁决 6）**：`octctl pack` 只产出插件 `.octx`；宿主安装包（nsis/portable，
  内嵌 `octd` + `resources/` + 内置插件）只由 `electron-builder` 产出（段 B）。

## 2. 打包规则（`PackOctx`）

| 规则 | 说明 |
|---|---|
| 字节稳定 | 条目按相对路径排序；所有条目修改时间固定 `1980-01-01 00:00:00 UTC`；Deflate。同输入两次打包 `packageSha256` 必等（`TestPackOctxDeterministic`） |
| 打包源 | 含可部署产物的目录，即 `just dev-build` 产出的 `build/plugins/<id>`；对纯源码目录（如 `plugins/translate`）打包时 entry 缺失 → 明确报错并提示先 `just dev-build`（`TestPackOctxRequiresEntry`） |
| entry 必须存在 | `manifest.entry` 非空时必须是 `files/` 内条目；缺失即失败（裁决 2，2026-12-21） |
| 排除 VCS/缓存 | 目录：`.git` `.svn` `.hg` `__pycache__` `.venv` `venv` `node_modules` `.pytest_cache`；文件后缀：`.pyc` `.pyo` |
| **不排除发布产物** | `.exe` / `.dll` / `.pdb` / `.o` / `.obj` **一律进包**——§7.1 要求 Go 插件发布包携带预编译 `.exe`，nativeLibs（如 `onnxruntime.dll`）也须在包内（裁决 2，2026-12-21） |
| 符号链接 | 打包时跳过（不跟随）；解包时拒绝（见 §3） |
| manifest 必填 | `manifest.json` 存在、可解析、`id` 匹配 `^[a-z0-9][a-z0-9._-]*$`（§7.2），否则打包失败 |
| 原子落盘 | 先写 `<out>.tmp`，关闭后 rename；失败清理 tmp、不留半成品 |

> 注：`manifest.json` 单独写在顶层，不重复出现在 `files/` 下；`octxFilesPrefix = "files/"` 之外的
> 顶层条目不再存在。

## 3. 解包与防御（`UnpackOctx`）

解包面向不可信外来输入，逐条校验：

| 检查 | 拒绝条件 | 错误信息关键字 |
|---|---|---|
| 路径穿越 | 名称归一化后含 `..` 段 / 以 `../` 开头 | `路径穿越` |
| 绝对路径 | 以 `/` 开头或含盘符 `X:` | `绝对路径` |
| 符号链接 | zip 条目 mode 带 `os.ModeSymlink` | `符号链接` |
| 非常规条目 | 非 `manifest.json`、非 `files/**`（含未知目录条目） | `非法条目` |
| 缺 manifest | 包内无顶层 `manifest.json` | `缺 manifest` |
| zip bomb | 条目数 > 20000 或解压总大小 > 2 GiB | `超上限` |
| manifest 解析 | 解包后 `LoadManifest` 失败 | `manifest 解析失败` |

- 解包到临时目录 `state/tmp/octx-<ts>`，安装流程结束即清理（成功/失败都清理）；
- 目录条目仅允许 `files/` 前缀（`files/` 根条目忽略，其余由普通条目 `MkdirAll` 隐式创建）；
- 解包结果与 `manifest.entry` 的解析由后续 `validate.ValidateBatch(ModeLoad)` 把关（§7.4）。

## 4. 完整性校验（裁决 3）

双 hash，签名留 deferral（无证书）：

| 字段 | 计算口径 | 出现位置 |
|---|---|---|
| `manifestSha256` | 包内 `manifest.json` 原始字节的 sha256（= 目录安装的 `contentSha256` 口径） | `plugin.import.params.contentSha256`（必填）、`octctl pack --json`、registry `manifestHash` |
| `packageSha256` | 整个 `.octx` 文件字节的 sha256 | `plugin.import.params.packageSha256`（`.octx` 安装时必填/非空比对）、`octctl pack --json`、registry `packageHash` |

- `contentSha256` 不符 → `-32022 E_INSTALL_HASH_MISMATCH`（既有口径，M4 G 段裁决 #6）；
- `packageSha256` 不符（`.octx`）→ 同一错误码 `-32022 E_INSTALL_HASH_MISMATCH`；
- `.octx` 安装时 `packageSha256` 允许省略（开发态兼容），但**非空则必须与整包实际哈希一致**；
- 目录安装 `packageHash` 不写（registry `packageHash` 为空，`omitempty`）。

## 5. 安装流程（`ImportPlugin`）

```
输入 path（.octx 或插件目录）+ contentSha256 + packageSha256
  1. IsOctxPath(path) → 解包到 state/tmp/octx-<ts>（失败 E_INVALID_PARAMS）；校验 packageSha256（不符 E_INSTALL_HASH_MISMATCH）
  2. 读 manifest.json 原始字节 → 校验 contentSha256（不符 E_INSTALL_HASH_MISMATCH）
  3. validate.ValidateBatch(ModeLoad)（error 级 → E_INVALID_PARAMS）
  4. id 合法性（非法 → E_INVALID_PARAMS）
  5. 同 id 已登记（覆盖安装）→ 归档当前版本（§6）→ removeRegisteredLocked(deleteData=false)
  6. 拷贝 srcDir → state/plugins-installed/<id>/ → 登记（gate 声明 + graph/models/functions 重建）
  7. registry.Mutate：写入 version/path/manifestHash/packageHash/versions 过滤（去掉与当前同号历史）→ 审计 imported
  8. pruneVersions（清理超限历史目录）
  9. 返回 {pluginId, state, version}
```

数据区 `state/plugins/<id>/` **安装/覆盖/回滚全程不动**（裁决 4）。

## 6. 版本历史与回滚（裁决 4）

- 归档目录：`state/plugin-versions/<id>/<version>/`（覆盖安装前把当前已装目录整棵拷贝）；
- 保留上限：**最近 2 个历史版本**（`maxKeptVersions = 2`，registry `versions[]` 新→旧，超限尾部丢弃并删目录）；
- 数据区：**不回滚**——`state/plugins/<id>/` 保留用户数据，回滚只换插件文件；
- registry 字段：`PluginRec.versions[]`（`VersionRec{version,path,manifestHash,packageHash,archivedAt}`）、
  `PluginRec.packageHash`（安装来源 `.octx` 整包 sha256，目录安装为空）；
- `plugin.rollback`（RPC 白名单 `ui/src/main/bridge.ts` 已加）：
  - 入参 `{"pluginId": "<id>"}`；取 `versions[]` 中第一个非当前、且归档目录含 `manifest.json` 的条目；
  - 以该归档目录为源重装（同 `ImportPlugin` 语义，含 hash 校验；`contentSha256` 取归档记录的 `ManifestHash`）；
  - 回滚本身会把「回滚前版本」归档 → 可再滚回去（**双向**）；
  - 无可用历史 → `-32602 E_INVALID_PARAMS`；未登记插件 → `E_PLUGIN_MISSING`；IO 错 → `E_IO`；
  - 响应 `{pluginId, state, version, rolledBack: true}`。
- 版本号重复覆盖安装同版本：不重复归档同版本目录（已归档过则跳过复制，registry 条目去重）。

## 7. manifest 与 entry 约定

- manifest = §7.2 全量结构（`schema/manifest.schema.json`），`.octx` 不引入新字段；
- `manifest.entry` 是相对插件根（即解包后 `files/` 根）的路径；对构建产物插件（Go exe、Python 脚本）必须指向包内实际文件；
- `octx` 包内不含 `state/`、`logs/` 等运行期目录（打包源不含这些）。

## 8. 版本与兼容性

| 项 | 约定 |
|---|---|
| 格式版本 | 首版 = 本文件；zip 布局变更须升 `docs/SPEC-OCTX.md` 并在 §6 兼容性表登记 |
| 文件名 | `<id>-<version>.octx`（`octctl pack` 缺省；`-o` 可覆盖） |
| 错误码 | 复用既有 `-32022 E_INSTALL_HASH_MISMATCH` / `-32602 E_INVALID_PARAMS` / `E_PLUGIN_MISSING(-32003)` / `E_IO(-32010)`，**不新增错误码**（错误码面见 `kernel/pkg/protocol` 生成表） |
| 签名 | deferral：无证书；后续接入时在 `manifest.json` 旁增签名段，不破坏本布局 |

## 9. CLI 与门禁

```bash
just dev-build                                   # 先产出 build/plugins/<id>
just pack translate                              # → build/dist/translate-<version>.octx（version 取自 manifest）
octctl pack build/plugins/translate -o build/dist/translate-1.0.0.octx --json
```

- `octctl pack <dir> [-o 输出] [--json]`：输出 `pluginId/version/files/manifestSha256/packageSha256`；
  `-o` 路径中允许 `<version>` 占位符（打包时替换为 manifest.version，如 `build/dist/<id>-<version>.octx`）；
- `just pack <id>`：固定 `build/plugins/<id>` → `build/dist/<id>-<version>.octx`（version 从 `build/plugins/<id>/manifest.json` 读取）；
- `just pack-all`：调 `octctl pack-all build/plugins --out-dir build/dist`，对 `build/plugins/*` 逐个打包到 `build/dist/<id>-<version>.octx`；
- `files` 计数口径 = `files/**` 下的文件数（**不含**顶层 `manifest.json`；例：`oct.hello-go` 只有 exe → `files=1`）；
- 产物 `.octx` 不入选版本控制（`.gitignore`：`/build/`、`*.octx`、`*.exe`；exe 只在 `build/` 下）。

## 10. 测试矩阵（判据对照 PLAN-M5 §2）

| 判据 | 用例 |
|---|---|
| 字节稳定 | `TestPackOctxDeterministic`（两次打包 `packageSha256` 相等） |
| 往返一致 | `TestUnpackOctxRoundTrip`（manifest + exe + dll + ui 内容逐字节一致） |
| 发布产物携带 | `TestPackOctxCarriesExeAndNativeLibs`（`main.exe`、`native/onnxruntime.dll` 在包内） |
| entry 缺失报错 | `TestPackOctxRequiresEntry`（提示 dev-build） |
| 坏包矩阵 | `TestUnpackOctxRejectsBadEntries`（路径穿越/绝对路径/未知顶层条目/未知目录条目/缺 manifest） |
| 双 hash 校验 | `TestOctxImportPackage`（`packageSha256` 不符 → `-32022`；正确双 hash → registry `packageHash` 落盘、tmp 清理） |
| 版本归档/回滚 | `TestRollbackToPreviousVersion`（v1→v2 归档 → 回滚 v1 → 历史变 [v2] → 再装 v3 历史 ≤2；数据区保留） |
| 回滚负例 | `TestRollbackNoHistory`（无历史 → `-32602`；未登记 → `E_PLUGIN_MISSING`） |
| 白名单 | `ui/src/main/bridge.ts` `RPC_WHITELIST` 含 `plugin.rollback`；harness 正负例见 `test/harness/hostpanels_octx_cases_test.go` |

## 11. 签名 deferral 与宿主包边界（段 B 对账）

### 11.1 签名 deferral（无证书）

- `.octx` 的 `packageSha256` 是完整性校验（防传输/落盘损坏与篡改），**不是**发布者身份认证；
  `manifest.json` 签名段与证书链留 deferral，接入时在 `manifest.json` 旁增签名字段，不破坏本布局（§8）。
- **宿主安装器未签名**：`electron-builder` 配置 `signAndEditExecutable: false`、不配证书
  （`CSC_LINK` 等一律不设，CI 不新增 secrets）。Windows 首次运行 `SuperWare-Setup-<ver>.exe` /
  `SuperWare-Portable-<ver>.exe` 时 **SmartScreen 可能提示「未知发布者」**——属预期行为，
  文档与 README 明示；发版与签名启用由人工裁决（PLAN-M5 停点 3）。

### 11.2 宿主包 vs 插件包（裁决 6）

| 项 | 宿主包（host package） | 插件包（plugin package `.octx`） |
|---|---|---|
| 产出者 | `electron-builder`（`ui/electron-builder.yml`，`just dist`） | `octctl pack` / `octctl pack-all`（`just pack` / `just pack-all`） |
| 产物 | `build/dist/host/SuperWare-Setup-<ver>.exe`（nsis，per-user，可选安装目录）+ `SuperWare-Portable-<ver>.exe`（portable） | `build/dist/<id>-<version>.octx` |
| 内容 | `resources/app.asar`（`ui/out/**` 主进程+渲染，**不含 node_modules**）+ `resources/kernel/octd.exe` + `resources/plugins/<id>/`（内置插件，来自 `build/plugins`）+ `resources/resources/`（图标/字体/`oct-frame.js` 等静态资源） | `manifest.json` + `files/**`（entry exe/脚本、nativeLibs、插件 UI） |
| 安装位置 | NSIS 默认 per-user：`%LOCALAPPDATA%\Programs\SuperWare\`；运行期数据落 `resources/state/`、`resources/models/`（可写，per-user 目录） | `plugin.import` 装到 `state/plugins-installed/<id>/`，版本归档 `state/plugin-versions/<id>/<ver>/` |
| 版本 | 宿主 `ui/package.json` `version`（当前 `2.0.0`）+ `productName: SuperWare` | 插件 `manifest.version` |

**打包纪律（B2 硬约束，CI/本机共同遵守）**：

- `files` 只含 `out/**` + `package.json`；`electron-builder` 按生产依赖自动收集 `dependencies`
  （当前为 `react` / `react-dom` / `zustand` 及其纯 JS 传递依赖，asar 内共 6 个包），
  **devDependencies 一律不进包**（`electron` / `electron-builder` / `vite` / `vitest` / `typescript` 等 → 包内 devDep 计数 = 0；
  `plugins/` 下 node_modules 目录计数 = 0）；
- `.map` 一律不进包（`files: "!**/*.map"`；当前构建本就不产 sourcemap，仍显式排除为兜底）；
- `.ts` / `.md` 源文件不进包；
- `extraResources` 三源：`../build/kernel/octd.exe`、`../build/plugins`（排除 `__pycache__`/`*.pyc`/`node_modules`/`.git`）、
  `../resources`；打包态宿主 `resolveRoot()` = `process.resourcesPath`（内核 `--root` 指向它，
  内核从中找 `plugins/`、`resources/`、`state/`、`config/`）。
- 缓存环境变量：本机 `just dist` 内联 `ELECTRON_CACHE=D:\language\electron`、
  `ELECTRON_BUILDER_CACHE=D:\language\electron-builder-cache`（**禁落 C 盘**）；
  CI 用托管 runner 默认缓存目录（`release.yml` 注释写明），不设 `D:\language`。
- 产物不入库：`build/dist/**` 已被 `.gitignore`（`/build/`）覆盖。

### 11.3 构建命令

```bash
just dev-build      # 构建 build/plugins/<id>（内置插件源）
just octd           # build/kernel/octd.exe
just ui-build       # electron-vite build → ui/out
just dist           # nsis + portable → build/dist/host/
just dist-portable  # 仅 portable
```
