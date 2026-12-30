# SuperWare 2.0 用户指南（M5）

> 适用版本：2.0.x（版本号来自仓库根 `VERSION`，由 CI 注入全部二进制与宿主）。
> 本文所有命令默认在 Windows PowerShell、仓库根目录执行；`build\bin\octctl.exe` 由
> `go build -o build\bin\octctl.exe ./kernel/cmd/octctl` 生成（未入库）。

## 1. 安装与首次启动

### 1.1 安装包来源

安装包由 CI `release` workflow 的 `package` job 产出（artifact：`superware-installer`、
`superware-portable`，不自动发布到 GitHub Release），或本机执行：

```powershell
just dist
```

产物在 `build\dist\host\`：`SuperWare-Setup-<version>.exe`（NSIS 安装器）与
`SuperWare-Portable-<version>.exe`（便携版，单 exe 自解压运行）。安装器默认按当前用户
安装到 `%LOCALAPPDATA%\Programs\SuperWare\`（可改路径），不需要管理员权限；安装目录内
主程序为 `OctPluginsHost.exe`（开始菜单/桌面快捷方式名 `SuperWare`）。

### 1.2 未签名安装包与 SmartScreen

当前安装包**未做代码签名**（见 `docs/PROBLEMS.md` 签名 deferral）。首次运行可能弹出
Windows「已保护你的电脑」SmartScreen 蓝色提示：

1. 点击「更多信息」；
2. 点击「仍要运行」。

这是未签名程序的预期现象，不是安装失败。核验下载完整性请对照 CI artifact 的 SHA256
（`GET /repos/yuxuan1123/SuperWare/actions/artifacts` 的 `digest` 字段）。

### 1.3 首次启动

宿主进程 `SuperWare.exe` 启动时拉起随包内核 `resources/octd/octd.exe`（单实例锁：
重复启动会聚焦已有窗口）。启动成功后：

- 主窗标题显示 SuperWare 与版本号；
- 左侧栏列出插件（`kind=app` 的 15 个 app 类插件，含 M6 D1 迁入的 `netwatch`；`tool` 类插件在「设置 → 插件内部设置」的对应分组；overlay 类插件见第 4 节；合计 28 首方插件）；
- 设置（12 个面板）：依赖源 / 全局策略 / 单插件策略 / 排序·默认页 / 插件列表 /
  插件内部设置 / 插件依赖 / 已安装库 / 共享函数 / 插件健康 / 外部地址·内存 / 热键；
- 顶栏右侧有「最小化到托盘」按钮；托盘菜单含显示主窗 / 最近插件 / 退出；点击主窗关闭
  按钮将停止内核并退出宿主；
- 数据目录（`<root>`）：安装态为安装目录下的 `resources`（由安装包携带）；开发态为仓库
  根目录（`just octd` 默认 `--root .`）。安装包自带 `resources/kernel/octd.exe`、
  `resources/plugins/`、`resources/resources/`；其余运行期目录（`config/`、`state/`、
  `data/`、`logs/`、可选 `models/`）由内核在 `<root>` 下按需创建，目录布局见设计文档 §4。

### 1.4 便携版、状态目录与更新检查（M6）

- **便携版（`SuperWare-Portable-2.0.0.exe`）**：解压后运行；宿主识别便携形态（`PORTABLE_EXECUTABLE_DIR`
  或 `OCT_PORTABLE=1`）后以 `--state-root` 指向程序目录下 `state/`，内核把 `state/`、`cache/`、
  插件数据、日志与 `config/user-settings.json` 全部落 `<stateRoot>`，安装目录 `resources/` 只读；
  不写 `resources/state`。卸载/删除程序目录即清空状态，便于 U 盘携带。
- **安装版**：状态落 `<root>/state`（`<root>` 为 `resources`，内核与宿主共用 `config.StateDir` 解析）。
- **更新检查（C3）**：仅提示不下载不安装。默认关闭（设置项「更新清单地址」/ `updateManifestUrl`
  默认为空，零网络请求）；配置后可用 `OCT_UPDATE_URL` 覆盖，宿主启动时与 IPC `update:check`
  向清单地址发起 3s 超时 GET，校验 `schema=superware-update/1` 并比较版本；有更新只发
  `update.available` 事件 + 日志，源不可达/超时离线不阻塞启动。
- **`publish/manifest.json` 口径**：仓库内提交的 `publish/manifest.json` 是**生成快照**（由
  `just manifest` 基于本机 `build/dist/host` 实测产物生成，供字段/工具回归参考）。**发版以
  release workflow 打包 job 在 CI 上用该次实际产物重新生成并随 artifact 上传的那份为准**；
  不得声称 committed 快照里的 `sha256`/`size` 与 CI 产物一致（构建环境/时间戳导致差异）。

> 开发态直接运行宿主（需要先构建插件、内核与 UI）：
>
> ```powershell
> pnpm -C ui install --frozen-lockfile
> just dev-build
> just octd
> just ui-build
> pnpm -C ui exec electron out/main/index.js
> ```
>
> `just dist` / `just dev-build` 等前置要求见 `docs/PLUGIN-DEV.md`。

## 2. 插件管理

### 2.1 设置面板 E「插件列表」

打开设置 → 插件列表，可看到所有已登记插件（名称 / 版本 / 状态）、执行：

- **安装插件…**：选择**插件目录**（目录内必须含 `manifest.json`；主进程递归计算
  `manifest.json` 的 SHA256，调用内核 `plugin.import {path, contentSha256}`，包内多一层
  解压以能定位 manifest）。**当前 UI 的安装选择器只支持目录，不支持直接选 `.octx`
  文件**；`.octx` 导入请使用 2.2 的内核 RPC。
- **启动 / 停止**：`plugin.start` / `plugin.stop`。
- **卸载**：`plugin.remove`（默认保留插件数据，响应中带 `data:"preserve"`）。

### 2.2 `.octx` 导入、回滚与权限四方法（内核 RPC）

`.octx` 是 2.0 分发包格式（详见 `docs/SPEC-OCTX.md`），用 `octctl pack` 生成
（文件名按 `<id>-<version>.octx`，`version` 取该插件 `manifest.json` 的 `version`，
`translate` 当前为 `2.0.0`）：

```powershell
go build -o build\bin\octctl.exe ./kernel/cmd/octctl
build\bin\octctl.exe pack build\plugins\translate -o build\tmp-pack\translate-2.0.0.octx --json
```

上面命令输出 JSON 含 `pluginId`、`version`、`manifestSha256` 与 `packageSha256`
（`translate` 2.0.0 实测 `manifestSha256=fc0dc5fad38d1cfa3897b93cc3c6784d296af253a6a295e2a25d7315416c26ed`、
`packageSha256=39d7de92762e446951f8f98c9f196be150586a2c6f5d4280658ef73e4d747c7b`）。`.octx` 导入、`plugin.rollback`、
`perms.list / perms.audit / perms.authorize / perms.revoke` 四个权限方法均已在内核实现在
WS RPC（`kernel/internal/ipc`），**宿主 UI 尚无对应按钮/面板**（仅在 DevTools/外部 RPC
可见），可用下面的 `rpc.mjs` 脚本对独立 octd 调用（Node 22+ 内置 `WebSocket`）：

```js
// rpc.mjs：保存到仓库根；用法 node rpc.mjs <root> [<method> [@params.json]]...
// 例：node rpc.mjs build perms.list
//     node rpc.mjs build plugin.import @import.json perms.list
import { spawn } from 'node:child_process'
import { readFileSync } from 'node:fs'

