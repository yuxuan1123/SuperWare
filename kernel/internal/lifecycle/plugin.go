package lifecycle

// Plugin 是单插件运行实例：持有 fsm/backoff/session/进程，实现 fsm.Handler
// 与 transport.Sink，是 §6.1 装配时序中「插件生命周期」的执行单元。

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os/exec"
	"sync"
	"sync/atomic"
	"time"

	"superware/kernel/internal/jobobj"
	"superware/kernel/internal/registry"
	"superware/kernel/internal/runtime"
	"superware/kernel/internal/transport"
	"superware/kernel/pkg/protocol"
)

// spawnTokenBytes 是插件握手 token 长度（§2.4/§5.3：24 字节 hex，仅经环境变量传递）。
const spawnTokenBytes = 24

// Plugin 是单插件实例。
type Plugin struct {
	ID       string
	Dir      string
	Manifest Manifest
	mgr      *Manager

	fsm     *Machine
	backoff *Backoff
	rt      *runtime.Manager

	mu      sync.Mutex
	cmd     *exec.Cmd
	job     *jobobj.Job // §6.6 Job 句柄（内核持有至进程退出）
	session *transport.Session
	token   string // 本次 spawn 的握手 token

	killDiag        string // 主动终止诊断（audit 事件名，清空于 OnCrash 消费后）
	killDiagAudited bool   // 主动终止诊断已同步审计（OnCrash 消费时跳过重复 audit；M4 A 段）
	lastBusyMs      int64  // 最近一次 busy 声明（宽限一轮用，§6.5 规则 2）

	inflight      atomic.Int64            // 在途调用数（draining 等在途完成，§6.2）
	callSeq       atomic.Uint64           // 调用序号（inflightStart 键）
	inflightMu    sync.Mutex              // inflightStart 表锁
	inflightStart map[uint64]inflightCall // 在途调用起始表（§6.5-3 合规巡检）
	reject        atomic.Bool             // draining 拒绝新调用（§6.2 evStop 动作）

	lastPingSent time.Time
}

// newToken 生成一次性握手 token（§5.3：24 字节 rand hex）。
func newToken() string {
	b := make([]byte, spawnTokenBytes)
	if _, err := rand.Read(b); err != nil {
		// rand.Read 失败概率趋零；兜底用时间戳保证唯一性。
		return hex.EncodeToString([]byte(fmt.Sprintf("%d", time.Now().UnixNano())))[:spawnTokenBytes*2]
	}
	return hex.EncodeToString(b)
}

// inflightCall 是一条在途调用记录（§6.5-3 合规巡检数据源）。
type inflightCall struct {
	Method string
	Start  time.Time
}

// NewPlugin 创建实例并装配 fsm（初始 registered）。
func NewPlugin(mf Manifest, dir string, mgr *Manager) *Plugin {
	p := &Plugin{
		ID:            mf.ID,
		Dir:           dir,
		Manifest:      mf,
		mgr:           mgr,
		rt:            mgr.rt,
		inflightStart: map[uint64]inflightCall{},
	}
	p.backoff = FromManifest(
		mf.AutoRestart(),
		zeroDefaultInt(mf.Resilience.MaxRestarts, 3),
		zeroDefault(mf.Resilience.MaxRestartsWindowMs, 60000),
		zeroDefault(mf.Resilience.BackoffBaseMs, 500),
		zeroDefault(mf.Resilience.BackoffMaxMs, 30000),
	)
	p.fsm = NewMachine(mf.ID, p)
	p.fsm.SetTimeouts(
		time.Duration(zeroDefault(mf.startTimeoutMs(), 5000))*time.Millisecond,
		time.Duration(mf.GraceMs())*time.Millisecond,
	)
	return p
}

// zeroDefault 0 值取默认。
func zeroDefault(v, def int64) int64 {
	if v <= 0 {
		return def
	}
	return v
}

// zeroDefaultInt int 版默认。
func zeroDefaultInt(v, def int) int {
	if v <= 0 {
		return def
	}
	return v
}

// startTimeoutMs 握手超时（§5.3 5s；profiles.startTimeoutMs 可覆盖，M0 用默认）。
func (m *Manifest) startTimeoutMs() int64 {
	for _, pr := range m.Profiles {
		_ = pr
	}
	return 5000
}

// State 当前状态。
func (p *Plugin) State() State { return p.fsm.State() }

// Snapshot 状态机快照。
func (p *Plugin) Snapshot() Snapshot { return p.fsm.Snapshot() }

// ---- fsm.Handler 实现（§6.2 转移表动作列）----

