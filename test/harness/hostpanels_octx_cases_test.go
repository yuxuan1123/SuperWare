// hostpanels_octx_cases_test.go：M5 段 A octx 分发链端到端用例（PLAN-M5 §2 判据）——
//   - TestOctxPackImportRollback：经 octctl pack 对 hello-go 产物（harness TestMain
//     自建的 goExe，与 dev-build 的 build/plugins/oct.hello-go 同源）打包
//     （字节稳定：两次包 sha256 相等）→
//     plugin.import(.octx)（双 hash 校验）→ plugin.list 可见 → plugin.call echo
//     真跑 → 装 v2（覆盖归档 v1）→ plugin.rollback 回 v1 → registry.list
//     版本/历史正确、数据区保留 → 双向再回滚 → 无历史/未知插件负例。
//   - TestOctxBadPackageMatrix：坏包矩阵（缺 manifest / 多余顶层项 / 路径穿越 /
//     绝对路径 / 未知目录条目 / 整包 hash 不符 / 缺 entry）各回明确错误码。
//   - 白名单（ui/src/main/bridge.ts）：见 `docs/SPEC-OCTX.md` §10 与 bridge.ts RPC_WHITELIST。
package harness

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// octctlPackInfo 是 octctl pack --json 的输出。
type octctlPackInfo struct {
	Path           string `json:"path"`
	PluginID       string `json:"pluginId"`
	Version        string `json:"version"`
	Files          int    `json:"files"`
	ManifestSHA256 string `json:"manifestSha256"`
	PackageSHA256  string `json:"packageSha256"`
}

// runOctctlPack 调 octctl pack（go run 经仓库根执行，避免依赖预置 octctl.exe）。
func runOctctlPack(t *testing.T, src, out string) octctlPackInfo {
	t.Helper()
	cmd := exec.Command("go", "run", "./kernel/cmd/octctl", "pack", src, "-o", out, "--json")
	cmd.Dir = repoRoot
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("octctl pack 失败: %v\nstderr: %s\nstdout: %s", err, stderr.String(), stdout.String())
	}
	raw := stdout.Bytes()
	var info octctlPackInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		t.Fatalf("octctl pack --json 解析: %v\nstderr: %s\nstdout: %s", err, stderr.String(), stdout.String())
	}
	return info
}

// buildOctxStaging 在临时目录装配一个可打包的 oct.hello-go 产物目录
// （manifest + 预编译 exe；对应 just dev-build 的 build/plugins/oct.hello-go）。
// 返回 manifestSha256（= 目录安装 contentSha256 口径）。
func buildOctxStaging(t *testing.T, dir, version string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(repoRoot, "examples", "hello-go", "manifest.json")
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("读 hello manifest: %v", err)
	}
	var mf map[string]any
	if err := json.Unmarshal(raw, &mf); err != nil {
		t.Fatalf("解析 hello manifest: %v", err)
	}
	mf["version"] = version
	out, err := json.MarshalIndent(mf, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), out, 0o644); err != nil {
		t.Fatal(err)
	}
	// 入口 exe 取 harness TestMain 自建的 goExe（./examples/hello-go，与 dev-build 的
	// build/plugins/oct.hello-go/oct.hello-go.exe 同源）——不依赖 build/plugins 预产物，
	// 使 `go test ./test/harness` 在干净检出上自洽（CI build job 不跑 dev-build）。
	exe, err := os.ReadFile(goExe)
	if err != nil {
		t.Fatalf("缺 harness 构建的 hello-go exe %s: %v", goExe, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "oct.hello-go.exe"), exe, 0o755); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(out)
	return hex.EncodeToString(sum[:])
}

// writeRawZip 造任意条目 zip（坏包矩阵用）。
func writeRawZip(t *testing.T, entries map[string]string, dirs ...string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "raw.octx")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for _, d := range dirs {
		if _, err := zw.Create(d); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return p
}

