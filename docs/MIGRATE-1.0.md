# 1.0 → 2.0 插件迁移指南（M5）

> 适用对象：从 SuperWare/OctPlugins 1.0 迁移到 2.0 的插件包。迁移工具：
> `octctl migrate`（`kernel/cmd/octctl/cmd_migrate.go`），**只做 manifest/目录的结构迁移**
> （拷贝目录 + 改写 `manifest.json` + 跑 `validate --release`），**不做插件业务代码/协议
> 适配，不做用户数据搬迁**。源目录只读，输出只写到 `-o` 指定的目录。

## 1. 用法

```powershell
# 先在仓库根构建 octctl（或直接用 go run ./kernel/cmd/octctl）
go build -o build\bin\octctl.exe ./kernel/cmd/octctl

# 1.0 插件目录只读，迁移只写 -o 输出目录（不修改源目录）
build\bin\octctl.exe migrate <1.0插件目录> -o build\tmp-mig\<id> --force
# 或省略 -o：默认输出到当前目录 ./<id>-2.0
# 选项：--kind app|tool|overlay 覆盖推断；--json 机器可读；--force 覆盖已存在的非空输出
```

行为要点（与代码一致）：

- 源目录与 `-o` 解析为绝对路径后**不得相同**（相同直接报错，保护 1.0 源目录）；
- 拷贝源目录树时跳过 `.git`、`__pycache__`、`.pytest_cache` 与 `.pyc/.pyo`；
- 输出目录已存在且非空时必须加 `--force`，否则报错退出（exit 1）；
- 写出新的 `manifest.json` 后立即执行 `validate --release`：有 error 级发现则 exit 1，
  但迁移产物仍保留在 `-o` 供人工修正；0 error 则 PASS（exit 0）。

本机自测（结构迁移可运行，但 fixture 只有 manifest、没有入口二进制，因此 release 校验
会报 `entry 文件不存在` 而 exit 1——这是预期行为，说明保留产物供补文件）：

```powershell
build\bin\octctl.exe migrate kernel\cmd\octctl\testdata\legacy\colorpicker -o build\tmp-mig\colorpicker --force
# 期望：输出 注: ... + ERROR ... entry ...（exit 1）；build\tmp-mig\colorpicker\manifest.json
#       已是 schemaVersion=2 结构
```

## 2. 1.0 → 2.0 映射表

| 1.0 字段 / 形态 | 2.0 处理 | 说明 / 需人工确认点 |
| --- | --- | --- |
| 缺 `schemaVersion` | 写 `schemaVersion: 2` | 必填 |
| 缺 `minHostVersion` | 补 `minHostVersion: "2.0.0"` | 2.0 宿主最低版本校验 |
| `type`（`Go`/`Node`/`Python` 混合大小写） | 归一化小写；`golang` → `go` | 内核按 `go/node/python` 归一 |
| 缺 `kind` | 有 `ui` → `app`，否则 → `tool` | 推断不确定时用 `--kind` 显式覆盖 |
| `kind` 已有 | 保留 | `overlay` 只用于置顶子窗插件 |
| `dependencies`（1.0 专有） | **移除**；2.0 用 `codeDeps`（§8.2） | 若为 Python 且无 `codeDeps` 且有非空 `dependencies`，由 `requirements.txt` 合成 `codeDeps`，**须人工核对版本约束** |
| `permissions` | 过滤为 §13.2 八位（`file_read`/`file_write`/`network`/`execute_command`/`local_model`/`spawn_process`/`screen`/`mic`），去重 | 1.0 的 `state` 无对应位→移除（插件数据区改由 `OCT_PLUGIN_DATA` 提供，§5.5）；未知权限位移除并在 notes 列出 |
| `profiles.<name>` | 过滤为 2.0 schema 字段；缺 `entry` 时取顶层 `entry` | 多 profile 的入口差异须人工确认 |
| `nativeLibs[]` | 过滤 1.0 专有字段（如 `default`） | 发布期 `sha256` 必填；optional 例外用 `"skip"` + `note`；原生库文件与哈希须人工核对 |
| `providesModels[].path`（1.0 绝对路径） | 转成相对 `models-root` 路径 | **须人工核对 `modelsRoot`** 与实际权重位置；`..` 越界/盘符绝对路径在 2.0 validator 拒绝 |
| `providesModels[]` 其余字段 | 过滤 1.0 专有字段（如 `sizeBytes`、`license`、`qualityTier` 等不在 v2 schema 的字段） | 迁移 notes 会列出丢弃项；2.0 禁止模型声明里带绝对路径 |
| `commands[]` / `params[]` | 按 2.0 schema 过滤字段 | 确认上下文注入 `needs` 仍有效 |
| `hotkeys[]` / `window` | 按 2.0 schema 过滤字段 | 旧热键若指向旧内部路由需复核 |
| `ui` / `ui.sandbox` | 按 2.0 schema 过滤字段 | 子窗承载方式见设计 §12.3 |
| `externalDependencies`、`conversions`、`functions` | 按 2.0 schema 过滤数组元素字段 | outtool 引用与新转化域图边（`octctl graph` 可验证） |
| 其余顶层未知/1.0 专有字段 | 丢弃，并在迁移 notes 列出 | 需人工确认是否有 2.0 替代字段 |

