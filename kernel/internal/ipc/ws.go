// ws.go：宿主信道 WebSocket 实现（M2 A 段，§2.4/§3.6）。
//
// 文档外扩展（自设计并标注）：
//   - WS 端点路径固定为 /ws（§5.4 未指定路径）；
//   - 内核 token 经查询参数 ?token= 传递（§5.4 只规定 stdout auth 行与首帧
//     kernel.hello 携带 token；升级请求本身不读首帧，故用查询参数先验——
//     验不过直接 403 不升级）。首帧 kernel.hello 的 token 校验保持原样
//     （双重校验，与 M0 语义一致）。
//   - 升级 CheckOrigin 仅放行空 Origin（非浏览器客户端）与本机地址；
//     任何外部 Origin 拒绝（§2.4 信任边界：只监听 127.0.0.1）。
package ipc

import (
	"crypto/subtle"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/gorilla/websocket"
)

// wsFrameConn：gorilla/websocket text message = 一行 JSON。
type wsFrameConn struct {
	ws *websocket.Conn
}

func (c *wsFrameConn) ReadFrame() ([]byte, error) {
	_, data, err := c.ws.ReadMessage()
	return data, err
}

func (c *wsFrameConn) Write(b []byte) (int, error) {
	if err := c.ws.WriteMessage(websocket.TextMessage, b); err != nil {
		return 0, err
	}
	return len(b), nil
}

func (c *wsFrameConn) Close() error         { return c.ws.Close() }
func (c *wsFrameConn) RemoteAddr() string   { return c.ws.RemoteAddr().String() }
func (c *wsFrameConn) SetReadDeadline(t time.Time) error {
	return c.ws.SetReadDeadline(t)
}

// wsUpgrader：仅放行本机客户端（§2.4：同 OS 用户进程互信；外部页面不得连）。
var wsUpgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool {
		origin := r.Header.Get("Origin")
		if origin == "" {
			return true // 非浏览器客户端（宿主主进程）无 Origin
		}
		// 浏览器页面来源：解析 Origin 的 host，仅本机 http(s) 源放行。
		u, err := url.Parse(origin)
		if err != nil {
			return false
		}
		return isLocalAddr(u.Host)
	},
}

// isLocalAddr 判断 host[:port] 是本机地址。
func isLocalAddr(hostport string) bool {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		host = hostport
	}
	return host == "127.0.0.1" || host == "localhost" || host == "[::1]" || host == "::1"
}

// wsHandler 处理 /ws：token 查询参数校验（常数时间比较）→ 升级 → 会话。
func (s *Server) wsHandler(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("token")
	if q == "" || subtle.ConstantTimeCompare([]byte(q), []byte(s.token)) != 1 {
		s.log.WarnFields(map[string]any{"security": true}, "ipc: /ws token 校验失败，拒绝升级")
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	conn, err := wsUpgrader.Upgrade(w, r, nil)
	if err != nil {
		s.log.Warnf("ipc: WS 升级失败: %v", err)
		return
	}
	s.handleConn(r.Context(), &wsFrameConn{ws: conn})
}
