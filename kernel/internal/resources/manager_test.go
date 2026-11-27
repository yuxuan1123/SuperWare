package resources

// §9.3 真值表全量单测（4 行组合 × tool/model 双列 = 8 格）+
// §9.1/§9.2 级联、复用、LastActive 语义。

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"superware/kernel/internal/logx"
)

// mockProc 记录 Start/Stop 的进程桩。
type mockProc struct {
	started atomic.Bool
	stopped atomic.Bool
}

func (p *mockProc) Start() error {
	p.started.Store(true)
	return nil
}
func (p *mockProc) Stop() error {
	p.stopped.Store(true)
	return nil
}

// newTestManager 建测试 Manager（spawn 计数 + mock 进程）。
func newTestManager(t *testing.T) (*Manager, *int32, *logx.Logger) {
	t.Helper()
	log, err := logx.New("")
	if err != nil {
		t.Fatalf("logx.New: %v", err)
	}
	t.Cleanup(func() { log.Close() })
	var spawns int32
	run := func(_ context.Context, id string, _ StopPolicy) (Process, error) {
		atomic.AddInt32(&spawns, 1)
		return &mockProc{}, nil
	}
	m := NewManager(log, run, func(_ context.Context, _ string) error { return nil })
	t.Cleanup(m.Close)
	return m, &spawns, log
}

// ---- 真值表（§9.3 8 格）----

// refCount>0 任意策略：tool 不关闭 / model 不卸载（§9.3 第 1 行）。
func TestTruthRefCountPositive(t *testing.T) {
	for _, mode := range []string{PolicyResident, PolicyIdleTimeout, PolicyOnDemand} {
		t.Run(mode, func(t *testing.T) {
			m, spawns, _ := newTestManager(t)
			if _, err := m.Register("t", KindTool, StopPolicy{Mode: mode}, ""); err != nil {
				t.Fatal(err)
			}
			if _, err := m.Register("md", KindModel, StopPolicy{Mode: mode}, ""); err != nil {
				t.Fatal(err)
			}
			// 各 Acquire 2 次：refCount=2；Release 1 次 → refCount=1 > 0。
			if _, err := m.Acquire(context.Background(), "t"); err != nil {
				t.Fatalf("Acquire tool: %v", err)
			}
			if _, err := m.Acquire(context.Background(), "t"); err != nil {
				t.Fatalf("Acquire tool: %v", err)
			}
			if _, err := m.Acquire(context.Background(), "md"); err != nil {
				t.Fatalf("Acquire model: %v", err)
			}
			if _, err := m.Acquire(context.Background(), "md"); err != nil {
				t.Fatalf("Acquire model: %v", err)
			}
			m.Release("t")
			m.Release("md")
			m.sweep(time.Now().Add(time.Hour)) // 任意 sweep 不得影响
			if e := m.mustEntry(t, "t"); e.stateTool() != ToolRunning {
				t.Fatalf("refCount>0 tool 不应关闭，got %s", e.stateTool())
			}
			if atomic.LoadInt32(spawns) != 1 {
				t.Fatalf("复用失败：spawn 次数 %d，want 1", atomic.LoadInt32(spawns))
			}
			if e := m.mustEntry(t, "md"); e.stateModel() != ModelReady {
				t.Fatalf("refCount>0 model 不应卸载，got %s", e.stateModel())
			}
		})
	}
}

