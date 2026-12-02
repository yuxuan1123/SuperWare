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
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"superware/kernel/pkg/processes"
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
	name     string
	lang     lang
	mode     string                          // HELLO_MODE
	setup    func(t *testing.T, root string) // startOctd 前装配（权限种子等）
	envPatch map[string]string               // startOctd 环境覆盖（PATH 污染模拟等）
	assert   func(t *testing.T, inst *octdInstance, pluginID string)
	// skipAutoStart：跳过 runCase 公共驱动的 plugin.start（P1 lazy 按需
	// 拉起用例需在未运行状态下直接 plugin.call）。
	skipAutoStart bool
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
	// ---- M1 D 段 P2 依赖 Provider（§8.1–8.3 e2e）----
	depsPyCase(),
	depsMissingPyCase(),
	depsParallelCase(),
	// ---- M1 E 段 P6 busy 合规巡检（§6.5-3 E_BUSY_UNDECLARED）----
	busyUndeclaredCase(),
	busyDeclaredCase(),
	// ---- M1 F 段 P7 RPC 参数 JSON Schema 校验（§5.6 MUST，-32602）----
	invalidParamsCase(),
	// ---- M1 G 段 P8 kernel.stats（§5.6 表）----
	statsCase(),
	// ---- P1（E 段验收后）：lazy 按需拉起（§7.3 + §5.8 处置「按需拉起」）----
	lazyCallCase(),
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

// spawnTreeCase：M1 P1 进程树回收（§6.6）——插件 spawn 孙进程
// （自身二进制派生，零外部命令：插件→--spawn-tree-child→--spawn-tree-grandchild，
// stdout 由插件引走防污染；PROBLEMS.md P7），plugin.stop 后断言孙进程随 Job
// 回收（OCT.HELLO-GO.EXE 计数回到基线）。Windows only。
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
			base := helloBinCount(t)
			if !hc.waitEventState("running", 1, 15*time.Second) {
				t.Fatalf("15s 内未收到 running 事件")
			}
			// 子/孙进程（同二进制）已随插件派生出现。
			waitHelloCond(t, func(c int) bool { return c > base }, 15*time.Second)
			if _, err := hc.call("st", "plugin.stop", map[string]any{"pluginId": pluginID}, 10*time.Second); err != nil {
				t.Fatalf("plugin.stop: %v", err)
			}
			if _, ok := waitAudit(t, inst.root, pluginID, "stopped", 15*time.Second); !ok {
				t.Fatalf("15s 内未出现 stopped 审计")
			}
			// §6.6：插件退出后 Job 句柄关闭（KILL_ON_JOB_CLOSE 兜底）→ 孙进程消失。
			waitHelloCond(t, func(c int) bool { return c <= base }, 15*time.Second)
		},
	}
}

// helloBinCount 统计 oct.hello-go.exe 进程数（孙进程回收断言；
// 插件、子、孙同二进制）。原生枚举（CreateToolhelp32Snapshot），
// 不依赖外部命令（测试自包含）。
func helloBinCount(t *testing.T) int {
	t.Helper()
	return processes.Count("OCT.HELLO-GO.EXE")
}

// waitHelloCond 轮询等待 hello-go 二进制计数满足条件。
func waitHelloCond(t *testing.T, cond func(int) bool, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond(helloBinCount(t)) {
			return
		}
		time.Sleep(300 * time.Millisecond)
	}
	t.Fatalf("%v 内 oct.hello-go.exe 计数未达预期（当前 %d）", timeout, helloBinCount(t))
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

// countEventType 统计 seen 事件流中指定 type 的数量（§5.7）。
func countEventType(hc *hostClient, typ string) int {
	hc.seenMu.Lock()
	defer hc.seenMu.Unlock()
	n := 0
	for _, e := range hc.seen {
		var p struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(e.Params, &p) == nil && p.Type == typ {
			n++
		}
	}
	return n
}

// eventIndex 找事件流中首个匹配（type + data 字段）的下标。
func eventIndex(hc *hostClient, typ string, match func(map[string]any) bool) int {
	hc.seenMu.Lock()
	defer hc.seenMu.Unlock()
	for i, e := range hc.seen {
		var p struct {
			Type string         `json:"type"`
			Data map[string]any `json:"data"`
		}
		if json.Unmarshal(e.Params, &p) == nil && p.Type == typ && (match == nil || match(p.Data)) {
			return i
		}
	}
	return -1
}