// OnStart：spawn + 注入环境变量（§5.5）+ 计时 startDeadline（fsm 已计时）。
// 在 fsm goroutine 内同步执行；spawn 失败经 goroutine 投递 EvDepError。
func (p *Plugin) OnStart() {
	if err := p.spawn(); err != nil {
		go p.fsm.Send(EvDepError, EventArg{Detail: err.Error()})
	}
}

// OnHandshake：广播 plugin.state（§6.2）。
func (p *Plugin) OnHandshake() {
	p.mgr.log.Infof("插件 %s 握手成功", p.ID)
	p.emitState()
}

// OnKillWithRetry：Kill + 记诊断 + 按退避重试（§6.2 evTimeout）。
// 审计在 Kill 后即时写入：evTimeout 转移先迁 stopped，随后的 EvExit 被
// stopped+EvExit 忽略行吸收（不会再触达 OnCrash），故不能依赖 killDiag 消费链。
func (p *Plugin) OnKillWithRetry(diag string) {
	p.kill()
	p.audit(diag, "handshake timeout")
	p.mgr.log.Warnf("插件 %s 握手超时（%s），终止并按策略重试", p.ID, diag)
	p.maybeRetry()
}

// OnCrash：记 crashed + 退避重试（§6.2/§6.4）。
func (p *Plugin) OnCrash(detail string) {
	diag := p.killDiag
	audited := p.killDiagAudited
	if diag == "" {
		diag = "crashed"
	}
	p.killDiag = ""
	p.killDiagAudited = false
	// 崩溃即会话终结：立即 Close 旧会话，让在途 Session.Call 的 closed 分支
	// 秒回（否则只能等 ctx 超时，把本应 E_PLUGIN_CRASHED 的失败拖成
	// E_TIMEOUT——M3 B 段 HopFailure 用例实测定位的 20s 挂起链）。
	p.closeSession()
	// M4 A 段：主动终止诊断已在终止点同步审计（握手拒绝/stdout 污染），
	// 此处跳过重复写入——修复 wrongtoken flaky 根因：EvExit 在 stopped 态
	// 被吸收 → OnCrash 不触发 → 审计永久丢失（§5.2-8/§5.3）。
	if !audited {
		p.audit(diag, detail)
	}
	p.mgr.log.WarnFields(map[string]any{"pluginId": p.ID, "diag": diag},
		"插件 %s 退出：%s（%s）", p.ID, diag, detail)
	// 主动终止诊断（污染/拒绝/busy 超限）不重试（§5.2-8/§5.3/§6.5）。
	if isNoRetry(diag) {
		return
	}
	// crash_exit_codes 内的退出码视为正常退出，不重启（§6.4）。
	if code := parseExitCode(detail); code >= 0 {
		for _, c := range p.Manifest.Resilience.CrashExitCodes {
			if c == code {
				p.mgr.log.Infof("插件 %s 退出码 %d 在 crash_exit_codes，不重启", p.ID, code)
				return
			}
		}
	}
	p.maybeRetry()
}

// OnRecycle：进程停止 + 资源释放（§6.2 evRecycle）。
func (p *Plugin) OnRecycle() {
	p.mgr.log.Infof("插件 %s 空闲回收", p.ID)
	p.kill()
	p.closeSession()
	p.audit("recycled", "")
}

// OnStopEnter：draining 进入（拒绝新调用、等在途、计时 drainDeadline，§6.2）。
func (p *Plugin) OnStopEnter() {
	p.reject.Store(true)
	p.mgr.log.Infof("插件 %s 进入 draining（等在途 %d）", p.ID, p.inflight.Load())
	// §6.7 ①：已握手 → 发 shutdown 方法 → 等 grace。
	if s := p.currentSession(); s != nil && s.Handshaken() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_, _ = s.Call(ctx, "shutdown", nil)
		cancel()
	}
	// 等进程退出（Wait → EvExit）；若在途为 0 且进程已退，EvExit 会到达。
}

// OnDrainingExit（文档外扩展，§6.7）：draining 中进程退出。在途为 0 → 可优雅完成。
func (p *Plugin) OnDrainingExit() bool {
	return p.inflight.Load() == 0
}

// OnDrainDone：优雅关闭完成（§6.2）。
func (p *Plugin) OnDrainDone() {
	p.mgr.log.Infof("插件 %s 优雅关闭完成", p.ID)
	p.closeSession()
	p.audit("stopped", "graceful")
}

// OnKillTree：宽限期耗尽强制回收（§6.2；§6.6 Job 全树回收）。
func (p *Plugin) OnKillTree() {
	p.mgr.log.Warnf("插件 %s 宽限期耗尽，强制回收", p.ID)
	p.kill()
	p.closeSession()
	p.audit("killed", "drain timeout")
}

