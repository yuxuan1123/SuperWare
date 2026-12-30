# SuperWare 唯一构建入口（设计文档 §4.1 / §4.4）
# 目标清单（§4.4）：gen / build / validate / dev-build / test-contract /
# test-perms / sdk-check / release
# dev-build：Go 插件开发态构建（§7.1）；validate：octctl 校验；test-contract：坏帧矩阵 harness；
# test-perms：权限接线表静态检查（§13.2）；sdk-check：hello×3 零协议帧 + 三端对齐（§11）
# Windows 上 recipe 经 cmd.exe 执行（M1 收尾：本机无 sh，显式声明避免 just 找不到 shell）
set windows-shell := ["cmd.exe", "/C"]

# M6 C1 瘦身：Go 插件构建统一 -trimpath -ldflags "-s -w"（octd 另经 tools/buildinfo 注入版本/commit）
goflags := '-trimpath -ldflags "-s -w"'

# 默认：列出全部 recipe
default:
    @just --list

# 从 schema/ 单源重新生成协议产物（幂等；生成物勿手改，CI 以 git diff --exit-code 校验一致）
# 末行：子窗桥分发件（§12.3 方式 2）resources/oct-frame.js 由 sdk/js-frame/ 单源复制，
# 消除 M4 登记的双源漂移风险（PROBLEMS「U 类 oct-frame.js 复制分发」）。
gen:
    go run ./tools/protogen all
    go run ./tools/tokengen all
    go run ./tools/sectionsgen all
    go run ./tools/icongen all
    copy sdk\js-frame\oct-frame.js resources\oct-frame.js /Y

# 设计令牌一致性检查（§12.8 单源：tokens.ts/plugin.css 与 ui-tokens.json 比对，CI 用）
ui-check-tokens:
    go run ./tools/tokengen check

# 设置面板四处派生一致性检查（§12.4 末行：sections-derived.ts 与 sections.ts 比对，CI 用）
ui-check-sections:
    go run ./tools/sectionsgen check

# 图标集一致性检查（§12.13：69 枚与 icongen 单源比对，CI 用）
ui-check-icons:
    go run ./tools/icongen check

# UI 一站式检查（PLAN-M2 §8 七项单一入口，§12.15 机器可查 + §18 M2 验收行，CI 用）：
# uicheck（BrowserWindow 散写/CSP 精确/行数/色值字号/三 token 分置 + 内部 exec
# sectionsgen check 与 icongen check）+ tokengen 令牌一致。
ui-check: ui-check-tokens ui-check-sections ui-check-icons
    go run ./tools/uicheck

# 内核纯净度静态检查（PROBLEMS 211 / PLAN-M5 段 0）：内核源码禁插件 id 字面量
# （身份须由 manifest backend.kind / providesModels 声明驱动）+ 禁绝对路径字面量。
# 白名单：行级 `// purity:allow <理由>`，文件级见 tools/kernelpurity/main.go allowFiles。
kernelpurity:
    go run ./tools/kernelpurity

# SBOM 生成（M5 段 H）：离线读本机依赖事实（Go 模块表 / ui pnpm 生产依赖树 /
# Python 锁文件与 provider 第三方 import 静态扫描），不下载第三方 SBOM 工具。
# 产物 build/sbom/sbom.json（/build/ 已被 .gitignore 覆盖，不入库）；CI release.yml
# 的 sbom job 上传 artifact（名称 sbom-<sha>，不自动发 release）。详见 docs/SBOM.md。
sbom:
    go run ./tools/sbomgen -out build/sbom

# 全套构建门禁（§4.4）：vet + 编译 + race 测试
# 注意：本机缺 gcc 时 -race 不可跑，CI 自托管 runner 需预装 mingw（见 docs/PROBLEMS.md）
build: vet compile test

vet:
    go vet ./...

compile:
    go build ./...

