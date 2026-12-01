// stream_cases.go：M3 E 段数据面用例（§3.5 ADR-5；PLAN-M3 E 段判据）——
//   - TestStreamLarge：>256KB（1MB）帧经数据面回环字节一致（插件写 → 宿主
//     直连管道读）
//   - TestStreamOverlimit：控制面 $/stream.write 超 maxFrameBytes → -32020
//   - TestStreamUndeclared：未声明 dataChannel 的插件 open → -32020 引导
package harness

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// assembleStreamPlugins 装配 streamplug（dataChannel.maxFrameBytes=2MB）。
func assembleStreamPlugins(t *testing.T, root string) {
	t.Helper()
	dst := filepath.Join(root, "plugins", "oct.stream-fixture")
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(repoRoot, "examples", "streamplug", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dst, "manifest.json"), b, 0o755); err != nil {
		t.Fatal(err)
	}
	exe, err := os.ReadFile(streamExe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dst, "streamplug.exe"), exe, 0o755); err != nil {
		t.Fatal(err)
	}
}

func startStreamOctd(t *testing.T) *octdInstance {
	root := t.TempDir()
	assembleStreamPlugins(t, root)
	return startOctd(t, root, "normal", nil)
}

// streamOpen 宿主 $/stream.open → {streamId, pipeName}。
func streamOpen(t *testing.T, hc *hostClient, pluginID, kind string) (string, string) {
	t.Helper()
	resp, err := hc.call(71, "$/stream.open",
		map[string]any{"pluginId": pluginID, "kind": kind}, 10*time.Second)
	if err != nil {
		t.Fatalf("$/stream.open: %v", err)
	}
	if resp.Error != nil {
		t.Fatalf("open 返回错误: %+v", resp.Error)
	}
	var so struct {
		StreamID string `json:"streamId"`
		PipeName string `json:"pipeName"`
	}
	if err := json.Unmarshal(resp.Result, &so); err != nil {
		t.Fatal(err)
	}
	return so.StreamID, so.PipeName
}

// readFrame 宿主侧从 B 端读一帧（4B LE length + payload，与内核 datach 一致）。
func readFrame(conn io.Reader) ([]byte, error) {
	var head [4]byte
	if _, err := io.ReadFull(conn, head[:]); err != nil {
		return nil, err
	}
	payload := make([]byte, binary.LittleEndian.Uint32(head[:]))
	if _, err := io.ReadFull(conn, payload); err != nil {
		return nil, err
	}
	return payload, nil
}

// TestStreamLarge：§3.5 数据面回环——插件 announce 后写 1MB 模式字节，
// 宿主直连 B 端管道读回，字节全等（>256KB 建议走数据面 ✓）。
func TestStreamLarge(t *testing.T) {
	inst := startStreamOctd(t)
	hc := inst.client
	if _, err := hc.call(70, "plugin.start",
		map[string]any{"pluginId": "oct.stream-fixture"}, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if !hc.waitEventState("running", 1, 10*time.Second) {
		t.Fatal("插件未 running")
	}
	streamID, pipeName := streamOpen(t, hc, "oct.stream-fixture", "blob")
	if streamID == "" || pipeName == "" {
		t.Fatalf("open 响应缺字段: %s %s", streamID, pipeName)
	}
	conn, err := dialHostPipe(pipeName)
	if err != nil {
		t.Fatalf("宿主连 B 端: %v", err)
	}
	payload, err := readFrame(conn)
	if err != nil {
		t.Fatalf("宿主读帧: %v", err)
	}
	want := make([]byte, 1024*1024)
	for i := range want {
		want[i] = byte(i)
	}
	if !bytes.Equal(payload, want) {
		t.Fatalf("回环字节不一致: len=%d", len(payload))
	}
	_ = conn.Close()
	// 关流。
	if resp, err := hc.call(72, "$/stream.close",
		map[string]any{"streamId": streamID}, 10*time.Second); err != nil || resp.Error != nil {
		t.Fatalf("close: %v %+v", err, resp.Error)
	}
}

// TestStreamOverlimit：控制面写超 maxFrameBytes（2MB）→ -32020。
func TestStreamOverlimit(t *testing.T) {
	inst := startStreamOctd(t)
	hc := inst.client
	if _, err := hc.call(80, "plugin.start",
		map[string]any{"pluginId": "oct.stream-fixture"}, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if !hc.waitEventState("running", 1, 10*time.Second) {
		t.Fatal("插件未 running")
	}
	streamID, _ := streamOpen(t, hc, "oct.stream-fixture", "blob")
	// 3MB > 2MB。
	big := make([]byte, 3*1024*1024)
	resp, err := hc.call(81, "$/stream.write", map[string]any{
		"streamId": streamID,
		"data":     base64.StdEncoding.EncodeToString(big),
	}, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Error == nil || resp.Error.Code != -32020 {
		t.Fatalf("超限应 -32020 E_FRAME_TOO_LARGE: %+v", resp.Error)
	}
}

// TestStreamUndeclared：未声明 dataChannel 的插件（hello-go）→ open 拒绝
// -32020 引导（PLAN-M3 E 段判据「未声明拒绝」）。
func TestStreamUndeclared(t *testing.T) {
	root := t.TempDir()
	assembleStreamPlugins(t, root)
	// 追加 hello-go（无 dataChannel）。
	dst := filepath.Join(root, "plugins", "oct.hello-go")
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	hb, err := os.ReadFile(filepath.Join(repoRoot, "examples", "hello-go", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dst, "manifest.json"), hb, 0o755); err != nil {
		t.Fatal(err)
	}
	exe, err := os.ReadFile(goExe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dst, "oct.hello-go.exe"), exe, 0o755); err != nil {
		t.Fatal(err)
	}
	inst := startOctd(t, root, "normal", nil)
	hc := inst.client
	if _, err := hc.call(90, "plugin.start",
		map[string]any{"pluginId": "oct.hello-go"}, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	resp, err := hc.call(91, "$/stream.open",
		map[string]any{"pluginId": "oct.hello-go", "kind": "blob"}, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Error == nil || resp.Error.Code != -32020 {
		t.Fatalf("未声明 dataChannel 应 -32020: %+v", resp.Error)
	}
}
