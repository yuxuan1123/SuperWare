// mdeditor_stream_cases_test.go：M6 B1 数据面流用例（PROBLEMS 229）——
//   - TestMdeditorDataPlane20MB：20MB 临时文件经宿主开流写（host→plugin 原子
//     rename）→ 插件开流读（mdeditor.stream → 宿主消费端落盘）逐字节一致；
//     控制面响应仅元数据（≤2KB、content 为空）；写/读均不经控制面搬运 payload。
//   - TestMdeditorStreamNoOverwriteOnMismatch：流中断/字节数不符不覆盖目标、
//     不残留临时文件。
package harness

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func assembleMdeditor(t *testing.T, root string) {
	assembleGoPlugin(t, root, "mdeditor", mdeditorExe)
	grantPerms(t, root, map[string][]string{"mdeditor": {"file_read", "file_write"}})
}

func writeStreamFrame(w io.Writer, payload []byte) error {
	var head [4]byte
	binary.LittleEndian.PutUint32(head[:], uint32(len(payload)))
	if _, err := w.Write(head[:]); err != nil {
		return err
	}
	_, err := w.Write(payload)
	return err
}

func writeKind(rel string, bytes int64) string {
	return "mdeditor.write:" + strconv.FormatInt(bytes, 10) + ":" +
		base64.RawURLEncoding.EncodeToString([]byte(rel))
}

// TestMdeditorDataPlane20MB：20MB 写→读逐字节一致 + 控制面 payload 断言。
func TestMdeditorDataPlane20MB(t *testing.T) {
	root := t.TempDir()
	assembleMdeditor(t, root)
	dir := filepath.Join(t.TempDir(), "mdroot")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	inst := startOctd(t, root, "normal", nil)
	hc := inst.client
	_ = decodeResult(t, pluginCall(t, hc, 1, "mdeditor", "setroot", map[string]any{"dir": dir}, 15*time.Second))

	const size = 20 * 1024 * 1024
	payload := make([]byte, size)
	for i := range payload {
		payload[i] = byte(i*31 + i/251)
	}
	wantHash := sha256.Sum256(payload)

	// ── 写方向：宿主主动开流（$/stream.open → B 端推帧）→ 插件落临时文件
	// 校验字节数后原子 rename。 ─────────────────────────────────────────
	rel := "big20.md"
	_, pipeName := streamOpen(t, hc, "mdeditor", writeKind(rel, size))
	conn, err := dialHostPipe(pipeName)
	if err != nil {
		t.Fatalf("宿主连 B 端（写）: %v", err)
	}
	const chunk = 512 * 1024
	for off := 0; off < len(payload); off += chunk {
		end := off + chunk
		if end > len(payload) {
			end = len(payload)
		}
		if err := writeStreamFrame(conn, payload[off:end]); err != nil {
			t.Fatalf("写帧 offset=%d: %v", off, err)
		}
	}
	_ = conn.Close()
	done, ok := hc.waitCustomEvent("mdeditor.write.done", 30*time.Second)
	if !ok {
		t.Fatal("未收到 mdeditor.write.done（写流未完成）")
	}
	if okv, _ := done["ok"].(bool); !okv {
		t.Fatalf("写流结果失败: %+v", done)
	}
	written, err := os.ReadFile(filepath.Join(dir, rel))
	if err != nil {
		t.Fatalf("读取写回目标: %v", err)
	}
	if sha256.Sum256(written) != wantHash {
		t.Fatalf("写回落盘内容不一致（len=%d）", len(written))
	}

	// ── 读方向：插件 OpenStream → Emit mdeditor.stream → 宿主消费端连
	// hostPipe 落盘（字节数校验后 rename）。 ─────────────────────────────
	dest := filepath.Join(t.TempDir(), "readback-20m.bin")
	resp := pluginCall(t, hc, 2, "mdeditor", "read", map[string]any{"path": rel, "dest": dest}, 30*time.Second)
	if resp.Error != nil {
		t.Fatalf("read 失败: %+v", resp.Error)
	}
	// 判据：大文件响应不携带大 payload（控制面仅元数据）。
	if len(resp.Result) > 2048 {
		t.Fatalf("控制面响应携带大 payload：%d 字节（应 ≤2048 仅元数据）", len(resp.Result))
	}
	meta := decodeResult(t, resp)
	if meta["via"] != "stream" || meta["content"] != "" {
		t.Fatalf("read 元数据不符: %+v", meta)
	}
	ev, ok := hc.waitCustomEvent("mdeditor.stream", 10*time.Second)
	if !ok {
		t.Fatal("未收到 mdeditor.stream 事件")
	}
	hostPipe, _ := ev["hostPipe"].(string)
	evBytes, _ := ev["bytes"].(float64)
	if hostPipe == "" || int64(evBytes) != size {
		t.Fatalf("mdeditor.stream 事件字段不符: %+v", ev)
	}
	evPath, _ := ev["path"].(string)
	if evPath != dest {
		t.Fatalf("事件 path = %q（应 %q）", evPath, dest)
	}
	rconn, err := dialHostPipe(hostPipe)
	if err != nil {
		t.Fatalf("宿主消费端连 hostPipe: %v", err)
	}
	tmp := dest + ".host-tmp"
	f, err := os.Create(tmp)
	if err != nil {
		t.Fatal(err)
	}
	var total int64
	for {
		frame, rerr := readFrame(rconn)
		if rerr != nil {
			break
		}
		if _, werr := f.Write(frame); werr != nil {
			t.Fatalf("宿主落临时文件: %v", werr)
		}
		total += int64(len(frame))
	}
	_ = rconn.Close()
	_ = f.Close()
	if total != size {
		t.Fatalf("宿主收到字节数 = %d（应 %d）", total, size)
	}
	if err := os.Rename(tmp, dest); err != nil {
		t.Fatalf("宿主 rename: %v", err)
	}
	readBack, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("读取读回文件: %v", err)
	}
	if sha256.Sum256(readBack) != wantHash {
		t.Fatalf("20MB 写→读逐字节不一致（len=%d）", len(readBack))
	}
	if !bytes.Equal(readBack, payload) {
		t.Fatal("20MB 写→读 bytes.Equal 不一致")
	}
}

