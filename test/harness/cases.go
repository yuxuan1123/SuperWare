// cases.go：坏帧矩阵唯一真源（§14.2 五项 + 正例对照 + 用户确认的
// echo/crash 扩展 + M1 P1 进程树回收）。矩阵 = 7 模式 × 3 语言 = 21 用例
// + T7 RPC 路由正例（go）+ spawn-tree 进程树回收（go）。
// 断言只依赖：宿主连接（响应/事件）、registry.json 审计、JSONL 结构化日志；
// 进程树回收语义自 M1 A 段（Job Object，§6.6）落地后可断言（docs/PROBLEMS.md P1 已关闭）。
package harness

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

type lang int

const (
	langGo lang = iota
	langPy
	langNode
)

func (l lang) dir() string {
	switch l {
	case langGo:
		return "hello-go"
	case langPy:
		return "hello-py"
	default:
		return "hello-node"
	}
}

func (l lang) pluginID() string {
	switch l {
	case langGo:
		return "oct.hello-go"
	case langPy:
		return "oct.hello-py"
	default:
		return "oct.hello-node"
	}
}

func (l lang) label() string {
	switch l {
	case langGo:
		return "go"
	case langPy:
		return "py"
	default:
		return "node"
	}
}

// testCase 是一个用例（表驱动）。
type testCase struct {
	name   string
	lang   lang
	mode   string                          // HELLO_MODE
	setup  func(t *testing.T, root string) // startOctd 前装配（权限种子等）
	assert func(t *testing.T, inst *octdInstance, pluginID string)
}

var cases = []testCase{
	// ---- 正例：normal（含 echo RPC 断言，§5.6.2 <functions[].method>）----
	normalCase(langGo), normalCase(langPy), normalCase(langNode),
	// ---- 坏帧矩阵 §14.2 ----
	contaminateCase(langGo), contaminateCase(langPy), contaminateCase(langNode),
	oversizeCase(langGo), oversizeCase(langPy), oversizeCase(langNode),
	wrongtokenCase(langGo), wrongtokenCase(langPy), wrongtokenCase(langNode),
	silentCase(langGo), silentCase(langPy), silentCase(langNode),
	busyexceedCase(langGo), busyexceedCase(langPy), busyexceedCase(langNode),
	crashCase(langGo), crashCase(langPy), crashCase(langNode),
	// ---- T7 RPC 路由独立正例（字符串 id 字节级回显 + 中文回显，用户确认项）----
	t7EchoCase(),
	// ---- M1 P1 进程树回收（§6.6 Job Object，Windows only）----
	spawnTreeCase(),
	// ---- M1 P4 权限引擎（§13.2 声明-授权分离，E_PERMISSION_DENIED）----
	gateDeniedCase(),
	gateOkCase(),
}

// normalCase：握手 → running 事件 → echo（数字 id，断言 result 回显）→
// plugin.stop → stopped 审计（优雅退出）。
func normalCase(l lang) testCase {
	return testCase{
		name: fmt.Sprintf("normal-%s", l.label()),
		lang: l,
		mode: "normal",
		assert: func(t *testing.T, inst *octdInstance, pluginID string) {
			hc := inst.client
			if !hc.waitEventState("running", 1, 15*time.Second) {
				t.Fatalf("15s 内未收到 running 事件（握手失败？）")
			}
			// echo 业务方法：plugin.call 路由（§5.6 表 + §5.6.2 functions[].method）。
			resp, err := hc.call(42, "plugin.call", map[string]any{
				"pluginId": pluginID, "method": "echo", "params": map[string]any{"text": "normal-hello"},
			}, 10*time.Second)
			if err != nil {
				t.Fatalf("plugin.call echo: %v", err)
			}
			if resp.Error != nil {
				t.Fatalf("plugin.call echo 返回错误: %+v", resp.Error)
			}
			var result struct {
				Text string `json:"text"`
			}
			if err := json.Unmarshal(resp.Result, &result); err != nil || result.Text != "normal-hello" {
				t.Fatalf("echo result 回显失败: result=%s err=%v", resp.Result, err)
			}
			// 优雅停止：shutdown 请求 → 插件退出 → stopped 审计。
			if _, err := hc.call(43, "plugin.stop", map[string]any{"pluginId": pluginID}, 10*time.Second); err != nil {
				t.Fatalf("plugin.stop: %v", err)
			}
			if _, ok := waitAudit(t, inst.root, pluginID, "stopped", 15*time.Second); !ok {
				t.Fatalf("15s 内未出现 stopped 审计（优雅退出失败）")
			}
		},
	}
}

