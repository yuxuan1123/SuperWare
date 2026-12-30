package lifecycle

// D 段模型编排单测（§9.6）：AcquireModel 排队超时、SwitchModel handover
// 三格（overlap/serial/busy）+ phase 事件推进。轻量 Manager 构造
// （与 gates_test 同模式），模型资源走真实 resources.Manager + mock ensurer。

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"superware/kernel/internal/config"
	"superware/kernel/internal/errs"
	"superware/kernel/internal/logx"
	"superware/kernel/internal/models"
	"superware/kernel/internal/registry"
	"superware/kernel/internal/resources"
	"superware/kernel/pkg/protocol"
)

// newModelsFixture 构造带模型视图的轻量 Manager（无插件/无 registry 文件）。
func newModelsFixture(t *testing.T, decls []models.Decl, limits map[string]int) (*Manager, *resources.MockEnsurer, *registry.Registry) {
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
		log:    log,
		res:    res,
		reg:    reg,
		models: models.NewStore(func(f string, a ...any) { log.Warnf("models: "+f, a...) }),
		caps:   models.NewSem(),
	}
	m.models.SetPins(reg.Snapshot().ModelPins)
	m.models.Rebuild(decls, nil)
	for _, d := range decls {
		if _, err := res.Register(d.ID, resources.KindModel, resources.StopPolicy{}, ""); err != nil {
			t.Fatal(err)
		}
	}
	m.caps.SetLimits(limits)
	return m, ens, reg
}

// fixtureModelDecls：translate 两模型（from 7b default、to 3b）。
func fixtureModelDecls() []models.Decl {
	return []models.Decl{
		{PluginID: "p1", PluginDir: tDir("p1"), ID: "qwen2.5:7b", Capability: "translate",
			Backend: "ollama", Path: "qwen/7b/", Quant: "q4_K_M", MinVramGB: 6,
			ColdStartMs: 15000, Default: true, Fallbacks: []string{"qwen2.5:3b"}},
		{PluginID: "p1", PluginDir: tDir("p1"), ID: "qwen2.5:3b", Capability: "translate",
			Backend: "ollama", Path: "qwen/3b/", Quant: "q4_K_M", MinVramGB: 4,
			ColdStartMs: 9000},
	}
}

