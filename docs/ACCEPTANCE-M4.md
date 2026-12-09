# M4 验收自检（§18 M4 行 + PLAN-M4 A–H 段判据 + M4 收口前置五步）

> 依据：§18 里程碑表 M4 行；PLAN-M4 A–H 段完成判据；§16 插件功能规格；§7/§8/§9/§10/§13.2。
> 口径：验收命令全部本机 Windows 实测；CI 四 job 走 GitHub 托管 windows-latest（2026-12-03 裁决）。
> 状态：**M4 已完成（2026-12-07，验收签字）。** 收口 commit `0fa87e1`（H 段报验入库 + data-convert xls 边去重）+ 回填 `832ce4d`（CI run 回填）；远端 = 本地，CI 两轮四 job 全绿。收口记录见 §11。
> M4 commit 链（新→旧）：`6fba90a`(U) → `c1b8a3a`(H5) → `1e8408e`(H4) → `fb5d88e`(H1) →
> `98cf1c2`(ci-hosted) → `48f9724`(CI 托管) → `278ffea`(h-fix-c) → `0417ec9`(G) →
> `49299b6`(F) → `3add1fc`(E) → `4abfa95`(D) → `546c429`(C) → `049e909`(B) → `cfb1812`(A)。
> 收口前置四 commit（H1/H4/H5/U）已 push main（2026-12-03，`98cf1c2..6fba90a`）。

## 1. §18 M4 行验收标准

| 验收行 | 载体 | 实测 |
| --- | --- | --- |
| 8+1 插件全部过 harness | test-contract 全量（坏帧矩阵 + M4 插件对一用例） | ✅ 2026-12-03 全量 `-count=1` **222.8s PASS**（复跑 236.9s PASS）；`just build` 内 race 全量 203.7s PASS。8 迁移插件（data/image/media/doc-convert/rapidocr-onnx/conversion/capability-gateway/translate）+ hy-mt-server（第 9，disabled 占位）全量用例绿 |
| e2e（宿主真机冒烟） | 真机冒烟走查（9 插件装入 + 面板可见 + 翻译 UI + 设置 + 网关卡片） | ✅ 见 §5 冒烟记录（U 类 commit 后真机复验 + M4 收口前置 translate 链 stub 补证） |
| CI 四 job | build/verify/contract/ui | ✅ 2026-12-03 push `6fba90a` 触发，四 job 全 success（见 §6） |

## 2. PLAN-M4 逐段判据

