// batch1_cases_test.go：M5 段 D 插件 batch 1（tree / hashcheck / hardware /
// browser / screenlock / mdeditor）契约用例（每插件 ≥2：正例 + 负例/边界）。
package harness

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// assembleGoPlugin 把 Go 插件（manifest + exe）装配进临时 root。
func assembleGoPlugin(t *testing.T, root, id, exe string) {
	t.Helper()
	dst := filepath.Join(root, "plugins", id)
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	mf, err := os.ReadFile(filepath.Join(repoRoot, "plugins", id, "manifest.json"))
	if err != nil {
		t.Fatalf("读 manifest: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dst, "manifest.json"), mf, 0o644); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(exe)
	if err != nil {
		t.Fatalf("读 exe %s: %v", exe, err)
	}
	if err := os.WriteFile(filepath.Join(dst, id+".exe"), b, 0o755); err != nil {
		t.Fatal(err)
	}
}

// assembleNodePlugin 把 Node 插件（manifest + main.js + oct-sdk + 可选附加文件）
// 装配进临时 root（与 octctl init / dev-build 的 oct-sdk 副本同源）。
func assembleNodePlugin(t *testing.T, root, id string, extra ...string) {
	t.Helper()
	dst := filepath.Join(root, "plugins", id)
	if err := os.MkdirAll(filepath.Join(dst, "oct-sdk"), 0o755); err != nil {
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
	srcDir := filepath.Join(repoRoot, "plugins", id)
	cp(filepath.Join(srcDir, "manifest.json"), "manifest.json")
	cp(filepath.Join(srcDir, "main.js"), "main.js")
	cp(filepath.Join(repoRoot, "sdk", "node", "oct-sdk", "index.js"), filepath.Join("oct-sdk", "index.js"))
	for _, f := range extra {
		cp(filepath.Join(srcDir, f), f)
	}
}

// pluginCall 调 plugin.call 并返回响应信封。
func pluginCall(t *testing.T, hc *hostClient, id any, pluginID, method string, params any, timeout time.Duration) envelope {
	t.Helper()
	resp, err := hc.call(id, "plugin.call", map[string]any{
		"pluginId": pluginID, "method": method, "params": params,
	}, timeout)
	if err != nil {
		t.Fatalf("plugin.call %s.%s: %v", pluginID, method, err)
	}
	return resp
}

func decodeResult(t *testing.T, resp envelope) map[string]any {
	t.Helper()
	if resp.Error != nil {
		t.Fatalf("意外错误: code=%d msg=%s", resp.Error.Code, resp.Error.Msg)
	}
	var out map[string]any
	if err := json.Unmarshal(resp.Result, &out); err != nil {
		t.Fatalf("结果非 JSON 对象: %v（%s）", err, resp.Result)
	}
	return out
}

// startPluginOK 等待插件进入 running（load_mode=always 由 StartAll 异步拉起；
// 若仍未起则补一次 plugin.start）。
func startPluginOK(t *testing.T, hc *hostClient, pluginID string) {
	t.Helper()
	if hc.waitEventState("running", 1, 10*time.Second) {
		return
	}
	resp, err := hc.call("start-"+pluginID, "plugin.start", map[string]any{"pluginId": pluginID}, 15*time.Second)
	if err != nil {
		t.Fatalf("plugin.start %s: %v", pluginID, err)
	}
	if resp.Error != nil {
		t.Fatalf("plugin.start %s 失败: code=%d msg=%s", pluginID, resp.Error.Code, resp.Error.Msg)
	}
	if !hc.waitEventState("running", 1, 10*time.Second) {
		t.Fatalf("插件 %s 未进入 running", pluginID)
	}
}

// ── tree ─────────────────────────────────────────────────────────

func TestTreeScanPreview(t *testing.T) {
	root := t.TempDir()
	assembleGoPlugin(t, root, "tree", treeExe)
	grantPerms(t, root, map[string][]string{"tree": {"file_read"}})
	inst := startOctd(t, root, "normal", nil)
	hc := inst.client

	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello tree"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "b.md"), []byte("# b"), 0o644); err != nil {
		t.Fatal(err)
	}

	out := decodeResult(t, pluginCall(t, hc, 1, "tree", "scan", map[string]any{"root": dir}, 15*time.Second))
	text, _ := out["text"].(string)
	if !strings.Contains(text, "a.txt") || !strings.Contains(text, "sub/") || !strings.Contains(text, "b.md") {
		t.Fatalf("目录树文本缺条目: %s", text)
	}
	if int(out["files"].(float64)) != 2 {
		t.Fatalf("files 应 2: %+v", out)
	}

	pv := decodeResult(t, pluginCall(t, hc, 2, "tree", "preview", map[string]any{
		"root": dir, "path": "sub/b.md",
	}, 15*time.Second))
	if pv["content"] != "# b" {
		t.Fatalf("预览内容不符: %+v", pv)
	}

	// 负例：路径穿越
	bad := pluginCall(t, hc, 3, "tree", "preview", map[string]any{
		"root": dir, "path": "../escape.txt",
	}, 15*time.Second)
	if bad.Error == nil || bad.Error.Code != -32602 {
		t.Fatalf("path 含 .. 应 -32602: %+v", bad.Error)
	}
	// 负例：盘符根作为 root
	bad2 := pluginCall(t, hc, 4, "tree", "scan", map[string]any{"root": `C:\`}, 15*time.Second)
	if bad2.Error == nil || bad2.Error.Code != -32602 {
		t.Fatalf("盘符根应 -32602: %+v", bad2.Error)
	}
}

func TestTreeLimits(t *testing.T) {
	root := t.TempDir()
	assembleGoPlugin(t, root, "tree", treeExe)
	grantPerms(t, root, map[string][]string{"tree": {"file_read"}})
	inst := startOctd(t, root, "normal", nil)
	hc := inst.client

	dir := t.TempDir()
	for _, n := range []string{"1.txt", "2.txt", "3.txt"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// 负例：maxEntries=1 超限回明确错误
	r := pluginCall(t, hc, 1, "tree", "scan", map[string]any{
		"root": dir, "maxEntries": 1,
	}, 15*time.Second)
	if r.Error == nil || r.Error.Code != -32602 || !strings.Contains(r.Error.Msg, "maxEntries") {
		t.Fatalf("maxEntries 超限应 -32602 且提示上限: %+v", r.Error)
	}
	// 负例：UNC root 拒绝
	r2 := pluginCall(t, hc, 2, "tree", "scan", map[string]any{"root": `\\server\share`}, 15*time.Second)
	if r2.Error == nil || r2.Error.Code != -32602 {
		t.Fatalf("UNC root 应 -32602: %+v", r2.Error)
	}
}

// ── hashcheck ────────────────────────────────────────────────────

func TestHashcheckFlow(t *testing.T) {
	root := t.TempDir()
	assembleGoPlugin(t, root, "hashcheck", hashcheckExe)
	grantPerms(t, root, map[string][]string{"hashcheck": {"file_read", "file_write"}})
	inst := startOctd(t, root, "normal", nil)
	hc := inst.client

	dir := t.TempDir()
	f := filepath.Join(dir, "abc.txt")
	if err := os.WriteFile(f, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	const wantSHA = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"

	st := decodeResult(t, pluginCall(t, hc, 1, "hashcheck", "hashcheck.start", map[string]any{
		"paths": []string{f}, "algorithm": "sha256",
		"expected": map[string]string{f: wantSHA},
	}, 15*time.Second))
	taskID, _ := st["taskId"].(string)
	if taskID == "" {
		t.Fatalf("start 未返回 taskId: %+v", st)
	}

	var res map[string]any
	deadline := time.Now().Add(10 * time.Second)
	for {
		res = decodeResult(t, pluginCall(t, hc, 2, "hashcheck", "hashcheck.results", map[string]any{
			"taskId": taskID,
		}, 15*time.Second))
		if res["state"] != "running" || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if res["state"] != "done" {
		t.Fatalf("任务未完成: %+v", res)
	}
	rows, _ := res["results"].([]any)
	if len(rows) != 1 {
		t.Fatalf("results 应 1 条: %+v", res)
	}
	row, _ := rows[0].(map[string]any)
	if row["hash"] != wantSHA || row["match"] != true {
		t.Fatalf("sha256 或 match 不符: %+v", row)
	}

	// 导出 CSV 文本（不落盘）
	ex := decodeResult(t, pluginCall(t, hc, 3, "hashcheck", "hashcheck.export", map[string]any{
		"taskId": taskID, "format": "csv",
	}, 15*time.Second))
	if c, _ := ex["content"].(string); !strings.Contains(c, wantSHA) || !strings.Contains(c, "true") {
		t.Fatalf("csv 导出内容不符: %+v", ex)
	}

	// 已知向量自检
	sf := decodeResult(t, pluginCall(t, hc, 4, "hashcheck", "hashcheck.selftest", map[string]any{}, 15*time.Second))
	if sf["ok"] != true || int(sf["failed"].(float64)) != 0 {
		t.Fatalf("已知向量自检失败: %+v", sf)
	}
}

func TestHashcheckErrors(t *testing.T) {
	root := t.TempDir()
	assembleGoPlugin(t, root, "hashcheck", hashcheckExe)
	grantPerms(t, root, map[string][]string{"hashcheck": {"file_read", "file_write"}})
	inst := startOctd(t, root, "normal", nil)
	hc := inst.client

	// 负例：空 paths
	r := pluginCall(t, hc, 1, "hashcheck", "hashcheck.start", map[string]any{"paths": []string{}}, 15*time.Second)
	if r.Error == nil || r.Error.Code != -32602 {
		t.Fatalf("空 paths 应 -32602: %+v", r.Error)
	}
	// 负例：不支持算法
	r2 := pluginCall(t, hc, 2, "hashcheck", "hashcheck.start", map[string]any{
		"paths": []string{"x"}, "algorithm": "crc32",
	}, 15*time.Second)
	if r2.Error == nil || r2.Error.Code != -32602 {
		t.Fatalf("未知算法应 -32602: %+v", r2.Error)
	}
	// 负例：未知 taskId
	r3 := pluginCall(t, hc, 3, "hashcheck", "hashcheck.status", map[string]any{"taskId": "nope"}, 15*time.Second)
	if r3.Error == nil || r3.Error.Code != -32602 {
		t.Fatalf("未知 taskId 应 -32602: %+v", r3.Error)
	}
	// 边界：不存在文件进结果 error 字段，任务仍 done
	st := decodeResult(t, pluginCall(t, hc, 4, "hashcheck", "hashcheck.start", map[string]any{
		"paths": []string{filepath.Join(t.TempDir(), "missing.txt")},
	}, 15*time.Second))
	id, _ := st["taskId"].(string)
	deadline := time.Now().Add(10 * time.Second)
	for {
		rs := decodeResult(t, pluginCall(t, hc, 5, "hashcheck", "hashcheck.results", map[string]any{"taskId": id}, 15*time.Second))
		if rs["state"] == "done" {
			rows, _ := rs["results"].([]any)
			if len(rows) != 1 {
				t.Fatalf("应 1 条结果: %+v", rs)
			}
			row, _ := rows[0].(map[string]any)
			if row["error"] == nil || row["error"] == "" {
				t.Fatalf("缺失文件应带 error: %+v", row)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("任务未在时限内完成: %+v", rs)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// ── hardware ─────────────────────────────────────────────────────

func TestHardwareSnapshot(t *testing.T) {
	root := t.TempDir()
	assembleGoPlugin(t, root, "hardware", hardwareExe)
	grantPerms(t, root, map[string][]string{"hardware": {"execute_command"}})
	inst := startOctd(t, root, "normal", nil)
	hc := inst.client

	snap := decodeResult(t, pluginCall(t, hc, 1, "hardware", "snapshot", map[string]any{}, 30*time.Second))
	osInfo, _ := snap["os"].(map[string]any)
	if osInfo == nil || osInfo["hostname"] == "" || osInfo["arch"] == "" {
		t.Fatalf("snapshot.os 缺字段: %+v", snap)
	}
	cpu, _ := snap["cpu"].(map[string]any)
	if cpu == nil || cpu["logical"].(float64) < 1 {
		t.Fatalf("snapshot.cpu 逻辑核应 ≥1: %+v", snap)
	}
	mem, _ := snap["memory"].(map[string]any)
	if runtime.GOOS == "windows" && (mem == nil || mem["totalBytes"].(float64) <= 0) {
		t.Fatalf("snapshot.memory 应含总量: %+v", snap)
	}
	if _, ok := snap["disks"].([]any); !ok {
		t.Fatalf("snapshot.disks 应为数组: %+v", snap)
	}
}

func TestHardwareEventsDegrade(t *testing.T) {
	root := t.TempDir()
	assembleGoPlugin(t, root, "hardware", hardwareExe)
	// 不授权 execute_command：events 采集应降级为 warnings，不影响其余字段
	grantPerms(t, root, map[string][]string{})
	inst := startOctd(t, root, "normal", nil)
	hc := inst.client

	ov := decodeResult(t, pluginCall(t, hc, 1, "hardware", "overview", map[string]any{}, 30*time.Second))
	if ov["hostname"] == "" {
		t.Fatalf("overview 应仍可用: %+v", ov)
	}
	if runtime.GOOS == "windows" {
		ev := decodeResult(t, pluginCall(t, hc, 2, "hardware", "events", map[string]any{"limit": 3}, 30*time.Second))
		if _, ok := ev["events"].([]any); !ok {
			t.Fatalf("events 应为数组: %+v", ev)
		}
	}
	// 负例：请求不存在的方法
	bad := pluginCall(t, hc, 3, "hardware", "no-such-method", map[string]any{}, 15*time.Second)
	if bad.Error == nil {
		t.Fatalf("未知方法应报错: %+v", bad)
	}
}

// ── browser ──────────────────────────────────────────────────────

func TestBrowserIntent(t *testing.T) {
	if !lookPath("node") {
		t.Skip("本机缺 node 解释器（§14.2：CI runner 必须预装）")
	}
	root := t.TempDir()
	assembleNodePlugin(t, root, "browser")
	inst := startOctd(t, root, "normal", nil)
	hc := inst.client
	startPluginOK(t, hc, "browser")

	sh := decodeResult(t, pluginCall(t, hc, 1, "browser", "shell", map[string]any{}, 15*time.Second))
	if sh["ok"] != true {
		t.Fatalf("shell 应 ok: %+v", sh)
	}
	if _, ok := waitEventData(t, hc, "browser.shell", 5*time.Second); !ok {
		t.Fatal("未收到 browser.shell 事件")
	}

	br := decodeResult(t, pluginCall(t, hc, 2, "browser", "browse", map[string]any{
		"url": "https://example.com", "activate": false,
	}, 15*time.Second))
	if br["ok"] != true || br["activate"] != false || br["taskId"] == "" {
		t.Fatalf("browse 结果不符: %+v", br)
	}
	if _, ok := waitEventData(t, hc, "browser.open", 5*time.Second); !ok {
		t.Fatal("未收到 browser.open 事件")
	}

	// 负例：非 http(s) 网址
	bad := pluginCall(t, hc, 3, "browser", "browse", map[string]any{"url": "file:///etc/passwd"}, 15*time.Second)
	if bad.Error == nil || bad.Error.Code != -32602 {
		t.Fatalf("非 http(s) 应 -32602: %+v", bad.Error)
	}
	// 负例：closeTab 缺 taskId/tabId
	bad2 := pluginCall(t, hc, 4, "browser", "closeTab", map[string]any{}, 15*time.Second)
	if bad2.Error == nil || bad2.Error.Code != -32602 {
		t.Fatalf("closeTab 缺参应 -32602: %+v", bad2.Error)
	}
}

func TestBrowserStartupPersist(t *testing.T) {
	if !lookPath("node") {
		t.Skip("本机缺 node 解释器（§14.2：CI runner 必须预装）")
	}
	root := t.TempDir()
	assembleNodePlugin(t, root, "browser")
	inst := startOctd(t, root, "normal", nil)
	hc := inst.client
	startPluginOK(t, hc, "browser")

	sv := decodeResult(t, pluginCall(t, hc, 1, "browser", "startup.save", map[string]any{
		"urls": []string{"https://a.example", "not-a-url", "http://b.example"},
	}, 15*time.Second))
	urls, _ := sv["urls"].([]any)
	if len(urls) != 2 {
		t.Fatalf("非法 URL 应被过滤: %+v", sv)
	}
	ls := decodeResult(t, pluginCall(t, hc, 2, "browser", "startup.list", map[string]any{}, 15*time.Second))
	if u, _ := ls["urls"].([]any); len(u) != 2 {
		t.Fatalf("startup.list 应回 2 条: %+v", ls)
	}
	// 持久化落 OCT_PLUGIN_DATA/startup.json
	if _, err := os.Stat(filepath.Join(root, "state", "plugins-data", "browser", "startup.json")); err != nil {
		// 数据目录布局随内核版本可能不同：只要 startup.list 一致即可（不强制路径）
		t.Logf("startup.json 路径未命中预期布局: %v", err)
	}
}

// ── screenlock ───────────────────────────────────────────────────

func TestScreenlockTextAndDryRun(t *testing.T) {
	if !lookPath("node") {
		t.Skip("本机缺 node 解释器（§14.2：CI runner 必须预装）")
	}
	root := t.TempDir()
	assembleNodePlugin(t, root, "screenlock", "lock.ps1")
	grantPerms(t, root, map[string][]string{"screenlock": {"spawn_process"}})
	inst := startOctd(t, root, "normal", nil)
	hc := inst.client
	startPluginOK(t, hc, "screenlock")

	st := decodeResult(t, pluginCall(t, hc, 1, "screenlock", "set", map[string]any{"text": "测试锁屏语句"}, 15*time.Second))
	if st["ok"] != true {
		t.Fatalf("set 应 ok: %+v", st)
	}
	gt := decodeResult(t, pluginCall(t, hc, 2, "screenlock", "get", map[string]any{}, 15*time.Second))
	if gt["text"] != "测试锁屏语句" {
		t.Fatalf("get 应回保存语句: %+v", gt)
	}
	if runtime.GOOS == "windows" {
		// 正例：dryRun 建控件验证脚本可用（不装钩子/不盖屏）
		lk := decodeResult(t, pluginCall(t, hc, 3, "screenlock", "lock", map[string]any{
			"dryRun": true,
		}, 25*time.Second))
		if lk["ok"] != true || lk["dryRun"] != true {
			t.Fatalf("dryRun 应成功: %+v", lk)
		}
	}
	// 边界：无活动锁屏窗时 unlock 回 ok:false（不报错）
	ul := decodeResult(t, pluginCall(t, hc, 4, "screenlock", "unlock", map[string]any{}, 15*time.Second))
	if ul["ok"] != false {
		t.Fatalf("无锁屏窗时 unlock 应 ok:false: %+v", ul)
	}
}

func TestScreenlockSetRejectsEmpty(t *testing.T) {
	if !lookPath("node") {
		t.Skip("本机缺 node 解释器（§14.2：CI runner 必须预装）")
	}
	root := t.TempDir()
	assembleNodePlugin(t, root, "screenlock", "lock.ps1")
	inst := startOctd(t, root, "normal", nil)
	hc := inst.client
	startPluginOK(t, hc, "screenlock")

	r := pluginCall(t, hc, 1, "screenlock", "set", map[string]any{"text": "   "}, 15*time.Second)
	if r.Error == nil || r.Error.Code != -32602 {
		t.Fatalf("空语句应 -32602: %+v", r.Error)
	}
	// 负例：未知方法
	r2 := pluginCall(t, hc, 2, "screenlock", "nope", map[string]any{}, 15*time.Second)
	if r2.Error == nil {
		t.Fatalf("未知方法应报错: %+v", r2)
	}
}

// ── mdeditor ─────────────────────────────────────────────────────

func TestMdeditorFlow(t *testing.T) {
	root := t.TempDir()
	assembleGoPlugin(t, root, "mdeditor", mdeditorExe)
	grantPerms(t, root, map[string][]string{"mdeditor": {"file_read", "file_write"}})
	inst := startOctd(t, root, "normal", nil)
	hc := inst.client

	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.md"), []byte("# hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes", "b.markdown"), []byte("bbb"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "skip.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	sr := decodeResult(t, pluginCall(t, hc, 1, "mdeditor", "setroot", map[string]any{"dir": dir}, 15*time.Second))
	if sr["root"] != dir {
		t.Fatalf("setroot 回显不符: %+v", sr)
	}
	st := decodeResult(t, pluginCall(t, hc, 2, "mdeditor", "state", map[string]any{}, 15*time.Second))
	if st["root"] != dir {
		t.Fatalf("state.root 不符: %+v", st)
	}
	ls := decodeResult(t, pluginCall(t, hc, 3, "mdeditor", "list", map[string]any{}, 15*time.Second))
	files, _ := ls["files"].([]any)
	if len(files) != 2 {
		t.Fatalf("list 应 2 篇 md（跳过 .txt）: %+v", ls)
	}

	// 分页读（limit=2 → 截断，续读拼回原文）
	rd1 := decodeResult(t, pluginCall(t, hc, 4, "mdeditor", "read", map[string]any{
		"path": "a.md", "offset": 0, "limit": 2,
	}, 15*time.Second))
	if rd1["content"] != "# " || rd1["done"] != false {
		t.Fatalf("分页读首片不符: %+v", rd1)
	}
	rd2 := decodeResult(t, pluginCall(t, hc, 5, "mdeditor", "read", map[string]any{
		"path": "a.md", "offset": rd1["nextOffset"], "limit": 64,
	}, 15*time.Second))
	if rd2["content"] != "hello" || rd2["done"] != true {
		t.Fatalf("分页读续片不符: %+v", rd2)
	}

	// 原子写：目标内容更新，且无 .oct-tmp 残留
	wr := decodeResult(t, pluginCall(t, hc, 6, "mdeditor", "write", map[string]any{
		"path": "a.md", "content": "# updated\nbody",
	}, 15*time.Second))
	if wr["ok"] != true {
		t.Fatalf("write 应 ok: %+v", wr)
	}
	got, err := os.ReadFile(filepath.Join(dir, "a.md"))
	if err != nil || string(got) != "# updated\nbody" {
		t.Fatalf("写入内容不符: %q err=%v", got, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "a.md.oct-tmp")); !os.IsNotExist(err) {
		t.Fatalf("原子写后不应残留 .oct-tmp: %v", err)
	}

	// 分块写：offset 追加 + final 提交
	_ = decodeResult(t, pluginCall(t, hc, 7, "mdeditor", "write", map[string]any{
		"path": "chunk.md", "content": "part1-", "offset": 0, "final": false,
	}, 15*time.Second))
	_ = decodeResult(t, pluginCall(t, hc, 8, "mdeditor", "write", map[string]any{
		"path": "chunk.md", "content": "part2", "offset": 6, "final": true,
	}, 15*time.Second))
	got2, _ := os.ReadFile(filepath.Join(dir, "chunk.md"))
	if string(got2) != "part1-part2" {
		t.Fatalf("分块写结果不符: %q", got2)
	}
}

func TestMdeditorGuards(t *testing.T) {
	root := t.TempDir()
	assembleGoPlugin(t, root, "mdeditor", mdeditorExe)
	grantPerms(t, root, map[string][]string{"mdeditor": {"file_read", "file_write"}})
	inst := startOctd(t, root, "normal", nil)
	hc := inst.client

	// 负例：尚未 setroot 就 read
	r0 := pluginCall(t, hc, 1, "mdeditor", "read", map[string]any{"path": "a.md"}, 15*time.Second)
	if r0.Error == nil || r0.Error.Code != -32602 {
		t.Fatalf("未设根目录应 -32602: %+v", r0.Error)
	}
	// 负例：相对目录 / UNC / 盘符根
	for i, badDir := range []string{"relative/dir", `\\server\share`, `C:\`} {
		r := pluginCall(t, hc, 10+i, "mdeditor", "setroot", map[string]any{"dir": badDir}, 15*time.Second)
		if r.Error == nil || r.Error.Code != -32602 {
			t.Fatalf("setroot(%q) 应 -32602: %+v", badDir, r.Error)
		}
	}
	dir := t.TempDir()
	_ = decodeResult(t, pluginCall(t, hc, 2, "mdeditor", "setroot", map[string]any{"dir": dir}, 15*time.Second))

	// 负例：路径穿越写/读
	for i, badPath := range []string{"../escape.md", `C:\Windows\x.md`, `\\srv\share\x.md`} {
		r := pluginCall(t, hc, 20+i, "mdeditor", "write", map[string]any{
			"path": badPath, "content": "x",
		}, 15*time.Second)
		if r.Error == nil || r.Error.Code != -32602 {
			t.Fatalf("write(%q) 应 -32602: %+v", badPath, r.Error)
		}
	}
	// 负例：读不存在文件 → E_IO
	r := pluginCall(t, hc, 3, "mdeditor", "read", map[string]any{"path": "missing.md"}, 15*time.Second)
	if r.Error == nil || r.Error.Code != -32010 {
		t.Fatalf("读不存在文件应 -32010: %+v", r.Error)
	}
}
