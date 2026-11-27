package lifecycle

// Manager 是插件生命周期调度器：RegisterAll/StartAll（§6.1 ⑧⑩）、巡检
// （§6.3 三 ticker）、plugin.call 路由（§5.6.2 <functions[].method>）、
// 关闭阶梯（§6.7）。

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"superware/kernel/internal/errs"
	"superware/kernel/internal/logx"
	"superware/kernel/internal/perms"
	"superware/kernel/internal/registry"
	"superware/kernel/internal/resources"
	"superware/kernel/internal/runtime"
	"superware/kernel/internal/validate"
	"superware/kernel/internal/watch"
	"superware/kernel/pkg/protocol"
)

// Manager 是插件生命周期管理器。
type Manager struct {
	root string
	reg  *registry.Registry
	gate *perms.Gate
	rt   *runtime.Manager
	res  *resources.Manager
	log  *logx.Logger

	// emit 事件广播出口（ipc 注册回调）。
	emit func(protocol.EventParams)

	mu         sync.Mutex
	plugins    map[string]*Plugin
	installing map[string]bool // deps 后台安装中（防重复拉起，§8.3）
}

// NewManager 创建管理器（§6.1 ⑥⑦ 之后由 app 装配）。
func NewManager(root string, reg *registry.Registry, gate *perms.Gate,
	rt *runtime.Manager, res *resources.Manager, log *logx.Logger,
	emit func(protocol.EventParams)) *Manager {
	return &Manager{
		root:       root,
		reg:        reg,
		gate:       gate,
		rt:         rt,
		res:        res,
		log:        log,
		emit:       emit,
		plugins:    map[string]*Plugin{},
		installing: map[string]bool{},
	}
}

// RegisterAll 扫描 plugins/，严格解析 manifest，登记（不探测依赖，§6.1 ⑧）。
func (m *Manager) RegisterAll() error {
	pluginsDir := filepath.Join(m.root, "plugins")
	entries, err := os.ReadDir(pluginsDir)
	if err != nil {
		if os.IsNotExist(err) {
			// 无插件目录：空启动合法，但仍初始化 registry 落盘
			// （§6.8：唯一写入方 = octd）。
			return m.reg.Mutate(func(*registry.Data) error { return nil })
		}
		return fmt.Errorf("lifecycle: 扫描 plugins/: %w", err)
	}
	var dirs []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		d := filepath.Join(pluginsDir, e.Name())
		if _, err := os.Stat(filepath.Join(d, "manifest.json")); err == nil {
			dirs = append(dirs, d)
		}
	}
	sort.Strings(dirs)
	res := validate.ValidateBatch(dirs, validate.ModeLoad)
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, d := range dirs {
		r := res[d]
		if r.HasError() {
			m.log.WarnFields(map[string]any{"pluginDir": d, "issues": r.Errors()},
				"插件目录 %s 校验失败，拒绝登记（§7.4 加载期 MUST）", d)
			continue
		}
		mf, err := LoadManifest(d)
		if err != nil {
			m.log.Warnf("插件目录 %s manifest 解析失败: %v", d, err)
			continue
		}
		p := NewPlugin(*mf, d, m)
		m.plugins[mf.ID] = p
		// §13.2 声明-授权分离：登记时向权限门登记声明位
		//（声明移除自动收回授权由 Gate.SetDeclared 内部处理）。
		m.gate.SetDeclared(mf.ID, mf.Permissions)
		m.log.Infof("插件 %s 已登记（type=%s load_mode=%s，声明权限 %d 项）",
			mf.ID, mf.Type, mf.LoadMode, len(mf.Permissions))
	}
	// registry 落盘登记信息（manifestHash 防篡改，§6.8）。
	return m.reg.Mutate(func(data *registry.Data) error {
		for id, p := range m.plugins {
			rec := data.Plugins[id]
			rec.Path = p.Dir
			rec.Version = p.Manifest.Version
			if p.Manifest.HasCodeDeps() {
				rec.DepsState = "missing" // §8.3 四态：未命中 → 首启后台安装
			} else {
				rec.DepsState = "ready"
			}
			rec.State = "registered"
			rec.InstalledAt = time.Now()
			data.Plugins[id] = rec
		}
		return nil
	})
}

