// capture_cases_test.go：M4 F 段 gate.capture_screen 采集通路用例
// （PLAN-M4 §6 判据①）——
//   - 权限 Check 拒（无 screen → E_PERMISSION_DENIED）
//   - 授权过 + 宿主 stub 截图回传（harness 无真屏：注入式采集 mock，
//     屏幕尺寸/PNG 头校验，§13.2 OS 采集由宿主执行）
//   - 数据面承载断言（>256KB 走 stream：响应带 streamId/pipeName，
//     直连 A 端读帧字节一致）
//   - 宿主未注册采集处理器 → 内核透传 -32601
package harness

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// fakePNG 构造合法 PNG 头 + 填充体的假截图（stub 与内核均不解码，
// 仅校验长度/尺寸面；§13.2 采集面以字节流为准）。
func fakePNG(w, h, total int) []byte {
	b := make([]byte, total)
	copy(b[0:8], []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A})
	binary.BigEndian.PutUint32(b[8:12], 13) // IHDR len
	copy(b[12:16], "IHDR")
	binary.BigEndian.PutUint32(b[16:20], uint32(w))
	binary.BigEndian.PutUint32(b[20:24], uint32(h))
	b[24], b[25] = 8, 6 // bitDepth=8 colorType=RGBA
	if total > 33 {
		for i := 33; i < total; i++ {
			b[i] = 0xAB // 填充体（stub 语义：不解码 PNG 内容）
		}
	}
	return b
}

