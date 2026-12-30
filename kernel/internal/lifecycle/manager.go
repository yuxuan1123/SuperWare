package lifecycle

// Manager 是插件生命周期调度器：RegisterAll/StartAll（§6.1 ⑧⑩）、巡检
// （§6.3 三 ticker）、plugin.call 路由（§5.6.2 <functions[].method>）、
// 关闭阶梯（§6.7）。

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"superware/kernel/internal/config"
	"superware/kernel/internal/conversions"
	"superware/kernel/internal/datach"
	"superware/kernel/internal/errs"
	"superware/kernel/internal/logx"
	"superware/kernel/internal/models"
	"superware/kernel/internal/perms"
	"superware/kernel/internal/registry"
	"superware/kernel/internal/resources"
	"superware/kernel/internal/runtime"
	"superware/kernel/internal/secrets"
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

	// graph 转化域图（§10.1：登记时聚合，热插拔即时反映）与结果缓存（§10.3）。
	graph *conversions.Graph
	cache *conversions.Cache

	// funcs functions 注册表（§5.6.2 name → 插件/方法；registry.call name
	// 模式跨插件调用，M4 E 段）。登记时聚合，与 graph/models 同路径。
	funcs map[string]fnEntry

	// models 模型登记视图（§9.5 聚合 + pin）与生效 models-root（§9.7）。
	models     *models.Store
	modelsRoot models.Root
	// caps 能力信号量（§9.6：capActive/capReserved，超限排队）。
	caps *models.Sem
	// ens 模型就绪注入（D 段 mock 假加载；M4 B 段进程型真对接——
	// AttachProcessEnsurer 后置注入）。
	ens resources.ModelEnsurer
	// procBackends 进程型 backend 身份快照（M4 收口 D 方案）：
	// 插件 manifest 的 backend.kind=process 声明聚合。rebuildModelsLocked
	// 时重建；读者（resolver / registry.call 隧道）无锁读 atomic.Value——
	// resolver 在 Ensure 深栈被调用，避开 m.mu 防重入死锁。
	procBackends atomic.Value // procBackendView
	// handoverBusy 交接窗口占用（§9.6 窗口内二次 switch → E_HANDOVER_BUSY）。
	handoverMu   sync.Mutex
	handoverBusy bool
	// datach 数据面流注册表（§3.5 ADR-5：E 段双实例中转，$/stream.* 接线）。
	datach *datach.Server
	// hostReq 内核→宿主请求桥（M4 F 段，§13.2 OS 采集由宿主执行：
	// gate.capture_screen 经此向宿主请求截图；ipc.Server 注入实现）。
	hostReq HostRequester

	// secrets §13.3 本地密钥库（M5 段 E 落地）：gate.net_request 的
	// useSecret 由内核从此取凭据代签，插件不接触明文。app 装配时注入。
	secrets *secrets.Store

	mu         sync.Mutex
	plugins    map[string]*Plugin
	installing map[string]bool // deps 后台安装中（防重复拉起，§8.3）
}

// HostRequester 是内核→宿主请求桥接口（M4 F 段，§13.2 OS 采集由宿主执行）。
// 返回三态：raw=宿主成功结果（he 为 nil）；he=宿主错误帧透传（码不强制
// §5.8 单源，gates 侧经 errs.FromCode 归一）；e=桥自身失败（宿主不在线/
// 超时/断开，§5.8 已知诊断码）。
type HostRequester interface {
	RequestHost(ctx context.Context, method string, params json.RawMessage) (raw json.RawMessage, he *HostError, e *errs.Error)
}

// HostError 是宿主错误帧的结构化透传（不含 diag——宿主侧码不在内核单源）。
type HostError struct {
	Code    int
	Message string
}

// SetHostRequester 注入宿主请求桥（app 装配：ipc 实现，F 段）。
func (m *Manager) SetHostRequester(h HostRequester) {
	m.mu.Lock()
	m.hostReq = h
	m.mu.Unlock()
}

// SetSecrets 注入本地密钥库（§13.3，M5 段 E：app 装配时打开 state/secrets.json）。
func (m *Manager) SetSecrets(s *secrets.Store) {
	m.mu.Lock()
	m.secrets = s
	m.mu.Unlock()
}

// secretsStore 读取密钥库（无锁快照；装配后只写一次）。
func (m *Manager) secretsStore() *secrets.Store {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.secrets
}

// NewManager 创建管理器（§6.1 ⑥⑦ 之后由 app 装配）。
// ens 是模型就绪注入（D 段 mock；M4 B 段 app 装配时后置 AttachProcessEnsurer
// 换进程型——同一实例须与 resources.Manager 共享）。
func NewManager(root string, reg *registry.Registry, gate *perms.Gate,
	rt *runtime.Manager, res *resources.Manager, ens resources.ModelEnsurer,
	log *logx.Logger, emit func(protocol.EventParams)) *Manager {
	m := &Manager{
		root:       root,
		reg:        reg,
		gate:       gate,
		rt:         rt,
		res:        res,
		ens:        ens,
		log:        log,
		emit:       emit,
		graph:      conversions.NewGraph(),
		cache:      conversions.NewCache(filepath.Join(config.StateDir(root), "cache", "conversions")),
		funcs:      map[string]fnEntry{},
		models:     models.NewStore(func(f string, a ...any) { log.Warnf("models: "+f, a...) }),
		caps:       models.NewSem(),
		datach:     datach.New(),
		plugins:    map[string]*Plugin{},
		installing: map[string]bool{},
	}
	m.modelsRoot = m.resolveModelsRoot()
	return m
}

