// portable_cases_test.go：M6 C2 OCT_PORTABLE=1 用例——
//   - TestPortableStateRoot：只读 resources 布局（<tmp>/resources 为 root）+ OCT_PORTABLE=1
//     → 所有新文件只落程序目录状态根 <tmp>/state，resources/state 不被写入；重启状态保留。
//   - TestPortableNonPortableRegression：非便携模式状态仍落 <root>/state（回归）。
package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPortableStateRoot(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "resources") // 模拟打包只读 resources
	if err := os.MkdirAll(filepath.Join(root, "plugins"), 0o755); err != nil {
		t.Fatal(err)
	}
	inst := startOctd(t, root, "normal", map[string]string{"OCT_PORTABLE": "1"})
	hc := inst.client
	// 基本调用 + 写状态（host.secrets.set，落 state/secrets.json）。
	if resp, err := hc.call(1, "kernel.ping", map[string]any{}, 5*time.Second); err != nil || resp.Error != nil {
		t.Fatalf("kernel.ping: %v %+v", err, resp)
	}
	if resp, err := hc.call(2, "host.secrets.set", map[string]any{
		"pluginId": "home", "key": "PORTABLE_KEY", "value": "portable-secret",
	}, 10*time.Second); err != nil || resp.Error != nil {
		t.Fatalf("host.secrets.set: %v %+v", err, resp)
	}
	// 状态根 = 程序目录 state/（<base>/state）；resources/state 绝不能出现。
	stateRoot := filepath.Join(base, "state")
	if _, err := os.Stat(filepath.Join(stateRoot, "registry.json")); err != nil {
		t.Fatalf("便携状态根缺 registry.json: %v", err)
	}
	if _, err := os.Stat(filepath.Join(stateRoot, "logs", "octd.jsonl")); err != nil {
		t.Fatalf("便携状态根缺 logs/octd.jsonl: %v", err)
	}
	if _, err := os.Stat(filepath.Join(stateRoot, "secrets.json")); err != nil {
		t.Fatalf("便携状态根缺 secrets.json: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "state")); err == nil {
		t.Fatal("便携模式下 resources/state 不应被写入")
	}
	// 重启（同一 root + OCT_PORTABLE=1）→ 状态保留（secrets.list 见键名）。
	_ = inst.cmd.Process.Kill()
	_, _ = inst.cmd.Process.Wait()
	inst2 := startOctd(t, root, "normal", map[string]string{"OCT_PORTABLE": "1"})
	resp, err := inst2.client.call(3, "host.secrets.list", map[string]any{"pluginId": "home"}, 10*time.Second)
	if err != nil || resp.Error != nil {
		t.Fatalf("host.secrets.list: %v %+v", err, resp)
	}
	if !strings.Contains(string(resp.Result), "PORTABLE_KEY") {
		t.Fatalf("重启后便携状态未保留: %s", resp.Result)
	}
	if _, err := os.Stat(filepath.Join(root, "state")); err == nil {
		t.Fatal("重启后 resources/state 仍不应存在")
	}
}

// TestPortableNonPortableRegression：非便携模式（无 OCT_PORTABLE）状态仍落
// <root>/state，行为与 M5 一致。
func TestPortableNonPortableRegression(t *testing.T) {
	root := t.TempDir()
	inst := startOctd(t, root, "normal", nil)
	if resp, err := inst.client.call(1, "kernel.ping", map[string]any{}, 5*time.Second); err != nil || resp.Error != nil {
		t.Fatalf("kernel.ping: %v %+v", err, resp)
	}
	if _, err := os.Stat(filepath.Join(root, "state", "registry.json")); err != nil {
		t.Fatalf("非便携模式应落 <root>/state/registry.json: %v", err)
	}
}
