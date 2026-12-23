// batch2_cases_test.go：M5 段 E 插件 batch 2（home / colorpicker /
// colorpicker_overlay / translate_overlay / seat-query）契约用例。
// 覆盖：每插件 ≥2 用例（正例 + 负例/边界）、§13.3 密钥库链路正负例、
// overlay 标准桥协议断言（禁止私有通道）、取色历史落 OCT_PLUGIN_DATA。
package harness

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// assembleGoPluginFiles 在 assembleGoPlugin 基础上额外复制插件目录内文件（如脚本/配置模板）。
func assembleGoPluginFiles(t *testing.T, root, id, exe string, extra ...string) {
	t.Helper()
	assembleGoPlugin(t, root, id, exe)
	dst := filepath.Join(root, "plugins", id)
	for _, f := range extra {
		b, err := os.ReadFile(filepath.Join(repoRoot, "plugins", id, f))
		if err != nil {
			t.Fatalf("读插件附加文件 %s: %v", f, err)
		}
		if err := os.WriteFile(filepath.Join(dst, f), b, 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

// writePluginData 在 octd 启动前写插件数据目录文件（OCT_PLUGIN_DATA=<root>/state/plugins/<id>）。
func writePluginData(t *testing.T, root, id, name, content string) {
	t.Helper()
	dir := filepath.Join(root, "state", "plugins", id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// seedSecret 用 octctl secret set 往 <root>/state/secrets.json 写该插件凭据（§13.3）。
func seedSecret(t *testing.T, root, pluginID, key, value string) {
	t.Helper()
	cmd := exec.Command(octctlExe, "secret", "set", pluginID, key, "--value", value, "--root", root)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("octctl secret set 失败: %v\n%s", err, out)
	}
}

// ── home ─────────────────────────────────────────────────────────

func TestHomeTasksAndState(t *testing.T) {
	root := t.TempDir()
	assembleGoPluginFiles(t, root, "home", homeExe, "blackout.ps1")
	grantPerms(t, root, map[string][]string{"home": {"network", "execute_command", "spawn_process"}})
	inst := startOctd(t, root, "normal", nil)
	hc := inst.client
	startPluginOK(t, hc, "home")

	st := decodeResult(t, pluginCall(t, hc, 1, "home", "state", map[string]any{}, 15*time.Second))
	if st["today"] == "" {
		t.Fatalf("state 缺 today: %+v", st)
	}
	if tasks, ok := st["tasks"].([]any); !ok || len(tasks) != 0 {
		t.Fatalf("初始 tasks 应为空数组: %+v", st["tasks"])
	}

	add := decodeResult(t, pluginCall(t, hc, 2, "home", "task.add", map[string]any{"text": "写周报"}, 15*time.Second))
	task, _ := add["task"].(map[string]any)
	id := task["id"]
	if id == nil {
		t.Fatalf("task.add 未返回 id: %+v", add)
	}
	decodeResult(t, pluginCall(t, hc, 3, "home", "task.toggle", map[string]any{"id": id, "done": true}, 15*time.Second))

	st2 := decodeResult(t, pluginCall(t, hc, 4, "home", "state", map[string]any{}, 15*time.Second))
	tasks, _ := st2["tasks"].([]any)
	if len(tasks) != 1 {
		t.Fatalf("state.tasks 应 1 条: %+v", st2["tasks"])
	}
	first, _ := tasks[0].(map[string]any)
	if first["done"] != true || first["text"] != "写周报" {
		t.Fatalf("任务勾选状态不符: %+v", first)
	}

	decodeResult(t, pluginCall(t, hc, 5, "home", "task.remove", map[string]any{"id": id}, 15*time.Second))
	st3 := decodeResult(t, pluginCall(t, hc, 6, "home", "state", map[string]any{}, 15*time.Second))
	if tl, _ := st3["tasks"].([]any); len(tl) != 0 {
		t.Fatalf("删除后 tasks 应为空: %+v", st3["tasks"])
	}

	// 负例：空文本 / 不存在的任务 id
	bad := pluginCall(t, hc, 7, "home", "task.add", map[string]any{"text": "   "}, 15*time.Second)
	if bad.Error == nil || bad.Error.Code != -32602 {
		t.Fatalf("空 text 应 -32602: %+v", bad.Error)
	}
	bad2 := pluginCall(t, hc, 8, "home", "task.toggle", map[string]any{"id": 9999, "done": true}, 15*time.Second)
	if bad2.Error == nil || bad2.Error.Code != -32602 {
		t.Fatalf("不存在任务应 -32602: %+v", bad2.Error)
	}

	// 边界：未配置工作模式脚本 → ok:false + 明确提示（不 exec、不报错）
	wm := decodeResult(t, pluginCall(t, hc, 9, "home", "workmode", map[string]any{}, 15*time.Second))
	if wm["ok"] != false || !strings.Contains(wm["error"].(string), "工作模式脚本未配置") {
		t.Fatalf("workmode 未配置边界不符: %+v", wm)
	}
}

// TestHomeClockinSecretChain §13.3 密钥库链路正负例（gate.net_request useSecret）：
// 凭据缺失 → -32004 明确错误；octctl secret set 后内核代签 Authorization: Bearer。
func TestHomeClockinSecretChain(t *testing.T) {
	var mu sync.Mutex
	var lastAuth string
	today := time.Now().Format("2006-01-02")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		lastAuth = r.Header.Get("Authorization")
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":         true,
			"date":       today,
			"need_clock": false,
			"morning":    map[string]any{"done": true, "time": "08:55:00"},
			"evening":    map[string]any{"done": false, "time": ""},
		})
	}))
	defer srv.Close()

	root := t.TempDir()
	assembleGoPluginFiles(t, root, "home", homeExe, "blackout.ps1")
	grantPerms(t, root, map[string][]string{"home": {"network", "execute_command", "spawn_process"}})
	writePluginData(t, root, "home", "home.json",
		`{"checkin":{"enabled":true,"base":"`+srv.URL+`","timeout":3}}`)
	inst := startOctd(t, root, "normal", nil)
	hc := inst.client
	startPluginOK(t, hc, "home")

	// 负例：密钥库无 CHECKIN_TOKEN → 明确错误码（-32004），消息含密钥库提示
	bad := pluginCall(t, hc, 1, "home", "clockin.refresh", map[string]any{}, 15*time.Second)
	if bad.Error == nil {
		t.Fatalf("缺凭据应报错: %+v", bad)
	}
	if bad.Error.Code != -32004 || !strings.Contains(bad.Error.Msg, "密钥库缺少凭据") ||
		!strings.Contains(bad.Error.Msg, "CHECKIN_TOKEN") {
		t.Fatalf("缺凭据错误不符（期望 -32004 + 密钥库缺少凭据/CHECKIN_TOKEN）: code=%d msg=%s",
			bad.Error.Code, bad.Error.Msg)
	}

	// 正例：写入密钥库 → 内核代签 Authorization: Bearer，快照落库
	seedSecret(t, root, "home", "CHECKIN_TOKEN", "tok-home-9")
	ok := decodeResult(t, pluginCall(t, hc, 2, "home", "clockin.refresh", map[string]any{}, 15*time.Second))
	if ok["am_done"] != true {
		t.Fatalf("clockin.refresh 应落库上午打卡: %+v", ok)
	}
	mu.Lock()
	got := lastAuth
	mu.Unlock()
	if got != "Bearer tok-home-9" {
		t.Fatalf("内核未代签 Authorization: got %q", got)
	}
}

