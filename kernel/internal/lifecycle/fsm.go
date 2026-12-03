// Package lifecycle 实现 §6.2 插件生命周期状态机（表驱动，完整转移表）。
//
// 原则（§6.2）：事件经 stEvCh chan（容量 128）汇入单一状态机 goroutine；
// 任何其它 goroutine 不得直接写状态字段。修饰字段（busyUntil 等）同样只
// 经事件通道更新。EvBusyDeclared/EvActivity 是修饰字段更新通道（非状态
// 转移），属文档外扩展（§6.2 转移表未含，实现细节在此显式标注）。
package lifecycle

import (
	"fmt"
	"sync/atomic"
	"time"
)

// State 是插件生命周期状态（§6.2）。
type State int

const (
	// StateRegistered 已登记（等待触发）。
	StateRegistered State = iota
	// StateStarting 启动中（spawn 已发出，等握手）。
	StateStarting
	// StateRunning 运行中。
	StateRunning
	// StateIdle 空闲（进程停止，等待再次拉起）。
	StateIdle
	// StateDraining 停止宽限期（拒绝新调用、等在途调用完成）。
	StateDraining
	// StateStopped 终态（等待触发）。
	StateStopped
)

// String 返回状态名（registry.json / 事件流使用，§6.8）。
func (s State) String() string {
	switch s {
	case StateRegistered:
		return "registered"
	case StateStarting:
		return "starting"
	case StateRunning:
		return "running"
	case StateIdle:
		return "idle"
	case StateDraining:
		return "draining"
	case StateStopped:
		return "stopped"
	default:
		return "unknown"
	}
}

// Event 是状态机事件（§6.2 转移表左列）。
type Event int

const (
	// EvStart 启动（spawn + 注入环境变量 + 计时 startDeadline）。
	EvStart Event = iota
	// EvHandshake 握手成功 → running，广播 plugin.state。
	EvHandshake
	// EvTimeout starting 阶段握手超时 → Kill + E_HANDSHAKE_TIMEOUT + 按退避重试。
	EvTimeout
	// EvRecycle 空闲回收 → idle（进程停止，资源 release）。
	EvRecycle
	// EvExit 进程退出（running/starting）→ stopped，记 crashed + 退避重试。
	EvExit
	// EvStop 停止请求 → draining（拒新调用、等在途、drainDeadline）。
	EvStop
	// EvDrainDone 在途完成 → stopped（优雅关闭）。
	EvDrainDone
	// EvDrainTimeout 宽限期耗尽 → stopped（KillTree）。
	EvDrainTimeout
	// EvDepError 依赖安装失败 → stopped(E_DEPENDENCY_ERROR)。
	EvDepError
	// EvPingTimeout 心跳超时判 crashed → stopped + 退避重试。
	EvPingTimeout
	// EvBusyExpired 超 busyUntil → 查活（2s 强 ping，无响应 Kill）。不转移状态。
	EvBusyExpired
	// EvBusyDeclared 声明/退出 busy（§6.5：busyUntil 修饰字段更新，非状态转移）。
	EvBusyDeclared
	// EvActivity 活性证据（§6.3：任何成功读到的协议行都算活性证据，不只 pong）。
	EvActivity
)

func (e Event) String() string {
	switch e {
	case EvStart:
		return "evStart"
	case EvHandshake:
		return "evHandshake"
	case EvTimeout:
		return "evTimeout"
	case EvRecycle:
		return "evRecycle"
	case EvExit:
		return "evExit"
	case EvStop:
		return "evStop"
	case EvDrainDone:
		return "evDrainDone"
	case EvDrainTimeout:
		return "evDrainTimeout"
	case EvDepError:
		return "evDepError"
	case EvPingTimeout:
		return "evPingTimeout"
	case EvBusyExpired:
		return "evBusyExpired"
	case EvBusyDeclared:
		return "evBusyDeclared"
	case EvActivity:
		return "evActivity"
	default:
		return "unknown"
	}
}

