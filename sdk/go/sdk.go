// Package sdk 是 SuperWare 官方 Go 插件 SDK（§11.4）。
//
// 约定（§11.1 MUST）：
//  1. 首行接管 stdout（Main 内部处理；插件不得自行写 stdout）
//  2. ping/shutdown 走快路径（读循环内直接应答，不投 worker）
//  3. 业务 handler 投独立 goroutine（长任务不阻塞读循环）
//  4. 写操作加锁串行化（多 goroutine 并发输出无半帧，§5.2-9）
//  5. 测试钩子经 MainOpts 注入（生产插件不感知，§14.2 坏帧矩阵）
package sdk

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Handler 是插件业务方法实现（经 <functions[].method> 路由，§5.6.2）。
// 返回 error 时 SDK 回插件错误帧（code 走 errs 语义，见 Error 结构）。
type Handler func(params json.RawMessage, ch *Channel) (any, error)

// Error 是插件回给内核的错误（对应 JSON-RPC error 对象）。
type Error struct {
	Code    int        `json:"code"`
	Message string     `json:"message"`
	Data    *ErrorData `json:"data,omitempty"`
}

// ErrorData 是错误附加数据（diag 为诊断码）。
type ErrorData struct {
	Diag string `json:"diag"`
}

func (e *Error) Error() string { return e.Message }

// MainOpts 是 Main 的可选项（测试钩子为主，生产插件通常零值）。
type MainOpts struct {
	// Silent：不发握手首帧（内核 E_HANDSHAKE_TIMEOUT，§14.2 silent 模式）。
	Silent bool
	// Contaminate：握手前向 stdout 写一行非 JSON（§14.2 contaminate 模式）。
	Contaminate string
	// Oversize：握手前写 9MB 超长行（§14.2 oversize 模式）。
	Oversize bool
	// WrongToken：握手 token 用 48 个 '0'（§14.2 wrongtoken 模式）。
	WrongToken bool
	// DisablePing：ping 不应答（§14.2 busyexceed 模式配合使用）。
	DisablePing bool
	// CrashAfterHandshake：握手成功后 os.Exit(1)（§14.2 crash 模式）。
	CrashAfterHandshake bool
	// OnReady：握手成功后、读循环前回调（业务初始化：gate 请求、
	// busy 声明、spawn 等）。
	OnReady func(ch *Channel)
	// OnStream：内核 $/stream.announce 到达且管道连接成功后的回调
	//（§3.5 数据面；SDK 自动建连，回调内 Write/Read/Close）。
	OnStream func(st *Stream)
}