# race 测试排除 test/harness：harness 是集成用例（真实 octd/插件进程 + WS RPC），
# 由 e2e contract job 的 `just test-contract`（非 race）全量承担；build job 只做
# 包级 race。新增顶层 Go 包须加进下列包集合（build.yml 有守卫步骤防逃逸）。
test:
    go test -race ./examples/... ./kernel/... ./plugins/... ./sdk/... ./tools/...

# 格式化全部 Go 源码
fmt:
    gofmt -w .

# Go 插件开发态构建（§7.1：发布包必须携带预编译 .exe；开发态经此构建，
# entry 相对路径指向产物）。产出 build/plugins/<id>/{<id>.exe,manifest.json}
# + M4 B 段 hy-mt-server（backend 脚本 + manifest，非编译产物直接拷贝）
# + M4 C 段三工具插件（data/image/media-convert）。
dev-build:
    go build {{goflags}} -o build/plugins/oct.hello-go/oct.hello-go.exe ./examples/hello-go
    copy examples\hello-go\manifest.json build\plugins\oct.hello-go\manifest.json /Y
    if not exist build\plugins\hy-mt-server mkdir build\plugins\hy-mt-server
    copy plugins\hy-mt-server\manifest.json build\plugins\hy-mt-server\manifest.json /Y
    copy plugins\hy-mt-server\hy_mt_server.py build\plugins\hy-mt-server\hy_mt_server.py /Y
    if not exist build\plugins\data-convert mkdir build\plugins\data-convert
    go build {{goflags}} -o build/plugins/data-convert/data-convert.exe ./plugins/data-convert
    copy plugins\data-convert\manifest.json build\plugins\data-convert\manifest.json /Y
    if not exist build\plugins\image-convert mkdir build\plugins\image-convert
    go build {{goflags}} -o build/plugins/image-convert/image-convert.exe ./plugins/image-convert
    copy plugins\image-convert\manifest.json build\plugins\image-convert\manifest.json /Y
    if not exist build\plugins\media-convert mkdir build\plugins\media-convert
    go build {{goflags}} -o build/plugins/media-convert/media-convert.exe ./plugins/media-convert
    copy plugins\media-convert\manifest.json build\plugins\media-convert\manifest.json /Y
    if not exist build\plugins\rapidocr-onnx mkdir build\plugins\rapidocr-onnx
    go build {{goflags}} -o build/plugins/rapidocr-onnx/rapidocr-onnx.exe ./plugins/rapidocr-onnx
    copy plugins\rapidocr-onnx\manifest.json build\plugins\rapidocr-onnx\manifest.json /Y
    copy plugins\rapidocr-onnx\dict.txt build\plugins\rapidocr-onnx\dict.txt /Y
    if not exist build\plugins\doc-convert mkdir build\plugins\doc-convert
    copy plugins\doc-convert\manifest.json build\plugins\doc-convert\manifest.json /Y
    copy plugins\doc-convert\main.py build\plugins\doc-convert\main.py /Y
    copy plugins\doc-convert\convert.py build\plugins\doc-convert\convert.py /Y
    copy plugins\doc-convert\docx_post.py build\plugins\doc-convert\docx_post.py /Y
    copy plugins\doc-convert\requirements.txt build\plugins\doc-convert\requirements.txt /Y
    copy plugins\doc-convert\start.lock build\plugins\doc-convert\start.lock /Y
    if not exist build\plugins\conversion mkdir build\plugins\conversion
    go build {{goflags}} -o build/plugins/conversion/conversion.exe ./plugins/conversion
    copy plugins\conversion\manifest.json build\plugins\conversion\manifest.json /Y
    if not exist build\plugins\capability-gateway mkdir build\plugins\capability-gateway
    go build {{goflags}} -o build/plugins/capability-gateway/capability-gateway.exe ./plugins/capability-gateway
    copy plugins\capability-gateway\manifest.json build\plugins\capability-gateway\manifest.json /Y
    if not exist build\plugins\translate mkdir build\plugins\translate
    go build {{goflags}} -o build/plugins/translate/translate.exe ./plugins/translate
    copy plugins\translate\manifest.json build\plugins\translate\manifest.json /Y
    rem ---- M5 段 D：插件 batch 1（tree / hashcheck / hardware / browser / screenlock / mdeditor）----
    if not exist build\plugins\tree mkdir build\plugins\tree
    go build {{goflags}} -o build/plugins/tree/tree.exe ./plugins/tree
    copy plugins\tree\manifest.json build\plugins\tree\manifest.json /Y
    if exist build\plugins\tree\ui rmdir /s /q build\plugins\tree\ui
    xcopy plugins\tree\ui build\plugins\tree\ui /E /I /Y >NUL
    if not exist build\plugins\hashcheck mkdir build\plugins\hashcheck
    go build {{goflags}} -o build/plugins/hashcheck/hashcheck.exe ./plugins/hashcheck
    copy plugins\hashcheck\manifest.json build\plugins\hashcheck\manifest.json /Y
    if exist build\plugins\hashcheck\ui rmdir /s /q build\plugins\hashcheck\ui
    xcopy plugins\hashcheck\ui build\plugins\hashcheck\ui /E /I /Y >NUL
    if not exist build\plugins\hardware mkdir build\plugins\hardware
    go build {{goflags}} -o build/plugins/hardware/hardware.exe ./plugins/hardware
    copy plugins\hardware\manifest.json build\plugins\hardware\manifest.json /Y
    if exist build\plugins\hardware\ui rmdir /s /q build\plugins\hardware\ui
    xcopy plugins\hardware\ui build\plugins\hardware\ui /E /I /Y >NUL
    if not exist build\plugins\browser mkdir build\plugins\browser
    copy plugins\browser\manifest.json build\plugins\browser\manifest.json /Y
    copy plugins\browser\main.js build\plugins\browser\main.js /Y
    if exist build\plugins\browser\ui rmdir /s /q build\plugins\browser\ui
    xcopy plugins\browser\ui build\plugins\browser\ui /E /I /Y >NUL
    if exist build\plugins\browser\oct-sdk rmdir /s /q build\plugins\browser\oct-sdk
    xcopy sdk\node\oct-sdk build\plugins\browser\oct-sdk /E /I /Y >NUL
    if not exist build\plugins\screenlock mkdir build\plugins\screenlock
    copy plugins\screenlock\manifest.json build\plugins\screenlock\manifest.json /Y
    copy plugins\screenlock\main.js build\plugins\screenlock\main.js /Y
    copy plugins\screenlock\lock.ps1 build\plugins\screenlock\lock.ps1 /Y
    if exist build\plugins\screenlock\ui rmdir /s /q build\plugins\screenlock\ui
    xcopy plugins\screenlock\ui build\plugins\screenlock\ui /E /I /Y >NUL
    if exist build\plugins\screenlock\oct-sdk rmdir /s /q build\plugins\screenlock\oct-sdk
    xcopy sdk\node\oct-sdk build\plugins\screenlock\oct-sdk /E /I /Y >NUL
    if not exist build\plugins\mdeditor mkdir build\plugins\mdeditor
    go build {{goflags}} -o build/plugins/mdeditor/mdeditor.exe ./plugins/mdeditor
    copy plugins\mdeditor\manifest.json build\plugins\mdeditor\manifest.json /Y
    if exist build\plugins\mdeditor\ui rmdir /s /q build\plugins\mdeditor\ui
    xcopy plugins\mdeditor\ui build\plugins\mdeditor\ui /E /I /Y >NUL
    rem ---- M5 段 E：插件 batch 2（home / colorpicker / colorpicker_overlay / translate_overlay / seat-query）----
    if not exist build\plugins\home mkdir build\plugins\home
    go build {{goflags}} -o build/plugins/home/home.exe ./plugins/home
    copy plugins\home\manifest.json build\plugins\home\manifest.json /Y
    copy plugins\home\blackout.ps1 build\plugins\home\blackout.ps1 /Y
    if exist build\plugins\home\ui rmdir /s /q build\plugins\home\ui
    xcopy plugins\home\ui build\plugins\home\ui /E /I /Y >NUL
    if not exist build\plugins\colorpicker mkdir build\plugins\colorpicker
    go build {{goflags}} -o build/plugins/colorpicker/colorpicker.exe ./plugins/colorpicker
    copy plugins\colorpicker\manifest.json build\plugins\colorpicker\manifest.json /Y
    if exist build\plugins\colorpicker\ui rmdir /s /q build\plugins\colorpicker\ui
    xcopy plugins\colorpicker\ui build\plugins\colorpicker\ui /E /I /Y >NUL
    if not exist build\plugins\colorpicker_overlay mkdir build\plugins\colorpicker_overlay
    copy plugins\colorpicker_overlay\manifest.json build\plugins\colorpicker_overlay\manifest.json /Y
    copy plugins\colorpicker_overlay\main.js build\plugins\colorpicker_overlay\main.js /Y
    if exist build\plugins\colorpicker_overlay\ui rmdir /s /q build\plugins\colorpicker_overlay\ui
    xcopy plugins\colorpicker_overlay\ui build\plugins\colorpicker_overlay\ui /E /I /Y >NUL
    if exist build\plugins\colorpicker_overlay\oct-sdk rmdir /s /q build\plugins\colorpicker_overlay\oct-sdk
    xcopy sdk\node\oct-sdk build\plugins\colorpicker_overlay\oct-sdk /E /I /Y >NUL
    if not exist build\plugins\translate_overlay mkdir build\plugins\translate_overlay
    copy plugins\translate_overlay\manifest.json build\plugins\translate_overlay\manifest.json /Y
    copy plugins\translate_overlay\main.js build\plugins\translate_overlay\main.js /Y
    if exist build\plugins\translate_overlay\ui rmdir /s /q build\plugins\translate_overlay\ui
    xcopy plugins\translate_overlay\ui build\plugins\translate_overlay\ui /E /I /Y >NUL
    if exist build\plugins\translate_overlay\oct-sdk rmdir /s /q build\plugins\translate_overlay\oct-sdk
    xcopy sdk\node\oct-sdk build\plugins\translate_overlay\oct-sdk /E /I /Y >NUL
    if not exist build\plugins\seat-query mkdir build\plugins\seat-query
    go build {{goflags}} -o build/plugins/seat-query/seat-query.exe ./plugins/seat-query
    copy plugins\seat-query\manifest.json build\plugins\seat-query\manifest.json /Y
    copy plugins\seat-query\_xlsx_to_json.py build\plugins\seat-query\_xlsx_to_json.py /Y
    if exist build\plugins\seat-query\ui rmdir /s /q build\plugins\seat-query\ui
    xcopy plugins\seat-query\ui build\plugins\seat-query\ui /E /I /Y >NUL
    rem ---- M5 段 F：插件 batch 3（napi_rs_tool / proxy / sync / oim）----
    if not exist build\plugins\napi_rs_tool mkdir build\plugins\napi_rs_tool
    copy plugins\napi_rs_tool\manifest.json build\plugins\napi_rs_tool\manifest.json /Y
    copy plugins\napi_rs_tool\main.js build\plugins\napi_rs_tool\main.js /Y
    if exist build\plugins\napi_rs_tool\oct-sdk rmdir /s /q build\plugins\napi_rs_tool\oct-sdk
    xcopy sdk\node\oct-sdk build\plugins\napi_rs_tool\oct-sdk /E /I /Y >NUL
    if not exist build\plugins\proxy mkdir build\plugins\proxy
    go build {{goflags}} -o build/plugins/proxy/proxy.exe ./plugins/proxy
    copy plugins\proxy\manifest.json build\plugins\proxy\manifest.json /Y
    if exist build\plugins\proxy\ui rmdir /s /q build\plugins\proxy\ui
    xcopy plugins\proxy\ui build\plugins\proxy\ui /E /I /Y >NUL
    if not exist build\plugins\sync mkdir build\plugins\sync
    go build {{goflags}} -o build/plugins/sync/sync.exe ./plugins/sync
    copy plugins\sync\manifest.json build\plugins\sync\manifest.json /Y
    if exist build\plugins\sync\ui rmdir /s /q build\plugins\sync\ui
    xcopy plugins\sync\ui build\plugins\sync\ui /E /I /Y >NUL
    if not exist build\plugins\oim mkdir build\plugins\oim
    go build {{goflags}} -o build/plugins/oim/oim.exe ./plugins/oim
    copy plugins\oim\manifest.json build\plugins\oim\manifest.json /Y
    if exist build\plugins\oim\ui rmdir /s /q build\plugins\oim\ui
    xcopy plugins\oim\ui build\plugins\oim\ui /E /I /Y >NUL
    rem ---- M5 段 G：模型 provider 3 个（opus-mt-server / sherpa-onnx / moss-tts-onnx）----
    if not exist build\plugins\opus-mt-server mkdir build\plugins\opus-mt-server
    copy plugins\opus-mt-server\manifest.json build\plugins\opus-mt-server\manifest.json /Y
    copy plugins\opus-mt-server\main.py build\plugins\opus-mt-server\main.py /Y
    copy plugins\opus-mt-server\convert.py build\plugins\opus-mt-server\convert.py /Y
    if not exist build\plugins\sherpa-onnx mkdir build\plugins\sherpa-onnx
    copy plugins\sherpa-onnx\manifest.json build\plugins\sherpa-onnx\manifest.json /Y
    copy plugins\sherpa-onnx\main.py build\plugins\sherpa-onnx\main.py /Y
    copy plugins\sherpa-onnx\convert.py build\plugins\sherpa-onnx\convert.py /Y
    if not exist build\plugins\moss-tts-onnx mkdir build\plugins\moss-tts-onnx
    copy plugins\moss-tts-onnx\manifest.json build\plugins\moss-tts-onnx\manifest.json /Y
    copy plugins\moss-tts-onnx\main.py build\plugins\moss-tts-onnx\main.py /Y
    copy plugins\moss-tts-onnx\convert.py build\plugins\moss-tts-onnx\convert.py /Y
    rem ---- M6 段 D1：netwatch（1.0 迁移，28 插件矩阵）----
    if not exist build\plugins\netwatch mkdir build\plugins\netwatch
    copy plugins\netwatch\manifest.json build\plugins\netwatch\manifest.json /Y
    copy plugins\netwatch\main.js build\plugins\netwatch\main.js /Y
    copy plugins\netwatch\README.md build\plugins\netwatch\README.md /Y
    if exist build\plugins\netwatch\ui rmdir /s /q build\plugins\netwatch\ui
    xcopy plugins\netwatch\ui build\plugins\netwatch\ui /E /I /Y >NUL
    if exist build\plugins\netwatch\oct-sdk rmdir /s /q build\plugins\netwatch\oct-sdk
    xcopy sdk\node\oct-sdk build\plugins\netwatch\oct-sdk /E /I /Y >NUL

