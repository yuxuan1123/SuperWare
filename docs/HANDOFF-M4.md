# HANDOFF-M4.md — M4 交接文档（开工前必读）

> 目的：M4（首批插件迁移，§18 里程碑表）开工前的模块现状 + 待拍板裁决 + deferral 影响面。
> 依据：《新项目设计.md》§16（插件功能规格）、§18（M4 行）、§7/§8（插件形态/依赖）、§9（资源与模型）、
> §10（转化域）、§13.2（权限）、§5.6（RPC 全表）、§12（宿主 UI）；代码现状以 `main@47abb98`
> （M3 收口）为准；1.0 旧项目 `D:\Project\ElectronProject\OctPlugins` **只读参考**。
> 状态：待用户审阅；审过才开 M4 写码（本文件与 PLAN-M4.md 同批审）。
> 纪律：迁移按《新项目设计.md》协议**重写**，不照搬旧代码；旧项目禁止任何修改。

---

## 1. M4 范围（§18 行 + M3 挂账）

### 1.1 §18 行

| 内容 | 验收标准（自动检查） | 原估算 |
| --- | --- | --- |
| 迁移 8 个核心插件（translate / conversion / capability-gateway / doc / data / image / media-convert / rapidocr） | 全部过 harness + e2e | 1 周 |

§16 规格对应名（本文档统一用 §18 行命名，括注 §16 名）：

| §18 行名 | §16 名 | kind/type | 一句话规格 | 关键依赖 |
| --- | --- | --- | --- | --- |
| translate | translate | app/Go | 屏幕翻译（Alt+X 截图→OCR→翻译→子窗）、实时翻译（Alt+C 语音 STT→翻译）、语音工作台 | requiresCapabilities[translate,ocr,stt]；VAD 阈值可调；22 个 RPC |
| conversion | conversion | app/Go | 转化域编排器客户端：格式转换入口、参数补全、批量转换 | 图数据来自内核 registry.graph.*；spawn[pandoc,soffice,ffmpeg,resvg] |
| capability-gateway | capability-gateway | tool/Go | ocr/stt/tts/translate 四能力统一路由：provider 选择、降级链、fast/slow/lowPower 三档、warmup、status 自检 | settingsSchema 4 能力×三档+降级链；错误码必须用 §5.8 全表 |
| doc | doc-convert | tool/Python | pandoc/soffice/pdf2docx 文档转换；docx 后处理（字体/字号/页眉页脚） | status 自检工具链；soffice 独立 user profile 并发隔离 |
| data | data-convert | tool/Go | json/yaml/csv/txt/xlsx/xls 互转（纯代码） | yaml 失败必须报错（禁止伪装成功） |
| image | image-convert | tool/Go | png/jpg/bmp/gif/webp/avif/svg 互转；自写 BMP + ffmpeg + svg 纯 Go 回落 | 解码失败用正确错误码（不得混用 codeParse） |
| media-convert | media-convert | tool/Go | ffmpeg 音视频互转、抽音频、HLS 分片、gif↔png | profiles：default 离线 / m3u8 显式联网 |
| rapidocr | rapidocr-onnx | tool/Go | PP-OCRv6_tiny OCR（purego 绑定 ONNX Runtime，CPU） | nativeLibs sha256 必填；并发推理前先修复 use-after-free 面 |

### 1.2 强制纳入的 M3 挂账（docs/ACCEPTANCE-M3.md §6，用户点名）

1. **oversize spawn 竞态修复**（harness cleanup 优雅停 + 兜底扫杀）——迁移插件要过 harness，前置，优先级最高；
2. **wrongtoken 审计时序 flaky**（查询前重试/轮询）；
3. **env: 模型路径语义授权** + ResolveModelPath 解析口径；
4. **真实模型 backend**（hy-mt-server 对接，替换 mock ensurer）；
5. **E′ 段面板 RPC 收口**（plugin.import/remove、registry.list、plugin.details/settings、command.list、hotkeys、ui settings）；
6. 存量：**插件页字体 CORS**（static.go）。

---

## 2. 模块现状盘点（要动的 + 已就位的）

### 2.1 内核 lifecycle（M3 后形态）

已就位（M0–M3 产物，M4 直接复用）：
- 插件全生命周期：spawn 严格序（§6.6 CREATE_SUSPENDED→Job→Resume）、fsm、退避、巡检、lazy ensureRunning（B 段多跳已实测复用）、进程树回收（P1）；
- `lifecycle/` 已拆分：manager.go(329)/plugin.go(336)/stats/list/health/rpc/models/stream/gates 各文件 <500 行；
- Manifest 视图含 conversions/providesModels/requiresCapabilities/concurrency/dataChannel 全字段。