// TestOctxPackImportRollback：octctl pack → import → list/call → 覆盖归档 → rollback → 数据区保留。
func TestOctxPackImportRollback(t *testing.T) {
	root := t.TempDir()
	inst := startOctd(t, root, "default")
	hc := inst.client

	// 1) 打包 v1（两次，字节稳定）。
	stage1 := filepath.Join(t.TempDir(), "oct.hello-go-1")
	_ = buildOctxStaging(t, stage1, "1.0.0")
	pkgA := filepath.Join(t.TempDir(), "oct.hello-go-1.0.0.a.octx")
	pkgB := filepath.Join(t.TempDir(), "oct.hello-go-1.0.0.b.octx")
	ia := runOctctlPack(t, stage1, pkgA)
	ib := runOctctlPack(t, stage1, pkgB)
	if ia.PackageSHA256 != ib.PackageSHA256 {
		t.Fatalf("打包字节不稳定: %s vs %s", ia.PackageSHA256, ib.PackageSHA256)
	}
	if ia.PluginID != "oct.hello-go" || ia.Version != "1.0.0" || ia.Files != 1 {
		t.Fatalf("pack 元信息错: %+v", ia)
	}
	if _, err := os.Stat(pkgA); err != nil {
		t.Fatalf("octx 未落盘: %v", err)
	}

	// 2) plugin.import(.octx)：整包 hash 不符 → -32022。
	resp, err := hc.call(1, "plugin.import", map[string]any{
		"path": pkgA, "contentSha256": ia.ManifestSHA256,
		"packageSha256": "00" + ia.PackageSHA256[2:],
	}, 30*time.Second)
	if err != nil {
		t.Fatalf("plugin.import 坏包 hash: %v", err)
	}
	if resp.Error == nil || resp.Error.Code != -32022 {
		t.Fatalf("整包 hash 不符应 -32022: %+v", resp.Error)
	}

	// 3) 正确双 hash → 安装成功。
	resp, err = hc.call(2, "plugin.import", map[string]any{
		"path": pkgA, "contentSha256": ia.ManifestSHA256, "packageSha256": ia.PackageSHA256,
	}, 30*time.Second)
	if err != nil {
		t.Fatalf("plugin.import(.octx): %v", err)
	}
	if resp.Error != nil {
		t.Fatalf("plugin.import(.octx) 返回错误: %+v", resp.Error)
	}
	var imp struct {
		PluginID string `json:"pluginId"`
		State    string `json:"state"`
		Version  string `json:"version"`
	}
	_ = json.Unmarshal(resp.Result, &imp)
	if imp.PluginID != "oct.hello-go" || imp.Version != "1.0.0" {
		t.Fatalf("import 响应 = %+v", imp)
	}

	// 4) plugin.list 可见。
	resp, err = hc.call(3, "plugin.list", map[string]any{}, 10*time.Second)
	if err != nil {
		t.Fatalf("plugin.list: %v", err)
	}
	var plist []map[string]any
	_ = json.Unmarshal(resp.Result, &plist)
	found := false
	for _, p := range plist {
		if p["id"] == "oct.hello-go" {
			found = true
		}
	}
	if !found {
		t.Fatalf("plugin.list 未见 oct.hello-go: %s", resp.Result)
	}

	// 5) 真跑：plugin.call echo（exe 从 .octx 解包出来必须可执行）。
	if _, err := hc.call(4, "plugin.start", map[string]any{"pluginId": "oct.hello-go"}, 20*time.Second); err != nil {
		t.Fatalf("plugin.start: %v", err)
	}
	cr, err := hc.call(5, "plugin.call", map[string]any{
		"pluginId": "oct.hello-go", "method": "echo", "params": map[string]any{"text": "octx"},
	}, 20*time.Second)
	if err != nil {
		t.Fatalf("plugin.call echo: %v", err)
	}
	if cr.Error != nil {
		t.Fatalf("plugin.call echo 返回错误: %+v", cr.Error)
	}
	var echo struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(cr.Result, &echo)
	if echo.Text != "octx" {
		t.Fatalf("echo 回显 = %q，want octx", echo.Text)
	}

	// 数据区埋点：回滚不得动它。
	dataDir := filepath.Join(root, "state", "plugins", "oct.hello-go")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dataFile := filepath.Join(dataDir, "keep.txt")
	if err := os.WriteFile(dataFile, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 5.5) 无历史回滚负例：刚装完 v1 无历史 → -32602 E_INVALID_PARAMS。
	resp, err = hc.call(41, "plugin.rollback", map[string]any{"pluginId": "oct.hello-go"}, 10*time.Second)
	if err != nil {
		t.Fatalf("plugin.rollback 无历史: %v", err)
	}
	if resp.Error == nil || resp.Error.Code != -32602 {
		t.Fatalf("无历史回滚应 -32602 E_INVALID_PARAMS: %+v", resp.Error)
	}

	// 6) 装 v2（覆盖归档 v1）→ registry 当前版本 2.0.0、history 有 1.0.0。
	stage2 := filepath.Join(t.TempDir(), "oct.hello-go-2")
	_ = buildOctxStaging(t, stage2, "2.0.0")
	pkg2 := filepath.Join(t.TempDir(), "oct.hello-go-2.0.0.octx")
	i2 := runOctctlPack(t, stage2, pkg2)
	if i2.Version != "2.0.0" {
		t.Fatalf("v2 pack 版本 = %q", i2.Version)
	}
	resp, err = hc.call(6, "plugin.import", map[string]any{
		"path": pkg2, "contentSha256": i2.ManifestSHA256, "packageSha256": i2.PackageSHA256,
	}, 30*time.Second)
	if err != nil {
		t.Fatalf("plugin.import(v2): %v", err)
	}
	if resp.Error != nil {
		t.Fatalf("plugin.import(v2) 返回错误: %+v", resp.Error)
	}
	resp, err = hc.call(7, "registry.list", map[string]any{}, 10*time.Second)
	if err != nil {
		t.Fatalf("registry.list: %v", err)
	}
	row := findRegistryRow(t, resp.Result, "oct.hello-go")
	if row["version"] != "2.0.0" {
		t.Fatalf("安装 v2 后 registry version = %v，want 2.0.0", row["version"])
	}
	vhist, _ := row["versions"].([]any)
	if len(vhist) != 1 {
		t.Fatalf("registry versions = %v，want [1.0.0]", row["versions"])
	}
	if vs, _ := vhist[0].(map[string]any); vs == nil || vs["version"] != "1.0.0" {
		t.Fatalf("registry versions[0] = %v，want 1.0.0", vhist[0])
	}

	// 7) plugin.rollback → 回 1.0.0。
	resp, err = hc.call(8, "plugin.rollback", map[string]any{"pluginId": "oct.hello-go"}, 20*time.Second)
	if err != nil {
		t.Fatalf("plugin.rollback: %v", err)
	}
	if resp.Error != nil {
		t.Fatalf("plugin.rollback 返回错误: %+v", resp.Error)
	}
	var rb struct {
		Version    string `json:"version"`
		RolledBack bool   `json:"rolledBack"`
	}
	_ = json.Unmarshal(resp.Result, &rb)
	if rb.Version != "1.0.0" || !rb.RolledBack {
		t.Fatalf("rollback 响应 = %+v", rb)
	}
	resp, err = hc.call(9, "registry.list", map[string]any{}, 10*time.Second)
	if err != nil {
		t.Fatalf("registry.list after rollback: %v", err)
	}
	row = findRegistryRow(t, resp.Result, "oct.hello-go")
	if row["version"] != "1.0.0" {
		t.Fatalf("回滚后 registry version = %v，want 1.0.0", row["version"])
	}
	if b, err := os.ReadFile(dataFile); err != nil || string(b) != "keep" {
		t.Fatalf("数据区被动过: %q %v", b, err)
	}

	// 8) 双向：再回滚一次回 2.0.0。
	resp, err = hc.call(10, "plugin.rollback", map[string]any{"pluginId": "oct.hello-go"}, 20*time.Second)
	if err != nil {
		t.Fatalf("plugin.rollback 二次: %v", err)
	}
	if resp.Error != nil {
		t.Fatalf("二次回滚（双向）应成功: %+v", resp.Error)
	}
	var rb2 struct {
		Version string `json:"version"`
	}
	_ = json.Unmarshal(resp.Result, &rb2)
	if rb2.Version != "2.0.0" {
		t.Fatalf("二次回滚版本 = %q，want 2.0.0", rb2.Version)
	}

	// 9) 负例：未登记插件回滚 → E_PLUGIN_MISSING(-32003)。
	resp, err = hc.call(11, "plugin.rollback", map[string]any{"pluginId": "oct.nobody"}, 10*time.Second)
	if err != nil {
		t.Fatalf("plugin.rollback 未知插件: %v", err)
	}
	if resp.Error == nil || resp.Error.Code != -32003 {
		t.Fatalf("未知插件应 E_PLUGIN_MISSING(-32003): %+v", resp.Error)
	}
}