// OnDepError：依赖安装失败，E_DEPENDENCY_ERROR 停因（§6.2）。
func (p *Plugin) OnDepError(reason string) {
	p.audit("E_DEPENDENCY_ERROR", reason)
	p.mgr.log.WarnFields(map[string]any{"pluginId": p.ID, "diag": "E_DEPENDENCY_ERROR"},
		"插件 %s 依赖错误：%s", p.ID, reason)
}

// OnBusyExpired：查活（§6.5 规则 2），见 busy.go。

// maybeRetry 按退避调度重启（goroutine 内延迟投递，不阻塞 fsm loop）。
func (p *Plugin) maybeRetry() {
	d, ok := p.backoff.Next()
	if !ok {
		p.mgr.log.Warnf("插件 %s 滑动窗口内重启超限，不再自动重启（§6.4）", p.ID)
		return
	}
	p.mgr.log.Infof("插件 %s 将于 %v 后重启", p.ID, d)
	go func() {
		time.Sleep(d)
		p.fsm.Send(EvStart, EventArg{})
	}()
}

// ---- transport.Sink 实现（§5.2/§5.3）----
// 会话握手/插件→内核请求分派见 rpc.go（M3 A 段拆分）。

// OnContaminated：stdout 混入非 JSON → 立即终止（§5.2-8），回显前 200 字节。
func (p *Plugin) OnContaminated(snippet string) {
	p.mgr.log.WarnFields(map[string]any{
		"pluginId": p.ID, "diag": "E_STDOUT_CONTAMINATED", "line": snippet,
	}, "插件 %s stdout 混入非 JSON，终止（§5.2-8）", p.ID)
	// M4 A 段：终止点同步审计（与握手拒绝同口径，不依赖 OnCrash 消费链）。
	p.audit("E_STDOUT_CONTAMINATED", snippet)
	p.kill()
	p.killDiag = "E_STDOUT_CONTAMINATED"
	p.killDiagAudited = true
}

// OnLineOversize：超长行截断丢弃 + warn，不终止（§5.2-7）。
func (p *Plugin) OnLineOversize() {
	p.mgr.log.WarnFields(map[string]any{"pluginId": p.ID, "diag": "E_FRAME_TOO_LARGE"},
		"插件 %s 超长行截断丢弃（§5.2-7）", p.ID)
}

// OnActivity：活性证据（§6.3）。
func (p *Plugin) OnActivity() {
	p.fsm.Send(EvActivity, EventArg{})
}

// OnExit：会话读循环结束（EOF）。进程退出权威事件由 waitLoop 投递 EvExit。
func (p *Plugin) OnExit() {}

// ---- 会话与状态 ----
// 进程管理（spawn/injectEnv/waitLoop/kill）见 proc.go（M3 A 段拆分）。

// closeSession 关闭会话（幂等）。
func (p *Plugin) closeSession() {
	p.mu.Lock()
	s := p.session
	p.session = nil
	p.mu.Unlock()
	if s != nil {
		s.Close()
	}
}

// currentSession 返回当前会话。
func (p *Plugin) currentSession() *transport.Session {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.session
}

// ---- 状态与事件 ----

// emitState 广播 plugin.state 并同步 registry 状态缓存（§6.8：最近状态缓存）。
func (p *Plugin) emitState() {
	state := p.fsm.State().String()
	data, _ := json.Marshal(map[string]any{"pluginId": p.ID, "state": state})
	p.mgr.emit(protocol.EventParams{
		Source: "kernel",
		Type:   protocol.EventPluginState,
		Data:   data,
	})
	p.mgr.reg.Mutate(func(d *registry.Data) error {
		rec := d.Plugins[p.ID]
		rec.State = state
		d.Plugins[p.ID] = rec
		return nil
	})
}

// audit 追加状态变更审计（§6.8：时间 + 原因，保留 20 条）。
func (p *Plugin) audit(evt, detail string) {
	p.mgr.reg.Mutate(func(d *registry.Data) error {
		rec := d.Plugins[p.ID]
		registry.AppendAudit(&rec, evt, detail)
		rec.State = p.fsm.State().String()
		d.Plugins[p.ID] = rec
		return nil
	})
}

// isNoRetry 主动终止诊断不参与退避重试（§5.2-8/§5.3/§6.5）。
func isNoRetry(diag string) bool {
	switch diag {
	case "E_STDOUT_CONTAMINATED", "E_HANDSHAKE_REJECTED", "E_BUSY_TIMEOUT":
		return true
	}
	return false
}

// parseExitCode 从 "exit code N" 解析退出码；失败返回 -1。
func parseExitCode(detail string) int {
	var code int
	if n, err := fmt.Sscanf(detail, "exit code %d", &code); err == nil && n == 1 {
		return code
	}
	return -1
}
