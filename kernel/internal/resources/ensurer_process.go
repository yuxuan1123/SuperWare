package resources

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"superware/kernel/internal/errs"
	"superware/kernel/internal/logx"
	"superware/kernel/pkg/protocol"
)

// ProcessEnsurer 是进程型 ModelEnsurer（M4 B 段：hy-mt-server 真对接，
// 替换 D 段 mock）。模型 Ensure 时按 backend id 定位 plugins/<backend>/
// 下的 backend 脚本（§9.4 bundled 语义），经 stdio（NDJSON 行帧）交互。
//
// 生命周期：
//
//	spawn → 等 ready 首帧（独立预算）→ acquire 帧（独立预算）→
//	release 帧（独立预算，RefCount 归零且策略到点）→ 进程常驻
//	octd 退出 → shutdown 帧（单向通知）→ 2s → kill（§6.7 兜底）
//
// 就绪协议（文档外扩展，PROBLEMS 登记；用户拍板 2026-12-01）：
//
//	ready: {"v":1,"type":"ready","backend":"hy-mt-server","stub":true|false}
//	请求:  {"id":N,"method":"acquire|release","params":{...}}
//	响应:  {"id":N,"ok":true,"result":{...}} | {"id":N,"ok":false,"error":{"code":-32017,"message":...}}
//	单向:  {"method":"shutdown"}
//
// 预算窗口（拍板）：ready 首帧与每次 acquire/release 响应各自独立计时
// （默认 loadTimeoutMs=30s，可经 OCT_ENSURER_LOAD_TIMEOUT_MS 收窄——测试
// 钩子），各自超时 → 各自杀进程 → E_MODEL_LOAD_TIMEOUT（§5.8「卸载退
// fallback」）。
//
// 占位推理开关（拍板）：OCT_ENSURER_STUB 默认占位（未设或非 "0"）；显式
// "0" 才走真实路径（backend 侧同读；本机 CPU 指令集不完整，严禁本机真实
// 加载权重——stub 模式不校验路径存在性）。
type ProcessEnsurer struct {
	log         *logx.Logger
	resolver    ModelResolver
	pluginsDir  string
	stub        bool
	loadTimeout time.Duration

	mu      sync.Mutex
	procs   map[string]*backendProc
	closed  bool
	spawnMu sync.Mutex // spawn 串行化（含 ready 等待，防同 backend 重复拉起）
}

// NewProcessEnsurer 创建进程型 ensurer。pluginsDir 是 plugins/ 根目录
// （backend 入口按 pluginsDir/<backend>/manifest.json 的 entry 定位）。
func NewProcessEnsurer(log *logx.Logger, pluginsDir string, resolver ModelResolver) *ProcessEnsurer {
	to := 30 * time.Second
	if v := os.Getenv("OCT_ENSURER_LOAD_TIMEOUT_MS"); v != "" {
		if ms, err := time.ParseDuration(v + "ms"); err == nil && ms > 0 {
			to = ms
		}
	}
	return &ProcessEnsurer{
		log:         log,
		resolver:    resolver,
		pluginsDir:  pluginsDir,
		stub:        os.Getenv("OCT_ENSURER_STUB") != "0", // 默认占位（拍板）
		loadTimeout: to,
		procs:       map[string]*backendProc{},
	}
}

// Stub 报告当前占位推理开关（测试/日志断言）。
func (e *ProcessEnsurer) Stub() bool { return e.stub }

// Ensure 实现 ModelEnsurer：resolver 定位 → backend 进程就绪（spawn + ready
// 握手）→ acquire 帧 → 就绪。错误码：未知模型 → E_MODEL_NOT_READY；
// ready/acquire 超时或 backend 错误帧 → 相应码（§5.8）。Backend 为空 =
// 无进程后端（外置 backend 级联未实现等）→ 直通成功（D 段 mock 语义）。
func (e *ProcessEnsurer) Ensure(ctx context.Context, id string) error {
	ref, ee := resolveModel(e.resolver, id)
	if ee != nil {
		return ee
	}
	if ref.Backend == "" {
		e.log.Infof("ensurer: 模型 %s 无进程后端，直通就绪（级联未实现）", id)
		return nil
	}
	p, ee := e.getOrSpawn(ctx, ref.Backend)
	if ee != nil {
		return ee
	}
	resp := p.call(ctx, "acquire", map[string]any{
		"model": id, "path": ref.Path, "quant": ref.Quant,
	}, e.loadTimeout)
	if resp.err != nil {
		return resp.err
	}
	e.log.Infof("ensurer: 模型 %s 就绪（backend=%s stub=%v）", id, ref.Backend, e.stub)
	return nil
}

