//go:build windows

package datach

// pipe_windows.go：Windows 命名管道（§3.5 ADR-5）。go-winio 提供
// ListenPipe/DialPipe（Docker 同源实现；文档外扩展：实现载体为新依赖，
// PROBLEMS.md 登记）。

import (
	"net"

	"github.com/Microsoft/go-winio"
)

// newListener 建命名管道服务端实例（每流一实例）。
// MessageMode=false：字节流语义——数据面帧协议自管 4B 长度前缀，message
// 模式会按 message 边界吞帧（datach 首跑实测「The pipe has been ended」）。
func newListener(name string) (net.Listener, error) {
	return winio.ListenPipe(name, &winio.PipeConfig{MessageMode: false})
}

// dialPipe 客户端连接命名管道（插件 SDK / harness 宿主侧用）。
// winio.DialPipe 第二参是连接超时（非 config）；服务端 byte 模式下客户端
// 自动按 PIPE_TYPE_BYTE 返回字节流（winio DialPipeAccess 探测实现）。
func dialPipe(name string) (net.Conn, error) {
	return winio.DialPipe(name, nil)
}

// pipePluginName / pipeHostName 流两端管道名（同一流双实例，内核中转）。
func pipePluginName(streamID string) string { return `\\.\pipe\oct-` + streamID + `-p` }
func pipeHostName(streamID string) string   { return `\\.\pipe\oct-` + streamID + `-h` }
