package lifecycle

// M5 段 E：§13.3 密钥库链路测试——
//   - gate.execute_command 的 {{secret:KEY}} 占位符由内核代填（正例）；
//   - 缺凭据 → E_PLUGIN_STATE 且不启动进程（负例，不伪造成功）；
//   - gate.net_request 的 useSecret 由内核代插 Authorization: Bearer（正/负例）。
//
// 密钥库文件用真实 secrets.Store（Windows 走 DPAPI，非 Windows 走开发口径）。

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"superware/kernel/internal/perms"
	"superware/kernel/internal/secrets"
	"superware/kernel/pkg/protocol"
)

func newSecretStore(t *testing.T) *secrets.Store {
	t.Helper()
	st, err := secrets.Open(filepath.Join(t.TempDir(), "secrets.json"))
	if err != nil {
		t.Fatalf("secrets.Open: %v", err)
	}
	return st
}

// TestGateExecuteCommandSecretRef 正例：args 里的 {{secret:KEY}} 由内核代填，
// 且 cwd 生效（子进程工作目录为指定目录）。
func TestGateExecuteCommandSecretRef(t *testing.T) {
	py, err := exec.LookPath("python")
	if err != nil {
		t.Skip("python 不可用")
	}
	p, rd, gate := newGateFixture(t)
	if err := gate.Authorize(p.ID, perms.PermExecuteCommand); err != nil {
		t.Fatalf("Authorize: %v", err)
	}
	st := newSecretStore(t)
	if err := st.Set(p.ID, "SPREADSHEET_TOKEN", "shtcn-SECRET-123"); err != nil {
		t.Fatalf("Set: %v", err)
	}
	p.mgr.SetSecrets(st)

	work := t.TempDir()
	params, _ := json.Marshal(map[string]any{
		"command": py,
		"args": []string{
			"-c", "import os,sys;print(sys.argv[2]);print(os.getcwd())",
			"--token", "{{secret:SPREADSHEET_TOKEN}}",
		},
		"cwd": work,
	})
	go p.runProcGate(json.RawMessage(`"10"`), params, 15000)
	f := rd.Next(t)
	if f["error"] != nil {
		t.Fatalf("不应报错: %s", f["error"])
	}
	var r struct {
		ExitCode int    `json:"exitCode"`
		Stdout   string `json:"stdout"`
		Stderr   string `json:"stderr"`
	}
	if err := json.Unmarshal(f["result"], &r); err != nil {
		t.Fatalf("解析 result: %v（%s）", err, f["result"])
	}
	if r.ExitCode != 0 {
		t.Fatalf("exitCode=%d stderr=%s", r.ExitCode, r.Stderr)
	}
	lines := strings.Split(strings.ReplaceAll(strings.TrimSpace(r.Stdout), "\r\n", "\n"), "\n")
	if len(lines) < 2 || lines[0] != "shtcn-SECRET-123" {
		t.Fatalf("占位符未代填为明文: %q", r.Stdout)
	}
	// cwd：python 的 os.getcwd() 可能返回短/长路径，比较清理后的尾段即可。
	gotCwd := filepath.Clean(lines[1])
	if !strings.EqualFold(filepath.Base(gotCwd), filepath.Base(work)) {
		t.Fatalf("cwd 未生效: got %q want %q", gotCwd, work)
	}
}

// TestGateExecuteCommandSecretMissing 负例：缺凭据 → E_PLUGIN_STATE，且不启动进程。
func TestGateExecuteCommandSecretMissing(t *testing.T) {
	py, err := exec.LookPath("python")
	if err != nil {
		t.Skip("python 不可用")
	}
	p, rd, gate := newGateFixture(t)
	if err := gate.Authorize(p.ID, perms.PermExecuteCommand); err != nil {
		t.Fatalf("Authorize: %v", err)
	}
	p.mgr.SetSecrets(newSecretStore(t)) // 空库：无该键

	marker := filepath.Join(t.TempDir(), "spawned.txt")
	params, _ := json.Marshal(map[string]any{
		"command": py,
		"args": []string{
			"-c", "open(r'" + marker + "','w').write('x')",
			"{{secret:SPREADSHEET_TOKEN}}",
		},
	})
	go p.runProcGate(json.RawMessage(`"11"`), params, 15000)
	f := rd.Next(t)
	var e struct {
		Code int `json:"code"`
		Data struct {
			Diag string `json:"diag"`
		} `json:"data"`
	}
	if err := json.Unmarshal(f["error"], &e); err != nil {
		t.Fatalf("期望错误帧: %s", f)
	}
	if e.Code != protocol.CodeEPluginState {
		t.Fatalf("期望 E_PLUGIN_STATE(%d)，得到 %d", protocol.CodeEPluginState, e.Code)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatalf("缺凭据时不应启动子进程（marker 已生成）")
	}
}

// TestGateNetRequestUseSecret §13.3 内核代签：正例注入 Authorization: Bearer；
// 负例缺凭据 → E_PLUGIN_STATE。
func TestGateNetRequestUseSecret(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	p, rd, gate := newGateFixture(t)
	gate.SetDeclared(p.ID, []string{perms.PermNetwork})
	if err := gate.Authorize(p.ID, perms.PermNetwork); err != nil {
		t.Fatalf("Authorize: %v", err)
	}
	st := newSecretStore(t)
	p.mgr.SetSecrets(st)

	// 负例：凭据缺失
	params, _ := json.Marshal(map[string]any{
		"url": srv.URL, "method": "GET", "useSecret": "CHECKIN_TOKEN",
	})
	go p.gateNetRequest(json.RawMessage(`"20"`), params)
	f := rd.Next(t)
	if f["error"] == nil {
		t.Fatalf("缺凭据应报错: %s", f)
	}
	var e struct {
		Code int `json:"code"`
	}
	_ = json.Unmarshal(f["error"], &e)
	if e.Code != protocol.CodeEPluginState {
		t.Fatalf("缺凭据期望 E_PLUGIN_STATE，得到 %d", e.Code)
	}

	// 正例：写入凭据后由内核代签（插件参数里不含明文）
	if err := st.Set(p.ID, "CHECKIN_TOKEN", "tok-abc-9"); err != nil {
		t.Fatalf("Set: %v", err)
	}
	go p.gateNetRequest(json.RawMessage(`"21"`), params)
	f2 := rd.Next(t)
	if f2["error"] != nil {
		t.Fatalf("正例不应报错: %s", f2["error"])
	}
	if gotAuth != "Bearer tok-abc-9" {
		t.Fatalf("内核未注入 Authorization: got %q", gotAuth)
	}
}
