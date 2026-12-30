// main_test.go：octctl 子命令单测（help 齐备 / init 脚手架 / migrate 夹具）。
package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"superware/kernel/internal/validate"
)

func TestSubcommandHelp(t *testing.T) {
	for _, sub := range []string{"init", "validate", "dev", "pack", "pack-all", "graph", "migrate"} {
		if code := run([]string{sub, "--help"}); code != 0 {
			t.Errorf("%s --help exit=%d，want 0", sub, code)
		}
	}
	if code := run([]string{"--help"}); code != 0 {
		t.Errorf("--help exit=%d，want 0", code)
	}
	if code := run([]string{"help"}); code != 0 {
		t.Errorf("help exit=%d，want 0", code)
	}
	if code := run([]string{"no-such-subcommand"}); code != 2 {
		t.Errorf("未知子命令 exit=%d，want 2", code)
	}
}

func TestInitScaffoldNode(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "demo")
	if code := run([]string{"init", "demo", "--dir", dir}); code != 0 {
		t.Fatalf("octctl init demo exit=%d，want 0", code)
	}
	for _, rel := range []string{
		"manifest.json", "main.js", filepath.Join("oct-sdk", "index.js"),
		filepath.Join("ui", "index.html"), "README.md",
		filepath.Join("test", "harness", "demo_cases_test.go.tmpl"),
	} {
		if _, err := os.Stat(filepath.Join(dir, rel)); err != nil {
			t.Errorf("脚手架缺少 %s: %v", rel, err)
		}
	}
	mf := readManifest(t, filepath.Join(dir, "manifest.json"))
	if mf["schemaVersion"] != float64(2) || mf["id"] != "demo" || mf["kind"] != "app" || mf["type"] != "node" {
		t.Errorf("manifest 基础字段不符: %+v", mf)
	}
	if mf["entry"] != "main.js" {
		t.Errorf("entry=%v，want main.js", mf["entry"])
	}
	ui, _ := mf["ui"].(map[string]any)
	if ui["entry"] != "ui/index.html" {
		t.Errorf("ui.entry=%v，want ui/index.html", ui["entry"])
	}
	funcs, _ := mf["functions"].([]any)
	if len(funcs) != 1 {
		t.Fatalf("functions 数量=%d，want 1", len(funcs))
	}
	if fn, _ := funcs[0].(map[string]any); fn["method"] != "hello" {
		t.Errorf("示例方法=%v，want hello（不得用协议保留方法 ping）", fn["method"])
	}
	if res := validate.ValidateDir(dir, validate.ModeRelease); res.HasError() {
		t.Fatalf("init 产物 validate --release 失败: %+v", res.Errors())
	}
	if code := run([]string{"validate", dir, "--release"}); code != 0 {
		t.Errorf("octctl validate --release exit=%d，want 0", code)
	}
	// 目录已存在且非空 → 拒绝（不带 --force）；--force 覆盖成功。
	if code := run([]string{"init", "demo", "--dir", dir}); code != 1 {
		t.Errorf("重复 init 应 exit=1，got %d", code)
	}
	if code := run([]string{"init", "demo", "--dir", dir, "--force"}); code != 0 {
		t.Errorf("init --force 应 exit=0，got %d", code)
	}
}

func TestInitScaffoldPythonTool(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "demo-py")
	if code := run([]string{"init", "demo-py", "--dir", dir, "--type", "python", "--kind", "tool"}); code != 0 {
		t.Fatalf("octctl init python exit=%d", code)
	}
	for _, rel := range []string{"manifest.json", "main.py", filepath.Join("oct_sdk", "__init__.py")} {
		if _, err := os.Stat(filepath.Join(dir, rel)); err != nil {
			t.Errorf("脚手架缺少 %s: %v", rel, err)
		}
	}
	mf := readManifest(t, filepath.Join(dir, "manifest.json"))
	if mf["type"] != "python" || mf["kind"] != "tool" || mf["entry"] != "main.py" {
		t.Errorf("python/tool manifest 不符: %+v", mf)
	}
	if _, hasUI := mf["ui"]; hasUI {
		t.Errorf("kind=tool 不应带 ui 字段")
	}
	if res := validate.ValidateDir(dir, validate.ModeRelease); res.HasError() {
		t.Fatalf("python 脚手架 validate --release 失败: %+v", res.Errors())
	}
}

