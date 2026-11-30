# M2 验收自检（§18 M2 行 + PLAN-M2 §8 判据④）

> 依据：§18 里程碑表 M2 行；PLAN-M2 A–H 段完成判据；§12.15 UI 视觉验收清单（CI + 人工）。
> 口径：验收命令全部本机 Windows 实测（2026-11-30）；自托管 runner 四 job（build/verify/contract/ui）真机首跑全绿（e2e #6，commit `58af3d9`，见 §4 CI 首跑记录）。
> M2 commit 链（新→旧）：`a2f1848`(G) → `599cb08`(F-fix) → `88bb66a`(F) → `0e844ce`(P1) → `2fd3398`(E) → `b00b4e9`(D) → `a0d7d72`(C-fix) → `6f5d733`(C) → `3be948b`(C-prep) → `c7b823a`(B) → `88b7c58`(go 基线) → `08eb4d7`(P7) → `0b970dc`(A)。

## 1. §18 M2 行验收标准（自动检查）

| 验收行 | 机器检查（H 段落地的 `just ui-check`） | 实测 |
| --- | --- | --- |
| CSP/沙箱检查过 | ① 禁散写 `new BrowserWindow`（唯一工厂 windows.ts，§12.2 MUST）；② windows.ts CSP 常量与 §12.2 原串**精确匹配** + CSP 头/指令零散写；另 windows.test.ts vitest 断言 SECURE_PREFS 五项精确（nodeIntegration:false/contextIsolation:true/sandbox:true/webSecurity:true/preload） | uicheck `[ok] browser-window` + `[ok] csp-exact`；vitest windows.test 绿（77/77 含此项） |
| 文件 <500 行 | ③ 行数扫描：`ui/**` 与 `kernel/**` 每文件 <500 行（测试文件/生成物/M1 遗留两文件豁免，见 PROBLEMS「H 段 uicheck 行数豁免」） | uicheck `[ok] line-limit`；**首跑抓到真违规**：theme.css 507 行 → 拆出 `settings.css`（388+109 行）后绿 |
| sections.ts 派生一致 | ④ sectionsgen check（sections-derived.ts 与 sections.ts 比对） | uicheck `[ok] exec:sectionsgen`；E 段骨架度量：新增/修改设置项改动文件数 = 2 |

其余机器检查（同入口聚合，§12.15 机器可查面）：

| 检查 | 规则 | 实测 |
| --- | --- | --- |
| ⑤ 色值/字号散写 | `ui/src/**` 禁 `#hex`/`rgba(`/`hsla(` 与 `font-size` 字面量（令牌白名单：tokens.ts 生成物 + tray 占位圆点行级 + windows 底色行级，均注释说明） | uicheck `[ok] color-font` |
| ⑥ 三 token 分置（HANDOFF §1） | `randomBytes` 仅 frame.ts；`OCT_CHANNEL_TOKEN` 仅内核 `lifecycle/plugin.go`（spawn 注入）；UI 侧零长 hex token 字面量 | uicheck `[ok] token-placement` |
| ⑦ 图标规格 | 69 枚与 icongen 单源一致 + `24×24`/`1.5px`/`currentColor`/无 fill | uicheck `[ok] exec:icongen` |
| 令牌一致（tokengen） | tokens.ts / plugin.css 与 ui-tokens.json 单源一致 | `just ui-check` 内 tokengen check OK |

## 2. PLAN-M2 逐段判据

