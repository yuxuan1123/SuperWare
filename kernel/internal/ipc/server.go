// Package ipc 实现 §5.4 内核启动与宿主连接：auth 行（内核 stdout 唯一输出）、
// 127.0.0.1:0 随机端口、kernel.hello 首帧校验、M0 方法面分发、事件广播。
//
// M2 A 段：宿主信道切回 WS（§3.6 ADR-3）——同一随机端口上 http.Server 承载
// /ws（token 查询参数 → 升级 → 会话）与 §6.9 静态服务（/res/*、/plugin/<id>/*、
// /favicon.ico）。帧语义（一行 JSON = 一条消息）不变；传输形态见 transport.go。
// 路由层参数 JSON Schema 校验（§5.6 MUST）M1 F 段接入。
package ipc

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"superware/kernel/internal/config"
	"superware/kernel/internal/errs"
	"superware/kernel/internal/lifecycle"
	"superware/kernel/internal/logx"
	"superware/kernel/internal/validate"
	"superware/kernel/pkg/protocol"
)

// helloTimeout 是宿主 kernel.hello 首帧超时（§5.4：宿主 60s 超时；内核侧同步约束）。
const helloTimeout = 60 * time.Second

// Server 是宿主连接服务（§5.4；M2 A 段起 WS + 静态服务同端口）。
type Server struct {
	token string
	root  string // 内核根目录（§6.9 静态服务基路径）
	mgr   *lifecycle.Manager
	log   *logx.Logger

	ln   net.Listener
	port int
	http *http.Server

	evCh chan protocol.EventParams // 事件广播队列

	hostMu   sync.Mutex
	hostConn frameConn // 事件广播目标（宿主唯一，§5.4）
	hostSet  bool

	writeMu sync.Mutex

	// hostPending 内核→宿主请求桥（M4 F 段，§13.2 OS 采集由宿主执行）：
	// 内核发请求帧给宿主连接、宿主响应帧按 id 投递回等待方。
	pendingMu   sync.Mutex
	hostPending map[int64]chan hostResult
	hostSeq     int64
}

// hostResult 是内核→宿主请求的响应结果（code=0 表示成功）。
type hostResult struct {
	result json.RawMessage
	code   int
	msg    string
}

