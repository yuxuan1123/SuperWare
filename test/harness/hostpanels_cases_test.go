// hostpanels_cases_test.go：M4 G 段 E′ 面板七方法 harness 用例
// （PLAN-M4 §7 判据②）——
//   - TestHostPanelsImportRemove：import（合法 fixture 登记 → list 可见 →
//     registry.list 快照含审计行）→ contracts/settings 回读 → command.list
//     与 manifest commands 一致 → hotkeys.set 写盘 + get 回读 → remove
//     （deleteData 默认保留断言）→ registry 行 removed
//   - TestHostPanelsUiSettings：ui.setSettings/getSettings 持久化回读
package harness

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// panelFixtureManifest 生成 G 段面板 fixture manifest（commands +
// hotkeys + settingsSchema，entry 占位 exe）。
func panelFixtureManifest(id string) string {
	return `{
  "schemaVersion": 2,
  "id": "` + id + `",
  "name": "Panel Fixture",
  "version": "0.1.0",
  "minHostVersion": "2.0.0",
  "kind": "tool",
  "type": "go",
  "entry": "fixture.exe",
  "maintainer": { "name": "SuperWare Team" },
  "tags": ["m4", "fixture"],
  "permissions": [],
  "functions": [
    { "name": "` + id + `.hello", "method": "hello", "desc": "hello fixture" }
  ],
  "commands": [
    { "name": "/hello", "desc": "hello 命令", "method": "hello", "params": [
      { "name": "text", "type": "string" }
    ] }
  ],
  "hotkeys": [
    { "id": "one", "combo": "Alt+X", "method": "hello", "desc": "hello 热键" }
  ],
  "settingsSchema": {
    "threshold": { "type": "number", "default": 0.5, "description": "阈值" }
  },
  "load_mode": "lazy",
  "limits": { "request_timeout_ms": 30000 }
}`
}

// writePanelFixture 落 fixture 插件源目录（含占位 entry），返回
// {dir, contentSha256}。
func writePanelFixture(t *testing.T, id string) (string, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "panel-src")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	mf := panelFixtureManifest(id)
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(mf), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "fixture.exe"), []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(mf))
	return dir, hex.EncodeToString(sum[:])
}

// TestHostPanelsImportRemove：§5.6 plugin.import/remove + registry.list +
// plugin.contracts/getSettings/setSettings + command.list + hotkeys.* 全链。
func TestHostPanelsImportRemove(t *testing.T) {
	root := t.TempDir()
	inst := startOctd(t, root, "default")
	hc := inst.client
	srcDir, sum := writePanelFixture(t, "oct.panel-fixture")

	// import：登记 + 响应 {pluginId,state}。
	resp, err := hc.call(1, "plugin.import", map[string]any{
		"path": srcDir, "contentSha256": sum,
	}, 30*time.Second)
	if err != nil {
		t.Fatalf("plugin.import: %v", err)
	}
	if resp.Error != nil {
		t.Fatalf("plugin.import 返回错误: %+v", resp.Error)
	}
	var imp struct {
		PluginID string `json:"pluginId"`
		State    string `json:"state"`
	}
	if err := json.Unmarshal(resp.Result, &imp); err != nil {
		t.Fatalf("import 响应解析: %v", err)
	}
	if imp.PluginID != "oct.panel-fixture" {
		t.Fatalf("import pluginId: %+v", imp)
	}

	// list 可见（plugin.list）。
	resp2, err := hc.call(2, "plugin.list", map[string]any{}, 10*time.Second)
	if err != nil {
		t.Fatalf("plugin.list: %v", err)
	}
	var plist []map[string]any
	_ = json.Unmarshal(resp2.Result, &plist)
	found := false
	for _, p := range plist {
		if p["id"] == "oct.panel-fixture" {
			found = true
		}
	}
	if !found {
		t.Fatalf("plugin.list 未见 import 插件: %s", resp2.Result)
	}

	// registry.list 快照（含审计行 imported）。
	resp3, err := hc.call(3, "registry.list", map[string]any{}, 10*time.Second)
	if err != nil {
		t.Fatalf("registry.list: %v", err)
	}
	var rows []map[string]any
	_ = json.Unmarshal(resp3.Result, &rows)
	var row map[string]any
	for _, r := range rows {
		if r["id"] == "oct.panel-fixture" {
			row = r
		}
	}
	if row == nil || row["state"] != "installed" {
		t.Fatalf("registry.list 行缺失或 state 非 installed: %s", resp3.Result)
	}
	audit, _ := row["audit"].([]any)
	if len(audit) == 0 {
		t.Fatal("import 审计行缺失")
	}

	// plugin.contracts：settingsSchema 形态。
	resp4, err := hc.call(4, "plugin.contracts", map[string]any{"pluginId": "oct.panel-fixture"}, 10*time.Second)
	if err != nil {
		t.Fatalf("plugin.contracts: %v", err)
	}
	var co struct {
		SettingsSchema map[string]json.RawMessage `json:"settingsSchema"`
		Commands       []map[string]any           `json:"commands"`
		Hotkeys        []map[string]any           `json:"hotkeys"`
	}
	if err := json.Unmarshal(resp4.Result, &co); err != nil {
		t.Fatalf("contracts 解析: %v", err)
	}
	if co.SettingsSchema["threshold"] == nil {
		t.Fatalf("settingsSchema 形态缺失: %s", resp4.Result)
	}

	// command.list 与 manifest commands 一致。
	resp5, err := hc.call(5, "command.list", map[string]any{}, 10*time.Second)
	if err != nil {
		t.Fatalf("command.list: %v", err)
	}
	var cmds []map[string]any
	_ = json.Unmarshal(resp5.Result, &cmds)
	match := false
	for _, c := range cmds {
		if c["pluginId"] == "oct.panel-fixture" && c["name"] == "/hello" && c["method"] == "hello" {
			match = true
		}
	}
	if !match {
		t.Fatalf("command.list 缺 /hello: %s", resp5.Result)
	}

	// plugin.setSettings/getSettings 回读。
	if _, err := hc.call(6, "plugin.setSettings", map[string]any{
		"pluginId": "oct.panel-fixture",
		"settings": map[string]any{"threshold": 0.9, "mode": "fast"},
	}, 10*time.Second); err != nil {
		t.Fatalf("plugin.setSettings: %v", err)
	}
	resp6, err := hc.call(7, "plugin.getSettings", map[string]any{"pluginId": "oct.panel-fixture"}, 10*time.Second)
	if err != nil {
		t.Fatalf("plugin.getSettings: %v", err)
	}
	var st map[string]any
	_ = json.Unmarshal(resp6.Result, &st)
	if st["threshold"] != 0.9 || st["mode"] != "fast" {
		t.Fatalf("settings 回读: %s", resp6.Result)
	}

	// hotkeys.set（同条目改 combo）→ 写盘 → get 回读。
	if _, err := hc.call(8, "hotkeys.set", map[string]any{
		"pluginId": "oct.panel-fixture", "hotkeyId": "one", "combo": "Ctrl+Alt+Y",
	}, 10*time.Second); err != nil {
		t.Fatalf("hotkeys.set: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "state", "hotkeys.json")); err != nil {
		t.Fatalf("hotkeys.json 未落盘: %v", err)
	}
	resp7, err := hc.call(9, "hotkeys.get", map[string]any{}, 10*time.Second)
	if err != nil {
		t.Fatalf("hotkeys.get: %v", err)
	}
	var hk struct {
		Overrides map[string]string `json:"overrides"`
	}
	_ = json.Unmarshal(resp7.Result, &hk)
	if hk.Overrides["oct.panel-fixture::one"] != "Ctrl+Alt+Y" {
		t.Fatalf("hotkeys 回读: %s", resp7.Result)
	}

	// 数据区预写 → remove（deleteData 默认 false）→ 保留断言。
	dataDir := filepath.Join(root, "state", "plugins", "oct.panel-fixture")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "keep.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	resp8, err := hc.call(10, "plugin.remove", map[string]any{"pluginId": "oct.panel-fixture"}, 10*time.Second)
	if err != nil {
		t.Fatalf("plugin.remove: %v", err)
	}
	var rm struct {
		Removed bool `json:"removed"`
	}
	_ = json.Unmarshal(resp8.Result, &rm)
	if !rm.Removed {
		t.Fatalf("removed 应 true: %s", resp8.Result)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "keep.txt")); err != nil {
		t.Fatalf("deleteData=false 应保留数据区: %v", err)
	}
	// registry 行置 removed + 审计。
	resp9, err := hc.call(11, "registry.list", map[string]any{}, 10*time.Second)
	if err != nil {
		t.Fatalf("registry.list after remove: %v", err)
	}
	_ = json.Unmarshal(resp9.Result, &rows)
	for _, r := range rows {
		if r["id"] == "oct.panel-fixture" && r["state"] != "removed" {
			t.Fatalf("registry 行应 removed: %s", resp9.Result)
		}
	}
}