// envelope 是协议信封（解析侧）。
type envelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code    int             `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	} `json:"error"`
}

// runner 是 SDK 运行时（Main/Run 共享）。
type runner struct {
	handlers map[string]Handler
	opts     MainOpts
	ch       *Channel

	in    io.Reader // 读循环输入（默认 os.Stdin；测试注入）
	outMu sync.Mutex
	out   io.Writer // 协议输出（默认 os.Stdout；测试注入）

	seq atomic.Int64

	// M4 E 段扩展（文档外扩展，PROBLEMS 登记）：多路响应分派。此前
	// waitFor 丢弃不匹配 id 的响应（单线程串行模型）；conversion 批量
	// 并发调用（多 goroutine 各等各的 id）会互相丢帧死等。改为按 id
	// 分派给全部 waiter：同一 id 最多一个 waiter（seq 唯一保证），
	// 响应到达即唤醒对应等待方，无 waiter 时丢弃。
	waitMu  sync.Mutex
	waiters map[int64][]chan *envelope
}

// Channel 是插件侧的通信句柄（§11.4）。
type Channel struct {
	r  *runner
	ch chan *envelope // 响应投递队列（按 seq 对应）
}

// Main 启动 SDK 主循环（§11.4）：接管 stdout、握手、读循环、
// ping/shutdown 快路径、业务 handler 投 worker。阻塞至退出。
func Main(handlers map[string]Handler, opts MainOpts) {
	// §11.1-1：Go 侧第一行把标准 log 改道 stderr（stdout 专属协议流）。
	log.SetOutput(os.Stderr)
	runWithHandlers(handlers, opts)
}

// Run 启动型插件入口（无 handler 注册，纯业务主循环，§11.4）。
func Run(ctx context.Context, pluginDir string, main func(*Channel)) {
	_ = ctx
	_ = pluginDir
	r := newRunner(nil, MainOpts{})
	r.handshake()
	done := make(chan struct{})
	go func() {
		r.readLoop()
		close(done)
	}()
	if main != nil {
		main(r.ch)
	}
	<-done
}

// newRunner 构造运行时（读循环/发送器/响应队列装配）。
func newRunner(handlers map[string]Handler, opts MainOpts) *runner {
	r := &runner{
		handlers: handlers,
		opts:     opts,
		in:       os.Stdin,
		out:      os.Stdout,
		waiters:  map[int64][]chan *envelope{},
	}
	ch := &Channel{ch: make(chan *envelope, 64)}
	ch.r = r
	r.ch = ch
	return r
}

// runWithHandlers 是统一主循环：测试钩子 → 握手 → OnReady → 读循环。
func runWithHandlers(handlers map[string]Handler, opts MainOpts) {
	r := newRunner(handlers, opts)

	// 测试钩子（§14.2）：坏帧注入必须在握手之前。
	if opts.Contaminate != "" {
		fmt.Fprintln(os.Stdout, opts.Contaminate)
	}
	if opts.Oversize {
		os.Stdout.Write(make([]byte, 9*1024*1024))
		os.Stdout.Write([]byte("\n"))
	}
	if !opts.Silent {
		r.handshake()
	}
	if opts.CrashAfterHandshake {
		os.Exit(1)
	}
	// 读循环先行：OnReady 里的 gate 请求/busy 声明需要读循环收取响应。
	done := make(chan struct{})
	go func() {
		r.readLoop()
		close(done)
	}()
	if opts.OnReady != nil {
		opts.OnReady(r.ch)
	}
	<-done
}

// handshake 发送 §5.3 握手帧（token 来自 OCT_CHANNEL_TOKEN）。
func (r *runner) handshake() {
	token := os.Getenv("OCT_CHANNEL_TOKEN")
	if r.opts.WrongToken {
		token = strings.Repeat("0", 48)
	}
	r.send(map[string]any{
		"jsonrpc": "2.0",
		"method":  "$/handshake",
		"params": map[string]any{
			"protocolVersion": 2,
			"token":           token,
			"capabilities":    []string{},
		},
	})
}

// readLoop 读 stdin 循环：ping/shutdown 快路径直接应答，
// 业务方法投 worker goroutine（§11.1-2/3）；响应帧投递等待队列。
func (r *runner) readLoop() {
	in := bufio.NewReader(r.in)
	for {
		line, err := in.ReadBytes('\n')
		if err != nil {
			return
		}
		var env envelope
		if json.Unmarshal(line, &env) != nil {
			continue
		}
		if env.Method == "" {
			// 响应/错误帧（§5.1：有 id 无 method）→ 优先按 id 分派给
			// 并发等待方（M4 E 段多路分派）；无等待方投递等待队列。
			var id int64
			if json.Unmarshal(env.ID, &id) == nil {
				r.waitMu.Lock()
				ws := r.waiters[id]
				if len(ws) > 0 {
					r.waiters[id] = nil
					r.waitMu.Unlock()
					for _, w := range ws {
						select {
						case w <- &env:
						default:
						}
					}
					continue
				}
				r.waitMu.Unlock()
			}
			select {
			case r.ch.ch <- &env:
			default:
				// 队列满：无等待方，丢弃（多路分派下仅字符串 id 等
				// 非并发场景走此路径）。
			}
			continue
		}
		switch env.Method {
		case "ping":
			if !r.opts.DisablePing {
				r.respond(env.ID, map[string]any{"pong": true})
			}
		case "shutdown":
			r.respond(env.ID, map[string]any{})
			return
		case "$/stream.announce":
			// 数据面开流通知（§3.5）：SDK 自动连管道 → 应答 → OnStream
			// 回调。连接失败应答错误（内核侧关流）。
			var a struct {
				StreamID      string `json:"streamId"`
				PipeName      string `json:"pipeName"`
				Kind          string `json:"kind"`
				MaxFrameBytes int64  `json:"maxFrameBytes"`
			}
			if json.Unmarshal(env.Params, &a) != nil {
				r.respondErr(env.ID, -32602, "announce 参数非法")
				continue
			}
			conn, err := dialStream(a.PipeName)
			if err != nil {
				r.respondErr(env.ID, -32603, "数据面连接失败: "+err.Error())
				continue
			}
			r.respond(env.ID, map[string]any{"ok": true})
			if r.opts.OnStream != nil {
				go r.opts.OnStream(&Stream{
					ID:            a.StreamID,
					Kind:          a.Kind,
					PipeName:      a.PipeName,
					MaxFrameBytes: a.MaxFrameBytes,
					conn:          conn,
				})
			}
		default:
			h := r.handlers[env.Method]
			if h == nil {
				r.respondErr(env.ID, -32601, "method not found: "+env.Method)
				continue
			}
			// 业务 handler 投 worker（长任务不阻塞读循环，§11.1-3）。
			go func(env envelope) {
				res, err := h(env.Params, r.ch)
				if err != nil {
					var ee *Error
					if errors.As(err, &ee) {
						r.respondSdkErr(env.ID, ee)
						return
					}
					r.respondErr(env.ID, -32603, err.Error())
					return
				}
				r.respond(env.ID, res)
			}(env)
		}
	}
}

// send 写一行 JSON（§5.1 NDJSON；写锁串行化，§11.1-4/§5.2-9）。
func (r *runner) send(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	r.outMu.Lock()
	defer r.outMu.Unlock()
	_, err = r.out.Write(append(b, '\n'))
	return err
}

// respond 成功帧（§5.1：id 原样回显）。
func (r *runner) respond(id json.RawMessage, result any) {
	_ = r.send(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

// respondErr 错误帧（§5.8：面向用户的错误 MUST 带 diag——*Error.Data.Diag
// 存在时进 error.data，M4 C 段扩展）。
func (r *runner) respondErr(id json.RawMessage, code int, msg string) {
	_ = r.send(map[string]any{
		"jsonrpc": "2.0", "id": id,
		"error": map[string]any{"code": code, "message": msg},
	})
}

// respondSdkErr 错误帧（SDK *Error：携带 data.diag，§5.8 单源）。
func (r *runner) respondSdkErr(id json.RawMessage, ee *Error) {
	obj := map[string]any{"code": ee.Code, "message": ee.Message}
	if ee.Data != nil && ee.Data.Diag != "" {
		obj["data"] = map[string]any{"diag": ee.Data.Diag}
	}
	_ = r.send(map[string]any{"jsonrpc": "2.0", "id": id, "error": obj})
}

// waitFor 等待指定 id 的响应（M4 E 段起多路分派：每个 waiter 只收
// 自己 id 的帧，并发调用互不丢帧）。
func (ch *Channel) waitFor(ctx context.Context, id int64) (*envelope, error) {
	r := ch.r
	my := make(chan *envelope, 1)
	r.waitMu.Lock()
	r.waiters[id] = append(r.waiters[id], my)
	r.waitMu.Unlock()
	defer func() {
		r.waitMu.Lock()
		delete(r.waiters, id)
		r.waitMu.Unlock()
	}()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case env := <-my:
		return env, nil
	}
}

// Call 跨插件调用 registry.call name 模式（§11.4）。
func (ch *Channel) Call(ctx context.Context, target string, params any) (any, error) {
	r := ch.r
	id := r.seq.Add(1)
	if err := r.send(map[string]any{
		"jsonrpc": "2.0", "id": id, "method": "registry.call",
		"params": map[string]any{"name": target, "params": params},
	}); err != nil {
		return nil, err
	}
	env, err := ch.waitFor(ctx, id)
	if err != nil {
		return nil, err
	}
	if env.Error != nil {
		// M4 E 段扩展：错误帧 data.diag 透出（§5.8 单源——调用方按 diag
		// 判断降级触发条件等；此前只带 code/message，diag 丢失）。
		var diag string
		var ed struct {
			Diag string `json:"diag"`
		}
		if json.Unmarshal(env.Error.Data, &ed) == nil {
			diag = ed.Diag
		}
		return nil, &Error{Code: env.Error.Code, Message: env.Error.Message, Data: &ErrorData{Diag: diag}}
	}
	var out any
	if err := json.Unmarshal(env.Result, &out); err != nil {
		return nil, err
	}
	// §5.6：registry.call 响应 = {result: 被调方返回值}——SDK 解包 result
	// 字段，调用方直接拿到 provider 返回值（M4 E 段口径，PROBLEMS 登记）。
	if m, ok := out.(map[string]any); ok {
		if inner, has := m["result"]; has {
			return inner, nil
		}
	}
	return out, nil
}

// CallGraph 跨插件多跳编排 registry.call graph:"shortest"（§10.1，
// M4 E 段扩展：conversion 编排器批量转换入口）。params 原样传递给
// 每一跳（M3 B 段拍板口径）；返回内核完整响应 {result,path,cached}
// （result = 最后一跳返回值；编排层消费 path/cached 标注）。
func (ch *Channel) CallGraph(ctx context.Context, from, to string, params any, timeoutMs int64) (any, error) {
	r := ch.r
	id := r.seq.Add(1)
	frame := map[string]any{
		"jsonrpc": "2.0", "id": id, "method": "registry.call",
		"params": map[string]any{
			"graph": "shortest", "from": from, "to": to, "params": params,
		},
	}
	if timeoutMs > 0 {
		frame["params"].(map[string]any)["timeoutMs"] = timeoutMs
	}
	if err := r.send(frame); err != nil {
		return nil, err
	}
	env, err := ch.waitFor(ctx, id)
	if err != nil {
		return nil, err
	}
	if env.Error != nil {
		var diag string
		var ed struct {
			Diag string `json:"diag"`
		}
		if json.Unmarshal(env.Error.Data, &ed) == nil {
			diag = ed.Diag
		}
		return nil, &Error{Code: env.Error.Code, Message: env.Error.Message, Data: &ErrorData{Diag: diag}}
	}
	var out any
	if err := json.Unmarshal(env.Result, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// CallKernel 通用内核请求（M4 E 段扩展，文档外扩展 PROBLEMS 登记）：
// conversion/gateway 等编排类插件调 registry.graph.*/registry.capabilities.
// list 等视图方法（插件面开放集见内核 registry_plugin.go）。错误帧带
// data.diag（§5.8 单源）。
func (ch *Channel) CallKernel(ctx context.Context, method string, params any) (any, error) {
	r := ch.r
	id := r.seq.Add(1)
	if err := r.send(map[string]any{
		"jsonrpc": "2.0", "id": id, "method": method, "params": params,
	}); err != nil {
		return nil, err
	}
	env, err := ch.waitFor(ctx, id)
	if err != nil {
		return nil, err
	}
	if env.Error != nil {
		var diag string
		var ed struct {
			Diag string `json:"diag"`
		}
		if json.Unmarshal(env.Error.Data, &ed) == nil {
			diag = ed.Diag
		}
		return nil, &Error{Code: env.Error.Code, Message: env.Error.Message, Data: &ErrorData{Diag: diag}}
	}
	var out any
	if err := json.Unmarshal(env.Result, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// Emit 广播自定义事件（event.emit，§5.7）。
func (ch *Channel) Emit(event string, data any) error {
	r := ch.r
	id := r.seq.Add(1)
	if err := r.send(map[string]any{
		"jsonrpc": "2.0", "id": id, "method": "event.emit",
		"params": map[string]any{"type": event, "data": data},
	}); err != nil {
		return err
	}
	_, err := ch.waitFor(context.Background(), id)
	return err
}

// OpenStream 插件主动开流（$/stream.open 插件面，M4 C 段扩展：大文件产物
// 写侧）。返回插件侧流（A 端已连）与宿主连接名 hostPipe（B 端，插件经
// 业务响应转告宿主——宿主连 B 收帧）。
func (ch *Channel) OpenStream(ctx context.Context, kind string) (st *Stream, hostPipe string, err error) {
	r := ch.r
	id := r.seq.Add(1)
	if err := r.send(map[string]any{
		"jsonrpc": "2.0", "id": id, "method": "$/stream.open", "params": map[string]any{"kind": kind},
	}); err != nil {
		return nil, "", err
	}
	env, err := ch.waitFor(ctx, id)
	if err != nil {
		return nil, "", err
	}
	if env.Error != nil {
		return nil, "", &Error{Code: env.Error.Code, Message: env.Error.Message}
	}
	var out struct {
		StreamID      string `json:"streamId"`
		PipeName      string `json:"pipeName"`
		HostPipe      string `json:"hostPipe"`
		MaxFrameBytes int64  `json:"maxFrameBytes"`
	}
	if err := json.Unmarshal(env.Result, &out); err != nil {
		return nil, "", err
	}
	conn, err := dialStream(out.PipeName)
	if err != nil {
		return nil, "", fmt.Errorf("dial pipeName=%q: %w", out.PipeName, err)
	}
	return &Stream{
		ID:            out.StreamID,
		Kind:          kind,
		PipeName:      out.PipeName,
		MaxFrameBytes: out.MaxFrameBytes,
		conn:          conn,
	}, out.HostPipe, nil
}

// Busy 声明 busy（sdk.busy，§6.5）；返回 release 用于退出 busy。
func (ch *Channel) Busy(ctx context.Context, max time.Duration) (release func(), err error) {
	r := ch.r
	id := r.seq.Add(1)
	if err := r.send(map[string]any{
		"jsonrpc": "2.0", "id": id, "method": "sdk.busy",
		"params": map[string]any{"maxBusyMs": max.Milliseconds()},
	}); err != nil {
		return nil, err
	}
	if _, err := ch.waitFor(ctx, id); err != nil {
		return nil, err
	}
	var released atomic.Bool
	return func() {
		if released.Swap(true) {
			return
		}
		rid := r.seq.Add(1)
		_ = r.send(map[string]any{
			"jsonrpc": "2.0", "id": rid, "method": "sdk.busy",
			"params": map[string]any{"maxBusyMs": 0},
		})
		_, _ = ch.waitFor(ctx, rid)
	}, nil
}

// HomeDir 返回 OCT_PLUGIN_HOME（只读插件目录，§5.5）。
func (ch *Channel) HomeDir() string { return envOr("OCT_PLUGIN_HOME", ".") }

// DataDir 返回 OCT_PLUGIN_DATA（可写数据目录，§5.5）。
func (ch *Channel) DataDir() string { return envOr("OCT_PLUGIN_DATA", ".") }

// CacheDir 返回 OCT_PLUGIN_CACHE（缓存目录，§5.5；未注入时回退 data/cache）。
func (ch *Channel) CacheDir() string {
	if v := os.Getenv("OCT_PLUGIN_CACHE"); v != "" {
		return v
	}
	return filepath.Join(ch.DataDir(), "cache")
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// Gate 返回内核 gate 客户端（§13.2 权限接线）。
func (ch *Channel) Gate() *GateClient { return &GateClient{ch: ch} }

// GateClient 是 gate.* 的客户端封装（§11.4）。
type GateClient struct{ ch *Channel }

// ReadFile 读文件（gate.file_read，§13.2 强制 Check file_read）。
func (g *GateClient) ReadFile(ctx context.Context, path string) (content string, err error) {
	res, e := g.request(ctx, "gate.file_read", map[string]any{"path": path})
	if e != nil {
		return "", e
	}
	var out struct {
		Content string `json:"content"`
	}
	if err := json.Unmarshal(res, &out); err != nil {
		return "", err
	}
	return out.Content, nil
}

// ReadFileBytes 二进制读（gate.file_read encoding=base64，M4 C 段扩展：
// 文本 string 通道会破坏非 UTF-8 字节，≤256KB 二进制经 base64 无损）。
func (g *GateClient) ReadFileBytes(ctx context.Context, path string) ([]byte, error) {
	res, e := g.request(ctx, "gate.file_read", map[string]any{"path": path, "encoding": "base64"})
	if e != nil {
		return nil, e
	}
	var out struct {
		Content string `json:"content"`
	}
	if err := json.Unmarshal(res, &out); err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(out.Content)
}

// WriteFile 写文件（gate.file_write，§13.2 强制 Check file_write）。
func (g *GateClient) WriteFile(ctx context.Context, path, content string) error {
	_, err := g.request(ctx, "gate.file_write", map[string]any{"path": path, "content": content})
	return err
}

// WriteFileBytes 二进制写（gate.file_write encoding=base64，M4 C 段扩展）。
func (g *GateClient) WriteFileBytes(ctx context.Context, path string, data []byte) error {
	_, err := g.request(ctx, "gate.file_write", map[string]any{
		"path": path, "content": base64.StdEncoding.EncodeToString(data), "encoding": "base64",
	})
	return err
}

// FileExists 判存在（gate.file_exists，§13.2 同样 Check file_read）。
func (g *GateClient) FileExists(ctx context.Context, path string) (bool, error) {
	res, err := g.request(ctx, "gate.file_exists", map[string]any{"path": path})
	if err != nil {
		return false, err
	}
	var out struct {
		Exists bool `json:"exists"`
	}
	if err := json.Unmarshal(res, &out); err != nil {
		return false, err
	}
	return out.Exists, nil
}

// Exec 执行命令（gate.execute_command，§13.2 不经 shell）。
func (g *GateClient) Exec(ctx context.Context, argv []string, timeoutMs int64) (any, error) {
	// 内核契约（§13.2 runProcGate）：{command,args,timeout_ms}，不经 shell。
	// argv[0] 为可执行名（内核按 PATH 查找），其余为参数。
	if len(argv) == 0 {
		return nil, &Error{Code: -32602, Message: "argv 不能为空（§13.2 不经 shell）",
			Data: &ErrorData{Diag: "E_INVALID_PARAMS"}}
	}
	params := map[string]any{"command": argv[0], "args": argv[1:]}
	if timeoutMs > 0 {
		params["timeout_ms"] = timeoutMs
	}
	return g.request(ctx, "gate.execute_command", params)
}

// NetRequest 联网（gate.net_request，§13.2 唯一联网通道）。
func (g *GateClient) NetRequest(ctx context.Context, params map[string]any) (any, error) {
	return g.request(ctx, "gate.net_request", params)
}

// ModelEnsure 确保模型就绪（gate.model_ensure，§13.2）。
func (g *GateClient) ModelEnsure(ctx context.Context, params map[string]any) (any, error) {
	return g.request(ctx, "gate.model_ensure", params)
}

// ModelAcquire 经 gate.model_acquire 获取模型（§9.5），返回内核解析后的
// 模型文件绝对路径（M4 D 段起响应带 path；进程内推理插件据此读权重）。
func (g *GateClient) ModelAcquire(ctx context.Context, modelID string) (path string, err error) {
	raw, err := g.request(ctx, "gate.model_acquire", map[string]any{"modelId": modelID})
	if err != nil {
		return "", err
	}
	var resp struct {
		State string `json:"state"`
		Path  string `json:"path"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return "", err
	}
	if resp.State != "ready" {
		return "", fmt.Errorf("模型 %s 未就绪: %s", modelID, resp.State)
	}
	if resp.Path == "" {
		return "", fmt.Errorf("gate.model_acquire 未返回模型路径（内核需 M4 D 段+）")
	}
	return resp.Path, nil
}

