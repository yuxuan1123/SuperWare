// translate_cases_test.go：M4 F 段 translate 插件用例（§16.1；
// PLAN-M4 §6 判据）——
//   - TestTranslateText：文本翻译端到端（translate.translate → 网关
//     invoke translate → gw-trans-provider 全链路语义断言；真实译文不在
//     本机判据内——CPU 指令缺失，挂 CPU 指令全机器复验）
//   - TestTranslateScreenChain：屏幕翻译链（stub 截图 → 网关 ocr →
//     网关 translate → 子窗数据帧 translate.result 事件 + last_result）
//   - TestTranslateModelsStatus：无 provider 装配下缺失预警（warnings）
//   - TestTranslateEnginePersist：engine.get/set 持久化（translate-settings.json）
//   - TestTranslateSttNotReady：realtime 工作台 STT 未就绪提示（不崩溃）
package harness

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// assembleTranslatePlugin 把 translate 插件装配进临时 root。
func assembleTranslatePlugin(t *testing.T, root string) {
	t.Helper()
	dst := filepath.Join(root, "plugins", "translate")
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	cp := func(src, name string, mode os.FileMode) {
		b, err := os.ReadFile(src)
		if err != nil {
			t.Fatalf("读 %s: %v", src, err)
		}
		if err := os.WriteFile(filepath.Join(dst, name), b, mode); err != nil {
			t.Fatal(err)
		}
	}
	cp(filepath.Join(repoRoot, "plugins", "translate", "manifest.json"), "manifest.json", 0o644)
	cp(translateExe, "translate.exe", 0o755)
}

// translateCall 调 translate 插件方法并返回响应信封。
func translateCall(t *testing.T, hc *hostClient, id any, method string, params any, timeout time.Duration) envelope {
	t.Helper()
	resp, err := hc.call(id, "plugin.call", map[string]any{
		"pluginId": "translate", "method": method, "params": params,
	}, timeout)
	if err != nil {
		t.Fatalf("plugin.call translate.%s: %v", method, err)
	}
	return resp
}

// startTranslateOctd 起带 translate + gateway + gwplug 三能力的 octd
//（screen 授权给 translate——屏幕翻译链用例）。
func startTranslateOctd(t *testing.T, withProviders bool) (*octdInstance, string) {
	root := t.TempDir()
	assembleTranslatePlugin(t, root)
	if withProviders {
		assembleGatewayPlugins(t, root, false)
	}
	grantPerms(t, root, map[string][]string{"translate": {"screen", "local_model"}})
	inst := startOctd(t, root, "normal", nil)
	return inst, root
}

// TestTranslateText 文本翻译端到端：translate.translate → capability-gateway
// invoke translate → gw-trans-provider.convert（全链路语义断言）。
func TestTranslateText(t *testing.T) {
	inst, _ := startTranslateOctd(t, true)
	hc := inst.client

	resp := translateCall(t, hc, 1, "translate.translate", map[string]any{
		"text": "hello world", "from": "en", "to": "zh",
	}, 30*time.Second)
	if resp.Error != nil {
		t.Fatalf("translate.translate 返回错误: %+v", resp.Error)
	}
	var out map[string]any
	if err := json.Unmarshal(resp.Result, &out); err != nil {
		t.Fatalf("结果解析: %v（%s）", err, resp.Result)
	}
	// 全链路语义：ok、provider=gw-trans-provider、result 来自 provider
	//（gwplug trans 角色回 TR:<text>）。
	if out["ok"] != true {
		t.Fatalf("translate 应 ok: %+v", out)
	}
	if out["provider"] != "gw-trans-provider" {
		t.Fatalf("provider 应 gw-trans-provider: %+v", out)
	}
	if out["from"] != "en" || out["to"] != "zh" {
		t.Fatalf("from/to 回显失败: %+v", out)
	}
	result := out["result"]
	rm, _ := result.(map[string]any)
	if rm == nil || !containsStr(rm["text"], "TR:hello world") {
		t.Fatalf("译文链路形态断言失败: %+v", out)
	}
	// 参数补全：from 缺省取 auto（设置默认）。
	resp2 := translateCall(t, hc, 2, "translate.translate", map[string]any{
		"text": "こんにちは", "to": "en",
	}, 30*time.Second)
	if resp2.Error != nil {
		t.Fatalf("from 缺省补全调用失败: %+v", resp2.Error)
	}
	var out2 map[string]any
	_ = json.Unmarshal(resp2.Result, &out2)
	if out2["from"] != "auto" {
		t.Fatalf("from 缺省应补 auto: %+v", out2)
	}
}