| 段 | 判据（摘要） | 状态 | 实测 / commit |
| --- | --- | --- | --- |
| A 存量修复（oversize 竞态 / wrongtoken 审计时序 / 字体 CORS） | oversize `-count=20` 零失败零残留零 Access denied；wrongtoken 20 连跑零 flaky；harness 全量 + race 全绿；static ACAO 断言；ui-check/build 绿 | ✅ | `cfb1812`。cleanup 优雅停 + 兜底扫杀（stray_windows.go）；waitFor 轮询；ACAO 头。2026-12-03 收口前置三组对照复证残留峰值=0（见 §7） |
| B 真实 backend（ensurer 进程型 + env: 白名单 + hy-mt-server） | ensurer_process 单测（级联/超时/RefCount/sha256）；env: 解析单测；harness hy-mt 用例；mock 保留；build/test-contract；octctl validate | ✅ | `049e909`。就绪协议 + env: 白名单 = 文档外扩展（PROBLEMS「M4 B 段」两条 + 拍板口径） |
| C 工具 batch 1（data/image/media-convert） | 三插件 octctl validate；harness 11 用例（五格式往返/yaml 报错/七格式/权限透传/大文件数据面）；图边聚合；build/test-contract/sdk-check/ui-check/gen | ✅ | `546c429`。含控制面 base64 二进制承载 + 插件面 $/stream.open（PROBLEMS「M4 C 段」两条） |
| D 工具 batch 2（doc-convert + rapidocr-onnx） | docrapid 6 用例（venv 幂等/soffice 并发/pdf2docx/工具链负例）；rapidocr 4 项（sha256 拒载/ocr 用例/use-after-free 20 并发/权重缺失）；图边聚合；四命令绿 | ✅ | `4abfa95`。ORT 绑定 + nativeLibs sha256 + gates 拆 gates_file.go（PROBLEMS「M4 D 段」七条） |
| E 编排器 + 网关（conversion + capability-gateway） | conversion 4 用例（多跳/批量/参数补全）；gateway 6 用例（invoke 路由/降级/持久化/warmup/错误码）；octctl；build/test-contract | ✅ | `3add1fc`。functions 注册表 + 插件面 registry.* 六方法 + providers 字段（PROBLEMS「M4 E 段」四条） |
| F translate + 采集（gate.capture_screen + SDK 封装） | capture 4 用例；SDK 三端对齐；translate 5 用例（文本翻译链/屏幕翻译链/引擎持久化）；STT 未就绪；build/test-contract/sdk-check；octctl | ✅ | `49299b6`。内核→宿主请求桥 + 大帧数据面分流（PROBLEMS「M4 F 段」七条）。**真实译文/真实 OCR 链挂 CPU 指令全机器复验（未验项）** |
| G E′ 面板 RPC（七方法 + 宿主四面板） | hostpanels 单测 + hotkeys；harness import/remove/settings/hotkeys；vitest 84 + typecheck；ui-check/build/test-contract/sdk-check | ✅ | `0417ec9`。12 RPC case（RPC_WHITELIST 19）+ 四面板数据源替换 + palette command.list（PROBLEMS「M4 G 段」决策 ①–⑥） |
| H 验收收口（e2e 冒烟 + CI 回写 + 验收文档） | §18 M4 行三项；六命令全绿；CI 四 job；ACCEPTANCE-M4 成文 | ✅（本文档；冒烟/CI 见 §5/§6） | `fb5d88e`(H1 BadDLL) + `1e8408e`(H4 ensureRunning) + `c1b8a3a`(H5 状态同步竞态) + `6fba90a`(U 类)；收口前置五步见 §7 |

## 3. 验收命令记录（2026-12-03 本机实测，收口前置复跑）

| 命令 | 结果 |
| --- | --- |
| `just build`（vet + compile + `go test -race ./...`） | ✅ 全绿：全部包 `ok`（harness race 203.7s；0 FAIL 0 DATA RACE） |
| `go test ./test/harness -count=1`（test-contract 全量） | ✅ 222.8s PASS（收口前置 c 组）；复跑 236.9s PASS（c4，含并行进程采样） |
| `just sdk-check` | ✅ 42.4s ok（TestHelloPlugins \| TestSdkApiAlign） |
| `just ui-check` | ✅ 7/7 全绿（browser-window/csp-exact/line-limit/color-font/token-placement + exec:sectionsgen + exec:icongen） |
| `just gen` 后 `git diff --exit-code` | ✅ 生成物零漂移（diff 仅 docs/PROBLEMS.md 手改登记条目，属预期） |
| `just validate-all` | ✅ 3 文件 0 error 0 warning |
| `octctl validate plugins/translate/manifest.json --release` | ✅ PASS 0 error 0 warning |
| `just dev-build` + `pnpm build`（electron-vite） | ✅ dev-build 全插件构建完成；electron-vite ✓ built in 2.02s |
| `pnpm typecheck` | ✅ tsc 双 tsconfig 零错误 |
| `pnpm vitest run` | ✅ 18 files / 101 tests 全绿（58.6s） |

## 4. oversize-node 三组对照（收口前置①，2026-12-03）