const argv = process.argv.slice(2)
const root = argv.shift() ?? '.'
const calls = []
for (let i = 0; i < argv.length; i++) {
  const method = argv[i]
  const next = argv[i + 1]
  let params = {}
  if (next !== undefined && next.startsWith('@')) {
    params = JSON.parse(readFileSync(next.slice(1), 'utf8'))
    i++
  }
  calls.push({ method, params })
}
if (calls.length === 0) calls.push({ method: 'kernel.version', params: {} })

const child = spawn('build/kernel/octd.exe', ['--root', root], { stdio: ['ignore', 'pipe', 'inherit'] })
let buf = ''
child.stdout.on('data', (d) => {
  buf += d
  let i
  while ((i = buf.indexOf('\n')) >= 0) {
    const line = buf.slice(0, i).trim()
    buf = buf.slice(i + 1)
    if (!line.includes('"auth"')) continue
    const { auth } = JSON.parse(line)
    const ws = new WebSocket(`ws://127.0.0.1:${auth.port}/ws?token=${auth.token}`)
    let id = 0
    let failed = false
    ws.onopen = () => {
      ws.send(JSON.stringify({ jsonrpc: '2.0', method: 'kernel.hello', params: { client: 'octplugin-host', token: auth.token } }))
      const send = () => {
        if (id >= calls.length) {
          ws.close()
          child.kill()
          process.exit(failed ? 1 : 0)
          return
        }
        const call = calls[id]
        ws.send(JSON.stringify({ jsonrpc: '2.0', id: id + 1, method: call.method, params: call.params }))
      }
      ws.onmessage = (ev) => {
        const msg = JSON.parse(String(ev.data))
        if (msg.id === id + 1) {
          console.log(`[${calls[id].method}]`)
          console.log(JSON.stringify(msg.error ? { error: msg.error } : { result: msg.result }, null, 2))
          if (msg.error) failed = true
          id++
          send()
        }
      }
      send()
    }
    ws.onerror = (e) => { console.error('ws error', e?.message ?? e); child.kill(); process.exit(1) }
    return
  }
})
setTimeout(() => { console.error('octd auth 超时'); child.kill(); process.exit(1) }, 30000)
```

导入 `.octx`（文件名按 `<id>-<version>.octx`，`version` 取 manifest 的 `version`；
`contentSha256` = 包内 `manifest.json` 的 SHA256，即 `pack --json` 的 `manifestSha256`；
`packageSha256` 可选、给出时必须等于整个 `.octx` 文件的 SHA256）：

```powershell
'{"path":"build/tmp-pack/translate-2.0.0.octx","contentSha256":"<manifestSha256>","packageSha256":"<packageSha256>"}' |
  Set-Content -Encoding ascii build\tmp-import.json