// ── colorpicker ──────────────────────────────────────────────────

func TestColorpickerHistoryPersist(t *testing.T) {
	root := t.TempDir()
	assembleGoPluginFiles(t, root, "colorpicker", colorpickerExe)
	grantPerms(t, root, map[string][]string{})
	inst := startOctd(t, root, "normal", nil)
	hc := inst.client
	startPluginOK(t, hc, "colorpicker")

	st := decodeResult(t, pluginCall(t, hc, 1, "colorpicker", "state", map[string]any{}, 15*time.Second))
	if st["supported"] != (runtime.GOOS == "windows") {
		t.Fatalf("supported 应与平台一致: %+v", st)
	}
	if cols, ok := st["colors"].([]any); !ok || len(cols) != 0 {
		t.Fatalf("初始历史应为空: %+v", st["colors"])
	}

	a1 := decodeResult(t, pluginCall(t, hc, 2, "colorpicker", "history.add", map[string]any{"hex": "#FF0000"}, 15*time.Second))
	if a1["hex"] != "#ff0000" {
		t.Fatalf("hex 应规范化为小写: %+v", a1)
	}
	decodeResult(t, pluginCall(t, hc, 3, "colorpicker", "history.add", map[string]any{"hex": "#00ff00"}, 15*time.Second))
	// 去重前置：重复 #ff0000 应移到最前且不增加条数
	a3 := decodeResult(t, pluginCall(t, hc, 4, "colorpicker", "history.add", map[string]any{"hex": "#ff0000"}, 15*time.Second))
	cols, _ := a3["colors"].([]any)
	if len(cols) != 2 {
		t.Fatalf("去重后应 2 条: %+v", cols)
	}
	first, _ := cols[0].(map[string]any)
	if first["hex"] != "#ff0000" {
		t.Fatalf("最近取色应排最前: %+v", cols)
	}

	// 历史落 OCT_PLUGIN_DATA/color_state.json
	p := filepath.Join(root, "state", "plugins", "colorpicker", "color_state.json")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("历史未落 OCT_PLUGIN_DATA: %v", err)
	}
	if !strings.Contains(string(b), "#ff0000") {
		t.Fatalf("color_state.json 缺记录: %s", b)
	}

	ls := decodeResult(t, pluginCall(t, hc, 5, "colorpicker", "history.list", map[string]any{}, 15*time.Second))
	if l, _ := ls["colors"].([]any); len(l) != 2 {
		t.Fatalf("history.list 应 2 条: %+v", ls)
	}
	decodeResult(t, pluginCall(t, hc, 6, "colorpicker", "history.clear", map[string]any{}, 15*time.Second))
	ls2 := decodeResult(t, pluginCall(t, hc, 7, "colorpicker", "history.list", map[string]any{}, 15*time.Second))
	if l, _ := ls2["colors"].([]any); len(l) != 0 {
		t.Fatalf("clear 后应空: %+v", ls2)
	}
}

