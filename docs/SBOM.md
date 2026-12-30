# SBOM（软件物料清单）说明（M5 段 H）

## 1. 生成方式

唯一入口（仓库根，PowerShell/cmd 均可）：

```powershell
just sbom
```

等价于 `go run ./tools/sbomgen -out build/sbom`（`tools/sbomgen` 为仓内 Go 源码，零第三方
依赖，**不下载任何第三方 SBOM 工具**）。脚本只读本机已有依赖事实：`go list -m -json all`、
`pnpm -C ui list --prod --json --depth Infinity`、`plugins/doc-convert/start.lock` 与
`plugins/*/*.py` 的 import 静态扫描；**不发起任何网络请求**（`go list` 若缺模块 `.mod`
缓存才会尝试按 `GOPROXY` 取，离线环境请先在有网缓存过一次或忽略缺失项）。

产物：`build/sbom/sbom.json`（`/build/` 已被 `.gitignore` 覆盖，**不入库**）。输出按
`ecosystem → name → version → scope` 排序、不含时间戳，因此同一依赖状态重复运行字节级
一致（可重复）。

前置（本机）：

```powershell
just dev-build                 # 确保 build/plugins 存在（SBOM 本身主要读源目录与缓存）
pnpm -C ui install --frozen-lockfile   # ui/node_modules 存在才能跑 pnpm list
```

自测（2026-12-30 本机，M5 段 H）：

```powershell
just sbom
# 期望输出：
# SBOM 已生成: E:\Project\SuperWare\build\sbom\sbom.json
#   组件数: 66（go=33, npm=6, pypi=27）
```

## 2. 覆盖范围

| 生态 | 数据源 | 当前覆盖（基线 2d42cf7 + 段 H） | 说明 |
| --- | --- | --- | --- |
| Go | `go list -m -json all` | 33（main 1 + 依赖 32） | 名称=module path、版本=module version、来源=`go module: <path>`（replace 会标注 `replace => …`） |
| Node/npm | `pnpm -C ui list --prod --json --depth Infinity` | 6（`js-tokens`、`loose-envify`、`react`、`react-dom`、`scheduler`、`zustand`） | 仅 **ui 生产依赖树**（`dependencies` 及其传递依赖）；许可取 `package.json` 的 `license`，失配再读 LICENSE/COPYING，否则 unknown |
| Python/PyPI | `plugins/doc-convert/start.lock` + `plugins/*/*.py` 第三方 import 静态扫描 | 27（`plugin-dependency` 21 + `real-mode-dependency` 6） | doc-convert 21 个由 `start.lock` 锁定版本；provider 真实模式依赖 6 项（`ctranslate2`、`sentencepiece`、`sherpa-onnx`、`numpy`、`soundfile`、`onnxruntime`）版本标 `unknown`（仓内未锁版本，不臆造） |

**「真实模式依赖」标注口径**：`scope = "real-mode-dependency"` 的 Python 组件仅当
`OCT_ENSURER_STUB=0` 真实模式加载（provider 进程才 import），stub 模式（默认）只用标准库、
不加载这些依赖；`usedBy` 记录使用它的 provider 插件 id。`hy-mt-server` 当前仅标准库且
真实推理未实现（见 `docs/PROBLEMS.md`），无 Python 第三方依赖，SBOM 的 `notes` 有说明。

## 3. JSON 结构与读取方法

```json
{
  "schema": "superware-sbom/1",
  "component": { "name": "superware", "version": "2.0.0", "ecosystem": "application",
                 "source": "github.com/yuxuan1123/SuperWare", "license": "unknown", "scope": "main" },
  "components": [
    { "name": "react", "version": "18.3.1", "ecosystem": "npm",
      "source": "https://registry.npmjs.org/react/-/react-18.3.1.tgz",
      "license": "MIT", "scope": "production", "usedBy": ["ui"] }
  ],
  "notes": ["..."]
}
```

