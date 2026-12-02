// Package datach 实现 §3.5 ADR-5 数据面：Windows NamedPipe / Unix UDS 大帧信道。
//
// 拓扑（E 段定案，文档外扩展，PROBLEMS.md 登记）：
//   - 内核为服务端，每条流建两个监听实例——A=插件端、B=宿主端；
//   - 内核在 A/B 之间逐帧转发（零序列化：帧 = 4B LE length + payload）；
//   - 宿主经控制面 $/stream.open 开流（拿 B 连接名直连管道），内核经控制面
//     $/stream.announce 通知插件（插件连 A）；
//   - 帧长超 maxFrameBytes：转发侧丢弃并关流；控制面 $/stream.write 超限
//     返回 E_FRAME_TOO_LARGE（-32020，§5.8）。
package datach

import (
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// ErrTooLarge：帧超 maxFrameBytes（§3.5 上限执行；控制面映射 -32020）。
var ErrTooLarge = errors.New("datach: 帧超 maxFrameBytes")

// ErrUnknownStream：流不存在（已关闭或从未创建）。
var ErrUnknownStream = errors.New("datach: 流不存在")

// Server 是数据面流注册表（§3.5「内核按需创建」）。
type Server struct {
	mu      sync.Mutex
	streams map[string]*stream
	seq     atomic.Int64
}

// StreamInfo 是 $/stream.open 响应面（§5.6：streamId + pipeName）。
type StreamInfo struct {
	ID        string `json:"streamId"`
	PipeHost  string `json:"pipeName"` // 宿主连接名（B 端）
	PipePlugin string `json:"-"`        // 插件连接名（A 端，announce 用）
	Kind      string `json:"-"`
	// MaxFrameBytes 帧上限（announce 给插件 SDK 做本地预检）。
	MaxFrameBytes int64 `json:"-"`
}

type stream struct {
	id       string
	pluginID string
	kind     string
	maxFrame int64

	pluginLn net.Listener // A 插件端
	hostLn   net.Listener // B 宿主端

	pluginConn chan net.Conn // accept 结果桥（容量 1）
	hostConn   chan net.Conn

	closeOnce sync.Once
	closed    chan struct{}

	connMu sync.Mutex
	pc, hc net.Conn // 已连接对端（close 时同步关闭——listener.Close 不关已 accept 的 conn）
}

// New 创建空注册表。
func New() *Server {
	return &Server{streams: map[string]*stream{}}
}

// Open 建流：双监听 + 后台 serve（两侧各自 accept 超时 10s，未齐则关流防泄漏）。
// maxFrame <= 0 时按 1MB 兜底（调用方应传 manifest dataChannel.maxFrameBytes）。
func (s *Server) Open(pluginID, kind string, maxFrame int64) (*StreamInfo, error) {
	if maxFrame <= 0 {
		maxFrame = 1 << 20
	}
	id := fmtID(s.seq.Add(1))
	pl, err := newListener(pipePluginName(id))
	if err != nil {
		return nil, err
	}
	hl, err := newListener(pipeHostName(id))
	if err != nil {
		_ = pl.Close()
		return nil, err
	}
	st := &stream{
		id:         id,
		pluginID:   pluginID,
		kind:       kind,
		maxFrame:   maxFrame,
		pluginLn:   pl,
		hostLn:     hl,
		pluginConn: make(chan net.Conn, 1),
		hostConn:   make(chan net.Conn, 1),
		closed:     make(chan struct{}),
	}
	s.mu.Lock()
	s.streams[id] = st
	s.mu.Unlock()
	go s.serve(st)
	return &StreamInfo{
		ID:            id,
		PipeHost:      pipeHostName(id),
		PipePlugin:    pipePluginName(id),
		Kind:          kind,
		MaxFrameBytes: maxFrame,
	}, nil
}

// WriteHost 宿主控制面写（$/stream.write）：payload 直写插件端 A。
// 超限返回 ErrTooLarge（映射 -32020），流不存在/插件未连返回 ErrUnknownStream。
func (s *Server) WriteHost(streamID string, payload []byte) error {
	s.mu.Lock()
	st, ok := s.streams[streamID]
	s.mu.Unlock()
	if !ok {
		return ErrUnknownStream
	}
	if int64(len(payload)) > st.maxFrame {
		return ErrTooLarge
	}
	select {
	case <-st.closed:
		return ErrUnknownStream
	case pc := <-st.pluginConn:
		if pc == nil {
			return ErrUnknownStream
		}
		return writeFrame(pc, payload)
	case <-time.After(5 * time.Second):
		return ErrUnknownStream
	}
}

// DialHost 内核侧直连 B 端宿主管道（M4 F 段：gate.capture_screen 大帧由
// 内核经数据面写插件 A 端时，须自占 B 端连接——serve 双侧 accept 超时
// 10s，B 无人连会关流）。返回的连接由调用方持有至流关闭。
func DialHost(streamID string) (net.Conn, error) {
	return dialPipe(pipeHostName(streamID))
}

// Close 关流（$/stream.close/.cancel；E 段两操作同实现——立即断双端）。
func (s *Server) Close(streamID string) error {
	s.mu.Lock()
	st, ok := s.streams[streamID]
	delete(s.streams, streamID)
	s.mu.Unlock()
	if !ok {
		return ErrUnknownStream
	}
	st.close()
	return nil
}

// serve：等双端连接（accept 串行：A 先、B 后，listener 排队不丢连接），
// 齐后双向泵。任一失败 → 关流。
func (s *Server) serve(st *stream) {
	pc, errP := acceptOne(st.pluginLn)
	if errP == nil {
		st.pluginConn <- pc
	}
	hc, errH := acceptOne(st.hostLn)
	if errH == nil {
		st.hostConn <- hc
	}
	if errP != nil || errH != nil {
		st.close()
		return
	}
	st.connMu.Lock()
	st.pc, st.hc = pc, hc
	st.connMu.Unlock()
	go pump(st, pc, hc) // A → B（插件写、宿主读）
	go pump(st, hc, pc) // B → A（宿主写、插件读）
}

// pump：单方向逐帧转发；超限/EOF/写失败 → 关流。
func pump(st *stream, src, dst net.Conn) {
	for {
		payload, err := decodeFrame(src, st.maxFrame)
		if err != nil {
			st.close()
			return
		}
		if err := writeFrame(dst, payload); err != nil {
			st.close()
			return
		}
	}
}

func (st *stream) close() {
	st.closeOnce.Do(func() {
		close(st.closed)
		_ = st.pluginLn.Close()
		_ = st.hostLn.Close()
		// listener.Close 不关已 accept 的连接，显式关闭双端（否则读端
		// 永久阻塞——datach 首跑实测）。
		st.connMu.Lock()
		if st.pc != nil {
			_ = st.pc.Close()
		}
		if st.hc != nil {
			_ = st.hc.Close()
		}
		st.connMu.Unlock()
	})
}