// StartAll 按 load_mode 并行启动（§6.1 ⑩：always/prewarm 启动；lazy 首次调用拉起）。
func (m *Manager) StartAll() {
	m.mu.Lock()
	plugins := make([]*Plugin, 0, len(m.plugins))
	for _, p := range m.plugins {
		plugins = append(plugins, p)
	}
	m.mu.Unlock()
	for _, p := range plugins {
		switch p.Manifest.LoadMode {
		case "always", "prewarm", "":
			m.startPlugin(p)
		case "lazy":
			m.log.Infof("插件 %s lazy：首次调用拉起", p.ID)
		case "disabled":
			m.log.Infof("插件 %s disabled：登记但不启动（§7.3）", p.ID)
		}
	}
}

// Watch 启动巡检循环（§6.3：heartTicker 1s + recycleTicker 10s）。
// 阻塞至 ctx 取消。
func (m *Manager) Watch(ctx context.Context) {
	heart := time.NewTicker(watch.HeartTick)
	defer heart.Stop()
	recycle := time.NewTicker(watch.RecycleTick)
	defer recycle.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-heart.C:
			m.heartbeatRound(now)
		case now := <-recycle.C:
			m.recycleRound(now)
		}
	}
}

// heartbeatRound 心跳巡检（§6.3：存活→Ping→握手超时判定；心跳 interval 5s/timeout 15s；
// busy 僵死判定 §6.5-2；draining 宽限期判定 §6.7）。
func (m *Manager) heartbeatRound(now time.Time) {
	m.mu.Lock()
	plugins := make([]*Plugin, 0, len(m.plugins))
	for _, p := range m.plugins {
		plugins = append(plugins, p)
	}
	m.mu.Unlock()
	for _, p := range plugins {
		snap := p.Snapshot()
		switch snap.State {
		case StateStarting:
			if now.After(snap.StartDeadline) {
				p.fsm.Send(EvTimeout, EventArg{})
			}
		case StateRunning:
			interval, timeout, err := watch.Heartbeat(
				p.Manifest.Heartbeat.IntervalMs, p.Manifest.Heartbeat.TimeoutMs)
			if err == nil {
				liv := watch.Liveness{
					LastLineAt:     snap.LastActiveAt, // §6.3：任何成功协议行都算活性证据
					LastPongAt:     snap.LastPongAt,
					LastPingSentAt: p.lastPingSent,
				}
				if watch.TimedOut(liv, now, timeout) {
					p.fsm.Send(EvPingTimeout, EventArg{Detail: fmt.Sprintf("%v 无协议行", timeout)})
					continue
				}
				if watch.DuePing(liv, now, interval) {
					p.lastPingSent = now
					p.sendPing()
				}
			}
			// busy 僵死判定（§6.5 规则 2）。
			if watch.BusyExpired(snap.BusyUntil, now) {
				p.fsm.Send(EvBusyExpired, EventArg{})
			}
			// busy 合规巡检（§6.5 规则 3：未声明 busy 的超长在途调用）。
			p.busyScan(now)
		case StateDraining:
			if now.After(snap.DrainDeadline) {
				p.fsm.Send(EvDrainTimeout, EventArg{})
			}
		}
	}
}

// sendPing 异步探活 ping（内核→插件，§5.6.2 ping 方向）。
func (p *Plugin) sendPing() {
	s := p.currentSession()
	if s == nil || !s.Handshaken() {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), watch.StrongPingTimeout)
		res, err := s.Call(ctx, "ping", nil)
		cancel()
		if err == nil && res.Err == nil {
			p.fsm.Send(EvActivity, EventArg{Pong: true})
		}
	}()
}