// =0 resident：不关闭 / 不卸载（backend 保持，§9.3 第 2 行）。
func TestTruthResidentZero(t *testing.T) {
	m, spawns, _ := newTestManager(t)
	if _, err := m.Register("t", KindTool, StopPolicy{Mode: PolicyResident}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Register("md", KindModel, StopPolicy{Mode: PolicyResident}, "t"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Acquire(context.Background(), "t"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Acquire(context.Background(), "md"); err != nil {
		t.Fatal(err)
	}
	m.Release("md")
	m.Release("t")
	m.sweep(time.Now().Add(time.Hour))
	if e := m.mustEntry(t, "t"); e.stateTool() != ToolRunning {
		t.Fatalf("resident tool 归零后不应关闭，got %s", e.stateTool())
	}
	if e := m.mustEntry(t, "md"); e.stateModel() != ModelReady {
		t.Fatalf("resident model 归零后不应卸载，got %s", e.stateModel())
	}
	// resident model 不卸载 → backend 引用保持（§9.2 backend 等全部归零才停）。
	if c := m.mustEntry(t, "t").RefCount(); c != 1 {
		t.Fatalf("resident model 归零不卸载，backend 引用应保持 1，got %d", c)
	}
	_ = spawns
}

// =0 idleTimeout：空闲到点关闭 / 卸载。
func TestTruthIdleTimeoutZero(t *testing.T) {
	m, _, _ := newTestManager(t)
	pol := StopPolicy{Mode: PolicyIdleTimeout, IdleTimeout: 2 * time.Second}
	if _, err := m.Register("t", KindTool, pol, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Register("md", KindModel, pol, "t"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Acquire(context.Background(), "t"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Acquire(context.Background(), "md"); err != nil {
		t.Fatal(err)
	}
	m.Release("md")
	m.Release("t")
	// 未到点：不关。
	m.sweep(time.Now().Add(time.Second))
	if e := m.mustEntry(t, "t"); e.stateTool() != ToolRunning {
		t.Fatalf("idleTimeout 未到点不应关闭")
	}
	// 到点：关 + 卸载。
	m.sweep(time.Now().Add(3 * time.Second))
	if e := m.mustEntry(t, "t"); e.stateTool() != ToolRegistered {
		t.Fatalf("idleTimeout 到点 tool 应关闭，got %s", e.stateTool())
	}
	if e := m.mustEntry(t, "md"); e.stateModel() != ModelUnregistered {
		t.Fatalf("idleTimeout 到点 model 应卸载，got %s", e.stateModel())
	}
}

// =0 onDemand：立即关闭 / 立即卸载（model 不删盘——M1 无盘操作，状态转移即卸载）。
func TestTruthOnDemandZero(t *testing.T) {
	m, _, _ := newTestManager(t)
	pol := StopPolicy{Mode: PolicyOnDemand}
	if _, err := m.Register("t", KindTool, pol, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Register("md", KindModel, pol, "t"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Acquire(context.Background(), "t"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Acquire(context.Background(), "md"); err != nil {
		t.Fatal(err)
	}
	m.Release("md") // 立即卸载 + Release(backend)
	m.Release("t")  // 立即关闭
	if e := m.mustEntry(t, "md"); e.stateModel() != ModelUnregistered {
		t.Fatalf("onDemand model 应立即卸载，got %s", e.stateModel())
	}
	if e := m.mustEntry(t, "t"); e.stateTool() != ToolRegistered {
		t.Fatalf("onDemand tool 应立即关闭，got %s", e.stateTool())
	}
}

// ---- §9.2 引用计数级联 ----

// 多模型 backend 计数：backend 引用 = 依赖模型数 + 直接使用数；
// 任一模型卸载只减自身，backend 全部归零才停。
func TestBackendRefCountCascade(t *testing.T) {
	m, spawns, _ := newTestManager(t)
	pol := StopPolicy{Mode: PolicyOnDemand}
	if _, err := m.Register("backend", KindTool, pol, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Register("m1", KindModel, pol, "backend"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Register("m2", KindModel, pol, "backend"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Acquire(context.Background(), "m1"); err != nil {
		t.Fatalf("Acquire m1: %v", err)
	}
	if _, err := m.Acquire(context.Background(), "m2"); err != nil {
		t.Fatalf("Acquire m2: %v", err)
	}
	// backend 计数 = 2（模型级联），spawn 仅 1 次（复用）。
	if c := m.mustEntry(t, "backend").RefCount(); c != 2 {
		t.Fatalf("backend RefCount = %d, want 2（§9.2 级联）", c)
	}
	if atomic.LoadInt32(spawns) != 1 {
		t.Fatalf("backend 只应派生 1 次")
	}
	m.Release("m1")
	if c := m.mustEntry(t, "backend").RefCount(); c != 1 {
		t.Fatalf("m1 卸载后 backend RefCount = %d, want 1", c)
	}
	if e := m.mustEntry(t, "backend"); e.stateTool() != ToolRunning {
		t.Fatalf("backend 未归零不应停")
	}
	m.Release("m2") // backend 归零 → onDemand 立即停
	if e := m.mustEntry(t, "backend"); e.stateTool() != ToolRegistered {
		t.Fatalf("backend 归零后应停（onDemand）")
	}
	if c := m.mustEntry(t, "backend").RefCount(); c != 0 {
		t.Fatalf("backend RefCount = %d, want 0", c)
	}
}

// 直接使用 + 模型依赖混合计数（§9.2：backend 计数 = 依赖模型数 + 直接使用数）。
func TestBackendMixedRefCount(t *testing.T) {
	m, _, _ := newTestManager(t)
	pol := StopPolicy{Mode: PolicyOnDemand}
	if _, err := m.Register("backend", KindTool, pol, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Register("m1", KindModel, pol, "backend"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Acquire(context.Background(), "backend"); err != nil { // 直接使用
		t.Fatal(err)
	}
	if _, err := m.Acquire(context.Background(), "m1"); err != nil { // 模型级联
		t.Fatal(err)
	}
	if c := m.mustEntry(t, "backend").RefCount(); c != 2 {
		t.Fatalf("backend RefCount = %d, want 2（直接 + 级联）", c)
	}
	m.Release("backend")
	m.Release("m1")
	if e := m.mustEntry(t, "backend"); e.stateTool() != ToolRegistered {
		t.Fatalf("backend 全归零后应停")
	}
}

// ---- 复用与 LastActive ----

// 两次 Acquire 只派生一次；两次 Release 后才停（§9.2 MUST 复用仅 +1）。
func TestAcquireReuse(t *testing.T) {
	m, spawns, _ := newTestManager(t)
	if _, err := m.Register("t", KindTool, StopPolicy{Mode: PolicyOnDemand}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Acquire(context.Background(), "t"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Acquire(context.Background(), "t"); err != nil {
		t.Fatal(err)
	}
	if atomic.LoadInt32(spawns) != 1 {
		t.Fatalf("spawn %d 次，want 1（复用）", atomic.LoadInt32(spawns))
	}
	m.Release("t")
	if e := m.mustEntry(t, "t"); e.stateTool() != ToolRunning {
		t.Fatalf("refCount=1 时不应停")
	}
	m.Release("t")
	if e := m.mustEntry(t, "t"); e.stateTool() != ToolRegistered {
		t.Fatalf("refCount=0 后应停（onDemand）")
	}
}

// LastActive 随 Acquire/Release 刷新（§9.3 首版真实现）。
func TestLastActiveAdvances(t *testing.T) {
	m, _, _ := newTestManager(t)
	if _, err := m.Register("t", KindTool, StopPolicy{Mode: PolicyResident}, ""); err != nil {
		t.Fatal(err)
	}
	e, err := m.Acquire(context.Background(), "t")
	if err != nil {
		t.Fatal(err)
	}
	first := e.LastActive()
	time.Sleep(20 * time.Millisecond)
	m.Release("t")
	second := e.LastActive()
	if !second.After(first) {
		t.Fatalf("LastActive 未随使用刷新: first=%v second=%v", first, second)
	}
}

// ---- 状态枚举按 Kind 分开（§9.1 MUST）+ 断言式读取 ----

func TestStateKindAssertion(t *testing.T) {
	m, _, _ := newTestManager(t)
	if _, err := m.Register("t", KindTool, StopPolicy{}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Register("md", KindModel, StopPolicy{}, ""); err != nil {
		t.Fatal(err)
	}
	e := m.mustEntry(t, "t")
	if _, ok := e.State().(ToolState); !ok {
		t.Fatalf("tool State 应返回 ToolState")
	}
	md := m.mustEntry(t, "md")
	if _, ok := md.State().(ModelState); !ok {
		t.Fatalf("model State 应返回 ModelState")
	}
}

// ---- 边界 ----

// Acquire 未登记资源 → error；Release 未登记 → 不 panic（warn）。
func TestUnknownID(t *testing.T) {
	m, _, _ := newTestManager(t)
	if _, err := m.Acquire(context.Background(), "nope"); err == nil {
		t.Fatalf("Acquire 未登记资源应报错")
	}
	m.Release("nope") // 只 warn 不 panic
}

// 默认 ensurer（nil）→ Acquire(model) 返回 E_MODEL_NOT_READY（M1 边界）。
func TestModelNotReadyDefault(t *testing.T) {
	log, err := logx.New("")
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	m := NewManager(log, func(_ context.Context, _ string, _ StopPolicy) (Process, error) {
		return &mockProc{}, nil
	}, nil)
	defer m.Close()
	if _, err := m.Register("md", KindModel, StopPolicy{}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Acquire(context.Background(), "md"); err == nil {
		t.Fatalf("M1 无权重加载：Acquire(model) 应返回 E_MODEL_NOT_READY")
	}
}

// 并发 Acquire 竞态：双 goroutine 同时 Acquire 只 spawn 一次。
func TestConcurrentAcquireSingleSpawn(t *testing.T) {
	m, spawns, _ := newTestManager(t)
	if _, err := m.Register("t", KindTool, StopPolicy{Mode: PolicyResident}, ""); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errsCh := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := m.Acquire(context.Background(), "t"); err != nil {
				errsCh <- err
			}
		}()
	}
	wg.Wait()
	close(errsCh)
	for err := range errsCh {
		t.Fatalf("并发 Acquire: %v", err)
	}
	if atomic.LoadInt32(spawns) != 1 {
		t.Fatalf("并发 Acquire spawn %d 次，want 1", atomic.LoadInt32(spawns))
	}
	if c := m.mustEntry(t, "t").RefCount(); c != 8 {
		t.Fatalf("RefCount = %d, want 8", c)
	}
}

// mustEntry 取条目（测试辅助）。
func (m *Manager) mustEntry(t *testing.T, id string) *Entry {
	t.Helper()
	e, err := m.mustGet(id)
	if err != nil {
		t.Fatalf("mustGet(%s): %v", id, err)
	}
	return e
}

// 错误注入：ToolRunner 失败 → Acquire 透传错误，计数不增。
func TestAcquireRunnerError(t *testing.T) {
	log, err := logx.New("")
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	m := NewManager(log, func(_ context.Context, _ string, _ StopPolicy) (Process, error) {
		return nil, errors.New("注入：派生失败")
	}, nil)
	defer m.Close()
	if _, err := m.Register("t", KindTool, StopPolicy{}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Acquire(context.Background(), "t"); err == nil {
		t.Fatalf("runner 失败应报错")
	}
	if c := m.mustEntry(t, "t").RefCount(); c != 0 {
		t.Fatalf("失败 Acquire 不得计数，RefCount = %d", c)
	}
}