func TestColorpickerGuards(t *testing.T) {
	root := t.TempDir()
	assembleGoPluginFiles(t, root, "colorpicker", colorpickerExe)
	grantPerms(t, root, map[string][]string{})
	inst := startOctd(t, root, "normal", nil)
	hc := inst.client
	startPluginOK(t, hc, "colorpicker")

	// 负例：非法 hex
	for i, bad := range []string{"red", "#fff", "#12345g", ""} {
		r := pluginCall(t, hc, 10+i, "colorpicker", "history.add", map[string]any{"hex": bad}, 15*time.Second)
		if r.Error == nil || r.Error.Code != -32602 {
			t.Fatalf("hex %q 应 -32602: %+v", bad, r.Error)
		}
	}
	// 边界：未取色时 pick.stop 回 ok:true / wasPicking:false（不报错）
	sp := decodeResult(t, pluginCall(t, hc, 2, "colorpicker", "pick.stop", map[string]any{}, 15*time.Second))
	if sp["ok"] != true || sp["wasPicking"] != false {
		t.Fatalf("pick.stop 边界不符: %+v", sp)
	}
	// 负例：未知方法
	r := pluginCall(t, hc, 3, "colorpicker", "nope", map[string]any{}, 15*time.Second)
	if r.Error == nil {
		t.Fatalf("未知方法应报错: %+v", r)
	}
}

// ── overlay 两件 ─────────────────────────────────────────────────

