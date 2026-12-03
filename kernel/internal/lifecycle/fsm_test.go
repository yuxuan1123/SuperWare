package lifecycle

import (
	"strings"
	"sync"
	"testing"
	"time"
)

// recorder 记录回调调用序列（动作断言用）。
type recorder struct {
	mu         sync.Mutex
	calls      []string
	busyKilled bool // OnBusyExpired 返回值
}

func (r *recorder) record(s string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, s)
}

func (r *recorder) callsString() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.calls, ",")
}

func (r *recorder) OnStart()                 { r.record("OnStart") }
func (r *recorder) OnHandshake()             { r.record("OnHandshake") }
func (r *recorder) OnKillWithRetry(d string) { r.record("OnKillWithRetry:" + d) }
func (r *recorder) OnCrash(d string)         { r.record("OnCrash:" + d) }
func (r *recorder) OnRecycle()               { r.record("OnRecycle") }
func (r *recorder) OnStopEnter()             { r.record("OnStopEnter") }
func (r *recorder) OnDrainingExit() bool     { r.record("OnDrainingExit"); return true }
func (r *recorder) OnDrainDone()             { r.record("OnDrainDone") }
func (r *recorder) OnKillTree()              { r.record("OnKillTree") }
func (r *recorder) OnDepError(s string)      { r.record("OnDepError:" + s) }
func (r *recorder) OnBusyExpired() bool      { r.record("OnBusyExpired"); return r.busyKilled }

// waitState 轮询等待状态到达（事件处理是异步的）。
func waitState(t *testing.T, m *Machine, want State) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if m.State() == want {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("等待状态 %s 超时，当前 %s（调用序列：%s）",
		want, m.State(), m.handler.(*recorder).callsString())
}

