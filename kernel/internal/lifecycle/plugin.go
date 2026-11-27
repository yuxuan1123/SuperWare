package lifecycle

// Plugin 是单插件运行实例：持有 fsm/backoff/session/进程，实现 fsm.Handler
// 与 transport.Sink，是 §6.1 装配时序中「插件生命周期」的执行单元。

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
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

	killDiag   string // 主动终止诊断（audit 事件名，清空于 OnCrash 消费后）
	lastBusyMs int64  // 最近一次 busy 声明（宽限一轮用，§6.5 规则 2）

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
	if diag == "" {
		diag = "crashed"
	}
	p.killDiag = ""
	p.audit(diag, detail)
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

// OnSessionHandshake（transport.Sink）：握手成功 → fsm。
func (p *Plugin) OnSessionHandshake(_ []string) {
	p.fsm.Send(EvHandshake, EventArg{})
}

// OnHandshakeRejected：token/版本不符 → 终止 + 记安全事件（§5.3），不重试。
func (p *Plugin) OnHandshakeRejected(reason string) {
	p.mgr.log.WarnFields(map[string]any{
		"pluginId": p.ID, "diag": "E_HANDSHAKE_REJECTED", "security": true,
	}, "插件 %s 握手被拒：%s（安全事件）", p.ID, reason)
	p.kill()
	p.killDiag = "E_HANDSHAKE_REJECTED"
}

// OnPluginRequest：插件→内核请求（§5.6.2）。
func (p *Plugin) OnPluginRequest(id json.RawMessage, method string, params json.RawMessage) {
	switch method {
	case "sdk.busy":
		p.handleBusy(id, params)
	case "event.emit":
		p.handleEventEmit(id, params)
	default:
		if strings.HasPrefix(method, "gate.") {
			p.handleGate(id, method, params)
			return
		}
		p.respondMethodNotFound(id, method)
	}
}

// OnNotification：插件发来的通知（M0：记录即可）。
func (p *Plugin) OnNotification(method string, _ json.RawMessage) {
	p.mgr.log.Infof("插件 %s 通知 %s", p.ID, method)
}

