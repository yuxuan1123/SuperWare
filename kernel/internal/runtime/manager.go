// Package runtime：Manager 是 Provider 注册表与编排入口（§6.1 ⑤ runtime.New）。
//
// 编排（§8.3）：lifecycle 调 Plan（含 GenerateLock）→ IsReady 就绪检查 →
// 未就绪后台 Install（progress 回调）→ Resolve 启动规格。Install 逻辑
// 只存在于 Provider 实现，lifecycle 不复制（§8.1 MUST）。
package runtime

import (
	"context"
)

// Manager 是 Provider 注册表（§6.1 ⑤：{python,node,noop}）。
type Manager struct {
	providers   []Provider
	runtimeRoot string // runtime/ 根（缓存布局 §8.4）
	depsIndex   string // deps.index 镜像源（§8.3）
}

// New 注册默认 Provider 集（§6.1 ⑤）。runtimeRoot 为 runtime/ 绝对路径，
// depsIndex 为镜像源（空 = 默认源）。
func New(runtimeRoot, depsIndex string) *Manager {
	return &Manager{
		providers: []Provider{
			&noopProvider{},
			newPNPMProvider(),
			newUVProvider(),
		},
		runtimeRoot: runtimeRoot,
		depsIndex:   depsIndex,
	}
}

// newManagerForTest 构造可注入 Provider 的 Manager（单测用）。
func newManagerForTest(providers []Provider, runtimeRoot, depsIndex string) *Manager {
	return &Manager{providers: providers, runtimeRoot: runtimeRoot, depsIndex: depsIndex}
}

// RuntimeRoot 返回 runtime/ 根（lifecycle 构造 Provider 视图用）。
func (m *Manager) RuntimeRoot() string { return m.runtimeRoot }

// DepsIndex 返回镜像源（§8.3）。
func (m *Manager) DepsIndex() string { return m.depsIndex }

// find 定位 Provider。
func (m *Manager) find(mf ManifestView) (Provider, error) {
	for _, p := range m.providers {
		if p.Supports(mf) {
			return p, nil
		}
	}
	return nil, depsMissing("runtime: 无 Provider 支持 type=" + mf.Type)
}

// Plan 解析依赖计划（含 GenerateLock，§8.3 第一步）。
func (m *Manager) Plan(ctx context.Context, mf ManifestView) (Plan, error) {
	p, err := m.find(mf)
	if err != nil {
		return Plan{}, err
	}
	return p.Plan(ctx, mf)
}

// IsReady 缓存就绪检查（§8.3 幂等判据）。
func (m *Manager) IsReady(ctx context.Context, mf ManifestView, plan Plan) (bool, error) {
	p, err := m.find(mf)
	if err != nil {
		return false, err
	}
	return p.IsReady(ctx, mf, plan)
}

// Install 安装依赖（§8.3 后台安装路径；内部重试 3 次）。
func (m *Manager) Install(ctx context.Context, mf ManifestView, plan Plan,
	progress func(phase string, pct int)) error {
	p, err := m.find(mf)
	if err != nil {
		return err
	}
	return p.Install(ctx, mf, plan, progress)
}

// Resolve 给出启动规格（§6.1/§7.1 spawn 前调用；无 codeDeps 插件直走解释器定位）。
func (m *Manager) Resolve(ctx context.Context, mf ManifestView) (ExecSpec, error) {
	p, err := m.find(mf)
	if err != nil {
		return ExecSpec{}, err
	}
	plan, err := p.Plan(ctx, mf)
	if err != nil {
		return ExecSpec{}, err
	}
	return p.Resolve(ctx, mf, plan)
}
