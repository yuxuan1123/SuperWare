package lifecycle

// backend_call_test.go：进程型 backend 调用隧道的分派与入口语义单测
// （M4 收口 D 方案）。隧道真正的 infer 往返由 harness
// TestTranslateRealChainHyMt 覆盖（真进程 + 真帧序）；此处只锁纯逻辑：
// name 切分（最长前缀 / 空方法）、命中隧道 vs 未命中的错误面、
// mock ensurer 不得伪造译文。

import (
	"encoding/json"
	"testing"

	"superware/kernel/internal/resources"
	"superware/kernel/pkg/protocol"
)

// withProcBackends 注入进程型 backend 身份快照（跳过 manifest 聚合——
// 聚合逻辑由 models_test.go 的 rebuildModelsLocked 用例覆盖）。
func withProcBackends(m *Manager, byPlugin map[string]string) {
	names := map[string]bool{}
	for _, b := range byPlugin {
		names[b] = true
	}
	m.procBackends.Store(procBackendView{byPlugin: byPlugin, names: names})
}

func TestSplitProcessProvider(t *testing.T) {
	m := newFuncsFixture(t, nil)
	withProcBackends(m, map[string]string{
		"hy-mt-server": "hy-mt-server",
		"a":            "a",
		"a.b":          "a.b",
	})
	cases := []struct {
		name        string
		wantID      string
		wantMethod  string
		wantMatched bool
	}{
		{"hy-mt-server.convert", "hy-mt-server", "convert", true},
		{"hy-mt-server.infer", "hy-mt-server", "infer", true},
		// 插件 id 允许含点：取最长前缀，短 id 不得误吞长 id。
		{"a.b.convert", "a.b", "convert", true},
		{"a.convert", "a", "convert", true},
		// 无方法后缀 / 空方法 / 未声明插件 → 不命中。
		{"hy-mt-server", "", "", false},
		{"hy-mt-server.", "", "", false},
		{"unknown.convert", "", "", false},
	}
	for _, c := range cases {
		id, method, ok := m.splitProcessProvider(c.name)
		if ok != c.wantMatched || id != c.wantID || method != c.wantMethod {
			t.Errorf("splitProcessProvider(%q) = (%q, %q, %v)，want (%q, %q, %v)",
				c.name, id, method, ok, c.wantID, c.wantMethod, c.wantMatched)
		}
	}
}

// TestCallFuncProcessBackendTunnel registry.call 入口语义：
// 命中声明 process 的 provider → 进隧道（错误面不再是 E_PLUGIN_MISSING）；
// 未命中 → 维持 §5.6 的 E_PLUGIN_MISSING。
func TestCallFuncProcessBackendTunnel(t *testing.T) {
	mf := Manifest{ID: "hy-mt-server"}
	mf.Backend.Kind = "process"
	mf.ProvidesModels = []ProvidedModel{{
		ID: "hy_mt-v2", Capability: "translate", Backend: "hy-mt-server", Default: true,
	}}
	m := newFuncsFixture(t, map[string]*Plugin{
		"hy-mt-server": {ID: "hy-mt-server", Manifest: mf},
	})
	// mock ensurer 无推理面：隧道可达但不得伪造译文（E_TOOL_UNAVAILABLE）。
	m.ens = resources.NewMockEnsurer()
	withProcBackends(m, map[string]string{"hy-mt-server": "hy-mt-server"})

	_, e := m.CallFunc("hy-mt-server.convert", json.RawMessage(`{"text":"hi"}`), 0)
	if e == nil || e.Code != protocol.CodeEToolUnavailable {
		t.Fatalf("命中隧道应进 mock ensurer 并回 E_TOOL_UNAVAILABLE，got %+v", e)
	}

	_, e = m.CallFunc("nobody.home", json.RawMessage(`{}`), 0)
	if e == nil || e.Code != protocol.CodeEPluginMissing {
		t.Fatalf("未命中应回 E_PLUGIN_MISSING，got %+v", e)
	}
}