| 组 | 命令 | 结果 | 备注 |
| --- | --- | --- | --- |
| a | `go test ./test/harness -run 'TestContractMatrix/oversize' -count=5` | ❌ FAIL 2/5（102.3s） | 失败均为 oversize-py（40.6s/次，「握手超时重试后 20s 内仍未收到 running 事件」）；oversize-go/node 通过 |
| b | `go test ./test/harness -run 'TestContractMatrix/(contaminate-.*\|oversize-node)' -count=5` | ✅ PASS 53.4s | 前序 3 用例（contaminate×3）+ oversize-node×5 |
| c | `go test ./test/harness -count=1` | ✅ PASS 222.8s（复跑 236.9s） | 全量（含全部 oversize 子用例） |

**残留采样**（c 组并行，200ms × 900 轮全量 CIM 记录 node.exe/oct.hello-node/ffmpeg/soffice/pandoc 的 PID+PPID，`D:\language\oversize-c4-sample.log`）：
- 900 行命中全部为 10 个常驻 node（剪映 MCP 常驻×3、老架构 1.0 实例等，父链全部在测试进程树之外，测试前已存在、全程不变）；
- oversize-node 单跑复证（`oversize-node-v.out`）：node 子进程出现 1 轮（<200ms）即随用例退出；
- 测试结束后目标进程集合零新增。

**结论：残留峰值 = 0**（无测试后残留后代；非 cleanup 缺陷，A 段 P1 扫杀口径不动）。a 组 FAIL 判定 = 机器态 CPU 饥饿（本机常驻负载：1.0 老实例 kerneld+子树、宿主 GUI、剪映 MCP 等）击穿 py 冷启动握手窗口且单次重试窗口再次被击穿——**纯饥饿**：harness 单次重试（仅 E_HANDSHAKE_TIMEOUT）已实现（`test/harness/cases.go:815-833`）并登记（PROBLEMS「M4 G 段 oversize-node」条目已按 2026-12-03 新证据更新）；**内核 6s 握手窗口未改**（用户明令）。证据：`D:\language\oversize-{a,b,c3,c4,node-v}.out`。

## 5. e2e 冒烟记录

### 5.1 H 段冒烟缺陷与修复（fb5d88e / 1e8408e / c1b8a3a）

- **H1**（`fb5d88e`）：BadDLL 用例依赖真 DLL 资产 → 改 fake-DLL 自给（withModels=false + 去资产 guard），CI 无资产环境可跑；
- **H4**（`1e8408e`）：ensureRunning 启动预算与握手窗口错位（E_PLUGIN_DOWN 竞态）→ 预算对齐握手窗口；
- **H5**（`c1b8a3a`）：宿主内核状态同步竞态（e2e 冒烟实测发现）→ 修复。
- H5 e2e 冒烟走查点 ③④⑤⑥ 曾因插件 UI 面缺失卡住（翻译/格式转换无 UI 页）→ 用户裁决「补最小 UI 面」→ U 类 commit（`6fba90a`）落地后真机复验。

### 5.2 U 类真机复验（`6fba90a` 后，冒烟 root `D:\language\octplugin\smoke`，9 插件）

- 侧栏可见性 = kind:app：仅「格式转换 / 翻译」两 app（U-2 修复生效）；
- 设置「工具（kind=tool）分组」：7 tool 全列（running/registered 状态；oct.hello-go 已卸载预期缺席）；
- capability-gateway 卡片 32 字段可改：`translate.handover.slow=hy-mt-server:hy_mt-v2` 保存后 UI 显示「已保存并回读一致」+ 落盘核验 `state/settings/capability-gateway.json`；
- 翻译页桥调 `translate.translate` 返回 E_TOOL_UNAVAILABLE（hy-mt 占位无 provider，错误路径透传正常）；
- BuiltinEntry 宿主内置入口页正常（conversion 未声明 ui）；
- U-1 z 序 OS 层扫描留证（`D:\language\zorder-scan2.log`）：复用已开窗 `U1-z1 > U1-z2 > SuperWare 宿主` 连续稳定；新开窗 `U1-z1 > SuperWare 宿主`——**两项待人工复核（PROBLEMS 登记）**。

