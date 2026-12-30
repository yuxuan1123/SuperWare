# SuperWare 2.0 插件开发指南（M5 + M6）

> 本指南对应 M5 收口时的实现。所有命令在 Windows PowerShell、仓库根目录执行；
> 修改代码后务必先 `just dev-build`（生成 `build/plugins/<id>/`），再跑 harness。

## 1. 快速开始

```powershell
# 1) 生成脚手架（默认 --type node --kind app；可 --type python、--kind tool、--dir 指定输出目录）
go run ./kernel/cmd/octctl init demo --dir build\tmp-demo --force
#    期望：build\tmp-demo 下生成 manifest.json、main.js、oct-sdk/、ui/、README.md 与
#          test/harness/demo_cases_test.go.tmpl，exit 0

# 2) 合同校验（加载期 / 发布期同一实现；--release 追加发布期规则）
go run ./kernel/cmd/octctl validate build\tmp-demo --release
#    期望：PASS（带文件存在性检查；纯结构校验可传 manifest.json）

# 3) 开发态装载到临时 OCT_ROOT 并起 octd 握手（--watch 改动重载，--call 调一次方法；
#    模板注册的方法名为 hello）
go run ./kernel/cmd/octctl dev build\tmp-demo --octd build\kernel\octd.exe --root build\tmp-dev-root --call hello
#    期望：输出握手与 hello 往返结果 {ok:true,id:"demo"} 后退出（--keep 可保留临时 root；
#    显式 --root 避免默认落系统临时目录）
```

开发态构建与宿主打包：

```powershell
just dev-build        # 编译全部 Go 插件到 build/plugins/<id>/<entry>，拷贝脚本/资源/manifest
just octd             # 生成 build/kernel/octd.exe
just ui-build         # 生成 ui/out（electron-vite）
just validate-all     # 发布期全量校验（build/plugins/oct.hello-go + examples hello×2）
just dist             # NSIS + portable 宿主安装包（产物 build/dist/host/，不入库）
```

`just dev-build` 写入 `build/plugins/<id>/`：Go 插件编译为 `manifest.entry` 指定的
`.exe`，Python/Node 插件按清单拷贝脚本/附加文件（如 `main.py`/`convert.py`/`main.js`/
`dict.txt`/`ui/`）。**新增/修改插件后必须重跑 `just dev-build`**；harness 全量用例通过
`TestMain` 使用自己的临时构建/装配，但端到端本机启动与 `.octx` 打包均以 `build/plugins`
为准。

**28 首方插件矩阵（M6 D1）**：`plugins/` 下共 28 个首方插件（app 15 / tool 11 / overlay 2），
= M5 的 27 个 + M6 D1 迁入的 `netwatch`（app/node，`.oct` 迁移产物 + manifest v2 + 官方 SDK
重接 + `netwatch.event` 事件广播；harness `TestNetwatchEventsList` / `TestNetwatchDisconnectEvent`）。
`just dev-build` 产出全部 28 个；`electron-builder.yml` 只排除示例 `oct.hello-go`（排除项不变）；
`release.yml` Volume gate 断言打包内 `plugins=28`；`just host-smoke` 断言 `plugin.list = 28`
（app 15 / tool 11 / overlay 2）；`octctl validate --release` 全量 PASS。
新增插件继续按本指南流程并同步 `justfile` dev-build 分支、矩阵计数与文档口径。

**`octctl init` 嵌入 SDK（M6 C5 / PROBLEMS 227）**：`octctl` 通过 `sdk/embed.go` 的
`//go:embed all:node/oct-sdk all:python/oct_sdk` 内嵌 Node/Python SDK 骨架，`init` 定位顺序为
`OCT_SDK_DIR` → 仓库磁盘 `sdk/` → 嵌入回退；因此把 `octctl.exe` 拷到仓库外/临时目录仍可
`octctl init demo --dir ...` 并生成完整 `oct-sdk/`、`oct_sdk/`（单测 `TestInitOutsideRepoEmbedded`）。
注意 `all:` 前缀必须保留，否则 `__init__.py` 不会被嵌入。Node 插件模板通过
`require('./oct-sdk')` 使用官方 SDK（`sdk.register(method, fn)` + `sdk.run({}, cb)` +
`sdk.channel.emit(type, data)`），禁止自行编造私有协议帧。

## 2. manifest v2 字段

结构校验真源：`schema/manifest.schema.json`（`octctl validate` 与内核
`kernel/internal/validate` 共用同一实现）。**必填**：`schemaVersion(=2)`、`id`、
`name`、`version`、`minHostVersion`、`kind`、`type`、`entry`。

