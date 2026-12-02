// Package transport 实现 §5.3 握手时序与 §5.2 stdout 所有权判定
// （NDJSON 会话：超长行截断丢弃、非法 JSON 判污染、ping/shutdown 路由）。
//
// 计时责任在 lifecycle（startDeadline → evTimeout）；本包只判定帧语义。
package transport

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sync"
	"sync/atomic"

	"superware/kernel/internal/errs"
	"superware/kernel/internal/validate"
	"superware/kernel/pkg/protocol"
)

// Sink 是会话事件回调（由 lifecycle.Manager 实现）。
// 命名注意：握手回调为 OnSessionHandshake（fsm.Handler 已占用 OnHandshake）。
type Sink interface {
	// OnSessionHandshake 握手成功（§5.3；capabilities 原样透传，未知位由调用方忽略）。
	OnSessionHandshake(caps []string)
	// OnHandshakeRejected 握手被拒（token/版本不符，§5.3）→ 终止 + 记安全事件。
	OnHandshakeRejected(reason string)
	// OnPluginRequest 插件→内核请求（sdk.busy/event.emit/gate.*，§5.6.2）。
	// 实现方通过 session.Respond 写响应。
	OnPluginRequest(id json.RawMessage, method string, params json.RawMessage)
	// OnNotification 插件发来的通知（如 event 类，§5.7）。
	OnNotification(method string, params json.RawMessage)
	// OnContaminated stdout 混入非 JSON（§5.2-8）→ 立即终止，回显前 200 字节。
	OnContaminated(snippet string)
	// OnLineOversize 超长行截断丢弃（§5.2-7，warn，不终止读循环）。
	OnLineOversize()
	// OnActivity 活性证据（§6.3：任何成功读到的协议行都算活性证据）。
	OnActivity()
	// OnExit 读循环结束（EOF/进程退出）。
	OnExit()
}

// CallResult 是内核→插件同步调用的结果（§5.6.2 ping/shutdown/<functions[].method>）。
type CallResult struct {
	Result json.RawMessage    // 成功结果
	Err    *protocol.RPCError // 插件回的错误帧
}

type pending struct {
	ch chan CallResult
}

// Session 管理内核侧的一条插件 stdio 会话。
// 写方向（内核→插件 stdin）加锁串行化，防半帧交错（§5.2-9 的内核侧对称要求）。
type Session struct {
	id    string
	token string // 期望的握手 token（24B hex，§2.4/§5.3）
	in    *bufio.Reader
	out   io.Writer
	sink  Sink

	maxLine int64 // §5.2-7 行上限（manifest limits.stdout_line_bytes，默认 8MB）

	outMu      sync.Mutex
	mu         sync.Mutex
	handshaken bool
	caps       []string
	inflight   map[string]*pending

	closed    chan struct{}
	closeOnce sync.Once
	seq       atomic.Int64 // 内核→插件请求 id 自增
}

// NewSession 创建会话（r = 插件 stdout，w = 插件 stdin）。
func NewSession(id, token string, r io.Reader, w io.Writer, sink Sink) *Session {
	return &Session{
		id:       id,
		token:    token,
		in:       bufio.NewReaderSize(r, 64*1024),
		out:      w,
		sink:     sink,
		maxLine:  protocol.DefaultMaxLineBytes,
		inflight: map[string]*pending{},
		closed:   make(chan struct{}),
	}
}

// SetMaxLine 覆盖行上限（manifest limits.stdout_line_bytes，§5.2-7 硬上限 8MB）。
func (s *Session) SetMaxLine(n int64) {
	if n > 0 && n <= protocol.DefaultMaxLineBytes {
		s.maxLine = n
	}
}

// Start 启动读循环（每个会话只调一次）。
func (s *Session) Start() {
	go s.readLoop()
}

// Close 停止读循环（幂等）。out 不关闭（由 manager 关闭进程侧）。
func (s *Session) Close() {
	s.closeOnce.Do(func() { close(s.closed) })
}

// Handshaken 是否已完成握手（§5.3）。
func (s *Session) Handshaken() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.handshaken
}

// Caps 返回握手声明的 capabilities（§5.3：内核按交集启用，未知位忽略）。
func (s *Session) Caps() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.caps...)
}

// readLoop 读插件 stdout 直到 EOF/污染/关闭（§5.2/§5.3）。
func (s *Session) readLoop() {
	defer s.sink.OnExit()
	for {
		line, err := protocol.ReadLine(s.in, s.maxLine)
		if err == protocol.ErrLineTooLong {
			s.sink.OnLineOversize()
			continue // 截断丢弃 + warn，不终止（§5.2-7）
		}
		if err != nil {
			return // EOF / IO 错误 → 读循环结束
		}
		env, err := protocol.DecodeEnvelope(line)
		if err != nil {
			// §5.2-8：非法 JSON 行 → E_STDOUT_CONTAMINATED，回显前 200 字节，
			// 内核终止该插件（不静默丢弃）。
			s.sink.OnContaminated(snippet(line, 200))
			return
		}
		if !s.Handshaken() {
			if err := s.checkHandshake(env, line); err != nil {
				s.sink.OnHandshakeRejected(err.Error())
				return
			}
			s.sink.OnActivity()
			continue
		}
		kind, err := protocol.Classify(env)
		if err != nil {
			// 合法 JSON 但信封违规（缺 jsonrpc/缺 id 等）：协议违规，同污染处理
			// （§5.6.1 帧信封统一含 jsonrpc:"2.0"）。
			s.sink.OnContaminated(snippet(line, 200))
			return
		}
		s.sink.OnActivity() // §6.3：任何成功读到的协议行都算活性证据
		switch kind {
		case protocol.KindRequest:
			s.routePluginRequest(env)
		case protocol.KindResponse:
			s.deliver(env.ID, CallResult{Result: env.Result})
		case protocol.KindError:
			s.deliver(env.ID, CallResult{Err: env.Error})
		case protocol.KindNotification:
			s.sink.OnNotification(env.Method, env.Params)
		}
	}
}