// depsPyCase：M1 P2 e2e 主路径（§8.3）——首次启动后台安装
// （preparing→ready + 进度广播）→ venv 落 runtime/py-<ver>-<lockHash8>/ →
// stop 后二次启动缓存复用（无再次安装）。
func depsPyCase() testCase {
	return testCase{
		name: "deps-py",
		lang: langPy,
		mode: "normal",
		assert: func(t *testing.T, inst *octdInstance, pluginID string) {
			hc := inst.client
			// ① 首次启动：后台安装完成后自动转启动（§8.3 MUST）。
			if !hc.waitEventState("running", 1, 90*time.Second) {
				t.Fatalf("90s 内未收到 running（首次依赖安装 → 自动转启动失败？）")
			}
			// ② 进度广播 plugin.deps.progress（§8.3）。
			if countEventType(hc, "plugin.deps.progress") == 0 {
				t.Fatalf("未收到 plugin.deps.progress 事件")
			}
			// ③ registry：depsState=ready + cacheDir 模式 py-<ver>-<hash8>。
			reg := readRegistry(t, inst.root)
			rec := reg.Plugins[pluginID]
			if rec.DepsState != "ready" {
				t.Fatalf("depsState 应为 ready，实际 %q", rec.DepsState)
			}
			if !strings.HasPrefix(rec.CacheDir, "py-") || len(rec.CacheDir) < len("py-3.12-")+8 {
				t.Fatalf("cacheDir 模式不符 py-<ver>-<lockHash8>: %q", rec.CacheDir)
			}
			// ④ venv 落 runtime/<cacheDir>/（§8.4 布局）。
			venvPython := filepath.Join(inst.root, "runtime", rec.CacheDir, "Scripts", "python.exe")
			if st, err := os.Stat(venvPython); err != nil || st.IsDir() {
				t.Fatalf("venv 未落在 runtime/%s: %v", rec.CacheDir, err)
			}
			// ⑤ 业务验证：echo 经 venv 解释器跑通。
			resp, err := hc.call(101, "plugin.call", map[string]any{
				"pluginId": pluginID, "method": "echo", "params": map[string]any{"text": "deps-hello"},
			}, 10*time.Second)
			if err != nil || resp.Error != nil {
				t.Fatalf("plugin.call echo: err=%v respErr=%+v", err, resp.Error)
			}
			// ⑥ 二次启动缓存复用：stop → 等 registry stopped → start，
			// 无新增安装（无 progress 事件增量）。
			if _, err := hc.call(102, "plugin.stop", map[string]any{"pluginId": pluginID}, 10*time.Second); err != nil {
				t.Fatalf("plugin.stop: %v", err)
			}
			// stop 响应 ≠ 停止完成：等 registry 状态落 stopped 再二次启动。
			if !waitRegistryState(t, inst.root, pluginID, "stopped", 15*time.Second) {
				t.Fatalf("15s 内 registry 未落 stopped")
			}
			progressBefore := countEventType(hc, "plugin.deps.progress")
			if _, err := hc.call(103, "plugin.start", map[string]any{"pluginId": pluginID}, 10*time.Second); err != nil {
				t.Fatalf("plugin.start: %v", err)
			}
			if !hc.waitEventState("running", 2, 30*time.Second) {
				t.Fatalf("30s 内未收到第二次 running（缓存复用启动失败？）")
			}
			if got := countEventType(hc, "plugin.deps.progress"); got != progressBefore {
				t.Fatalf("二次启动应缓存复用（无安装），progress 事件 %d → %d", progressBefore, got)
			}
		},
	}
}

// depsMissingPyCase：M1 P2 无 uv 环境（PATH 污染模拟）→ E_DEPS_MISSING +
// depsState:error（§8.3 重试后 disabled）。
func depsMissingPyCase() testCase {
	return testCase{
		name: "deps-missing-py",
		lang: langPy,
		mode: "normal",
		envPatch: map[string]string{
			"PATH":      "", // runCase 替换为空目录（无 uv/python）
			"OCTRUN_UV": "", // 显式清空（继承环境不可控）
		},
		assert: func(t *testing.T, inst *octdInstance, pluginID string) {
			if _, ok := waitAudit(t, inst.root, pluginID, "E_DEPENDENCY_ERROR", 60*time.Second); !ok {
				t.Fatalf("60s 内未出现 E_DEPENDENCY_ERROR 审计（无 uv 环境应安装失败）")
			}
			reg := readRegistry(t, inst.root)
			if reg.Plugins[pluginID].DepsState != "error" {
				t.Fatalf("depsState 应为 error，实际 %q", reg.Plugins[pluginID].DepsState)
			}
			if inst.client.waitEventState("running", 1, 2*time.Second) {
				t.Fatalf("依赖失败后不得进入 running")
			}
		},
	}
}

