// static_test.go：§6.9 静态服务单测（safeJoin 穿越防护 + 路由 + 占位页）。
package ipc

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"superware/kernel/internal/logx"
)

func newStaticServer(t *testing.T, root string) *Server {
	t.Helper()
	log, err := logx.New(filepath.Join(t.TempDir(), "logs"))
	if err != nil {
		t.Fatalf("logx.New: %v", err)
	}
	t.Cleanup(log.Close)
	return New("tok", root, nil, log)
}

// write 建目录写文件（测试辅助）。
func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSafeJoin(t *testing.T) {
	base := filepath.Join(t.TempDir(), "base")
	cases := []struct {
		sub  string
		want string // 空 = 拒绝
	}{
		{"index.html", "ok"},
		{"a/b/c.svg", "ok"},
		{"../etc/passwd", ""},
		{"..\\..\\windows\\system32\\cmd.exe", ""},
		{"a/../../b", ""},
		{"./ok.js", "ok"},
		{"", "ok"}, // 空 sub → base 自身
	}
	for _, c := range cases {
		got := safeJoin(base, c.sub)
		if (got == "") != (c.want == "") {
			t.Fatalf("safeJoin(%q): 拒绝判定不符，got %q", c.sub, got)
		}
		if got != "" && !strings.HasPrefix(got, filepath.Clean(base)+string(filepath.Separator)) && got != filepath.Clean(base) {
			t.Fatalf("safeJoin(%q): 结果 %q 逃出 base", c.sub, got)
		}
	}
}

func TestStaticRoutes(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "resources", "logo", "favicon.ico"), "ICO")
	write(t, filepath.Join(root, "resources", "icons", "x.svg"), "SVG")
	write(t, filepath.Join(root, "plugins", "oct.demo", "ui", "index.html"), "UI")
	write(t, filepath.Join(root, "plugins", "oct.demo", "ui", "app.js"), "JS")
	// G 段新增资产（§12.1：仓库根 resources/ 经 /res/* 暴露）。
	write(t, filepath.Join(root, "resources", "logo", "logo-16.png"), "PNG16")
	write(t, filepath.Join(root, "resources", "fonts", "LXGWWenKai-subset.woff2"), "WOFF2")
	write(t, filepath.Join(root, "resources", "shanhe12", "shanhe-01.svg"), "SHANHE")
	write(t, filepath.Join(root, "resources", "theme", "plugin.css"), "CSS")
	s := newStaticServer(t, root)

	req := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		s.staticHandler(rec, httptest.NewRequest("GET", path, nil))
		return rec
	}
	// §6.9 三路径。
	if rec := req("/favicon.ico"); rec.Code != 200 || rec.Body.String() != "ICO" {
		t.Fatalf("/favicon.ico: %d %q", rec.Code, rec.Body.String())
	}
	if rec := req("/res/icons/x.svg"); rec.Code != 200 || rec.Body.String() != "SVG" {
		t.Fatalf("/res/icons/x.svg: %d %q", rec.Code, rec.Body.String())
	}
	if rec := req("/plugin/oct.demo/ui/index.html"); rec.Code != 200 || rec.Body.String() != "UI" {
		t.Fatalf("/plugin/ui: %d %q", rec.Code, rec.Body.String())
	}
	// G 段资产四类（logo PNG / fonts woff2 / shanhe12 svg / theme css）。
	for _, c := range []struct{ path, want, mime string }{
		{"/res/logo/logo-16.png", "PNG16", "image/png"},
		{"/res/fonts/LXGWWenKai-subset.woff2", "WOFF2", "font/woff2"},
		{"/res/shanhe12/shanhe-01.svg", "SHANHE", "image/svg+xml"},
		{"/res/theme/plugin.css", "CSS", "text/css"},
	} {
		rec := req(c.path)
		if rec.Code != 200 || rec.Body.String() != c.want {
			t.Fatalf("%s: %d %q", c.path, rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, c.mime) {
			t.Fatalf("%s MIME: %q（应 %s）", c.path, got, c.mime)
		}
	}
	// MIME 表。
	if rec := req("/res/icons/x.svg"); !strings.HasPrefix(rec.Header().Get("Content-Type"), "image/svg+xml") {
		t.Fatalf("svg MIME: %q", rec.Header().Get("Content-Type"))
	}
	if rec := req("/plugin/oct.demo/ui/app.js"); !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/javascript") {
		t.Fatalf("js MIME: %q", rec.Header().Get("Content-Type"))
	}
	// M4 A 段（插件页字体 CORS）：/res/* 资产必须带 ACAO（sandbox iframe
	// origin null 加载字体/主题），/plugin/<id>/* 页面本体无需。
	for _, p := range []string{"/res/fonts/LXGWWenKai-subset.woff2", "/res/theme/plugin.css"} {
		if rec := req(p); rec.Header().Get("Access-Control-Allow-Origin") != "*" {
			t.Fatalf("%s 缺 Access-Control-Allow-Origin: *", p)
		}
	}
	if rec := req("/plugin/oct.demo/ui/index.html"); rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("插件页本体不应带 ACAO: %q", rec.Header().Get("Access-Control-Allow-Origin"))
	}
	// 不存在与未知路径。
	if rec := req("/nope"); rec.Code != 404 {
		t.Fatalf("未知路径应 404: %d", rec.Code)
	}
	if rec := req("/res/icons/missing.svg"); rec.Code != 404 {
		t.Fatalf("缺文件应 404: %d", rec.Code)
	}
	// 目录穿越（URL 层面 .. 在进入 handler 前被客户端规范化，
	// 这里直接发含 .. 的原始路径验证 handler 自身防护）。
	if rec := req("/res/../..//etc/passwd"); rec.Code == 200 {
		t.Fatalf("穿越路径不应 200: %d", rec.Code)
	}
	// 插件根无文件 → 回 index.html（§6.9 默认）。
	if rec := req("/plugin/oct.demo/ui/"); rec.Code != 200 || rec.Body.String() != "UI" {
		t.Fatalf("插件根 index 回退: %d %q", rec.Code, rec.Body.String())
	}
}

// TestDisabledPage：§6.9 disabled 插件占位页（不隐式启动进程；
// pluginDisabled 依赖 manager，此处只锁占位页文案契约）。
func TestDisabledPage(t *testing.T) {
	page := disabledPage("oct.demo")
	if !strings.Contains(page, "oct.demo") || !strings.Contains(page, "已禁用") {
		t.Fatalf("占位页应含插件 id 与禁用提示: %q", page)
	}
}