// checkHandshake 校验首帧（§5.3：必须 $/handshake 通知，token/protocolVersion 校验）。
func (s *Session) checkHandshake(env *protocol.Envelope, _ []byte) error {
	if env.Method != "$/handshake" {
		return fmt.Errorf("首帧不是 $/handshake（got %q）", env.Method)
	}
	var hp struct {
		ProtocolVersion int      `json:"protocolVersion"`
		Token           string   `json:"token"`
		Capabilities    []string `json:"capabilities"`
	}
	if err := json.Unmarshal(env.Params, &hp); err != nil {
		return fmt.Errorf("握手 params 解析失败: %v", err)
	}
	if hp.Token != s.token {
		return fmt.Errorf("握手 token 不符（§5.3）")
	}
	if hp.ProtocolVersion != 2 {
		return fmt.Errorf("protocolVersion %d 不支持（§5.3 仅支持 2）", hp.ProtocolVersion)
	}
	s.mu.Lock()
	s.handshaken = true
	s.caps = append([]string(nil), hp.Capabilities...)
	s.mu.Unlock()
	s.sink.OnSessionHandshake(hp.Capabilities)
	return nil
}

// routePluginRequest 处理插件→内核请求（§5.6.2 方向判定）。
// 参数 JSON Schema 校验与宿主方向统一（§5.6 MUST，M1 P7）。
func (s *Session) routePluginRequest(env *protocol.Envelope) {
	info, ok := protocol.MethodMeta[env.Method]
	if !ok || !info.Allows(protocol.DirectionPluginToKernel) {
		// 未知方法或方向不符：-32601（§5.8）。Allows 支持 M4 C 段双方向
		// 扩展（$/stream.open 插件面，见 PROBLEMS）。
		_ = s.Respond(env.ID, nil, errs.MethodNotFound(env.Method))
		return
	}
	if e := validate.ValidateParams(env.Method, env.Params); e != nil {
		_ = s.Respond(env.ID, nil, e)
		return
	}
	s.sink.OnPluginRequest(env.ID, env.Method, env.Params)
}

// deliver 将响应交给在途调用（id 匹配；无匹配则忽略，§5.1 原样回显语义）。
func (s *Session) deliver(id json.RawMessage, res CallResult) {
	s.mu.Lock()
	p, ok := s.inflight[string(id)]
	if ok {
		delete(s.inflight, string(id))
	}
	s.mu.Unlock()
	if ok {
		select {
		case p.ch <- res:
		case <-s.closed:
		}
	}
}

// nextID 生成内核→插件请求 id（§5.1：id 由调用方生成，字符串或数字皆可）。
func (s *Session) nextID() json.RawMessage {
	n := s.seq.Add(1)
	return json.RawMessage(fmt.Sprintf(`%d`, n))
}

// Call 发送内核→插件请求并同步等待响应（§5.6.2 ping/shutdown/<functions[].method>）。
// ctx 超时返回 errs.Timeout 语义错误（调用方转换）。
func (s *Session) Call(ctx context.Context, method string, params any) (CallResult, error) {
	id := s.nextID()
	p := &pending{ch: make(chan CallResult, 1)}
	s.mu.Lock()
	s.inflight[string(id)] = p
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.inflight, string(id))
		s.mu.Unlock()
	}()
	req := protocol.Request{
		JSONRPC: protocol.JSONRPCVersion,
		ID:      id,
		Method:  method,
	}
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return CallResult{}, err
		}
		req.Params = b
	}
	if err := s.writeFrame(req); err != nil {
		return CallResult{}, fmt.Errorf("transport: 写插件 stdin: %w", err)
	}
	select {
	case res := <-p.ch:
		return res, nil
	case <-ctx.Done():
		return CallResult{}, ctx.Err()
	case <-s.closed:
		return CallResult{}, fmt.Errorf("transport: 会话已关闭")
	}
}

// Respond 响应插件→内核请求（WriteResponse/WriteError 的合体）。
func (s *Session) Respond(id json.RawMessage, result any, e *errs.Error) error {
	if e != nil {
		return s.writeFrame(e.JSONRPC(id))
	}
	frame := protocol.Response{JSONRPC: protocol.JSONRPCVersion, ID: id}
	if result != nil {
		b, err := json.Marshal(result)
		if err != nil {
			return err
		}
		frame.Result = b
	} else {
		frame.Result = json.RawMessage(`{}`)
	}
	return s.writeFrame(frame)
}

// Notify 发送通知帧（内核→插件，无 id 无响应，§5.1）。
func (s *Session) Notify(method string, params any) error {
	frame := protocol.Notification{JSONRPC: protocol.JSONRPCVersion, Method: method}
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return err
		}
		frame.Params = b
	}
	return s.writeFrame(frame)
}

// writeFrame 写一行（加锁串行化，防半帧交错，§5.2-9 内核侧对称）。
func (s *Session) writeFrame(v any) error {
	s.outMu.Lock()
	defer s.outMu.Unlock()
	return protocol.WriteFrame(s.out, v)
}

// snippet 截取前 n 字节（§5.2-8：错误里回显原始行前 200 字节）。
func snippet(b []byte, n int) string {
	if len(b) > n {
		b = b[:n]
	}
	return string(b)
}