// OnContaminated：stdout 混入非 JSON → 立即终止（§5.2-8），回显前 200 字节。
func (p *Plugin) OnContaminated(snippet string) {
	p.mgr.log.WarnFields(map[string]any{
		"pluginId": p.ID, "diag": "E_STDOUT_CONTAMINATED", "line": snippet,
	}, "插件 %s stdout 混入非 JSON，终止（§5.2-8）", p.ID)
	p.kill()
	p.killDiag = "E_STDOUT_CONTAMINATED"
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

// ---- 进程管理 ----

// spawn 派生插件进程（§5.5 环境变量注入 + §5.2-4 污染变量清除 + §7.1 形态判定）。
// codeDeps 插件经 Provider Plan/Resolve 出 venv/node_modules 启动规格（§8.3）。
func (p *Plugin) spawn() error {
	spec, err := p.rt.Resolve(context.Background(), runtime.ManifestView{
		Type:      p.Manifest.Type,
		Entry:     p.Manifest.Entry,
		Dir:       p.Dir,
		CodeDeps:  p.Manifest.CodeDeps,
		Root:      p.rt.RuntimeRoot(),
		DepsIndex: p.rt.DepsIndex(),
	})
	if err != nil {
		return err
	}
	p.token = newToken()
	// go 形态 entry 是相对插件根的可执行名；exec.Command 的相对名只搜 PATH
	// 不搜 cmd.Dir（Windows 语义），必须拼绝对路径（§7.1）。
	cmdPath := spec.Command
	if !filepath.IsAbs(cmdPath) {
		cmdPath = filepath.Join(p.Dir, cmdPath)
	}
	cmd := exec.Command(cmdPath, spec.Args...)
	cmd.Dir = p.Dir
	// §5.5 内核注入清单 + §5.2-4 污染变量清除；Provider 隔离环境（VIRTUAL_ENV/
	// PATH 前缀，§8.3）追加在后（exec 去重以后者胜）。
	env := injectEnv(os.Environ(), p)
	env = append(env, spec.Env...)
	cmd.Env = env
	// §6.6 Windows 严格序第一步：CREATE_SUSPENDED（Unix：Setpgid）。
	sysAttrs := &syscall.SysProcAttr{}
	jobobj.PrepareAttrs(sysAttrs)
	cmd.SysProcAttr = sysAttrs
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("lifecycle: stdout 管道: %w", err)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("lifecycle: stdin 管道: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("lifecycle: 启动 %s: %w", p.ID, err)
	}
	// §6.6 严格序（Windows）：无条件建 Job → Assign → (mem 上限) → Resume。
	// 任一步失败 MUST 中止启动、清理挂起进程，不得降级裸跑
	// （先 Start 后 Assign 存在孙子进程逃逸窗口）。
	proc, releaseProc, err := jobobj.OpenProc(cmd.Process.Pid)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return fmt.Errorf("lifecycle: 打开进程句柄失败（中止启动，不得裸跑）: %w", err)
	}
	defer releaseProc()
	job, err := jobobj.New()
	if err != nil {
		_ = jobobj.KillProc(proc)
		_ = cmd.Wait()
		return fmt.Errorf("lifecycle: Job 创建失败（中止启动，不得裸跑）: %w", err)
	}
	if err := job.Assign(proc); err != nil {
		_ = jobobj.KillProc(proc)
		_ = cmd.Wait()
		job.Close()
		return fmt.Errorf("lifecycle: Job Assign 失败（中止启动，不得裸跑）: %w", err)
	}
	if mb := p.Manifest.Limits.MemBytes; mb > 0 {
		if err := job.SetMemLimit(mb); err != nil {
			_ = jobobj.KillProc(proc)
			_ = cmd.Wait()
			job.Close()
			return fmt.Errorf("lifecycle: Job 内存上限失败（中止启动，不得裸跑）: %w", err)
		}
	}
	if err := jobobj.Resume(proc); err != nil {
		_ = jobobj.KillProc(proc)
		_ = cmd.Wait()
		job.Close()
		return fmt.Errorf("lifecycle: Resume 失败（中止启动，不得裸跑）: %w", err)
	}
	sess := transport.NewSession(p.ID, p.token, stdout, stdin, p)
	sess.SetMaxLine(zeroDefault(p.Manifest.Limits.StdoutLineBytes, protocol.DefaultMaxLineBytes))
	sess.Start()
	p.mu.Lock()
	p.cmd = cmd
	p.job = job
	p.session = sess
	p.reject.Store(false)
	p.inflight.Store(0)
	p.mu.Unlock()
	go p.waitLoop(cmd)
	p.mgr.log.Infof("插件 %s 已 spawn（type=%s entry=%s，Job 已纳管）", p.ID, p.Manifest.Type, p.Manifest.Entry)
	return nil
}

// injectEnv 构造子进程环境（§5.5 注入清单；§5.2-4 清除污染变量）。
func injectEnv(base []string, p *Plugin) []string {
	drop := map[string]bool{
		"PYTHONVERBOSE": true, "PYTHONSTARTUP": true, "NODE_OPTIONS": true,
		"PYTHONUTF8": true, "PYTHONIOENCODING": true,
	}
	out := make([]string, 0, len(base)+5)
	for _, kv := range base {
		key := kv
		for i := 0; i < len(kv); i++ {
			if kv[i] == '=' {
				key = kv[:i]
				break
			}
		}
		if drop[key] {
			continue
		}
		out = append(out, kv)
	}
	// §5.5：OCT_PLUGIN_HOME 只读插件目录、OCT_PLUGIN_DATA 可写数据目录、
	// OCT_CHANNEL_TOKEN 一次性握手 token、PYTHONUNBUFFERED 即时输出。
	dataDir := filepath.Join(p.mgr.root, "state", "plugins", p.ID)
	out = append(out,
		"OCT_PLUGIN_HOME="+p.Dir,
		"OCT_PLUGIN_DATA="+dataDir,
		"OCT_CHANNEL_TOKEN="+p.token,
	)
	if p.Manifest.Type == "python" {
		out = append(out, "PYTHONUNBUFFERED=1")
	}
	_ = os.MkdirAll(dataDir, 0o755)
	return out
}

