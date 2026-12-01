//go:build !windows

package datach

// pipe_unix.go：Unix 域套接字（§3.5 ADR-5）。socket 文件落 os.TempDir，
// 流关闭即清理。

import (
	"net"
	"os"
	"path/filepath"
)

// newListener 建 UDS 服务端实例。
func newListener(name string) (net.Listener, error) {
	_ = os.Remove(name) // 清理上次残留
	return net.Listen("unix", name)
}

// dialPipe 客户端连接 UDS。
func dialPipe(name string) (net.Conn, error) {
	return net.Dial("unix", name)
}

// pipePluginName / pipeHostName：UDS 路径（A 插件端 / B 宿主端）。
func pipePluginName(streamID string) string {
	return filepath.Join(os.TempDir(), "oct-"+streamID+"-p.sock")
}
func pipeHostName(streamID string) string {
	return filepath.Join(os.TempDir(), "oct-"+streamID+"-h.sock")
}
