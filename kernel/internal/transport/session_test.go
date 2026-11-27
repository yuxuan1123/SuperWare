package transport

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"superware/kernel/pkg/protocol"
)

// mockSink 记录回调。
type mockSink struct {
	mu        sync.Mutex
	events    []string
	requests  []string
	contam    string
	handshake []string
}

func (m *mockSink) log(s string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, s)
}

func (m *mockSink) joined() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return strings.Join(m.events, ",")
}

func (m *mockSink) OnSessionHandshake(caps []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.handshake = caps
	m.events = append(m.events, "OnHandshake")
}
func (m *mockSink) OnHandshakeRejected(reason string) { m.log("Rejected:" + reason) }
func (m *mockSink) OnPluginRequest(id json.RawMessage, method string, _ json.RawMessage) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.requests = append(m.requests, method)
	m.events = append(m.events, "Req:"+method)
}
func (m *mockSink) OnNotification(method string, _ json.RawMessage) { m.log("Notif:" + method) }
func (m *mockSink) OnContaminated(s string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.contam = s
	m.events = append(m.events, "Contaminated")
}
func (m *mockSink) OnLineOversize() { m.log("Oversize") }
func (m *mockSink) OnActivity()     { m.log("Activity") }
func (m *mockSink) OnExit()         { m.log("Exit") }

// contamVal / requestsLen 供测试无锁安全读取。
func (m *mockSink) contamVal() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.contam
}

func (m *mockSink) requestsLen() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.requests)
}

func (m *mockSink) requestAt(i int) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.requests[i]
}

// waitFor 等待事件序列出现。
func waitFor(t *testing.T, cond func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("等待 %s 超时", what)
}

// newPipeSession 建会话：r 模拟插件 stdout，w 模拟插件 stdin（内核写）。
func newPipeSession(t *testing.T) (*Session, *mockSink, *io.PipeWriter, *io.PipeReader) {
	t.Helper()
	pr, pw := io.Pipe() // 插件 stdout → 内核读
	kr, kw := io.Pipe() // 内核写 → 插件 stdin
	sink := &mockSink{}
	s := NewSession("oct.test", "tok-24hex", pr, kw, sink)
	s.Start()
	t.Cleanup(func() {
		s.Close()
		_ = pr.Close()
		_ = pw.Close()
		_ = kr.Close()
		_ = kw.Close()
	})
	return s, sink, pw, kr
}

func handshakeLine(token string) string {
	b, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"method":  "$/handshake",
		"params": map[string]any{
			"protocolVersion": 2,
			"token":           token,
			"capabilities":    []string{"busyV2"},
		},
	})
	return string(b) + "\n"
}

func TestHandshakeOK(t *testing.T) {
	s, sink, pw, _ := newPipeSession(t)
	_, _ = pw.Write([]byte(handshakeLine("tok-24hex")))
	waitFor(t, func() bool { return sink.joined() == "OnHandshake,Activity" }, "握手成功")
	if !s.Handshaken() {
		t.Fatal("会话应已握手")
	}
	if len(s.Caps()) != 1 || s.Caps()[0] != "busyV2" {
		t.Fatalf("capabilities = %v", s.Caps())
	}
}

func TestHandshakeWrongToken(t *testing.T) {
	_, sink, pw, _ := newPipeSession(t)
	_, _ = pw.Write([]byte(handshakeLine("wrong-token")))
	waitFor(t, func() bool { return strings.HasPrefix(sink.joined(), "Rejected:") }, "握手拒绝")
	if !strings.Contains(sink.joined(), "token 不符") {
		t.Fatalf("拒绝原因应含 token: %s", sink.joined())
	}
}

func TestHandshakeWrongVersion(t *testing.T) {
	_, sink, pw, _ := newPipeSession(t)
	b, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "method": "$/handshake",
		"params": map[string]any{"protocolVersion": 1, "token": "tok-24hex"},
	})
	_, _ = pw.Write(append(b, '\n'))
	waitFor(t, func() bool { return strings.HasPrefix(sink.joined(), "Rejected:") }, "版本拒绝")
	if !strings.Contains(sink.joined(), "protocolVersion 1 不支持") {
		t.Fatalf("拒绝原因应含版本: %s", sink.joined())
	}
}

func TestFirstFrameNotHandshake(t *testing.T) {
	_, sink, pw, _ := newPipeSession(t)
	_, _ = pw.Write([]byte(`{"jsonrpc":"2.0","method":"something"}` + "\n"))
	waitFor(t, func() bool { return strings.HasPrefix(sink.joined(), "Rejected:") }, "非握手首帧拒绝")
	if !strings.Contains(sink.joined(), "首帧不是 $/handshake") {
		t.Fatalf("拒绝原因 = %s", sink.joined())
	}
}

func TestContaminated(t *testing.T) {
	_, sink, pw, _ := newPipeSession(t)
	line := "这不是 JSON 行" + strings.Repeat("x", 250) + "\n"
	_, _ = pw.Write([]byte(line))
	waitFor(t, func() bool { return sink.contamVal() != "" }, "污染判定")
	contam := sink.contamVal()
	if len(contam) != 200 {
		t.Fatalf("回显应截前 200 字节，got %d", len(contam))
	}
	if !strings.HasPrefix(contam, "这不是 JSON 行") {
		t.Fatalf("回显内容 = %q", contam)
	}
}