| 字段 | 类型 / 取值 | 说明 |
| --- | --- | --- |
| `schemaVersion` | `2` | 协议版本，必须为 2 |
| `id` | string | 全局唯一插件 id（`[a-z0-9._-]` 小写分段；registry 校验版本单调递增） |
| `name` | string | 展示名 |
| `version` | semver | 插件版本 |
| `minHostVersion` | semver | 最低宿主版本，加载时校验 |
| `kind` | `app` / `tool` / `overlay` | app 进侧栏；tool 在设置 F 面板；overlay 为置顶子窗（不进 F 分组） |
| `type` | `go` / `node` / `python` | `go`/`golang` 归一为 Go；`node`/`js`/`javascript` 归一为 Node；其余为 Python |
| `entry` | string | 相对插件目录的入口；Go 为预编译二进制路径（如 `translate.exe`） |
| `python_version` | string | 仅 Python 插件使用 |
| `tags` | string[] | 侧栏分组/搜索标签 |
| `maintainer` | object | `{name, ...}` |
| `permissions` | string[] | 权限白名单（见 §3 八位），非法位加载期失败 |
| `net` | boolean | 插件默认出网开关；仅「是否允许尝试联网」，最终执行闸仍是 `network` 权限位 |
| `profiles` | object | 启动配置集；`profiles.<name>.net` 覆盖顶层 `net`（显式联网 profile 口径） |
| `spawn` | string[] | 允许派生的 outtool 名，必须出现在 `externalDependencies` |
| `externalDependencies` | array | 外部依赖声明（outtool 无 manifest，经此处或 `resources/outtools.json` 引用） |
| `codeDeps` | object | 代码依赖声明（`jsonHash` 只覆盖本子树） |
| `dataChannel` | object | 声明即启用数据面；上限 `maxFrameBytes`，超限 `E_FRAME_TOO_LARGE` |
| `functions` | array | 共享函数声明 `{name, method, desc}`；面板 I 展示，`plugin.call` 路由到 `method` |
| `commands` | array | 命令面板条目（`params[].needs` 注入上下文） |
| `ui` | object | 插件 UI 声明（承载方式见设计 §12.3） |
| `hotkeys` | array | 热键声明（触发二选一：`method` 走 `plugin.call`，`window` 开窗） |
| `providesModels` | array | `{id, capability, backend, path, quant?, languages?, minVramGb?}`；`path` 仅允许相对 `models-root`（或 `./` 插件内相对），validator 拒绝绝对路径与 `..` |
| `backend` | `{kind: "process"|"external"}` | `process` = 内核进程型 ensurer 直管（`plugins/<backend>/` 脚本 + stdio 就绪协议）；缺省 `external` |
| `nativeLibs` | array | `{path, sha256?, optional?, note?}`；发布期 sha256 必填，optional 例外可写 `"skip"` 且须 `note` |
| `conversions` | array | 转化域边声明；内核登记时聚合建图（`octctl graph` 可查看） |
| `requiresCapabilities` | string[] | 能力依赖（只写能力维度如 `translate`/`ocr`/`stt`/`tts`，不写 model id） |
| `settingsSchema` | object | 设置表单（F 面板按其渲染；只写 schema 声明字段；JSON Schema `properties` 或 flat map 均可） |
| `defaults` | object | 插件缺省设置 |
| `load_mode` | `always` / `prewarm` / `lazy` / `disabled` | 加载策略 |
| `concurrency` | object | 能力维度并发上限声明，如 `{"translate":2}`；缺省 1 |
| `startup` / `heartbeat` / `recycle` / `resilience` / `limits` | object | 生命周期参数（兼容 1.0 字段，v2 schema 保留） |
| `triggers` | object | lazy 拉起条件：命令名 / UI 页 id / 文件后缀 / 事件关键字 |

`providesModels[].path` 解析顺序见 `kernel/internal/models`：`modelsRoot` 优先级为
`config/user-settings.json` 的 `modelsRoot` > 环境变量 `OCT_MODELS_ROOT` >
`<root>/models/` > `state/models-root.map.json` 历史映射。**禁止在插件或内核里写绝对路径。**

## 3. 权限声明与 gate（§13.2 / §13.3）

八位权限枚举（manifest `permissions` 只能取下列值，未声明的位调用必拒）：