node rpc.mjs build plugin.import @build/tmp-import.json perms.list
```

预期：`plugin.import` 的 `result` 为
`{pluginId:"translate",state:"registered",version:"2.0.0"}`；随后 `perms.list` 返回数组
`[{pluginId,declared:[...],granted:[...]}]`（新装 `granted:[]`，需显式 authorize）。

回滚到上一版本（同一 octd 进程内先导入新版本，再回滚；`registry` 保留旧版本目录）：

```powershell
'{"pluginId":"translate"}' | Set-Content -Encoding ascii build\tmp-rollback.json
node rpc.mjs build plugin.rollback @build\tmp-rollback.json
```

预期：`plugin.rollback` 的 `result` 为 `{pluginId,state,version,rolledBack:true}`（`version`
为回滚到的目标版本）；若该插件没有上一版本，返回错误 `-32602`（`E_INVALID_PARAMS`，
`data.diag:"E_INVALID_PARAMS"`，消息如「插件 translate 无可用历史版本（至少需一次覆盖安装）」）；
未登记插件才是 `E_PLUGIN_MISSING`。

权限四方法（参数均为普通对象）：

| 方法 | 参数 | 说明 |
| --- | --- | --- |
| `perms.list` | `{}` | 返回数组 `[{pluginId,declared:[...],granted:[...]}]`（声明与授权状态） |
| `perms.audit` | `{"pluginId":"translate"}` | 列出审计记录；`pluginId` 可省略表示全部 |
| `perms.authorize` | `{"pluginId":"translate","permission":"file_read"}` | 授予权限（必须在该插件 manifest 声明内） |
| `perms.revoke` | `{"pluginId":"translate","permission":"file_read"}` | 撤销权限 |

```powershell
node rpc.mjs build perms.list
'{"pluginId":"translate"}' | Set-Content -Encoding ascii build\tmp-audit.json
node rpc.mjs build perms.audit @build\tmp-audit.json
'{"pluginId":"translate","permission":"file_read"}' | Set-Content -Encoding ascii build\tmp-auth.json
node rpc.mjs build perms.authorize @build\tmp-auth.json perms.revoke @build\tmp-auth.json
```

> 说明：`perms.*` 未加入宿主渲染层的 `RPC_WHITELIST`（UI 只允许调用 19 个既有方法），
> 因此只能通过上述内核 WS RPC 或 harness 调用；宿主内「无凭据设置面板入口」已登记为
> deferral（见 `docs/PROBLEMS.md` 末尾未验/deferral 清单）。

## 3. 密钥库（§13.3）

密钥库落 `<root>/state/secrets.json`（文件权限按平台尽力收紧），**非 Windows 上降级为
base64（`alg:"plain"`，仅开发/测试口径，已在 PROBLEMS 登记）**；Windows 上使用 DPAPI
加密每条值（`alg:"dpapi"`）。`secret set` 的 `--value` 可显式传值，缺省从 stdin 读一行
（避免明文进命令行历史/进程表）。
`octctl secret` 子命令操作当前目录下的默认根（`--root` 可指定 root）：

```powershell
# 写入（值从 stdin 读取，避免出现在命令行历史/进程表；示例 root 用 build/tmp-secret 避免污染）
'my-secret-value' | build\bin\octctl.exe secret set proxy controllerToken --root build\tmp-secret
# 列名（只显示键名与是否已设置，不打印明文）
build\bin\octctl.exe secret list --root build\tmp-secret
# 删除（键不存在返回错误）
build\bin\octctl.exe secret rm proxy controllerToken --root build\tmp-secret
```

插件侧使用密钥有两条路径，**明文不写源码/配置、不进日志/审计**：

1. `gate.net_request` 的 `useSecret` 字段：`{"url":"...","method":"GET","useSecret":"<KEY>"}`
   ——内核在该插件自己的密钥桶中取值并注入 `Authorization: Bearer <secret>`；缺凭据返回
   `E_PLUGIN_STATE`，不伪造成功。插件拿不到明文。
2. 模板占位符 `{{secret:KEY}}`：在 `gate.execute_command`（实现同源的 `gate.spawn` 共用）
   中**仅展开 `command` / `args` 两个字段**；其余参数不展开。展开由内核完成，审计与错误
   信息只记录键名（如 `{{secret:KEY}}`），不回显明文。

插件内**不要**把密钥写进 `manifest.json`、`config/` 或日志。密钥操作每次从磁盘读取最新
`state/secrets.json`（`octctl secret set` 在 octd 运行期间写入也可立即生效，无需重启内核）。

## 4. 模型 provider 与降级链

M5 落地的模型 provider（`kernel` 内 `ProcessEnsurer`，stub 默认开启）：

| 模型 id | provider 插件 | 能力 | 权重目录（相对 modelsRoot） |
| --- | --- | --- | --- |
| `hy_mt-v2` | hy-mt-server | translate（链首） | `hy-mt/Hy-MT2-1.8B-q4_k_m.gguf`（仅占位，真实推理未实现） |
| `opusMT-zh-en` / `opusMT-en-zh` | opus-mt-server | translate（降级链） | `opusMT/opus-mt-zh-en-ct2` / `opusMT/opus-mt-en-zh-ct2` |
| `SenseVoiceSmall` | sherpa-onnx | stt | `sherpa-onnx/sherpa-onnx-sense-voice-zh-en-ja-ko-yue-int8-2024-07-17` |
| `kokoro` | sherpa-onnx | tts（默认音色 zf_xiaobei / id 45） | `sherpa-onnx/kokoro-multi-lang-v1_0` |
| `MOSS-TTS-Nano-100M-ONNX` | moss-tts-onnx | tts | `moss/MOSS-TTS-Nano-100M-ONNX`（codec：`moss/MOSS-Audio-Tokenizer-Nano-ONNX`） |

降级链（能力网关 `invoke`，`translate`）：`hy_mt-v2` → `opusMT-zh-en` → `opusMT-en-zh`
（按 `translate/manifest.json` 的 `providesModels` 顺序；`fallbacks` 必须写具体模型 id，
写 `"opusMT"` 这类前缀会静默断链，已按精确 id 修正）。

**模型根目录 `modelsRoot` 的设置（重要）**：设置面板 K「外部地址与内存」当前是
**内存过渡面**（保存仅写主进程内存、不持久化、不下发内核，`docs/PROBLEMS.md` 已登记）。
真正生效的方式按优先级：

1. 内核 RPC `config.set {"key":"modelsRoot","value":"D:\\models"}` —— 写入
   `<root>/config/user-settings.json`（唯一人工可写配置）；
2. 环境变量 `OCT_MODELS_ROOT`（优先级：config 的 `modelsRoot` > 环境变量 >
   `<root>/models/` > 历史映射）；
3. `<root>/models/` 默认目录；
4. `state/models-root.map.json` 历史迁移映射。

默认（stub 模式）`OCT_ENSURER_STUB` 非 `"0"`：模型 provider 只校验声明、不加载权重、
不加载第三方 Python 依赖；ensurer 启动脚本时默认用 `uv run --no-project python`
（`kernel/internal/resources/ensurer_entry.go` 的 `pythonCmd`），真实模式需要
`OCT_ENSURER_STUB=0` + 已装依赖的 Python 解释器（`OCTRUN_PYTHON` 指向解释器；
`OCTRUN_UV` 可替换 uv 路径）。

### 4.1 真实推理复验步骤（仅在支持 AVX2 的机器上做）

> **硬性禁令：本机（Westmere/SSE4.2，无 AVX/AVX2/AVX512F）与 CI 一律禁止真实加载
> Hy-MT2 权重。** 另：hy-mt-server 当前真实推理尚未实现（返回 `E_MODEL_NOT_READY`），
> 见 `docs/PROBLEMS.md`；真实复验只覆盖 opus-mt-server / sherpa-onnx / moss-tts-onnx。
> 不要在没有 AVX2 的机器上设 `OCT_ENSURER_STUB=0`，进程会因缺少指令集崩溃。

**前置条件**：

- Windows x64 且 CPU 支持 AVX2（`wmic cpu get name`、或任务管理器「性能 → CPU」/ CPU-Z
  确认指令集含 AVX2；若本机安全策略禁用 wmic 则用后两者）；
- 权重目录按上表放入 modelsRoot（opusMT 的 ct2 目录含 `model.bin`、`source.spm`、
  `target.spm`、`shared_vocabulary.json`；sherpa 目录含 `model.onnx`/`tokens.txt`/`espeak-ng-data`；
  moss 目录含 `config.json`/`model.onnx` 等）；
- 解释器已装依赖：`ctranslate2`、`sentencepiece`、`sherpa_onnx`、`onnxruntime`、
  `soundfile`、`numpy`（PyPI 分发名 `sherpa-onnx`、`onnxruntime`、`soundfile` 等）。
- 真实推理依赖获取路径采用**短期方案（a）**：用户自备虚拟环境，文档给创建命令，内核不
  做联网下载；中期方案（b）「接 runtime 依赖 provider」已登记为 M6 deferral
  （见 `docs/PROBLEMS.md`）。均不在段 H 增加联网下载逻辑。

**步骤（PowerShell，仓库根）**：

```powershell
# 1) 创建用户自备 venv 并安装依赖（需联网；任选 uv 或 python -m venv）
uv venv D:\superware-venv
uv pip install --python D:\superware-venv\Scripts\python.exe ctranslate2 sentencepiece sherpa-onnx onnxruntime soundfile numpy
# 期望：命令结束无报错；D:\superware-venv\Scripts\python.exe 存在
```

```powershell
# 2) 先构建 octctl（首次使用）并校验 provider；再配置权重目录并设为真实模式
go build -o build\bin\octctl.exe ./kernel/cmd/octctl
build\bin\octctl.exe validate build\plugins\opus-mt-server\manifest.json --release
# 期望：validate PASS
$env:OCT_ENSURER_STUB = '0'
$env:OCTRUN_PYTHON = 'D:\superware-venv\Scripts\python.exe'
$env:OCT_MODELS_ROOT = 'D:\superware-models'
New-Item -ItemType Directory -Force -Path build\tmp-real | Out-Null
```

```powershell
# 3) 调用 registry.call（rpc.mjs 见 2.2 节；含中文的 JSON 必须写 UTF-8 无 BOM，
#    不要用 Set-Content -Encoding ascii 或 -Encoding utf8（PS5.1 会分别写 '?' 或 BOM））
$p = Join-Path $PWD 'build\tmp-opus.json'
$j = '{"name":"opus-mt-server.convert","params":{"text":"你好世界","from":"zh","to":"en"}}'
[IO.File]::WriteAllText($p, $j, [Text.UTF8Encoding]::new($false))
node rpc.mjs build registry.call @build\tmp-opus.json
# 期望：返回 result 中 text 为非空英文译文（不再是 stub 的 "OPUS:" 前缀、stub:false），
#       modelId="opusMT-zh-en"，modelSource="acquired"
```

```powershell
# 4) sherpa-onnx：STT 与 TTS（准备任意 16k 单声道 wav 到 build\tmp-real\sample.wav）
$p = Join-Path $PWD 'build\tmp-stt.json'
$j = '{"name":"sherpa-onnx.stt","params":{"input":"build/tmp-real/sample.wav","language":"zh"}}'
[IO.File]::WriteAllText($p, $j, [Text.UTF8Encoding]::new($false))
node rpc.mjs build registry.call @build\tmp-stt.json
# 期望：result.text 为非空识别文本，stub:false，modelId="SenseVoiceSmall"