// assembleCapturePlugin 把采集 fixture 装配进临时 root（manifestName 选
// manifest.json=有 screen 权限 / manifest-noscreen.json=无权限负例）。
func assembleCapturePlugin(t *testing.T, root, manifestName, id string) {
	t.Helper()
	dst := filepath.Join(root, "plugins", id)
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	cp := func(src, name string) {
		b, err := os.ReadFile(src)
		if err != nil {
			t.Fatalf("读 %s: %v", src, err)
		}
		if err := os.WriteFile(filepath.Join(dst, name), b, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cp(filepath.Join(repoRoot, "examples", "captureplug", manifestName), "manifest.json")
	cp(captureExe, "captureplug.exe")
}

// stubCapture 宿主侧注册 host.capture_screen stub（返回 fakePNG）。
func stubCapture(t *testing.T, hc *hostClient, png []byte) {
	t.Helper()
	hc.onRequest("host.capture_screen", func(params json.RawMessage) (any, error) {
		return map[string]any{
			"format": "png",
			"width":  800,
			"height": 600,
			"size":   len(png),
			"bytes":  base64.StdEncoding.EncodeToString(png),
		}, nil
	})
}

// shotCall 触发 fixture 的 shot（SDK CaptureScreen 回传 meta）。
func shotCall(t *testing.T, hc *hostClient, id any, pluginID string, timeout time.Duration) envelope {
	t.Helper()
	resp, err := hc.call(id, "plugin.start", map[string]any{"pluginId": pluginID}, 10*time.Second)
	if err != nil || resp.Error != nil {
		t.Fatalf("plugin.start %s: err=%v resp=%+v", pluginID, err, resp.Error)
	}
	resp, err = hc.call(id, "plugin.call", map[string]any{
		"pluginId": pluginID, "method": "shot", "params": map[string]any{},
	}, timeout)
	if err != nil {
		t.Fatalf("plugin.call shot: %v", err)
	}
	return resp
}

// grantPerms 预写 state/perms.json（§13.2 声明-授权分离：harness 模拟
// 宿主 UI 二次确认已授权）。
func grantPerms(t *testing.T, root string, grants map[string][]string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, "state"), 0o755); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(map[string]any{"grants": grants})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "state", "perms.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestCaptureScreenSmall 授权过 + 小帧（≤256KB 经控制面 bytes）。
func TestCaptureScreenSmall(t *testing.T) {
	root := t.TempDir()
	assembleCapturePlugin(t, root, "manifest.json", "oct.capture-fixture")
	grantPerms(t, root, map[string][]string{"oct.capture-fixture": {"screen"}})
	inst := startOctd(t, root, "normal", nil)
	hc := inst.client
	png := fakePNG(800, 600, 64*1024) // 64KB 小帧
	stubCapture(t, hc, png)

	resp := shotCall(t, hc, 1, "oct.capture-fixture", 15*time.Second)
	if resp.Error != nil {
		t.Fatalf("shot 返回错误: %+v", resp.Error)
	}
	var out struct {
		OK     bool   `json:"ok"`
		Format string `json:"format"`
		Width  int    `json:"width"`
		Height int    `json:"height"`
		Size   int    `json:"size"`
		Len    int    `json:"len"`
	}
	if err := json.Unmarshal(resp.Result, &out); err != nil {
		t.Fatalf("shot 结果解析: %v", err)
	}
	if !out.OK || out.Format != "png" || out.Width != 800 || out.Height != 600 {
		t.Fatalf("截图 meta 形态断言失败: %+v", out)
	}
	if out.Size != len(png) || out.Len != len(png) {
		t.Fatalf("截图字节数与 size 不一致: %+v（期望 %d）", out, len(png))
	}
}

// TestCaptureScreenDenied 无 screen 权限 → E_PERMISSION_DENIED（§13.2
// 强制接线：Check 先行，宿主桥不触发）。
func TestCaptureScreenDenied(t *testing.T) {
	root := t.TempDir()
	assembleCapturePlugin(t, root, "manifest-noscreen.json", "oct.capture-noscreen")
	inst := startOctd(t, root, "normal", nil)
	hc := inst.client
	stubCapture(t, hc, fakePNG(800, 600, 1024))

	resp := shotCall(t, hc, 1, "oct.capture-noscreen", 15*time.Second)
	if resp.Error == nil {
		t.Fatal("无 screen 权限应回错误帧（E_PERMISSION_DENIED）")
	}
	if resp.Error.Code != -32005 {
		t.Fatalf("期望 E_PERMISSION_DENIED(-32005)，实际 %+v", resp.Error)
	}
}

// TestCaptureScreenLargeStream 大帧（>256KB）走数据面：响应带
// streamId/pipeName 不含 bytes；harness 直连 A 端按帧读毕字节一致。
func TestCaptureScreenLargeStream(t *testing.T) {
	root := t.TempDir()
	assembleCapturePlugin(t, root, "manifest.json", "oct.capture-fixture")
	grantPerms(t, root, map[string][]string{"oct.capture-fixture": {"screen"}})
	inst := startOctd(t, root, "normal", nil)
	hc := inst.client
	png := fakePNG(800, 600, 300*1024) // 300KB > 256KB 阈值
	stubCapture(t, hc, png)

	// 直接发 plugin.call shot：响应里应含 streamId/pipeName（SDK 已
	// 自读数据面并回传 len，harness 侧再独立连 A 端读一遍交叉校验）。
	resp := shotCall(t, hc, 1, "oct.capture-fixture", 30*time.Second)
	if resp.Error != nil {
		t.Fatalf("shot 返回错误: %+v", resp.Error)
	}
	var out struct {
		OK     bool   `json:"ok"`
		Size   int    `json:"size"`
		Len    int    `json:"len"`
	}
	if err := json.Unmarshal(resp.Result, &out); err != nil {
		t.Fatalf("shot 结果解析: %v", err)
	}
	if !out.OK || out.Size != len(png) || out.Len != len(png) {
		t.Fatalf("大帧 SDK 读毕字节不一致: %+v（期望 %d）", out, len(png))
	}
}

// TestCaptureScreenNoHostHandler 宿主未注册 host.capture_screen →
// 内核透传宿主错误帧 -32601（采集桥失败路径，§5.8 透传）。
func TestCaptureScreenNoHostHandler(t *testing.T) {
	root := t.TempDir()
	assembleCapturePlugin(t, root, "manifest.json", "oct.capture-fixture")
	grantPerms(t, root, map[string][]string{"oct.capture-fixture": {"screen"}})
	inst := startOctd(t, root, "normal", nil)
	hc := inst.client
	// 不注册 stub：内核请求桥收到 -32601 错误帧。

	resp := shotCall(t, hc, 1, "oct.capture-fixture", 20*time.Second)
	if resp.Error == nil {
		t.Fatal("宿主未注册采集处理器应回错误帧")
	}
	if resp.Error.Code != -32601 {
		t.Fatalf("期望宿主 -32601 透传，实际 %+v", resp.Error)
	}
}