// TestOctxBadPackageMatrix：坏包矩阵各回明确错误码（PLAN-M5 §2 判据 3）。
func TestOctxBadPackageMatrix(t *testing.T) {
	root := t.TempDir()
	inst := startOctd(t, root, "default")
	hc := inst.client
	mf := `{"id":"oct.bad","version":"1.0.0"}`
	mfSum := sha256.Sum256([]byte(mf))
	mfHex := hex.EncodeToString(mfSum[:])

	cases := []struct {
		name    string
		wantSub string
		entries map[string]string
		dirs    []string
	}{
		{"缺 manifest", "缺 manifest", map[string]string{"files/main.go": "x"}, nil},
		{"多余顶层项", "非法条目", map[string]string{"manifest.json": mf, "readme.txt": "x"}, nil},
		{"路径穿越", "路径穿越", map[string]string{"manifest.json": mf, "files/../../evil.txt": "x"}, nil},
		{"绝对路径", "绝对路径", map[string]string{"manifest.json": mf, "/abs.txt": "x"}, nil},
		{"未知目录条目", "非法条目", map[string]string{"manifest.json": mf}, []string{"evil/"}},
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			pkg := writeRawZip(t, c.entries, c.dirs...)
			resp, err := hc.call(100+i, "plugin.import", map[string]any{
				"path": pkg, "contentSha256": mfHex,
			}, 30*time.Second)
			if err != nil {
				t.Fatalf("plugin.import: %v", err)
			}
			if resp.Error == nil {
				t.Fatalf("坏包应拒绝，实际成功: %s", resp.Result)
			}
			if resp.Error.Code != -32602 {
				t.Fatalf("坏包错误码 = %d，应 -32602 E_INVALID_PARAMS: %+v", resp.Error.Code, resp.Error)
			}
			if !strings.Contains(resp.Error.Msg, c.wantSub) {
				t.Fatalf("错误信息 = %q，应含 %q", resp.Error.Msg, c.wantSub)
			}
		})
	}

	// 坏包全部被拒 → registry 不应出现 oct.bad / tmp 目录已清理。
	resp, err := hc.call(120, "registry.list", map[string]any{}, 10*time.Second)
	if err != nil {
		t.Fatalf("registry.list: %v", err)
	}
	var rows []map[string]any
	_ = json.Unmarshal(resp.Result, &rows)
	for _, r := range rows {
		if r["id"] == "oct.bad" {
			t.Fatalf("坏包不应登记: %s", resp.Result)
		}
	}
	if entries, _ := os.ReadDir(filepath.Join(root, "state", "tmp")); len(entries) != 0 {
		t.Fatalf("state/tmp 未清理: %d 项", len(entries))
	}

	// 缺 entry：包结构合法（manifest + files/main.go）但 manifest.entry 指向不存在的文件 →
	// 内核加载期校验应拒（E_INVALID_PARAMS）。
	badEntry := `{"schemaVersion":2,"id":"oct.bad-entry","version":"1.0.0","kind":"tool","type":"go","entry":"nope.exe","load_mode":"lazy","permissions":[],"functions":[]}`
	beSum := sha256.Sum256([]byte(badEntry))
	pkg := writeRawZip(t, map[string]string{"manifest.json": badEntry, "files/main.go": "x"})
	resp, err = hc.call(130, "plugin.import", map[string]any{
		"path": pkg, "contentSha256": hex.EncodeToString(beSum[:]),
	}, 30*time.Second)
	if err != nil {
		t.Fatalf("plugin.import 缺 entry: %v", err)
	}
	if resp.Error == nil || resp.Error.Code != -32602 {
		t.Fatalf("缺 entry 包应 -32602 E_INVALID_PARAMS: %+v", resp.Error)
	}
}

// findRegistryRow 在 registry.list 响应里按 id 取行（缺失即失败）。
func findRegistryRow(t *testing.T, raw json.RawMessage, id string) map[string]any {
	t.Helper()
	var rows []map[string]any
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatalf("registry.list 解析: %v", err)
	}
	for _, r := range rows {
		if r["id"] == id {
			return r
		}
	}
	t.Fatalf("registry.list 未见 %s: %s", id, raw)
	return nil
}