// depsParallelCase：M1 P2 安装不阻塞其他插件（§8.3 MUST）——慢安装的
// hello-py 与 noop 直跑的 hello-go 同 root，go 的 running 先于 py 依赖完成。
func depsParallelCase() testCase {
	return testCase{
		name: "deps-parallel",
		lang: langPy,
		mode: "normal",
		setup: func(t *testing.T, root string) {
			t.Helper()
			// 同 root 再装配 hello-go（noop Provider，无依赖面）。
			dst := filepath.Join(root, "plugins", "oct.hello-go")
			if err := os.MkdirAll(dst, 0o755); err != nil {
				t.Fatal(err)
			}
			for src, name := range map[string]string{
				goExe: "oct.hello-go.exe",
				filepath.Join(repoRoot, "examples", "hello-go", "manifest.json"): "manifest.json",
			} {
				b, err := os.ReadFile(src)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dst, name), b, 0o755); err != nil {
					t.Fatal(err)
				}
			}
		},
		assert: func(t *testing.T, inst *octdInstance, pluginID string) {
			hc := inst.client
			// 先拉起 hello-py（触发后台安装），立即拉起 hello-go（noop 直跑）。
			if _, err := hc.call(201, "plugin.start", map[string]any{"pluginId": pluginID}, 10*time.Second); err != nil {
				t.Fatalf("plugin.start(py): %v", err)
			}
			if _, err := hc.call(202, "plugin.start", map[string]any{"pluginId": "oct.hello-go"}, 10*time.Second); err != nil {
				t.Fatalf("plugin.start(go): %v", err)
			}
			// go（noop）在 py 依赖安装完成前已 running。
			goIdx := -1
			pyDoneIdx := -1
			deadline := time.Now().Add(90 * time.Second)
			for time.Now().Before(deadline) {
				if goIdx < 0 {
					goIdx = eventIndex(hc, "plugin.state", func(d map[string]any) bool {
						return d["pluginId"] == "oct.hello-go" && d["state"] == "running"
					})
				}
				if pyDoneIdx < 0 {
					pyDoneIdx = eventIndex(hc, "plugin.deps.progress", func(d map[string]any) bool {
						return d["pluginId"] == pluginID && d["phase"] == "done"
					})
				}
				if goIdx >= 0 && pyDoneIdx >= 0 {
					break
				}
				time.Sleep(200 * time.Millisecond)
			}
			if goIdx < 0 {
				t.Fatalf("hello-go 未 running（noop 直跑不依赖安装）")
			}
			if pyDoneIdx < 0 {
				t.Fatalf("hello-py 依赖安装未完成（done 事件缺失）")
			}
			if goIdx >= pyDoneIdx {
				t.Fatalf("安装阻塞断言失败：go running 事件（#%d）应在 py 依赖完成（#%d）之前", goIdx, pyDoneIdx)
			}
			// 两者最终都 running。
			if !hc.waitEventState("running", 2, 60*time.Second) {
				t.Fatalf("两插件均未 running")
			}
		},
	}
}

