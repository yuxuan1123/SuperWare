package lifecycle

// G 段（P8）kernel.stats 单测（§5.6）：
//   - within24h 窗口边界（23h59m 计入、恰 24h / 24h1m 不计、未来不计）
//   - Stats 汇总口径：plugins 计数、running 仅 StateRunning、
//     crashes24h 只计 24h 窗口内 crashed/E_* 审计条目

import (
	"path/filepath"
	"testing"
	"time"

	"superware/kernel/internal/logx"
	"superware/kernel/internal/perms"
	"superware/kernel/internal/registry"
	"superware/kernel/internal/resources"
	rtx "superware/kernel/internal/runtime"
)

func TestWithin24h(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name string
		age  time.Duration
		want bool
	}{
		{"0s 计入", 0, true},
		{"23h59m 计入", 23*time.Hour + 59*time.Minute, true},
		{"恰 24h 不计入（窗口开区间）", 24 * time.Hour, false},
		{"24h1m 不计入", 24*time.Hour + time.Minute, false},
		{"48h 不计入", 48 * time.Hour, false},
	} {
		got := within24h(now, now.Add(-tc.age))
		if got != tc.want {
			t.Errorf("%s: within24h=%v want %v", tc.name, got, tc.want)
		}
	}
	// 未来时间戳不计入（防御时钟回拨）。
	if within24h(now, now.Add(time.Hour)) {
		t.Errorf("未来时间戳不得计入 24h 窗口")
	}
}

// TestStatsAggregate 验证 Stats 汇总口径（plugins/running/crashes24h；
// memBytes 依赖真实 Job，harness T8 断言）。
func TestStatsAggregate(t *testing.T) {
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
		log:  log,
		reg:  reg,
		gate: gate,
		rt:   rtx.New("", ""),
		res:  resources.NewManager(log, nil, nil),
	}
	mgr.plugins = map[string]*Plugin{}
	mfA := Manifest{ID: "oct.a", Type: "go", Entry: "a.exe"}
	mfB := Manifest{ID: "oct.b", Type: "go", Entry: "b.exe"}
	pa := NewPlugin(mfA, t.TempDir(), mgr)
	pb := NewPlugin(mfB, t.TempDir(), mgr)
	mgr.mu.Lock()
	mgr.plugins["oct.a"] = pa
	mgr.plugins["oct.b"] = pb
	mgr.mu.Unlock()

	st := mgr.Stats()
	if st.Plugins != 2 || st.Running != 0 {
		t.Fatalf("基线不符: %+v（应 plugins=2 running=0）", st)
	}

	// 注入审计：24h 内 crashed ×1 + E_BUSY_TIMEOUT ×1、25h 前 crashed ×1、
	// 24h 内非终止类（starting）不计。
	now := time.Now()
	_ = reg.Mutate(func(d *registry.Data) error {
		recA := d.Plugins["oct.a"]
		registry.AppendAudit(&recA, "crashed", "exit code 1")
		registry.AppendAudit(&recA, "E_BUSY_TIMEOUT", "busy exceed")
		registry.AppendAudit(&recA, "starting", "normal")
		recA.Audit = append(recA.Audit, registry.AuditRec{
			Ts: now.Add(-25 * time.Hour), Evt: "crashed", Detail: "stale",
		})
		d.Plugins["oct.a"] = recA
		return nil
	})
	st2 := mgr.Stats()
	if st2.Crashes24h != 2 {
		t.Fatalf("crashes24h 应为 2（24h 内 crashed+E_*，25h 前与 starting 不计），实际 %d", st2.Crashes24h)
	}
}