func tDir(name string) string { return `C:\plugins\` + name }

// TestAcquireModelQueueTimeout：能力缺省 1，第二次 Acquire 排队，ctx 超时
// E_TIMEOUT（§9.6 拍板，与 §7.3 一致）。
func TestAcquireModelQueueTimeout(t *testing.T) {
	m, _, _ := newModelsFixture(t, fixtureModelDecls(), nil)
	ctx := context.Background()
	if state, e := m.AcquireModel(ctx, "qwen2.5:7b"); e != nil || state != "ready" {
		t.Fatalf("首次获取应就绪: %s %v", state, e)
	}
	shortCtx, cancel := context.WithTimeout(ctx, 40*time.Millisecond)
	defer cancel()
	if _, e := m.AcquireModel(shortCtx, "qwen2.5:7b"); e == nil || e.Code != protocol.CodeETimeout {
		t.Fatalf("第二次应排队超时 E_TIMEOUT: %v", e)
	}
	m.ReleaseModel("qwen2.5:7b")
	// 释放后（resident 保持 ready）再获取应直接成功。
	if _, e := m.AcquireModel(ctx, "qwen2.5:7b"); e != nil {
		t.Fatalf("释放后应可获取: %v", e)
	}
}

// TestEnvWhitelistRealtimeRead（M6 B2/168）：resolveModelPath 每次解析按需读
// 用户设置 env.*（不缓存快照）——同一 Manager 不重建 ensurer，改 user-settings
// 后下一次解析立即生效；保留变量仍被拒。
func TestEnvWhitelistRealtimeRead(t *testing.T) {
	m, _, _ := newModelsFixture(t, []models.Decl{
		{PluginID: "p1", PluginDir: tDir("p1"), ID: "env-m", Capability: "translate",
			Path: "env:OCT_TEST_ENV_DIR/det.onnx", Quant: "q4_K_M"},
		{PluginID: "p1", PluginDir: tDir("p1"), ID: "env-bad", Capability: "translate",
			Path: "env:PATH/x.onnx", Quant: "q4_K_M"},
	}, nil)
	m.root = t.TempDir()
	m.modelsRoot = models.Root{Dir: m.root, Source: models.SourceDefault}
	write := func(us map[string]any) {
		if err := config.SaveUserSettings(m.root, us); err != nil {
			t.Fatal(err)
		}
	}
	dirA := filepath.Join(m.root, "mA")
	dirB := filepath.Join(m.root, "mB")
	write(map[string]any{"env.OCT_TEST_ENV_DIR": dirA})
	if p, e := m.resolveModelPath("env-m"); e != nil || p != filepath.Join(dirA, "det.onnx") {
		t.Fatalf("首次 env 解析 = %q err=%v（应 %s）", p, e, filepath.Join(dirA, "det.onnx"))
	}
	r := m.buildModelResolver()
	// 同一 Manager / 同一 resolver，改 user-settings 后下一次解析立即生效。
	write(map[string]any{"env.OCT_TEST_ENV_DIR": dirB})
	ref, ee := r("env-m")
	if ee != nil || ref.Path != filepath.Join(dirB, "det.onnx") {
		t.Fatalf("改 user-settings 后同一 resolver 应立即读到新路径: %q err=%v", ref.Path, ee)
	}
	// 系统保留变量仍拒（黑名单语义不变）。
	write(map[string]any{"env.OCT_TEST_ENV_DIR": dirB, "env.PATH": `C:\x`})
	if _, e := m.resolveModelPath("env-bad"); e == nil || e.Code != protocol.CodeEPermissionDenied {
		t.Fatalf("保留变量 PATH 应 E_PERMISSION_DENIED，got %v", e)
	}
}

// TestAcquireUnknownModel：不存在 → E_INVALID_PARAMS。
func TestAcquireUnknownModel(t *testing.T) {
	m, _, _ := newModelsFixture(t, fixtureModelDecls(), nil)
	if _, e := m.AcquireModel(context.Background(), "no-such"); e == nil || e.Code != protocol.CodeEInvalidParams {
		t.Fatalf("未知模型应 E_INVALID_PARAMS: %v", e)
	}
}

// events 收集 emit 广播。
type eventSink struct {
	mu   sync.Mutex
	evts []protocol.EventParams
}

func (s *eventSink) emit(p protocol.EventParams) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.evts = append(s.evts, p)
}

func (s *eventSink) waitType(t *testing.T, typ string, timeout time.Duration) map[string]any {
	t.Helper()
	deadline := time.After(timeout)
	for {
		s.mu.Lock()
		for _, e := range s.evts {
			if e.Type == typ {
				var data map[string]any
				_ = json.Unmarshal(e.Data, &data)
				s.mu.Unlock()
				return data
			}
		}
		s.mu.Unlock()
		select {
		case <-deadline:
			t.Fatalf("事件 %s 未在 %v 内到达", typ, timeout)
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// TestSwitchOverlap：预算内 → mode=overlap，phase 事件推进到 ready，
// default 解析切换，二次 switch 完成后允许。
func TestSwitchOverlap(t *testing.T) {
	t.Setenv("OCT_VRAM_GB", "24") // need=6+4=10 ≤ 24 → overlap
	m, ens, _ := newModelsFixture(t, fixtureModelDecls(), nil)
	sink := &eventSink{}
	m.emit = sink.emit
	// 预加载 from（default 解析为 7b）。
	if _, e := m.AcquireModel(context.Background(), "qwen2.5:7b"); e != nil {
		t.Fatal(e)
	}
	m.ReleaseModel("qwen2.5:7b")
	res, e := m.SwitchModel("translate", "qwen2.5:3b")
	if e != nil {
		t.Fatal(e)
	}
	if res.Mode != models.HandoverModeOverlap || res.Phase != "preparing" {
		t.Fatalf("overlap 响应不符: %+v", res)
	}
	started := sink.waitType(t, "models.handover.started", 3*time.Second)
	if started["from"] != "qwen2.5:7b" || started["to"] != "qwen2.5:3b" || started["phase"] != "preparing" {
		t.Fatalf("started 事件不符: %+v", started)
	}
	ready := sink.waitType(t, "models.handover.ready", 3*time.Second)
	if ready["phase"] != "ready" || ready["capability"] != "translate" {
		t.Fatalf("ready 事件不符: %+v", ready)
	}
	// default 解析切换（active 覆盖）。
	if got, ok := m.models.ResolveFor("translate"); !ok || got.ID != "qwen2.5:3b" {
		t.Fatalf("switch 后 default 应 3b: %+v %v", got, ok)
	}
	if !ens.Loaded("qwen2.5:3b") {
		t.Fatal("target 应已 mock 加载")
	}
}

// TestSwitchSerialOnBudgetExceed：超预算 → mode=serial；未设 OCT_VRAM_GB 也
// serial（§9.6 显存未知不得猜测）。
func TestSwitchSerialOnBudgetExceed(t *testing.T) {
	t.Setenv("OCT_VRAM_GB", "8") // need=10 > 8 → serial
	m, _, _ := newModelsFixture(t, fixtureModelDecls(), nil)
	if _, e := m.AcquireModel(context.Background(), "qwen2.5:7b"); e != nil {
		t.Fatal(e)
	}
	m.ReleaseModel("qwen2.5:7b")
	res, e := m.SwitchModel("translate", "qwen2.5:3b")
	if e != nil {
		t.Fatal(e)
	}
	if res.Mode != models.HandoverModeSerial {
		t.Fatalf("超预算应 serial: %+v", res)
	}
	waitReady(t, m)
	// 未设 → serial。注意：探测失败时 §9.6 MUST 退 fallbacks——default 解析
	// 已落 3b（链首），故反向 switch 到 7b 验证 serial 分支。
	t.Setenv("OCT_VRAM_GB", "")
	m2, _, _ := newModelsFixture(t, fixtureModelDecls(), nil)
	res2, e2 := m2.SwitchModel("translate", "qwen2.5:7b")
	if e2 != nil {
		t.Fatal(e2)
	}
	if res2.Mode != models.HandoverModeSerial {
		t.Fatalf("OCT_VRAM_GB 未设应 serial: %+v", res2)
	}
}

// TestSwitchHandoverBusy：窗口内（加载延迟中）二次 switch → E_HANDOVER_BUSY。
func TestSwitchHandoverBusy(t *testing.T) {
	t.Setenv("OCT_VRAM_GB", "24")
	m, ens, _ := newModelsFixture(t, fixtureModelDecls(), nil)
	ens.LoadDelay = 150 * time.Millisecond // handover 窗口内占用
	if _, e := m.AcquireModel(context.Background(), "qwen2.5:7b"); e != nil {
		t.Fatal(e)
	}
	m.ReleaseModel("qwen2.5:7b")
	if _, e := m.SwitchModel("translate", "qwen2.5:3b"); e != nil {
		t.Fatal(e)
	}
	if _, e := m.SwitchModel("translate", "qwen2.5:3b"); e == nil || e.Code != protocol.CodeEHandoverBusy {
		t.Fatalf("窗口内二次 switch 应 E_HANDOVER_BUSY: %v", e)
	}
	waitReady(t, m)
}

// TestSwitchInvalidParams：目标不属于能力/不存在 → E_INVALID_PARAMS。
func TestSwitchInvalidParams(t *testing.T) {
	t.Setenv("OCT_VRAM_GB", "24")
	m, _, _ := newModelsFixture(t, fixtureModelDecls(), nil)
	if _, e := m.SwitchModel("translate", "no-such"); e == nil || e.Code != protocol.CodeEInvalidParams {
		t.Fatalf("不存在目标应 E_INVALID_PARAMS: %v", e)
	}
	// ocr 能力无模型（本 fixture）→ 目标校验失败。
	if _, e := m.SwitchModel("ocr", "qwen2.5:3b"); e == nil || e.Code != protocol.CodeEInvalidParams {
		t.Fatalf("跨能力目标应 E_INVALID_PARAMS: %v", e)
	}
}

// waitReady 轮询 default 解析直到切换完成。
func waitReady(t *testing.T, m *Manager) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		if got, ok := m.models.ResolveFor("translate"); ok && got.ID == "qwen2.5:3b" {
			return
		}
		select {
		case <-deadline:
			t.Fatal("switch 未在期限内完成")
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// TestCapabilitiesList：capabilityView + limit（缺省 1 / concurrency 提升）。
func TestCapabilitiesList(t *testing.T) {
	t.Setenv("OCT_VRAM_GB", "24") // 探测成功：作者 default 7b 保持解析
	m, _, _ := newModelsFixture(t, fixtureModelDecls(), map[string]int{"translate": 2})
	views := m.CapabilitiesList()
	if len(views) != 1 || views[0].Name != "translate" || views[0].Limit != 2 {
		t.Fatalf("capabilityView 不符: %+v", views)
	}
	if views[0].Default == "" || len(views[0].Fallbacks) != 1 {
		t.Fatalf("default/fallbacks 不符: %+v", views[0])
	}
	m2, _, _ := newModelsFixture(t, fixtureModelDecls(), nil)
	if v := m2.CapabilitiesList(); v[0].Limit != 1 {
		t.Fatalf("未声明 limit 应缺省 1: %+v", v[0])
	}
}

// 守卫：errs 包引用确认（E_TIMEOUT 码比对）。
var _ = errs.Timeout