# 打包插件分发包 .octx（M5 段 A，裁决 2/6；格式见 docs/SPEC-OCTX.md）：
# 打包源 = dev-build 产出的 build/plugins/<id>（含预编译 .exe 与 nativeLibs）；
# 产物落 build/dist/<id>-<version>.octx（version 从 build/plugins/<id>/manifest.json 读取；不入库）。
# 用法：just pack translate —— 打单个插件；just pack-all —— 打全部 dev-build 插件。
pack id: dev-build
    go run ./kernel/cmd/octctl pack build/plugins/{{id}} -o "build/dist/{{id}}-<version>.octx" --json

pack-all: dev-build
    go run ./kernel/cmd/octctl pack-all build/plugins --out-dir build/dist --json

# 内核二进制（PLAN-M5 段 B：宿主打包需要 build/kernel/octd.exe，dev-build 原不产）
octd:
    if not exist build\kernel mkdir build\kernel
    go run ./tools/buildinfo -o build/kernel/octd.exe ./kernel/cmd/octd

# 宿主渲染/主进程构建（electron-vite → ui/out，electron-builder 的 files 源）。
# 先 rmdir 清空 out：vite 的 emptyDir 在沙箱化 node 下会被 safe-delete 拦截。
ui-build:
    if exist ui\out rmdir /s /q ui\out
    cd ui && node_modules\.bin\electron-vite build

