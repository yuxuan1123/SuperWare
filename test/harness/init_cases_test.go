// init_cases_test.go：M5 段 C octctl init/dev 自举用例（PLAN-M5 §4 判据）——
//   - TestInitScaffoldBootstrap：octctl init demo → octctl validate --release PASS →
//     装入临时 OCT_ROOT → octd 握手 → plugin.list 可见 → plugin.call hello 真跑；
//   - TestDevHandshake：octctl dev <脚手架> 自动装到临时 OCT_ROOT + 起 octd 握手
//   - --call hello 冒烟。
package harness

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// runOctctl 执行 octctl 子命令（工作目录固定仓库根：init 由此定位 sdk/）。
func runOctctl(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	cmd := exec.Command(octctlExe, args...)
	cmd.Dir = repoRoot
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			t.Fatalf("执行 octctl %v 失败: %v", args, err)
		}
	}
	return code, stdout.String(), stderr.String()
}

// TestInitScaffoldBootstrap：脚手架自举（init → validate → octd 真跑）。
func TestInitScaffoldBootstrap(t *testing.T) {
	if !lookPath("node") {
		t.Skip("本机缺 node 解释器（脚手架默认 node 形态，§7.1）")
	}
	dir := filepath.Join(t.TempDir(), "demo")
	if code, out, errOut := runOctctl(t, "init", "demo", "--dir", dir); code != 0 {
		t.Fatalf("octctl init demo exit=%d\nstdout: %s\nstderr: %s", code, out, errOut)
	}
	if code, out, errOut := runOctctl(t, "validate", dir, "--release"); code != 0 {
		t.Fatalf("脚手架 validate --release exit=%d\nstdout: %s\nstderr: %s", code, out, errOut)
	}
	root := t.TempDir()
	copyDir(dir, filepath.Join(root, "plugins", "demo"))
	inst := startOctd(t, root, "normal")
	hc := inst.client

	resp, err := hc.call(1, "plugin.list", map[string]any{}, 10*time.Second)
	if err != nil {
		t.Fatalf("plugin.list: %v", err)
	}
	var list []map[string]any
	_ = json.Unmarshal(resp.Result, &list)
	found := false
	for _, p := range list {
		if p["id"] == "demo" {
			found = true
		}
	}
	if !found {
		t.Fatalf("plugin.list 未见脚手架插件 demo: %s", resp.Result)
	}
	cr, err := hc.call(2, "plugin.call", map[string]any{
		"pluginId": "demo", "method": "hello", "params": map[string]any{},
	}, 20*time.Second)
	if err != nil {
		t.Fatalf("plugin.call hello: %v", err)
	}
	if cr.Error != nil {
		t.Fatalf("plugin.call hello 返回错误: %+v", cr.Error)
	}
	var out struct {
		OK bool   `json:"ok"`
		ID string `json:"id"`
	}
	_ = json.Unmarshal(cr.Result, &out)
	if !out.OK || out.ID != "demo" {
		t.Fatalf("hello 返回 = %s，want {ok:true,id:demo}", cr.Result)
	}
}

// TestDevHandshake：octctl dev 装到临时 OCT_ROOT 并起 octd 握手（--call 冒烟）。
func TestDevHandshake(t *testing.T) {
	if !lookPath("node") {
		t.Skip("本机缺 node 解释器（脚手架默认 node 形态，§7.1）")
	}
	dir := filepath.Join(t.TempDir(), "demo")
	if code, out, errOut := runOctctl(t, "init", "demo", "--dir", dir); code != 0 {
		t.Fatalf("octctl init demo exit=%d\nstdout: %s\nstderr: %s", code, out, errOut)
	}
	code, out, errOut := runOctctl(t, "dev", dir, "--octd", octdExe, "--call", "hello", "--timeout", "30s")
	if code != 0 {
		t.Fatalf("octctl dev exit=%d\nstdout: %s\nstderr: %s", code, out, errOut)
	}
	for _, want := range []string{"握手成功", "demo", `"ok":true`} {
		if !strings.Contains(out, want) {
			t.Errorf("octctl dev 输出缺少 %q:\n%s", want, out)
		}
	}
}
