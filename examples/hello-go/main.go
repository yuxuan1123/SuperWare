// hello-go：M0 示例插件（§14.2 sample 插件，§7.1 go 形态）。
//
// 手写最小协议客户端（SDK 属 M1 §11）：stdin/stdout NDJSON 行循环。
// 读 HELLO_MODE 切换行为（与 hello-py/hello-node 同构，坏帧矩阵 §14.2）：
//
//	normal      握手 → 应答 ping/echo，收 shutdown 优雅退出
//	contaminate 握手前向 stdout 打印非 JSON 行（→ E_STDOUT_CONTAMINATED 被终止）
//	oversize    发 >8MB 行后正常握手（→ 截断丢弃不终止）
//	wrongtoken  握手 token 错误（→ E_HANDSHAKE_REJECTED 被终止）
//	silent      不发首帧（→ E_HANDSHAKE_TIMEOUT 被终止）
//	busyexceed  握手后声明 busy 1500ms，之后不回 ping（→ 强 ping 无响应被 Kill）
//	crash       握手后 exit(1)；重启后（data 目录 marker）转 normal（→ 验证退避重启）
//	spawntree   握手后 spawn 孙进程（cmd.exe→ping.exe，stdout 引走防污染）；
//	            供 M1 P1 进程树回收用例断言 Job 全树回收（§6.6）
//	gatefile    握手后发 gate.file_read（读 OCT_PLUGIN_DATA/hello-data.txt），
//	            结果经 event.emit 报告（gate-file-read-ok / gate-file-read-denied）；
//	            供 M1 P4 权限引擎用例断言声明-授权分离（§13.2）
//	echo-slow    echo 挂起 5s 且不声明 busy（→ E_BUSY_UNDECLARED 合规巡检，§6.5-3）
//	echo-slow-busy  echo 挂起 5s 但先声明 busy（→ 豁免，巡检不告警，§6.5-3 对照）
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

var stdin = bufio.NewReader(os.Stdin)

type envelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code int `json:"code"`
		Data struct {
			Diag string `json:"diag"`
		} `json:"data"`
	} `json:"error"`
}

// send 写一行 JSON（§5.1 NDJSON；一切协议输出经此串行化，§5.2-9）。
func send(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	os.Stdout.Write(append(b, '\n'))
}