# 宿主 CDP 自动化冒烟（M6 A3）：构建 + 28 插件 staged root + Electron CDP 验证。
# 证据 JSON 落 build/h-logs/m6-smoke.json（ignored）；真锁屏/跨屏取色仍为人工项。
host-smoke: octd dev-build ui-build
    node tools\host-smoke\cdp-smoke.mjs --out build/h-logs/m6-smoke.json

# 宿主安装包（PLAN-M5 段 B，B1）：nsis + portable 双目标（裁决 5）。
# 前置：dev-build（build/plugins）+ octd（build/kernel/octd.exe）+ ui-build（ui/out）。
# 配置：ui/electron-builder.yml；产物落 build/dist/host/（不入库）。
# 本机缓存禁落 C 盘：ELECTRON_CACHE / ELECTRON_BUILDER_CACHE 指向 D 盘（CI 托管 runner 用默认）。
# env 内联在单行里（just 每行独立 cmd /C，set 必须与命令同行才生效）。
dist: dev-build octd ui-build
    set ELECTRON_CACHE=D:\language\electron&& set ELECTRON_BUILDER_CACHE=D:\language\electron-builder-cache&& set ELECTRON_MIRROR=https://npmmirror.com/mirrors/electron/&& set ELECTRON_BUILDER_BINARIES_MIRROR=https://npmmirror.com/mirrors/electron-builder-binaries/&& cd ui && node_modules\.bin\electron-builder --win nsis portable --config electron-builder.yml

