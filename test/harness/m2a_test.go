// m2a_test.go：M2 A 段用例——宿主信道 WS 化 + §6.9 静态服务端到端。
//
// 覆盖：
//   - 坏 token 的 /ws 升级被拒（§5.4 防误连）；
//   - 静态服务三路径（/favicon.ico、/res/*、/plugin/<id>/ui/*）；
//   - WS 下 kernel.hello / 请求响应 / 事件广播（坏帧矩阵全量默认 WS 已覆盖，
//     此处只补 host 侧断言）。
//
// 注：M0 裸 TCP NDJSON 形态已随内核 http.Server 接管监听移除（纯 TCP 直连
// 会被判非法 HTTP 请求断连），无 TCP 回归用例——见内核 ipc/transport.go。
package harness

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestWSBadToken：/ws 坏 token → 403（§5.4 防误连；harness 侧断言）。
func TestWSBadToken(t *testing.T) {
	root := t.TempDir()
	inst := startOctd(t, root, "normal")
	dialWSBadToken(t, inst.port)
}

// TestStaticHTTP：§6.9 静态服务端到端（真实 octd 端口）。
func TestStaticHTTP(t *testing.T) {
	root := t.TempDir()
	inst := startOctd(t, root, "normal")

	// 装配静态资源：resources/{logo,icons} + plugins/<id>/ui/。
	resIcons := filepath.Join(root, "resources", "icons")
	if err := os.MkdirAll(resIcons, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(p, s string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(root, "resources", "logo", "favicon.ico"), "FAKEICO")
	write(filepath.Join(resIcons, "hello.svg"), `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"/>`)
	write(filepath.Join(root, "plugins", "oct.hello-go", "ui", "index.html"),
		`<!doctype html><html><head><meta charset="utf-8"><title>hello</title></head><body>ui-ok</body></html>`)

	base := func() string { return "http://127.0.0.1:" + strconv.Itoa(inst.port) }
	get := func(path string) (int, string, string) {
		t.Helper()
		resp, err := http.Get(base() + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, resp.Header.Get("Content-Type"), string(b)
	}

	if code, ctype, body := get("/favicon.ico"); code != 200 || !strings.HasPrefix(ctype, "image/x-icon") || body != "FAKEICO" {
		t.Fatalf("/favicon.ico: %d %q %q", code, ctype, body)
	}
	if code, ctype, _ := get("/res/icons/hello.svg"); code != 200 || !strings.HasPrefix(ctype, "image/svg+xml") {
		t.Fatalf("/res/icons/hello.svg: %d %q", code, ctype)
	}
	if code, ctype, body := get("/plugin/oct.hello-go/ui/index.html"); code != 200 ||
		!strings.HasPrefix(ctype, "text/html") || !strings.Contains(body, "ui-ok") {
		t.Fatalf("/plugin/ui: %d %q %q", code, ctype, body)
	}
	if code, _, _ := get("/no/such/path"); code != 404 {
		t.Fatalf("未知路径应 404，got %d", code)
	}
}
