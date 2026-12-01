//go:build windows

package harness

// pipe_windows.go：harness 宿主侧直连数据面管道（§3.5：宿主 open 后拿
// pipeName 连 B 端读大帧）。与服务端同为 winio 客户端 byte 流。

import (
	"net"

	"github.com/Microsoft/go-winio"
)

func dialHostPipe(name string) (net.Conn, error) {
	return winio.DialPipe(name, nil)
}