// t7EchoCase：T7 RPC 路由正例（go）。字符串 id 字节级原样回显（§5.1）+ 中文回显。
func t7EchoCase() testCase {
	return testCase{
		name: "T7-echo-rpc-go",
		lang: langGo,
		mode: "normal",
		assert: func(t *testing.T, inst *octdInstance, pluginID string) {
			hc := inst.client
			if !hc.waitEventState("running", 1, 15*time.Second) {
				t.Fatalf("15s 内未收到 running 事件")
			}
			id := "harness-T7-echo-中文-id"
			resp, err := hc.call(id, "plugin.call", map[string]any{
				"pluginId": pluginID, "method": "echo",
				"params": map[string]any{"text": "你好，SuperWare"},
			}, 10*time.Second)
			if err != nil {
				t.Fatalf("plugin.call echo: %v", err)
			}
			if resp.Error != nil {
				t.Fatalf("echo 返回错误: %+v", resp.Error)
			}
			// §5.1：id 字节级原样回显。
			if string(resp.ID) != `"`+id+`"` {
				t.Fatalf("id 未原样回显: got %s want %q", resp.ID, id)
			}
			var result struct {
				Text string `json:"text"`
			}
			if err := json.Unmarshal(resp.Result, &result); err != nil || result.Text != "你好，SuperWare" {
				t.Fatalf("中文回显失败: result=%s err=%v", resp.Result, err)
			}
			if _, err := hc.call("t7-stop", "plugin.stop", map[string]any{"pluginId": pluginID}, 10*time.Second); err != nil {
				t.Fatalf("plugin.stop: %v", err)
			}
		},
	}
}

// spawnTreeCase：M1 P1 进程树回收（§6.6）——插件 spawn 孙进程（cmd.exe→ping.exe，
// stdout 由插件引走防污染），plugin.stop 后断言孙进程随 Job 回收
// （PING.EXE 计数回到基线）。Windows only。
func spawnTreeCase() testCase {
	return testCase{
		name: "spawntree-go",
		lang: langGo,
		mode: "spawntree",
		assert: func(t *testing.T, inst *octdInstance, pluginID string) {
			if runtime.GOOS != "windows" {
				t.Skip("进程树回收断言依赖 Windows Job Object（§6.6）")
			}
			hc := inst.client
			base := pingCount(t)
			if !hc.waitEventState("running", 1, 15*time.Second) {
				t.Fatalf("15s 内未收到 running 事件")
			}
			// 孙进程（ping.exe）已随插件派生出现。
			waitPingCond(t, func(c int) bool { return c > base }, 15*time.Second)
			if _, err := hc.call("st", "plugin.stop", map[string]any{"pluginId": pluginID}, 10*time.Second); err != nil {
				t.Fatalf("plugin.stop: %v", err)
			}
			if _, ok := waitAudit(t, inst.root, pluginID, "stopped", 15*time.Second); !ok {
				t.Fatalf("15s 内未出现 stopped 审计")
			}
			// §6.6：插件退出后 Job 句柄关闭（KILL_ON_JOB_CLOSE 兜底）→ 孙进程消失。
			waitPingCond(t, func(c int) bool { return c <= base }, 15*time.Second)
		},
	}
}