dist-portable: dev-build octd ui-build
    set ELECTRON_CACHE=D:\language\electron&& set ELECTRON_BUILDER_CACHE=D:\language\electron-builder-cache&& set ELECTRON_MIRROR=https://npmmirror.com/mirrors/electron/&& set ELECTRON_BUILDER_BINARIES_MIRROR=https://npmmirror.com/mirrors/electron-builder-binaries/&& cd ui && node_modules\.bin\electron-builder --win portable --config electron-builder.yml

# 校验插件契约（§7.4：octctl validate，加载期 + 发布期同一实现）
# 用法：just validate-all —— 全量三正例（发布期全量规则，CI 用）
#       just validate path/to/manifest.json —— 指定路径（变长参数，可多路径）
validate +paths='build/plugins/oct.hello-go': dev-build
    go run ./kernel/cmd/octctl validate {{paths}} --release

validate-all: (validate 'build/plugins/oct.hello-go' 'examples/hello-py' 'examples/hello-node')

# 契约 harness（§14.2 坏帧矩阵：7 模式 × 3 语言 + T7 echo RPC 路由正例，§4.4 e2e 阶段）
test-contract:
    go test ./test/harness -count=1 -timeout 600s

# M6 C3：生成 publish/manifest.json（更新检查静态 feed；实测 dist 文件大小/SHA-256）
manifest:
    go run ./tools/releasegen -dist build/dist/host -out publish/manifest.json

# M6 D2：外部环境验收（251/242/243/244/255；缺环境显式 SKIP，退出码 0=PASS/1=FAIL/2=SKIP）
env-check:
    node tools\env-check\main.mjs all

# 权限接线表静态检查（§13.2 强制接线表：8 权限位 + IsHighRisk 调用点，M1 C 段）
test-perms:
    go test ./kernel/internal/perms -run "TestWiring|TestIsHighRisk|TestPluginPermsHonest" -count=1

# SDK 化检查（§11：hello×3 零协议帧字面量 + 官方 SDK 引用 + 三端 API 对齐，M1 H 段）
sdk-check:
    go test ./test/harness -run "TestHelloPlugins|TestSdkApiAlign" -count=1

# 打包发布（§15；随 M3+ 落地）
release:
    @echo "release 随 M3+ 落地（§15）"
