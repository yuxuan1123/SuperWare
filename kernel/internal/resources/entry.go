// Package resources 实现 §9.1–9.3 ResourceMap 统一抽象：
// 工具（进程）与模型（权重+加载态）本质同类——插件共享、宿主安装、
// 全局单例、需引用计数。以 Kind 区分生命周期动作。
//
// 硬约束（§9.1/§9.3）：
//   - 状态枚举按 Kind 分开定义，不做统一枚举；Entry.State 读取前先断言 Kind。
//   - 启动前查表，在跑则复用仅 +1。
//   - Entry.LastActive() 与 StopPolicy.Mode 首版必须真实现（不做桩）。
//   - 策略真值表（refCount 与 policy 是 AND 关系）：
//     refCount>0 任意策略 → 不关闭/不卸载；
//     =0 resident → 不关闭/不卸载；
//     =0 idleTimeout → 空闲到点关闭/卸载；
//     =0 onDemand → 立即关闭/卸载（model 卸载不删盘）。
//
// M1 边界（PLAN-M1.md §2）：model 权重加载/backend 启动属 M3，权重路径经
// ensureModel 注入默认返回 E_MODEL_NOT_READY；tool 进程 runner 由 C 段
// gate.spawn 注入（§13.2 内核代生纳入 Job 树）。
package resources

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// Kind 资源类别（§9.1 表：kind:tool / kind:model）。
type Kind int

const (
	KindTool Kind = iota + 1
	KindModel
)

func (k Kind) String() string {
	switch k {
	case KindTool:
		return "tool"
	case KindModel:
		return "model"
	}
	return fmt.Sprintf("kind(%d)", k)
}

// ToolState 工具（进程）状态（§9.1：registered → running → registered）。
type ToolState int

const (
	ToolRegistered ToolState = iota
	ToolRunning
)

func (s ToolState) String() string {
	switch s {
	case ToolRegistered:
		return "registered"
	case ToolRunning:
		return "running"
	}
	return fmt.Sprintf("tool(%d)", s)
}

// ModelState 模型状态（§9.1：unregistered → loading → ready/failed）。
// 与 ToolState 分开定义（§9.1 MUST「不做统一枚举」）。
type ModelState int

const (
	ModelUnregistered ModelState = iota
	ModelLoading
	ModelReady
	ModelFailed
)

func (s ModelState) String() string {
	switch s {
	case ModelUnregistered:
		return "unregistered"
	case ModelLoading:
		return "loading"
	case ModelReady:
		return "ready"
	case ModelFailed:
		return "failed"
	}
	return fmt.Sprintf("model(%d)", s)
}

// 策略枚举（§9.3）。
const (
	PolicyResident    = "resident"
	PolicyIdleTimeout = "idleTimeout"
	PolicyOnDemand    = "onDemand"
)

// StopPolicy 停止策略（§9.3；Mode 默认 resident）。
type StopPolicy struct {
	Mode        string        // resident | idleTimeout | onDemand
	IdleTimeout time.Duration // idleTimeout 模式的空闲阈值
}

// Process 是 tool 进程抽象（测试注入 mock；生产实现随 C 段 gate.spawn）。
type Process interface {
	Start() error
	Stop() error
}

// ToolRunner 派生 tool 进程（生产：exec + Job 严格序，C 段注入）。
type ToolRunner func(ctx context.Context, id string, policy StopPolicy) (Process, error)

// ModelEnsurer 模型就绪（生产：权重加载，M3；默认返回 E_MODEL_NOT_READY）。
type ModelEnsurer func(ctx context.Context, id string) error

// Entry 资源条目（§9.1）。状态读取经 State()（断言 Kind，§9.1 MUST）。
type Entry struct {
	ID   string
	Kind Kind

	mu         sync.Mutex
	refCount   int
	tool       ToolState
	model      ModelState
	lastActive time.Time
	loadErr    error

	backend string // model 的 backend tool id（§9.2 级联）
	policy  StopPolicy
	proc    Process // tool 运行态
}

// touch 刷新 LastActive（Acquire/Release 均视为活跃点；文档外扩展：
// §9.3 未规定 LastActive 的精确刷新时机，取「最近一次获取或释放」）。
func (e *Entry) touch() {
	e.lastActive = time.Now()
}

// LastActive 返回最近活跃时间（§9.3 首版必须真实现）。
func (e *Entry) LastActive() time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.lastActive
}

// RefCount 当前引用计数（只读）。
func (e *Entry) RefCount() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.refCount
}

// StopPolicy 当前策略（只读）。
func (e *Entry) StopPolicy() StopPolicy {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.policy
}

// State 返回状态（§9.1 MUST：读取前断言 Kind）。
func (e *Entry) State() any {
	e.mu.Lock()
	defer e.mu.Unlock()
	switch e.Kind {
	case KindTool:
		return e.tool
	case KindModel:
		return e.model
	}
	panic(fmt.Sprintf("resources: 未知 Kind %d（断言失败）", e.Kind))
}

// stateTool / stateModel 内部断言式读取。
func (e *Entry) stateTool() ToolState { return e.State().(ToolState) }
func (e *Entry) stateModel() ModelState {
	return e.State().(ModelState)
}