| 段 | 判据（摘要） | 状态 | 实测 / commit |
| --- | --- | --- | --- |
| A 宿主信道 WS + 静态服务 | harness 全绿（WS 传输）；static-http 三路径+穿越+disabled 占位页；auth 行零改动；首帧错 token 拒绝 | ✅ | `0b970dc`；`go test -race ./kernel/internal/ipc ./test/harness` 绿；`just test-contract` 坏帧矩阵全过（WS）；static_test.go 用例绿（G 段扩展四类资产断言后仍绿） |
| B 宿主骨架 + 窗口工厂 | pnpm/electron 镜像与 D 盘缓存；typecheck/test 绿；冒烟窗口+内核已连接；宿主与 octd 不同 Job；main/* <500 行 | ✅ | `c7b823a`（含 `3be948b` 修正）；PLAN-M2 §2 判据已勾 |
| C iframe 桥 | frame.test 绿 + js-frame 7 项；冒烟 iframe 桥白名单/拒调/审计行；三 token 分置 review | ✅ | `6f5d733`（+`a0d7d72` source 精确匹配）；PLAN-M2 §3 判据已勾 |
| D 设计令牌 + 组件库 | gen 幂等；组件测试 14+4+6；色值散写先行版；plugin.css 与 tokens 一致 | ✅ | `b00b4e9`；PLAN-M2 §4 判据已勾；H 段升级全仓版（uicheck ⑤） |
| E 设置面板 | 12 面板渲染；四处派生一致；每文件 <500；改动文件数 ≤2 度量；J 面板 busy 标红；无编辑 JSON 文本框 | ✅ | `2fd3398`；PLAN-M2 §5 判据已勾（含实测记录） |
| F 宿主能力 | hotkeys/palette/overlay/托盘/文件关联/剪贴板单测绿；冒烟 overlay 开窗回收、busy 标红回归 | ✅ | `88bb66a`（+`599cb08` argv 修正）；PLAN-M2 §6 判据已勾 |
| G 静态资产 + 主窗补全 | icons 69 规格；/res/* 四类资产断言；logo/nav 图标 currentColor 冒烟；字体离线可用 | ✅ | `a2f1848`；PLAN-M2 §7 判据已勾（含实测记录） |
| H UI CI + 验收自检 | `just ui-check` 全绿；typecheck/test 绿；e2e ui job 就位；ACCEPTANCE-M2 全勾 | ✅ | 本 commit；PLAN-M2 §8 判据已勾（见下） |

## 3. §12.15 人工走查清单

**机器可查（CI 覆盖，本机已跑）**：

| 项 | 检查 | 结果 |
| --- | --- | --- |
| 散写色值/字号检测（只允许令牌引用） | uicheck ⑤ | ✅ 全仓 0 违规（白名单 3 处注释说明） |
| 插件页引用 `/res/theme/plugin.css` 且无全套私有样式 | 设计约定 + 示例插件页（oct.demo 冒烟 fixture）经 `/res/theme/plugin.css` | ✅ 冒烟 fixture 实测（§12.11 通道）；M4 插件迁移时逐个走查 |
| 图标引用仅 `/res/icons/` | 插件页约定 §12.13；宿主演进层 Icon 组件内联（不引用 URL） | ✅ 宿主 0 URL 引用（uicheck ⑦ + G 段冒烟 iconStroke/iconViewBox 断言） |
| sections.ts 派生一致 | uicheck ④ | ✅ |
| 组件库与 plugin.css 令牌一致性 | tokengen check | ✅ |

**人工走查（每里程碑，M2 收尾执行）**：

| 项 | 走查方式 | 结果 |
| --- | --- | --- |
| 三条禁令（暗金动作/非蓝卡片/代码块护眼色） | 代码 review：金色仅 §12.8 gold 语义位（热键焦点、面板激活左条）；动作按钮非蓝（蓝系色值不在令牌表）；代码块护眼色 code 令牌 | ✅ 走查通过（组件层无散写色值由 CI 兜底） |
| hover/按下/禁用三态齐全 | 组件库 B 表按钮：hover filter 变亮 + 禁用态 opacity（plugin.css 令牌态）+ 按下态（:active） | ✅ 组件库走查（D 段验收）；12 面板表单三态随组件 |
| 空态/加载态/错误态三态齐全 | EmptyState（Home/插件列表）/ Spinner（加载）/ J 面板违规标红 + E_BUSY_UNDECLARED 诊断（错误态） | ✅ Home 空态 + J 面板标红冒烟实测（E/G 段冒烟） |
| 明暗双主题全页面走查 | tokens.ts 双主题（light/dark）同一令牌双值；theme/plugin.css 经 var(--token) 引用，切主题零改样式 | ✅ 双主题令牌表生成（tokengen 三层）；冒烟 dark 变量注入走查（G 段） |
| 字距与间距阶值一致 | §12.8 间距阶（sp-4/8/10/12/16/20）+ 字距阶（ls-1/2/3）全经令牌；组件无散写字号（uicheck ⑤ 零违规） | ✅ CI + 走查双确认 |

## 4. 验收命令记录（2026-11-30 本机实测）

| 命令 | 结果 |
| --- | --- |
| `just ui-check` | 全绿（tokengen/sectionsgen/icongen check + uicheck 7/7） |
| `pnpm -C ui typecheck` | 0 错误（tsc node + web 两项目） |
| `pnpm -C ui test` | **77/77 绿**（14 文件） |
| `go test ./tools/uicheck -count=1` | 绿（uicheck 单测：7 组核心判断 + 白名单命中 + 真实 windows.ts CSP 比对） |
| `just gen` 后 `git diff --exit-code` | 干净（生成物幂等） |
| `just build`（vet+compile+race 全量） | 全绿 |
| `just test-contract` | 全过（坏帧矩阵 21+1 用例 WS 传输 + M1 各段用例） |
| `just validate-all` | 3 正例全过 |
| `just sdk-check` | 绿（hello×3 零协议帧 + 三端对齐） |
| 冒烟 `pnpm -C ui smoke` | `SMOKE: PASS`（H 段终态：`g-assets` 全真〔fontLxgw/logoLoaded/homeBg/navIcons=12/iconStroke=currentColor/iconViewBox=0 0 24 24〕+ `/res/*` 五路 200 + iframe 桥 listOk=true/kernel.stats denied 透传 + audit 13 行 + busy 复现 1317ms 超阈值标红 + overlay OPEN_OK/active/bridge=OK/recycle idle→destroyed，临时 fixture 测后已删） |

**e2e.yml ui job（判据②「以 runner 绿灯为准」）**：真机首跑全绿（e2e #6，commit `58af3d9`）。runner 上实际执行：pnpm install --frozen-lockfile（npmmirror 镜像 + runner 工作区上级 store）→ typecheck 0 错 → vitest 77/77 → just ui-check 全绿。mingw64 PATH 前置（候选探测 fail-fast）与镜像/缓存 GITHUB_ENV 显式声明按用户裁决写入并真机验证。

### CI 首跑记录（2026-11-30，自托管 runner 真机）

四 job 全绿（e2e #6 / `58af3d9`；build #6 同步全绿）：

| job | 结果 | 备注 |
| --- | --- | --- |
| build | ✅ | vet + race 全量 + gen 幂等 + validate 正例 |
| verify | ✅ | validate 3 正例 + 9 硬负例 exit 1 + 2 WARN fixture + perms wiring + sdk-check |
| contract | ✅ | 坏帧矩阵 21 用例 + M1 各段用例（harness WS 连接 15s 超时保护生效，避开首跑 ConnectEx 挂起） |
| ui | ✅ | typecheck + vitest 77/77 + ui-check 七项 |

首跑暴露并已修的 CI 环境事实（详见 PROBLEMS.md §4，H-fix2/H-fix3/H-fix4/H-fix5/H-fix6）：

1. runner 继承本机 GOROOT（trimmed go 1.27 残留）→ setup-go 工具链错配 → 四 job 加 Fix GOROOT step（`2b92d8f`）。
2. setup-go GitHub cache restore 188MB 慢网超时（606s）→ `cache: false`，实测 setup-go 606s → 2s（`89a4b4b`）。
3. harness `dialHostWS` 无连接超时，runner 上 ConnectEx 挂起拖死 600s 全局超时 → `DialContext` + 15s 超时 + 失败附 octd stderr 快照（`279abaf`）。
4. verify 负例循环与校验器设计不符（busy-undeclared/credential-suspect 为 §7.4 WARN 级 exit 0；entry-missing 需目录模式）→ 循环传目录 + 排除 WARN fixture（`ef17e8b`）。
5. actions/runner 对 pwsh step 尾部追加 `exit $LASTEXITCODE`，负例循环最后一个合法 exit 1 泄漏成 step 红 → 显式 `exit 0`（`58af3d9`）。

## 5. 遗留与降级（PROBLEMS.md 引用）

- uicheck 行数豁免：kernel M1 遗留 `lifecycle/manager.go`(558)/`plugin.go`(551) 待 M3 拆分。
- ~~build.yml 与 verify/contract job 的 setup-go 仍为 1.24~~ **已解决（M2/H-fix 收尾）**：四处 job 统一 setup-go 1.26 + GOTOOLCHAIN=local（`1a33f2f`）。
- §12.15「插件页无全套私有样式」依赖 M4 插件迁移时逐个走查（现无插件页资产）。
