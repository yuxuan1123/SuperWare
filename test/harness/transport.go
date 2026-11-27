// transport.go：宿主客户端帧级传输抽象（M2 A 段：与内核 WS 化同步）。
//
// hostTransport 定义一帧语义（一行 JSON = 一条消息）。M2 A 段起唯一实现
// 是 WS（/ws + token 查询参数）；M0 裸 TCP 形态已随内核 http.Server 接管
// 监听移除（纯 TCP 直连发 NDJSON 会被判非法 HTTP 请求断连，见内核
// ipc/transport.go 注释）。
package harness

import (
	"fmt"
	"testing"

	"github.com/gorilla/websocket"
)

// hostTransport 是宿主客户端的帧级传输。
type hostTransport interface {
	ReadFrame() ([]byte, error)
	WriteFrame([]byte) error
	Close() error
}

// wsTransport：gorilla/websocket text message = 一行 JSON。
type wsTransport struct {
	ws *websocket.Conn
}

func dialHostWS(t *testing.T, port int, token string) hostTransport {
	t.Helper()
	u := fmt.Sprintf("ws://127.0.0.1:%d/ws?token=%s", port, token)
	ws, _, err := websocket.DefaultDialer.Dial(u, nil)
	if err != nil {
		t.Fatalf("连接 octd（WS）: %v", err)
	}
	return &wsTransport{ws: ws}
}

func (c *wsTransport) ReadFrame() ([]byte, error) {
	_, data, err := c.ws.ReadMessage()
	return data, err
}
func (c *wsTransport) WriteFrame(b []byte) error {
	return c.ws.WriteMessage(websocket.TextMessage, b)
}
func (c *wsTransport) Close() error {
	return c.ws.Close()
}

// dialWSBadToken 连接 /ws 并断言被拒（403）——坏 token 用例（§5.4 防误连）。
func dialWSBadToken(t *testing.T, port int) {
	t.Helper()
	u := fmt.Sprintf("ws://127.0.0.1:%d/ws?token=bad", port)
	_, resp, err := websocket.DefaultDialer.Dial(u, nil)
	if err == nil {
		t.Fatalf("坏 token 应被拒（WS 握手成功=违规）")
	}
	if resp != nil && resp.StatusCode != 403 {
		t.Fatalf("坏 token 应 403，got %d", resp.StatusCode)
	}
}