// EventArg 是事件携带的上下文。
type EventArg struct {
	// BusyUntil：EvBusyDeclared 时生效（零值 = 退出 busy，§6.5）。
	BusyUntil time.Time
	// Pong：EvActivity 时 true 表示本行是 pong（同时刷新 lastPongAt）。
	Pong bool
	// Detail：EvExit/EvDepError/EvPingTimeout 的说明（退出码 / 依赖错误）。
	Detail string
}

// Snapshot 是状态机只读快照（§6.2 修饰字段）。
type Snapshot struct {
	State         State
	BusyUntil     time.Time
	StartDeadline time.Time
	DrainDeadline time.Time
	LastActiveAt  time.Time
	LastPongAt    time.Time
}

// Handler 是状态机动作回调（§6.2 转移表「动作」列）。
// 回调在状态机 goroutine 内同步执行：实现必须短快，且不得向同一 Machine
// Send 事件（同 goroutine 会死锁）；需要异步动作时自行起 goroutine。
type Handler interface {
	// OnStart：spawn + 注入环境变量 + 计时 startDeadline（§6.2 evStart 动作）。
	OnStart()
	// OnHandshake：广播 plugin.state（§6.2 evHandshake 动作）。
	OnHandshake()
	// OnKillWithRetry：Kill + 记录诊断 + 按退避重试（§6.2 evTimeout 动作）。
	OnKillWithRetry(diag string)
	// OnCrash：记 crashed + 退避重试（§6.2 evExit/evPingTimeout 动作，§6.4）。
	OnCrash(detail string)
	// OnRecycle：进程停止 + 资源释放（§6.2 evRecycle 动作）。
	OnRecycle()
	// OnStopEnter：draining 进入（拒绝新调用、等在途、计时 drainDeadline）。
	OnStopEnter()
	// OnDrainingExit：draining 中进程退出（§6.7 关闭阶梯）。返回 true 表示
	// 在途为 0、可立即 EvDrainDone；false 保持 draining 等宽限期兜底。
	OnDrainingExit() bool
	// OnDrainDone：优雅关闭完成（§6.2 evDrainDone 动作）。
	OnDrainDone()
	// OnKillTree：宽限期耗尽强制回收（§6.2 evDrainTimeout 动作，§6.7 ②）。
	OnKillTree()
	// OnDepError：依赖安装失败，E_DEPENDENCY_ERROR 停因（§6.2 evDepError 动作）。
	OnDepError(reason string)
	// OnBusyExpired：查活（2s 强 ping）；无响应则 Kill（§6.5 规则 2）。
	// 返回 true 表示已 Kill（后续 EvExit 会到达）。
	OnBusyExpired() bool
}

// transition 是转移表行（§6.2 完整转移表）。
type transition struct {
	next   State
	action func(m *Machine, arg EventArg)
}