func TestColorpickerOverlayBridge(t *testing.T) {
	if !lookPath("node") {
		t.Skip("本机缺 node 解释器（§14.2：CI runner 必须预装）")
	}
	root := t.TempDir()
	assembleNodePlugin(t, root, "colorpicker_overlay")
	inst := startOctd(t, root, "normal", nil)
	hc := inst.client
	startPluginOK(t, hc, "colorpicker_overlay")

	st := decodeResult(t, pluginCall(t, hc, 1, "colorpicker_overlay", "state", map[string]any{}, 15*time.Second))
	if st["hex"] != "#000000" || st["zoom"].(float64) != 8 {
		t.Fatalf("默认状态不符: %+v", st)
	}
	set := decodeResult(t, pluginCall(t, hc, 2, "colorpicker_overlay", "set", map[string]any{
		"hex": "#12AB34", "x": 100, "y": 50, "zoom": 16,
	}, 15*time.Second))
	if set["hex"] != "#12ab34" || set["zoom"].(float64) != 16 {
		t.Fatalf("set 结果不符: %+v", set)
	}
	rgb, _ := set["rgb"].([]any)
	if len(rgb) != 3 || rgb[0].(float64) != 18 || rgb[1].(float64) != 171 || rgb[2].(float64) != 52 {
		t.Fatalf("rgb 换算不符: %+v", set["rgb"])
	}

	// 负例：非法 hex
	bad := pluginCall(t, hc, 3, "colorpicker_overlay", "set", map[string]any{"hex": "blue"}, 15*time.Second)
	if bad.Error == nil || bad.Error.Code != -32602 {
		t.Fatalf("非法 hex 应 -32602: %+v", bad.Error)
	}

	// show：标准桥语义（事件 overlay.request，经内核事件总线，非私有 IPC）
	sh := decodeResult(t, pluginCall(t, hc, 4, "colorpicker_overlay", "show", map[string]any{}, 15*time.Second))
	if sh["ok"] != true || sh["protocol"] != "oct-frame" {
		t.Fatalf("show 结果不符: %+v", sh)
	}
	if _, ok := waitEventData(t, hc, "overlay.request", 5*time.Second); !ok {
		t.Fatal("未收到 overlay.request 事件")
	}

	rs := decodeResult(t, pluginCall(t, hc, 5, "colorpicker_overlay", "reset", map[string]any{}, 15*time.Second))
	if rs["hex"] != "#000000" {
		t.Fatalf("reset 未回默认: %+v", rs)
	}
}

func TestTranslateOverlayStateMachine(t *testing.T) {
	if !lookPath("node") {
		t.Skip("本机缺 node 解释器（§14.2：CI runner 必须预装）")
	}
	root := t.TempDir()
	assembleNodePlugin(t, root, "translate_overlay")
	inst := startOctd(t, root, "normal", nil)
	hc := inst.client
	startPluginOK(t, hc, "translate_overlay")

	// 负例：未 begin 直接 select → -32602
	early := pluginCall(t, hc, 1, "translate_overlay", "select", map[string]any{
		"x": 1, "y": 2, "w": 10, "h": 10,
	}, 15*time.Second)
	if early.Error == nil || early.Error.Code != -32602 {
		t.Fatalf("未 begin 就 select 应 -32602: %+v", early.Error)
	}

	// begin → selecting + 事件
	bg := decodeResult(t, pluginCall(t, hc, 2, "translate_overlay", "begin", map[string]any{}, 15*time.Second))
	if bg["phase"] != "selecting" {
		t.Fatalf("begin 后 phase 应 selecting: %+v", bg)
	}
	if _, ok := waitEventData(t, hc, "translate.select.begin", 5*time.Second); !ok {
		t.Fatal("未收到 translate.select.begin 事件")
	}

	// 负例：非法矩形（宽 0 / 负坐标 / 过大）
	for i, rect := range []map[string]any{
		{"x": 0, "y": 0, "w": 0, "h": 10},
		{"x": -1, "y": 0, "w": 10, "h": 10},
		{"x": 0, "y": 0, "w": 20000, "h": 10},
	} {
		r := pluginCall(t, hc, 10+i, "translate_overlay", "select", map[string]any{"rect": rect}, 15*time.Second)
		if r.Error == nil || r.Error.Code != -32602 {
			t.Fatalf("非法矩形 %+v 应 -32602: %+v", rect, r.Error)
		}
	}

	// 正例：select → result + 事件 translate.select
	sl := decodeResult(t, pluginCall(t, hc, 3, "translate_overlay", "select", map[string]any{
		"x": 10, "y": 20, "w": 100, "h": 50,
	}, 15*time.Second))
	if sl["phase"] != "result" {
		t.Fatalf("select 后 phase 应 result: %+v", sl)
	}
	rect, _ := sl["rect"].(map[string]any)
	if rect["w"].(float64) != 100 || rect["h"].(float64) != 50 {
		t.Fatalf("rect 不符: %+v", sl["rect"])
	}
	if _, ok := waitEventData(t, hc, "translate.select", 5*time.Second); !ok {
		t.Fatal("未收到 translate.select 事件")
	}

	rs := decodeResult(t, pluginCall(t, hc, 4, "translate_overlay", "result", map[string]any{
		"text": "hello", "translation": "你好",
	}, 15*time.Second))
	if rs["translation"] != "你好" {
		t.Fatalf("result 回填不符: %+v", rs)
	}

	decodeResult(t, pluginCall(t, hc, 5, "translate_overlay", "reset", map[string]any{}, 15*time.Second))
	after := decodeResult(t, pluginCall(t, hc, 6, "translate_overlay", "state", map[string]any{}, 15*time.Second))
	if after["phase"] != "idle" || after["rect"] != nil {
		t.Fatalf("reset 后应 idle/rect=null: %+v", after)
	}
	// 负例：idle 阶段 result → -32602
	badRes := pluginCall(t, hc, 7, "translate_overlay", "result", map[string]any{"text": "x"}, 15*time.Second)
	if badRes.Error == nil || badRes.Error.Code != -32602 {
		t.Fatalf("idle 阶段 result 应 -32602: %+v", badRes.Error)
	}
}

