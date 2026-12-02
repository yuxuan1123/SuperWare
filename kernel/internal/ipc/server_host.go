// server_host.go：内核→宿主唯一连接的维护与请求/响应投递（§5.4 宿主唯一；
// §13.2 OS 采集由宿主执行，M4 F 段桥）。自 server.go 拆分（§12.1 每文件
// <500 行：G 段拆分回落，uicheck 零豁免）。
package ipc

import (
	"context"
	"encoding/json"
	"fmt"

	"superware/kernel/internal/errs"
	"superware/kernel/internal/lifecycle"
	"superware/kernel/pkg/protocol"
)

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
