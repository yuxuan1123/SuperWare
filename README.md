# SuperWare（OctPlugins 2.0）

Windows 桌面多语言插件平台：宿主 octhost（Electron）只做 UI 承载与系统集成；内核 octd（Go 单二进制）掌管插件进程生命周期、依赖、资源与权限。

**唯一权威依据**：[《新项目设计.md》](./新项目设计.md)（自包含规格书：架构、协议、状态机、27 插件功能规格、UI 视觉系统）。任何技术决策先查该文档；文档未覆盖的部分自行设计并标注「文档外扩展」。

## 快速开始

- 构建门禁：`just build`（= `go vet ./... && go build ./... && go test -race ./...`）
- 重新生成协议产物：`just gen`（生成物勿手改；CI 以 `git diff --exit-code` 校验与真源一致）
- 插件校验：`octctl validate plugins/**`（M0 步骤 3 交付）

## 目录

| 目录 | 说明 |
|---|---|
| schema/ | ★ 契约唯一真源：manifest / rpc / errors / ui 注解 / ui 令牌 |
| kernel/ | 内核 octd（cmd/octd）、开发者 CLI（cmd/octctl）、协议包（pkg/protocol） |
| tools/protogen/ | 协议生成器（schema → 代码 / 文档 / SDK 类型） |
| docs/ | REFERENCE（生成物）等文档 |

其余目录（ui/ sdk/ plugins/ examples/ test/）按设计文档 §4.1 随里程碑落地。版本与协议版本策略见 §4.5。