// TestOverlayStandardBridgeStatic 标准桥协议断言（§12.3 方式 3，禁止私有通道）：
// 两件 overlay 必须有 commands/functions 自描述；页面经 window.octOverlay.bridge +
// oct-frame connect({injected}) 走 plugin.call 白名单；插件源码不得 require electron /
// 碰 ipcRenderer / 直连宿主私有 IPC。
func TestOverlayStandardBridgeStatic(t *testing.T) {
	cases := []struct {
		id      string
		uiJS    string
		uiHTML  string
		uiEntry string
	}{
		{"colorpicker_overlay", "ui/overlay.js", "ui/overlay.html", "ui/overlay.html"},
		{"translate_overlay", "ui/sel.js", "ui/sel.html", "ui/sel.html"},
	}
	for _, c := range cases {
		dir := filepath.Join(repoRoot, "plugins", c.id)
		raw, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
		if err != nil {
			t.Fatalf("%s manifest: %v", c.id, err)
		}
		var mf struct {
			Kind      string `json:"kind"`
			Functions []any  `json:"functions"`
			Commands  []any  `json:"commands"`
			UI        struct {
				Entry         string   `json:"entry"`
				BridgeMethods []string `json:"bridgeMethods"`
			} `json:"ui"`
		}
		if err := json.Unmarshal(raw, &mf); err != nil {
			t.Fatalf("%s manifest 解析: %v", c.id, err)
		}
		if mf.Kind != "overlay" {
			t.Errorf("%s kind 应 overlay: %q", c.id, mf.Kind)
		}
		if len(mf.Functions) == 0 || len(mf.Commands) == 0 {
			t.Errorf("%s overlay 必须有 commands/functions 自描述（不许零声明壳）", c.id)
		}
		if mf.UI.Entry != c.uiEntry {
			t.Errorf("%s ui.entry=%q 期望 %q", c.id, mf.UI.Entry, c.uiEntry)
		}
		if len(mf.UI.BridgeMethods) != 1 || mf.UI.BridgeMethods[0] != "plugin.call" {
			t.Errorf("%s bridgeMethods 应仅 [plugin.call]: %v", c.id, mf.UI.BridgeMethods)
		}
		jsB, err := os.ReadFile(filepath.Join(dir, c.uiJS))
		if err != nil {
			t.Fatalf("%s 读 %s: %v", c.id, c.uiJS, err)
		}
		js := string(jsB)
		if !strings.Contains(js, "window.octOverlay.bridge") ||
			!strings.Contains(js, "octFrame.connect({ injected: window.octOverlay.bridge })") {
			t.Errorf("%s 页面未走标准桥（octOverlay.bridge + octFrame.connect({injected}))", c.id)
		}
		if !strings.Contains(js, "oct.rpc('plugin.call'") {
			t.Errorf("%s 页面未经 plugin.call 白名单调用", c.id)
		}
		// 禁私有通道：源码/页面不得触碰 electron / ipcRenderer / nodeIntegration 私有桥
		for _, f := range []string{"main.js", c.uiJS, c.uiHTML} {
			b, err := os.ReadFile(filepath.Join(dir, f))
			if err != nil {
				t.Fatalf("%s 读 %s: %v", c.id, f, err)
			}
			s := string(b)
			for _, forbidden := range []string{"require('electron')", `require("electron")`, "ipcRenderer", "contextBridge.exposeInMainWorld('octPrivate"} {
				if strings.Contains(s, forbidden) {
					t.Errorf("%s/%s 出现私有通道痕迹 %q（§12.3 禁止）", c.id, f, forbidden)
				}
			}
		}
	}
}