// respond 成功帧（§5.1：id 原样回显——直接透传内核发来的 id 字节）。
func respond(id json.RawMessage, result any) {
	send(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

// handshake 发送 §5.3 握手帧（token 来自内核注入的环境变量）。
func handshake(token string) {
	send(map[string]any{
		"jsonrpc": "2.0",
		"method":  "$/handshake",
		"params": map[string]any{
			"protocolVersion": 2,
			"token":           token,
			"capabilities":    []string{},
			"pluginVersion":   "0.1.0",
		},
	})
}

// serve 读循环：应答 ping/echo，shutdown 优雅退出（§5.6.2）。
// respondPing 为 false 时仅读不应答 ping（busyexceed 模式用）。
func serve(respondPing bool) {
	serveSlow(respondPing, false)
}

// serveSlow 带慢 echo 开关的读循环（slowEcho：仅第一个 echo 挂起 5s，
// §6.5-3 合规巡检靶子；后续 echo 正常，供存活断言）。
func serveSlow(respondPing, slowEcho bool) {
	slowRemaining := 0
	if slowEcho {
		slowRemaining = 1
	}
	for {
		line, err := stdin.ReadBytes('\n')
		if err != nil {
			return
		}
		var env envelope
		if json.Unmarshal(line, &env) != nil {
			continue
		}
		switch env.Method {
		case "ping":
			if respondPing {
				respond(env.ID, map[string]any{"pong": true})
			}
		case "echo":
			var p struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(env.Params, &p)
			if slowRemaining > 0 {
				slowRemaining--
				time.Sleep(5 * time.Second) // 长任务模拟（§6.5-3 巡检靶子）
			}
			respond(env.ID, map[string]any{"text": p.Text})
		case "shutdown":
			respond(env.ID, map[string]any{})
			return
		}
	}
}

// emitEvent 发 event.emit（§5.6.2/§5.7：自定义事件由内核广播给宿主）。
func emitEvent(typ string, data any) {
	send(map[string]any{
		"jsonrpc": "2.0", "id": 901, "method": "event.emit",
		"params": map[string]any{"type": typ, "data": data},
	})
}

// serveGate gatefile 模式读循环：把 gate.file_read（id=900）的响应
// 经 event.emit 报告给宿主（授权失败/成功两种结果），其余照常应答。
func serveGate() {
	for {
		line, err := stdin.ReadBytes('\n')
		if err != nil {
			return
		}
		var env envelope
		if json.Unmarshal(line, &env) != nil {
			continue
		}
		if string(env.ID) == "900" {
			if env.Error != nil {
				emitEvent("gate-file-read-denied", map[string]any{"diag": env.Error.Data.Diag})
			} else {
				var r struct {
					Content string `json:"content"`
				}
				_ = json.Unmarshal(env.Result, &r)
				emitEvent("gate-file-read-ok", map[string]any{"content": r.Content})
			}
			continue
		}
		switch env.Method {
		case "ping":
			respond(env.ID, map[string]any{"pong": true})
		case "shutdown":
			respond(env.ID, map[string]any{})
			return
		}
	}
}

// markerPath 是 crash 模式的「已崩溃一次」标记（OCT_PLUGIN_DATA 内，§5.5）。
func markerPath() string {
	data := os.Getenv("OCT_PLUGIN_DATA")
	if data == "" {
		data = "."
	}
	return filepath.Join(data, "hello-crashed.marker")
}

func main() {
	mode := strings.ToLower(strings.TrimSpace(os.Getenv("HELLO_MODE")))
	if mode == "" {
		mode = "normal"
	}
	token := os.Getenv("OCT_CHANNEL_TOKEN")

	switch mode {
	case "silent":
		// 不发首帧，等内核 5s 超时（§5.3）。
		time.Sleep(30 * time.Second)
	case "contaminate":
		// §5.2-8 违规：先打一行非 JSON（内核立即终止）。
		fmt.Println("LOG: hello-go banner（stdout 误用演示）")
		handshake(token)
		time.Sleep(30 * time.Second)
	case "oversize":
		// §5.2-7：>8MB 行；内核截断丢弃 + warn，不终止。
		os.Stdout.Write(make([]byte, 9*1024*1024))
		os.Stdout.Write([]byte("\n"))
		handshake(token)
		serve(true)
	case "wrongtoken":
		// §5.3：token 不符 → E_HANDSHAKE_REJECTED。
		handshake(strings.Repeat("0", 48))
		time.Sleep(30 * time.Second)
	case "busyexceed":
		// §6.5：声明 busy 1500ms；超时后不回 ping → 强 ping 无响应被 Kill。
		handshake(token)
		send(map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": "sdk.busy",
			"params": map[string]any{"maxBusyMs": 1500},
		})
		serve(false)
	case "spawntree":
		// M1 P1 进程树回收用例：spawn 子进程 cmd.exe（其再派孙进程 ping.exe）。
		// stdout/stderr 必须引走——否则 ping 的周期性输出会污染协议流
		//（→ 误判 E_STDOUT_CONTAMINATED）。
		handshake(token)
		null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
		if err == nil {
			child := exec.Command("cmd", "/c", "ping", "-t", "127.0.0.1")
			child.Stdout, child.Stderr, child.Stdin = null, null, null
			_ = child.Start()
		}
		serve(true)
	case "gatefile":
		// M1 P4 权限引擎用例：发 gate.file_read 请求（§13.2 声明-授权分离）。
		handshake(token)
		send(map[string]any{
			"jsonrpc": "2.0", "id": 900, "method": "gate.file_read",
			"params": map[string]any{
				"path": filepath.Join(os.Getenv("OCT_PLUGIN_DATA"), "hello-data.txt"),
			},
		})
		serveGate()
	case "crash":
		// 第一次启动：握手成功后 exit(1)（§6.4 非白名单退出码 → 退避重启）。
		// 重启后（marker 存在）转 normal：二次握手成功证明 evExit→backoff 路径。
		if _, err := os.Stat(markerPath()); err == nil {
			handshake(token)
			serve(true)
			return
		}
		_ = os.MkdirAll(filepath.Dir(markerPath()), 0o755)
		if f, err := os.Create(markerPath()); err == nil {
			f.Close()
		}
		handshake(token)
		os.Exit(1)
	case "echo-slow":
		// §6.5-3 合规巡检靶子：长任务不声明 busy。
		handshake(token)
		serveSlow(true, true)
	case "echo-slow-busy":
		// §6.5-3 对照：先声明 busy 再长任务 → 豁免。
		handshake(token)
		send(map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": "sdk.busy",
			"params": map[string]any{"maxBusyMs": 10000},
		})
		serveSlow(true, true)
	default: // normal
		handshake(token)
		serve(true)
	}
}
