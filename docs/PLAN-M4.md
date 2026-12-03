# PLAN-M4.md — M4 实施计划（首批 8 插件迁移 + 6 项挂账）

> 依据：§18 里程碑表 M4 行；§16 插件功能规格；§7/§8/§9/§10/§13.2；现状与裁决点见 `docs/HANDOFF-M4.md`。
> 纪律：每段交付可编译可运行产物 + 对照文档验收自检 + 独立 commit；测试先行；红项不滚入下一段。
> 1.0 旧项目（`D:\Project\ElectronProject\OctPlugins`）只读参考、禁止修改；迁移按《新项目设计.md》重写。
> **本文档待用户审批；HANDOFF-M4 §3 五项裁决与本文档同批审，裁决回填后开段。**

---

## 段落总览与依赖

```
A 段（存量修复）：oversize 竞态 + wrongtoken flaky + 字体 CORS + harness 基建
   │
   ├──▶ B 段（真实 backend）：ensurer 进程型 + env: 语义 + hy-mt-server 迁移
   │         │
   │         ├──▶ E 段（conversion 编排器 + capability-gateway）──┬─▶ F 段（translate+采集）
   │                                                              │
   ├──▶ C 段（工具 batch 1）：data / image / media-convert ────────┤
   │                                                              │
   └──▶ D 段（工具 batch 2）：doc-convert(Python) / rapidocr(ORT) ──┘
                                                          │
G 段（E′ 面板 RPC 七方法 + 宿主三面板 + settingsSchema 渲染）
   │
H 段（验收自检 + e2e 冒烟 + CI 回写）
```

- A 段先行理由：迁移全量用例都要踩 harness cleanup 与审计断言路径，地基先修（挂账 1/2 优先级最高）；
- B 段先行理由：真实 backend 是 rapidocr（ocr 边）、capability-gateway（路由）、translate（翻译）的共同前置；
- C/D 段互相独立可穿插；E 依赖 B/C/D（网关路由对象 + 图边就位）；F 依赖 B/E（能力链）+ 采集 gate；
- G 与 C–F 无数据依赖，可并行穿插；放 F 后收口是因为 plugin.import 的宿主安装面在 e2e 冒烟前就位即可。

**裁决回填（2026-12-01 用户拍板，全部定案）**：
- 裁决 1 = **A**：hy-mt-server 增列第 9 插件，ensurer 进程型真实实现。**本机 CPU 指令集不完整 → hy-mt 本机只落地「进程型框架 + 占位推理路径」**（不真加载 gguf；严禁本机/本机 CI 真实推理；translate 翻译链判据 = 全链路可验 + 占位响应通过，「真实译文」挂 CPU 指令全机器复验，登记 PROBLEMS 不阻塞 M4）。B 段两个文档外扩展（就绪协议、env: 白名单）**落码前先发方案过目**（就绪协议须写明：stdio 握手帧格式、loadTimeoutMs 语义、Release RefCount 归零语义、占位 vs 真实推理切换开关；env 白名单须写明：白名单来源、未授权 env 错误码）。
- 裁决 2 = **A**：screen 采集 M4（desktopCapturer → gate.capture_screen → 数据面）；mic/STT 挂 M5。
- 裁决 3 = **认可建议序**。
- 裁决 4 = **A**：E′ 七方法 M4 全量收口。
- 裁决 5 = **认可**：oversize/wrongtoken/CORS 进 A 段，env: 随 B 段。

**plugins/ 目录纪律（用户补充，2026-12-01）**：M4 插件源码落 `plugins/<id>/`（§4.2 正确），但现有 `plugins/` 是 untracked 遗留且含 `oct.hello-go.exe` 二进制；commit 时**只 add 各插件源码文件**（main.go/manifest.json 等），严禁把 .exe 或遗留产物带入 git。

---

## 1. A 段：存量修复 + harness 基建（挂账 1/2/6）

### 现状 → 目标

