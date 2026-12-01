//go:build !windows

package sdk

// pipe_unix.go：数据面客户端连接（UDS，与内核 datach 对齐）。

import (
	"net"
)

// dialStream 连接数据面 UDS。
func dialStream(name string) (net.Conn, error) {
	return net.Dial("unix", name)
}