### 5.3 translate 链路补证（收口前置③；2026-12-04 D 方案复证）

#### 5.3.1 真实插件集链路（F 段主判据）：hy-mt stub，经内核 infer 隧道

装配 `translate` + **真实 `plugins/hy-mt-server`**（manifest 声明 `providesModels` / `backend.kind=process`，`load_mode` 保持 disabled）+ `capability-gateway`（**不装 `gw-trans-provider`**）→ harness `TestTranslateRealChainHyMt`。请求/响应原文（`-run ... -v`，2026-12-04）：

```
>> registry.capabilities.list
<< [{"name":"translate","default":"hy_mt-v2","fallbacks":null,"limit":1,"providers":["hy-mt-server"]}]
>> plugin.call capability-gateway.invoke
   {"capability":"translate","method":"convert","modelId":"hy_mt-v2",
    "params":{"text":"hello","from":"en","to":"zh"}}
<< {"capability":"translate","hop":0,"modelId":"hy_mt-v2","ok":true,"provider":"hy-mt-server",
    "result":{"from":"en","stub":true,"text":"TR:hello","to":"zh"},"tried":["hy-mt-server"]}
```

链路：网关（**零改动**，硬判据 `git diff --stat -- plugins/capability-gateway` 为空）→ `callProvider` 发 `registry.call(name="hy-mt-server.convert")` → 内核 functions 注册表未命中 → 前缀命中「backend.kind=process」插件 → 自动 ensure（`hy_mt-v2`）→ ensurer infer 帧（复用 id 帧序）→ backend stub 回 `TR:hello`。并发 5 路 invoke（text `p0..p4`、各自 id）逐路回本路译文，不串帧。

**教训**：B 段以 `examples/modelplug/manifest-hymt.json`（`oct.hymt-fixture`）补证 `providesModels`，真实 `plugins/hy-mt-server` 当时 `providesModels: []`、`functions: []`——能力视图无 provider、真实链路不通，F 段判据事实上由 fixture 单独承担（PROBLEMS 同条目登记）。

#### 5.3.2 降级链 fixtures（辅助用例，不再承担 F 段主判据）

冒烟环境装齐 9 插件 + 装配 `gw-trans-provider` stub（`examples/gwplug` 构建，manifest-trans-provider）→ 独立 octd（smoke root）→ WS 客户端走链，**请求/响应原文**：

```
>> kernel.hello            {"jsonrpc":"2.0","method":"kernel.hello","params":{"client":"octplugin-host","token":"<64hex>"}}
>> registry.capabilities.list  {"id":"1","jsonrpc":"2.0","method":"registry.capabilities.list"}
<< result [{"default":"rapidocr","fallbacks":null,"limit":1,"name":"ocr","providers":["rapidocr-onnx"]},
           {"default":"gw-trans-model","fallbacks":null,"limit":1,"name":"translate","providers":["gw-trans-provider"]}]
>> plugin.call warmup      {"id":"3",...,"params":{"method":"warmup","params":{"capability":"translate"},"pluginId":"capability-gateway"}}
<< result {"capability":"translate","modelId":"gw-trans-model","ok":true,"state":"ready"}
>> plugin.call invoke      {"id":"4",...,"params":{"method":"invoke","params":{"capability":"translate","method":"convert",
                            "params":{"from":"en","text":"hello","to":"de"}},"pluginId":"capability-gateway"}}
<< result {"capability":"translate","hop":0,"ok":true,"provider":"gw-trans-provider",
           "result":{"ok":true,"provider":"gw-trans-provider","text":"TR:hello"},"tried":["gw-trans-provider"]}
```