M4 要动的缺口：
- **`gates.go` 的 `gate.capture_screen` / `gate.capture_audio` 仍 -32601**（M1 注释「OS 采集由宿主执行，M2 落地」——M2 宿主未做采集模块，欠账滚入 M4）：translate 的屏幕翻译/实时翻译两条主链路被卡。这是 M4 范围决策的关键输入（见 §3 裁决 2）。
- `gate.model_acquire/release/list/ensure` 已接 mock ensurer（M3 D 段）；真实 backend 落地后语义不变、实现替换。

### 2.2 内核 models / conversions / datach / registry / perms / ipc

| 包 | 现状（M3 收口后） | M4 相关 |
| --- | --- | --- |
| `internal/models` | root 四级解析、registry 聚合/pin、caps 信号量、handover 窗口/显存账、quant 三档、classify（ClassifyModelPath/ResolveModelPath/ErrModelEnvRef） | env: 解析口径（挂账 3）、真实 backend 的 Ensure 实现 |
| `internal/resources/ensurer_mock.go` | 内存假加载（fakeRes） | **替换为进程型/backend 型真实实现**（挂账 4） |
| `internal/conversions` | 图构建/边三型/Dijkstra/可达集/结果缓存（内容 sha256 + TTL 7 天 + LRU） | 8 插件的 conversions 边登记即进图——无需改内核 |
| `internal/datach` | 双实例管道中转、4B LE 帧、maxFrameBytes 断流、streamId 8B hex | translate 截图/音频大帧、doc 大文档走数据面 |
| `internal/registry` | PluginRec/ResourceRec/AuditRec/ModelPins + 落盘 | plugin.import/remove（E′）落 registry 增删路径 |
| `internal/perms` | 八位 + 强制接线表 + perms.json 授权种子（§15.1 形态） | 8 插件权限声明授权面（local_model/screen/mic 高危位二次确认） |
| `internal/ipc` | host 方法全表（kernel.ping/stats/version、plugin.*、registry.graph.*、registry.models.*、registry.capabilities.list、config.get/set、$/stream.*） | E′ 七方法仍 -32601（挂账 5） |

### 2.3 SDK 三端封装面（M4 插件要用）

已就位：握手/capabilities、`Channel.Call/Emit/Busy`、Gate 封装（Go：ReadFile/WriteFile/FileExists/Exec/NetRequest/Spawn/ModelEnsure；py/node 同构七方法）、Stream（三端数据面）、OnStream 回调。

M4 缺口（按插件需求）：
- **gate.capture_screen / gate.capture_audio 封装**（三端）——依赖内核/宿主采集真实现（§2.1 同源缺口）；
- **gate.model_acquire / model_release / model_list 封装**（Go SDK 目前只有 ModelEnsure；capability-gateway 的 warmup/status 需要 acquire/release 语义）；
- Go SDK 的 `plugin.call` 跨插件调用封装（capability-gateway 路由到 provider 插件 = plugin.call 链；内核侧已支持，SDK 侧需显式封装）；
- python SDK 无 AF_UNIX 属本机 python 老版本限制（E 段已记），doc-convert（Python 插件）本机 harness 用 socketpair 回环即可。

### 2.4 宿主 M2 产物

已就位：窗口安全工厂、iframe 桥（会话子 token + 审计）、12 设置面板、J 健康面板、overlay/hotkeys/palette/tray/文件关联/剪贴板、静态服务（`/res/*` + plugins 静态资产）、令牌三层 + 组件库 + 双主题。

M4 缺口：
- **屏幕/音频采集模块缺失**（Electron desktopCapturer / 音频捕获）——gate.capture_* 宿主执行面（§2.1 同源）；
- **E′ 面板数据源**：E（安装/卸载）/G（重装/卸载）/H（registry 库清单）三面板仍占位（PROBLEMS「E 段面板数据面占位」）；plugin.settings/ui settings 渲染 settingsSchema 的数据源 RPC 未落地——capability-gateway 的 4 能力×三档 settingsSchema 需要宿主「设置→插件/tool内部设置」渲染（§16 明示）；
- 插件页字体 CORS（挂账 6，static.go 无 ACAO 头）。

### 2.5 harness 测试装置（M4 验收载体）

已就位：startOctd（四模式）/hostClient.call/notify/waitEventState、矩阵 21 用例、graph（B）、models（C）、switch+ensure（D）、stream（E）各段用例；fixtures：hello-go/py/node、graphplug（三角色）、modelplug（providesModels+gate.model_ensure 先例）、streamplug（dataChannel）；权限授权先例 = 写 root/state/perms.json 种子（gate-ok-go）。

M4 要补：每插件对一的业务用例（§16 规格最小可验面）、迁移插件 fixtures 编译注册、**oversize/wrongtoken 修复后的稳定性回归**（挂账 1/2）。

### 2.6 1.0 旧项目盘点（只读参考，禁止修改）

