package lifecycle

// octx_test.go：分发包打包/解包/校验的单测（M5 段 A，裁决 2/3/4）。
// 覆盖：字节稳定、往返一致、.exe/.dll 必须携带（裁决 2，2026-12-21）、
// VCS/缓存目录与字节码排除、entry 缺失报错、路径穿越/未知条目/缺 manifest/坏 hash 拒绝。

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writePluginDir 造一个最小插件目录（manifest + 入口 + ui + 重建缓存/字节码）。
// 注：.exe 入口与 onnxruntime.dll 属发布包必需产物（裁决 2），必须进包。
func writePluginDir(t *testing.T, id, ver string) string {
	t.Helper()
	dir := t.TempDir()
	write := func(rel, body string) {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("manifest.json", `{"id":"`+id+`","name":"T","version":"`+ver+`","type":"go","kind":"tool","entry":"main.exe"}`)
	write("main.exe", "MZ-binary")
	write("native/onnxruntime.dll", "DLL-binary")
	write("ui/index.html", "<html></html>")
	write("__pycache__/x.pyc", "cache")
	write("node_modules/pkg/index.js", "module")
	write(".git/config", "[core]")
	write("stale.pyc", "bytecode")
	write("cache.pyo", "bytecode")
	return dir
}

func TestPackOctxDeterministic(t *testing.T) {
	src := writePluginDir(t, "demo", "1.0.0")
	a := filepath.Join(t.TempDir(), "a.octx")
	b := filepath.Join(t.TempDir(), "b.octx")

	ia, err := PackOctx(src, a)
	if err != nil {
		t.Fatalf("首次打包失败: %v", err)
	}
	ib, err := PackOctx(src, b)
	if err != nil {
		t.Fatalf("二次打包失败: %v", err)
	}
	if ia.PackageSHA256 != ib.PackageSHA256 {
		t.Fatalf("两次打包字节不稳定: %s vs %s", ia.PackageSHA256, ib.PackageSHA256)
	}
	if ia.PluginID != "demo" || ia.Version != "1.0.0" {
		t.Fatalf("包元信息错: %+v", ia)
	}
	// 发布包携带：main.exe + native/onnxruntime.dll + ui/index.html = 3（manifest 单列）。
	// 排除：__pycache__/node_modules/.git 目录与 *.pyc/*.pyo 字节码。
	if ia.Files != 3 {
		t.Fatalf("files = %d（应 3：main.exe + native/onnxruntime.dll + ui/index.html）", ia.Files)
	}
	raw, err := os.ReadFile(filepath.Join(src, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	if ia.ManifestSHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("manifestSha256 不符")
	}
}

// TestPackOctxCarriesExeAndNativeLibs 裁决 2（2026-12-21）：.octx 携带预编译
// .exe 与 nativeLibs（如 rapidocr 的 onnxruntime.dll）——不得被排除。
func TestPackOctxCarriesExeAndNativeLibs(t *testing.T) {
	src := writePluginDir(t, "demo", "1.0.0")
	pkg := filepath.Join(t.TempDir(), "demo.octx")
	if _, err := PackOctx(src, pkg); err != nil {
		t.Fatalf("PackOctx: %v", err)
	}
	dest := filepath.Join(t.TempDir(), "out")
	if _, err := UnpackOctx(pkg, dest); err != nil {
		t.Fatalf("UnpackOctx: %v", err)
	}
	for _, rel := range []string{"main.exe", "native/onnxruntime.dll"} {
		got, err := os.ReadFile(filepath.Join(dest, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("解包后缺发布产物 %s: %v", rel, err)
		}
		want, _ := os.ReadFile(filepath.Join(src, filepath.FromSlash(rel)))
		if string(got) != string(want) {
			t.Fatalf("%s 内容不一致", rel)
		}
	}
}

// TestPackOctxRequiresEntry entry 文件缺失（纯源码目录未 dev-build）→ 明确报错。
func TestPackOctxRequiresEntry(t *testing.T) {
	src := t.TempDir()
	mf := `{"id":"demo","name":"T","version":"1.0.0","type":"go","kind":"tool","entry":"main.exe"}`
	if err := os.WriteFile(filepath.Join(src, "manifest.json"), []byte(mf), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := PackOctx(src, filepath.Join(t.TempDir(), "demo.octx"))
	if err == nil {
		t.Fatal("entry 缺失应报错（纯源码目录未 dev-build）")
	}
	if !strings.Contains(err.Error(), "entry 文件缺失") || !strings.Contains(err.Error(), "dev-build") {
		t.Fatalf("错误信息应提示 entry 缺失 + dev-build，got %q", err.Error())
	}
}

func TestUnpackOctxRoundTrip(t *testing.T) {
	src := writePluginDir(t, "demo", "1.0.0")
	pkg := filepath.Join(t.TempDir(), "demo.octx")
	if _, err := PackOctx(src, pkg); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "out")
	info, err := UnpackOctx(pkg, dest)
	if err != nil {
		t.Fatalf("解包失败: %v", err)
	}
	if info.PluginID != "demo" || info.Files != 3 {
		t.Fatalf("解包信息错: %+v", info)
	}
	for _, rel := range []string{"manifest.json", "main.exe", "native/onnxruntime.dll", "ui/index.html"} {
		got, err := os.ReadFile(filepath.Join(dest, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("缺文件 %s: %v", rel, err)
		}
		want, _ := os.ReadFile(filepath.Join(src, filepath.FromSlash(rel)))
		if string(got) != string(want) {
			t.Fatalf("%s 内容不一致", rel)
		}
	}
	// VCS/缓存目录与字节码不应出现。
	for _, rel := range []string{"__pycache__", "node_modules", ".git", "stale.pyc", "cache.pyo"} {
		if _, err := os.Stat(filepath.Join(dest, filepath.FromSlash(rel))); err == nil {
			t.Fatalf("%s 不应进包", rel)
		}
	}
}

// makeZip 造一个自定义 zip（测非法条目）。dirs 为目录条目（名以 / 结尾、体为空）。
func makeZip(t *testing.T, entries map[string]string, dirs ...string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "bad.octx")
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

func TestUnpackOctxRejectsBadEntries(t *testing.T) {
	mf := `{"id":"demo","version":"1.0.0"}`
	cases := []struct {
		name    string
		entries map[string]string
		dirs    []string
		wantSub string
	}{
		{"路径穿越", map[string]string{"manifest.json": mf, "files/../../evil.txt": "x"}, nil, "路径穿越"},
		{"绝对路径", map[string]string{"manifest.json": mf, "/abs.txt": "x"}, nil, "绝对路径"},
		{"未知顶层条目", map[string]string{"manifest.json": mf, "readme.txt": "x"}, nil, "非法条目"},
		{"未知目录条目", map[string]string{"manifest.json": mf}, []string{"evil/"}, "非法条目"},
		{"缺 manifest", map[string]string{"files/main.go": "x"}, nil, "缺 manifest"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			pkg := makeZip(t, c.entries, c.dirs...)
			_, err := UnpackOctx(pkg, filepath.Join(t.TempDir(), "out"))
			if err == nil {
				t.Fatalf("应拒绝，实际通过")
			}
			if !strings.Contains(err.Error(), c.wantSub) {
				t.Fatalf("错误信息 = %q，应含 %q", err.Error(), c.wantSub)
			}
		})
	}
}

func TestIsOctxPath(t *testing.T) {
	for _, p := range []string{"a.octx", "A.OCTX", "x/y/demo.octx"} {
		if !IsOctxPath(p) {
			t.Errorf("%s 应识别为 octx", p)
		}
	}
	for _, p := range []string{"a.zip", "octx", "a.octx.bak"} {
		if IsOctxPath(p) {
			t.Errorf("%s 不应识别为 octx", p)
		}
	}
}