// TestInitOutsideRepoEmbedded（M6 C5 / PROBLEMS 227）：在仓库外目录（无
// go.mod/sdk）执行 init → 回退 go:embed 官方 SDK 成功产出 + validate --release 通过。
func TestInitOutsideRepoEmbedded(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.Chdir(outside); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(wd) })
	t.Setenv("OCT_SDK_DIR", "")
	for _, tc := range []struct {
		typ, kind, id, sdkDir, entry string
	}{
		{"node", "tool", "oct.c5-node", "oct-sdk", "index.js"},
		{"python", "tool", "oct.c5-py", "oct_sdk", "__init__.py"},
	} {
		dir := filepath.Join(outside, tc.id)
		if code := run([]string{"init", tc.id, "--dir", dir, "--type", tc.typ, "--kind", tc.kind}); code != 0 {
			t.Fatalf("仓库外 init %s exit=%d", tc.typ, code)
		}
		raw, err := os.ReadFile(filepath.Join(dir, tc.sdkDir, tc.entry))
		if err != nil || len(raw) == 0 {
			t.Fatalf("%s 嵌入 SDK 未写出 %s/%s: %v", tc.typ, tc.sdkDir, tc.entry, err)
		}
		if res := validate.ValidateDir(dir, validate.ModeRelease); res.HasError() {
			t.Fatalf("仓库外 init %s validate --release 失败: %+v", tc.typ, res.Errors())
		}
		if code := run([]string{"validate", dir, "--release"}); code != 0 {
			t.Fatalf("仓库外 octctl validate --release exit=%d", code)
		}
	}
}

func TestInitRejectsBadArgs(t *testing.T) {
	if code := run([]string{"init", "Bad_ID"}); code != 2 {
		t.Errorf("非法 id 应 exit=2，got %d", code)
	}
	if code := run([]string{"init", "demo", "--kind", "overlay"}); code != 2 {
		t.Errorf("init --kind overlay 应 exit=2，got %d", code)
	}
	if code := run([]string{"init", "demo", "--type", "go"}); code != 2 {
		t.Errorf("init --type go 应 exit=2，got %d", code)
	}
}