// TestTranslateScreenChain 屏幕翻译链（§16.1 Alt+X）：宿主 stub 截图 →
// 网关 invoke ocr（gw-ocr-primary）→ 网关 invoke translate →
// event.emit translate.result 子窗数据帧 + app.last_result 回读。
func TestTranslateScreenChain(t *testing.T) {
	inst, _ := startTranslateOctd(t, true)
	hc := inst.client
	png := fakePNG(800, 600, 8*1024) // 小帧（8KB 走控制面）
	stubCapture(t, hc, png)

	// 屏幕翻译触发：app.start one_shot。事件与响应双路监听。
	// 超时口径：网关 invoke 最坏 30s 降级 + 链各环节耗时 → app.start 60s、
	// 事件窗口 45s（全量负载下 lazy 拉起链偶发 >30s，flaky 加固 2026-12-02）。
	done := make(chan envelope, 1)
	go func() {
		resp, err := hc.call(7, "plugin.call", map[string]any{
			"pluginId": "translate", "method": "translate.app.start",
			"params": map[string]any{"mode": "one_shot"},
		}, 60*time.Second)
		if err != nil {
			t.Errorf("app.start: %v", err)
		}
		done <- resp
	}()
	evCh := waitCustomEventCh(hc, "translate.result", 45*time.Second)
	select {
	case data := <-evCh:
		if data == nil {
			t.Fatal("未收到 translate.result 事件（子窗数据帧）")
		}
		if data["ok"] != true {
			t.Fatalf("子窗数据帧应 ok: %+v", data)
		}
		// 链路语义：ocr provider=gw-ocr-primary（OCR: 前缀）、翻译
		// provider=gw-trans-provider（TR: 前缀）。
		if !containsStr(data["text"], "OCR:") {
			t.Fatalf("OCR 链路形态失败: %+v", data)
		}
		if !containsStr(data["translated"], "TR:") {
			t.Fatalf("翻译链路形态失败: %+v", data)
		}
	case <-time.After(45 * time.Second):
		t.Fatal("事件等待超时")
	}
	resp := <-done
	if resp.Error != nil {
		t.Fatalf("app.start one_shot 返回错误: %+v", resp.Error)
	}
	// last_result 回读（子窗回读面）。
	resp2 := translateCall(t, hc, 8, "translate.app.last_result", map[string]any{}, 10*time.Second)
	if resp2.Error != nil {
		t.Fatalf("last_result 返回错误: %+v", resp2.Error)
	}
	var last map[string]any
	if err := json.Unmarshal(resp2.Result, &last); err != nil {
		t.Fatalf("last_result 解析: %v", err)
	}
	if last["ok"] != true || !containsStr(last["translated"], "TR:") {
		t.Fatalf("last_result 形态失败: %+v", last)
	}
}

// TestTranslateModelsStatus 无 provider 装配：requiresCapabilities
// [translate,ocr,stt] 三项缺失预警（warnings），ready=false（不崩溃）。
func TestTranslateModelsStatus(t *testing.T) {
	inst, _ := startTranslateOctd(t, false)
	hc := inst.client

	resp := translateCall(t, hc, 1, "translate.models.status", map[string]any{}, 15*time.Second)
	if resp.Error != nil {
		t.Fatalf("models.status 返回错误: %+v", resp.Error)
	}
	var out struct {
		Warnings []string `json:"warnings"`
		Ready    bool     `json:"ready"`
	}
	if err := json.Unmarshal(resp.Result, &out); err != nil {
		t.Fatalf("解析: %v", err)
	}
	if out.Ready {
		t.Fatal("无 provider 装配下 ready 应为 false")
	}
	if len(out.Warnings) != 3 {
		t.Fatalf("应预警 translate/ocr/stt 三项缺失: %+v", out.Warnings)
	}
	for _, cap := range []string{"translate", "ocr", "stt"} {
		found := false
		for _, w := range out.Warnings {
			if containsStr(w, cap) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("缺 %s 缺失预警: %+v", cap, out.Warnings)
		}
	}
}

