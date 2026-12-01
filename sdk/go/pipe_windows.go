//go:build windows

package sdk

// pipe_windows.go：数据面客户端连接（命名管道，go-winio 与内核 datach
// 同源；DialPipe 第二参为连接超时）。

import (
	"net"
	"time"

	"github.com/Microsoft/go-winio"
)

// dialStream 连接数据面管道（byte 流模式由服务端决定，winio 客户端
// 自动按 PIPE_TYPE_BYTE 返回字节流）。
func dialStream(name string) (net.Conn, error) {
	return winio.DialPipe(name, func() *time.Duration { d := 5 * time.Second; return &d }())
}
