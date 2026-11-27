// Package runtime：noop Provider（go/rust 直跑，§8.3 Go/Rust: noop）。
package runtime

import (
	"context"
)

// noopProvider 处理 go/rust 插件（§7.1：直接执行 entry，无依赖安装步骤）。
type noopProvider struct{}

func (p *noopProvider) Lang() string { return "go" }

func (p *noopProvider) Supports(mf ManifestView) bool {
	switch mf.Type {
	case "go", "golang", "rust":
		return true
	}
	return false
}

func (p *noopProvider) Plan(_ context.Context, _ ManifestView) (Plan, error) {
	return Plan{}, nil // go/rust 无依赖面
}

func (p *noopProvider) IsReady(_ context.Context, _ ManifestView, _ Plan) (bool, error) {
	return true, nil
}

func (p *noopProvider) Install(_ context.Context, _ ManifestView, _ Plan,
	_ func(phase string, pct int)) error {
	return nil
}

func (p *noopProvider) Resolve(_ context.Context, mf ManifestView, _ Plan) (ExecSpec, error) {
	return ExecSpec{Command: mf.Entry, Dir: "."}, nil
}