// BackendCall 在 backend 进程上执行一次推理调用（M4 收口 D 方案文档外
// 扩展：进程型 backend 的 infer 调用面）。请求帧复用既有 id 帧序与
// pending 分派（并发多路各持 id，readLoop 按 id 投递，不串帧）。
// 超时语义：infer 超时 → E_TIMEOUT(-32001)，区别于 acquire/release 的
// E_MODEL_LOAD_TIMEOUT；超时不杀进程（其他在途请求不受牵连，迟到响应
// 因 pending 已摘除被丢弃）。backend 死亡/EOF → 在途全部 E_MODEL_NOT_READY
// （failAll 统一，§9.1 错误传播）。
func (e *ProcessEnsurer) BackendCall(ctx context.Context, backend, method string,
	params json.RawMessage, timeout time.Duration) (json.RawMessage, *errs.Error) {
	if backend == "" {
		return nil, errs.ToolUnavailable("infer: backend 为空（未声明进程型后端）")
	}
	p, ee := e.getOrSpawn(ctx, backend)
	if ee != nil {
		return nil, ee
	}
	var m map[string]any
	if len(params) > 0 {
		if err := json.Unmarshal(params, &m); err != nil {
			return nil, errs.InvalidParams(fmt.Sprintf("infer 参数非对象: %v", err))
		}
	}
	resp := p.callInfer(ctx, method, m, timeout)
	if resp.err != nil {
		return nil, resp.err
	}
	b, err := json.Marshal(resp.result)
	if err != nil {
		return nil, errs.IO(fmt.Sprintf("infer 结果序列化失败: %v", err))
	}
	return b, nil
}

// Unload 实现 ModelEnsurer：release 帧（请求-响应，独立预算；拍板 4）。
// 幂等：无进程后端/进程不在/已死直接返回（§9.3 卸载不删盘，进程常驻）。
func (e *ProcessEnsurer) Unload(id string) {
	ref, ee := resolveModel(e.resolver, id)
	if ee != nil || ref.Backend == "" {
		return
	}
	e.mu.Lock()
	p := e.procs[ref.Backend]
	e.mu.Unlock()
	if p == nil || p.isDead() {
		return
	}
	resp := p.call(context.Background(), "release", map[string]any{"model": id}, e.loadTimeout)
	if resp.err != nil {
		e.log.Warnf("ensurer: 模型 %s 卸载失败（backend=%s）: %v", id, ref.Backend, resp.err)
		return
	}
	e.log.Infof("ensurer: 模型 %s 已卸载（backend=%s 常驻）", id, ref.Backend)
}

// Close 内核退出兜底：全部 backend 发 shutdown 帧（单向）→ 2s → kill。
func (e *ProcessEnsurer) Close() {
	e.mu.Lock()
	e.closed = true
	procs := make([]*backendProc, 0, len(e.procs))
	for _, p := range e.procs {
		procs = append(procs, p)
	}
	e.mu.Unlock()
	for _, p := range procs {
		p.notify("shutdown", nil)
	}
	time.Sleep(2 * time.Second)
	for _, p := range procs {
		p.kill()
	}
	e.log.Infof("ensurer: 已回收 %d 个 backend 进程", len(procs))
}

// getOrSpawn 取存活 backend 进程；不存在或已死 → spawn（双检 + spawnMu
// 串行化）。spawn 含 ready 握手（独立 loadTimeout 预算）。
func (e *ProcessEnsurer) getOrSpawn(ctx context.Context, backend string) (*backendProc, *errs.Error) {
	e.mu.Lock()
	if p, ok := e.procs[backend]; ok && !p.isDead() {
		e.mu.Unlock()
		return p, nil
	}
	if e.closed {
		e.mu.Unlock()
		return nil, errs.ModelNotReady(backend)
	}
	e.mu.Unlock()

	e.spawnMu.Lock()
	defer e.spawnMu.Unlock()
	// 双检：串行窗口内他人可能已完成 spawn。
	e.mu.Lock()
	if p, ok := e.procs[backend]; ok && !p.isDead() {
		e.mu.Unlock()
		return p, nil
	}
	e.mu.Unlock()
	return e.spawn(ctx, backend)
}