// ── seat-query ───────────────────────────────────────────────────

const seatPayloadFixture = `{
  "2楼": {
    "rowCount": 3, "colCount": 3,
    "cells": [
      {"row":1,"col":0,"a1":"A1","value":"张三","fill":"#ff0000","fontColor":"#ffffff","fontBold":true},
      {"row":2,"col":0,"a1":"A2","value":"A-01"}
    ],
    "merges": [{"range":"B1:C1","rowMin":1,"rowMax":1,"colMin":1,"colMax":2}]
  },
  "6楼": {
    "rowCount": 2, "colCount": 2,
    "cells": [
      {"row":1,"col":0,"a1":"A1","value":"李四"}
    ],
    "merges": []
  }
}`

func TestSeatQueryStateAndQuery(t *testing.T) {
	root := t.TempDir()
	assembleGoPluginFiles(t, root, "seat-query", seatQueryExe, "_xlsx_to_json.py")
	grantPerms(t, root, map[string][]string{"seat-query": {"execute_command"}})
	// 预置 payload + 未到期元数据（避免 load_mode=always 首次立即刷新）
	writePluginData(t, root, "seat-query", "floor-data.json", seatPayloadFixture)
	now := time.Now().Unix()
	writePluginData(t, root, "seat-query", "cache.json",
		`{"updatedAt":`+itoa64(now-60)+`,"nextRefresh":`+itoa64(now+3600)+`,"revision":3}`)
	inst := startOctd(t, root, "normal", nil)
	hc := inst.client
	startPluginOK(t, hc, "seat-query")

	st := decodeResult(t, pluginCall(t, hc, 1, "seat-query", "state", map[string]any{}, 15*time.Second))
	info, _ := st["info"].(map[string]any)
	if info == nil || info["cache"] != true || info["secretKey"] != "SPREADSHEET_TOKEN" {
		t.Fatalf("state.info 不符: %+v", st)
	}
	if info["lastError"] != nil && info["lastError"] != "" {
		t.Fatalf("未到期不应有 lastError: %+v", info)
	}
	floors, _ := info["floors"].(map[string]any)
	f2, _ := floors["2楼"].(map[string]any)
	if f2 == nil || f2["cells"].(float64) != 2 || f2["merges"].(float64) != 1 {
		t.Fatalf("2楼统计不符: %+v", floors)
	}
	if st["revision"].(float64) != 3 {
		t.Fatalf("revision 应来自 cache.json: %+v", st)
	}

	// 正例：按姓名查询，保留样式字段与楼层
	q := decodeResult(t, pluginCall(t, hc, 2, "seat-query", "query", map[string]any{"keyword": "张"}, 15*time.Second))
	matches, _ := q["matches"].([]any)
	if len(matches) != 1 {
		t.Fatalf("query 张 应 1 条: %+v", q)
	}
	m0, _ := matches[0].(map[string]any)
	if m0["floor"] != "2楼" || m0["fill"] != "#ff0000" || m0["fontBold"] != true {
		t.Fatalf("匹配项样式/楼层不符: %+v", m0)
	}

	// 边界：空关键字 → 空列表不报错
	qe := decodeResult(t, pluginCall(t, hc, 3, "seat-query", "query", map[string]any{"keyword": "  "}, 15*time.Second))
	if tl, _ := qe["matches"].([]any); len(tl) != 0 {
		t.Fatalf("空关键字应空结果: %+v", qe)
	}

	// data：完整 payload（两楼层）
	d := decodeResult(t, pluginCall(t, hc, 4, "seat-query", "data", map[string]any{}, 15*time.Second))
	if d["2楼"] == nil || d["6楼"] == nil {
		t.Fatalf("data 应含两楼层: %+v", d)
	}
}

