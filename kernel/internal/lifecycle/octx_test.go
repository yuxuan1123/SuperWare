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
	"strconv"
	"strings"
	"testing"

	"superware/kernel/internal/errs"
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

// TestUnpackOctxRejectsSymlink 符号链接条目拒绝（停点 2 裁决 6：缺符号链接用例）。
func TestUnpackOctxRejectsSymlink(t *testing.T) {
	mf := `{"id":"demo","version":"1.0.0"}`
	p := filepath.Join(t.TempDir(), "link.octx")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, _ := zw.Create("manifest.json")
	_, _ = w.Write([]byte(mf))
	hdr := &zip.FileHeader{Name: "files/evil", Method: zip.Deflate}
	hdr.SetMode(os.ModeSymlink | 0o777)
	w2, err := zw.CreateHeader(hdr)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w2.Write([]byte("../../etc/passwd"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if _, err := UnpackOctx(p, filepath.Join(t.TempDir(), "out")); err == nil || !strings.Contains(err.Error(), "符号链接") {
		t.Fatalf("符号链接条目应被拒并含「符号链接」，got %v", err)
	}
}

// TestUnpackOctxRejectsTooManyEntries 条目数上限（zip bomb 防御一，>20000 拒绝）。
func TestUnpackOctxRejectsTooManyEntries(t *testing.T) {
	mf := `{"id":"demo","version":"1.0.0"}`
	p := filepath.Join(t.TempDir(), "many.octx")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, _ := zw.Create("manifest.json")
	_, _ = w.Write([]byte(mf))
	for i := 0; i < octxMaxEntries; i++ {
		w, err := zw.Create("files/f" + strconv.Itoa(i) + ".txt")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte("x"))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if _, err := UnpackOctx(p, filepath.Join(t.TempDir(), "out")); err == nil || !strings.Contains(err.Error(), "超上限") {
		t.Fatalf("超 20000 条目应被拒，got %v", err)
	}
}

// TestUnpackOctxRejectsUnpackedSizeBomb 解压总大小上限（zip bomb 防御二，>2GiB 拒绝）。
// 用 CreateRaw 伪造「声明 3 GiB」的条目头（实际数据 16 字节），不真实压缩 3 GiB：
// 旧写法压缩 3 GiB 零字节在 -race 下耗时数分钟，且旧 UnpackOctx 先整条读入内存再判
// （2 GiB 分配 → ThreadSanitizer failed to allocate …）；现实现按中央目录声明大小
// 预检即拒 + 流式落盘，本用例毫秒级完成。
func TestUnpackOctxRejectsUnpackedSizeBomb(t *testing.T) {
	mf := `{"id":"demo","version":"1.0.0"}`
	p := filepath.Join(t.TempDir(), "bomb.octx")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, _ := zw.Create("manifest.json")
	_, _ = w.Write([]byte(mf))
	hdr := &zip.FileHeader{
		Name:               "files/bomb.bin",
		Method:             zip.Store,
		CompressedSize64:   16,
		UncompressedSize64: 3 << 30, // 声明 3 GiB（解包侧按声明大小预检拒绝，不读数据）
		CRC32:              0,
	}
	w2, err := zw.CreateRaw(hdr)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w2.Write(make([]byte, 16)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := UnpackOctx(p, filepath.Join(t.TempDir(), "out")); err == nil || !strings.Contains(err.Error(), "超上限") {
		t.Fatalf("解压超 2GiB 应被拒，got %v", err)
	}
}

// TestOctxImportErrorCodeCeiling 坏包只回 -32602/-32022/-32003，不新增错误码（封顶断言）。
func TestOctxImportErrorCodeCeiling(t *testing.T) {
	mgr, _ := newHostPanelsFixture(t)
	id := "oct.ceiling"
	src := filepath.Join(t.TempDir(), id)
	sum := writeVersionedPlugin(t, src, id, "1.0.0")
	pkg := filepath.Join(t.TempDir(), "bad.octx")
	if _, err := PackOctx(src, pkg); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		fn   func() *errs.Error
	}{
		{"整包 hash 不符", func() *errs.Error {
			_, e := mgr.ImportPlugin(pkg, sum, "00"+strings.Repeat("0", 62))
			return e
		}},
		{"manifest hash 不符", func() *errs.Error {
			_, e := mgr.ImportPlugin(pkg, strings.Repeat("0", 64), "")
			return e
		}},
		{"不存在包", func() *errs.Error {
			_, e := mgr.ImportPlugin(filepath.Join(t.TempDir(), "nope.octx"), sum, "")
			return e
		}},
		{"目录缺 manifest", func() *errs.Error {
			_, e := mgr.ImportPlugin(t.TempDir(), sum, "")
			return e
		}},
		{"回滚无历史", func() *errs.Error {
			if _, e := mgr.ImportPlugin(src, sum, ""); e != nil {
				t.Fatalf("装 v1: %v", e)
			}
			_, e := mgr.RollbackPlugin(id)
			return e
		}},
		{"回滚未登记", func() *errs.Error {
			_, e := mgr.RollbackPlugin("oct.nobody")
			return e
		}},
		{"坏 zip", func() *errs.Error {
			bad := filepath.Join(t.TempDir(), "notzip.octx")
			_ = os.WriteFile(bad, []byte("not a zip"), 0o644)
			_, e := mgr.ImportPlugin(bad, sum, "")
			return e
		}},
	}
	// 封顶集合：-32602 E_INVALID_PARAMS / -32022 E_INSTALL_HASH_MISMATCH /
	// -32003 E_PLUGIN_MISSING / -32010 E_IO（目录 manifest 不可读等 IO 错）。
	allowedSet := map[int]bool{-32602: true, -32022: true, -32003: true, -32010: true}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := c.fn()
			if e == nil {
				t.Fatalf("应失败")
			}
			if !allowedSet[e.Code] {
				t.Fatalf("错误码 %d 不在封顶集合（-32602/-32022/-32003）", e.Code)
			}
		})
	}
}