// recycleRound 空闲回收判定（§6.3：idle_recycle + stopPolicy + lastActiveAt；
// busy 期间豁免，§6.5 规则 1）。
func (m *Manager) recycleRound(now time.Time) {
	m.mu.Lock()
	plugins := make([]*Plugin, 0, len(m.plugins))
	for _, p := range m.plugins {
		plugins = append(plugins, p)
	}
	m.mu.Unlock()
	for _, p := range plugins {
		if p.State() != StateRunning {
			continue
		}
		snap := p.Snapshot()
		if !snap.BusyUntil.IsZero() {
			continue // §6.5 规则 1：busy 期间豁免空闲回收
		}
		if p.Manifest.Startup.KeepAlive {
			continue // startup.keep_alive 永驻
		}
		if p.Manifest.Recycle.BackgroundTasks {
			continue // §7.3：background_tasks:true 跳过空闲回收
		}
		maxIdle := p.Manifest.Recycle.MaxIdleMs
		if maxIdle <= 0 {
			// 未配置 max_idle_ms 时按 stopPolicy.idleMinutes（§7.2 defaults）。
			maxIdle = int64(p.Manifest.Defaults.StopPolicy.IdleMinutes) * 60 * 1000
		}
		liv := watch.Liveness{LastActiveAt: snap.LastActiveAt}
		if watch.DueRecycle(liv, now, time.Duration(maxIdle)*time.Millisecond, p.Manifest.IdleRecycle()) {
			p.fsm.Send(EvRecycle, EventArg{})
		}
	}
}