func TestOversizeLineDropped(t *testing.T) {
	s, sink, pw, _ := newPipeSession(t)
	// >8MB 行（§5.2-7：截断丢弃 + warn，不终止）。
	big := make([]byte, protocol.DefaultMaxLineBytes+1024)
	for i := range big {
		big[i] = 'a'
	}
	big = append(big, '\n')
	_, _ = pw.Write(big)
	waitFor(t, func() bool { return strings.Contains(sink.joined(), "Oversize") }, "超长判定")
	// 随后正常握手成功 → 进程仍活（§5.2-7 不终止读循环）。
	_, _ = pw.Write([]byte(handshakeLine("tok-24hex")))
	waitFor(t, func() bool { return s.Handshaken() }, "超长后仍可握手")
	if strings.Contains(sink.joined(), "Contaminated") {
		t.Fatal("超长行不应判污染")
	}
}

func TestPluginRequestRouting(t *testing.T) {
	s, sink, pw, _ := newPipeSession(t)
	_, _ = pw.Write([]byte(handshakeLine("tok-24hex")))
	waitFor(t, func() bool { return s.Handshaken() }, "握手")
	// 插件发 sdk.busy 请求（§6.5）。
	req := `{"jsonrpc":"2.0","id":42,"method":"sdk.busy","params":{"maxBusyMs":60000}}` + "\n"
	_, _ = pw.Write([]byte(req))
	waitFor(t, func() bool { return sink.requestsLen() == 1 }, "插件请求路由")
	if got := sink.requestAt(0); got != "sdk.busy" {
		t.Fatalf("请求路由 = %v", got)
	}
}

func TestPluginRequestUnknownMethod(t *testing.T) {
	s, _, pw, kr := newPipeSession(t)
	_, _ = pw.Write([]byte(handshakeLine("tok-24hex")))
	waitFor(t, func() bool { return s.Handshaken() }, "握手")
	_, _ = pw.Write([]byte(`{"jsonrpc":"2.0","id":7,"method":"nope.unknown","params":{}}` + "\n"))
	// 内核应回 -32601。
	buf := make([]byte, 4096)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		n, _ := kr.Read(buf)
		if n == 0 {
			time.Sleep(5 * time.Millisecond)
			continue
		}
		var env protocol.Envelope
		if err := json.Unmarshal(buf[:n], &env); err != nil {
			t.Fatalf("响应解析失败: %v（%s）", err, buf[:n])
		}
		if env.Error == nil || env.Error.Code != -32601 {
			t.Fatalf("期望 -32601，got %+v", env.Error)
		}
		if string(env.ID) != "7" {
			t.Fatalf("id 应原样回显 7，got %s", env.ID)
		}
		return
	}
	t.Fatal("未收到 -32601 响应")
}

func TestCallPingRoundtrip(t *testing.T) {
	s, _, pw, kr := newPipeSession(t)
	_, _ = pw.Write([]byte(handshakeLine("tok-24hex")))
	waitFor(t, func() bool { return s.Handshaken() }, "握手")

	// 插件侧 goroutine：读内核来的 ping 请求并回 pong。
	go func() {
		buf := make([]byte, 4096)
		n, _ := kr.Read(buf)
		var req protocol.Request
		_ = json.Unmarshal(buf[:n], &req)
		resp := protocol.Response{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  json.RawMessage(`{"pong":true}`),
		}
		b, _ := json.Marshal(resp)
		_, _ = pw.Write(append(b, '\n'))
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	res, err := s.Call(ctx, "ping", nil)
	if err != nil {
		t.Fatalf("Call 失败: %v", err)
	}
	if string(res.Result) != `{"pong":true}` {
		t.Fatalf("pong = %s", res.Result)
	}
}

func TestCallTimeout(t *testing.T) {
	s, _, pw, kr := newPipeSession(t)
	_, _ = pw.Write([]byte(handshakeLine("tok-24hex")))
	waitFor(t, func() bool { return s.Handshaken() }, "握手")
	// 插件侧读者：读走请求但不响应（io.Pipe 同步语义需有人消费写端）。
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 4096)
		for {
			if _, err := kr.Read(buf); err != nil {
				return
			}
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := s.Call(ctx, "ping", nil); err == nil {
		t.Fatal("无响应应超时")
	}
	s.Close()
	_ = kr.Close()
	<-done
}

func TestEOFTriggersExit(t *testing.T) {
	_, sink, pw, _ := newPipeSession(t)
	_ = pw.Close() // 模拟进程退出
	waitFor(t, func() bool { return strings.Contains(sink.joined(), "Exit") }, "OnExit")
}

func TestActivityEvidence(t *testing.T) {
	s, sink, pw, _ := newPipeSession(t)
	_, _ = pw.Write([]byte(handshakeLine("tok-24hex")))
	waitFor(t, func() bool { return s.Handshaken() }, "握手")
	// 再发任意合法行（如 ping 请求）→ Activity（§6.3 活性证据）。
	_, _ = pw.Write([]byte(`{"jsonrpc":"2.0","id":1,"method":"sdk.busy","params":{"maxBusyMs":0}}` + "\n"))
	waitFor(t, func() bool {
		return strings.Count(sink.joined(), "Activity") >= 2
	}, "活性证据")
}