// spawn 拉起 backend 进程并等 ready 首帧（各自计时：spawn 后独立预算）。
func (e *ProcessEnsurer) spawn(ctx context.Context, backend string) (*backendProc, *errs.Error) {
	script, ee := e.backendEntry(backend)
	if ee != nil {
		return nil, ee
	}
	name, args := e.pythonCmd()
	args = append(args, script)
	cmd := exec.Command(name, args...)
	cmd.Dir = filepath.Join(e.pluginsDir, backend)
	cmd.Stderr = os.Stderr // 诊断透出 octd stderr（harness 缓冲可见）
	// 就绪协议是 NDJSON（UTF-8 行帧）：强制子进程 stdio UTF-8。否则在英文
	// Windows（托管 CI runner 默认 stdio 编码 cp1252）下读写中文载荷会
	// UnicodeDecodeError 崩溃或乱码（2026-12-25 CI contract 实测 moss/opus
	// 中文用例失败，本机因 PYTHONUTF8=1 被掩盖）。Go 的 exec 对重复键取最后
	// 一个值，故追加即可覆盖宿主继承值。
	cmd.Env = append(os.Environ(), "PYTHONUTF8=1", "PYTHONIOENCODING=utf-8")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, errs.IO(fmt.Sprintf("ensurer: backend %s stdin: %v", backend, err))
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, errs.IO(fmt.Sprintf("ensurer: backend %s stdout: %v", backend, err))
	}
	if err := cmd.Start(); err != nil {
		return nil, errs.ToolUnavailable(fmt.Sprintf("backend %s 启动失败: %v", backend, err))
	}
	p := &backendProc{
		backend:     backend,
		cmd:         cmd,
		stdin:       stdin,
		pending:     map[uint64]chan callResp{},
		readyCh:     make(chan wireFrame, 1),
		loadTimeout: e.loadTimeout,
	}
	go func() { p.readLoop(stdout) }()

	// ready 首帧：独立 loadTimeout 预算（拍板：spawn 后 30s 内必须发 ready）。
	select {
	case rf := <-p.readyCh:
		if rf.Type != "ready" {
			p.kill()
			return nil, errs.New(protocol.CodeEModelLoadTimeout, protocol.DiagEModelLoadTimeout,
				fmt.Sprintf("backend %s 首帧非法（type=%q）", backend, rf.Type))
		}
		p.stub = rf.Stub
		p.readyModels = append([]string(nil), rf.Models...)
		// M6 B2/167：消费 ready 首帧 models 字段，与能力视图（backend 插件
		// manifest 的 providesModels）比对；不一致/缺失给出可读告警，不静默。
		p.modelsDiag = e.checkReadyModels(backend, rf.Models)
		if p.modelsDiag != "" {
			e.log.Warnf("ensurer: backend %s %s", backend, p.modelsDiag)
		}
		e.log.Infof("ensurer: backend %s 就绪（stub=%v models=%v）", backend, rf.Stub, rf.Models)
	case <-time.After(e.loadTimeout):
		p.kill()
		return nil, errs.New(protocol.CodeEModelLoadTimeout, protocol.DiagEModelLoadTimeout,
			fmt.Sprintf("backend %s ready 首帧超时（%v）", backend, e.loadTimeout))
	case <-ctx.Done():
		p.kill()
		return nil, errs.New(protocol.CodeEModelLoadTimeout, protocol.DiagEModelLoadTimeout,
			fmt.Sprintf("backend %s 就绪等待被取消", backend))
	}

	e.mu.Lock()
	e.procs[backend] = p
	e.mu.Unlock()
	return p, nil
}

// ---- backend 进程会话 ----

// callResp 是一次请求-响应的结果（nil err = ok）。
type callResp struct {
	err    *errs.Error
	result map[string]any
}

// checkReadyModels 比对 ready.models 与 backend manifest 的 providesModels。
// 返回可读诊断（空串 = 一致/无需告警）：
//   - manifest 声明 providesModels 非空：ready.models 缺失/为空 → 告警；
//     集合不一致（顺序无关）→ 告警并列出缺失/多余；
//   - manifest 未声明 providesModels：ready.models 为空 → 一致；非空 → 告警
//     （backend 自报模型未进能力视图）。
func (e *ProcessEnsurer) checkReadyModels(backend string, ready []string) string {
	expected := e.expectedModels(backend)
	if len(expected) == 0 {
		if len(ready) > 0 {
			return fmt.Sprintf("ready.models %v 未在能力视图（manifest providesModels）中声明", ready)
		}
		return ""
	}
	if len(ready) == 0 {
		return fmt.Sprintf("ready 首帧缺少 models 字段（manifest providesModels 声明 %v）", expected)
	}
	missing, extra := diffModelSets(expected, ready)
	if len(missing) > 0 || len(extra) > 0 {
		return fmt.Sprintf("ready.models 与能力视图不一致（manifest 声明=%v ready=%v 缺失=%v 多余=%v）",
			expected, ready, missing, extra)
	}
	return ""
}