## 3. 28 个 1.0 插件的结论（28/28）

旧 1.0 仓库 `plugins/` 共 28 个插件目录。M5 收口结论（与 `docs/ACCEPTANCE-M5.md`
矩阵一致）：

- **27 个已迁入/覆盖 2.0 规格并入库 `plugins/`**（按设计 §16，逐插件 harness ≥2 用例）：
  `browser`、`capability-gateway`、`colorpicker`、`colorpicker_overlay`、`conversion`、
  `data-convert`、`doc-convert`、`hardware`、`hashcheck`、`home`、`hy-mt-server`、
  `image-convert`、`mdeditor`、`media-convert`、`moss-tts-onnx`、`napi_rs_tool`、`oim`、
  `opus-mt-server`、`proxy`、`rapidocr-onnx`、`screenlock`、`seat-query`、`sherpa-onnx`、
  `sync`、`translate`、`translate_overlay`、`tree`。
- **1 个 M6 D1 迁入（28 插件矩阵）**：`netwatch`——M5 裁定延后（PROBLEMS 257），M6 D1
  以 `octctl migrate` 产物为基线迁入 `plugins/netwatch`（manifest v2：schemaVersion 2 / kind=app /
  type=node / entry=main.js / permissions=[]（如实声明：未走 gate.net_request，探测经子进程） /
  commands=["/net"] / functions 5 项 /
  load_mode=always / ui.bridgeMethods=["plugin.call"]）；协议重接官方 SDK（`require('./oct-sdk')`，
  零协议帧；`sdk.register` + `channel.emit('netwatch.event')` 断连/恢复事件），并修复启动期
  自动探测与 `set_gateway` 的竞态（configEpoch）。harness 用例 ≥2：`TestNetwatchEventsList`
  与 `TestNetwatchDisconnectEvent`（真实进程；192.0.2.1 断连事件 + `netwatch.event down` 广播）。

因此 28/28 全部迁入 2.0 插件矩阵（27 个 M5 + `netwatch` M6 D1），无延后、无悬空项；
`just dev-build` 默认产出 28 个首方插件，release 打包 Volume gate 断言 `plugins=28`。

## 4. 需人工确认项清单（迁移后逐条核对）

1. **入口与产物**：`entry` 相对插件根且文件存在（Go 为 Windows `.exe` 预编译产物；
   Node/Python 为对应脚本与伴随文件）；`validate --release` 0 error 0 warning。
2. **模型权重路径**：`providesModels[].path` 已转为相对路径（或 `./` 插件内相对），
   与用户实际 `modelsRoot` 布局一致；真实权重加载仍需在支持对应指令集的机器上验证。
3. **Python 依赖**：由 `requirements.txt` 合成的 `codeDeps` 版本约束需人工确认；真实模式
   依赖安装走用户自备 venv + `OCTRUN_PYTHON`（见 `docs/USER-GUIDE.md` §4.1）。
4. **原生库**：`nativeLibs[].path` 与 `sha256`（发布期强制；`optional` 例外需 `skip`+`note`）。
5. **权限面**：被移除的 `state`/未知权限位是否有业务依赖；2.0 改为 `OCT_PLUGIN_DATA`
   插件数据目录；联网插件需按 2.0 `net`/`profiles` 语义显式开启。
6. **业务/协议适配**：结构迁移不等于功能可用——1.0 的 RPC 方法、UI 桥、gateway 调用需按
   2.0 SDK/协议重接（仓库中 28 个已迁移插件的实现即参考）。
7. **热键/命令/UI 字段**：迁移过滤掉的旧字段若影响功能，需按 2.0 schema 补齐。
8. **数据迁移**：`octctl migrate` 不搬用户数据（`state/data/config` 等旧目录需用户自行
   备份/按插件迁移）。