// pingCount 统计系统内 PING.EXE 进程数（孙进程回收断言）。
func pingCount(t *testing.T) int {
	t.Helper()
	out, err := exec.Command("tasklist", "/FI", "IMAGENAME eq PING.EXE", "/NH", "/FO", "CSV").Output()
	if err != nil {
		t.Fatalf("tasklist: %v", err)
	}
	return strings.Count(string(out), "PING.EXE")
}

// waitPingCond 轮询等待 ping 计数满足条件。
func waitPingCond(t *testing.T, cond func(int) bool, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond(pingCount(t)) {
			return
		}
		time.Sleep(300 * time.Millisecond)
	}
	t.Fatalf("%v 内 ping 计数未达预期（当前 %d）", timeout, pingCount(t))
}

// gateDeniedCase：M1 P4 权限引擎（§13.2）——manifest 声明 file_read 但
// perms.json 未授权 → gate.file_read 返回 E_PERMISSION_DENIED，插件经
// event.emit 上报；进程不被杀，stop 正常。
func gateDeniedCase() testCase {
	return testCase{
		name: "gate-denied-go",
		lang: langGo,
		mode: "gatefile",
		assert: func(t *testing.T, inst *octdInstance, pluginID string) {
			hc := inst.client
			if !hc.waitEventState("running", 1, 15*time.Second) {
				t.Fatalf("15s 内未收到 running 事件")
			}
			data, ok := waitEventData(t, hc, "gate-file-read-denied", 10*time.Second)
			if !ok {
				t.Fatalf("10s 内未收到 gate-file-read-denied 事件（未授权的 file_read 应被拒）")
			}
			var d struct {
				Diag string `json:"diag"`
			}
			if err := json.Unmarshal(data, &d); err != nil || d.Diag != "E_PERMISSION_DENIED" {
				t.Fatalf("拒绝事件 diag 应为 E_PERMISSION_DENIED: data=%s err=%v", data, err)
			}
			if _, err := hc.call("gd-stop", "plugin.stop", map[string]any{"pluginId": pluginID}, 10*time.Second); err != nil {
				t.Fatalf("plugin.stop: %v", err)
			}
		},
	}
}

// gateOkCase：M1 P4 权限引擎（§13.2）——perms.json 预授权 file_read 后
// gate.file_read 成功，插件经 event.emit 上报读到的内容。
func gateOkCase() testCase {
	return testCase{
		name: "gate-ok-go",
		lang: langGo,
		mode: "gatefile",
		setup: func(t *testing.T, root string) {
			t.Helper()
			// 第一方授权种子（§15.1 state/perms.json 形态）。
			state := filepath.Join(root, "state")
			if err := os.MkdirAll(state, 0o755); err != nil {
				t.Fatal(err)
			}
			permsDoc := map[string]any{
				"grants": map[string][]string{"oct.hello-go": {"file_read"}},
			}
			b, _ := json.Marshal(permsDoc)
			if err := os.WriteFile(filepath.Join(state, "perms.json"), b, 0o644); err != nil {
				t.Fatal(err)
			}
			// gate.file_read 目标文件（OCT_PLUGIN_DATA）。
			dataDir := filepath.Join(state, "plugins", "oct.hello-go")
			if err := os.MkdirAll(dataDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dataDir, "hello-data.txt"), []byte("gate-ok-content"), 0o644); err != nil {
				t.Fatal(err)
			}
		},
		assert: func(t *testing.T, inst *octdInstance, pluginID string) {
			hc := inst.client
			if !hc.waitEventState("running", 1, 15*time.Second) {
				t.Fatalf("15s 内未收到 running 事件")
			}
			data, ok := waitEventData(t, hc, "gate-file-read-ok", 10*time.Second)
			if !ok {
				t.Fatalf("10s 内未收到 gate-file-read-ok 事件（授权后 file_read 应放行）")
			}
			var d struct {
				Content string `json:"content"`
			}
			if err := json.Unmarshal(data, &d); err != nil || d.Content != "gate-ok-content" {
				t.Fatalf("gate 读取内容不符: data=%s err=%v", data, err)
			}
			if _, err := hc.call("go-stop", "plugin.stop", map[string]any{"pluginId": pluginID}, 10*time.Second); err != nil {
				t.Fatalf("plugin.stop: %v", err)
			}
		},
	}
}