// table 是 §6.2 转移表单源：map[State]map[Event]transition。
var table = func() map[State]map[Event]transition {
	// 任意态通用事件（§6.2「任意」行 + 修饰字段更新通道）。
	common := func(s State) map[Event]transition {
		return map[Event]transition{
			EvBusyDeclared: {next: s, action: func(m *Machine, arg EventArg) {
				m.busyUntil = arg.BusyUntil
			}},
			EvActivity: {next: s, action: func(m *Machine, arg EventArg) {
				m.lastActiveAt = time.Now()
				if arg.Pong {
					m.lastPongAt = m.lastActiveAt
				}
			}},
			EvBusyExpired: {next: s, action: func(m *Machine, _ EventArg) {
				// §6.2：超 busyUntil → 查活 → 无响应 Kill。Kill 后进程退出
				// 自然产生 EvExit，故本事件不转移状态（表内次态记「(查活)」）。
				m.handler.OnBusyExpired()
			}},
			EvDepError: {next: StateStopped, action: func(m *Machine, arg EventArg) {
				m.handler.OnDepError(arg.Detail)
			}},
			EvPingTimeout: {next: StateStopped, action: func(m *Machine, arg EventArg) {
				m.handler.OnCrash("heartbeat timeout: " + arg.Detail)
			}},
		}
	}
	mk := map[State]map[Event]transition{}
	for _, s := range []State{StateRegistered, StateStarting, StateRunning, StateIdle, StateDraining, StateStopped} {
		mk[s] = common(s)
	}
	// §6.2 转移表逐行注册。
	mk[StateRegistered][EvStart] = transition{next: StateStarting, action: func(m *Machine, _ EventArg) {
		m.startDeadline = time.Now().Add(m.startTimeout)
		m.handler.OnStart()
	}}
	mk[StateStarting][EvHandshake] = transition{next: StateRunning, action: func(m *Machine, _ EventArg) {
		m.handler.OnHandshake()
	}}
	mk[StateStarting][EvTimeout] = transition{next: StateStopped, action: func(m *Machine, _ EventArg) {
		m.handler.OnKillWithRetry("E_HANDSHAKE_TIMEOUT")
	}}
	mk[StateRunning][EvRecycle] = transition{next: StateIdle, action: func(m *Machine, _ EventArg) {
		m.handler.OnRecycle()
	}}
	mk[StateIdle][EvStart] = mk[StateRegistered][EvStart]
	mk[StateRunning][EvExit] = transition{next: StateStopped, action: func(m *Machine, arg EventArg) {
		m.handler.OnCrash(arg.Detail)
	}}
	mk[StateStarting][EvExit] = mk[StateRunning][EvExit]
	mk[StateRunning][EvStop] = transition{next: StateDraining, action: func(m *Machine, _ EventArg) {
		m.drainDeadline = time.Now().Add(m.drainGrace)
		m.handler.OnStopEnter()
	}}
	mk[StateDraining][EvDrainDone] = transition{next: StateStopped, action: func(m *Machine, _ EventArg) {
		m.handler.OnDrainDone()
	}}
	// 文档外扩展：§6.7 关闭阶梯——draining 中进程退出（shutdown 请求后插件
	// 主动退出）。在途为 0 → EvDrainDone（→ stopped/graceful）；在途 >0 →
	// 保持 draining 等宽限期兜底（EvDrainTimeout → Kill）。draining+EvExit
	// 不在 §6.2 表内（表只列 evDrainDone 事件），此处为实现闭环补充的
	// 转移行（见 docs/PROBLEMS.md 文档外扩展清单）。
	mk[StateDraining][EvExit] = transition{next: StateDraining, action: func(m *Machine, _ EventArg) {
		if m.handler.OnDrainingExit() {
			go m.Send(EvDrainDone, EventArg{}) // 异步：Handler 回调内不得同步 Send
		}
	}}
	mk[StateDraining][EvDrainTimeout] = transition{next: StateStopped, action: func(m *Machine, _ EventArg) {
		m.handler.OnKillTree()
	}}
	// 文档外扩展（实现细节，非 §6.2 表内行）：
	// ① stopped + EvStart → starting：退避重试的「stopped→starting」通道
	//   （§6.2 evExit/evTimeout 次态记作「stopped→starting」，重试即从 stopped 再出发）。
	// ② stopped + EvExit → stopped（忽略）：主动 Kill 后进程 Wait 返回产生的
	//   重复 EvExit（状态已先转移），忽略避免非法转移计数误报。
	mk[StateStopped][EvStart] = mk[StateRegistered][EvStart]
	mk[StateStopped][EvExit] = transition{next: StateStopped}
	return mk
}()

// Machine 是单插件状态机（§6.2）。
type Machine struct {
	id           string
	handler      Handler
	ch           chan event // stEvCh，容量 128（§6.2）
	stop         chan struct{}
	done         chan struct{}
	state        atomic.Int32  // State 快照（读路径零锁）
	illegal      atomic.Int64  // 非法转移计数（CI 测试断言）
	startTimeout time.Duration // 握手超时（§5.3 默认 5s，manifest startTimeoutMs）
	drainGrace   time.Duration // 停止宽限期（§6.7 默认 2s）

	// 修饰字段（§6.2）：只被状态机 goroutine 写。
	busyUntil     time.Time
	startDeadline time.Time
	drainDeadline time.Time
	lastActiveAt  time.Time
	lastPongAt    time.Time

	// fieldsSnap 是修饰字段不可变快照的发布载体（原子读路径）。
	fieldsSnap atomic.Value // *Snapshot
}