| 权限位 | 强制接线 gate 方法 | 说明 |
| --- | --- | --- |
| `file_read` | `gate.file_read`、`gate.file_exists` | 读文件（`offset/limit` 分页，单次上限 8MB；`encoding:"base64"` 可无损读二进制） |
| `file_write` | `gate.file_write` | 写文件（`offset:0` 截断重写，`>0` 仅等于当前文件大小时追加续写；`encoding:"base64"` 可写二进制） |
| `execute_command` | `gate.execute_command` | 内核代生进程（不经 shell，默认 15s 超时，纳入 Job 树） |
| `spawn_process` | `gate.spawn` | 常驻/派生进程（无默认超时，`timeout_ms` 可选） |
| `network` | `gate.net_request` | 唯一联网通道；参数 `{url, method?, headers?, body?, encoding?, useSecret?, timeout_ms?}` |
| `local_model` | `gate.model_acquire` / `gate.model_release` / `gate.model_ensure` / `gate.model_list` | 模型登记表读写与 ensurer 获取/释放 |
| `screen` | `gate.capture_screen` | 截屏请求（宿主 `desktopCapturer` 执行后回内核） |
| `mic` | `gate.capture_audio` | 音频采集（当前内核回复 `-32601` 方法不存在，M5 挂起） |

- **权限授予**：manifest 只做声明；运行时默认 deny，需在权限面显式授权
  （`state/perms.json` 的 `grants`，或内核 RPC `perms.authorize`）。越权调用返回权限错误
  （`-32005` / `E_PERM_DENIED`），同时写入审计（正例放行、负例拒绝均有审计记录）。
- **高危位**：`execute_command` / `spawn_process` 在 `perms.Gate.IsHighRisk` 中标记，
  由宿主 UI 二次确认并在审计 detail 中注明。
- **密钥（§13.3）**：插件不接触凭据明文。`gate.net_request` 的 `useSecret:"KEY"` 由内核从
  `state/secrets.json` 中该插件分桶取值并注入 `Authorization: Bearer <secret>`；
  `{{secret:KEY}}` 占位符**仅在 `gate.execute_command`/`gate.spawn`（同源 `runProcGate`）的
  `command` / `args` 字段**展开，其余参数不展开；缺凭据返回 `E_PLUGIN_STATE`。
  写入密钥用 `octctl secret set <pluginId> <KEY>`（值从 stdin 或 `--value`），不要在源码、
  manifest、日志、settings 中保存明文。插件审计只落键名，不落明文。
- **网络面**：`gate.net_request` 除 `network` 位外还受 `net`/`profiles.<name>.net` 约束
  （离线默认；需要联网的 profile 必须显式开启，例如 `proxy` 的 `profiles.online`、
  `media-convert` 的 m3u8 下载同口径）。

Go SDK 用法示例（`g, _ := ch.Gate()` 后）：

```go
// 读文件（file_read）
_, _ = ch.ReadFile(ctx, `C:\path\a.txt`)
// 执行命令（execute_command；密钥占位由内核展开）
_, _ = ch.Exec(ctx, []string{"lark-cli", "--token", "{{secret:CHECKIN_TOKEN}}"}, 15000)
// 联网（network；useSecret 由内核代签）
_, _ = ch.NetRequest(ctx, map[string]any{
    "url": "https://example.com/api", "method": "GET", "useSecret": "CHECKIN_TOKEN",
})
```

Node/Python 插件经同一 SDK 协议通道调用同名 `gate.*` 方法（`sdk/node`、`sdk/python`），
不存在私有通道；禁止自行 `net`/`os.exec` 绕过 gate。

## 4. octctl 全子命令

`octctl` 版本：`superware/octctl 2.0.0+dev`（`--version`）。exit code：`0` 成功 /
`1` error 级发现或执行失败 / `2` 用法错误。

| 子命令 | 用法（`--json` 均为机器可读输出） |
| --- | --- |
| `init` | `octctl init <id> [--dir <目录>] [--kind app\|tool] [--type node\|python] [--name <展示名>] [--force] [--json]`（缺省 `--type node --kind app`） |
| `validate` | `octctl validate <manifest.json\|插件目录>... [--json] [--release]`；或 `octctl validate --batch <plugins-root> [--json] [--release]`（跨插件 id/combo 查重） |
| `dev` | `octctl dev <插件目录> [--octd <路径>] [--root <目录>] [--call <method>] [--params <json>] [--watch] [--timeout 30s] [--keep] [--json]` |
| `pack` | `octctl pack <插件目录> [-o 输出.octx] [--json]`（输出含 `manifestSha256`、`packageSha256`） |
| `pack-all` | `octctl pack-all <plugins-root> [--out-dir build/dist] [--json]` |
| `graph` | `octctl graph <plugins-root> [--mermaid] [--path from,to]`（转化域图） |
| `migrate` | `octctl migrate <1.0-plugin-dir> [-o <输出目录>] [--kind app\|tool\|overlay] [--force] [--json]` |
| `secret set` | `octctl secret set <pluginId> <key> [--value <值>] [--root <根目录>]`（缺省从 stdin 读一行） |
| `secret list` | `octctl secret list [<pluginId>] [--root <根目录>] [--json]`（只列键名） |
| `secret rm` | `octctl secret rm <pluginId> <key> [--root <根目录>]` |

