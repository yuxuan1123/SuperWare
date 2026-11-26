// Package runtime 实现 §8.1 Provider 接口（先定义后实现，单文件 provider.go）。
//
// M0 范围：接口定义 + 最小实现（go=noop 直跑、python/node 定位系统解释器）。
// uv 托管/venv/锁文件（§8.3 解析与安装流程）随 M1 全量落地。
package runtime

import (
	"context"
	"os/exec"

	"superware/kernel/internal/errs"
)

// ManifestView 是 Provider 所需的最小 manifest 视图。
// 文档外扩展：§8.1 接口签名中的 Manifest 全量类型随 M1 与 SDK 一并定义；
// M0 只用 type/entry/codeDeps 三要素。
type ManifestView struct {
	Type     string // go | node | python（§7.1）
	Entry    string // 入口文件相对插件根
	CodeDeps bool   // 是否声明 codeDeps（M0 一律不支持安装）
}

// Plan 是 §8.1 依赖解析结果（M0 未使用，字段按文档定义）。
type Plan struct {
	JSONHash string // sha256(codeDeps 规范化序列化) 64hex
	LockHash string // sha256(lockfile 内容)[:16]
	CacheDir string // runtime/<langTag>-<interpVersion>-<lockHash>
}

// ExecSpec 是进程启动规格（§8.1 Resolve 产出）。
// 文档外扩展：§8.1 未给出 ExecSpec 结构，按 M0 最小需求定义。
type ExecSpec struct {
	Command string   // 可执行（go 插件 = entry 本身；解释器型 = 解释器路径）
	Args    []string // 参数（go 插件为空；解释器型 = [entry]）
	Env     []string // 附加环境（PYTHONUNBUFFERED 等由 lifecycle 注入，此处为解释器专用）
	Dir     string   // 工作目录（插件根）
}

// Provider 是依赖 Provider 接口（§8.1，MUST 单文件定义）。
type Provider interface {
	// Lang 返回语言标签（go/node/python）。
	Lang() string
	// Supports 判断该 Provider 是否处理此 manifest。
	Supports(mf ManifestView) bool
	// Plan 解析依赖计划（M0：声明 codeDeps 即返回未实现错误）。
	Plan(ctx context.Context, mf ManifestView) (Plan, error)
	// Install 安装依赖（M0：未实现，返回错误）。
	Install(ctx context.Context, mf ManifestView, p Plan,
		progress func(phase string, pct int)) error
	// Resolve 给出进程启动规格。
	Resolve(ctx context.Context, mf ManifestView, p Plan) (ExecSpec, error)
}

// Manager 是 Provider 注册表（§6.1 ⑤ runtime.New：{python,node,noop}）。
type Manager struct {
	providers []Provider
}

// New 注册默认 Provider 集（§6.1 ⑤）。
func New() *Manager {
	return &Manager{providers: []Provider{
		&noopProvider{},
		&interpProvider{lang: "node", exe: "node"},
		&interpProvider{lang: "python", exe: "python"},
	}}
}

// Resolve 找到匹配的 Provider 并给出启动规格。
func (m *Manager) Resolve(ctx context.Context, mf ManifestView) (ExecSpec, error) {
	for _, p := range m.providers {
		if p.Supports(mf) {
			plan, err := p.Plan(ctx, mf)
			if err != nil {
				return ExecSpec{}, err
			}
			return p.Resolve(ctx, mf, plan)
		}
	}
	return ExecSpec{}, errs.DepsMissing("runtime: 无 Provider 支持 type=" + mf.Type)
}

// noopProvider 处理 go 插件（§7.1：直接执行 entry，无依赖安装步骤）。
type noopProvider struct{}

func (p *noopProvider) Lang() string { return "go" }

func (p *noopProvider) Supports(mf ManifestView) bool {
	switch mf.Type {
	case "go", "golang":
		return true
	}
	return false
}

func (p *noopProvider) Plan(_ context.Context, _ ManifestView) (Plan, error) {
	return Plan{}, nil // go 无依赖
}

func (p *noopProvider) Install(_ context.Context, _ ManifestView, _ Plan,
	_ func(phase string, pct int)) error {
	return nil
}

func (p *noopProvider) Resolve(_ context.Context, mf ManifestView, _ Plan) (ExecSpec, error) {
	return ExecSpec{Command: mf.Entry, Dir: "."}, nil
}

// interpProvider 处理解释器型插件（node/python；§7.1）。
// M0：仅定位系统解释器；codeDeps 安装属 M1（uv/pnpm）。
type interpProvider struct {
	lang string
	exe  string
}

func (p *interpProvider) Lang() string { return p.lang }

func (p *interpProvider) Supports(mf ManifestView) bool {
	switch p.lang {
	case "node":
		return mf.Type == "node" || mf.Type == "js" || mf.Type == "javascript"
	case "python":
		return mf.Type == "python"
	}
	return false
}

func (p *interpProvider) Plan(_ context.Context, mf ManifestView) (Plan, error) {
	if mf.CodeDeps {
		// M0 不支持依赖安装（§8.3 属 M1：uv venv / pnpm install）。
		return Plan{}, errs.DepsMissing("runtime: 依赖安装随 M1 落地（§8.3），当前请用系统解释器或 noop 形态")
	}
	return Plan{}, nil
}

func (p *interpProvider) Install(_ context.Context, _ ManifestView, _ Plan,
	_ func(phase string, pct int)) error {
	return errs.DepsMissing("runtime: Install 随 M1 落地（§8.3）")
}

func (p *interpProvider) Resolve(_ context.Context, mf ManifestView, _ Plan) (ExecSpec, error) {
	exe, err := exec.LookPath(p.exe)
	if err != nil {
		return ExecSpec{}, errs.DepsMissing("runtime: 系统未找到解释器 " + p.exe + "（§7.1；uv 托管随 M1）")
	}
	return ExecSpec{Command: exe, Args: []string{mf.Entry}, Dir: "."}, nil
}
