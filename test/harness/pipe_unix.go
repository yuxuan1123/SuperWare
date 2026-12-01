//go:build !windows

package harness

// pipe_unix.go：harness 宿主侧直连数据面 UDS（§3.5）。

import (
	"net"
)

func dialHostPipe(name string) (net.Conn, error) {
	return net.Dial("unix", name)
}