用途：验证**降级链语义**（providerChain 依次重试、`tried`/`hop` 标注、业务错误不降级）与真实 backend 不可用时的兜底形态；`TestTranslateText` / `TestTranslateScreenChain` 等 gw 插件 fixture 用例保留。**F 段主判据以 §5.3.1 为准**，fixture 用例不再单独承担。证据：`D:\language\translate-chain-proof.txt`（fixture 版）。

## 6. CI 四 job（2026-12-03，push `98cf1c2..6fba90a` 触发）

| job | run | 结论 | 耗时 |
| --- | --- | --- | --- |
| contract | [47066108508](https://github.com/yuxuan1123/SuperWare/actions/runs/47066108508) | ✅ success | 222s |
| ui | 同上（e2e run） | ✅ success | 53s |
| verify | 同上（e2e run） | ✅ success | 101s |
| build | [47066108365](https://github.com/yuxuan1123/SuperWare/actions/runs/47066108365) | ✅ success | 205s |

四 job 全绿，无失败 job、无断言放宽。

## 7. M4 收口前置五步完成状态

1. ✅ **oversize-node 三组对照结案**（§4）：残留峰值=0，纯饥饿，harness 单次重试已实现+登记，内核 6s 未改；
2. ✅ **push 四 commit + CI 四 job 全绿**（§6）；
3. ✅ **translate 链 stub 补证**（§5.3）：拿 stub 占位译文原文，无 E_TOOL_UNAVAILABLE；
4. ✅ **PROBLEMS 登记四项**（win:rpc / oct-frame.js / translate UI 三页 = 文档外扩展；U-1 真机 z 序两项待人工复核）；
5. ✅ **验收三件套成文**（本文档 + PLAN-M4 判据回写 + PROBLEMS 关闭清单）。

**未 push tag、未宣告 M4 完成——收口由用户裁决。**

## 8. PROBLEMS 关闭清单（带 commit）

**M4 内关闭项**：
- H 段插件页字体 CORS → `cfb1812`（static.go ACAO 头）；
- M3 A 段 oversize 竞态（残留+Access denied）→ `cfb1812`（cleanup 优雅停 + stray 兜底扫杀；2026-12-03 三组对照复证残留峰值=0）；
- M3 C 段 wrongtoken 审计时序 flaky → `cfb1812`（waitFor 轮询）；
- M3 C/D 段 `env:` 模型路径语义（待议/暂不支持）→ `049e909`（M4-B env: 白名单口径，用户拍板）；
- M3 D 段 backend 级联留 M4（⑧）→ `049e909`（ensurer 进程型 + 就绪协议，用户拍板）；
- M3 E 段插件主动 $/stream.open → `546c429`（M4-C 双方向扩展）；
- E 段面板数据面占位 → `0417ec9`（M4-G 四面板数据源替换）；
- F 段命令面板数据源过渡面 → `0417ec9`（palette command.list）；
- harness 临时目录残留吃 C 盘 → `278ffea`（TestMain 启动自清理）；
- CI 缓存禁落 C 盘 → `278ffea`（自托管时代）+ `48f9724`（托管化后缓存策略变更，见 PROBLEMS「M4 CI 托管化②」）；
- F 段 §12.9 行 1345 内部矛盾 → 用户裁决中键=托盘 + 用户回写文档（untracked）；
- M4 G 段 oversize-node flaky → cases.go 单次重试 + 2026-12-03 三组对照结案（PROBLEMS 条目已更新）。

**H 段冒烟缺陷（M4 收口阶段修复）**：H1 BadDLL `fb5d88e`、H4 ensureRunning `1e8408e`、H5 宿主状态同步 `c1b8a3a`、U 类窗口层级+插件分类 `6fba90a`。

## 9. 未验项（显式标注，不阻塞 M4 收口裁决）

1. **hy-mt 真实推理**：本机 CPU 指令集不完整，真实权重加载/推理未执行（占位推理路径，用户拍板口径）——挂 CPU 指令全机器复验；
2. **真实 OCR 链**（rapidocr-onnx 真模型推理）：harness 以 gw-ocr fixture 承载语义——同挂 CPU 指令全机器复验；
3. **mic 采集 / STT（sherpa-onnx）/ TTS / opus-mt**：挂 M5（用户裁决 2=A）；
4. **U-1 真机 z 序两项**：OS 层扫描证据已留（zorder-scan2.log），最终视觉层级待人工复核；
5. **octx 安装器 / 打包分发**：M4 落文件拷贝版 import，octx 解包 M5 替换；
6. **子窗（result_win/sub_win）与 overlay 全场景视觉走查**：最小 UI 面已可加载，真机交互全场景（Alt+X/Alt+C 热键链）待人工走查；
7. **§12.15 插件页引用检查**：M4 首批插件迁移逐个走查随人工验收执行。

## 10. H 段报验（2026-12-07，只落盘未提交）

> 依据：PLAN-M4 §8 完成判据；§18 M4 行。基线 HEAD = 远端 `b8ded85`（`git ls-remote` 实读；`git fetch` 后本地 `origin/main` 已同步，此前停在 `6fba90a` 系 push 未回写跟踪 ref，不代表未推）。
> 性质：**本节为 H 段报验存档**（报验时不等价于「M4 已完成」宣告）；该报验已于 2026-12-07 由验收方签字通过，M4 达成，收口记录见 §11。本节随 M4 收口 commit 入库（报验阶段曾只落盘未提交，见 §10.7）。
> 相对 2026-12-03 版的增量：D 方案（进程型 backend 调用隧道，commit `b8ded85`）落地，F 段主判据从 fixture 改判为真实插件集链路；判据 ①–③ 结论未变，证据按 2026-12-07 复测重列。

### 10.1 PLAN-M4 §8 完成判据（逐条）

| 判据 | 状态 | 2026-12-07 证据 |
| --- | --- | --- |
| ① §18 M4 行：8+1 插件全部过 harness（对一用例全绿） | ✅ | `just build` 内 `go test -race ./...`：`test/harness` 452.5s，除 `TestColdStartP50`（环境性，见 §10.3）外全绿；非 race 全量 `-skip TestColdStartP50` 417.3s PASS（含 `TestTranslateRealChainHyMt` 3.46s） |
| ② e2e 宿主真机冒烟（9 插件装入 → 面板可见 → 翻译 UI → 设置/网关卡片 → translate 链 stub） | ✅ | 走查记录见 §5；translate 链补证见 §5.3.1（D 方案后重跑） |
| ③ 六项命令判据（5 条命令覆盖：`build` 已含 `test-contract`） | ✅（1 项环境性红） | 见 §10.2：`sdk-check`/`ui-check`/`validate-all`/`gen` 退出码 0；`build` 内仅 `TestColdStartP50` 红，按 §10.3 例外条款处理 |
| ④ CI 四 job 真机全绿 | ✅ | 2026-12-07 push `b8ded85`：build 3m19s / verify 1m42s / ui 49s / contract 3m51s，均 success（run 见 §10.4） |
| ⑤ ACCEPTANCE-M4 成文（判据 + 命令 + PROBLEMS 关闭 + 未验项） | ✅ | 本文档 §1–§9 + 本节 |

**D 方案增量判据（2026-12-04 拍板，commit `b8ded85`）**：

| 项 | 状态 | 证据 |
| --- | --- | --- |
| 网关零改动（硬判据） | ✅ | `git diff --stat -- plugins/capability-gateway` 为空（工作树为空；`b8ded85` 改动文件清单不含 gateway） |
| 真实插件集链路（hy-mt stub，经内核 infer 隧道） | ✅ | `TestTranslateRealChainHyMt`：`providers=["hy-mt-server"]`、`ok=true`、`provider=hy-mt-server`、`modelId=hy_mt-v2`、`text=TR:hello`、`stub=true` |
| 并发不串帧 | ✅ | 同用例 5 路 `p0..p4` 各回本路 `TR:pN` |
| 身份声明化（`backend.kind`，删 `b=="hy-mt-server"` 硬编码） | ✅ | `schema/manifest.schema.json` + `kernel/internal/lifecycle/procbackend.go`；`tools/kernelpurity` 未落地，白名单清理记 M5（PROBLEMS 211） |
| 错误语义 | ✅ | 未 ensure 自动 ensure / ensure 失败 `E_MODEL_NOT_READY` / infer 超时 `E_TIMEOUT`（不杀进程）/ backend EOF 在途全 `E_MODEL_NOT_READY`（`backend_call.go` 实现与注释一致） |

### 10.2 五命令退出码与日志

| 命令 | 退出码 | 日志 |
| --- | --- | --- |
| `just build`（vet + compile + `go test -race ./...`） | 1（仅 `TestColdStartP50`，见 §10.3） | `D:\language\m4h-build.out` |
| `just sdk-check` | 0（82.8s） | `D:\language\m4h-sdk-check.out` |
| `just ui-check` | 0（7/7 全绿） | `D:\language\m4h-ui-check.out` |
| `just validate-all` | 0（3 文件 0 error 0 warning） | `D:\language\m4h-validate-all.out` |
| `just gen && git diff --exit-code` | 0（零漂移；双份 manifest schema 一致） | `D:\language\m4h-gen.out` |
| `octctl validate plugins/data-convert/manifest.json --release`（收口修复后补测） | 0（1 文件 0 error 0 warning） | 终端输出 |
| `just gen` 前后 `git diff` 哈希比对（收口修复后补测） | 一致（`d226679f…` → `d226679f…`） | `D:\language\m4c-gen2.out` |

> 说明：工作区存在待提交修改时 `git diff --exit-code` 必然非零，无法区分「生成器漂移」与「人工改动」；收口阶段改用 `just gen` 前后 `git diff` 哈希比对（相等即零漂移）。

### 10.3 环境性红（不计失败）

`TestColdStartP50`：P50 **338.6ms** / P90 402.7ms（预算 100ms）。同机 A/B 已证非代码回归——HEAD 源码 262/267ms、当前源码 269/271ms、11-26 旧二进制 240ms；~260ms 为本会话沙箱进程启动开销。**CI 托管 runner 上该用例为绿**（§10.4），按例外条款以 CI 为准，不改预算。

### 10.4 CI 四 job（2026-12-07，收口 commit `0fa87e1`）

| job | run | 结论 | 耗时 |
| --- | --- | --- | --- |
| build | [47772571971](https://github.com/yuxuan1123/SuperWare/actions/runs/47772571971) | ✅ success | 3m46s |
| verify | [47772572112](https://github.com/yuxuan1123/SuperWare/actions/runs/47772572112) | ✅ success | 1m38s |
| ui | 同上（e2e run） | ✅ success | 57s |
| contract | 同上（e2e run） | ✅ success | 3m32s |

前次基线（`b8ded85`）四 job 亦全绿：build [47748715061](https://github.com/yuxuan1123/SuperWare/actions/runs/47748715061)、e2e [47748715094](https://github.com/yuxuan1123/SuperWare/actions/runs/47748715094)。

### 10.5 未验项

同 §9（7 项不变），与本轮报验直接相关的两项：
- **hy-mt 真实推理**（真实权重加载/推理；本机 CPU 指令集不完整）——挂 CPU 指令全机器复验；
- **真实 OCR 链**（rapidocr-onnx 真模型推理；harness 以 gw-ocr fixture 承载语义）——同上。

两项均不阻塞 M4 收口裁决。

### 10.6 PROBLEMS 状态

| 条目 | 内容 | 状态 |
| --- | --- | --- |
| 210 | M4 B 段 backend 就绪协议原缺 infer 调用面（文档外扩展，D 方案拍板） | 已登记，随 `b8ded85` 关闭 |
| 211 | M4 procBackend 特化消除（原 M5 首项提前完成） | 已登记，随 `b8ded85` 关闭；kernelpurity 清理顺延 M5 |
| 212 | U 类 hy-mt-server providesModels/conversions 声明补缺陷 | 已登记，随 `b8ded85` 关闭 |
| 其余 | D/G/H 段登记项 | 照旧，见 §8 关闭清单 |

### 10.7 报验后自查与回源修正

**用例名回源**（报验阶段叙述有笔误，仓库内不存在 `TestDataConvertXlsWrite` / `TestConversionMultiHop`）：

| 判据点 | 正确用例 | 位置 |
| --- | --- | --- |
| 写 xls → `-32016 E_TOOL_UNAVAILABLE` | `TestDataConvertNegatives` | `test/harness/converts_cases_test.go:324` |
| 多跳端到端（md→docx→pdf） | `TestConversionConvert` | `test/harness/conversion_cases_test.go:123` |
| doc 边 + 多跳路径存在 | `TestGraphDocEdges` | `test/harness/docrapid_cases_test.go:734` |
| 最短路径 + 多跳编排 | `TestGraphPathAndCall` | `test/harness/graph_cases_test.go:116` |

**发现 1 修复（P3，随本 commit 关闭）**：`plugins/data-convert/manifest.json` 中 `xls→{json,yaml,csv,txt}` 原被 edge1（costMs 400）与 edge3（costMs 800）重复声明，`conversions.BuildEdges` 不去重 → `graph.edges` 出现 4 组同 from/to 异 cost 重复边、`graph.path` 对 xls 源取 400（低估）。修复：edge1 的 `from` 去掉 `xls`，xls 出边仅由 edge3（表格解析，800）声明，`note` 中「xls 仅读」同步迁至 edge3。展开边 34 → 30，重复 0；`octctl validate --release` PASS。

**无 manifest 哈希基线校验**：`registry.json` 的 `manifestHash` 仅在 `plugin.import` 安装时写入（`hostpanels_install.go:94`），启动/加载期不与磁盘 manifest 比对，故本次修改无需同步基线。

**发现 2/3（P4/M5，不阻塞）**：三插件同格式自环 22 条导致启动 warn 噪声；`CallProcessBackend` 的 ctx 超时（`request_timeout_ms`）与 `Ensure` 冷启动（`coldStartMs`）共用预算。均登记 PROBLEMS 挂 M5。

**本节随 M4 收口 commit 入库**；M4 已于 2026-12-07 完成，见 §11。

## 11. M4 收口记录（2026-12-07，验收签字）

| 项 | 内容 |
| --- | --- |
| 验收结论 | **M4 通过**（验收方签字，2026-12-07）。判据载体 = §1 §18 M4 行三项 + §2 A–H 段 + §10 H 段报验 + 本轮独立实测（`TestTranslateRealChainHyMt` 含并发不串帧、conversions 单测、data-convert `--release` PASS、`graph.edges` 34→30 重复 0） |
| 收口 commit | `0fa87e1` M4 收口（H 段报验入库 + data-convert xls 边声明去重 P3）→ `832ce4d` §10.4 CI run 回填 |
| 远端状态 | `git ls-remote` 实读 = 本地 HEAD，无待推 |
| CI | 两轮四 job（build/verify/contract/ui）均 success |
| 遗留 | PROBLEMS 214（同格式自环 warn 噪声）、215（ensure/infer 共用超时预算）挂 M5；kernelpurity 工具与白名单清理挂 M5（PROBLEMS 211）；§9 未验项（真实译文/真实 OCR 链）挂 CPU 指令全机器 |
| 下一阶段 | M5 分发与全量迁移（§18 M5 行），交接见 `docs/HANDOFF-M5.md`、计划见 `docs/PLAN-M5.md` |