// busyUndeclaredCase：M1 P6 busy 合规巡检（§6.5-3）——echo 挂 5s 不声明
// busy（manifest request_timeout_ms=2000 → 阈值 1s）→ 内核超时返回
// E_TIMEOUT、巡检告警 E_BUSY_UNDECLARED（JSONL + audit + plugin.health），
// 但 warn 级不杀进程：长任务完成后 echo 依旧可用。
func busyUndeclaredCase() testCase {
	return testCase{
		name: "busy-undeclared-go",
		lang: langGo,
		mode: "echo-slow",
		assert: func(t *testing.T, inst *octdInstance, pluginID string) {
			hc := inst.client
			if !hc.waitEventState("running", 1, 15*time.Second) {
				t.Fatalf("15s 内未收到 running 事件")
			}
			// ① 调用超时（request_timeout_ms=2000 < echo 挂 5s）→ E_TIMEOUT。
			resp, err := hc.call(301, "plugin.call", map[string]any{
				"pluginId": pluginID, "method": "echo", "params": map[string]any{"text": "slow"},
			}, 10*time.Second)
			if err != nil {
				t.Fatalf("plugin.call: %v", err)
			}
			if resp.Error == nil || resp.Error.Code != -32001 {
				t.Fatalf("慢调用应 E_TIMEOUT(-32001)，实际 %+v", resp.Error)
			}
			// ② 巡检告警：JSONL + audit + plugin.health（§6.5-3）。
			if !waitJSONL(t, inst.root, 20*time.Second, "E_BUSY_UNDECLARED", "pluginId", pluginID, "") {
				t.Fatalf("20s 内 JSONL 未出现 E_BUSY_UNDECLARED（§6.5-3）")
			}
			if _, ok := waitAudit(t, inst.root, pluginID, "E_BUSY_UNDECLARED", 20*time.Second); !ok {
				t.Fatalf("registry 审计未出现 E_BUSY_UNDECLARED")
			}
			data, ok := waitEventData(t, hc, "plugin.health", 20*time.Second)
			if !ok {
				t.Fatalf("20s 内未收到 plugin.health 事件（busy_undeclared）")
			}
			var d struct {
				Status string `json:"status"`
			}
			if json.Unmarshal(data, &d) != nil || d.Status != "busy_undeclared" {
				t.Fatalf("plugin.health 内容不符: %s", data)
			}
			// ③ warn 级不杀：等慢调用完成（5s）后 echo 仍可用。
			time.Sleep(4 * time.Second)
			resp2, err := hc.call(302, "plugin.call", map[string]any{
				"pluginId": pluginID, "method": "echo", "params": map[string]any{"text": "after"},
			}, 10*time.Second)
			if err != nil || resp2.Error != nil {
				t.Fatalf("warn 巡检不得终止进程，二次 echo 失败: err=%v respErr=%+v", err, resp2.Error)
			}
			if _, err := hc.call(303, "plugin.stop", map[string]any{"pluginId": pluginID}, 10*time.Second); err != nil {
				t.Fatalf("plugin.stop: %v", err)
			}
		},
	}
}

// busyDeclaredCase：M1 P6 对照（§6.5-3）——echo 挂 5s 但先声明 busy →
// 巡检豁免：无 E_BUSY_UNDECLARED 告警（JSONL/audit/health 均无），
// 进程存活。
func busyDeclaredCase() testCase {
	return testCase{
		name: "busy-declared-go",
		lang: langGo,
		mode: "echo-slow-busy",
		assert: func(t *testing.T, inst *octdInstance, pluginID string) {
			hc := inst.client
			if !hc.waitEventState("running", 1, 15*time.Second) {
				t.Fatalf("15s 内未收到 running 事件")
			}
			resp, err := hc.call(311, "plugin.call", map[string]any{
				"pluginId": pluginID, "method": "echo", "params": map[string]any{"text": "slow"},
			}, 10*time.Second)
			if err != nil {
				t.Fatalf("plugin.call: %v", err)
			}
			if resp.Error == nil || resp.Error.Code != -32001 {
				t.Fatalf("慢调用应 E_TIMEOUT(-32001)，实际 %+v", resp.Error)
			}
			// 覆盖整个巡检窗口（慢调用 5s + 余量）后断言零告警。
			time.Sleep(5 * time.Second)
			if scanJSONL(inst.root, "E_BUSY_UNDECLARED", "", "", "") {
				t.Fatalf("已声明 busy 必须豁免，JSONL 出现 E_BUSY_UNDECLARED")
			}
			if got := countEventType(hc, "plugin.health"); got != 0 {
				t.Fatalf("已声明 busy 必须豁免，收到 %d 条 plugin.health 事件", got)
			}
			reg := readRegistry(t, inst.root)
			for _, a := range reg.Plugins[pluginID].Audit {
				if a.Evt == "E_BUSY_UNDECLARED" {
					t.Fatalf("已声明 busy 必须豁免，审计出现 E_BUSY_UNDECLARED: %s", a.Detail)
				}
			}
			// 进程存活且功能正常。
			resp2, err := hc.call(312, "plugin.call", map[string]any{
				"pluginId": pluginID, "method": "echo", "params": map[string]any{"text": "after"},
			}, 10*time.Second)
			if err != nil || resp2.Error != nil {
				t.Fatalf("豁免路径进程不得终止，二次 echo 失败: err=%v respErr=%+v", err, resp2.Error)
			}
			if _, err := hc.call(313, "plugin.stop", map[string]any{"pluginId": pluginID}, 10*time.Second); err != nil {
				t.Fatalf("plugin.stop: %v", err)
			}
		},
	}
}

