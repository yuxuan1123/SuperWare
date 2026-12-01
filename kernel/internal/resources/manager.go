package resources

// Manager 是 ResourceMap 本体（§9.1：统一管理、引用计数、全局单例）。

import (
	"context"
	"fmt"
	"sync"
	"time"

	"superware/kernel/internal/errs"
	"superware/kernel/internal/logx"
)

// sweepInterval 空闲巡检节拍（idleTimeout 策略的最小粒度）。
const sweepInterval = time.Second

// Manager 持有全部资源条目。
type Manager struct {
	log *logx.Logger
	run ToolRunner
	ens ModelEnsurer

	mu      sync.Mutex
	entries map[string]*Entry

	stopOnce sync.Once
	stopCh   chan struct{}
	done     chan struct{} // sweep goroutine 退出信号
}

// NewManager 创建管理器。toolRunner 为 nil 时 Acquire(tool) 返回
// E_TOOL_UNAVAILABLE（C 段 gate.spawn 注入真实 runner）；modelEnsurer
// 为 nil 时 Acquire(model) 返回 E_MODEL_NOT_READY（M3 接权重加载；
// M4 B 段接口型：mock / process 双实现）。
func NewManager(log *logx.Logger, toolRunner ToolRunner, modelEnsurer ModelEnsurer) *Manager {
	m := &Manager{
		log:     log,
		run:     toolRunner,
		ens:     modelEnsurer,
		entries: map[string]*Entry{},
		stopCh:  make(chan struct{}),
		done:    make(chan struct{}),
	}
	go m.sweepLoop()
	return m
}

