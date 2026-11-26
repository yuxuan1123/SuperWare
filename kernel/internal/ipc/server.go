// Package ipc 实现 §5.4 内核启动与宿主连接：auth 行（内核 stdout 唯一输出）、
// 127.0.0.1:0 随机端口、kernel.hello 首帧校验、M0 方法面分发、事件广播。
//
// 文档外扩展：M0 用裸 TCP NDJSON（一行一帧）；WS upgrade 与静态服务（§6.9）
// 随 M2 宿主联调落地（见 docs/PROBLEMS.md）。M0 方法面：kernel.ping /
// kernel.version / plugin.list / plugin.start / plugin.stop / plugin.call；
// 其余方法统一 -32601（§5.8）。路由层参数 JSON Schema 校验（§5.6 MUST）M1 接入
// schema 校验器补全，M0 对已实现方法做手工必填校验（见 PROBLEMS.md）。
package ipc

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"sync"
	"time"

	"superware/kernel/internal/config"
	"superware/kernel/internal/errs"
	"superware/kernel/internal/lifecycle"
	"superware/kernel/internal/logx"
	"superware/kernel/pkg/protocol"
)

// helloTimeout 是宿主 kernel.hello 首帧超时（§5.4：宿主 60s 超时；内核侧同步约束）。
const helloTimeout = 60 * time.Second

// Server 是宿主连接服务（§5.4）。
type Server struct {
	token string
	mgr   *lifecycle.Manager
	log   *logx.Logger

	ln   net.Listener
	port int

	evCh chan protocol.EventParams // 事件广播队列

	hostMu   sync.Mutex
	hostConn net.Conn // 事件广播目标（宿主唯一，§5.4）
	hostSet  bool

	writeMu sync.Mutex
}

// New 创建服务。
func New(token string, mgr *lifecycle.Manager, log *logx.Logger) *Server {
	return &Server{
		token: token,
		mgr:   mgr,
		log:   log,
		evCh:  make(chan protocol.EventParams, 256),
	}
}

// SetManager 装配后注入生命周期管理器（app 装配顺序：ipc 先建、manager 后建）。
func (s *Server) SetManager(mgr *lifecycle.Manager) {
	s.mgr = mgr
}

// Listen 随机端口监听（§5.4：net.Listen("tcp","127.0.0.1:0")，MUST NOT 端口账本）。
func (s *Server) Listen() error {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("ipc: 监听失败: %w", err)
	}
	s.ln = ln
	s.port = ln.Addr().(*net.TCPAddr).Port
	return nil
}

// AuthLine 返回 stdout 唯一输出（§5.4/§6.1 ⑨）。
func (s *Server) AuthLine() string {
	b, _ := json.Marshal(map[string]any{
		"auth": map[string]any{"port": s.port, "token": s.token},
	})
	return string(b)
}

// Broadcast 投递事件广播（非阻塞；队列满丢弃并告警——事件流可重建，§6.8）。
func (s *Server) Broadcast(ep protocol.EventParams) {
	select {
	case s.evCh <- ep:
	default:
		s.log.Warnf("事件广播队列满，丢弃 %s/%s", ep.Source, ep.Type)
	}
}

// Serve 运行 accept 循环与广播循环（阻塞至 ctx 取消）。
func (s *Server) Serve(ctx context.Context) {
	go s.broadcastLoop(ctx)
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			select {
			case <-ctx.Done():
				return
			default:
				s.log.Warnf("ipc: accept: %v", err)
				continue
			}
		}
		go s.handleConn(ctx, conn)
	}
}

// broadcastLoop 将事件帧写给宿主连接（§5.7 事件帧格式）。
func (s *Server) broadcastLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case ep := <-s.evCh:
			s.hostMu.Lock()
			conn := s.hostConn
			ok := s.hostSet
			s.hostMu.Unlock()
			if !ok || conn == nil {
				continue
			}
			frame := protocol.Notification{
				JSONRPC: protocol.JSONRPCVersion,
				Method:  "event",
				Params:  mustMarshal(protocol.EventParams{Source: ep.Source, Type: ep.Type, Data: ep.Data}),
			}
			s.writeMu.Lock()
			err := protocol.WriteFrame(conn, frame)
			s.writeMu.Unlock()
			if err != nil {
				s.log.Warnf("ipc: 广播失败: %v", err)
				s.clearHost(conn)
			}
		}
	}
}