// invalidParamsCase：M1 P7 RPC 参数 JSON Schema 校验（§5.6 MUST）——
// plugin.call 缺 pluginId → -32602 E_INVALID_PARAMS（schema 驱动，替代
// M0 手工校验）；plugin.start 带未知字段 → 同样 -32602（M0 未拦截的
// 新能力，additionalProperties:false）。
func invalidParamsCase() testCase {
	return testCase{
		name: "invalid-params-go",
		lang: langGo,
		mode: "normal",
		assert: func(t *testing.T, inst *octdInstance, pluginID string) {
			hc := inst.client
			if !hc.waitEventState("running", 1, 15*time.Second) {
				t.Fatalf("15s 内未收到 running 事件")
			}
			// ① plugin.call 缺 pluginId → -32602。
			resp, err := hc.call(401, "plugin.call", map[string]any{
				"method": "echo", "params": map[string]any{"text": "x"},
			}, 10*time.Second)
			if err != nil {
				t.Fatalf("plugin.call: %v", err)
			}
			if resp.Error == nil || resp.Error.Code != -32602 {
				t.Fatalf("plugin.call 缺 pluginId 应 -32602 E_INVALID_PARAMS，实际 %+v", resp.Error)
			}
			// ② plugin.start 带未知字段 → -32602（schema 先于业务路由）。
			resp2, err := hc.call(402, "plugin.start", map[string]any{
				"pluginId": pluginID, "bogus": 1,
			}, 10*time.Second)
			if err != nil {
				t.Fatalf("plugin.start: %v", err)
			}
			if resp2.Error == nil || resp2.Error.Code != -32602 {
				t.Fatalf("plugin.start 未知字段应 -32602 E_INVALID_PARAMS，实际 %+v", resp2.Error)
			}
			// ③ 合法调用不受影响（校验不误伤）。
			resp3, err := hc.call(403, "plugin.call", map[string]any{
				"pluginId": pluginID, "method": "echo", "params": map[string]any{"text": "ok"},
			}, 10*time.Second)
			if err != nil || resp3.Error != nil {
				t.Fatalf("合法调用被误伤: err=%v respErr=%+v", err, resp3.Error)
			}
			if _, err := hc.call(404, "plugin.stop", map[string]any{"pluginId": pluginID}, 10*time.Second); err != nil {
				t.Fatalf("plugin.stop: %v", err)
			}
		},
	}
}

// statsCase：M1 P8 kernel.stats（§5.6 表）——hello-go running 后
// {plugins:1,running:1,memBytes>0}（memBytes 来自 Job 峰值内存查询，A 段）。
// 空 root 的 {0,0} 断言在 harness_test.go TestKernelStatsEmpty；
// crashed24h ≥ 1 断言并入 crash 用例（crashCase）。
func statsCase() testCase {
	return testCase{
		name: "stats-go",
		lang: langGo,
		mode: "normal",
		assert: func(t *testing.T, inst *octdInstance, pluginID string) {
			hc := inst.client
			if !hc.waitEventState("running", 1, 15*time.Second) {
				t.Fatalf("15s 内未收到 running 事件")
			}
			resp, err := hc.call(501, "kernel.stats", map[string]any{}, 10*time.Second)
			if err != nil {
				t.Fatalf("kernel.stats: %v", err)
			}
			if resp.Error != nil {
				t.Fatalf("kernel.stats 返回错误: %+v", resp.Error)
			}
			var st struct {
				Plugins    int   `json:"plugins"`
				Running    int   `json:"running"`
				Crashes24h int   `json:"crashes24h"`
				MemBytes   int64 `json:"memBytes"`
			}
			if err := json.Unmarshal(resp.Result, &st); err != nil {
				t.Fatalf("stats result 解析: %v", err)
			}
			if st.Plugins != 1 || st.Running != 1 {
				t.Fatalf("stats 应 {plugins:1,running:1}，实际 %+v", st)
			}
			if st.MemBytes <= 0 {
				t.Fatalf("memBytes 应 >0（Job 峰值内存查询），实际 %d", st.MemBytes)
			}
			if _, err := hc.call(502, "plugin.stop", map[string]any{"pluginId": pluginID}, 10*time.Second); err != nil {
				t.Fatalf("plugin.stop: %v", err)
			}
		},
	}
}