// Register 登记资源（kind + 策略）。已存在则更新策略（幂等）。
func (m *Manager) Register(id string, kind Kind, policy StopPolicy, backend string) (*Entry, error) {
	if id == "" {
		return nil, fmt.Errorf("resources: 空 id 登记被拒")
	}
	if kind != KindTool && kind != KindModel {
		return nil, fmt.Errorf("resources: 未知 kind %d", kind)
	}
	switch policy.Mode {
	case "", PolicyResident, PolicyIdleTimeout, PolicyOnDemand:
	default:
		return nil, fmt.Errorf("resources: 未知 stopPolicy %q（§9.3）", policy.Mode)
	}
	if policy.Mode == "" {
		policy.Mode = PolicyResident // 默认（§9.3 未给默认；文档外扩展取最保守 resident）
	}
	if kind == KindTool && backend != "" {
		return nil, fmt.Errorf("resources: tool 不得声明 backend（backend 仅 model，§9.2）")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if e, ok := m.entries[id]; ok {
		e.mu.Lock()
		e.policy = policy
		if e.Kind == KindModel {
			e.backend = backend
		}
		e.mu.Unlock()
		return e, nil
	}
	e := &Entry{ID: id, Kind: kind, policy: policy, backend: backend}
	e.touch()
	m.entries[id] = e
	m.log.Infof("资源 %s 已登记（kind=%s policy=%s）", id, kind, policy.Mode)
	return e, nil
}

// SetEnsurer 后置注入/替换模型 ensurer（M4 B 段：app 先装配 Manager，
// lifecycle 构造进程型 ensurer（依赖 models 视图）后经此注入）。
// 须在 Run（任何 Acquire 之前）调用，单线程装配时序，不加锁。
func (m *Manager) SetEnsurer(ens ModelEnsurer) {
	m.ens = ens
}

// Acquire 引用计数 +1，按 Kind 触发生命周期（§9.2 伪代码）：
//
//	model && Backend!="" → Acquire(Backend) + ensureModel；
//	tool → 在跑则复用仅 +1，否则 spawnOrReuse。
func (m *Manager) Acquire(ctx context.Context, id string) (*Entry, error) {
	e, err := m.mustGet(id)
	if err != nil {
		return nil, err
	}
	e.mu.Lock()
	if e.Kind == KindModel && e.backend != "" {
		// 先级联 backend（§9.2：先确保 backend tool），失败不计数。
		e.mu.Unlock()
		if _, err := m.Acquire(ctx, e.backend); err != nil {
			return nil, fmt.Errorf("resources: 模型 %s backend %s: %w", id, e.backend, err)
		}
		// ensureModel（M3 接权重；M1 默认 E_MODEL_NOT_READY）。
		if m.ens == nil {
			m.Release(e.backend) // 回滚级联
			return nil, errs.ModelNotReady(id)
		}
		if err := m.ens.Ensure(ctx, id); err != nil {
			m.Release(e.backend)
			return nil, err
		}
		e.mu.Lock()
		if e.model != ModelReady {
			e.model = ModelLoading
			e.mu.Unlock()
			// 加载中状态过渡（真实权重加载在 ens 内完成；此处就绪）。
			e.mu.Lock()
			e.model = ModelReady
			e.loadErr = nil
		}
		e.refCount++
		e.touch()
		e.mu.Unlock()
		return e, nil
	}
	if e.Kind == KindModel {
		// 无 backend 的模型：直接 ensureModel。
		if m.ens == nil {
			e.mu.Unlock()
			return nil, errs.ModelNotReady(id)
		}
		if err := m.ens.Ensure(ctx, id); err != nil {
			e.mu.Unlock()
			return nil, err
		}
		if e.model != ModelReady {
			e.model = ModelReady
			e.loadErr = nil
		}
		e.refCount++
		e.touch()
		e.mu.Unlock()
		return e, nil
	}
	// kind == tool：启动前查表，在跑则复用仅 +1（§9.2 MUST）。
	if e.tool != ToolRunning {
		if m.run == nil {
			e.mu.Unlock()
			return nil, errs.ToolUnavailable(id)
		}
		e.mu.Unlock()
		proc, err := m.run(ctx, id, e.StopPolicy())
		if err != nil {
			return nil, fmt.Errorf("resources: tool %s 派生失败: %w", id, err)
		}
		e.mu.Lock()
		if e.tool == ToolRunning {
			// 竞态：他方已启动，放弃本次派生。
			e.mu.Unlock()
			_ = proc.Stop()
			e.mu.Lock()
		} else {
			e.proc = proc
			e.tool = ToolRunning
		}
	}
	e.refCount++
	e.touch()
	e.mu.Unlock()
	return e, nil
}

// Release 引用计数 -1（§9.2 伪代码）：model 归零 → 卸载（不删盘）+
// Release(Backend)；tool 归零 → applyStopPolicy（§9.3）。
func (m *Manager) Release(id string) {
	e, err := m.mustGet(id)
	if err != nil {
		m.log.Warnf("resources: Release 未知资源 %s", id)
		return
	}
	e.mu.Lock()
	if e.refCount <= 0 {
		e.mu.Unlock()
		m.log.Warnf("resources: 资源 %s 引用计数已为 0，Release 忽略", id)
		return
	}
	e.refCount--
	e.touch()
	zero := e.refCount == 0
	kind := e.Kind
	e.mu.Unlock()

	if !zero {
		return // §9.3：refCount>0 任意策略不关闭/不卸载
	}
	switch kind {
	case KindModel:
		// §9.2 伪代码「model 归零 → unload + Release(Backend)」与 §9.3 真值表
		// 是 AND 关系：归零后按策略决定卸载时机；卸载才释放 backend
		//（resident 不卸载 → backend 保持，§9.2「backend 须等全部归零才可停」）。
		m.applyModelPolicy(e)
	case KindTool:
		m.applyStopPolicy(e)
	}
}

// applyModelPolicy §9.3 真值表 model 列（refCount 已为 0）：
// resident → 不卸载（backend 保持）；onDemand → 立即卸载 + 释放 backend；
// idleTimeout → 交 sweep 到点卸载。
func (m *Manager) applyModelPolicy(e *Entry) {
	switch e.StopPolicy().Mode {
	case PolicyResident:
		return
	case PolicyOnDemand:
		m.unloadModelAndReleaseBackend(e)
	case PolicyIdleTimeout:
		// sweep 按 LastActive + IdleTimeout 判定。
	}
}

// unloadModelAndReleaseBackend：卸载模型并释放 backend 引用
// （§9.2：任一模型卸载只减自身；backend 等全部归零才停）。
// 返回被释放的 backend id（空串表示无 backend 或未发生卸载）。
func (m *Manager) unloadModelAndReleaseBackend(e *Entry) string {
	if !m.unloadModel(e) {
		return "" // 未处于 ready，不重复释放
	}
	e.mu.Lock()
	backend := e.backend
	e.mu.Unlock()
	if backend != "" {
		m.Release(backend)
	}
	return backend
}

// applyStopPolicy §9.3 真值表（refCount 已为 0）：
// resident → 不关闭；onDemand → 立即关闭；idleTimeout → 交 sweep 到点关闭。
func (m *Manager) applyStopPolicy(e *Entry) {
	switch e.StopPolicy().Mode {
	case PolicyResident:
		return
	case PolicyOnDemand:
		m.stopTool(e)
	case PolicyIdleTimeout:
		// sweep 按 LastActive + IdleTimeout 判定。
	}
}

// unloadModel 模型卸载：ready→unregistered，权重保留（§9.3 不删盘）。
// M4 B 段：卸载同步通知 ensurer（release 帧，§9.2 unload 动作——文档外
// 扩展，PROBLEMS 登记）。返回是否发生卸载（未 ready 时 false）。
func (m *Manager) unloadModel(e *Entry) bool {
	e.mu.Lock()
	if e.model != ModelReady {
		e.mu.Unlock()
		return false
	}
	e.model = ModelUnregistered
	e.mu.Unlock()
	m.log.Infof("模型 %s 已卸载（权重保留，§9.3）", e.ID)
	if m.ens != nil {
		m.ens.Unload(e.ID) // 锁外调用：进程型 ensurer 有独立 IO/超时预算
	}
	return true
}

// stopTool 停止 tool 进程：running→registered（§9.1 状态环）。
func (m *Manager) stopTool(e *Entry) {
	e.mu.Lock()
	if e.tool != ToolRunning {
		e.mu.Unlock()
		return
	}
	proc := e.proc
	e.tool = ToolRegistered
	e.proc = nil
	e.mu.Unlock()
	if proc != nil {
		if err := proc.Stop(); err != nil {
			m.log.Warnf("工具 %s 停止: %v", e.ID, err)
		}
	}
	m.log.Infof("工具 %s 已停止（stopPolicy）", e.ID)
}

// mustGet 取条目。
func (m *Manager) mustGet(id string) (*Entry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.entries[id]
	if !ok {
		return nil, fmt.Errorf("resources: 未知资源 %s", id)
	}
	return e, nil
}

// sweepLoop 空闲巡检：idleTimeout 到点关闭/卸载（§9.3）。
func (m *Manager) sweepLoop() {
	defer close(m.done)
	t := time.NewTicker(sweepInterval)
	defer t.Stop()
	for {
		select {
		case <-m.stopCh:
			return
		case now := <-t.C:
			m.sweep(now)
		}
	}
}

// sweep 单轮巡检（抽出便于测试直接驱动）。
func (m *Manager) sweep(now time.Time) {
	m.mu.Lock()
	entries := make([]*Entry, 0, len(m.entries))
	for _, e := range m.entries {
		entries = append(entries, e)
	}
	m.mu.Unlock()
	for _, e := range entries {
		m.sweepOneEntry(e, now)
	}
}

// sweepOne 对指定 id 做一次到点判定（级联 backend 用）。
func (m *Manager) sweepOne(id string, now time.Time) {
	e, err := m.mustGet(id)
	if err != nil {
		return
	}
	m.sweepOneEntry(e, now)
}

// sweepOneEntry 判定单条目是否到点关闭/卸载（§9.3）。
func (m *Manager) sweepOneEntry(e *Entry, now time.Time) {
	e.mu.Lock()
	idlePolicy := e.policy.Mode == PolicyIdleTimeout
	idle := now.Sub(e.lastActive) >= e.policy.IdleTimeout
	kind := e.Kind
	refZero := e.refCount == 0
	e.mu.Unlock()
	if !idlePolicy || !idle || !refZero {
		return
	}
	switch kind {
	case KindTool:
		m.stopTool(e)
	case KindModel:
		// 卸载模型释放 backend 后，backend 可能已到点——同轮判定
		//（backend 在快照中的判定可能早于本条目）。
		if backend := m.unloadModelAndReleaseBackend(e); backend != "" {
			m.sweepOne(backend, now)
		}
	}
}

// Close 停止全部 tool 进程并停巡检（幂等；内核退出兜底）。
// M4 B 段：同时通知 ensurer 回收 backend 进程（shutdown 帧，§6.7）。
func (m *Manager) Close() {
	m.stopOnce.Do(func() {
		close(m.stopCh)
		<-m.done
	})
	if m.ens != nil {
		m.ens.Close()
	}
	m.mu.Lock()
	entries := make([]*Entry, 0, len(m.entries))
	for _, e := range m.entries {
		entries = append(entries, e)
	}
	m.mu.Unlock()
	for _, e := range entries {
		if e.Kind == KindTool {
			m.stopTool(e)
		} else {
			m.unloadModel(e)
		}
	}
}

// Entries 快照（测试/巡检用）。
func (m *Manager) Entries() []*Entry {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*Entry, 0, len(m.entries))
	for _, e := range m.entries {
		out = append(out, e)
	}
	return out
}