// waitCalls 轮询等待动作序列到达期望值。
// fsm.apply 先落状态再执行动作（见 fsm.go apply 注释），waitState 返回
// 与动作完成之间存在窗口，直接断言 callsString 有竞态。
func waitCalls(t *testing.T, r *recorder, want string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if r.callsString() == want {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("动作序列 = %s, want %s", r.callsString(), want)
}

func newTestMachine(t *testing.T) (*Machine, *recorder) {
	t.Helper()
	r := &recorder{}
	m := NewMachine("test-plugin", r)
	t.Cleanup(m.Close)
	return m, r
}

// TestStartTimeoutGetter：§5.3 握手超时配置可读（ensureRunning 预算对齐用，
// H 段验收修正——启动等待窗口须 ≥ 握手窗口，见 rpc.go ensureRunning）。
func TestStartTimeoutGetter(t *testing.T) {
	m, _ := newTestMachine(t)
	if got := m.StartTimeout(); got != 5*time.Second {
		t.Fatalf("默认 StartTimeout = %v, want 5s", got)
	}
	m.SetTimeouts(2500*time.Millisecond, 0)
	if got := m.StartTimeout(); got != 2500*time.Millisecond {
		t.Fatalf("配置后 StartTimeout = %v, want 2500ms", got)
	}
	// 0 不改动（SetTimeouts 语义：仅正数生效）。
	m.SetTimeouts(0, 0)
	if got := m.StartTimeout(); got != 2500*time.Millisecond {
		t.Fatalf("SetTimeouts(0) 不应改动 StartTimeout: %v", got)
	}
}

// TestHappyPath 全路径正例：registered→starting→running→draining→stopped（§6.2）。
func TestHappyPath(t *testing.T) {
	m, r := newTestMachine(t)
	if got := m.State(); got != StateRegistered {
		t.Fatalf("初始态 = %s, want registered", got)
	}
	m.Send(EvStart, EventArg{})
	waitState(t, m, StateStarting)
	m.Send(EvHandshake, EventArg{})
	waitState(t, m, StateRunning)
	m.Send(EvStop, EventArg{})
	waitState(t, m, StateDraining)
	m.Send(EvDrainDone, EventArg{})
	waitState(t, m, StateStopped)
	want := "OnStart,OnHandshake,OnStopEnter,OnDrainDone"
	waitCalls(t, r, want)
}

// TestHandshakeTimeout：starting + evTimeout → stopped，Kill + 退避重试（§6.2）。
func TestHandshakeTimeout(t *testing.T) {
	m, r := newTestMachine(t)
	m.Send(EvStart, EventArg{})
	waitState(t, m, StateStarting)
	m.Send(EvTimeout, EventArg{})
	waitState(t, m, StateStopped)
	waitCalls(t, r, "OnStart,OnKillWithRetry:E_HANDSHAKE_TIMEOUT")
}

// TestRecyclePath：running + evRecycle → idle，再 evStart 重新拉起（§6.2）。
func TestRecyclePath(t *testing.T) {
	m, r := newTestMachine(t)
	m.Send(EvStart, EventArg{})
	waitState(t, m, StateStarting)
	m.Send(EvHandshake, EventArg{})
	waitState(t, m, StateRunning)
	m.Send(EvRecycle, EventArg{})
	waitState(t, m, StateIdle)
	m.Send(EvStart, EventArg{})
	waitState(t, m, StateStarting)
	waitCalls(t, r, "OnStart,OnHandshake,OnRecycle,OnStart")
}

// TestCrashPath：running + evExit → stopped，记 crashed + 退避重试（§6.2/§6.4）。
func TestCrashPath(t *testing.T) {
	m, r := newTestMachine(t)
	m.Send(EvStart, EventArg{})
	waitState(t, m, StateStarting)
	m.Send(EvHandshake, EventArg{})
	waitState(t, m, StateRunning)
	m.Send(EvExit, EventArg{Detail: "exit code 1"})
	waitState(t, m, StateStopped)
	waitCalls(t, r, "OnStart,OnHandshake,OnCrash:exit code 1")
}

// TestStartingExit：starting + evExit 同样判 crashed（§6.2 running/starting 行）。
func TestStartingExit(t *testing.T) {
	m, r := newTestMachine(t)
	m.Send(EvStart, EventArg{})
	waitState(t, m, StateStarting)
	m.Send(EvExit, EventArg{Detail: "spawn 即退"})
	waitState(t, m, StateStopped)
	waitCalls(t, r, "OnStart,OnCrash:spawn 即退")
}

// TestDrainTimeoutPath：draining + evDrainTimeout → stopped（KillTree，§6.2/§6.7）。
func TestDrainTimeoutPath(t *testing.T) {
	m, r := newTestMachine(t)
	m.Send(EvStart, EventArg{})
	waitState(t, m, StateStarting)
	m.Send(EvHandshake, EventArg{})
	waitState(t, m, StateRunning)
	m.Send(EvStop, EventArg{})
	waitState(t, m, StateDraining)
	m.Send(EvDrainTimeout, EventArg{})
	waitState(t, m, StateStopped)
	waitCalls(t, r, "OnStart,OnHandshake,OnStopEnter,OnKillTree")
}

// TestAnyStateCommonEvents：evDepError/evPingTimeout 从任意态可达（§6.2「任意」行）。
func TestAnyStateCommonEvents(t *testing.T) {
	for _, start := range []struct {
		name  string
		event Event
	}{
		{"EvDepError", EvDepError},
		{"EvPingTimeout", EvPingTimeout},
	} {
		t.Run(start.name, func(t *testing.T) {
			for _, s := range []State{StateRegistered, StateStarting, StateRunning, StateIdle, StateDraining} {
				m, _ := newTestMachine(t)
				switch s {
				case StateStarting:
					m.Send(EvStart, EventArg{})
					waitState(t, m, StateStarting)
				case StateRunning:
					m.Send(EvStart, EventArg{})
					waitState(t, m, StateStarting)
					m.Send(EvHandshake, EventArg{})
					waitState(t, m, StateRunning)
				case StateIdle:
					m.Send(EvStart, EventArg{})
					waitState(t, m, StateStarting)
					m.Send(EvHandshake, EventArg{})
					waitState(t, m, StateRunning)
					m.Send(EvRecycle, EventArg{})
					waitState(t, m, StateIdle)
				case StateDraining:
					m.Send(EvStart, EventArg{})
					waitState(t, m, StateStarting)
					m.Send(EvHandshake, EventArg{})
					waitState(t, m, StateRunning)
					m.Send(EvStop, EventArg{})
					waitState(t, m, StateDraining)
				}
				m.Send(start.event, EventArg{Detail: "x"})
				waitState(t, m, StateStopped)
			}
		})
	}
}

// TestIllegalTransitions：非法转移拒绝并计数（§6.2：非法转移断言）。
func TestIllegalTransitions(t *testing.T) {
	cases := []struct {
		name  string
		setup func(m *Machine)
		event Event
	}{
		{"registered+EvHandshake", func(m *Machine) {}, EvHandshake},
		{"registered+EvRecycle", func(m *Machine) {}, EvRecycle},
		{"registered+EvStop", func(m *Machine) {}, EvStop},
		{"registered+EvDrainDone", func(m *Machine) {}, EvDrainDone},
		{"registered+EvDrainTimeout", func(m *Machine) {}, EvDrainTimeout},
		{"starting+EvRecycle", func(m *Machine) {
			m.Send(EvStart, EventArg{})
			waitState(t, m, StateStarting)
		}, EvRecycle},
		{"running+EvStart", func(m *Machine) {
			m.Send(EvStart, EventArg{})
			waitState(t, m, StateStarting)
			m.Send(EvHandshake, EventArg{})
			waitState(t, m, StateRunning)
		}, EvStart},
		{"idle+EvStop", func(m *Machine) {
			m.Send(EvStart, EventArg{})
			waitState(t, m, StateStarting)
			m.Send(EvHandshake, EventArg{})
			waitState(t, m, StateRunning)
			m.Send(EvRecycle, EventArg{})
			waitState(t, m, StateIdle)
		}, EvStop},
		{"stopped+EvRecycle", func(m *Machine) {
			m.Send(EvStart, EventArg{})
			waitState(t, m, StateStarting)
			m.Send(EvTimeout, EventArg{})
			waitState(t, m, StateStopped)
		}, EvRecycle},
		{"draining+EvHandshake", func(m *Machine) {
			m.Send(EvStart, EventArg{})
			waitState(t, m, StateStarting)
			m.Send(EvHandshake, EventArg{})
			waitState(t, m, StateRunning)
			m.Send(EvStop, EventArg{})
			waitState(t, m, StateDraining)
		}, EvHandshake},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := newTestMachine(t)
			tc.setup(m)
			before := m.State()
			m.Send(tc.event, EventArg{})
			time.Sleep(20 * time.Millisecond) // 给 loop 处理时间
			if m.IllegalTransitions() == 0 {
				t.Fatalf("期望非法转移被拒绝计数，当前计数 0（状态 %s 收到 %s）", before, tc.event)
			}
			if got := m.State(); got != before {
				t.Fatalf("非法转移不应改变状态：%s → %s", before, got)
			}
		})
	}
}

