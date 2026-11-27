package sdk

// Go SDK 单测（§11.1 约定验证，M1 H 段判据）：
//   - ping 快路径：业务 handler 阻塞 5s 时 ping 仍立即应答（§11.1-2）
//   - 写锁串行化：并发 send 无半帧（§11.1-4/§5.2-9）
//   - Busy 声明/release 配对（§6.5）
//   - event.emit 往返（响应路由按 id 匹配）
//   - DisablePing 测试钩子（§14.2 busyexceed）

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

// lockedWriter 线程安全缓冲（并发 send 也安全）。
type lockedWriter struct {
	mu  *sync.Mutex
	buf *bytes.Buffer
}

func (w *lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}

// syncedReader 从同一 buffer 读（锁内消费；无数据时短暂让锁轮询）。
type syncedReader struct {
	mu  *sync.Mutex
	buf *bytes.Buffer
}

func (s *syncedReader) Read(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for s.buf.Len() == 0 {
		s.mu.Unlock()
		time.Sleep(2 * time.Millisecond)
		s.mu.Lock()
	}
	return s.buf.Read(p)
}

// newTestRunner 构造注入流的 runner（in 用 pipe 模拟内核→插件帧，
// out 共享 buffer 供断言读取）。
func newTestRunner(t *testing.T, handlers map[string]Handler, opts MainOpts) (*runner, io.Writer, *bufio.Reader, *bytes.Buffer) {
	t.Helper()
	r := newRunner(handlers, opts)
	var buf bytes.Buffer
	mu := &sync.Mutex{}
	pr, pw := io.Pipe()
	r.in = pr
	r.out = &lockedWriter{mu: mu, buf: &buf}
	go r.readLoop()
	return r, pw, bufio.NewReader(&syncedReader{mu: mu, buf: &buf}), &buf
}

// readFrame 读一帧（返回原始 map；错误由调用方处理，供后台 goroutine）。
func readFrame(br *bufio.Reader) (map[string]json.RawMessage, error) {
	line, err := br.ReadBytes('\n')
	if err != nil {
		return nil, err
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(line, &m); err != nil {
		return nil, fmt.Errorf("帧非法 JSON: %v（%s）", err, line)
	}
	return m, nil
}

func writeLine(t *testing.T, w io.Writer, v any) {
	t.Helper()
	b, _ := json.Marshal(v)
	if _, err := w.Write(append(b, '\n')); err != nil {
		t.Fatalf("写行: %v", err)
	}
}

// TestPingFastPath 业务 handler 阻塞 5s 时 ping 立即应答（§11.1-2）。
func TestPingFastPath(t *testing.T) {
	started := make(chan struct{})
	_, pw, br, _ := newTestRunner(t, map[string]Handler{
		"echo": func(params json.RawMessage, ch *Channel) (any, error) {
			close(started)
			time.Sleep(5 * time.Second)
			return map[string]any{"ok": true}, nil
		},
	}, MainOpts{})

	// 发 echo（handler 阻塞 5s）→ 确认 handler 已进入。
	writeLine(t, pw, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "echo", "params": map[string]any{}})
	<-started
	// ping 应被快路径立即应答（不等 echo 完成）。
	writeLine(t, pw, map[string]any{"jsonrpc": "2.0", "id": 2, "method": "ping"})
	errCh := make(chan error, 1)
	go func() {
		f, err := readFrame(br)
		if err != nil {
			errCh <- err
			return
		}
		if string(f["id"]) != "2" {
			errCh <- fmt.Errorf("快路径失败：第一帧 id=%s，应为 ping 的 2", f["id"])
			return
		}
		errCh <- nil
	}()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatalf("ping 快路径未在 500ms 内应答（业务 handler 阻塞影响了读循环？）")
	}
}

// TestWriteLockSerialization 并发 send 无半帧（§11.1-4/§5.2-9）。
func TestWriteLockSerialization(t *testing.T) {
	r := newRunner(nil, MainOpts{})
	var buf bytes.Buffer
	mu := &sync.Mutex{}
	r.out = &lockedWriter{mu: mu, buf: &buf}
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_ = r.send(map[string]any{"jsonrpc": "2.0", "id": n, "method": "ping"})
		}(i)
	}
	wg.Wait()
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 50 {
		t.Fatalf("行数应为 50，实际 %d", len(lines))
	}
	for _, l := range lines {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("半帧交错：%v（%s）", err, l)
		}
	}
}

// TestBusyPair 声明 busy 后 release 清零（§6.5）。
func TestBusyPair(t *testing.T) {
	r, pw, br, _ := newTestRunner(t, nil, MainOpts{})
	// 后台充当内核：应答两次 sdk.busy 请求。
	errCh := make(chan error, 1)
	go func() {
		for i := 0; i < 2; i++ {
			f, err := readFrame(br)
			if err != nil {
				errCh <- err
				return
			}
			writeLine(t, pw, map[string]any{"jsonrpc": "2.0", "id": f["id"], "result": map[string]any{}})
		}
		errCh <- nil
	}()
	release, err := r.ch.Busy(context.Background(), 1500*time.Millisecond)
	if err != nil {
		t.Fatalf("Busy 声明: %v", err)
	}
	release()
	if err := <-errCh; err != nil {
		t.Fatal(err)
	}
}

// TestEmitRoundtrip event.emit 往返（响应路由按 id 匹配）。
func TestEmitRoundtrip(t *testing.T) {
	r, pw, br, _ := newTestRunner(t, nil, MainOpts{})
	errCh := make(chan error, 1)
	go func() {
		f, err := readFrame(br)
		if err != nil {
			errCh <- err
			return
		}
		writeLine(t, pw, map[string]any{"jsonrpc": "2.0", "id": f["id"], "result": map[string]any{"ok": true}})
		errCh <- nil
	}()
	if err := r.ch.Emit("oct.test.event", map[string]any{"k": 1}); err != nil {
		t.Fatalf("Emit: %v", err)
	}
	if err := <-errCh; err != nil {
		t.Fatal(err)
	}
}

// TestDisablePing 测试钩子：ping 不应答（§14.2 busyexceed）。
func TestDisablePing(t *testing.T) {
	_, pw, br, _ := newTestRunner(t, nil, MainOpts{DisablePing: true})
	writeLine(t, pw, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "ping"})
	got := make(chan struct{})
	go func() {
		br.ReadBytes('\n')
		close(got)
	}()
	select {
	case <-got:
		t.Fatalf("DisablePing 下 ping 不应有应答")
	case <-time.After(time.Second):
	}
}