// TestMdeditorStreamNoOverwriteOnMismatch：写流字节数不符/中断 → 不覆盖已有
// 目标文件、不残留临时文件；小文件控制面读写回归仍绿。
func TestMdeditorStreamNoOverwriteOnMismatch(t *testing.T) {
	root := t.TempDir()
	assembleMdeditor(t, root)
	dir := filepath.Join(t.TempDir(), "mdroot")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	inst := startOctd(t, root, "normal", nil)
	hc := inst.client
	_ = decodeResult(t, pluginCall(t, hc, 1, "mdeditor", "setroot", map[string]any{"dir": dir}, 15*time.Second))

	// 小文件控制面写入（≤16MB 保留旧路径）。
	rel := "keep.md"
	w := decodeResult(t, pluginCall(t, hc, 2, "mdeditor", "write", map[string]any{
		"path": rel, "content": "OLD-CONTENT",
	}, 15*time.Second))
	if w["ok"] != true {
		t.Fatalf("小文件控制面写失败: %+v", w)
	}
	r := decodeResult(t, pluginCall(t, hc, 3, "mdeditor", "read", map[string]any{"path": rel}, 15*time.Second))
	if r["content"] != "OLD-CONTENT" || r["via"] == "stream" {
		t.Fatalf("小文件控制面读回归失败: %+v", r)
	}

	// 大文件写流声明 4096 字节但只发 10 字节后断流。
	_, pipeName := streamOpen(t, hc, "mdeditor", writeKind(rel, 4096))
	conn, err := dialHostPipe(pipeName)
	if err != nil {
		t.Fatalf("宿主连 B 端: %v", err)
	}
	if err := writeStreamFrame(conn, []byte("0123456789")); err != nil {
		t.Fatalf("写帧: %v", err)
	}
	_ = conn.Close()
	ev, ok := hc.waitCustomEvent("mdeditor.write.done", 15*time.Second)
	if !ok {
		t.Fatal("未收到 mdeditor.write.done")
	}
	if okv, _ := ev["ok"].(bool); okv {
		t.Fatalf("字节数不符不应 ok: %+v", ev)
	}
	target, err := os.ReadFile(filepath.Join(dir, rel))
	if err != nil || string(target) != "OLD-CONTENT" {
		t.Fatalf("目标文件被覆盖（应为 OLD-CONTENT）: %q err=%v", string(target), err)
	}
	if _, err := os.Stat(filepath.Join(dir, rel+".oct-tmp")); err == nil {
		t.Fatal("临时文件 .oct-tmp 未清理")
	}
}