// New 创建服务。root 用于 §6.9 静态服务（resources/ 与 plugins/<id>/ui/ 基路径）。
func New(token, root string, mgr *lifecycle.Manager, log *logx.Logger) *Server {
	return &Server{
		token:       token,
		root:        root,
		mgr:         mgr,
		log:         log,
		evCh:        make(chan protocol.EventParams, 256),
		hostPending: map[int64]chan hostResult{},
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

// Serve 运行 HTTP 服务（/ws 升级 + §6.9 静态服务）与广播循环（阻塞至 ctx 取消）。
func (s *Server) Serve(ctx context.Context) {
	go s.broadcastLoop(ctx)
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", s.wsHandler)
	mux.HandleFunc("/", s.staticHandler)
	s.http = &http.Server{Handler: mux}
	go func() {
		<-ctx.Done()
		_ = s.http.Close() // 立即断连（内核退出不再接受请求）
	}()
	// http.Server.Serve 复用已建 ln：端口不变（随机端口 MUST NOT 账本，§5.4）。
	if err := s.http.Serve(s.ln); err != nil && err != http.ErrServerClosed {
		s.log.Warnf("ipc: serve: %v", err)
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
func (s *Server) handleConn(ctx context.Context, conn frameConn) {
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(helloTimeout))
	line, err := conn.ReadFrame()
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
		line, err := conn.ReadFrame()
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
		switch kind {
		case protocol.KindRequest:
			go s.dispatch(conn, env)
		case protocol.KindResponse:
			s.deliverHost(env.ID, env.Result, nil)
		case protocol.KindError:
			s.deliverHost(env.ID, nil, env.Error)
		default:
			continue // 通知忽略
		}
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
func (s *Server) dispatch(conn frameConn, env *protocol.Envelope) {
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
// 参数 JSON Schema 校验统一在此入口（§5.6 MUST，M1 P7：schema 驱动，
// 取代 M0 各方法手工必填校验）。
func (s *Server) route(env *protocol.Envelope) (*protocol.Response, *errs.Error) {
	if e := validate.ValidateParams(env.Method, env.Params); e != nil {
		return nil, e
	}
	switch env.Method {
	case "kernel.ping":
		return respondOK(env.ID, map[string]bool{"pong": true}), nil
	case "kernel.stats":
		// §5.6 表：{plugins,running,crashes24h,memBytes}（M1 G 段 P8）。
		st := s.mgr.Stats()
		return respondOK(env.ID, st), nil
	case "kernel.version":
		return respondOK(env.ID, map[string]any{
			"version":         config.SemVer(), // §4.5 单源
			"protocolVersion": 2,
		}), nil
	case "plugin.list":
		return respondOK(env.ID, s.mgr.List()), nil
	case "plugin.start":
		var p struct {
			PluginID string `json:"pluginId"`
		}
		_ = json.Unmarshal(env.Params, &p) // schema 已保证 pluginId 存在
		if e := s.mgr.Start(p.PluginID); e != nil {
			return nil, e
		}
		return respondOK(env.ID, map[string]string{"state": "starting"}), nil
	case "plugin.stop":
		var p struct {
			PluginID string `json:"pluginId"`
		}
		_ = json.Unmarshal(env.Params, &p)
		if e := s.mgr.Stop(p.PluginID); e != nil {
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
		if err := json.Unmarshal(env.Params, &pc); err != nil {
			return nil, errs.InvalidParams("plugin.call 参数解析失败（§5.6）")
		}
		result, e := s.mgr.CallPlugin(pc.PluginID, pc.Method, pc.Params, pc.TimeoutMs)
		if e != nil {
			return nil, e
		}
		return respondOK(env.ID, json.RawMessage(result)), nil
	// ---- M3 B 段：转化域图（§10.1/§10.2）----
	case "registry.graph.nodes":
		return respondOK(env.ID, map[string]any{"nodes": s.mgr.GraphNodes()}), nil
	case "registry.graph.edges":
		return respondOK(env.ID, map[string]any{"edges": s.mgr.GraphEdges()}), nil
	case "registry.graph.path":
		var gp struct {
			From string `json:"from"`
			To   string `json:"to"`
		}
		_ = json.Unmarshal(env.Params, &gp)
		path := s.mgr.GraphPath(gp.From, gp.To)
		if !path.Found {
			return respondOK(env.ID, map[string]any{
				"hops": []any{}, "totalEstMs": 0, "inPlace": false, "found": false,
			}), nil
		}
		return respondOK(env.ID, map[string]any{
			"hops": path.Hops, "totalEstMs": path.TotalMs,
			"inPlace": path.InPlace, "found": true,
		}), nil
	case "registry.graph.reachable":
		var gr struct {
			From string `json:"from"`
		}
		_ = json.Unmarshal(env.Params, &gr)
		return respondOK(env.ID, map[string]any{
			"from": gr.From, "to": s.mgr.GraphReachable(gr.From),
		}), nil
	case "registry.call":
		// graph:"shortest" 多跳编排（§10.1，M3 B 段）；name 模式（functions
		// 注册表跨插件调用，§5.6，M4 E 段落地）。两者互斥：同时缺省
		// E_INVALID_PARAMS；同时给出按 name 优先（§5.6 name 是规格主体）。
		var rc struct {
			Name      string          `json:"name"`
			Params    json.RawMessage `json:"params"`
			TimeoutMs int64           `json:"timeoutMs"`
			Graph     string          `json:"graph"`
			From      string          `json:"from"`
			To        string          `json:"to"`
		}
		_ = json.Unmarshal(env.Params, &rc)
		if rc.Name != "" {
			result, e := s.mgr.CallFunc(rc.Name, rc.Params, rc.TimeoutMs)
			if e != nil {
				return nil, e
			}
			return respondOK(env.ID, map[string]any{"result": json.RawMessage(result)}), nil
		}
		if rc.Graph != "shortest" {
			return nil, errs.InvalidParams("registry.call 需 name 或 graph:\"shortest\"（§5.6/§10.1）")
		}
		if rc.From == "" || rc.To == "" {
			return nil, errs.InvalidParams("registry.call graph 模式需 from/to")
		}
		result, hops, cached, e := s.mgr.CallGraph(rc.From, rc.To, rc.Params, rc.TimeoutMs)
		if e != nil {
			return nil, e
		}
		return respondOK(env.ID, map[string]any{
			"result": json.RawMessage(result), "path": hops, "cached": cached,
		}), nil
	case "registry.models.list":
		// §5.6：模型条目全量视图（§9.5 聚合；C 段）。
		return respondOK(env.ID, s.mgr.ModelsList()), nil
	case "registry.models.pin":
		// §9.5 第一档：用户 pin，持久化 registry.json（C 段）。
		var mp struct {
			Capability string `json:"capability"`
			ModelID    string `json:"modelId"`
		}
		_ = json.Unmarshal(env.Params, &mp)
		if e := s.mgr.PinModel(mp.Capability, mp.ModelID); e != nil {
			return nil, e
		}
		return respondOK(env.ID, map[string]any{}), nil
	case "registry.models.acquire":
		// §5.6/§9.6：引用计数获取 + 能力信号量排队（宿主面超时固定预算，
		// PROBLEMS 已登记）；不存在模型 → E_INVALID_PARAMS。
		var ma struct {
			ModelID string `json:"modelId"`
		}
		_ = json.Unmarshal(env.Params, &ma)
		ctx, cancel := context.WithTimeout(context.Background(), lifecycle.HostModelOpTimeout)
		defer cancel()
		state, e := s.mgr.AcquireModel(ctx, ma.ModelID)
		if e != nil {
			return nil, e
		}
		return respondOK(env.ID, map[string]any{"state": state}), nil
	case "registry.models.release":
		var mr struct {
			ModelID string `json:"modelId"`
		}
		_ = json.Unmarshal(env.Params, &mr)
		s.mgr.ReleaseModel(mr.ModelID)
		// 状态随资源实况回读（resident 保持 ready；卸载回 unregistered）。
		return respondOK(env.ID, map[string]any{"state": s.mgr.ModelState(mr.ModelID)}), nil
	case "registry.models.switch":
		// §9.6 handover：立即响应 {mode,phase:"preparing"}，推进经
		// models.handover.* 事件广播（§5.7）；窗口内二次 switch →
		// E_HANDOVER_BUSY。
		var ms struct {
			Capability string `json:"capability"`
			ToModelID  string `json:"toModelId"`
		}
		_ = json.Unmarshal(env.Params, &ms)
		res, e := s.mgr.SwitchModel(ms.Capability, ms.ToModelID)
		if e != nil {
			return nil, e
		}
		return respondOK(env.ID, map[string]any{"handover": res}), nil
	case "registry.capabilities.list":
		// §5.6：能力视图（name/default/fallbacks/limit，§9.6 limit = 信号量上限）。
		return respondOK(env.ID, s.mgr.CapabilitiesList()), nil
	case "$/stream.open":
		// §5.6/§3.5：数据面开流——内核建双管（A 插件端/B 宿主端）+ 内核→
		// 插件 announce。响应 pipeName 为宿主连接名（宿主直连 B 读大帧）。
		var so struct {
			PluginID string `json:"pluginId"`
			Kind     string `json:"kind"`
		}
		_ = json.Unmarshal(env.Params, &so)
		info, e := s.mgr.OpenStream(so.PluginID, so.Kind)
		if e != nil {
			return nil, e
		}
		return respondOK(env.ID, map[string]any{
			"streamId": info.ID, "pipeName": info.PipeHost,
		}), nil
	case "$/stream.write":
		// §5.6/§3.5：宿主控制面写（base64 payload）→ 内核转发插件端 A；
		// 超 maxFrameBytes → E_FRAME_TOO_LARGE（-32020）。
		var sw struct {
			StreamID string `json:"streamId"`
			Data     string `json:"data"`
		}
		_ = json.Unmarshal(env.Params, &sw)
		payload, err := base64.StdEncoding.DecodeString(sw.Data)
		if err != nil {
			return nil, errs.InvalidParams("data 非 base64: " + err.Error())
		}
		if e := s.mgr.WriteStream(sw.StreamID, payload); e != nil {
			return nil, e
		}
		return respondOK(env.ID, map[string]any{"written": len(payload)}), nil
	case "$/stream.close", "$/stream.cancel":
		// §5.6：关流。E 段 close/cancel 同实现（立即断双端；关闭阶梯语义
		// 留 M4，PROBLEMS 登记）。
		var sc struct {
			StreamID string `json:"streamId"`
		}
		_ = json.Unmarshal(env.Params, &sc)
		if e := s.mgr.CloseStream(sc.StreamID); e != nil {
			return nil, e
		}
		return respondOK(env.ID, map[string]any{}), nil
	case "config.get":
		// §5.6：config 键读（C 段范围 = modelsRoot）。
		var cg struct {
			Key string `json:"key"`
		}
		_ = json.Unmarshal(env.Params, &cg)
		v, e := s.mgr.GetConfig(cg.Key)
		if e != nil {
			return nil, e
		}
		return respondOK(env.ID, map[string]any{"value": v}), nil
	case "config.set":
		// §5.6：config 键写（C 段范围 = modelsRoot；set 触发 §9.7 重解析 + 迁移登记）。
		var cs struct {
			Key   string `json:"key"`
			Value any    `json:"value"`
		}
		_ = json.Unmarshal(env.Params, &cs)
		if e := s.mgr.SetConfig(cs.Key, cs.Value); e != nil {
			return nil, e
		}
		return respondOK(env.ID, map[string]any{}), nil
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

// setHost/clearHost 维护宿主唯一广播目标（§5.4：宿主唯一；新连接顶替旧连接）。
func (s *Server) setHost(conn frameConn) {
	s.hostMu.Lock()
	defer s.hostMu.Unlock()
	s.hostConn = conn
	s.hostSet = true
}

func (s *Server) clearHost(conn frameConn) {
	s.hostMu.Lock()
	s.hostConn, s.hostSet = nil, false
	_ = conn // 新连接顶替旧连接时旧 conn 不匹配也清空（顶替语义，§5.4）
	s.hostMu.Unlock()
	s.rejectAllHostPending()
}

// RequestHost 内核→宿主请求（M4 F 段桥，§13.2 OS 采集由宿主执行）：
// 发请求帧给唯一宿主连接并等待响应（ctx 超时 → E_TIMEOUT；宿主不在线 →
// E_TOOL_UNAVAILABLE；宿主断开 → 在途请求立即以 E_TOOL_UNAVAILABLE 拒绝）。
// 宿主错误帧以 (nil, *lifecycle.HostError, nil) 透传（码不强制单源，
// gates 侧经 errs.FromCode 归一）。
func (s *Server) RequestHost(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, *lifecycle.HostError, *errs.Error) {
	s.hostMu.Lock()
	conn := s.hostConn
	ok := s.hostSet
	s.hostMu.Unlock()
	if !ok || conn == nil {
		return nil, nil, errs.ToolUnavailable("宿主未连接，无法执行 OS 采集（§13.2 由宿主执行）")
	}
	s.pendingMu.Lock()
	id := s.hostSeq
	s.hostSeq++
	ch := make(chan hostResult, 1)
	s.hostPending[id] = ch
	s.pendingMu.Unlock()
	defer func() {
		s.pendingMu.Lock()
		delete(s.hostPending, id)
		s.pendingMu.Unlock()
	}()
	frame := protocol.Request{
		JSONRPC: protocol.JSONRPCVersion,
		ID:      json.RawMessage(fmt.Sprintf("%d", id)),
		Method:  method,
		Params:  params,
	}
	s.writeMu.Lock()
	err := protocol.WriteFrame(conn, frame)
	s.writeMu.Unlock()
	if err != nil {
		s.log.Warnf("ipc: 宿主请求写失败: %v", err)
		return nil, nil, errs.ToolUnavailable("宿主连接不可写")
	}
	select {
	case <-ctx.Done():
		return nil, nil, errs.Timeout("host." + method)
	case res := <-ch:
		if res.code != 0 {
			return nil, &lifecycle.HostError{Code: res.code, Message: res.msg}, nil
		}
		return res.result, nil, nil
	}
}

// deliverHost 把宿主响应帧投递给在途内核请求（id 匹配）。
func (s *Server) deliverHost(id json.RawMessage, result json.RawMessage, e *protocol.RPCError) {
	var n int64
	if err := json.Unmarshal(id, &n); err != nil {
		return // 非数字 id：不是内核发出的请求
	}
	s.pendingMu.Lock()
	ch, ok := s.hostPending[n]
	s.pendingMu.Unlock()
	if !ok {
		return
	}
	if e != nil {
		ch <- hostResult{code: e.Code, msg: e.Message}
		return
	}
	ch <- hostResult{result: result}
}

// rejectAllHostPending 宿主断开时拒绝全部在途请求（避免永久挂起）。
func (s *Server) rejectAllHostPending() {
	s.pendingMu.Lock()
	pending := s.hostPending
	s.hostPending = map[int64]chan hostResult{}
	s.pendingMu.Unlock()
	for _, ch := range pending {
		ch <- hostResult{code: -32016, msg: "宿主已断开（§5.4 唯一连接清理）"}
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