// waitEventData 等待指定 type 的自定义事件（插件 event.emit → 内核广播），
// 返回事件 data（§5.7）。
func waitEventData(t *testing.T, hc *hostClient, typ string, timeout time.Duration) (json.RawMessage, bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		hc.seenMu.Lock()
		for _, e := range hc.seen {
			var p struct {
				Type string          `json:"type"`
				Data json.RawMessage `json:"data"`
			}
			if json.Unmarshal(e.Params, &p) == nil && p.Type == typ {
				hc.seenMu.Unlock()
				return p.Data, true
			}
		}
		hc.seenMu.Unlock()
		time.Sleep(200 * time.Millisecond)
	}
	return nil, false
}

// contaminateCase：§5.2-8 握手前 stdout 打印非 JSON → E_STDOUT_CONTAMINATED
// 终止 + 日志回显前 200 字节 + 插件 id。
func contaminateCase(l lang) testCase {
	return testCase{
		name: fmt.Sprintf("contaminate-%s", l.label()),
		lang: l,
		mode: "contaminate",
		assert: func(t *testing.T, inst *octdInstance, pluginID string) {
			// JSONL 断言：diag=E_STDOUT_CONTAMINATED + fields.line 含污染行前 200 字节特征
			// + fields.pluginId 回显（§5.2-8：回显前 200 字节与插件 id）。
			if !waitJSONL(t, inst.root, 15*time.Second, "E_STDOUT_CONTAMINATED", "line", "LOG: hello-", "") {
				t.Fatalf("15s 内 JSONL 未出现 E_STDOUT_CONTAMINATED + 污染行回显")
			}
			if !waitJSONL(t, inst.root, 5*time.Second, "E_STDOUT_CONTAMINATED", "pluginId", pluginID, "") {
				t.Fatalf("JSONL 污染条目缺 pluginId 回显（§5.2-8）")
			}
			// 审计同记（OnCrash 消费 killDiag）。
			if _, ok := waitAudit(t, inst.root, pluginID, "E_STDOUT_CONTAMINATED", 15*time.Second); !ok {
				t.Fatalf("registry 审计未出现 E_STDOUT_CONTAMINATED")
			}
		},
	}
}

// oversizeCase：§5.2-7 >8MB 行截断丢弃不终止 → 随后握手成功（running 事件）
// + E_FRAME_TOO_LARGE warn 日志。
func oversizeCase(l lang) testCase {
	return testCase{
		name: fmt.Sprintf("oversize-%s", l.label()),
		lang: l,
		mode: "oversize",
		assert: func(t *testing.T, inst *octdInstance, pluginID string) {
			hc := inst.client
			// 握手成功 = 截断后读循环未终止（§5.2-7）。
			if !hc.waitEventState("running", 1, 20*time.Second) {
				t.Fatalf("20s 内未收到 running 事件（截断误杀？）")
			}
			if !waitJSONL(t, inst.root, 10*time.Second, "E_FRAME_TOO_LARGE", "", "", "截断") {
				t.Fatalf("JSONL 未出现超长行截断 warn（§5.2-7）")
			}
			if _, err := hc.call(7, "plugin.stop", map[string]any{"pluginId": pluginID}, 10*time.Second); err != nil {
				t.Fatalf("plugin.stop: %v", err)
			}
		},
	}
}