// TestBusyDeclared：busy 声明是修饰字段更新，不转移状态（§6.5）。
func TestBusyDeclared(t *testing.T) {
	m, _ := newTestMachine(t)
	m.Send(EvStart, EventArg{})
	waitState(t, m, StateStarting)
	m.Send(EvHandshake, EventArg{})
	waitState(t, m, StateRunning)
	until := time.Now().Add(time.Minute)
	m.Send(EvBusyDeclared, EventArg{BusyUntil: until})
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if !m.Snapshot().BusyUntil.IsZero() {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	snap := m.Snapshot()
	if !snap.BusyUntil.Equal(until) {
		t.Fatalf("busyUntil = %v, want %v", snap.BusyUntil, until)
	}
	if m.State() != StateRunning {
		t.Fatalf("busy 声明不应转移状态：%s", m.State())
	}
	// 退出 busy：零值。
	m.Send(EvBusyDeclared, EventArg{})
	deadline = time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if m.Snapshot().BusyUntil.IsZero() {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	if !m.Snapshot().BusyUntil.IsZero() {
		t.Fatalf("busy 退出后 busyUntil 应归零")
	}
}

// TestActivityEvidence：活性证据更新 lastActiveAt，pong 同时刷 lastPongAt（§6.3）。
func TestActivityEvidence(t *testing.T) {
	m, _ := newTestMachine(t)
	m.Send(EvStart, EventArg{})
	waitState(t, m, StateStarting)
	m.Send(EvHandshake, EventArg{})
	waitState(t, m, StateRunning)
	m.Send(EvActivity, EventArg{Pong: false})
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if !m.Snapshot().LastActiveAt.IsZero() {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	snap := m.Snapshot()
	if snap.LastActiveAt.IsZero() {
		t.Fatal("lastActiveAt 应被刷新")
	}
	if !snap.LastPongAt.IsZero() {
		t.Fatal("非 pong 行不应刷 lastPongAt")
	}
	m.Send(EvActivity, EventArg{Pong: true})
	deadline = time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if !m.Snapshot().LastPongAt.IsZero() {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	if m.Snapshot().LastPongAt.IsZero() {
		t.Fatal("pong 应刷 lastPongAt")
	}
}

// TestBusyExpiredAction：evBusyExpired 触发查活回调且不转移状态（§6.2「(查活)」行）。
func TestBusyExpiredAction(t *testing.T) {
	m, r := newTestMachine(t)
	r.busyKilled = true
	m.Send(EvStart, EventArg{})
	waitState(t, m, StateStarting)
	m.Send(EvHandshake, EventArg{})
	waitState(t, m, StateRunning)
	m.Send(EvBusyExpired, EventArg{})
	waitCalls(t, r, "OnStart,OnHandshake,OnBusyExpired")
	if m.State() != StateRunning {
		t.Fatalf("evBusyExpired 不应转移状态：%s", m.State())
	}
}

// TestDeadlineFields：evStart 设 startDeadline、evStop 设 drainDeadline（§6.2 修饰字段）。
func TestDeadlineFields(t *testing.T) {
	m, _ := newTestMachine(t)
	m.Send(EvStart, EventArg{})
	sent := time.Now() // 基准取 Send 返回后：动作在基准之后执行，deadline 只会更晚
	waitState(t, m, StateStarting)
	snap := m.Snapshot()
	// 下界保语义（deadline=now+startTimeout，时钟不回拨则不会早于 sent+5s），
	// 上界只防「未设 deadline」回归——全仓并行/CI 负载下动作执行延迟可达
	// 数秒，紧上界（+6s）会 flaky（M4 D 段修复，见 PROBLEMS）。
	if snap.StartDeadline.Before(sent.Add(4*time.Second)) ||
		snap.StartDeadline.After(sent.Add(60*time.Second)) {
		t.Fatalf("startDeadline 异常：%v（sent=%v）", snap.StartDeadline, sent)
	}
	m.Send(EvHandshake, EventArg{})
	waitState(t, m, StateRunning)
	m.Send(EvStop, EventArg{})
	stopped := time.Now()
	waitState(t, m, StateDraining)
	snap = m.Snapshot()
	if snap.DrainDeadline.Before(stopped.Add(time.Second)) ||
		snap.DrainDeadline.After(stopped.Add(60*time.Second)) {
		t.Fatalf("drainDeadline 异常：%v（sent=%v）", snap.DrainDeadline, stopped)
	}
}