// expectedModels 读 pluginsDir/<backend>/manifest.json 的 providesModels[].id。
func (e *ProcessEnsurer) expectedModels(backend string) []string {
	raw, err := os.ReadFile(filepath.Join(e.pluginsDir, backend, "manifest.json"))
	if err != nil {
		return nil
	}
	var mf struct {
		ProvidesModels []struct {
			ID string `json:"id"`
		} `json:"providesModels"`
	}
	if err := json.Unmarshal(raw, &mf); err != nil {
		return nil
	}
	ids := make([]string, 0, len(mf.ProvidesModels))
	for _, m := range mf.ProvidesModels {
		if m.ID != "" {
			ids = append(ids, m.ID)
		}
	}
	return ids
}

// diffModelSets 返回 expected 相对 ready 的缺失项与多余项（顺序无关）。
func diffModelSets(expected, ready []string) (missing, extra []string) {
	has := func(list []string, v string) bool {
		for _, x := range list {
			if x == v {
				return true
			}
		}
		return false
	}
	for _, v := range expected {
		if !has(ready, v) {
			missing = append(missing, v)
		}
	}
	for _, v := range ready {
		if !has(expected, v) {
			extra = append(extra, v)
		}
	}
	return missing, extra
}

// BackendModels 返回 backend 最近一次 ready 首帧的 models 与一致性诊断
// （M6 B2/167 测试与诊断观测面；backend 未拉起返回空）。
func (e *ProcessEnsurer) BackendModels(backend string) (ready []string, diag string) {
	e.mu.Lock()
	p := e.procs[backend]
	e.mu.Unlock()
	if p == nil {
		return nil, ""
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.readyModels...), p.modelsDiag
}