每个组件必含 `name`（名称）、`version`（版本；取不到为 `unknown`）、`ecosystem`
（`go`/`npm`/`pypi`）、`source`（来源 URL 或 `go module: …` / `PyPI (…)`）、`license`
（SPDX 或 `unknown`，**取不到不编造**）；可选 `scope`、`usedBy`、`note`、`replacedBy`。

读取示例（只读 `build/sbom/sbom.json`，不联网）：

```powershell
# 按生态统计组件数
node -e "const s=require('./build/sbom/sbom.json');const m={};for(const c of s.components)m[c.ecosystem]=(m[c.ecosystem]||0)+1;console.log(m)"
# 列出 Python 真实模式依赖
node -e "const s=require('./build/sbom/sbom.json');console.log(s.components.filter(c=>c.scope==='real-mode-dependency').map(c=>c.name))"
# 列出许可未知的组件（需人工补证）
node -e "const s=require('./build/sbom/sbom.json');console.log(s.components.filter(c=>c.license==='unknown').length)"
# 计算产物 SHA256
Get-FileHash build\sbom\sbom.json -Algorithm SHA256
```

## 4. CI 产物位置

SBOM job 定义在 `.github/workflows/release.yml` 的 `sbom` job（独立 job，仅随
`release.yml` 的 `push main` + `workflow_dispatch` 触发，**不扩 e2e 触发面**）：

- 步骤：checkout → setup-go 1.26 → setup-just → pnpm 9 → `pnpm -C ui install --frozen-lockfile`
  → `just sbom` → `actions/upload-artifact@v4`；
- artifact 名称：`sbom-<commit-sha>`（`${{ github.sha }}` 完整 40 位）；路径 `build/sbom/`，
  `if-no-files-found: error`；保留 14 天；**不自动发 GitHub Release**；
- 排名与获取：GitHub Actions → 对应 `release` run → Artifacts → `sbom-<sha>`，或用
  Actions API `GET /repos/yuxuan1123/SuperWare/actions/artifacts?name=sbom-<sha>` 下载 zip。

## 5. 未覆盖项（如实声明）

- **ui 开发依赖**（electron、electron-builder、electron-vite、vite、typescript、vitest 等）：
  `pnpm list --prod` 不含 devDependencies；它们不进入最终安装包（宿主 `out/` 已 bundle，
  `electron-builder.yml` 的 files 白名单排除 node_modules），故不列入运行时 SBOM。
- **Go 标准库/工具链**、**Python 标准库**：不属于第三方组件。
- **Python provider 第三方版本/许可**：仓库未锁定其版本（真实模式由用户 venv 提供），
  按规则版本与许可标 `unknown`；如需补证，复验时在用户 venv 执行 `pip freeze` / `pip show`
  人工登记。
- **Go 间接依赖的许可**：模块源码未下载到本机模块缓存（只有 `.mod`）时无可读 LICENSE 文件，
  许可标 `unknown`；在有网环境执行 `go mod download` 后可重跑 `just sbom` 补全（离线不可凭空推断）。
- **外部运行时/工具**（可选 mihomo 控制器二进制按需下载、外部 ffmpeg / lark-cli / uv /
  Ollama 等）：不由本项目分发或未随宿主打包，不在 SBOM 内；按需启用时由用户环境自备。
- **模型权重**（Hy-MT2、OPUS-MT、SenseVoice、Kokoro、MOSS 等）：模型文件及其许可不在
  软件依赖范畴，不列入；权重获取与许可见各模型仓库。
- **操作系统级原生库**（VC 运行库、Windows SDK 等）：由目标系统提供，未列入。
- **许可准确性**：`license` 仅来自 `package.json`、模块/包内 LICENSE 文本的模式识别或锁
  文件声明；模式无法识别的文本一律 `unknown`，不编造；需法律用途时请以官方仓库为准复核。
