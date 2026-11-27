package lifecycle

// E 段（P6）busy 合规巡检单测（§6.5-3）：
// ① 阈值 = request_timeout_ms/2 精确生效（1s 内调用不触发）；
// ② 未声明 busy 超阈值 → warn/audit/plugin.health 事件；
// ③ 已声明 busy → 豁免（无告警）。

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"superware/kernel/internal/logx"
	"superware/kernel/internal/perms"
	"superware/kernel/internal/registry"
	"superware/kernel/internal/resources"
	rtx "superware/kernel/internal/runtime"
	"superware/kernel/pkg/protocol"
)

// newBusyFixture 构造 busyScan 测试环境（emit 收集事件）。
func newBusyFixture(t *testing.T, requestTimeoutMs int64) (*Plugin, *[]protocol.EventParams) {
	t.Helper()
	log, err := logx.New("")
	if err != nil {
		t.Fatalf("logx.New: %v", err)
	}
	t.Cleanup(func() { log.Close() })
	gate, err := perms.New("")
	if err != nil {
		t.Fatalf("perms.New: %v", err)
	}
	reg, err := registry.Open(filepath.Join(t.TempDir(), "registry.json"))
	if err != nil {
		t.Fatalf("registry.Open: %v", err)
	}
	var events []protocol.EventParams
	var mu sync.Mutex
	emit := func(e protocol.EventParams) {
		mu.Lock()
		events = append(events, e)
		mu.Unlock()
	}
	mgr := &Manager{
		log:  log,
		rt:   rtx.New("", ""),
		gate: gate,
		res:  resources.NewManager(log, nil, nil),
		emit: emit,
		reg:  reg,
	}
	mf := Manifest{ID: "oct.test-busy", Type: "python", Entry: "main.py"}
	mf.Limits.RequestTimeoutMs = requestTimeoutMs
	p := NewPlugin(mf, t.TempDir(), mgr)
	return p, &events
}

// seedInflight 预置在途调用（now 为基准时间）。
func (p *Plugin) seedInflight(now time.Time, method string, age time.Duration) {
	p.inflightMu.Lock()
	p.inflightStart[p.callSeq.Add(1)] = inflightCall{Method: method, Start: now.Add(-age)}
	p.inflightMu.Unlock()
}

// TestBusyScanThreshold 阈值精确生效：request_timeout_ms=2000 → 阈值 1s；
// 0.9s 在途不触发，1.1s 触发。
func TestBusyScanThreshold(t *testing.T) {
	p, events := newBusyFixture(t, 2000)
	now := time.Now()
	p.seedInflight(now, "echo", 900*time.Millisecond)
	p.busyScan(now)
	if len(*events) != 0 {
		t.Fatalf("0.9s 在途（< 阈值 1s）不得触发，实际事件 %d", len(*events))
	}
	p.seedInflight(now, "echo", 1100*time.Millisecond)
	p.busyScan(now)
	if len(*events) == 0 {
		t.Fatalf("1.1s 在途（> 阈值 1s）必须触发 plugin.health 事件")
	}
	var d struct {
		Status      string `json:"status"`
		Method      string `json:"method"`
		ThresholdMs int64  `json:"thresholdMs"`
	}
	if err := json.Unmarshal((*events)[0].Data, &d); err != nil || d.Status != "busy_undeclared" ||
		d.Method != "echo" || d.ThresholdMs != 1000 {
		t.Fatalf("health 事件内容不符: %s err=%v", (*events)[0].Data, err)
	}
}

// TestBusyScanDeclaredExempt 已声明 busy → 豁免（§6.5 规则 3）。
func TestBusyScanDeclaredExempt(t *testing.T) {
	p, events := newBusyFixture(t, 2000)
	now := time.Now()
	p.fsm.Send(EvBusyDeclared, EventArg{BusyUntil: now.Add(10 * time.Second)})
	time.Sleep(50 * time.Millisecond) // 等 fsm 消费
	p.seedInflight(now, "echo", 5*time.Second)
	p.busyScan(now)
	if len(*events) != 0 {
		t.Fatalf("已声明 busy 的在途调用必须豁免，实际事件 %d", len(*events))
	}
}

// TestInflightOverTable 阈值过滤表驱动（纯函数边界）。
func TestInflightOverTable(t *testing.T) {
	p, _ := newBusyFixture(t, 2000)
	now := time.Now()
	p.seedInflight(now, "a", 1500*time.Millisecond) // 超
	p.seedInflight(now, "b", 500*time.Millisecond)  // 未超
	p.seedInflight(now, "c", 1000*time.Millisecond) // 恰等阈值不触发（> 才计）
	got := p.inflightOver(now, time.Second)
	if len(got) != 1 || got[0].Method != "a" {
		var names []string
		for _, c := range got {
			names = append(names, c.Method)
		}
		t.Fatalf("阈值过滤不符：应仅 [a]，实际 %v", names)
	}
}

// TestBusyScanAudit 触发时落 registry audit（E_BUSY_UNDECLARED）。
func TestBusyScanAudit(t *testing.T) {
	log, err := logx.New("")
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	gate, err := perms.New("")
	if err != nil {
		t.Fatal(err)
	}
	reg, err := registry.Open(filepath.Join(t.TempDir(), "registry.json"))
	if err != nil {
		t.Fatal(err)
	}
	mgr := &Manager{
		log: log, rt: rtx.New("", ""), gate: gate,
		res: resources.NewManager(log, nil, nil),
		reg: reg,
	}
	mf := Manifest{ID: "oct.test-busy", Type: "python", Entry: "main.py"}
	mf.Limits.RequestTimeoutMs = 2000
	p := NewPlugin(mf, t.TempDir(), mgr)
	now := time.Now()
	p.seedInflight(now, "echo", 3*time.Second)
	p.busyScan(now)
	// registry 里出现 E_BUSY_UNDECLARED audit。
	found := false
	_ = reg.Mutate(func(d *registry.Data) error {
		rec := d.Plugins[p.ID]
		for _, a := range rec.Audit {
			if a.Evt == "E_BUSY_UNDECLARED" && strings.Contains(a.Detail, "echo") {
				found = true
			}
		}
		return nil
	})
	if !found {
		t.Fatalf("busyScan 未落 E_BUSY_UNDECLARED 审计")
	}
}