// TestMigrateFixtures：对 5 个真实 1.0 插件 manifest 夹具（testdata/legacy，
// 复制自老架构 1.0 插件只读参考）做结构迁移，产物必须通过 validate --release。
func TestMigrateFixtures(t *testing.T) {
	cases := []struct {
		id       string
		wantType string
		check    func(t *testing.T, mf map[string]any)
	}{
		{"hashcheck", "go", func(t *testing.T, mf map[string]any) {
			if mf["kind"] != "app" {
				t.Errorf("hashcheck kind=%v，want app", mf["kind"])
			}
		}},
		{"netwatch", "node", func(t *testing.T, mf map[string]any) {
			if mf["kind"] != "app" || mf["load_mode"] != "always" {
				t.Errorf("netwatch 字段不符: kind=%v load_mode=%v", mf["kind"], mf["load_mode"])
			}
		}},
		{"colorpicker", "go", func(t *testing.T, mf map[string]any) {
			if mf["kind"] != "app" {
				t.Errorf("colorpicker 缺 kind 应按 ui 推断为 app，got %v", mf["kind"])
			}
			perms, _ := mf["permissions"].([]any)
			for _, p := range perms {
				if p == "state" {
					t.Errorf("colorpicker 仍保留 1.0 权限位 state")
				}
			}
		}},
		{"rapidocr-onnx", "go", func(t *testing.T, mf map[string]any) {
			nls, _ := mf["nativeLibs"].([]any)
			if len(nls) == 0 {
				t.Fatalf("rapidocr nativeLibs 为空")
			}
			nl, _ := nls[0].(map[string]any)
			if _, has := nl["default"]; has {
				t.Errorf("nativeLibs 仍保留 1.0 字段 default")
			}
			pms, _ := mf["providesModels"].([]any)
			if len(pms) == 0 {
				t.Fatalf("rapidocr providesModels 为空")
			}
			for i, it := range pms {
				pm, _ := it.(map[string]any)
				if _, has := pm["sizeBytes"]; has {
					t.Errorf("providesModels[%d] 仍保留 1.0 字段 sizeBytes", i)
				}
				if p, _ := pm["path"].(string); isAbsLikePath(p) {
					t.Errorf("providesModels[%d].path 仍为绝对路径: %s", i, p)
				}
			}
		}},
		{"conversion", "go", func(t *testing.T, mf map[string]any) {
			profiles, _ := mf["profiles"].(map[string]any)
			if len(profiles) == 0 {
				t.Fatalf("conversion profiles 为空")
			}
			for name, it := range profiles {
				pv, _ := it.(map[string]any)
				if e, _ := pv["entry"].(string); e == "" {
					t.Errorf("profiles.%s 缺 entry", name)
				}
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.id, func(t *testing.T) {
			fixture := filepath.Join("testdata", "legacy", c.id, "manifest.json")
			raw, err := os.ReadFile(fixture)
			if err != nil {
				t.Fatalf("读夹具 %s: %v", fixture, err)
			}
			var old map[string]any
			if err := json.Unmarshal(raw, &old); err != nil {
				t.Fatalf("解析夹具: %v", err)
			}
			src := filepath.Join(t.TempDir(), c.id)
			if err := os.MkdirAll(src, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(src, "manifest.json"), raw, 0o644); err != nil {
				t.Fatal(err)
			}
			// 1.0 真实目录 entry 文件存在；夹具用空占位文件满足加载期存在性规则。
			entry, _ := old["entry"].(string)
			if entry == "" {
				t.Fatalf("夹具缺 entry")
			}
			entryPath := filepath.Join(src, filepath.FromSlash(entry))
			if err := os.MkdirAll(filepath.Dir(entryPath), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(entryPath, nil, 0o644); err != nil {
				t.Fatal(err)
			}
			out := filepath.Join(t.TempDir(), c.id+"-2.0")
			if code := run([]string{"migrate", src, "-o", out}); code != 0 {
				t.Fatalf("migrate %s exit=%d，want 0", c.id, code)
			}
			res := validate.ValidateDir(out, validate.ModeRelease)
			if res.HasError() {
				t.Fatalf("迁移产物 validate --release 有 error: %+v", res.Errors())
			}
			mf := readManifest(t, filepath.Join(out, "manifest.json"))
			if mf["schemaVersion"] != float64(2) {
				t.Errorf("schemaVersion=%v，want 2", mf["schemaVersion"])
			}
			if mf["minHostVersion"] != "2.0.0" {
				t.Errorf("minHostVersion=%v，want 2.0.0", mf["minHostVersion"])
			}
			if mf["type"] != c.wantType {
				t.Errorf("type=%v，want %s", mf["type"], c.wantType)
			}
			if _, has := mf["dependencies"]; has {
				t.Errorf("产物仍含 1.0 字段 dependencies")
			}
			if c.check != nil {
				c.check(t, mf)
			}
		})
	}
}

func TestMigrateRejectsSameDirAndExistingOut(t *testing.T) {
	fixture := filepath.Join("testdata", "legacy", "hashcheck", "manifest.json")
	raw, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(t.TempDir(), "hashcheck")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "manifest.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "hashcheck.exe"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if code := run([]string{"migrate", src, "-o", src}); code != 1 {
		t.Errorf("输出目录=源目录应 exit=1，got %d", code)
	}
	out := filepath.Join(t.TempDir(), "out")
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "keep.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := run([]string{"migrate", src, "-o", out}); code != 1 {
		t.Errorf("非空输出目录应 exit=1，got %d", code)
	}
	if code := run([]string{"migrate", src, "-o", out, "--force"}); code != 0 {
		t.Errorf("--force 覆盖应 exit=0，got %d", code)
	}
	if _, err := os.Stat(filepath.Join(out, "keep.txt")); err == nil {
		t.Errorf("--force 应清理旧输出目录")
	}
}

func readManifest(t *testing.T, path string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读 manifest %s: %v", path, err)
	}
	var mf map[string]any
	if err := json.Unmarshal(raw, &mf); err != nil {
		t.Fatalf("解析 manifest %s: %v", path, err)
	}
	return mf
}