type event struct {
	e   Event
	arg EventArg
}

// NewMachine 创建状态机并启动单一 goroutine（初始态 registered）。
func NewMachine(id string, h Handler) *Machine {
	m := &Machine{
		id:           id,
		handler:      h,
		ch:           make(chan event, 128),
		stop:         make(chan struct{}),
		done:         make(chan struct{}),
		startTimeout: 5 * time.Second, // §5.3：5 秒内发出首帧
		drainGrace:   2 * time.Second, // §6.7：graceful_shutdown_ms 默认 2000
	}
	m.state.Store(int32(StateRegistered))
	m.publish()
	go m.loop()
	return m
}

// SetTimeouts 配置握手超时与停止宽限期（manifest 可配，§5.3/§6.7）。
// 必须在任何事件之前调用。
func (m *Machine) SetTimeouts(start, drainGrace time.Duration) {
	if start > 0 {
		m.startTimeout = start
	}
	if drainGrace > 0 {
		m.drainGrace = drainGrace
	}
}

// StartTimeout 返回握手超时配置（§5.3 默认 5s；供启动等待方对齐预算，
// H 段验收修正 ensureRunning 语义错位，PROBLEMS 登记）。
func (m *Machine) StartTimeout() time.Duration { return m.startTimeout }

// publish 发布修饰字段不可变快照（loop 内调用）。
func (m *Machine) publish() {
	s := Snapshot{
		State:         m.State(),
		BusyUntil:     m.busyUntil,
		StartDeadline: m.startDeadline,
		DrainDeadline: m.drainDeadline,
		LastActiveAt:  m.lastActiveAt,
		LastPongAt:    m.lastPongAt,
	}
	m.fieldsSnap.Store(&s)
}

// loop 是单一状态机 goroutine（§6.2）。
func (m *Machine) loop() {
	defer close(m.done)
	for {
		select {
		case <-m.stop:
			return
		case ev := <-m.ch:
			m.apply(ev)
			m.publish()
		}
	}
}

// apply 执行一次事件：查表 → 非法转移计数拒绝 / 合法转移执行。
// 顺序：先迁移状态再执行动作——动作内读 State() 必须反映转移后状态
// （如 OnHandshake → emitState 广播 running；否则事件永远滞后一个状态）。
func (m *Machine) apply(ev event) {
	cur := State(m.state.Load())
	t, ok := table[cur][ev.e]
	if !ok {
		m.illegal.Add(1)
		return
	}
	if t.next != cur {
		m.state.Store(int32(t.next))
	}
	if t.action != nil {
		t.action(m, ev.arg)
	}
}

// Send 投递事件（阻塞式；stEvCh 容量 128，§6.2）。
// 不得从 Handler 回调内调用（同 goroutine 死锁）。Close 之后不再投递。
func (m *Machine) Send(e Event, arg EventArg) {
	select {
	case m.ch <- event{e: e, arg: arg}:
	case <-m.done:
	}
}

// State 返回当前状态（原子快照，读路径零锁）。
func (m *Machine) State() State {
	return State(m.state.Load())
}

// Snapshot 返回只读快照（原子读，不进入状态机 goroutine）。
func (m *Machine) Snapshot() Snapshot {
	v := m.fieldsSnap.Load()
	if v == nil {
		return Snapshot{State: m.State()}
	}
	s := *v.(*Snapshot)
	s.State = m.State()
	return s
}

// Close 停止状态机 goroutine（幂等）。之后不得再 Send。
func (m *Machine) Close() {
	select {
	case <-m.done:
		return
	default:
	}
	close(m.stop)
	<-m.done
}

// IllegalTransitions 返回非法转移累计数（测试/诊断用）。
func (m *Machine) IllegalTransitions() int64 {
	return m.illegal.Load()
}

// String 返回状态机描述（日志用）。
func (m *Machine) String() string {
	return fmt.Sprintf("fsm[%s]=%s", m.id, m.State())
}