// wrongtokenCase：§5.3 token 不符 → E_HANDSHAKE_REJECTED + 安全事件（JSONL
// fields.security=true）。
func wrongtokenCase(l lang) testCase {
	return testCase{
		name: fmt.Sprintf("wrongtoken-%s", l.label()),
		lang: l,
		mode: "wrongtoken",
		assert: func(t *testing.T, inst *octdInstance, pluginID string) {
			if !waitJSONL(t, inst.root, 15*time.Second, "E_HANDSHAKE_REJECTED", "security", "true", "安全事件") {
				t.Fatalf("15s 内 JSONL 未出现 E_HANDSHAKE_REJECTED 安全事件（§5.3）")
			}
			if _, ok := waitAudit(t, inst.root, pluginID, "E_HANDSHAKE_REJECTED", 15*time.Second); !ok {
				t.Fatalf("registry 审计未出现 E_HANDSHAKE_REJECTED")
			}
		},
	}
}

// silentCase：§5.3 5s 无首帧 → E_HANDSHAKE_TIMEOUT（审计出现即 PASS；backoff
// 重试链按 §6.4 继续，harness 不等其耗尽）。
func silentCase(l lang) testCase {
	return testCase{
		name: fmt.Sprintf("silent-%s", l.label()),
		lang: l,
		mode: "silent",
		assert: func(t *testing.T, inst *octdInstance, pluginID string) {
			if _, ok := waitAudit(t, inst.root, pluginID, "E_HANDSHAKE_TIMEOUT", 20*time.Second); !ok {
				t.Fatalf("20s 内审计未出现 E_HANDSHAKE_TIMEOUT（§5.3 5s 超时）")
			}
		},
	}
}

// busyexceedCase：§6.5 规则 2 busy 超限 → 强 ping 无响应 → Kill +
// E_BUSY_TIMEOUT（busy 1500ms + 强 ping 2s + 巡检节拍，~10s 内）。
func busyexceedCase(l lang) testCase {
	return testCase{
		name: fmt.Sprintf("busyexceed-%s", l.label()),
		lang: l,
		mode: "busyexceed",
		assert: func(t *testing.T, inst *octdInstance, pluginID string) {
			hc := inst.client
			if !hc.waitEventState("running", 1, 15*time.Second) {
				t.Fatalf("15s 内未收到 running 事件")
			}
			if !waitJSONL(t, inst.root, 15*time.Second, "E_BUSY_TIMEOUT", "pluginId", pluginID, "") {
				t.Fatalf("15s 内 JSONL 未出现 E_BUSY_TIMEOUT（§6.5 规则 2）")
			}
			if _, ok := waitAudit(t, inst.root, pluginID, "E_BUSY_TIMEOUT", 15*time.Second); !ok {
				t.Fatalf("registry 审计未出现 E_BUSY_TIMEOUT")
			}
		},
	}
}

// crashCase：§6.4 握手后 exit(1) → crashed 审计（detail 含 exit code 1）→
// 退避重启（500ms 基数）→ 二次握手成功（第二个 running 事件）。
func crashCase(l lang) testCase {
	return testCase{
		name: fmt.Sprintf("crash-%s", l.label()),
		lang: l,
		mode: "crash",
		assert: func(t *testing.T, inst *octdInstance, pluginID string) {
			hc := inst.client
			// 第一次 running（crash 前握手）。
			if !hc.waitEventState("running", 1, 15*time.Second) {
				t.Fatalf("15s 内未收到第一次 running 事件")
			}
			// crashed 审计 + 退出码 1（§6.4 非白名单退出码）。
			if !waitAuditDetail(t, inst.root, pluginID, "crashed", "exit code 1", 15*time.Second) {
				t.Fatalf("15s 内审计未出现 crashed/exit code 1")
			}
			// §6.4 退避重启 → 二次握手成功（marker 已写 → normal 行为）。
			if !hc.waitEventState("running", 2, 30*time.Second) {
				t.Fatalf("30s 内未收到第二次 running 事件（退避重启失败？）")
			}
			if _, err := hc.call(9, "plugin.stop", map[string]any{"pluginId": pluginID}, 10*time.Second); err != nil {
				t.Fatalf("plugin.stop: %v", err)
			}
		},
	}
}