// waitLoop 等进程退出并投递权威 EvExit（§6.6 MUST：谁派生谁回收，必须 Wait）。
// 进程退出后关闭 Job 句柄：KILL_ON_JOB_CLOSE 兜底清除残留子孙进程（§6.6）。
func (p *Plugin) waitLoop(cmd *exec.Cmd) {
	err := cmd.Wait()
	p.mu.Lock()
	job := p.job
	p.job = nil
	p.mu.Unlock()
	if job != nil {
		job.Close()
	}
	code := -1
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		}
	} else {
		code = 0
	}
	p.fsm.Send(EvExit, EventArg{Detail: fmt.Sprintf("exit code %d", code)})
}

// kill 终止插件进程树（§6.6：Job Terminate 全树回收；job 未建时退化
// Process.Kill 保底——正常 spawn 路径不会发生）。
func (p *Plugin) kill() {
	p.mu.Lock()
	cmd := p.cmd
	job := p.job
	p.mu.Unlock()
	if job != nil {
		job.Terminate()
		return
	}
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}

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

// MemBytes 返回插件进程树峰值内存（§5.6 kernel.stats.memBytes 数据源；
// Job 未建/查询失败时 0——Unix 备用路径无 Job 内存语义，文档外扩展）。
func (p *Plugin) MemBytes() int64 {
	p.mu.Lock()
	job := p.job
	p.mu.Unlock()
	if job == nil {
		return 0
	}
	n, err := job.QueryMemory()
	if err != nil {
		p.mgr.log.WarnFields(map[string]any{"pluginId": p.ID},
			"查询插件 %s Job 内存失败: %v", p.ID, err)
		return 0
	}
	return n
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

// respondMethodNotFound 回 -32601（§5.8）。
func (p *Plugin) respondMethodNotFound(id json.RawMessage, method string) {
	if s := p.currentSession(); s != nil {
		_ = s.Respond(id, nil, errMethodNotFound(method))
	}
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

// Call 内核→插件业务调用（经 plugin.call 路由，§5.6.2 <functions[].method>）。
func (p *Plugin) Call(ctx context.Context, method string, params json.RawMessage) (transport.CallResult, error) {
	s := p.currentSession()
	if s == nil {
		return transport.CallResult{}, errPluginDown(p.ID)
	}
	if p.reject.Load() {
		return transport.CallResult{}, errPluginState(p.ID, p.State().String())
	}
	p.inflight.Add(1)
	defer p.inflight.Add(-1)
	// §6.5-3 合规巡检：记录在途起始时间（busy 巡检读此表）。
	seq := p.callSeq.Add(1)
	p.inflightMu.Lock()
	p.inflightStart[seq] = inflightCall{Method: method, Start: time.Now()}
	p.inflightMu.Unlock()
	defer func() {
		p.inflightMu.Lock()
		delete(p.inflightStart, seq)
		p.inflightMu.Unlock()
	}()
	var rawParams any
	if len(params) > 0 {
		rawParams = json.RawMessage(params)
	}
	return s.Call(ctx, method, rawParams)
}

// inflightOver 返回超过阈值的在途调用快照（§6.5-3：阈值 =
// request_timeout_ms/2，由调用方计算）。
func (p *Plugin) inflightOver(now time.Time, threshold time.Duration) []inflightCall {
	p.inflightMu.Lock()
	defer p.inflightMu.Unlock()
	var out []inflightCall
	for _, c := range p.inflightStart {
		if now.Sub(c.Start) > threshold {
			out = append(out, c)
		}
	}
	return out
}