`just` 对等入口：`just validate-all`、`just validate <manifest>...`、`just pack <id>`、
`just pack-all`、`just dev-build`（期间会调用 `octctl` 同源校验/构建设施）。

## 5. harness 写法（test/harness）

harness 是真实 octd + 插件进程 + WS RPC 的集成测试（`package harness`，构建标签无；
`just test-contract` = `go test ./test/harness -count=1 -timeout 600s`）。

- **前置**：先在仓库根执行 `just dev-build`（M5 纪律：跑 harness 前必先 dev-build；
  CI contract job 亦先 `just dev-build`）。
- **套路**（参考 `test/harness/batch3_cases_test.go` 等）：
  1. `root := t.TempDir()`；
  2. 装配插件到 root：`assembleGoPlugin(t, root, "插件id", exeName)`（Go 插件；
     `exeName` 是 `TestMain` 构建的测试二进制），Python provider 用
     `assemblePyProvider(t, root, id)`；
  3. 写权限授予：`grantPerms(t, root, map[string][]string{"插件id": {"file_read"}})`；
  4. `inst := startOctd(t, root, "normal", map[string]string{"OCT_ENSURER_STUB": "1"})`；
  5. 用 `inst.client.call(id, "内核方法", params, timeout)` 发起调用（`plugin.list`、
     `plugin.call`、`registry.call`、`registry.models.acquire`、`capture.*` 等），断言
     响应 `result` 或错误码（`envelope.Error.Code`）；
  6. 需要审计/事件时用 `waitAudit` / `waitAuditOnce` / `scanJSONL` 等待落盘后再断言。
- **约束**：每个插件至少 2 个用例（正例 + 负例/边界）；**禁止 `t.Skip` 空跑判据**，
  禁止用环境变量开关跳过；机器态敏感用例（`TestColdStartP50`）不得改预算/减样本。
  权限拒绝用例需同时断言错误码与审计记录（正负例各留痕）。
- 新增插件须同步：`justfile` 的 `dev-build` 目标里加入该插件的构建/拷贝步骤；
  `plugins/<id>/manifest.json` 的 `entry` 与 `build/plugins/<id>/<entry>` 存在；
  `octctl validate ... --release` PASS。新增 `plugins/<id>/` 插件时不要改
  `plugins/capability-gateway`（gateway 保持零改动，除非裁决）。

## 6. 行数门禁与 kernelpurity

- **§12.1 行数门禁**：`tools/uicheck` 的 `line-limit` 检查 `ui/**` 与 `kernel/**` 每个
  文件 **<500 行**（测试文件 `_test.go` / `*.test.ts(x)` 与生成物 `generated/**` 通用豁免；
  当前白名单 `lineLimitAllow` 为空）。`just ui-check` 是 7 项 UI 静态检查的单一入口：
  browser-window 唯一工厂、CSP 精确、行数、sections 派生一致、色值/字号令牌、三 token
  分置、图标集一致；CI 用 `just ui-check` 要求 7/7 通过。
- **内核纯净度 `just kernelpurity`**（`tools/kernelpurity`，对应 PROBLEMS 211）扫描
  `kernel/**/*.go`（非 `_test.go`）两条规则：
  - `KP001`：字符串字面量不得精确等于 `plugins/*/manifest.json` 的插件 id——插件身份
    只能来自 manifest 声明（`backend.kind` / `providesModels` 等），内核不写插件特化；
  - `KP002`：禁止绝对路径字面量（`C:\…`、`D:/…`、`/home/…`、`/Users/…`、UNC），
    权重与工具路径必须经 `models-root` / provider 解析。
  例外需在同行或上一行写 `// purity:allow <理由>`；文件级白名单在
  `tools/kernelpurity/main.go` 的 `allowFiles`（当前为空）。CI 要求 0 违规。
- 其他门禁：`just gen` 后 `git diff --exit-code` 零漂移；`just test-perms` 权限接线表
  PASS；`just sdk-check` 三语言 SDK 对齐 PASS；`just build`（vet + compile + race test）
  PASS。
