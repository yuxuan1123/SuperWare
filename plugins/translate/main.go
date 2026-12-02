// translate：翻译插件（§16.1 app/Go）——22 RPC 面重写（M4 F 段）。
//
// 链路设计（PLAN-M4 §6，裁决 2=A）：
//   - 文本翻译 = capability-gateway.invoke {capability:"translate", method:"convert"}；
//   - 屏幕翻译（Alt+X one_shot）= gate.capture_screen（§13.2 OS 采集由宿主
//     执行）→ 网关 invoke ocr（method:convert）→ 网关 invoke translate →
//     event.emit translate.result（子窗数据帧；宿主 G 段接线展示）→
//     app.last_result 持久内存；
//   - 实时翻译（Alt+C realtime）= 工作台模式状态机；语音 STT 链挂 M5
//     （§16.1：mic 采集 + sherpa 一起），start 时回 sttNotReady 提示不崩溃
//     （PLAN-M4 F 段判据：E_MODEL_NOT_READY 路径）；
//   - engine/config 偏好持久化 = OCT_PLUGIN_DATA/translate-settings.json
//     （与 E 段 gateway-preferences.json 同口径，文档外扩展，PROBLEMS 登记）；
//   - logs = 内存环形缓冲 100 条（进程生命周期内可见，不落盘）。
package main

import (
	sdk "superware/sdk/go"
)

func main() {
	sdk.Main(map[string]sdk.Handler{
		"ping":                      handlePing,
		"translate.langs":           handleLangs,
		"translate.directions":      handleDirections,
		"translate.translate":       handleTranslate,
		"translate.engine.get":      handleEngineGet,
		"translate.engine.set":      handleEngineSet,
		"translate.config.get":      handleConfigGet,
		"translate.config.set":      handleConfigSet,
		"translate.models.status":   handleModelsStatus,
		"translate.logs":            handleLogs,
		"translate.app.start":       handleAppStart,
		"translate.app.stop":        handleAppStop,
		"translate.app.toggle":      handleAppToggle,
		"translate.app.status":      handleAppStatus,
		"translate.app.last_result": handleAppLastResult,
		"translate.app.mic_devices": handleMicDevices,
	}, sdk.MainOpts{})
}
