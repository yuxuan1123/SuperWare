package main

// workbench.go：语音工作台（app.* 六模式 + mic_devices，§16.1）。
//
// 模式状态机（进程内；窗口展示由宿主 G 段接线，插件只发事件与内存态）：
//
//	one_shot（Alt+X）：capture_screen → 网关 invoke ocr → 网关 invoke
//	  translate → event.emit translate.result（子窗数据帧）→ last_result。
//	realtime（Alt+C）：工作台常驻模式；语音 STT 链挂 M5（§16.1 mic 采集
//	  + sherpa 一起），start 即回 sttNotReady 提示、不崩溃（PLAN-M4 判据）。
//
// 子窗数据帧口径（文档外扩展，PROBLEMS 登记）：宿主 G 段按热键 window
// 声明开窗，翻译结果经事件 translate.result 推送子窗（result_win 440×340 /
// sub_win 560×420 均 frameless singleton）。

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	sdk "superware/sdk/go"
)

// appState 工作台状态机（单实例）。
type appState struct {
	mu      sync.Mutex
	mode    string // "" / "one_shot" / "realtime"
	running bool
	last    map[string]any // 最近一次翻译结果（app.last_result 回读）
	started int64          // 启动时刻 unix ms
}

var app = &appState{}

// handleAppStart 启动模式：one_shot 立即执行屏幕翻译链；realtime 置
// 常驻态（STT 挂 M5 未就绪提示）。返回含 sttNotReady 的响应体（判据：
// E_MODEL_NOT_READY 路径不崩溃）。
func handleAppStart(params json.RawMessage, ch *sdk.Channel) (any, error) {
	var p struct {
		Mode string `json:"mode"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.Mode == "" {
		return nil, paramErr("app.start: mode required（one_shot|realtime）")
	}
	switch p.Mode {
	case "one_shot":
		return runOneShot(ch)
	case "realtime":
		app.mu.Lock()
		app.mode = "realtime"
		app.running = true
		app.started = time.Now().UnixMilli()
		app.mu.Unlock()
		logf("info", "app.start realtime（STT 链挂 M5，工作台常驻）")
		// §16.1：语音 STT 链挂 M5；mic 采集 + sherpa 未落地，如实提示。
		return map[string]any{
			"ok": true, "mode": "realtime", "state": "running",
			"startedAt":   app.started,
			"sttNotReady": true,
			"sttHint":     "语音 STT 链挂 M5（mic 采集 + sherpa 一起落地）",
		}, nil
	default:
		return nil, paramErr("app.start: mode 仅支持 one_shot|realtime")
	}
}

// runOneShot 屏幕翻译链（§16.1 Alt+X）：采集 → OCR → 翻译 → 事件 + 内存态。
func runOneShot(ch *sdk.Channel) (any, error) {
	app.mu.Lock()
	app.mode = "one_shot"
	app.running = true
	app.mu.Unlock()
	defer func() {
		app.mu.Lock()
		app.running = false
		app.mu.Unlock()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// 1. 采集（§13.2 OS 采集由宿主执行；SDK 封装自动处理数据面大帧）。
	shot, err := ch.Gate().CaptureScreen(ctx)
	if err != nil {
		logf("error", "capture_screen 失败: "+err.Error())
		return nil, gateErr("gate.capture_screen", err)
	}
	logf("info", fmt.Sprintf("capture ok: %d×%d %d bytes", shot.Width, shot.Height, shot.Size))

	// 2. OCR（网关 invoke ocr；provider 侧方法 convert 承载，M4 C/D 统一契约）。
	ocrRaw, err := ch.Call(ctx, "capability-gateway.invoke", map[string]any{
		"capability": "ocr",
		"method":     "convert",
		"params": map[string]any{
			"imageB64":  base64Of(shot.Bytes),
			"imageSize": shot.Size,
		},
		"timeoutMs": 50000,
	})
	if err != nil {
		logf("error", "ocr 网关调用失败: "+err.Error())
		return nil, gatewayErr("capability-gateway.invoke ocr", err)
	}
	ocrGw := mapOf(ocrRaw)
	if ok, isOK := ocrGw["ok"].(bool); isOK && !ok {
		res := oneShotResult(nil, ocrGw)
		emitResult(ch, res)
		return res, nil
	}
	ocrResult := mapOf(ocrGw["result"])
	text := strOf(ocrResult["text"])
	if text == "" {
		text = strOf(ocrResult["content"])
	}
	logf("info", fmt.Sprintf("ocr ok: %d 字符", len([]rune(text))))

	// 3. 翻译（网关 invoke translate；目标语言取设置）。
	st := ensureSettings(ch).get()
	trRaw, err := ch.Call(ctx, "capability-gateway.invoke", map[string]any{
		"capability": "translate",
		"method":     "convert",
		"params": map[string]any{
			"text": text, "from": "auto", "to": st.TargetLang,
		},
		"timeoutMs": 50000,
	})
	if err != nil {
		logf("error", "translate 网关调用失败: "+err.Error())
		return nil, gatewayErr("capability-gateway.invoke translate", err)
	}
	trGw := mapOf(trRaw)
	if ok, isOK := trGw["ok"].(bool); isOK && !ok {
		res := oneShotResult(ocrGw, trGw)
		res["text"] = text
		emitResult(ch, res)
		return res, nil
	}
	trResult := mapOf(trGw["result"])
	translated := strOf(trResult["translated"])
	if translated == "" {
		translated = strOf(trResult["text"])
	}
	res := map[string]any{
		"ok": true, "mode": "one_shot",
		"shot": map[string]any{
			"format": shot.Format, "width": shot.Width,
			"height": shot.Height, "size": shot.Size,
		},
		"text":        text,
		"translated":  translated,
		"provider":    trGw["provider"],
		"modelId":     trGw["modelId"],
		"ocrProvider": ocrGw["provider"],
	}
	app.mu.Lock()
	app.last = res
	app.mu.Unlock()
	emitResult(ch, res)
	logf("info", fmt.Sprintf("one_shot 完成: %d → %d 字符", len([]rune(text)), len([]rune(translated))))
	return res, nil
}

// emitResult 子窗数据帧（event.emit translate.result；宿主 G 段接线消费）。
func emitResult(ch *sdk.Channel, res map[string]any) {
	_ = ch.Emit("translate.result", map[string]any{
		"mode": res["mode"], "ok": res["ok"],
		"text": res["text"], "translated": res["translated"],
		"ts": time.Now().UnixMilli(),
	})
}

// oneShotResult 网关全挂时的 ok:false 响应体（E 段口径透传标注）。
func oneShotResult(ocrGw, trGw map[string]any) map[string]any {
	res := map[string]any{"ok": false, "mode": "one_shot"}
	if trGw != nil {
		res["error"] = trGw["error"]
		res["tried"] = trGw["tried"]
		res["stage"] = "translate"
	} else if ocrGw != nil {
		res["error"] = ocrGw["error"]
		res["tried"] = ocrGw["tried"]
		res["stage"] = "ocr"
	}
	return res
}

// handleAppStop 停止模式（状态归零，内存 last_result 保留）。
func handleAppStop(_ json.RawMessage, _ *sdk.Channel) (any, error) {
	app.mu.Lock()
	mode := app.mode
	app.mode = ""
	app.running = false
	app.mu.Unlock()
	logf("info", "app.stop: "+mode)
	return map[string]any{"ok": true, "stopped": mode}, nil
}

// handleAppToggle 运行↔停止切换：运行中停止；停止时按上次模式重启。
func handleAppToggle(params json.RawMessage, ch *sdk.Channel) (any, error) {
	app.mu.Lock()
	running := app.running
	mode := app.mode
	app.mu.Unlock()
	if running {
		return handleAppStop(nil, ch)
	}
	if mode == "" {
		return nil, paramErr("app.toggle: 无历史模式，请先 app.start")
	}
	if mode == "one_shot" {
		return runOneShot(ch)
	}
	return handleAppStart(mustJSON(map[string]any{"mode": "realtime"}), ch)
}

// handleAppStatus 工作台状态。
func handleAppStatus(_ json.RawMessage, _ *sdk.Channel) (any, error) {
	app.mu.Lock()
	defer app.mu.Unlock()
	return map[string]any{
		"mode": app.mode, "running": app.running, "startedAt": app.started,
	}, nil
}

// handleAppLastResult 最近一次翻译结果（one_shot 子窗回读）。
func handleAppLastResult(_ json.RawMessage, _ *sdk.Channel) (any, error) {
	app.mu.Lock()
	last := app.last
	app.mu.Unlock()
	if last == nil {
		return map[string]any{"ok": false, "none": true}, nil
	}
	return last, nil
}

// handleMicDevices 麦克风设备列表（M5 挂起：内核无 mic 枚举面，§13.2
// mic 采集 M5 落地；回未就绪提示，不崩溃）。
func handleMicDevices(_ json.RawMessage, _ *sdk.Channel) (any, error) {
	return map[string]any{
		"devices":  []string{},
		"notReady": true,
		"hint":     "mic 采集挂 M5（§13.2 由宿主执行；本面 M5 接线）",
	}, nil
}

// ---- 小工具 ----

func base64Of(b []byte) string {
	return base64.StdEncoding.EncodeToString(b)
}

func strOf(v any) string {
	s, _ := v.(string)
	return s
}

func mustJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}