// lazyCallCase：P1（E 段验收后）lazy 按需拉起（§7.3「首次调用/触发才
// 拉起」+ §5.8 E_PLUGIN_DOWN 处置「按需拉起」）——不先 plugin.start、
// 直接 plugin.call → 内核自动拉起并返回结果（不得返回 E_PLUGIN_DOWN）。
func lazyCallCase() testCase {
	return testCase{
		name:          "lazy-call-go",
		lang:          langGo,
		mode:          "normal",
		skipAutoStart: true,
		assert: func(t *testing.T, inst *octdInstance, pluginID string) {
			hc := inst.client
			// 前置：lazy 插件在 plugin.call 前不得自动 running（StartAll 只登记）。
			if hc.waitEventState("running", 1, 1500*time.Millisecond) {
				t.Fatalf("lazy 插件在 plugin.call 前不得自动 running")
			}
			// 直接 plugin.call → 内核按需拉起（§7.3）+ 路由业务调用。
			resp, err := hc.call(601, "plugin.call", map[string]any{
				"pluginId": pluginID, "method": "echo", "params": map[string]any{"text": "lazy-hello"},
			}, 15*time.Second)
			if err != nil {
				t.Fatalf("plugin.call: %v", err)
			}
			if resp.Error != nil {
				t.Fatalf("lazy 按需拉起后调用不得失败（返回 E_PLUGIN_DOWN 即拉起失败）: %+v", resp.Error)
			}
			var result struct {
				Text string `json:"text"`
			}
			if err := json.Unmarshal(resp.Result, &result); err != nil || result.Text != "lazy-hello" {
				t.Fatalf("echo 回显失败: result=%s err=%v", resp.Result, err)
			}
			// 拉起后 running 事件已广播（§5.7 状态广播）。
			if !hc.waitEventState("running", 1, 5*time.Second) {
				t.Fatalf("按需拉起后未收到 running 事件")
			}
			if _, err := hc.call(602, "plugin.stop", map[string]any{"pluginId": pluginID}, 10*time.Second); err != nil {
				t.Fatalf("plugin.stop: %v", err)
			}
		},
	}
}

// waitRegistryState 轮询 registry 中插件状态（§6.8 最近状态缓存）。
func waitRegistryState(t *testing.T, root, pluginID, state string, timeout time.Duration) bool {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		d := readRegistry(t, root)
		if d.Plugins[pluginID].State == state {
			return true
		}
		time.Sleep(200 * time.Millisecond)
	}
	return false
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
// G 段加固：首次等待失败时仅当现场为 E_HANDSHAKE_TIMEOUT（内核已自动
// 500ms 重启）给一次等待重试——机器态 CPU 饥饿击穿 6s 握手窗口的 flaky
// 处置（PROBLEMS 登记；非握手超时原因仍直判失败）。
func oversizeCase(l lang) testCase {
	return testCase{
		name: fmt.Sprintf("oversize-%s", l.label()),
		lang: l,
		mode: "oversize",
		assert: func(t *testing.T, inst *octdInstance, pluginID string) {
			hc := inst.client
			// 握手成功 = 截断后读循环未终止（§5.2-7）。
			if !hc.waitEventState("running", 1, 20*time.Second) {
				if _, ok := waitAudit(t, inst.root, pluginID, "E_HANDSHAKE_TIMEOUT", 5*time.Second); !ok {
					t.Fatalf("20s 内未收到 running 事件（截断误杀？且无握手超时审计）")
				}
				if !hc.waitEventState("running", 1, 20*time.Second) {
					t.Fatalf("握手超时重试后 20s 内仍未收到 running 事件")
				}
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
			// kernel.stats：crashes24h ≥ 1（§5.6 表，M1 P8）。
			resp, err := hc.call(10, "kernel.stats", map[string]any{}, 10*time.Second)
			if err == nil && resp.Error == nil {
				var st struct {
					Crashes24h int `json:"crashes24h"`
				}
				if json.Unmarshal(resp.Result, &st) == nil && st.Crashes24h < 1 {
					t.Fatalf("crashed 审计后 crashes24h 应 ≥ 1，实际 %d", st.Crashes24h)
				}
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
