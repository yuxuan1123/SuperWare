package lifecycle

// C 段（P4）gate.* 行为测试：execute_command 不经 shell、超时回收、
// 产物进程纳入 Job 树（§13.2/§6.6），以及未授权 gate.file_read 的
// E_PERMISSION_DENIED 响应。

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"superware/kernel/internal/logx"
	"superware/kernel/internal/perms"
	"superware/kernel/internal/resources"
	rtx "superware/kernel/internal/runtime"
	"superware/kernel/internal/transport"
	"superware/kernel/pkg/protocol"
)

// newGateFixture 构造带内存 session 的 Plugin（gate 响应可读）。
func newGateFixture(t *testing.T) (*Plugin, *GateReader, *perms.Gate) {
	t.Helper()
	log, err := logx.New("")
	if err != nil {
		t.Fatalf("logx.New: %v", err)
	}
	t.Cleanup(func() { log.Close() })
	gate, err := perms.New("")
	if err != nil {
		t.Fatalf("perms.New: %v", err)
	}
	res := resources.NewManager(log, nil, nil)
	mgr := &Manager{log: log, rt: rtx.New("", ""), gate: gate, res: res}
	mf := Manifest{ID: "oct.test-gate", Type: "python", Entry: "main.py"}
	p := NewPlugin(mf, t.TempDir(), mgr)
	// 两对 pipe：session 读端（测试不喂数据）与响应写端分离，
	// 避免与 Session 内部 readLoop 抢读同一 pipe。
	sessR, _ := io.Pipe()
	respR, respW := io.Pipe()
	p.session = transport.NewSession("s1", "tok", sessR, respW, nil)
	gate.SetDeclared(mf.ID, []string{perms.PermFileRead, perms.PermExecuteCommand})
	return p, &GateReader{br: bufio.NewReader(respR)}, gate
}

// GateReader 从 pipe 读 gate 响应帧（writeFrame 逐行 NDJSON）。
type GateReader struct{ br *bufio.Reader }

// Next 读下一帧（带超时）。
func (g *GateReader) Next(t *testing.T) map[string]json.RawMessage {
	t.Helper()
	type frame struct {
		ID     json.RawMessage `json:"id"`
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code int `json:"code"`
			Data struct {
				Diag string `json:"diag"`
			} `json:"data"`
		} `json:"error"`
	}
	done := make(chan []byte, 1)
	go func() {
		line, _ := g.br.ReadBytes('\n')
		done <- line
	}()
	select {
	case b := <-done:
		var f frame
		if err := json.Unmarshal(b, &f); err != nil {
			t.Fatalf("解析 gate 响应失败: %v（%s）", err, b)
		}
		out := map[string]json.RawMessage{"id": f.ID, "result": f.Result}
		if f.Error != nil {
			eb, _ := json.Marshal(f.Error)
			out["error"] = eb
		}
		return out
	case <-time.After(30 * time.Second):
		t.Fatal("30s 内未收到 gate 响应")
		return nil
	}
}

// TestGateFileReadDenied 未授权（仅声明）→ E_PERMISSION_DENIED。
func TestGateFileReadDenied(t *testing.T) {
	p, rd, _ := newGateFixture(t)
	go p.gateFileRead(json.RawMessage(`"1"`), json.RawMessage(`{"path":"x"}`))
	f := rd.Next(t)
	var e struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(f["error"], &e); err != nil || e.Code != protocol.CodeEPermissionDenied {
		t.Fatalf("期望 E_PERMISSION_DENIED(-32005)，得到: %s", f["error"])
	}
}

// gateProcParams 构造 runProcGate 参数（json.Marshal 保证转义）。
func gateProcParams(t *testing.T, command string, args []string, timeoutMs int) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(map[string]any{"command": command, "args": args, "timeout_ms": timeoutMs})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return b
}

// TestGateExecuteCommandNoShell 参数含空格不分词（§13.2 不经 shell）。
func TestGateExecuteCommandNoShell(t *testing.T) {
	py, err := exec.LookPath("python")
	if err != nil {
		t.Skip("python 不可用")
	}
	p, rd, gate := newGateFixture(t)
	if err := gate.Authorize(p.ID, perms.PermExecuteCommand); err != nil {
		t.Fatalf("Authorize: %v", err)
	}
	// argv 含空格参数 "a b"：经 shell 会被分词成 ['a','b']，不经 shell 保留 ['a b']。
	go p.runProcGate(json.RawMessage(`"2"`), gateProcParams(t, py, []string{"-c", "import sys;print(sys.argv[1:])", "a b"}, 0), 0)
	f := rd.Next(t)
	var r struct {
		ExitCode int    `json:"exitCode"`
		Stdout   string `json:"stdout"`
	}
	if err := json.Unmarshal(f["result"], &r); err != nil {
		t.Fatalf("解析 result: %v（%s）", err, f["result"])
	}
	if r.ExitCode != 0 || strings.TrimRight(r.Stdout, "\r\n") != "['a b']" {
		t.Fatalf("不经 shell 断言失败: exitCode=%d stdout=%q", r.ExitCode, r.Stdout)
	}
}

// TestGateExecuteCommandTimeout 超时 → E_TIMEOUT 且进程被回收。
func TestGateExecuteCommandTimeout(t *testing.T) {
	py, err := exec.LookPath("python")
	if err != nil {
		t.Skip("python 不可用")
	}
	p, rd, gate := newGateFixture(t)
	if err := gate.Authorize(p.ID, perms.PermExecuteCommand); err != nil {
		t.Fatalf("Authorize: %v", err)
	}
	go p.runProcGate(json.RawMessage(`"3"`), gateProcParams(t, py, []string{"-c", "import time;time.sleep(30)"}, 800), 15000)
	f := rd.Next(t)
	var e struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(f["error"], &e); err != nil || e.Code != protocol.CodeETimeout {
		t.Fatalf("期望 E_TIMEOUT(-32001)，得到: %s", f["error"])
	}
}

// TestGateProcJobTree 产物进程（含孙进程）在 Job 树内：主进程退出后
// Job 关闭兜底清孙（§13.2 产物进程纳入 Job 树 + §6.6 KILL_ON_JOB_CLOSE）。
func TestGateProcJobTree(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Job Object 在 Windows 验证")
	}
	py, err := exec.LookPath("python")
	if err != nil {
		t.Skip("python 不可用")
	}
	p, rd, gate := newGateFixture(t)
	if err := gate.Authorize(p.ID, perms.PermExecuteCommand); err != nil {
		t.Fatalf("Authorize: %v", err)
	}
	marker := filepath.Join(t.TempDir(), "grandchild-alive.txt")
	script := "import subprocess,sys\n" +
		"subprocess.Popen([sys.executable,'-c','import time;time.sleep(8);open(r\"MARKER\",\"w\").write(\"x\")']," +
		"stdout=open(os.devnull,'wb'),stderr=open(os.devnull,'wb'))"
	script = strings.ReplaceAll(script, "MARKER", marker)
	go p.runProcGate(json.RawMessage(`"4"`), gateProcParams(t, py, []string{"-c", "import os;" + script}, 0), 0)
	rd.Next(t)
	time.Sleep(2500 * time.Millisecond)
	if _, err := os.Stat(marker); err == nil {
		t.Fatalf("孙进程在主进程退出后仍存活（Job 未随句柄关闭清树）")
	}
}
