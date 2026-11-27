// transport.go：宿主信道帧级传输抽象（M2 A 段：WS 切换点收敛于此，§3.6）。
//
// frameConn 定义宿主连接的帧边界语义：一条消息 = 一行 JSON（§5.1 NDJSON）。
// M2 A 段起唯一实现是 wsFrameConn（/ws 升级，text message = 一行 JSON）；
// 裸 TCP NDJSON（M0 形态）已随 http.Server 接管监听移除——同一端口只能
// 讲 HTTP/WS，纯 TCP 直连发送 NDJSON 会被 http.Server 判定非法请求并断连。
// handleConn/dispatch/broadcastLoop 不感知传输形态。
package ipc

import (
	"io"
	"time"
)

// frameConn 是宿主信道的帧级传输抽象。
// Write 必须一次写完一整帧（调用方用 writeMu 串行化——WS 并发写不合法）。
type frameConn interface {
	io.Writer
	ReadFrame() ([]byte, error)
	Close() error
	RemoteAddr() string
	SetReadDeadline(time.Time) error
}