$p = Join-Path $PWD 'build\tmp-tts.json'
$j = '{"name":"sherpa-onnx.tts","params":{"text":"你好世界","output":"build/tmp-real/kokoro.wav"}}'
[IO.File]::WriteAllText($p, $j, [Text.UTF8Encoding]::new($false))
node rpc.mjs build registry.call @build\tmp-tts.json
# 期望：result.text 存在、sampleRate=24000、stub:false；build\tmp-real\kokoro.wav 为
#       24kHz 单声道 16bit 非空 WAV
```

```powershell
# 5) moss-tts-onnx：TTS（上述环境变量保持）
$p = Join-Path $PWD 'build\tmp-moss.json'
$j = '{"name":"moss-tts-onnx.tts","params":{"text":"第一句。第二句。","output":"build/tmp-real/moss.wav"}}'
[IO.File]::WriteAllText($p, $j, [Text.UTF8Encoding]::new($false))
node rpc.mjs build registry.call @build\tmp-moss.json
# 期望：result.chunks>=1、sampleRate=48000、channels=2、stub:false；
#       build\tmp-real\moss.wav 为非空 48kHz 立体声 WAV
```

```powershell
# 6) 负例：权重缺失时 acquire 应报 E_MODEL_NOT_READY 且不崩溃
$env:OCT_MODELS_ROOT = 'D:\empty-models'
'{"modelId":"opusMT-zh-en"}' | Set-Content -Encoding ascii build\tmp-acq.json
node rpc.mjs build registry.models.acquire @build\tmp-acq.json
# 期望：error.code=-32019（E_MODEL_NOT_READY），消息含「权重缺失」；octd 保持存活
```

复验结束务必清掉环境变量 `Remove-Item Env:OCT_ENSURER_STUB, Env:OCTRUN_PYTHON, Env:OCT_MODELS_ROOT`。

## 5. 故障排查

| 症状 | 原因 | 处理 |
| --- | --- | --- |
| 安装时 SmartScreen 蓝屏提示「未知发布者」 | 安装包未签名（deferral） | 更多信息 → 仍要运行；对照 CI artifact SHA256 |
| 启动后提示 `E_MODEL_NOT_READY` / 「模型未就绪」 | 权重目录不对、modelsRoot 未生效、真实模式未装依赖（`OCTRUN_PYTHON` 未指向 venv）、或 hy-mt 真实推理未实现 | 用 `config.set {"key":"modelsRoot",...}` 或 `OCT_MODELS_ROOT` 设权重根；本机保持 `OCT_ENSURER_STUB=1`（默认 stub）；检查 `build/plugins/<id>/manifest.json` 的 entry 存在 |
| 日志/响应中文乱码，或 `invalid character` / `cp1252` 编码错误 | 旧 1.0 Python 后端在 Windows 默认 cp1252 stdio 输出非 UTF-8 中文；2.0 内核已注入 `PYTHONUTF8=1`/`PYTHONIOENCODING=utf-8` 且各 provider `_force_utf8()` 重配 stdio；手动起脚本时未带这些环境变量会复现 | 宿主内无需处理；手工运行 Python 插件前 `set PYTHONUTF8=1`；检查 `OCTRUN_PYTHON` 指向的 venv 是否可用、`python -c "import sys;print(sys.stdout.encoding)"` 应为 `utf-8` |
| 插件状态 `crashed` / 无法启动 | 可执行文件与架构不符、被杀软拦截、manifest entry 与 build 产物不一致、原生 `.node` 加载失败 | 看 `<root>/logs/`；重跑 `just dev-build`；`octctl validate build/plugins/<id> --release` 排查 |
| 侧栏看不到某插件 | 该插件 `kind=tool`（只在设置 → 插件内部设置中出现）或 `state=stopped` | 设置 → 插件列表启动；设置 → 插件内部设置查看 tool |
| `napi_rs_tool` 调用被拒 `-32005` | 未授权 `execute_command` / `file_read`，或未声明 | 在 manifest 声明并在权限面授权；拒绝与放行都会写审计（`perms.audit` / 插件健康） |
| `proxy` 无法联网 / 下载 mihomo 失败 | 离线默认（`net=false`），未启用显式联网 profile | 在插件设置中配置 `profiles.online` 允许的 host/端口；Mihomo 控制器凭据用密钥库 `octctl secret set proxy CONTROLLER_SECRET`（键名对应配置 `controllerSecretKey`，默认 `CONTROLLER_SECRET`），不要写明文 |
| `oim` 提示 broker 断连 | oimd（librime）或 mock broker 未就绪 / TCP 端口未监听 | 仅回环 `127.0.0.1`；检查 broker 状态与事件 `oim.event`；无真实 TSF 环境以 mock broker 语义测试为准（未验项） |
| `sbom` 生成失败 | `pnpm` 不可用、`ui/node_modules` 缺失，或 Go 模块缓存缺 `.mod` | `pnpm -C ui install --frozen-lockfile`；`go mod download`；见 `docs/SBOM.md` |
| 本机全量 harness `TestColdStartP50` 失败 | 本机瞬时调度/杀软扫描等机器态抖动（预算 100ms 不改） | 以 CI contract 绿为准；本机记录样本到 `docs/ACCEPTANCE-M5.md` / `docs/PROBLEMS.md` |

## 6. M6 宿主复验步骤（A1 overlay 真鼠标选区 / A2 凭据面板 / A3 CDP 冒烟）

本节命令可直接复制（PowerShell 5.1，仓库根执行）。自动化冒烟零第三方依赖（Node 22+ 内置 WebSocket/fetch；Windows 窗口样式经 PowerShell + User32）。

### 6.1 一键自动化冒烟（A1/A2/A3 回归）

```powershell
# 前置构建 + 28 插件 staged root + Electron 宿主 CDP 验证
# （just host-smoke = just octd + just dev-build + just ui-build + node 脚本）
just host-smoke
# 期望：7 行 PASS，退出码 0，最后一行「证据 JSON: build/h-logs/m6-smoke.json」
#   PASS staging 28 首方插件 + kernel + resources
#   PASS host 启动 + CDP 连接
#   PASS kernel 连接就绪（status.connected）
#   PASS plugin.list = 28（app 15 / tool 11 / overlay 2）
#   PASS 设置面板 M「凭据」可开启（13 导航项）
#   PASS E1 凭据 RPC set→list(仅键名)→remove + 明文不回显/不落盘
#   PASS A1 overlay open→begin→(穿透关闭)→select→result→(穿透恢复)→reset
# 证据 JSON（ignored）：build/h-logs/m6-smoke.json
# 等价手写命令：node tools\host-smoke\cdp-smoke.mjs --out build\h-logs\m6-smoke.json
```

说明：脚本默认在 `build\tmp-host-root-m6` 装配 28 个首方插件（不含示例 `oct.hello-go`）并复制 `resources/` 与 `build/kernel/octd.exe`，随机端口启动 Electron，结束后清理（`--keep` 可保留 staged root）。

环境坑（M6 停点 7 红项 R1）：脚本在派生 Electron 宿主前会显式剔除子进程环境里的 `ELECTRON_RUN_AS_NODE`。若在带该变量（=1）的终端（如 VS Code 集成终端）里直接运行 `just host-smoke`，不剔除时 Electron 会按纯 Node 模式运行、不暴露 CDP，冒烟全败；脚本已处理，无需手工 `unset`/`$env:ELECTRON_RUN_AS_NODE=$null`。复验命令（带坑环境也必须 7/7）：

```powershell
$env:ELECTRON_RUN_AS_NODE='1'; just host-smoke
# 期望：7 行 PASS，退出码 0（脚本子进程环境已剔除该变量）
```

### 6.2 A1 真实鼠标拖拽框选（人工项；自动化只验证窗口穿透状态切换）

```powershell
# 自动化用例全绿后，脚本会重新进入选区交互态并暂停等待真实拖拽
node tools\host-smoke\cdp-smoke.mjs --manual
# 期望（人工观察）：
# 1) 出现全屏透明置顶浮层「翻译选区」，提示“拖拽框选要翻译的区域”；
#    此时鼠标可落窗（窗口无 WS_EX_TRANSPARENT/穿透关闭）。
# 2) 用真实鼠标左键拖拽 >4px：出现选区矩形；松开后浮层进入结果面板
#    （“已框选区域（等待采集/翻译结果）”或译文），并立即恢复固定穿透
#    （桌面其他窗口可正常点击；窗口重新带 WS_EX_LAYERED|WS_EX_TRANSPARENT）。
# 3) 按回车结束并关闭宿主（脚本清理 Electron/octd 进程）。
```

### 6.3 A2 宿主凭据面板（E1）

```powershell
# 自动：just host-smoke 已覆盖设置→凭据面板可开启、host.secrets.set/list/remove 与明文零泄露扫描。
# 人工（可选）：启动宿主后进入 设置 → 凭据：
# 1) 列表显示键名 + 是否已设置（不显示值）；
# 2) 填插件 ID / 键名 / 值（password 输入框）→ 点「设置」：提示“已保存…（值不回显）”，输入框清空；
# 3) 点「删除」后该行消失；
# 4) 检查 <root>\state\logs\host-audit.jsonl 与内核日志：只出现 pluginId/key，不出现明文值。
```

### 6.4 A3 保留人工项（不冒充自动化 PASS）

```powershell
# 跨屏真实取色（需多显示器/真实鼠标落点；pick.start/stop 自动化已验）：
#   启动宿主 → plugin.call colorpicker pick.start → 在目标屏移动/左键取色/双击右键或 Esc 退出，
#   确认放大镜跟随与颜色历史正确。
# 真实锁屏（会锁定当前桌面；自动化仅验 dryRun）：
#   先在可恢复会话备好解锁密码/远程恢复手段 → plugin.call screenlock lock {} →
#   确认真锁屏窗出现且密码解锁恢复。
# 多窗口 z 序视觉层级：多开子窗/浮层确认置顶与遮挡符合预期。
```

### 6.5 外部环境验收脚本（M6 D2，`tools/env-check`）

```powershell
just env-check
# 等价：node tools\env-check\main.mjs all
#   子命令：251 / 242 / 243 / 244 / 255 / all（--json 机器可读）
# 规则：环境满足 → 跑验收 PASS/FAIL；环境缺失 → 显式 SKIP 并打印缺什么（不静默通过）；
#       255 只打印人工步骤，状态 MANUAL 不冒充 PASS。
# 退出码分层：0 = 无 FAIL/无 SKIP；1 = 有 FAIL；2 = 无 FAIL 但有 SKIP。
# 本机典型结果（无 AVX2/无自备权重/无 venv、无 oimd/TSF、无 mihomo、无真实 .node）：
#   251/242/243/244 = SKIP（打印缺项），255 = MANUAL，exit=2。
```