// TestHostPanelsUiSettings：ui.getSettings/setSettings 持久化回读
// （config/user-settings.json，§4 目录树唯一人工可写配置）。
func TestHostPanelsUiSettings(t *testing.T) {
	root := t.TempDir()
	inst := startOctd(t, root, "default")
	hc := inst.client

	resp, err := hc.call(1, "ui.getSettings", map[string]any{}, 10*time.Second)
	if err != nil {
		t.Fatalf("ui.getSettings: %v", err)
	}
	var got map[string]any
	_ = json.Unmarshal(resp.Result, &got)
	if _, ok := got["sidebarOrder"]; !ok {
		t.Fatalf("缺省形态: %s", resp.Result)
	}

	if _, err := hc.call(2, "ui.setSettings", map[string]any{
		"sidebarOrder":  []string{"oct.a", "oct.b"},
		"defaultPlugin": "oct.a",
	}, 10*time.Second); err != nil {
		t.Fatalf("ui.setSettings: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "config", "user-settings.json")); err != nil {
		t.Fatalf("user-settings.json 未落盘: %v", err)
	}
	resp2, err := hc.call(3, "ui.getSettings", map[string]any{}, 10*time.Second)
	if err != nil {
		t.Fatalf("ui.getSettings 回读: %v", err)
	}
	_ = json.Unmarshal(resp2.Result, &got)
	order, _ := got["sidebarOrder"].([]any)
	if len(order) != 2 || got["defaultPlugin"] != "oct.a" {
		t.Fatalf("ui settings 回读: %s", resp2.Result)
	}
}

// TestHostPanelsImportHashMismatch：contentSha256 不符 → 新码
// E_INSTALL_HASH_MISMATCH(-32022)（M4 G 段裁决 #6）。
func TestHostPanelsImportHashMismatch(t *testing.T) {
	root := t.TempDir()
	inst := startOctd(t, root, "default")
	hc := inst.client
	srcDir, _ := writePanelFixture(t, "oct.panel-badhash")

	resp, err := hc.call(1, "plugin.import", map[string]any{
		"path":          srcDir,
		"contentSha256": "0000000000000000000000000000000000000000000000000000000000000000",
	}, 30*time.Second)
	if err != nil {
		t.Fatalf("plugin.import: %v", err)
	}
	if resp.Error == nil || resp.Error.Code != -32_022 {
		t.Fatalf("应 E_INSTALL_HASH_MISMATCH(-32022): %+v", resp.Error)
	}
}