// TestTranslateEnginePersist engine.get/set + config.get/set 持久化：
// translate-settings.json 落盘（OCT_PLUGIN_DATA）。
func TestTranslateEnginePersist(t *testing.T) {
	inst, root := startTranslateOctd(t, false)
	hc := inst.client

	// engine.set → engine.get 回读。
	if resp := translateCall(t, hc, 1, "translate.engine.set", map[string]any{
		"engine": "hy-mt",
	}, 10*time.Second); resp.Error != nil {
		t.Fatalf("engine.set 错误: %+v", resp.Error)
	}
	resp := translateCall(t, hc, 2, "translate.engine.get", map[string]any{}, 10*time.Second)
	if resp.Error != nil {
		t.Fatalf("engine.get 错误: %+v", resp.Error)
	}
	var eg struct {
		Engine string `json:"engine"`
	}
	if err := json.Unmarshal(resp.Result, &eg); err != nil || eg.Engine != "hy-mt" {
		t.Fatalf("engine.get 应回 hy-mt: %s（%v）", resp.Result, err)
	}
	// config.set（vadRms/voiceIntervalMs，settingsSchema 键）→ config.get。
	if resp := translateCall(t, hc, 3, "translate.config.set", map[string]any{
		"vadRms": 0.02, "voiceIntervalMs": 6000, "targetLang": "en",
	}, 10*time.Second); resp.Error != nil {
		t.Fatalf("config.set 错误: %+v", resp.Error)
	}
	resp = translateCall(t, hc, 4, "translate.config.get", map[string]any{}, 10*time.Second)
	var cg struct {
		Engine          string  `json:"engine"`
		TargetLang      string  `json:"targetLang"`
		VadRms          float64 `json:"vadRms"`
		VoiceIntervalMs int64   `json:"voiceIntervalMs"`
	}
	if err := json.Unmarshal(resp.Result, &cg); err != nil {
		t.Fatalf("config.get 解析: %v", err)
	}
	if cg.Engine != "hy-mt" || cg.TargetLang != "en" || cg.VadRms != 0.02 || cg.VoiceIntervalMs != 6000 {
		t.Fatalf("config.get 回读失败: %+v", cg)
	}
	// 持久化文件落盘（OCT_PLUGIN_DATA/translate-settings.json）。
	path := filepath.Join(root, "state", "plugins", "translate", "translate-settings.json")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("translate-settings.json 未落盘: %v", err)
	}
}

// TestTranslateSttNotReady realtime 工作台：STT 链挂 M5 → sttNotReady
// 提示 + 状态机 running（E_MODEL_NOT_READY 路径不崩溃）。
func TestTranslateSttNotReady(t *testing.T) {
	inst, _ := startTranslateOctd(t, false)
	hc := inst.client

	resp := translateCall(t, hc, 1, "translate.app.start", map[string]any{
		"mode": "realtime",
	}, 15*time.Second)
	if resp.Error != nil {
		t.Fatalf("app.start realtime 返回错误: %+v", resp.Error)
	}
	var out struct {
		OK          bool   `json:"ok"`
		State       string `json:"state"`
		SttNotReady bool   `json:"sttNotReady"`
	}
	if err := json.Unmarshal(resp.Result, &out); err != nil {
		t.Fatalf("解析: %v", err)
	}
	if !out.OK || out.State != "running" || !out.SttNotReady {
		t.Fatalf("STT 未就绪提示形态失败: %+v", out)
	}
	// app.status 状态机 + app.stop 归零。
	resp = translateCall(t, hc, 2, "translate.app.status", map[string]any{}, 10*time.Second)
	var st struct {
		Running bool `json:"running"`
	}
	_ = json.Unmarshal(resp.Result, &st)
	if !st.Running {
		t.Fatalf("status 应 running: %s", resp.Result)
	}
	resp = translateCall(t, hc, 3, "translate.app.stop", map[string]any{}, 10*time.Second)
	if resp.Error != nil {
		t.Fatalf("app.stop 错误: %+v", resp.Error)
	}
	resp = translateCall(t, hc, 4, "translate.app.status", map[string]any{}, 10*time.Second)
	_ = json.Unmarshal(resp.Result, &st)
	if st.Running {
		t.Fatalf("stop 后 running 应 false: %s", resp.Result)
	}
}

// containsStr 字符串包含断言辅助（any → string）。
func containsStr(v any, sub string) bool {
	s, _ := v.(string)
	return len(s) >= len(sub) && containsStrIn(s, sub)
}

func containsStrIn(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
