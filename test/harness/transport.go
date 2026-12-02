// transport.go：宿主客户端帧级传输抽象（M2 A 段：与内核 WS 化同步）。
//
// hostTransport 定义一帧语义（一行 JSON = 一条消息）。M2 A 段起唯一实现
// 是 WS（/ws + token 查询参数）；M0 裸 TCP 形态已随内核 http.Server 接管
// 监听移除（纯 TCP 直连发 NDJSON 会被判非法 HTTP 请求断连，见内核
// ipc/transport.go 注释）。
package harness

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// dialTimeout：WS 连接超时（TCP connect + 升级握手全程）。H-fix3 后 CI 实测：
// runner 上 ConnectEx 可挂起 9 分钟不返回（无超时保护 → 拖死 600s 全局超时），
// 15s 足够本机正常路径（<100ms）并让环境异常快速失败带出真实错误。
const dialTimeout = 15 * time.Second

// hostTransport 是宿主客户端的帧级传输。
type hostTransport interface {
	ReadFrame() ([]byte, error)
	WriteFrame([]byte) error
	Close() error
}

// wsTransport：gorilla/websocket text message = 一行 JSON。
// writeMu 串行化写帧（M4 D 段并发用例：20 goroutine 并发 call；
// gorilla 连接不支持并发写，无锁会 panic concurrent write）。
type wsTransport struct {
	ws      *websocket.Conn
	writeMu sync.Mutex
}

func dialHostWS(t *testing.T, port int, token string) (hostTransport, error) {
	t.Helper()
	u := fmt.Sprintf("ws://127.0.0.1:%d/ws?token=%s", port, token)
	ctx, cancel := context.WithTimeout(context.Background(), dialTimeout)
	defer cancel()
	ws, _, err := websocket.DefaultDialer.DialContext(ctx, u, nil)
	if err != nil {
		return nil, fmt.Errorf("连接 octd（WS %s）: %w", u, err)
	}
	return &wsTransport{ws: ws}, nil
}

func (c *wsTransport) ReadFrame() ([]byte, error) {
	_, data, err := c.ws.ReadMessage()
	return data, err
}
func (c *wsTransport) WriteFrame(b []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return c.ws.WriteMessage(websocket.TextMessage, b)
}
func (c *wsTransport) Close() error {
	return c.ws.Close()
}

// dialWSBadToken 连接 /ws 并断言被拒（403）——坏 token 用例（§5.4 防误连）。
func dialWSBadToken(t *testing.T, port int) {
	t.Helper()
	u := fmt.Sprintf("ws://127.0.0.1:%d/ws?token=bad", port)
	ctx, cancel := context.WithTimeout(context.Background(), dialTimeout)
	defer cancel()
	_, resp, err := websocket.DefaultDialer.DialContext(ctx, u, nil)
	if err == nil {
		t.Fatalf("坏 token 应被拒（WS 握手成功=违规）")
	}
	if resp != nil && resp.StatusCode != 403 {
		t.Fatalf("坏 token 应 403，got %d", resp.StatusCode)
	}
}