// RegisterAll 扫描 plugins/（源码态）+ state/plugins-installed/（安装态，
// §6.8 双来源：同 id 冲突安装态优先），严格解析 manifest，登记（不探测
// 依赖，§6.1 ⑧）。
func (m *Manager) RegisterAll() error {
	pluginsDir := filepath.Join(m.root, "plugins")
	installedDir := m.installedPluginsDir()
	// removed 压制源码态复活（M4 G 段裁决 #2：卸载后重启不复活；重装
	// ImportPlugin 复位 installed）。
	removed := map[string]bool{}
	if snap := m.reg.Snapshot(); snap.Plugins != nil {
		for id, rec := range snap.Plugins {
			if rec.State == "removed" {
				removed[id] = true
			}
		}
	}
	dirs, err := scanManifestDirs(pluginsDir)
	if err != nil {
		return err
	}
	installed, err := scanManifestDirs(installedDir)
	if err != nil {
		return err
	}
	// 双来源合并：先源码后安装态，后者覆盖同 id（§6.8 已安装态优先）。
	type srcDir struct {
		dir    string
		source string // "source"（plugins/ 源码态）| "installed"（plugins-installed/）
	}
	merged := make([]srcDir, 0, len(dirs)+len(installed))
	for _, d := range dirs {
		if mf, err := LoadManifest(d); err == nil && removed[mf.ID] {
			m.log.Infof("插件 %s 状态 removed，源码态不复活（§6.8 registry 状态缓存）", mf.ID)
			continue
		}
		merged = append(merged, srcDir{dir: d, source: "source"})
	}
	for _, d := range installed {
		merged = append(merged, srcDir{dir: d, source: "installed"})
	}
	// 同 id 去重：安装态优先（§6.8 已安装态优先）。避免双来源同 id 进入
	// ValidateBatch 触发 §7.4 id 唯一性误判（M4 G 段裁决 #2 缺陷修复）。
	dedup := map[string]int{} // id → final 下标
	final := make([]srcDir, 0, len(merged))
	for _, sd := range merged {
		mf, err := LoadManifest(sd.dir)
		if err != nil {
			final = append(final, sd)
			continue
		}
		if i, ok := dedup[mf.ID]; ok {
			if sd.source == "installed" {
				final[i] = sd
			}
			continue
		}
		dedup[mf.ID] = len(final)
		final = append(final, sd)
	}
	merged = final
	if len(merged) == 0 {
		// 无插件目录：空启动合法，但仍初始化 registry 落盘
		// （§6.8：唯一写入方 = octd）。
		return m.reg.Mutate(func(*registry.Data) error { return nil })
	}
	validateDirs := make([]string, 0, len(merged))
	for _, sd := range merged {
		validateDirs = append(validateDirs, sd.dir)
	}
	res := validate.ValidateBatch(validateDirs, validate.ModeLoad)
	m.mu.Lock()
	defer m.mu.Unlock()
	sourceOf := map[string]string{}
	for _, sd := range merged {
		d := sd.dir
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
		sourceOf[mf.ID] = sd.source
		// §13.2 声明-授权分离：登记时向权限门登记声明位
		//（声明移除自动收回授权由 Gate.SetDeclared 内部处理）。
		m.gate.SetDeclared(mf.ID, mf.Permissions)
		m.log.Infof("插件 %s 已登记（type=%s load_mode=%s，声明权限 %d 项）",
			mf.ID, mf.Type, mf.LoadMode, len(mf.Permissions))
	}
	// registry 落盘登记信息（manifestHash 防篡改，§6.8；state 按来源：
	// 源码态 registered / 安装态 installed，M4 G 段裁决 #2）。
	if err := m.reg.Mutate(func(data *registry.Data) error {
		for id, p := range m.plugins {
			rec := data.Plugins[id]
			rec.Path = p.Dir
			rec.Version = p.Manifest.Version
			if p.Manifest.HasCodeDeps() {
				rec.DepsState = "missing" // §8.3 四态：未命中 → 首启后台安装
			} else {
				rec.DepsState = "ready"
			}
			if sourceOf[id] == "installed" {
				rec.State = "installed"
			} else {
				rec.State = "registered"
			}
			rec.InstalledAt = time.Now()
			data.Plugins[id] = rec
		}
		return nil
	}); err != nil {
		return err
	}
	// §10.1：登记时聚合全部 conversions 边（热插拔即时反映由 rebuildGraphLocked
	// 重建保证；调用方已持 m.mu）。
	m.rebuildGraphLocked()
	// §9.5：登记时聚合全部 providesModels（宿主登记；同上热插拔语义）。
	m.rebuildModelsLocked()
	// §5.6.2：登记时聚合 functions 注册表（registry.call name 模式，M4 E 段）。
	m.rebuildFuncsLocked()
	return nil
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
// 阻塞至 ctx 取消。巡检逻辑见 health.go（M3 A 段拆分）。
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