// ModelRelease 经 gate.model_release 释放模型引用（§9.5 用后即还）。
func (g *GateClient) ModelRelease(ctx context.Context, modelID string) error {
	_, err := g.request(ctx, "gate.model_release", map[string]any{"modelId": modelID})
	return err
}

// Spawn 派生子进程（gate.spawn，§13.2 进程由内核代生纳入 Job 树）。
func (g *GateClient) Spawn(ctx context.Context, params map[string]any) (any, error) {
	return g.request(ctx, "gate.spawn", params)
}

// request 发 gate 请求并返回 result；error 帧转 *Error。
func (g *GateClient) request(ctx context.Context, method string, params map[string]any) (json.RawMessage, error) {
	r := g.ch.r
	id := r.seq.Add(1)
	if err := r.send(map[string]any{
		"jsonrpc": "2.0", "id": id, "method": method, "params": params,
	}); err != nil {
		return nil, err
	}
	env, err := g.ch.waitFor(ctx, id)
	if err != nil {
		return nil, err
	}
	if env.Error != nil {
		var diag string
		var ed struct {
			Diag string `json:"diag"`
		}
		if json.Unmarshal(env.Error.Data, &ed) == nil {
			diag = ed.Diag
		}
		return nil, &Error{Code: env.Error.Code, Message: env.Error.Message, Data: &ErrorData{Diag: diag}}
	}
	return env.Result, nil
}