// List 返回插件列表（plugin.list，§5.6：id,name,kind,type,state,loadMode）。
func (m *Manager) List() []protocol.PluginSummary {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]protocol.PluginSummary, 0, len(m.plugins))
	for _, p := range m.plugins {
		out = append(out, protocol.PluginSummary{
			ID:       protocol.PluginID(p.ID),
			Name:     p.Manifest.Name,
			Kind:     p.Manifest.Kind,
			Type:     p.Manifest.Type,
			State:    protocol.PluginState(p.State().String()),
			LoadMode: protocol.LoadMode(p.Manifest.LoadMode),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Start 拉起插件（plugin.start，§5.6）。
func (m *Manager) Start(id string) *errs.Error {
	p := m.get(id)
	if p == nil {
		return errs.PluginMissing(id)
	}
	switch p.State() {
	case StateRegistered, StateStopped, StateIdle:
		m.startPlugin(p)
		return nil
	case StateStarting, StateRunning, StateDraining:
		return errs.PluginState(id, p.State().String())
	}
	return nil
}

// ---- 依赖编排（§8.3：spawn 前 Plan → 就绪检查 → 未就绪后台安装 → 装完自动转启动）----

// rtView 构造 Provider 视图。
func (p *Plugin) rtView() runtime.ManifestView {
	return runtime.ManifestView{
		Type:      p.Manifest.Type,
		Entry:     p.Manifest.Entry,
		Dir:       p.Dir,
		CodeDeps:  p.Manifest.CodeDeps,
		Root:      p.rt.RuntimeRoot(),
		DepsIndex: p.rt.DepsIndex(),
	}
}

// startPlugin 统一启动入口（StartAll/plugin.start）：codeDeps 插件先 Plan +
// 就绪检查；未就绪置 preparing 并后台安装（不阻塞其他插件，§8.3 MUST）。
func (m *Manager) startPlugin(p *Plugin) {
	if !p.Manifest.HasCodeDeps() {
		p.fsm.Send(EvStart, EventArg{})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	plan, err := m.rt.Plan(ctx, p.rtView())
	cancel()
	if err != nil {
		m.setDepsState(p.ID, "error") // §8.3 四态：解析失败即 error
		p.fsm.Send(EvDepError, EventArg{Detail: err.Error()})
		return
	}
	m.recordDepsPlan(p.ID, plan)
	ctx, cancel = context.WithTimeout(context.Background(), 60*time.Second)
	ready, err := m.rt.IsReady(ctx, p.rtView(), plan)
	cancel()
	if err != nil {
		m.setDepsState(p.ID, "error")
		p.fsm.Send(EvDepError, EventArg{Detail: err.Error()})
		return
	}
	if ready {
		m.setDepsState(p.ID, "ready")
		p.fsm.Send(EvStart, EventArg{})
		return
	}
	m.launchDepsInstall(p, plan)
}

// KernelStats 是 kernel.stats 响应体（§5.6 表）。
type KernelStats struct {
	Plugins    int   `json:"plugins"`
	Running    int   `json:"running"`
	Crashes24h int   `json:"crashes24h"`
	MemBytes   int64 `json:"memBytes"`
}

// Stats 汇总 kernel.stats（§5.6，M1 G 段）。
// 口径（文档外扩展，自设计）：plugins = 登记插件数；running = fsm
// StateRunning 数（starting/idle 不计——idle 进程已停止）；crashes24h =
// registry 审计 24h 窗口内终止类条目（crashed 或 E_* 前缀）计数；
// memBytes = running 插件 Job 峰值内存聚合（Unix 备用路径恒 0）。
func (m *Manager) Stats() KernelStats {
	now := time.Now()
	st := KernelStats{}
	m.mu.Lock()
	st.Plugins = len(m.plugins)
	for _, p := range m.plugins {
		if p.fsm.Snapshot().State != StateRunning {
			continue
		}
		st.Running++
		st.MemBytes += p.MemBytes()
	}
	m.mu.Unlock()
	_ = m.reg.Mutate(func(d *registry.Data) error {
		for _, rec := range d.Plugins {
			for _, a := range rec.Audit {
				if !within24h(now, a.Ts) {
					continue
				}
				if a.Evt == "crashed" || strings.HasPrefix(a.Evt, "E_") {
					st.Crashes24h++
				}
			}
		}
		return nil
	})
	return st
}

// within24h 判断 ts 落在 now 前 24h 窗口内（§5.6 crashes24h 窗口语义）。
func within24h(now, ts time.Time) bool {
	d := now.Sub(ts)
	return d >= 0 && d < 24*time.Hour
}

// recordDepsPlan 把 jsonHash/lockHash/cacheDir 写入 registry（§8.2）。
func (m *Manager) recordDepsPlan(id string, plan runtime.Plan) {
	_ = m.reg.Mutate(func(data *registry.Data) error {
		rec := data.Plugins[id]
		rec.JSONHash = plan.JSONHash
		rec.LockHash = plan.LockHash
		rec.CacheDir = plan.CacheDir
		data.Plugins[id] = rec
		return nil
	})
}

// setDepsState 更新 registry depsState（§8.3 四态 ready/missing/preparing/error）。
func (m *Manager) setDepsState(id, state string) {
	_ = m.reg.Mutate(func(data *registry.Data) error {
		rec := data.Plugins[id]
		rec.DepsState = state
		data.Plugins[id] = rec
		return nil
	})
}

// launchDepsInstall 后台安装（§8.3 MUST 不阻塞其他插件）：置 preparing →
// goroutine Install（progress 广播 plugin.deps.progress）→ 成功 ready + 自动
// 转启动；失败 error + EvDepError（§8.3 重试后 disabled）。
func (m *Manager) launchDepsInstall(p *Plugin, plan runtime.Plan) {
	m.mu.Lock()
	if m.installing[p.ID] {
		m.mu.Unlock()
		m.log.Infof("插件 %s 依赖安装已在进行，跳过重复拉起", p.ID)
		return
	}
	m.installing[p.ID] = true
	m.mu.Unlock()
	m.setDepsState(p.ID, "preparing")
	m.log.Infof("插件 %s 依赖未就绪（%s），后台安装（§8.3 不阻塞其他插件）", p.ID, plan.CacheDir)

	go func() {
		defer func() {
			m.mu.Lock()
			delete(m.installing, p.ID)
			m.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		err := m.rt.Install(ctx, p.rtView(), plan, func(phase string, pct int) {
			data, merr := json.Marshal(map[string]any{
				"pluginId": p.ID, "phase": phase, "percent": pct,
			})
			if merr == nil && m.emit != nil {
				m.emit(protocol.EventParams{
					Source: p.ID, Type: "plugin.deps.progress", Data: data,
				})
			}
		})
		if err != nil {
			m.setDepsState(p.ID, "error")
			m.log.WarnFields(map[string]any{"pluginId": p.ID, "diag": "E_DEPENDENCY_ERROR"},
				"插件 %s 依赖安装失败：%v", p.ID, err)
			p.fsm.Send(EvDepError, EventArg{Detail: err.Error()})
			return
		}
		m.setDepsState(p.ID, "ready")
		m.log.Infof("插件 %s 依赖就绪，自动转启动（§8.3）", p.ID)
		switch p.State() {
		case StateRegistered, StateStopped, StateIdle:
			p.fsm.Send(EvStart, EventArg{})
		}
	}()
}

// Stop 优雅停止（plugin.stop，§5.6；§6.7 关闭阶梯）。
func (m *Manager) Stop(id string) *errs.Error {
	p := m.get(id)
	if p == nil {
		return errs.PluginMissing(id)
	}
	switch p.State() {
	case StateRunning:
		p.fsm.Send(EvStop, EventArg{})
		return nil
	default:
		return errs.PluginState(id, p.State().String())
	}
}

// CallPlugin 路由业务调用（§5.6.2 <functions[].method> 经 plugin.call）。
func (m *Manager) CallPlugin(pluginID, method string, params json.RawMessage,
	timeoutMs int64) (json.RawMessage, *errs.Error) {
	p := m.get(pluginID)
	if p == nil {
		return nil, errs.PluginMissing(pluginID)
	}
	switch p.State() {
	case StateRunning:
		// 可调用。
	default:
		// P1（E 段验收后）：lazy 插件按需拉起（§7.3「首次调用/触发才拉起」+
		// §5.8 E_PLUGIN_DOWN 处置「按需拉起」）；disabled 不拉起；
		// always/prewarm 非 running 维持现状（直接 E_PLUGIN_DOWN）。
		if p.Manifest.LoadMode != "lazy" {
			return nil, errs.PluginDown(pluginID)
		}
		if err := m.ensureRunning(p); err != nil {
			return nil, err
		}
	}
	if timeoutMs <= 0 {
		timeoutMs = p.Manifest.RequestTimeoutMs()
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeoutMs)*time.Millisecond)
	defer cancel()
	res, err := p.Call(ctx, method, params)
	if err != nil {
		if ctx.Err() != nil {
			return nil, errs.Timeout(fmt.Sprintf("plugin.call %s/%s 超时", pluginID, method))
		}
		return nil, errs.Crashed(pluginID)
	}
	if res.Err != nil {
		return nil, errs.New(res.Err.Code, diagOrEmpty(res.Err), res.Err.Message)
	}
	return res.Result, nil
}

// ensureRunning：lazy 插件按需拉起并等待 running（§7.3 首次调用/触发才拉起）。
// 复用 startPlugin（spawn + §6.4 退避自动重拉，codeDeps 走 Plan/就绪检查）；
// 等待超时或拉不起来返回 E_PLUGIN_DOWN（§5.8 处置「按需拉起」未果）。
// 并发多路调用重复拉起无害：EvStart 在非等待态被状态机拒绝（illegal 计数），
// 各调用方各自等待 running。超时时长取 manifest request_timeout_ms（文档外
// 扩展，PROBLEMS.md 登记）。
func (m *Manager) ensureRunning(p *Plugin) *errs.Error {
	m.startPlugin(p)
	deadline := time.Now().Add(time.Duration(p.Manifest.RequestTimeoutMs()) * time.Millisecond)
	for time.Now().Before(deadline) {
		if p.State() == StateRunning {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return errs.PluginDown(p.ID)
}

// diagOrEmpty 提取诊断码（无则空串；用于透传插件错误，§5.8）。
func diagOrEmpty(e *protocol.RPCError) string {
	if e.Data != nil {
		return e.Data.Diag
	}
	return ""
}

// ShutdownAll 关闭全部插件（§6.7 阶梯：shutdown → grace → kill）。
func (m *Manager) ShutdownAll() {
	m.mu.Lock()
	plugins := make([]*Plugin, 0, len(m.plugins))
	for _, p := range m.plugins {
		plugins = append(plugins, p)
	}
	m.mu.Unlock()
	for _, p := range plugins {
		switch p.State() {
		case StateStarting, StateRunning:
			p.fsm.Send(EvStop, EventArg{})
		case StateIdle:
			p.fsm.Send(EvDrainDone, EventArg{})
		}
	}
	// 等宽限期（§6.7 ②③）：grace+1s 后强杀残留。
	grace := 2 * time.Second
	go func() {
		time.Sleep(grace + time.Second)
		for _, p := range plugins {
			if p.State() != StateStopped {
				p.kill()
			}
		}
	}()
}

// get 取插件。
func (m *Manager) get(id string) *Plugin {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.plugins[id]
}

// Count 返回已登记插件数（诊断/测试用）。
func (m *Manager) Count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.plugins)
}

// ---- 小工具（供 plugin.go 使用）----

func errMethodNotFound(method string) *errs.Error { return errs.MethodNotFound(method) }
func errPluginDown(id string) *errs.Error         { return errs.PluginDown(id) }
func errPluginState(id, state string) *errs.Error { return errs.PluginState(id, state) }