// TestSeatQueryRefreshSecretChain §13.3 密钥库链路：refresh 的表格令牌经
// gate.execute_command 的 {{secret:SPREADSHEET_TOKEN}} 占位符由内核代填。
// 负例：无凭据 → -32004 且消息含「密钥库缺少凭据」；
// 正例：写入凭据后不再因缺凭据失败（推进到 lark-cli 导出阶段），明文不回显。
func TestSeatQueryRefreshSecretChain(t *testing.T) {
	root := t.TempDir()
	assembleGoPluginFiles(t, root, "seat-query", seatQueryExe, "_xlsx_to_json.py")
	grantPerms(t, root, map[string][]string{"seat-query": {"execute_command"}})
	writePluginData(t, root, "seat-query", "floor-data.json", seatPayloadFixture)
	now := time.Now().Unix()
	writePluginData(t, root, "seat-query", "cache.json",
		`{"updatedAt":`+itoa64(now-60)+`,"nextRefresh":`+itoa64(now+3600)+`,"revision":1}`)
	missingCLI := filepath.Join(t.TempDir(), "no-such-lark-cli.exe")
	writePluginData(t, root, "seat-query", "seat-query.json",
		`{"lark_cli":`+jsonString(missingCLI)+`,"refresh_interval_minutes":60}`)
	inst := startOctd(t, root, "normal", nil)
	hc := inst.client
	startPluginOK(t, hc, "seat-query")

	bad := pluginCall(t, hc, 1, "seat-query", "refresh", map[string]any{}, 30*time.Second)
	if bad.Error == nil {
		t.Fatalf("缺凭据应报错: %+v", bad)
	}
	if bad.Error.Code != -32004 || !strings.Contains(bad.Error.Msg, "密钥库缺少凭据") ||
		!strings.Contains(bad.Error.Msg, "SPREADSHEET_TOKEN") {
		t.Fatalf("缺凭据错误不符: code=%d msg=%s", bad.Error.Code, bad.Error.Msg)
	}

	seedSecret(t, root, "seat-query", "SPREADSHEET_TOKEN", "shtcn-test-token-xyz")
	after := pluginCall(t, hc, 2, "seat-query", "refresh", map[string]any{}, 30*time.Second)
	if after.Error == nil {
		t.Fatalf("lark-cli 不存在应仍报错（不是成功）: %+v", after)
	}
	if strings.Contains(after.Error.Msg, "密钥库缺少凭据") {
		t.Fatalf("写入凭据后不应再报缺凭据: %s", after.Error.Msg)
	}
	if !strings.Contains(after.Error.Msg, "lark-cli 导出失败") || !strings.Contains(after.Error.Msg, missingCLI) {
		t.Fatalf("应推进到 lark-cli 导出阶段并带实际路径: %s", after.Error.Msg)
	}
	if strings.Contains(after.Error.Msg, "shtcn-test-token-xyz") {
		t.Fatalf("错误信息不得回显明文凭据: %s", after.Error.Msg)
	}
}

func TestSeatQueryNoPayload(t *testing.T) {
	root := t.TempDir()
	assembleGoPluginFiles(t, root, "seat-query", seatQueryExe, "_xlsx_to_json.py")
	grantPerms(t, root, map[string][]string{"seat-query": {"execute_command"}})
	inst := startOctd(t, root, "normal", nil)
	hc := inst.client
	startPluginOK(t, hc, "seat-query")

	// 负例：无 payload 时 data / 非空 query 回明确错误（-32004），不伪造空数据
	d := pluginCall(t, hc, 1, "seat-query", "data", map[string]any{}, 15*time.Second)
	if d.Error == nil || d.Error.Code != -32004 || !strings.Contains(d.Error.Msg, "payload 尚未生成") {
		t.Fatalf("无 payload data 应 -32004: %+v", d.Error)
	}
	q := pluginCall(t, hc, 2, "seat-query", "query", map[string]any{"keyword": "张三"}, 15*time.Second)
	if q.Error == nil || q.Error.Code != -32004 {
		t.Fatalf("无 payload query 应 -32004: %+v", q.Error)
	}
	// 边界：空关键字不依赖 payload
	qe := decodeResult(t, pluginCall(t, hc, 3, "seat-query", "query", map[string]any{"keyword": ""}, 15*time.Second))
	if tl, _ := qe["matches"].([]any); len(tl) != 0 {
		t.Fatalf("空关键字应空结果: %+v", qe)
	}
}

// ── 小工具 ───────────────────────────────────────────────────────

func itoa64(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