// TestOctxInstalledCarriesNativeLibs 真实 .octx 含 nativeLibs（.dll）安装后在场的用例。
func TestOctxInstalledCarriesNativeLibs(t *testing.T) {
	mgr, root := newHostPanelsFixture(t)
	id := "oct.native-demo"
	src := filepath.Join(t.TempDir(), id)
	if err := os.MkdirAll(filepath.Join(src, "native"), 0o755); err != nil {
		t.Fatal(err)
	}
	mf := fixtureManifestVer(id, "Native Demo", "1.0.0")
	sum := sha256Hex(t, mf)
	if err := os.WriteFile(filepath.Join(src, "manifest.json"), []byte(mf), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "fixture.exe"), []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "native", "onnxruntime.dll"), []byte("DLL"), 0o644); err != nil {
		t.Fatal(err)
	}
	pkg := filepath.Join(t.TempDir(), id+".octx")
	info, err := PackOctx(src, pkg)
	if err != nil {
		t.Fatalf("PackOctx: %v", err)
	}
	if info.Files != 2 { // fixture.exe + native/onnxruntime.dll（manifest 单列）
		t.Fatalf("files = %d，want 2（exe + dll）", info.Files)
	}
	if _, e := mgr.ImportPlugin(pkg, info.ManifestSHA256, info.PackageSHA256); e != nil {
		t.Fatalf("ImportPlugin: %v", e)
	}
	dll := filepath.Join(root, "state", "plugins-installed", id, "native", "onnxruntime.dll")
	if b, err := os.ReadFile(dll); err != nil || string(b) != "DLL" {
		t.Fatalf("安装目录缺 nativeLibs: %v %q", err, b)
	}
	_ = sum
}

func sha256Hex(t *testing.T, s string) string {
	t.Helper()
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}
