package lifecycle

// backend_call_test.go：进程型 backend 调用隧道的分派与入口语义单测
// （M4 收口 D 方案）。隧道真正的 infer 往返由 harness
// TestTranslateRealChainHyMt 覆盖（真进程 + 真帧序）；此处只锁纯逻辑：
// name 切分（最长前缀 / 空方法）、命中隧道 vs 未命中的错误面、
// mock ensurer 不得伪造译文。

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"superware/kernel/internal/errs"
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

// deadlineEnsurer 记录 Ensure / BackendCall 各自拿到的 ctx deadline，
// 用于验证「ensure 与 infer 分账」（PROBLEMS 215）。
type deadlineEnsurer struct {
	ensureDeadline time.Time
	inferDeadline  time.Time
	inferTimeout   time.Duration
	ensureErr      error
	inferErr       *errs.Error
	res            json.RawMessage
}

func (d *deadlineEnsurer) Ensure(ctx context.Context, _ string) error {
	d.ensureDeadline, _ = ctx.Deadline()
	return d.ensureErr
}
func (d *deadlineEnsurer) Unload(string) {}
func (d *deadlineEnsurer) Close()        {}
func (d *deadlineEnsurer) BackendCall(ctx context.Context, _, _ string,
	_ json.RawMessage, timeout time.Duration) (json.RawMessage, *errs.Error) {
	d.inferDeadline, _ = ctx.Deadline()
	d.inferTimeout = timeout
	return d.res, d.inferErr
}

// TestCallProcessBackendBudgetSplit 锁 PROBLEMS 215 的修复口径：
// ensure 预算 = coldStartMs + ensureMargin，infer 预算 = request_timeout_ms，
// 两者互不挤占；未声明 coldStartMs 时 ensure 退化为 infer 预算（旧口径）。
func TestCallProcessBackendBudgetSplit(t *testing.T) {
	newM := func(coldStartMs int64) (*Manager, *deadlineEnsurer) {
		mf := Manifest{ID: "hy-mt-server"}
		mf.Backend.Kind = "process"
		mf.Limits.RequestTimeoutMs = 30000
		mf.ProvidesModels = []ProvidedModel{{
			ID: "hy_mt-v2", Capability: "translate", Backend: "hy-mt-server",
			Default: true, ColdStartMs: coldStartMs,
		}}
		m := newFuncsFixture(t, map[string]*Plugin{
			"hy-mt-server": {ID: "hy-mt-server", Manifest: mf},
		})
		ens := &deadlineEnsurer{res: json.RawMessage(`{"text":"TR:x"}`)}
		m.ens = ens
		withProcBackends(m, map[string]string{"hy-mt-server": "hy-mt-server"})
		return m, ens
	}

	// 声明 coldStartMs=15000：ensure 20s、infer 30s，差值 ≈ 10s。
	m, ens := newM(15000)
	if _, e := m.CallProcessBackend("hy-mt-server", "hy-mt-server", "convert",
		json.RawMessage(`{"text":"x"}`), 0); e != nil {
		t.Fatalf("调用应成功，got %+v", e)
	}
	if ens.inferTimeout != 30*time.Second {
		t.Fatalf("infer 预算 = %v，want 30s（request_timeout_ms）", ens.inferTimeout)
	}
	gap := ens.inferDeadline.Sub(ens.ensureDeadline)
	if gap < 9*time.Second || gap > 11*time.Second {
		t.Fatalf("ensure/infer 预算差 = %v，want ≈10s（30s-20s）", gap)
	}

	// 未声明 coldStartMs：ensure 退化为 infer 预算（两条 deadline 几乎相同）。
	m2, ens2 := newM(0)
	if _, e := m2.CallProcessBackend("hy-mt-server", "hy-mt-server", "convert",
		json.RawMessage(`{"text":"x"}`), 0); e != nil {
		t.Fatalf("调用应成功，got %+v", e)
	}
	if d := ens2.inferDeadline.Sub(ens2.ensureDeadline); d > 200*time.Millisecond || d < -200*time.Millisecond {
		t.Fatalf("未声明 coldStartMs 时 ensure 应与 infer 同预算，差 = %v", d)
	}
}

// TestColdStartOf 冷启动预算读取（含 backend 不匹配 / 未声明兜底）。
func TestColdStartOf(t *testing.T) {
	mf := Manifest{ID: "p"}
	mf.ProvidesModels = []ProvidedModel{
		{ID: "m1", Backend: "p", ColdStartMs: 15000},
		{ID: "m2", Backend: "other", ColdStartMs: 9000},
		{ID: "m3", Backend: "p"},
	}
	m := newFuncsFixture(t, map[string]*Plugin{"p": {ID: "p", Manifest: mf}})
	if got := m.coldStartOf("p", "p", "m1"); got != 15*time.Second {
		t.Errorf("m1 = %v，want 15s", got)
	}
	if got := m.coldStartOf("p", "p", "m2"); got != 0 {
		t.Errorf("backend 不匹配应回 0，got %v", got)
	}
	if got := m.coldStartOf("p", "p", "m3"); got != 0 {
		t.Errorf("未声明 coldStartMs 应回 0，got %v", got)
	}
	if got := m.coldStartOf("p", "p", "nope"); got != 0 {
		t.Errorf("未知模型应回 0，got %v", got)
	}
}