`D:\Project\ElectronProject\OctPlugins\plugins\<id>` 现状（迁移输入面）：

| 旧插件 | 形态 | 体量 | 迁移重写要点（按 §16 重写，不照搬） |
| --- | --- | --- | --- |
| translate | Go exe + manifest | 5.8MB | 22 RPC（app.start 六模式 one_shot/screenOcr/screenSub/speech_stt/realtimeSpeech/realtimeExt）、settingsSchema vadRms/voiceIntervalMs、permissions[file_read,file_write,local_model,screen,mic]、requiresCapabilities[translate,ocr,stt]——**screen/mic 两条链路依赖采集 gate** |
| conversion | Go 源码（main/go/convert/graph/route/libreoffice/codes）+ exe | 7.3MB | 旧版自带图数据（graph.go）——**必须删**，改为内核 registry.graph.* 客户端（§10.1）；spawn[pandoc,soffice,ffmpeg,resvg] 走 externalDependencies + gate.spawn |
| capability-gateway | Go exe + manifest | 4.1MB | invoke/capabilities/setPreference/status/warmup 五方法 + settingsSchema 4 能力三档+降级链（旧面已相当完整，重写时保留语义、协议换新）；provider 选择需 registry.capabilities.list + models 视图 |
| doc-convert | Python（main/convert/docx_post + requirements + start.lock） | 脚本 48KB + runtime 234MB venv | type=python + codeDeps（uv venv，P2 全量已支持）；soffice 独立 user profile 并发隔离；status 自检工具链 |
| data-convert | Go exe + manifest | 9.8MB | 纯代码五格式互转；yaml 失败必须报错 |
| image-convert | Go exe + manifest | 5.6MB | 七格式互转 + 自写 BMP + svg 纯 Go 回落；错误码正确性 |
| media-convert | Go exe + manifest | 3.6MB | ffmpeg 外依赖（outtool）；profiles net 隔离；HLS 分片、gif↔png |
| rapidocr-onnx | Go exe + onnxruntime.dll | 21.5MB | nativeLibs sha256 必填（旧 manifest 已示范，含 env:OCT_ONNXRUNTIME_PATH 定位）；PP-OCRv6_tiny det+rec；conversions png/jpg/...→txt 边；**use-after-free 面修复是 §16 明示前置** |
| hy-mt-server（不在 §18 行，但挂账 4 点名） | Python（main/convert + llama-cpp-python） | 75MB + runtime venv 78MB | providesModels 全字段 + fallbacks→opusMT + coldStart 15s；**旧 manifest 权重路径 `D:\AI_Model\...` 硬编码绝对路径（坑 11 违禁）——迁移必须走 models-root + downloadUrl**；backend 字段 llama.cpp |

旧项目还有 runtime/python（55MB 托管 CPython 概念验证）、models/、kernel/（旧内核，不参考协议面）——均只读。

---

## 3. 待拍板裁决点（**已全部拍板，2026-12-01，落码前定案**）

### 裁决 1：真实 backend 对接契约 + hy-mt-server 归段 —— **拍板 A**

hy-mt-server 增列 M4 第 9 插件；ensurer 换进程型真实实现（§9.2 级联：Acquire(backend)→spawn→等就绪→权重在位校验；卸载 Release 级联 RefCount 归零才停）。

**本机关键环境事实（用户 2026-12-01 提供，必读）**：本机 CPU 指令集不完整，hy-mt（Hy-MT2 模型）真实推理在本机无法运行，只能占位；CPU 指令全的机器才可真实推理。据此修正落地口径：
1. B 段 hy-mt-server 后端在本机只落地「进程型框架 + 占位推理路径」——ensurer_process 拉起进程、stdio 就绪握手、acquire/release 进程生命周期、错误传播，全部走占位响应（不真加载 gguf 推理）；
2. **严禁在本机或本机 CI 尝试真实加载 Hy-MT2 权重跑推理**（CPU 指令缺失必然失败）；
3. translate 翻译链 M4 验收判据 = 进程型后端全链路可验 + 占位响应通过；「真实推理产出译文」不在本机判据内，登记 PROBLEMS（需 CPU 指令全的机器复验），不阻塞 M4。

契约要点（两个文档外扩展，**落码前先发方案过目**）：backend 工具「就绪协议」（stdio 握手帧格式、loadTimeoutMs 超时语义、Release RefCount 归零释放语义、占位推理 vs 真实推理切换开关如环境变量 stub 模式）；env: 白名单口径（白名单来源：用户设置键 vs manifest 声明、未授权 env 的错误码）。

### 裁决 2：translate 的 screen/mic 依赖 —— **拍板 A**

screen 采集 M4 落地（宿主 desktopCapturer → gate.capture_screen → 数据面回插件）；mic/STT 挂 M5（与 sherpa-onnx 一起）。

### 裁决 3：迁移顺序 —— **认可建议序**