// wireFrame 是就绪协议帧（NDJSON 行）。
type wireFrame struct {
	V       int            `json:"v"`
	Type    string         `json:"type"`
	Backend string         `json:"backend"`
	Models  []string       `json:"models"`
	Stub    bool           `json:"stub"`
	ID      uint64         `json:"id"`
	Method  string         `json:"method"`
	OK      bool           `json:"ok"`
	Result  map[string]any `json:"result"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

type backendProc struct {
	backend     string
	cmd         *exec.Cmd
	stdin       io.WriteCloser
	loadTimeout time.Duration
	stub        bool
	readyModels []string // M6 B2/167：ready 首帧声明的 models
	modelsDiag  string   // 与能力视图不一致时的可读诊断（空 = 一致）

	seq     atomic.Uint64
	writeMu sync.Mutex
	mu      sync.Mutex
	pending map[uint64]chan callResp
	readyCh chan wireFrame // 容量 1；spawn 消费
	dead    bool
}

func (p *backendProc) isDead() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.dead
}

// readLoop 逐行读 stdout：ready 首帧投 readyCh；带 id 的响应投 pending；
// 非法 JSON → 污染语义杀进程（与 §5.2-8 同口径）。
func (p *backendProc) readLoop(stdout io.Reader) {
	br := bufio.NewReaderSize(stdout, 64*1024)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			var f wireFrame
			if uerr := json.Unmarshal(line, &f); uerr != nil {
				// 污染：立即终止（§5.2-8 口径）。
				fmt.Fprintf(os.Stderr, "ensurer: backend %s stdout 混入非 JSON（%.200s）\n", p.backend, line)
				p.failAll(fmt.Errorf("stdout 混入非 JSON"))
				_ = p.cmd.Process.Kill()
				return
			}
			switch {
			case f.Type == "ready":
				select {
				case p.readyCh <- f:
				default: // 重复 ready 丢弃
				}
			case f.ID != 0:
				p.mu.Lock()
				ch := p.pending[f.ID]
				delete(p.pending, f.ID)
				p.mu.Unlock()
				if ch != nil {
					ch <- frameToResp(f)
				}
			default:
				// 无 id 无 type：忽略（协议外噪声）。
			}
		}
		if err != nil {
			if err != io.EOF {
				fmt.Fprintf(os.Stderr, "ensurer: backend %s 读错误: %v\n", p.backend, err)
			}
			p.failAll(err)
			_, _ = p.cmd.Process.Wait() // 回收
			return
		}
	}
}

// frameToResp 响应帧 → callResp（错误帧码白名单透传，未知码包装）。
func frameToResp(f wireFrame) callResp {
	if f.OK {
		return callResp{result: f.Result}
	}
	code, msg := 0, ""
	if f.Error != nil {
		code, msg = f.Error.Code, f.Error.Message
	}
	return callResp{err: backendErrToErrs(code, msg)}
}

// backendErrToErrs backend 错误帧 → 内核错误（码白名单透传，防伪造码）。
func backendErrToErrs(code int, msg string) *errs.Error {
	if msg == "" {
		msg = "backend 拒绝（无消息）"
	}
	switch code {
	case protocol.CodeEModelLoadTimeout:
		return errs.New(code, protocol.DiagEModelLoadTimeout, msg)
	case protocol.CodeEModelNotReady:
		return errs.New(code, protocol.DiagEModelNotReady, msg)
	case protocol.CodeEVramInsufficient:
		return errs.New(code, protocol.DiagEVramInsufficient, msg)
	}
	return errs.ModelNotReady(fmt.Sprintf("%s（backend code=%d）", msg, code))
}

// call 发请求帧并同步等响应（独立 loadTimeout 预算；超时杀进程——拍板）。
func (p *backendProc) call(ctx context.Context, method string, params map[string]any, timeout time.Duration) callResp {
	return p.callWith(ctx, method, params, timeout, false)
}

// callInfer infer 调用面（M4 收口 D 方案）：与 call 同帧序/pending 分派，
// 差别只有超时语义——E_TIMEOUT（不杀进程，other 在途请求不受牵连）。
func (p *backendProc) callInfer(ctx context.Context, method string, params map[string]any, timeout time.Duration) callResp {
	return p.callWith(ctx, method, params, timeout, true)
}

func (p *backendProc) callWith(ctx context.Context, method string, params map[string]any, timeout time.Duration, infer bool) callResp {
	if p.isDead() {
		return callResp{err: errs.ModelNotReady(p.backend)}
	}
	id := p.seq.Add(1)
	frame := map[string]any{"id": id, "method": method, "params": params}
	ch := make(chan callResp, 1)
	p.mu.Lock()
	if p.dead {
		p.mu.Unlock()
		return callResp{err: errs.ModelNotReady(p.backend)}
	}
	p.pending[id] = ch
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.pending, id)
		p.mu.Unlock()
	}()
	b, _ := json.Marshal(frame)
	p.writeMu.Lock()
	_, werr := p.stdin.Write(append(b, '\n'))
	p.writeMu.Unlock()
	if werr != nil {
		p.failAll(werr)
		return callResp{err: errs.ModelNotReady(p.backend)}
	}
	select {
	case resp := <-ch:
		return resp
	case <-time.After(timeout):
		if infer {
			return callResp{err: errs.Timeout(fmt.Sprintf("backend %s %s 推理超时（%v）", p.backend, method, timeout))}
		}
		p.kill() // 各自超时各自杀进程（拍板）
		return callResp{err: errs.New(protocol.CodeEModelLoadTimeout, protocol.DiagEModelLoadTimeout,
			fmt.Sprintf("backend %s %s 响应超时（%v）", p.backend, method, timeout))}
	case <-ctx.Done():
		if infer {
			return callResp{err: errs.Timeout(fmt.Sprintf("backend %s %s 推理被取消", p.backend, method))}
		}
		p.kill()
		return callResp{err: errs.New(protocol.CodeEModelLoadTimeout, protocol.DiagEModelLoadTimeout,
			fmt.Sprintf("backend %s %s 被取消", p.backend, method))}
	}
}

// notify 发单向通知帧（shutdown；无响应）。
func (p *backendProc) notify(method string, params map[string]any) {
	frame := map[string]any{"method": method, "params": params}
	b, _ := json.Marshal(frame)
	p.writeMu.Lock()
	_, _ = p.stdin.Write(append(b, '\n'))
	p.writeMu.Unlock()
}

// failAll 标死并释放全部在途请求（E_MODEL_NOT_READY，§9.1 错误传播）。
func (p *backendProc) failAll(cause error) {
	p.mu.Lock()
	if p.dead {
		p.mu.Unlock()
		return
	}
	p.dead = true
	pending := p.pending
	p.pending = map[uint64]chan callResp{}
	p.mu.Unlock()
	ee := errs.ModelNotReady(p.backend)
	for _, ch := range pending {
		ch <- callResp{err: ee}
	}
}

// kill 终止进程（幂等；超时/污染/Close 兜底共用）。
func (p *backendProc) kill() {
	p.mu.Lock()
	if p.dead {
		p.mu.Unlock()
		return
	}
	p.dead = true
	p.mu.Unlock()
	if p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
	}
}