// handleConn 处理一条宿主连接（§5.4：首帧必须 kernel.hello）。
func (s *Server) handleConn(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	r := bufio.NewReader(conn)
	_ = conn.SetReadDeadline(time.Now().Add(helloTimeout))
	line, err := protocol.ReadLine(r, protocol.DefaultMaxLineBytes)
	if err != nil {
		s.log.Warnf("ipc: 首帧读取失败: %v", err)
		return
	}
	env, err := protocol.DecodeEnvelope(line)
	if err != nil {
		s.log.WarnFields(map[string]any{"security": true}, "ipc: 首帧非 JSON，断连")
		return
	}
	if !s.checkHello(env) {
		s.log.WarnFields(map[string]any{"security": true}, "ipc: kernel.hello 校验失败，断连（§5.4）")
		return
	}
	s.log.Infof("宿主已连接（%s）", conn.RemoteAddr())
	s.setHost(conn)
	defer s.clearHost(conn)
	// 请求循环：仅宿主连接可调用 host-to-kernel 方法（§5.6）。
	for {
		_ = conn.SetReadDeadline(time.Time{}) // 长连接
		line, err := protocol.ReadLine(r, protocol.DefaultMaxLineBytes)
		if err != nil {
			return // EOF：宿主断开
		}
		env, err := protocol.DecodeEnvelope(line)
		if err != nil {
			// §5.2-8 语义同样适用于宿主信道：非法 JSON 直接断连（宿主是唯一客户端）。
			s.log.Warnf("ipc: 宿主发来非 JSON，断连")
			return
		}
		kind, err := protocol.Classify(env)
		if err != nil {
			s.log.Warnf("ipc: 宿主帧信封违规，断连")
			return
		}
		if kind != protocol.KindRequest {
			continue // 宿主不应发响应/通知；忽略
		}
		go s.dispatch(conn, env)
	}
}

// checkHello 校验 kernel.hello 首帧（§5.4：client=="octplugin-host" + token）。
func (s *Server) checkHello(env *protocol.Envelope) bool {
	if env.Method != "kernel.hello" {
		return false
	}
	var hp struct {
		Client string `json:"client"`
		Token  string `json:"token"`
	}
	if err := json.Unmarshal(env.Params, &hp); err != nil {
		return false
	}
	return hp.Client == "octplugin-host" && hp.Token == s.token
}

// dispatch 分发一个请求（M0 方法面，§5.6）。
func (s *Server) dispatch(conn net.Conn, env *protocol.Envelope) {
	resp, e := s.route(env)
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if e != nil {
		_ = protocol.WriteFrame(conn, e.JSONRPC(env.ID))
		return
	}
	_ = protocol.WriteFrame(conn, resp)
}

// route 路由方法（§5.6；未实现方法统一 -32601）。
func (s *Server) route(env *protocol.Envelope) (*protocol.Response, *errs.Error) {
	switch env.Method {
	case "kernel.ping":
		return respondOK(env.ID, map[string]bool{"pong": true}), nil
	case "kernel.version":
		return respondOK(env.ID, map[string]any{
			"version":         config.SemVer(), // §4.5 单源
			"protocolVersion": 2,
		}), nil
	case "plugin.list":
		return respondOK(env.ID, s.mgr.List()), nil
	case "plugin.start":
		id, ok := requirePluginID(env.Params)
		if !ok {
			return nil, errs.InvalidParams("plugin.start 需要 params.pluginId（§5.6）")
		}
		if e := s.mgr.Start(id); e != nil {
			return nil, e
		}
		return respondOK(env.ID, map[string]string{"state": "starting"}), nil
	case "plugin.stop":
		id, ok := requirePluginID(env.Params)
		if !ok {
			return nil, errs.InvalidParams("plugin.stop 需要 params.pluginId（§5.6）")
		}
		if e := s.mgr.Stop(id); e != nil {
			return nil, e
		}
		return respondOK(env.ID, map[string]string{"state": "draining"}), nil
	case "plugin.call":
		var pc struct {
			PluginID  string          `json:"pluginId"`
			Method    string          `json:"method"`
			Params    json.RawMessage `json:"params"`
			TimeoutMs int64           `json:"timeoutMs"`
		}
		if err := json.Unmarshal(env.Params, &pc); err != nil || pc.PluginID == "" || pc.Method == "" {
			return nil, errs.InvalidParams("plugin.call 需要 params.pluginId/method（§5.6）")
		}
		result, e := s.mgr.CallPlugin(pc.PluginID, pc.Method, pc.Params, pc.TimeoutMs)
		if e != nil {
			return nil, e
		}
		return respondOK(env.ID, json.RawMessage(result)), nil
	default:
		return nil, errs.MethodNotFound(env.Method)
	}
}

// respondOK 组成功帧。
func respondOK(id json.RawMessage, result any) *protocol.Response {
	b, err := json.Marshal(result)
	if err != nil {
		b = json.RawMessage(`{}`)
	}
	return &protocol.Response{JSONRPC: protocol.JSONRPCVersion, ID: id, Result: b}
}

// requirePluginID 提取 params.pluginId。
func requirePluginID(params json.RawMessage) (string, bool) {
	var p struct {
		PluginID string `json:"pluginId"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.PluginID == "" {
		return "", false
	}
	return p.PluginID, true
}

// setHost/clearHost 维护宿主唯一广播目标（§5.4：宿主唯一；新连接顶替旧连接）。
func (s *Server) setHost(conn net.Conn) {
	s.hostMu.Lock()
	defer s.hostMu.Unlock()
	s.hostConn = conn
	s.hostSet = true
}

func (s *Server) clearHost(conn net.Conn) {
	s.hostMu.Lock()
	defer s.hostMu.Unlock()
	if s.hostConn == conn {
		s.hostConn = nil
		s.hostSet = false
	}
}

// mustMarshal 序列化（内部数据保证合法，失败兜底空对象）。
func mustMarshal(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return b
}
