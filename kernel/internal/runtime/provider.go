// Package runtime 实现 §8.1 Provider 接口（先定义后实现，单文件 provider.go）。
//
// M1 全量：python 走 uv（venv 托管 + uv pip compile 锁文件 + 事务化安装）、
// node 走 pnpm（复用 pnpm-lock.yaml、单文件 pnpm 下载兜底）、go/rust noop。
// 禁止把 Install 逻辑复制到 lifecycle（§8.1 MUST）。
package runtime

import (
	"context"
	"encoding/json"

	"superware/kernel/internal/errs"
)

// ManifestView 是 Provider 所需的最小 manifest 视图。
// 文档外扩展：§8.1 接口签名中的 Manifest 全量类型与 SDK 一并定义；
// 内核用视图承载 codeDeps 子树与运行环境参数。
type ManifestView struct {
	Type      string          // go | node | python（§7.1）
	Entry     string          // 入口文件相对插件根
	Dir       string          // 插件根（找 requirements.txt / 锁文件）
	CodeDeps  json.RawMessage // codeDeps 子树（§8.2：jsonHash 只覆盖本子树）
	Root      string          // runtime 根目录（缓存布局 §8.4）
	DepsIndex string          // deps.index 镜像源（§8.3：对全部安装路径生效）

	// PrevJSONHash 是 registry.json 中的上次 jsonHash（§8.2）。
	// jsonHash 变化或 lock 缺失 → 重新 GenerateLock（§8.3）。
	// 文档外扩展：§8.1 Plan 签名不含旧值参数，经视图传入。
	PrevJSONHash string
}

// HasCodeDeps 是否声明代码依赖。
func (m ManifestView) HasCodeDeps() bool {
	return len(m.CodeDeps) > 0 && string(m.CodeDeps) != "null"
}

// codeDepsDoc 是 codeDeps 子树结构（§7.2）。
type codeDepsDoc struct {
	Runtime struct {
		Language string `json:"language"`
		Version  string `json:"version"`
	} `json:"runtime"`
	Deps struct {
		Python []string `json:"python"`
	} `json:"deps"`
	Lockfile string `json:"lockfile"`
}

// parseCodeDeps 解析 codeDeps 子树。
func parseCodeDeps(raw json.RawMessage) (codeDepsDoc, error) {
	var d codeDepsDoc
	if err := json.Unmarshal(raw, &d); err != nil {
		return d, err
	}
	return d, nil
}

// Plan 是 §8.1 依赖解析结果。
type Plan struct {
	JSONHash      string // sha256(codeDeps 规范化序列化) 64hex
	LockHash      string // sha256(lockfile 内容)[:16]
	CacheDir      string // runtime/<langTag>-<interpVersion>-<lockHash8>（相对 runtime 根）
	InterpVersion string // 解释器版本 major.minor（进目录名，§8.3 MUST；文档外扩展：Resolve 复用）
}

// ExecSpec 是进程启动规格（§8.1 Resolve 产出）。
// 文档外扩展：§8.1 未给出 ExecSpec 结构，按内核 spawn 需求定义。
type ExecSpec struct {
	Command string   // 可执行（go 插件 = entry 本身；解释器型 = 解释器/venv 路径）
	Args    []string // 参数（go 插件为空；解释器型 = [entry]）
	Env     []string // 附加环境（VIRTUAL_ENV/PATH 等，由 provider 构造）
	Dir     string   // 工作目录（插件根）
}

// Provider 是依赖 Provider 接口（§8.1，MUST 单文件定义）。
type Provider interface {
	// Lang 返回语言标签（go/node/python）。
	Lang() string
	// Supports 判断该 Provider 是否处理此 manifest。
	Supports(mf ManifestView) bool
	// Plan 解析依赖计划：计算 jsonHash/lockHash/cacheDir；
	// jsonHash 变化或 lock 缺失时重新 GenerateLock（§8.3）。
	Plan(ctx context.Context, mf ManifestView) (Plan, error)
	// IsReady 幂等判据（§8.3）：venv 完整 + 依赖全装才算就绪；
	// 空壳/半装判未就绪。文档外扩展：§8.1 未列，供 spawn 前就绪检查。
	IsReady(ctx context.Context, mf ManifestView, p Plan) (bool, error)
	// Install 安装依赖（§8.3）：事务化 tmp→rename，失败清理重试 3 次；
	// 已就绪时幂等直返。progress 回调广播 plugin.deps.progress。
	Install(ctx context.Context, mf ManifestView, p Plan,
		progress func(phase string, pct int)) error
	// Resolve 给出进程启动规格（venv 解释器 / node + 隔离环境变量）。
	Resolve(ctx context.Context, mf ManifestView, p Plan) (ExecSpec, error)
}

// Installer 是安装器命令执行抽象（测试注入 mock；§8.1 单测覆盖
// 参数传递/事务化/缓存复用）。args 不含程序名。
type Installer interface {
	Run(ctx context.Context, cwd string, env []string, args ...string) ([]byte, error)
}

// depsMissing 统一依赖缺失错误（§8.3 全失败路径 E_DEPS_MISSING）。
func depsMissing(msg string) error { return errs.DepsMissing(msg) }