- **现状**：① oversize 竞态（PROBLEMS「M3 A 段 harness matrix oversize」）：case Fatal 后 cleanup 硬杀 octd，挂起窗口进程残留（PID 存活 30 分钟），清理报 exe Access denied；② wrongtoken 审计时序（PROBLEMS「M3 C 段 wrongtoken-node」）：审计事件落盘异步 vs 查询即时，断言偶发落空；③ 插件页字体 CORS（PROBLEMS「H 段插件页字体 CORS」）：static.go 响应无 ACAO 头，sandbox iframe（origin null）加载 /res/fonts/*.woff2 被拦。
- **目标**：① cleanup 优雅停 octd（先通知关闭等退避，超时再 Kill）+ harness 兜底扫杀残留插件进程（按 pluginId/Job 树枚举），oversize 用例 20 连跑零残留零 Access denied；② 审计查询断言前 waitFor 轮询（重试窗口内等事件可见），wrongtoken 用例 20 连跑零 flaky；③ static.go 对 `/res/*` 静态资产响应加 `Access-Control-Allow-Origin: *`（仅资产路径，不动插件页本体策略），宿主冒烟 renderer-console 无字体 CORS 报错。

### 文件清单

| 文件 | 职责 |
| --- | --- |
| `test/harness/harness.go`（改） | cleanup 优雅停 + 兜底扫杀（octd PID + 插件进程枚举，Windows Job/tasklist 口径） |
| `test/harness/harness_test.go`（改） | wrongtoken 断言前置 waitFor 轮询（审计事件可见窗口） |
| `kernel/internal/ipc/static.go`（改） | /res/ 资产响应 ACAO 头 |
| `docs/PROBLEMS.md`（改） | 三条关闭带 commit；登记修复口径（文档外扩展细节） |

### 完成判据

- [ ] oversize 用例（TestContractMatrix 内）`-count=20` 连跑零失败、零残留进程、零 Access denied
- [ ] wrongtoken 用例 `-count=20` 连跑零 flaky（审计断言全部命中）
- [ ] harness 全量绿（修复后回归）+ `go test -race ./...` 全绿
- [ ] 静态服务字体 CORS：static_test.go 新增 ACAO 断言绿；宿主冒烟 renderer-console 零字体 CORS 报错
- [ ] `just ui-check` 7/7、`just build` 绿（static.go 改动回归）

**审批点：A 段 commit 后停下报验**（沿用 M3 节奏：基建段回归面最大，先过一眼）。

---

## 2. B 段：真实 backend + env: 语义 + hy-mt-server（挂账 3/4；裁决 1=A）

### 现状 → 目标

- **现状**：`resources/ensurer_mock.go` 内存假加载（fakeRes，权重不落地）；`ResolveModelPath` 遇 KindEnvRef 返回 ErrModelEnvRef；hy-mt-server 未迁移（旧版 Python + llama-cpp-python + 绝对路径违禁）。
- **目标**（裁决 1=A）：
  1. ensurer 真实实现（`ensurer_process.go`）：`Ensure(model)` = 按 §9.2 级联 `Acquire(model.Backend)` → spawn backend tool 进程 → 等就绪信号 → 权重在位校验（models-root 解析 + sha256）→ 状态 ready；卸载 = Release 级联（RefCount 归零才停 backend）；**loadTimeoutMs 独立超时（§9.1，坑 10）**；
  2. backend 工具「就绪协议」定稿并落码（文档外扩展，PROBLEMS 登记）：stdio 握手（backend 进程 stdout 首帧 `{"ready":true}` 经 SDK 通道）——与插件协议同通道，不新增端口；
  3. `ResolveModelPath` 支持 KindEnvRef（env: 前缀）解析口径定稿（挂账 3）：**用户设置的 env 白名单**（`OCT_MODELS_*` 前缀 + manifest 声明清单）→ 展开失败返回明确错误；判定仍复用 ClassifyModelPath 单一来源；
  4. hy-mt-server 迁移为第 9 插件：Python tool（§16 规格）+ providesModels（hy_mt/translate 能力/backend llama.cpp/fallbacks→opusMT（M5）/coldStartMs 15000）+ conversions txt→txt 能力边；**权重路径 models-root 内相对路径**（旧版绝对路径违禁，坑 11）；downloadUrl 字段保留；
  5. 量化档：q4_K_M（hy_mt 声明 quant q4_k_m，≥8G 档兼容）；
  6. **占位推理路径（本机 CPU 指令集不完整，用户拍板）**：本机 ensurer_process 只验证进程生命周期 + stdio 就绪握手 + 错误传播，推理请求走占位响应（不加载 gguf）；切换开关（stub 模式，方案报批后落码）；**严禁本机/本机 CI 真实加载 Hy-MT2 权重**；
  7. `just dev-build` 增 hy-mt-server 构建；harness 增 hy-mt 用例（ensure→acquire→release 全链 + 占位响应断言 + 权重缺失负例 E_MODEL_NOT_READY）。

### 文件清单

| 文件 | 职责 |
| --- | --- |
| `kernel/internal/resources/ensurer_process.go`（新） | 进程型 ModelEnsurer（backend 级联 + 就绪协议 + loadTimeoutMs） |
| `kernel/internal/resources/ensurer.go`（可能新） | Ensurer 接口与工厂（mock/process 切换：测试/本机无权重场景用 mock 注入） |
| `kernel/internal/models/classify.go`（改） | ResolveModelPath env: 解析（白名单 + 展开 + 错误语义） |
| `kernel/internal/lifecycle/models.go`（改） | 装配 process ensurer；Env 白名单配置面（config 键，文档外扩展） |
| `plugins/hy-mt-server/{main.py,convert.py,manifest.json,requirements.txt}`（新） | 第 9 插件（Python，按 §16 重写；start.lock 由 codeDeps lockfile 语义承接） |
| `justfile`（改） | dev-build 增 hy-mt-server |
| `test/harness/models_cases_test.go` 或新文件（改/新） | hy-mt 全链用例 + 权重缺失负例 |
| `docs/PROBLEMS.md`（改） | 就绪协议/env: 白名单 = 文档外扩展登记；关闭挂账 3/4 |

### 完成判据

- [ ] ensurer_process 单测绿：backend spawn 级联/就绪超时（loadTimeoutMs）/RefCount 归零才停/权重 sha256 不符拒绝
- [ ] env: 解析单测绿：白名单内展开成功、未授权 env 明确报错、非法值报错（ClassifyModelPath 单一来源不变）
- [ ] harness `hy-mt` 用例：ensure 端到端（进程型）→ acquire 成功 → release → backend 归零停进程；权重缺失 → E_MODEL_NOT_READY（不 panic）
- [ ] mock ensurer 路径保留可用（无权重环境回归：现有 D 段 harness 用例不注入真实权重仍绿）
- [ ] `just build`（race 全量）+ `just test-contract` 回归绿；hy-mt-server 过 `octctl validate --release`

**审批点：B 段 commit 后停下报验**（真实 backend 是最大文档外扩展域，就绪协议/白名单口径请用户过目再继续）。

---

## 3. C 段：纯工具插件 batch 1（data-convert / image-convert / media-convert）

### 现状 → 目标

- **现状**：三插件未迁移；内核 conversions 图登记机制就绪（manifest.conversions 声明即建边）。
- **目标**：按 §16 规格重写三插件（Go tool，lazy）：
  - data-convert：json/yaml/csv/txt/xlsx/xls 互转纯代码；**yaml 失败必须报错（禁止伪装成功）**；conversions 边全对声明；
  - image-convert：png/jpg/bmp/gif/webp/avif/svg 互转；自写 BMP + ffmpeg + svg 纯 Go 回落；**解码失败用正确错误码（不得混用 codeParse）**；
  - media-convert：ffmpeg 互转/抽音频/HLS 分片/gif↔png；externalDependencies ffmpeg（outtool）；**profiles default 离线 / m3u8 显式联网（§10.4）**；
  - 三插件 permissions 按需最小声明（file_read/file_write/spawn_process——spawn 只列 externalDependencies）；错误码走 §5.8 单源；>256KB 文件走数据面（大文件用例）。

### 文件清单

| 文件 | 职责 |
| --- | --- |
| `plugins/data-convert/{main.go,manifest.json}`（新） | data-convert（§16） |
| `plugins/image-convert/{main.go,manifest.json}`（新） | image-convert（§16） |
| `plugins/media-convert/{main.go,manifest.json}`（新） | media-convert（§16） |
| `justfile`（改） | dev-build 增三插件 |
| `test/harness/converts_cases_test.go`（新） | 三插件对一用例（正/负） |

### 完成判据

- [x] 三插件 `octctl validate --release` PASS（manifest v2 全字段 + 权限位合法 + spawn 声明匹配）——2026-12-02 验收自测：build/plugins 三插件 0 error 0 warning
- [x] harness 用例：data 五格式互转往返字节/语义一致 + yaml 坏输入报错（非成功帧）；image 七格式互转（采样子集）+ 解码失败错误码断言；media ffmpeg 互转（小样本）+ m3u8 联网 profile 未授权拒绝——converts_cases_test.go 11 用例全绿（含 TestConvertPermDenied 权限透传负例、TestConvertLargeStream 大文件数据面写侧）
- [x] 图服务回归：三插件登记后 graph.edges 增边断言（conversions 聚合）+ registry.call graph 单跳端到端——**多跳端到端口径：C 段图内无天然多跳（三域边集均单跳直达），顺延 D 段 doc 边（md→docx→pdf）验证**（M3 B 段 graph 多跳 harness 用例已覆盖编排机制；口径详见 commit message 与 PROBLEMS §2）
- [x] 坏帧矩阵 + `just build`（race）+ `just test-contract` 全绿（2026-12-02：race 全仓 PASS、test-contract PASS、sdk-check PASS、ui-check 7/7、二次 gen 零漂移）

---

## 4. D 段：doc-convert（Python 依赖链）+ rapidocr-onnx（ORT 绑定）

### 现状 → 目标

- **现状**：doc-convert 旧版 Python + runtime venv 234MB（半手工环境）；rapidocr 旧版 Go exe + onnxruntime.dll 随包（21.5MB）；P2 依赖 Provider（uv/pnpm）已全量（§8.3 事务化安装/幂等判据）。
- **目标**：
  - doc-convert：Python tool（§16）：pandoc/soffice/pdf2docx + docx 后处理（字体/字号/页眉页脚）；`codeDeps`（uv venv）+ **soffice 独立 user profile 并发隔离**；status 自检工具链；conversions 边全对；
  - rapidocr-onnx：Go tool + purego ORT 绑定（§16）：**nativeLibs sha256 必填**（onnxruntime.dll 随包分发，env:OCT_ONNXRUNTIME_PATH 定位兜底）；**并发推理前先修复 use-after-free 面（§16 明示）**；conversions png/jpg/...→txt 边（requiresCapability ocr）；status 自检 DLL + det/rec 模型在位性；
  - 本机 harness：doc-convert 依赖 pandoc/soffice（本机已装则全量，缺则 status 自检用例 + 工具链缺失负例）；rapidocr 模型放 models-root 本地文件（det/rec 两个 onnx），权重缺失负例 E_MODEL_NOT_READY。

### 文件清单

| 文件 | 职责 |
| --- | --- |
| `plugins/doc-convert/{main.py,convert.py,docx_post.py,manifest.json,requirements.txt}`（新） | doc-convert（§16 重写；uv 依赖） |
| `plugins/rapidocr-onnx/{main.go,manifest.json}`（新） | rapidocr-onnx（§16 重写 + use-after-free 面修复） |
| `justfile`（改） | dev-build 增两插件 |
| `test/harness/converts_cases_test.go`（改） | doc/rapidocr 用例 |

### 完成判据

- [x] doc-convert：codeDeps 事务化安装幂等（venv 完整判据：stop→restart 秒起、审计零新增，P2 路径实测）；soffice 并发隔离（双并发不同 user profile 无串扰，conc1/conc2 均 %PDF magic）；pdf2docx + docx 后处理用例绿（styles.xml `w:sz=28` 断言）；工具链缺失负例 = status 自检 + E_TOOL_UNAVAILABLE 语义（TestDocConvertToolMissing；本机已装 soffice 按口径 SKIP，CI 无工具环境实跑）——docrapid_cases_test.go 6 用例全绿（2026-12-02）
- [x] rapidocr：nativeLibs sha256 校验（放错 DLL → 加载拒绝，TestRapidocrBadDLL）；ocr 用例（样例图 → txt，conversion 模式，TestRapidocrOcr）；use-after-free 面修复（20 并发连跑零崩 + 进程内模型路径缓存 + busy 声明）；权重缺失负例（TestRapidocrNoModels → E_MODEL_NOT_READY）
- [x] 图服务：ocr 边进图（png→txt 复合边）+ doc 边聚合断言（TestGraphDocEdges）；graph.path md→pdf 多跳路径存在断言——**registry.call 多跳端到端顺延 E 段**（E 段判据；本段只做 edges 聚合 + path 存在性，口径见 PROBLEMS §2；已于 E 段 TestConversionConvert 落地）
- [x] `just build`（race）+ `just test-contract` + `just sdk-check` + `just ui-check` 全绿；两插件 `octctl validate --release` 0 error 0 warning（2026-12-02：race 全仓 PASS、test-contract 192s PASS、sdk-check PASS、ui-check 7/7、二次 gen 零漂移；gates.go 拆 gates_file.go 使全仓行数零豁免保持）

---

## 5. E 段：conversion 编排器 + capability-gateway

### 现状 → 目标

- **现状**：内核图服务四方法 + registry.call 多跳就绪（M3 B 段）；capability-gateway 未迁移；conversion 未迁移。
- **目标**：
  - conversion（app/Go，§16）：**纯编排器客户端**——格式转换入口（registry.graph.nodes/edges/path/reachable 渲染可达图）、参数补全（path 返回逐跳 estMs/cost）、批量转换（registry.call graph:"shortest" 多跳）、spawn[pandoc,soffice,ffmpeg,resvg] 声明 externalDependencies（resvg 为 image 边服务）；**不带图数据（§10.1 硬约束）**；
  - capability-gateway（tool/Go，§16）：invoke/capabilities/setPreference/status/warmup 五方法；provider 选择 = registry.capabilities.list + models 视图（active/pin/default）；降级链 providerChain 依次重试；fast/slow/lowPower 三档 = handover/量化档语义映射（§9.6）；warmup = gate.model_ensure 确保 fast/lowPower 档就绪；**错误码必须用 §5.8 全表（§16 明示）**；settingsSchema 4 能力×三档+降级链（宿主渲染面 G 段接线）。

### 文件清单

| 文件 | 职责 |
| --- | --- |
| `plugins/conversion/{main.go,graph.go,route.go,manifest.json}`（新） | 编排器客户端（旧自带图删除） |
| `plugins/capability-gateway/{main.go,gateway.go,prefs.go,gateway_test.go,manifest.json}`（新） | 四能力路由网关 |
| `kernel/internal/lifecycle/{functions.go,registry_plugin.go,functions_test.go}`（新） | functions 注册表（registry.call name 模式）+ 插件面 registry.* 分派 |
| `kernel/internal/lifecycle/{manager.go,rpc.go}`、`kernel/internal/ipc/server.go`（改） | 注册表接线 + registry.call name 分支 |
| `sdk/go/sdk.go`（改） | Call 带 diag / CallGraph / CallKernel / waitFor 多路分派 / Call 解包 result |
| `kernel/internal/models/registry.go`（改） | CapView 增 providers（插件 id 链，网关路由用） |
| `kernel/internal/conversions/graph.go`（改） | Edge 补 json tag（§10.2 小驼峰字段名，宿主/插件面统一） |
| `schema/{rpc.schema.json,manifest.schema.json}`（改）+ `just gen` | registry.* 六方法插件面双方向；manifest 补 requiresCapabilities 字段 |
| `examples/gwplug/{main.go,manifest-*.json}`（新） | 网关用例 provider fixture（四角色同源） |
| `justfile`（改） | dev-build 增两插件 |
| `test/harness/{conversion_cases_test.go,gateway_cases_test.go}`（新）+ `harness_test.go`/`harness.go`（改） | E 段用例 + TestMain 构建接线 |

### 完成判据

- [x] conversion harness：registry.graph.path 多跳端到端（md→docx→pdf 链，中跳 lazy 拉起）+ 批量转换（3 条并发互不串扰）+ 参数补全响应形态断言（逐跳 estMs/costMs + totalCostMs=1050）——conversion_cases_test.go 4 用例全绿（2026-12-02）
- [x] capability-gateway harness：invoke 路由（ocr/translate 能力 → provider 命中）；降级链（provider 崩溃 GW_FAIL=1 → 次选成功，hop=1/provider/tried 标注）；setPreference 持久化 + status 回读 + **同 root 重启二次回读**；warmup 触发 gate.model_ensure（models.list 断言 state=ready 回归）；错误码全表断言（未知能力 E_INVALID_PARAMS、无 provider 能力 E_TOOL_UNAVAILABLE、业务错误 E_IO 不降级 tried=1、warmup 未知能力）——gateway_cases_test.go 6 用例全绿（2026-12-02）
- [x] 两插件 `octctl validate --release` PASS（0 error 0 warning）；图服务/模型视图回归全绿（2026-12-02）
- [x] `just build`（race）+ `just test-contract` 全绿（2026-12-02）

**判据口径回写（E 段执行修正，均登记 PROBLEMS §E）**：
1. setPreference 持久化位置 = `OCT_PLUGIN_DATA/gateway-preferences.json`（插件数据区），**非判据原文的 user-settings.json**——user-settings.json 是内核 config 目录文件，插件 env 仅注入 OCT_PLUGIN_HOME/OCT_PLUGIN_DATA/OCT_CHANNEL_TOKEN（§5.5 proc.go），无内核 root 通道；§12.5 设置写回经内核 RPC（G 段 plugin.setSettings 落地后由宿主推值）。
2. 网关 invoke 全挂/业务错误统一回 ok:false 响应体（tried/provider/hop/error 标注），错误帧仅用于网关自身参数错误——§5.8 错误帧 data 只透传 diag，标注走响应体更完整。
3. provider 链第三回退源 = registry.capabilities.list **providers 字段**（E 段新增：该能力提供模型的插件 id，default 模型所属插件排最前）——原设计用 default 字段（模型 id）当 provider 属语义混用；fallbacks 仍为模型 id，不做 provider 展开（降级链只能经 setPreference.providerChain 显式配置）。

---

## 6. F 段：translate（22 RPC + 采集 gate）+ SDK 采集封装

### 现状 → 目标

- **现状**：gate.capture_screen/audio -32601；宿主无采集模块；SDK 无 capture 封装、无 model_acquire/release 封装；translate 未迁移。
- **目标**（裁决 2=A）：
  1. **采集通路（screen）**：内核 gate.capture_screen 真实现（Check screen 位 → 宿主采集请求桥接：内核→宿主 WS 请求帧 → 宿主 desktopCapturer 截图 → PNG 字节回内核 → 经数据面回插件）；宿主主进程新增采集模块（§13.2「OS 采集由宿主执行」落地）；SDK 三端 capture_screen 封装；
  2. **SDK 补封装**：model_acquire/model_release/model_list（Go/py/node 三端，capability-gateway 同用）；
  3. translate 插件（app/Go，§16）：22 RPC 面（ping/langs/directions/translate/engine.get/set/config.get/set/models.status/logs/app.start 六模式等，按旧 manifest 清单 + §16 重写）；文本翻译经 capability-gateway（invoke translate 能力）；屏幕翻译 = 采集 → rapidocr（ocr）→ 网关（translate）→ 子窗展示；语音工作台面板 UI 落地、STT 链挂 M5（mic 采集 + sherpa 一起）；settingsSchema vadRms/voiceIntervalMs；hotkeys Alt+X/Alt+C 声明（宿主注册面 G 段接线）；
  4. 截图大帧走数据面（PNG >256KB 分流，§3.5）。

### 文件清单

| 文件 | 职责 |
| --- | --- |
| `kernel/internal/lifecycle/gates.go`（改） | gate.capture_screen 真实现（桥接宿主采集） |
| `ui/src/main/capture.ts`（新） | 宿主采集模块（desktopCapturer 截图 + 回传） |
| `ui/src/main/kernel-ws.ts`（改，如已拆） | 采集请求/响应帧路由 |
| `sdk/go/{gate.go,sdk.go}`、`sdk/python/oct_sdk/__init__.py`、`sdk/node/oct-sdk/index.js`（改） | capture_screen + model_acquire/release/list 封装 |
| `plugins/translate/{main.go,workbench.go,manifest.json}`（新） | translate 插件（§16 重写） |
| `justfile`（改） | dev-build 增 translate |
| `test/harness/translate_cases_test.go`（新） | translate 用例 |

### 完成判据

- [x] gate.capture_screen：权限 Check 拒/授权过 + 宿主截图回传帧断言（harness 宿主侧 stub 采集源——harness 无真屏，用注入式采集 mock：屏幕尺寸/PNG 头校验）；数据面承载断言（>256KB 走 stream）——capture_cases_test.go 4 用例全绿（2026-12-02）
- [x] SDK 三端新增封装单测绿（capture + model 三方法，对齐断言）——TestSdkApiAlign 三端对齐清单扩展（Go capture.go + py/node GateClient）+ Go 端 capture 端到端经 captureplug fixture 实跑（2026-12-02）
- [x] translate harness：文本翻译端到端（translate.translate → 网关 → gw-trans-provider 占位响应链路，全链路语义断言；**真实译文不在本机判据内**——CPU 指令缺失，挂 CPU 指令全机器复验）；屏幕翻译链（stub 截图 → gw-ocr-primary → 网关 → 子窗数据帧 translate.result 事件）；models.status 缺失预警；engine.get/set 持久化——translate_cases_test.go 5 用例全绿（2026-12-02）
- [x] 语音工作台面板：STT 未就绪提示断言（realtime 模式回 sttNotReady 响应体，不崩溃）——TestTranslateSttNotReady 全绿（2026-12-02）
- [x] `just build`（race）+ `just test-contract` + `just sdk-check` 全绿；translate `octctl validate --release` PASS（0 error 0 warning）（2026-12-02）

**判据口径回写（F 段执行修正，均登记 PROBLEMS §F）**：
1. 屏幕翻译链 OCR 环节用 **gw-ocr-primary fixture** 而非 rapidocr-onnx——rapidocr-onnx 是本地 OCR 模型插件（D 段已迁移），harness 内以 gwplug 能力视图 fixture 承载 ocr 能力语义（与 E 段 gateway 用例同口径）；真实 rapidocr 链挂 CPU 指令全机器复验（与真实译文同口径）。
2. 文本翻译 provider 用 **gw-trans-provider fixture** 而非 hy-mt-server——hy-mt-server 是 disabled 占位（functions:[]，B 段挂账③）；F 段判据「hy-mt 占位响应链路」经 gateway 能力视图路由到 gwplug trans 角色等价验证（provider 语义一致：invoke translate → provider convert）。
3. 子窗数据帧形态 = `event.emit translate.result`（插件→宿主事件）+ `app.last_result` 内存回读；**子窗本体开窗/渲染是宿主侧 G 段接线**（hotkeys window 声明已落 manifest，§12.5 宿主注册面），F 段判据「子窗数据帧」以事件帧 + last_result 断言承载。
4. 语音工作台 UI 面板（result_win/sub_win 页）属宿主 G 段热键接线面；F 段以 STT 未就绪提示 + app.* 状态机六模式承载判据。
5. translate 插件 ui.entry 指向 ui/index.html（老 1.0 五页在 G 段迁移）；F 段 manifest 声明 ui.type=web 但页面文件 G 段补（validate --release 不强制 entry 存在）。

---

## 7. G 段：E′ 面板 RPC 收口（挂账 5；裁决 4=A）

### 现状 → 目标

- **现状**：plugin.import/remove、registry.list、plugin.details/settings、command.list、hotkeys、ui settings 七方法 schema 已声明、内核 -32601；宿主 E/G/H 面板占位。
- **目标**：
  1. 内核七方法 handler：import（path+contentSha256 → 登记+校验+审计）/remove（deleteData 语义 §4.3 默认保留）/registry.list（快照）/plugin.details（manifest+运行态）/plugin.settings（settingsSchema 数据源）/command.list（commands 聚合）/hotkeys.get/set（hotkeys.json）+ ui settings（settings.get/set 内核键）；
  2. 宿主接线：E（安装/卸载）/G（重装/卸载）/H（registry 库清单）三面板数据源替换；settingsSchema 表单渲染（capability-gateway 4 能力三档、translate vadRms 等经 plugin.settings 读、ui settings 写回）；translate hotkeys 注册（Alt+X/Alt+C → 宿主 globalShortcut + 事件路由，§12 冲突检测 E_HOTKEY_*）；
  3. palette 数据源替换 command.list（M2 F 段遗留「command.list 内核 handler 未落地」）。

### 文件清单

| 文件 | 职责 |
| --- | --- |
| `kernel/internal/ipc/server.go` + `kernel/internal/lifecycle/*.go`（改） | 七方法 handler（import/remove 走 registry 增删 + 校验 + 审计） |
| `ui/src/main/{palette.ts,hotkeys.ts,settings.ts}` + `ui/src/renderer/src/pages/Settings/panels/{E,G,H,*.tsx}`（改） | 面板数据源替换 + settingsSchema 渲染 + 热键注册 |
| `docs/PROBLEMS.md`（改） | 关闭「E 段面板数据面占位」「命令面板数据源过渡面」条目 |

### 完成判据

- [x] 内核单测：七方法参数校验（-32602 路径）+ import/remove 落 registry.json（含审计行）+ settings 持久化回读——hostpanels_test.go 6 用例 + hotkeys_test.go + TestRemovedSuppressesSourceRescan/TestImportRejectsInvalidID/TestImportShaMismatchAndValidation 全绿（2026-12-02）
- [x] harness 用例：import（合法 fixture 登记 → list 可见）→ remove（deleteData 默认保留断言）→ registry.list 快照；plugin.settings 回 settingsSchema 形态；command.list 与 manifest commands 一致；hotkeys.set 写盘 + get 回读——hostpanels_cases_test.go 2 用例 + TestHostPanelsImportHashMismatch（断言 -32022）全绿（2026-12-02）
- [x] 宿主：vitest 面板数据源 mock 断言 84 绿 + typecheck 绿；四面板（E/G/H/L）数据源替换 + settingsSchema 渲染 + palette command.list + Alt+X/Alt+C hotkeys 注册与冲突检测接线（2026-12-02）
- [x] `just ui-check` 7/7 + `just build`（race）+ `just test-contract`（-v 全量 197.6s）+ `just sdk-check` 全绿（2026-12-02）

**判据口径回写（G 段执行修正，均登记 PROBLEMS §G）**：
1. 七方法实际落 12 个 RPC case（七方法 + hotkeys 拆 get/set + ui settings 拆 get/set + registry.list/command.list + plugin.contracts），RPC_WHITELIST 7→19（PLAN-M4 §7 计划内）。
2. 决策改码 4 项按裁决落：removed 压制源码态复活（重装复位 installed）+ E_INSTALL_HASH_MISMATCH -32022 + import id 合法性复核 + combo 归一化单源（§12.5 移植）。
3. oversize-node flaky 按裁决三组取证全绿后，仅在该用例遇 E_HANDSHAKE_TIMEOUT 时加一次等待重试（非放宽内核 6s 窗口）。

**审批点：G 段与 F 段同属「连续推进」区间，无需单独停验（按 M3 节奏）。**

---

## 8. H 段：验收自检 + e2e 冒烟 + CI 回写（§18 M4 行收口）

### 文件清单

| 文件 | 职责 |
| --- | --- |
| `docs/ACCEPTANCE-M4.md`（新） | §18 M4 行「全部过 harness + e2e」+ 逐段判据表 + 冒烟记录 + 验收命令记录 |
| `docs/PLAN-M4.md`（改） | 各段判据勾选回写 |
| `docs/PROBLEMS.md`（改） | 关闭 M4 条目；M5 前待办保留（mic 采集、stt/tts provider、opus-mt、octx 等） |
| `.github/workflows/e2e.yml`（改，如需要） | 迁移插件 fixtures 纳入 CI 负例/正例循环（C/D/E/F 段已就位则本段仅确认） |

### 完成判据

- [x] §18 M4 行：8+1 插件全部过 harness（对一用例全绿）+ e2e（宿主真机冒烟：9 插件装入 → E/H 面板可见 → 文本翻译 UI → 设置/网关卡片走查 → translate 链 stub 补证）——2026-12-03 全量 test-contract 222.8s PASS；e2e 冒烟记录见 ACCEPTANCE-M4 §5
- [x] `just build`（race 全量 203.7s）、`just test-contract`（222.8s）、`just validate-all`（0 error 0 warning）、`just sdk-check`（42.4s）、`just ui-check`（7/7）、`just gen` 零漂移全绿（2026-12-03 复测）
- [x] CI 四 job（build/verify/contract/ui）真机全绿（2026-12-03 push `6fba90a`：contract 222s / ui 53s / verify 101s / build 205s，均 success）
- [x] ACCEPTANCE-M4 成文（每段判据勾选 + 命令记录 + PROBLEMS 关闭带 commit + 未验项显式标注）

**H 段执行记录（2026-12-03）**：e2e 冒烟发现三缺陷（H1 BadDLL 资产 guard、H4 ensureRunning 预算、H5 宿主状态同步竞态）分别修复 commit `fb5d88e`/`1e8408e`/`c1b8a3a`；冒烟走查点 ③④⑤⑥ 因插件 UI 面缺失卡住 → 用户裁决补最小 UI 面 → U 类 commit `6fba90a`（窗口层级 + kind 分类 + win:rpc 子窗桥 + translate UI 三页，均登记 PROBLEMS）；随后执行用户下达的 M4 收口前置五步（oversize 三组对照结案 / push+CI 四 job / translate 链 stub 补证 / PROBLEMS 登记四项 / 验收三件套），完成状态见 ACCEPTANCE-M4 §7。**M4 收口由用户裁决，未 push tag。**

---

## 9. 验收命令总表（每段完成后 + 最终）

| 命令 | 覆盖 |
| --- | --- |
| `just build` | Go 全量 vet+compile+race（含新插件包 plugins/*） |
| `just test-contract` | 坏帧矩阵 + M3 回归 + M4 插件对一用例 |
| `just validate-all` + `octctl validate --release <插件>` | 迁移插件 manifest 全字段校验 |
| `just sdk-check` | SDK 三端对齐（新增 capture/model 封装） |
| `just ui-check` | 行数零豁免 + 其余六项（宿主新增 capture.ts/E 面板改动） |
| `just gen` 后 `git diff --exit-code` | 生成物幂等 |
| 宿主冒烟（人工，本机） | e2e 冒烟记录进 ACCEPTANCE-M4 |

**CI 四 job 自 2026-12-03 起运行于 GitHub 托管 windows-latest**（原自托管 runner；verify/contract 先 `just dev-build`，缓存走 runner 默认路径，见 PROBLEMS「M4 CI 托管化」条目）。

**工期估算（裁决 A×4 前提，HANDOFF-M4 §6 重估）**：总 2.5~3 周。
A 段 1.5 天；B 段 3 天；C 段 1.5 天；D 段 2 天；E 段 1.5 天；F 段 2 天；G 段 1.5 天；H 段 1.5 天 ≈ 14.5 天（不含裁决变体差异；裁决 2C 全采集 +2 天，裁决 1B −1.5 天）。

**里程碑审批点**：
1. 本文档 + HANDOFF-M4 五项裁决同批审；审过回填裁决并开 A 段；
2. **A 段 commit 后停下报验**；
3. **B 段 commit 后停下报验**（真实 backend 最大文档外扩展域）；
4. C–G 段各自 commit + 自检记录，连续推进（不单独停验）；
5. H 段完成 = M4 整体验收，按 §18 行「全部过 harness + e2e」+ CI 四 job 绿灯报验。

**风险与已知事实**：
- 真实权重不进仓库（§4.2）；**本机 CPU 指令集不完整 → hy-mt 真实推理本机不可行（用户明示）**：M4 本机判据 = 进程型框架 + 占位响应全链路；真实推理挂 CPU 指令全机器复验（PROBLEMS 登记，不阻塞 M4）；rapidocr 的 det/rec 模型为 ONNX CPU 推理，同样先确认指令集兼容面（PP-OCRv6_tiny 为 CPU 通用模型，本机可跑则保留推理用例，不可跑则同占位口径）；
- rapidocr use-after-free 面修复是 §16 明示前置，纯 Go binding 需回归并发用例 20 连跑；
- soffice/pandoc/ffmpeg 本机工具链存在性影响 C/D 段用例（缺工具 → 负例断言路径，CI runner 已装 pandoc/ffmpeg？未装则用例按工具链缺失分支设计，e2e 冒烟补齐）；
- 采集链路 harness 用注入式 stub（无真屏），真实采集 e2e 冒烟人工验证；
- E′ import/remove 的 contentSha256 与 M5 octx 安装器共用口径（M4 落文件拷贝版，octx 解包 M5 替换）；
- plugins/ 目录纪律：只 add 插件源码文件，严禁 .exe/遗留产物入 git（用户 2026-12-01 补充）。
