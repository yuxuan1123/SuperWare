package lifecycle

// functions_test.go：functions 注册表单测（§5.6.2/§5.6 registry.call name
// 模式，M4 E 段）——聚合、前缀校验、重名覆盖、CallFunc 路由与未登记
// E_PLUGIN_MISSING。

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"superware/kernel/internal/logx"
	"superware/kernel/internal/models"
	"superware/kernel/internal/registry"
	"superware/kernel/internal/resources"
	"superware/kernel/pkg/protocol"
)

// newFuncsFixture 构造只含 functions 聚合面的轻量 Manager。
func newFuncsFixture(t *testing.T, plugins map[string]*Plugin) *Manager {
	t.Helper()
	log, err := logx.New("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { log.Close() })
	ens := resources.NewMockEnsurer()
	res := resources.NewManager(log, nil, ens)
	reg, err := registry.Open(filepath.Join(t.TempDir(), "registry.json"))
	if err != nil {
		t.Fatal(err)
	}
	m := &Manager{
		log:     log,
		res:     res,
		reg:     reg,
		models:  models.NewStore(func(f string, a ...any) { log.Warnf("models: "+f, a...) }),
		caps:    models.NewSem(),
		funcs:   map[string]fnEntry{},
		plugins: map[string]*Plugin{},
	}
	for id, p := range plugins {
		p.mgr = m
		m.plugins[id] = p
	}
	return m
}

// fnDecl 别名 Manifest.Functions 元素类型（json tag 一致才能赋值）。
type fnDecl = struct {
	Name   string `json:"name"`
	Method string `json:"method"`
}

// funcsTestPlugin 构造只带 functions 的插件（Manifest 最小集）。
func funcsTestPlugin(id string, fns []fnDecl) *Plugin {
	mf := Manifest{ID: id}
	mf.Functions = fns
	return &Plugin{ID: id, Manifest: mf}
}

// TestRebuildFuncs：聚合 + 前缀校验 + 重名覆盖（后登记胜出，warn 审计）。
func TestRebuildFuncs(t *testing.T) {
	m := newFuncsFixture(t, map[string]*Plugin{
		"alpha": funcsTestPlugin("alpha", []fnDecl{
			{"alpha.one", "one"}, {"alpha.two", "two"},
		}),
		"beta": funcsTestPlugin("beta", []fnDecl{
			{"beta.one", "one"},
			{"bad-name-no-prefix", "x"}, // 缺插件 id 前缀 → 跳过
		}),
	})
	m.mu.Lock()
	m.rebuildFuncsLocked()
	m.mu.Unlock()

	if !m.FuncRegistered("alpha.one") || !m.FuncRegistered("alpha.two") || !m.FuncRegistered("beta.one") {
		t.Fatalf("functions 聚合缺条目: %+v", m.funcs)
	}
	if m.FuncRegistered("bad-name-no-prefix") {
		t.Fatal("缺插件 id 前缀的 name 不得聚合")
	}

	// 同插件重名覆盖（模拟 manifest 错误）：后声明胜出。
	dup := funcsTestPlugin("gamma", []fnDecl{
		{"gamma.go", "first"}, {"gamma.go", "second"},
	})
	dup.mgr = m
	m.plugins["gamma"] = dup
	m.mu.Lock()
	m.rebuildFuncsLocked()
	m.mu.Unlock()
	entry, ok := m.funcs["gamma.go"]
	if !ok || entry.Method != "second" {
		t.Fatalf("重名应后登记覆盖: %+v", entry)
	}
}

// TestCallFuncMissing：未登记 name → E_PLUGIN_MISSING（§5.6 registry.call 错误面）。
func TestCallFuncMissing(t *testing.T) {
	m := newFuncsFixture(t, map[string]*Plugin{
		"alpha": funcsTestPlugin("alpha", []fnDecl{{"alpha.one", "one"}}),
	})
	m.mu.Lock()
	m.rebuildFuncsLocked()
	m.mu.Unlock()

	if _, e := m.CallFunc("nobody.home", json.RawMessage(`{}`), 0); e == nil ||
		e.Diag != protocol.DiagEPluginMissing {
		t.Fatalf("未登记 name 应 E_PLUGIN_MISSING: %v", e)
	}
}