存量修复 → 工具 batch 1/2 → 编排器/网关 → translate 压轴 → E′ 收口 → 验收。

### 裁决 4：E′ RPC 归段 —— **拍板 A**

E′ 七方法 M4 全量收口（内核 handler + 宿主三面板接线 + settingsSchema 渲染 + palette 数据源替换）。

### 裁决 5：存量修复归段 —— **认可**

oversize 竞态 + wrongtoken flaky + 字体 CORS 进 A 段；env: 语义随 B 段。

---

## 4. 迁移纪律（用户点名 + 文档硬约束）

1. **1.0 旧项目只读参考、禁止修改**；迁移按《新项目设计.md》协议重写，不照搬旧代码（旧 conversion 的自带图数据必须删除改内核客户端；旧 hy-mt 的绝对路径必须改 models-root）；
2. 发布包携带预编译 .exe，源码库 MUST NOT 入库 .exe（§7.1/§4.2）；开发态 `just dev-build`，CI 构建到 `build/plugins/<id>/`；
3. 权限面如实声明（八位白名单）；非法位校验失败；高危位（file_write/spawn_process/execute_command）走二次确认授权——迁移 manifest 按 §16 依赖表逐插件核对，不照抄旧 permissions 数组；
4. 错误码必须用 §5.8 errors.json 单源全表（capability-gateway §16 明示）；坏帧矩阵自动回归；
5. 坑清单 §17 逐条对照（BOM/编码/console 全量改道/busy 声明/模型独立 loadTimeoutMs/绝对路径/凭据/XSS/数据保留）；
6. §7.2 manifest v2 全字段过 octctl validate（加载期/发布期同一实现）；rapidocr nativeLibs sha256 必填；
7. 联网隔离：media-convert profiles net:false 默认、m3u8 显式 profile（§10.4）；网络唯一出口 gate.net_request；
8. 数据面分流：>256KB 帧（截图 PNG、大文档）走 `$/stream.*`，不塞控制面。

## 5. deferral（M4 明确不做）

- **octx 打包/安装/回滚 + electron-builder + SBOM**（§15，M5 行）——M4 插件以开发态形态（dev-build + 宿主 plugins/ 目录）运行与验收；
- 剩余 19 个插件（home/browser/mdeditor/tree/colorpicker/hardware/hashcheck/proxy/oim/seat-query/sync/screenlock + opus-mt-server/sherpa-onnx/moss-tts-onnx + 两个 overlay + napi_rs_tool）；
- translate_overlay（翻译选区浮窗）——translate 屏幕翻译 M4 用子窗形态（§16「截图→OCR→翻译→子窗展示」本就用子窗，不依赖 overlay 插件）；
- stt/tts 能力面（无 provider，M5 与 sherpa-onnx/moss-tts-onnx 一起）；
- 宿主打包安装器、admin launcher、便携模式收尾（M5）。

## 6. 工期影响（6 项待办纳入后的重估）

§18 原估算 1 周（8 插件迁移本身）。纳入后：

| 增量 | 说明 | 增量估算 |
| --- | --- | --- |
| 挂账 1+2（harness 修复） | oversize 竞态修复 + wrongtoken 轮询 + 稳定性回归 | +1 天 |
| 挂账 3+4（真实 backend） | ensurer 进程型实现 + env: 解析 + hy-mt（若裁决 A：Python 插件迁移 + llama.cpp 链路联调） | +2~3 天 |
| 挂账 5（E′ RPC） | 七方法内核 handler + 宿主三面板接线 + settingsSchema 渲染 | +2 天 |
| 挂账 6（CORS） | 并入 A 段，忽略不计 | +0 |
| 采集 gate（裁决 2A：仅 screen） | 宿主 desktopCapturer + 内核通路 + SDK 封装 | +1.5 天 |
| e2e 冒烟 | 8+1 插件真机冒烟脚本 | +1 天 |

**重估：2.5~3 周**（§18 行 1 周 + 上述增量；若裁决 2C 全采集再加 1.5~2 天）。PLAN-M4 按此排段，最终以用户裁决为准。

---

## 7. 主要引用（审阅对照用）

- §16 插件功能规格（L1570–1613）：8 插件逐行规格；
- §18 M4 行（L1649）：范围与验收；
- §5.6 RPC 全表（L456–479）：E′ 七方法参数形态；
- §9.1/9.2（L994–1021）：ResourceMap/backend 级联/loadTimeoutMs；
- §13.2（L1454–1481）：八位权限 + 强制接线表 + 采集由宿主执行；
- §17 坑清单（L1617–1637）：16 条逐条对照；
- docs/ACCEPTANCE-M3.md §6：挂账六项原文；
- docs/PROBLEMS.md：相关条目（capture -32601、面板占位、CORS、oversize、wrongtoken、env:）。
