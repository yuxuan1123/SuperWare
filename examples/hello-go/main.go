// hello-go：SuperWare 示例插件（§14.2 sample 插件，§7.1 go 形态）。
//
// 全部协议细节由官方 SDK 承担（M1 §11.4）；本文件零协议帧
// （CI 静态检查：协议帧字面量 0 命中）。读 HELLO_MODE 切换行为
// （与 hello-py/hello-node 同构，坏帧矩阵 §14.2）：
//
//	normal      默认：应答探活/echo，收关闭请求优雅退出
//	contaminate 握手前向 stdout 打印非 JSON 行（→ E_STDOUT_CONTAMINATED 被终止）
//	oversize    发 >8MB 行后正常握手（→ 截断丢弃不终止）
//	wrongtoken  握手 token 错误（→ E_HANDSHAKE_REJECTED 被终止）
//	silent      不发首帧（→ E_HANDSHAKE_TIMEOUT 被终止）
//	busyexceed  握手后声明忙碌 1500ms，之后不回探活（→ 强探活无响应被 Kill）
//	crash       握手后 exit(1)；重启后（data 目录 marker）转 normal（→ 验证退避重启）
//	spawntree   握手后 spawn 孙进程（自身二进制派生，零外部命令，stdout 引走
//	            防污染）；供 M1 P1 进程树回收用例断言 Job 全树回收（§6.6）。
//	            孙进程链：插件 → --spawn-tree-child（子）→ --spawn-tree-grandchild（孙）
//	            （M2 准备：弃用 cmd.exe/ping.exe，夹具自包含，PROBLEMS.md P7）
//	gatefile    握手后经 SDK gate 读 OCT_PLUGIN_DATA/hello-data.txt，
//	            结果经事件报告（gate-file-read-ok / gate-file-read-denied）；
//	            供 M1 P4 权限引擎用例断言声明-授权分离（§13.2）
//	echo-slow   echo 挂起 5s 且不声明忙碌（→ E_BUSY_UNDECLARED 合规巡检，§6.5-3）
//	echo-slow-busy  echo 挂起 5s 但先声明忙碌（→ 豁免，巡检不告警，§6.5-3 对照）
package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	sdk "superware/sdk/go"
)

// echoSlowed 控制 echo-slow 系列模式「仅第一个 echo 挂 5s」
// （§6.5-3 合规巡检靶子；后续 echo 正常，供存活断言）。
var echoSlowed atomic.Bool

func main() {
	// spawn-tree 子/孙进程（自身二进制派生，零外部命令；不握手不进协议）。
	if len(os.Args) > 1 && os.Args[1] == "--spawn-tree-child" {
		spawnTreeGrandchild()
	}
	if len(os.Args) > 1 && os.Args[1] == "--spawn-tree-grandchild" {
		time.Sleep(60 * time.Second) // 孙进程存活（Job 回收断言靶子）
		return
	}
	mode := strings.ToLower(strings.TrimSpace(os.Getenv("HELLO_MODE")))
	if mode == "" {
		mode = "normal"
	}
	opts := sdk.MainOpts{}
	switch mode {
	case "silent":
		opts.Silent = true
	case "contaminate":
		opts.Contaminate = "LOG: hello-go banner（stdout 误用演示）"
	case "oversize":
		opts.Oversize = true
	case "wrongtoken":
		opts.WrongToken = true
	case "busyexceed":
		opts.DisablePing = true
		opts.OnReady = func(ch *sdk.Channel) {
			_, _ = ch.Busy(context.Background(), 1500*time.Millisecond)
		}
	case "spawntree":
		opts.OnReady = spawnTreeChild
	case "gatefile":
		opts.OnReady = readGateFile
	case "crash":
		if _, err := os.Stat(markerPath()); err == nil {
			// 重启后（marker 存在）转 normal。
		} else {
			// 第一次启动：写 marker 后握手成功即退出（§6.4 非白名单
			// 退出码 → 退避重启）。
			_ = os.MkdirAll(filepath.Dir(markerPath()), 0o755)
			if f, err := os.Create(markerPath()); err == nil {
				f.Close()
			}
			opts.CrashAfterHandshake = true
		}
	case "echo-slow":
		opts.OnReady = func(*sdk.Channel) { echoSlowed.Store(true) }
	case "echo-slow-busy":
		opts.OnReady = func(ch *sdk.Channel) {
			_, _ = ch.Busy(context.Background(), 10*time.Second)
			echoSlowed.Store(true)
		}
	}

	sdk.Main(map[string]sdk.Handler{
		"echo": func(params json.RawMessage, ch *sdk.Channel) (any, error) {
			var p struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(params, &p)
			if echoSlowed.Swap(false) {
				time.Sleep(5 * time.Second) // 长任务模拟（§6.5-3 巡检靶子）
			}
			return map[string]any{"text": p.Text}, nil
		},
	}, opts)
}

// markerPath 是 crash 模式的「已崩溃一次」标记（OCT_PLUGIN_DATA 内，§5.5）。
func markerPath() string {
	data := os.Getenv("OCT_PLUGIN_DATA")
	if data == "" {
		data = "."
	}
	return filepath.Join(data, "hello-crashed.marker")
}

// spawnTreeChild M1 P1 进程树回收用例：spawn 子进程（自身二进制
// --spawn-tree-child，其再派孙 --spawn-tree-grandchild）。零外部命令
// （PROBLEMS.md P7：弃用 cmd.exe/ping.exe，夹具自包含）。
// stdout/stderr 必须引走——防子进程输出污染协议流。
func spawnTreeChild(*sdk.Channel) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err == nil {
		child := exec.Command(exe, "--spawn-tree-child")
		child.Stdout, child.Stderr, child.Stdin = null, null, null
		_ = child.Start()
	}
}

// spawnTreeGrandchild 子进程：再派生孙进程后长存活（Job 回收靶子）。
func spawnTreeGrandchild() {
	exe, err := os.Executable()
	if err != nil {
		os.Exit(9)
	}
	null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		os.Exit(9)
	}
	grandchild := exec.Command(exe, "--spawn-tree-grandchild")
	grandchild.Stdout, grandchild.Stderr, grandchild.Stdin = null, null, null
	if err := grandchild.Start(); err != nil {
		os.Exit(9)
	}
	time.Sleep(60 * time.Second)
}

// readGateFile M1 P4 权限引擎用例：经 SDK gate 读文件（§13.2
// 声明-授权分离），结果经事件报告给宿主。
func readGateFile(ch *sdk.Channel) {
	path := filepath.Join(os.Getenv("OCT_PLUGIN_DATA"), "hello-data.txt")
	content, err := ch.Gate().ReadFile(context.Background(), path)
	if err != nil {
		var e *sdk.Error
		diag := "UNKNOWN"
		if ok := asError(err, &e); ok && e.Data != nil {
			diag = e.Data.Diag
		}
		_ = ch.Emit("gate-file-read-denied", map[string]any{"diag": diag})
		return
	}
	_ = ch.Emit("gate-file-read-ok", map[string]any{"content": content})
}

// asError 提取 sdk.Error（errors.As 的包内包装，避免 import errors）。
func asError(err error, target **sdk.Error) bool {
	for err != nil {
		if e, ok := err.(*sdk.Error); ok {
			*target = e
			return true
		}
		type unwrapper interface{ Unwrap() error }
		u, ok := err.(unwrapper)
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}
